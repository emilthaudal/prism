package tracks

import (
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

const (
	statusInProgress = "In Progress"
	statusInReview   = "In Review"
	statusDone       = "Done"
)

// issueStatus is an issue's status as its tracker reports it. Category is the tracker's own
// grouping: todo, started or done (Done and Canceled both count as done).
type issueStatus struct{ Name, Category string }

// issueTracker is one issue tracker. Move reports false when the issue's workflow has no
// status or transition called target.
type issueTracker interface {
	Status(key string) (issueStatus, error)
	Move(key, target string) (bool, error)
}

// prSignal is what the pull requests naming an issue key say: an open one (not a draft) or a
// merged one.
type prSignal struct{ Open, Merged bool }

type issueDeps struct {
	tracker func(key string) issueTracker // nil when the key's tracker has no credentials
	prs     func(dir, key string) (prSignal, error)
	working func() map[string]bool
}

func liveIssueDeps() issueDeps {
	return issueDeps{tracker: trackerFor, prs: ghIssuePRs, working: workingTracks}
}

// issueTarget is the status the work calls for: an open PR means In Review, a merged one with
// none open means Done, and a session working on the track means In Progress.
func issueTarget(working bool, p prSignal) string {
	switch {
	case p.Open:
		return statusInReview
	case p.Merged:
		return statusDone
	case working:
		return statusInProgress
	}
	return ""
}

func statusRank(name, category string) int {
	switch {
	case category == "done":
		return 3
	case category == "started" && strings.Contains(strings.ToLower(name), "review"):
		return 2
	case category == "started":
		return 1
	}
	return 0
}

// shouldMove is true only for a step forward from an issue that is not done.
func shouldMove(cur issueStatus, target string) bool {
	if cur.Category == "done" {
		return false
	}
	to := map[string]int{statusInProgress: 1, statusInReview: 2, statusDone: 3}[target]
	return to > statusRank(cur.Name, cur.Category)
}

func keyPattern(key string) *regexp.Regexp {
	return regexp.MustCompile("(?i)(^|[^A-Za-z0-9])" + regexp.QuoteMeta(key) + "([^0-9]|$)")
}

// syncIssues moves the issues in each track's links: to the status its work has reached. A
// tracker without credentials, or an error, leaves the issue as it is.
func syncIssues(cards []*Card, dry bool, d issueDeps, out, errw io.Writer) {
	working := d.working()
	for _, c := range cards {
		if c.mode() == "parked" {
			continue
		}
		for _, l := range c.links() {
			if !issueKey.MatchString(l.label) {
				continue
			}
			syncIssue(c, l.label, working[c.Name], dry, d, out, errw)
		}
	}
}

func syncIssue(c *Card, key string, working, dry bool, d issueDeps, out, errw io.Writer) {
	tr := d.tracker(key)
	if tr == nil {
		return
	}
	p, err := d.prs(c.Meta["dir"], key)
	if err != nil {
		fmt.Fprintf(errw, "%s: PRs naming %s: %v\n", c.Name, key, err)
	}
	target := issueTarget(working, p)
	if target == "" {
		return
	}
	cur, err := tr.Status(key)
	if err != nil {
		fmt.Fprintf(errw, "%s: %s status: %v\n", c.Name, key, err)
		return
	}
	if !shouldMove(cur, target) {
		return
	}
	note := fmt.Sprintf("%s: %s -> %s", key, cur.Name, target)
	if dry {
		fmt.Fprintf(out, "%s: issue %s, would move it\n", c.Name, note)
		return
	}
	moved, err := tr.Move(key, target)
	switch {
	case err != nil:
		fmt.Fprintf(errw, "%s: moving %s: %v\n", c.Name, note, err)
	case !moved:
		fmt.Fprintf(out, "%s: issue %s: its workflow has no such status, left\n", c.Name, note)
	default:
		fmt.Fprintf(out, "%s: issue %s, moved\n", c.Name, note)
		if err := appendEvent(Event{At: time.Now().UTC(), Event: "issue", Track: c.Name, Cwd: c.Meta["dir"], Kind: note}); err != nil {
			fmt.Fprintf(errw, "%s: attention log: %v\n", c.Name, err)
		}
	}
}
