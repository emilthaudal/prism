package tracks

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/emilthaudal/prism/internal/store"
)

// A review on a watched PR wakes the desk's session even when the check's answer stays the same
// (retro of im-165): a comment asking for changes, or an approval of a PR the track must merge
// itself, left a `pr N merged` check silent for an hour while the session sat idle.

func checkReviewsPath() string { return filepath.Join(home(), "check_reviews.json") }

// loadCheckReviews is the newest review each PR check has seen, keyed "NAME: CHECK". A damaged
// file only means the next run records again without waking.
func loadCheckReviews() map[string]string {
	m := map[string]string{}
	if b, err := os.ReadFile(checkReviewsPath()); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

// reviewWakes runs after the checks: for each desk track whose check names a PR, it fetches the
// newest review by someone other than the PR's author and wakes the session when it is new.
// The first run for a check only records, so setting a check never wakes on an old review.
// woke holds the tracks this run already woke for their check, which hear nothing more.
func reviewWakes(st *store.Store, vs []store.View, only string, woke map[string]bool, eval evaluator, out, errw io.Writer) {
	seen := loadCheckReviews()
	live := map[string]string{}
	for _, v := range vs {
		c := cardOf(v)
		text := c.Meta["check"]
		chk, ok := parseCheck(text)
		key := c.Name + ": " + text
		if old, had := seen[key]; had {
			live[key] = old
		}
		if !ok || chk.kind != "pr" || c.mode() == "parked" || only != "" && c.Name != only {
			continue
		}
		sid, err := st.TrackDeskSession(v.Track.ID)
		if err != nil || sid == "" {
			continue
		}
		got, err := eval(c.Meta["dir"], check{"pr", chk.arg, "review"})
		if err != nil {
			continue // the check's own run already reported it
		}
		old, had := live[key]
		live[key] = got
		review := strings.Fields(got) // time, login, state
		if !had || got == old || len(review) != 3 || woke[c.Name] {
			continue
		}
		note := fmt.Sprintf("[review] pr %s: %s reviewed it (%s); read it and act on it (gh pr view %s --comments)",
			chk.arg, review[1], review[2], ghPRRef(chk.arg))
		fmt.Fprintf(out, "%s: new review on pr %s, %s\n", c.Name, chk.arg, wakeCheck(c.Name, sid, note, errw))
	}
	b, err := json.MarshalIndent(live, "", "  ")
	if err == nil {
		err = writeAtomic(checkReviewsPath(), append(b, '\n'))
	}
	if err != nil {
		fmt.Fprintf(errw, "check reviews: %v\n", err)
	}
}

// ghPRRef is a PR check's argument as gh pr view takes it: N, or N --repo owner/repo.
func ghPRRef(arg string) string {
	if repo, n, ok := strings.Cut(arg, "#"); ok {
		return n + " --repo " + repo
	}
	return arg
}
