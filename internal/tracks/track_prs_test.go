package tracks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emilthaudal/prism/internal/store"
)

func trackPRList(t *testing.T) []store.TrackPR {
	t.Helper()
	var l []store.TrackPR
	if err := withBareStore(func(st *store.Store) (err error) { l, err = st.TrackPRs("cleanup"); return err }); err != nil {
		t.Fatal(err)
	}
	return l
}

func prCreateHook(t *testing.T, id, command, stdout string) {
	t.Helper()
	bgHook(t, map[string]any{"hook_event_name": "PostToolUse", "session_id": id, "tool_name": "Bash",
		"tool_input": map[string]any{"command": command}, "tool_response": map[string]any{"stdout": stdout, "stderr": ""}})
}

func TestHookWatchesAPRASessionOpens(t *testing.T) {
	id, _ := deskStarted(t)
	prCreateHook(t, id, "gh-as emilthaudalwg gh pr create --fill", "https://github.com/whiteaway/service-portal-admin/pull/269\n")
	prCreateHook(t, id, "export GH_TOKEN=x && gh pr view 5", "https://github.com/whiteaway/service-portal-admin/pull/5\n")
	prCreateHook(t, id, "gh pr create --fill", "no url printed")
	bgHook(t, map[string]any{"hook_event_name": "PostToolUse", "session_id": id, "tool_name": "Bash",
		"tool_input": map[string]any{"command": "gh pr create --fill"}, "tool_response": map[string]any{"stdout": "", "stderr": "a pull request already exists: https://github.com/whiteaway/other/pull/9"}})
	l := trackPRList(t)
	if len(l) != 1 || l[0].PR != "whiteaway/service-portal-admin#269" || l[0].Session != id {
		t.Fatalf("watched: %+v", l)
	}
	if out, code := do("prs", "cleanup", "--json"); code != 0 || !strings.Contains(out, `"pr": "whiteaway/service-portal-admin#269"`) {
		t.Errorf("prs --json: %s", out)
	}
	if out, code := do("prs", "cleanup", "add", "acme/api#4"); code != 0 {
		t.Fatal(out)
	}
	if l := trackPRList(t); len(l) != 2 {
		t.Errorf("after add: %+v", l)
	}
	// The desk's track sessions run as stream-json (claude -p): their PRs count too.
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "sdk-cli")
	prCreateHook(t, id, "gh pr create --fill", "https://github.com/acme/api/pull/7\n")
	if l := trackPRList(t); len(l) != 3 {
		t.Errorf("a stream session's PR: %+v", l)
	}
}

// fakeDeploy writes a TRACKS_DEPLOY_CMD that prints the contents of its state file.
func fakeDeploy(t *testing.T) (set func(line string)) {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "deploy.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncat "+filepath.Join(dir, "out")+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TRACKS_DEPLOY_CMD", script)
	return func(line string) {
		if err := os.WriteFile(filepath.Join(dir, "out"), []byte(line+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// prGH fakes gh for a PR: its state, its merge commit, the published release tags and which of
// them hold the commit.
type prGH struct {
	state, sha, title string
	tags              []string
	holds             map[string]bool
}

func (g *prGH) eval(_ string, c check) (string, error) {
	switch {
	case c.kind == "release":
		return strings.Join(g.tags, " "), nil
	case c.kind == "compare":
		if g.holds[c.want[strings.Index(c.want, "...")+3:]] {
			return "ahead", nil
		}
		return "behind", nil
	case c.want == "mergesha":
		return g.sha, nil
	case c.want == "title":
		return g.title, nil
	}
	return g.state, nil
}

func TestCheckFollowsATrackPRThroughMergeAndDeploy(t *testing.T) {
	t.Setenv(freshEnv, "off")
	id, bin := deskStarted(t)
	setDeploy := fakeDeploy(t)
	prCreateHook(t, id, "gh pr create", "https://github.com/acme/api/pull/4\n")
	gh := &prGH{state: "open", sha: "abc123"}
	step := func() string {
		t.Helper()
		bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "ok"})
		out, errs := checks(t, false, gh.eval)
		if errs != "" {
			t.Fatalf("stderr: %s", errs)
		}
		return out
	}

	if step(); delivered(t, bin) != "" || trackPRList(t)[0].State != "open" {
		t.Fatalf("first open woke or was not recorded: %+v", trackPRList(t))
	}
	gh.state = "approved"
	step()
	if n := delivered(t, bin); n != "[pr] acme/api#4 is now approved (was open)\n<end>\n" {
		t.Fatalf("approved note %q", n)
	}
	gh.state = "merged"
	setDeploy(`{"state":"held","detail":"waiting for approval"}`)
	step()
	if p := trackPRList(t)[0]; p.State != "merged" || p.MergeSHA != "abc123" || p.DeployState != "held" {
		t.Fatalf("merged: %+v", p)
	}
	if n := delivered(t, bin); !strings.Contains(n, "[pr] acme/api#4 deploy: held: waiting for approval") {
		t.Errorf("held note %q", n)
	}
	setDeploy(`not json`)
	if out, errs := checks(t, false, gh.eval); !strings.Contains(errs, "TRACKS_DEPLOY_CMD") || strings.Contains(out, "woke") {
		t.Errorf("bad deploy output: %q %q", out, errs)
	}
	setDeploy(`{"state":"production","detail":"v1.2"}`)
	step()
	if p := trackPRList(t)[0]; p.DoneAt.IsZero() || p.DeployState != "production" {
		t.Fatalf("production: %+v", p)
	}
	if n := delivered(t, bin); !strings.Contains(n, "deploy: production: v1.2") {
		t.Errorf("production note %q", n)
	}
	if l, _ := watchedPRs(t); len(l) != 0 {
		t.Errorf("done PR still watched: %+v", l)
	}
}

func watchedPRs(t *testing.T) (l []store.TrackPR, err error) {
	t.Helper()
	err = withBareStore(func(st *store.Store) (err error) { l, err = st.WatchedTrackPRs(); return err })
	return l, err
}

func TestCheckFollowsAMergedPRToTheReleaseThatHoldsIt(t *testing.T) {
	t.Setenv(freshEnv, "off")
	id, bin := deskStarted(t)
	t.Setenv("TRACKS_DEPLOY_CMD", "")
	prCreateHook(t, id, "gh pr create", "https://github.com/acme/lib/pull/7\n")
	gh := &prGH{state: "open", sha: "abc123", tags: []string{"v2", "v1"}, holds: map[string]bool{}}
	if _, errs := checks(t, false, gh.eval); errs != "" {
		t.Fatal(errs)
	}
	gh.state = "merged"
	checks(t, false, gh.eval)
	if p := trackPRList(t)[0]; p.State != "merged" || !p.DoneAt.IsZero() {
		t.Fatalf("merged, no release holds it yet: %+v", p)
	}
	gh.holds = map[string]bool{"v2": true}
	checks(t, false, gh.eval)
	p := trackPRList(t)[0]
	if p.DoneAt.IsZero() || p.DeployDetail != "v2" {
		t.Fatalf("released: %+v", p)
	}
	if n := delivered(t, bin); !strings.Contains(n, "[pr] acme/lib#7 released in v2") {
		t.Errorf("notes %q", n)
	}
}

func TestAMergedPRInARepoWithNoReleasesIsDoneAtMerge(t *testing.T) {
	id, _ := deskStarted(t)
	t.Setenv("TRACKS_DEPLOY_CMD", "")
	prCreateHook(t, id, "gh pr create", "https://github.com/acme/site/pull/9\n")
	gh := &prGH{state: "merged", sha: "abc123"}
	checks(t, false, gh.eval)
	if p := trackPRList(t)[0]; p.State != "merged" || p.DoneAt.IsZero() {
		t.Fatalf("%+v", p)
	}
}

func TestDeskJSONListsTheWatchedPRs(t *testing.T) {
	id, _ := deskStarted(t)
	prCreateHook(t, id, "gh pr create", "https://github.com/acme/api/pull/4\n")
	out, code := do("desk", "--json")
	if code != 0 || !strings.Contains(out, `"prs": [`) || !strings.Contains(out, `"pr": "acme/api#4"`) || !strings.Contains(out, `"track": "cleanup"`) {
		t.Errorf("desk --json: %s", out)
	}
}

// 11 Dec, wag-aws-cis#11: a PR only the card's links: named merged and nothing told the track.
func TestCheckFollowsAPRTheCardLinks(t *testing.T) {
	t.Setenv(freshEnv, "off")
	id, bin := deskStarted(t)
	t.Setenv("TRACKS_DEPLOY_CMD", "")
	if out, code := cardIn("links: https://github.com/acme/infra/pull/11\n", "card", "cleanup"); code != 0 {
		t.Fatalf("card: %d %s", code, out)
	}
	gh := &prGH{state: "open", sha: "abc123"}
	if _, errs := checks(t, false, gh.eval); errs != "" {
		t.Fatal(errs)
	}
	if l := trackPRList(t); len(l) != 1 || l[0].PR != "acme/infra#11" || l[0].State != "open" || delivered(t, bin) != "" {
		t.Fatalf("first look: %+v", l)
	}
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "waits on review"})
	gh.state = "merged"
	checks(t, false, gh.eval)
	if n := delivered(t, bin); !strings.Contains(n, "[pr] acme/infra#11 is merged") {
		t.Errorf("merge note %q", n)
	}
}

// 11 Dec, whiteaway#6127: merged before anything watched it, then released to production while
// the track still waited. The first look is quiet; production wakes the track.
func TestCheckFollowsAMergedCardPRToProduction(t *testing.T) {
	t.Setenv(freshEnv, "off")
	id, bin := deskStarted(t)
	setDeploy := fakeDeploy(t)
	if out, code := cardIn("check: pr acme/shop#6127 merged\n", "card", "cleanup"); code != 0 {
		t.Fatalf("card: %d %s", code, out)
	}
	gh := &prGH{state: "merged", sha: "abc123"}
	setDeploy(`{"state":"waiting","detail":"production hold"}`)
	checks(t, false, gh.eval)
	if p := trackPRList(t); len(p) != 1 || p[0].State != "merged" || p[0].DeployState != "waiting" {
		t.Fatalf("first look: %+v", p)
	}
	if n := delivered(t, bin); strings.Contains(n, "[pr]") {
		t.Errorf("first look woke: %q", n)
	}
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "waits on release"})
	setDeploy(`{"state":"production","detail":"v9"}`)
	checks(t, false, gh.eval)
	if n := delivered(t, bin); !strings.Contains(n, "[pr] acme/shop#6127 deploy: production: v9") {
		t.Errorf("production note %q", n)
	}
	if p := trackPRList(t)[0]; p.DoneAt.IsZero() {
		t.Errorf("not done: %+v", p)
	}
}
