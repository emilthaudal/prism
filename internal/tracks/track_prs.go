package tracks

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

// deployStates are what TRACKS_DEPLOY_CMD may print as its state.
var deployStates = []string{"none", "waiting", "held", "deploying", "failed", "production"}

// deployTimeout keeps a deploy command that hangs from stalling the unattended check.
const deployTimeout = 30 * time.Second

// deployState asks TRACKS_DEPLOY_CMD where a merge commit of repo (owner/repo) is on its way to
// production. The command gets repo and sha as its last two arguments and prints one JSON line,
// {"state":"none|waiting|held|deploying|failed|production","detail":"free text"}. Unset, the
// repo has no deploy: state is none.
func deployState(repo, sha string) (state, detail string, err error) {
	argv := strings.Fields(os.Getenv("TRACKS_DEPLOY_CMD"))
	if len(argv) == 0 {
		return "none", "", nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), deployTimeout)
	defer cancel()
	b, err := exec.CommandContext(ctx, argv[0], append(argv[1:], repo, sha)...).Output()
	if err != nil {
		return "", "", withStderr(err)
	}
	var r struct{ State, Detail string }
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(b))), &r); err != nil {
		return "", "", fmt.Errorf("bad output %q: %w", strings.TrimSpace(string(b)), err)
	}
	if !slices.Contains(deployStates, r.State) {
		return "", "", fmt.Errorf("unknown deploy state %q", r.State)
	}
	return r.State, r.Detail, nil
}

// refreshTrackPRs follows every PR a track's sessions opened: its state while open, its merge
// commit, then its deploy or the release that carries it, waking the track's desk session on each
// change. A gh or deploy command error leaves the row as it is.
func refreshTrackPRs(st *store.Store, vs []store.View, dry bool, eval evaluator, out, errw io.Writer) {
	if !dry {
		watchCardPRs(st, vs, errw)
	}
	list, err := st.WatchedTrackPRs()
	if err != nil {
		fmt.Fprintf(errw, "track prs: %v\n", err)
		return
	}
	for _, p := range list {
		refreshTrackPR(st, dry, eval, p, out, errw)
	}
}

// watchCardPRs adds to the watched PRs every PR an open track's card names in links: or as
// owner/repo#N in check:, so a PR opened before the hook saw it, by hand or in another repo is
// followed to merge and production too.
func watchCardPRs(st *store.Store, vs []store.View, errw io.Writer) {
	for _, v := range vs {
		c := cardOf(v)
		if c.mode() == "parked" {
			continue
		}
		var refs []string
		for _, m := range createdPRURL.FindAllStringSubmatch(c.Meta["links"], -1) {
			refs = append(refs, m[1]+"/"+m[2]+"#"+m[3])
		}
		if chk, ok := parseCheck(c.Meta["check"]); ok && chk.kind == "pr" && strings.Contains(chk.arg, "#") {
			refs = append(refs, chk.arg)
		}
		for _, r := range refs {
			if err := st.AddTrackPR(c.Name, r, store.CardPR); err != nil {
				fmt.Fprintf(errw, "%s: watching %s: %v\n", c.Name, r, err)
			}
		}
	}
}

func refreshTrackPR(st *store.Store, dry bool, eval evaluator, p store.TrackPR, out, errw io.Writer) {
	dir := p.Dir
	if !filepath.IsAbs(dir) {
		dir = home()
	}
	repo, _, _ := strings.Cut(p.PR, "#")
	// A PR found on the card may be long merged or deployed when first looked at: its session
	// knows that, so the first look records without a wake and later changes wake as usual.
	quiet := p.State == "" && p.Session == store.CardPR
	record := func(u store.TrackPRUpdate, note string) bool {
		u.Quiet = quiet
		res, err := st.RecordTrackPR(p.TrackID, p.PR, u)
		if err != nil {
			fmt.Fprintf(errw, "%s: pr %s: %v\n", p.Track, p.PR, err)
			return false
		}
		if res.Wake != "" {
			fmt.Fprintf(out, "%s: pr %s: %s, %s\n", p.Track, p.PR, strings.TrimPrefix(note, "[pr] "), wakeCheck(p.Track, res.Wake, note, errw))
		}
		return true
	}
	if p.Title == "" && !dry {
		tchk, _ := parseCheck("pr " + p.PR + " merged")
		tchk.want = "title"
		if title, err := eval(dir, tchk); err == nil && title != "" {
			if err := st.SetTrackPRTitle(p.TrackID, p.PR, title); err != nil {
				fmt.Fprintf(errw, "%s: pr %s: title: %v\n", p.Track, p.PR, err)
			}
		}
	}
	if p.State != store.PRMerged {
		chk, _ := parseCheck("pr " + p.PR + " merged")
		chk.want = "state"
		state, err := eval(dir, chk)
		if err != nil {
			fmt.Fprintf(errw, "%s: pr %s: %v\n", p.Track, p.PR, err)
			return
		}
		if state == "" || state == p.State {
			return
		}
		if dry {
			fmt.Fprintf(out, "%s: pr %s is %s, would record it\n", p.Track, p.PR, state)
			return
		}
		u := store.TrackPRUpdate{State: state}
		note := "[pr] " + p.PR + " is now " + state
		if p.State != "" {
			note += " (was " + p.State + ")"
		}
		switch state {
		case store.PRClosed:
			u.Done, note = true, "[pr] "+p.PR+" was closed without merging"
		case store.PRMerged:
			chk.want = "mergesha"
			if u.MergeSHA, err = eval(dir, chk); err != nil {
				fmt.Fprintf(errw, "%s: pr %s: merge commit: %v\n", p.Track, p.PR, err)
				return
			}
			note = "[pr] " + p.PR + " is merged"
		}
		if !record(u, note) || state != store.PRMerged {
			return
		}
		p.State, p.MergeSHA = state, u.MergeSHA
	}
	if p.MergeSHA == "" || dry {
		return
	}
	followDeploy(p, repo, eval, dir, record, errw)
}

// followDeploy takes a merged PR on to production: through TRACKS_DEPLOY_CMD where the repo has a
// deploy, else to the first published release that holds its merge commit. A repo that publishes
// no releases has nothing to follow after the merge.
func followDeploy(p store.TrackPR, repo string, eval evaluator, dir string, record func(store.TrackPRUpdate, string) bool, errw io.Writer) {
	state, detail, err := deployState(repo, p.MergeSHA)
	if err != nil {
		fmt.Fprintf(errw, "%s: pr %s: TRACKS_DEPLOY_CMD: %v\n", p.Track, p.PR, err)
		return
	}
	switch state {
	case "none":
		followRelease(p, repo, eval, dir, record, errw)
	case "production":
		record(store.TrackPRUpdate{DeployState: state, DeployDetail: detail, Notify: true, Done: true}, trackPRDeployNote(p.PR, state, detail))
	default:
		record(store.TrackPRUpdate{DeployState: state, DeployDetail: detail, Notify: state != p.DeployState}, trackPRDeployNote(p.PR, state, detail))
	}
}

func trackPRDeployNote(pr, state, detail string) string {
	if detail == "" {
		return "[pr] " + pr + " deploy: " + state
	}
	return "[pr] " + pr + " deploy: " + state + ": " + detail
}

func followRelease(p store.TrackPR, repo string, eval evaluator, dir string, record func(store.TrackPRUpdate, string) bool, errw io.Writer) {
	tags, err := eval(dir, check{kind: "release", arg: repo, want: "published"})
	if err != nil {
		fmt.Fprintf(errw, "%s: pr %s: releases: %v\n", p.Track, p.PR, err)
		return
	}
	if tags == "" {
		record(store.TrackPRUpdate{Done: true}, "")
		return
	}
	// A release holds the commit if every newer one does, so walk back from the newest and
	// stop at the first that does not.
	first := ""
	for _, tag := range strings.Fields(tags) {
		status, err := eval(dir, check{kind: "compare", arg: repo, want: p.MergeSHA + "..." + tag})
		if err != nil {
			fmt.Fprintf(errw, "%s: pr %s: compare with %s: %v\n", p.Track, p.PR, tag, err)
			return
		}
		if status != "ahead" && status != "identical" {
			break
		}
		first = tag
	}
	if first != "" {
		record(store.TrackPRUpdate{DeployState: "released", DeployDetail: first, Notify: true, Done: true}, "[pr] "+p.PR+" released in "+first)
	}
}
