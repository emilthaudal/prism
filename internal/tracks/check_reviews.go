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
// woke holds the tracks this run already woke for their check, which hear nothing more. Only a
// trusted reviewer's review wakes it, and a change request still open after prRetryLimit pushes
// asks Emil instead.
func reviewWakes(st *store.Store, vs []store.View, only string, woke map[string]bool, retries prRetries, eval evaluator, out, errw io.Writer) {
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
		review := strings.Fields(got) // time, login, state, commit
		if !had || got == old || len(review) < 3 {
			continue
		}
		login, item := review[1], "review by "+review[1]
		if !trustedReviewer(eval, c.Meta["dir"], chk.arg, login) {
			fmt.Fprintf(out, "%s: review on pr %s by %s ignored: not a named bot and no write access\n", c.Name, chk.arg, login)
			continue
		}
		switch {
		case review[2] == "APPROVED" || review[2] == "DISMISSED":
			retries.passed(key, item)
		case review[2] == "CHANGES_REQUESTED" && len(review) == 4:
			p, act := retries.failed(key, item, review[3])
			switch act {
			case "":
				if retries[key][item].Asked {
					continue
				}
			case "ask":
				ask := fmt.Sprintf("PR %s: %s still requests changes after %d pushes (%s), so Prism stopped waking the track for it. Recommend: open the track and settle it with %s.",
					chk.arg, login, p, retries.tried(key, item), login)
				if err := st.AddAsk(c.Name, ask); err != nil {
					fmt.Fprintf(errw, "%s: asking about the open change request: %v\n", c.Name, err)
				}
				fmt.Fprintf(out, "%s: pr %s %s still requests changes after %d pushes, asked\n", c.Name, chk.arg, login, p)
				continue
			}
		}
		if woke[c.Name] {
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
