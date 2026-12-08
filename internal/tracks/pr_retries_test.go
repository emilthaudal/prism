package tracks

import (
	"fmt"
	"strings"
	"testing"

	"github.com/emilthaudal/prism/internal/store"
)

// prTrack is the desk-started track cleanup waiting on acme/app#7 to merge.
func prTrack(t *testing.T) (id string) {
	t.Helper()
	id, _ = deskStarted(t)
	if out, code := cardIn("where: #7 waits on CI\ncheck: pr acme/app#7 merged\n", "card", "cleanup"); code != 0 {
		t.Fatalf("card: %d %s", code, out)
	}
	return id
}

func notesStarting(t *testing.T, id, prefix string) []string {
	t.Helper()
	var out []string
	for _, n := range notes(t, id) {
		if strings.HasPrefix(n.Text, prefix) {
			out = append(out, n.Text)
		}
	}
	return out
}

func runsJSON(head, state string) string {
	return fmt.Sprintf(`{"head":%q,"failing":%s,"passing":[]}`, head, map[string]string{"fail": `["build"]`, "pending": "[]"}[state])
}

// Three tries, then escalate: a check that still fails after the 3rd push asks Emil once and
// wakes the track no more; a push whose checks still run counts nothing.
func TestFailingCICheckAsksEmilAfterThreePushes(t *testing.T) {
	id := prTrack(t)
	runs := runsJSON("aaaaaaa0", "fail")
	eval := func(_ string, c check) (string, error) {
		if c.want == "runs" {
			return runs, nil
		}
		return no, nil
	}
	for _, r := range []string{
		runsJSON("aaaaaaa0", "fail"), runsJSON("aaaaaaa0", "fail"),
		runsJSON("bbbbbbb1", "pending"), runsJSON("bbbbbbb1", "fail"),
		runsJSON("ccccccc2", "fail"),
		runsJSON("ddddddd3", "fail"), runsJSON("ddddddd3", "fail"),
		runsJSON("eeeeeee4", "fail"),
	} {
		runs = r
		checks(t, false, eval)
	}
	woke := notesStarting(t, id, "[ci]")
	if len(woke) != 3 {
		t.Fatalf("woke %d times: %q", len(woke), woke)
	}
	if !strings.Contains(woke[0], `"build" failed on aaaaaaa`) || !strings.Contains(woke[2], "push 2") {
		t.Errorf("notes %q", woke)
	}
	asks := cleanupAsks(t)
	if len(asks) != 1 || !strings.Contains(asks[0].Text, `check "build" still fails after 3 pushes (bbbbbbb, ccccccc, ddddddd)`) {
		t.Fatalf("asks %+v", asks)
	}
	var qs []store.Question
	if err := withBareStore(func(st *store.Store) (err error) { qs, err = st.OpenQuestions(); return err }); err != nil {
		t.Fatal(err)
	}
	if len(qs) != 1 || qs[0].Track != "cleanup" || !strings.Contains(qs[0].Question, "still fails after 3 pushes") {
		t.Errorf("questions %+v", qs)
	}
}

// A check that passes clears its count, so a later failure starts again at one.
func TestPassingCICheckResetsItsPushes(t *testing.T) {
	id := prTrack(t)
	runs := ""
	eval := func(_ string, c check) (string, error) {
		if c.want == "runs" {
			return runs, nil
		}
		return no, nil
	}
	for _, r := range []string{
		runsJSON("aaaaaaa0", "fail"), runsJSON("bbbbbbb1", "fail"), runsJSON("ccccccc2", "fail"),
		`{"head":"ccccccc2","failing":[],"passing":["build"]}`,
		runsJSON("ddddddd3", "fail"), runsJSON("eeeeeee4", "fail"),
	} {
		runs = r
		checks(t, false, eval)
	}
	if n := notesStarting(t, id, "[ci]"); len(n) != 5 {
		t.Errorf("woke %d times: %q", len(n), n)
	}
	if a := cleanupAsks(t); len(a) != 0 {
		t.Errorf("asks %+v", a)
	}
}

// The same reviewer still requesting changes after the 3rd push asks Emil instead of waking.
func TestChangeRequestStillOpenAfterThreePushesAsksEmil(t *testing.T) {
	id := prTrack(t)
	review := "2026-12-08T09:00:00Z jens CHANGES_REQUESTED aaaaaaa0"
	eval := func(_ string, c check) (string, error) {
		switch c.want {
		case "review":
			return review, nil
		case "write jens":
			return yes, nil
		}
		return no, nil
	}
	checks(t, false, eval) // the first run only records
	for i, sha := range []string{"aaaaaaa0", "bbbbbbb1", "ccccccc2", "ddddddd3", "eeeeeee4"} {
		review = fmt.Sprintf("2026-12-08T1%d:00:00Z jens CHANGES_REQUESTED %s", i, sha)
		checks(t, false, eval)
	}
	if n := notesStarting(t, id, "[review]"); len(n) != 3 {
		t.Fatalf("woke %d times: %q", len(n), n)
	}
	asks := cleanupAsks(t)
	if len(asks) != 1 || !strings.Contains(asks[0].Text, "jens still requests changes after 3 pushes (bbbbbbb, ccccccc, ddddddd)") {
		t.Fatalf("asks %+v", asks)
	}
}

// Only trusted reviews wake a track: someone without write access is ignored with a log line,
// while a named bot and a reviewer with write access wake it.
func TestOnlyTrustedReviewsWakeTheTrack(t *testing.T) {
	id := prTrack(t)
	review := "2026-12-08T09:00:00Z jens COMMENTED"
	asked := []string{}
	eval := func(_ string, c check) (string, error) {
		switch {
		case c.want == "review":
			return review, nil
		case strings.HasPrefix(c.want, "write "):
			asked = append(asked, c.want)
			return yesNo(c.want == "write jens"), nil
		}
		return no, nil
	}
	checks(t, false, eval)
	review = "2026-12-08T10:00:00Z drive-by CHANGES_REQUESTED"
	out, _ := checks(t, false, eval)
	if !strings.Contains(out, "cleanup: review on pr acme/app#7 by drive-by ignored") {
		t.Errorf("no log line: %q", out)
	}
	if n := notesStarting(t, id, "[review]"); len(n) != 0 {
		t.Fatalf("an untrusted review woke it: %q", n)
	}
	review = "2026-12-08T11:00:00Z copilot-pull-request-reviewer COMMENTED"
	checks(t, false, eval)
	review = "2026-12-08T12:00:00Z jens COMMENTED"
	checks(t, false, eval)
	if n := notesStarting(t, id, "[review]"); len(n) != 2 || !strings.Contains(n[0], "copilot-pull-request-reviewer") || !strings.Contains(n[1], "jens") {
		t.Errorf("notes %q", n)
	}
	if strings.Join(asked, ",") != "write drive-by,write jens" {
		t.Errorf("asked GitHub about %q", asked)
	}
}

func TestRunsAnswerSplitsFailingFromPassing(t *testing.T) {
	c := check{"pr", "7", "runs"}
	got, err := c.answer([]byte(`{"headRefOid":"abc","statusCheckRollup":[
		{"name":"build","status":"COMPLETED","conclusion":"FAILURE"},
		{"name":"lint","status":"COMPLETED","conclusion":"SUCCESS"},
		{"name":"test","status":"IN_PROGRESS"},
		{"name":"hold-staging","status":"COMPLETED","conclusion":"FAILURE"},
		{"context":"ci/circleci: e2e","state":"ERROR"}]}`))
	if err != nil || got != `{"head":"abc","failing":["build","ci/circleci: e2e"],"passing":["lint"]}` {
		t.Errorf("got %s %v", got, err)
	}
	w := check{"pr", "acme/app#7", "write jens"}
	if a := strings.Join(w.ghArgs(), " "); a != "api repos/acme/app/collaborators/jens/permission" {
		t.Errorf("args %q", a)
	}
	for body, want := range map[string]string{`{"permission":"admin"}`: yes, `{"permission":"write"}`: yes, `{"permission":"read"}`: no, `{"permission":"none"}`: no} {
		if got, _ := w.answer([]byte(body)); got != want {
			t.Errorf("%s: %s", body, got)
		}
	}
}
