package tracks

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/emilthaudal/prism/internal/store"
)

// Three tries, then escalate: Prism, not the track, counts the pushes a track makes against the
// same failing check or open change request on its PR. After prRetryLimit pushes that did not
// fix it, Emil gets an ask and the track is not woken for it again until it passes.

const prRetryLimit = 3

// trustedBots are the bots whose reviews wake a track, as GitHub's GraphQL names them (no [bot]).
// Everyone else needs write access to the repo.
var trustedBots = []string{"copilot-pull-request-reviewer", "claude", "github-actions"}

var ghLogin = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?$`)

// prRuns is a PR's head and the names of its checks that failed or passed there; checks still
// running are in neither.
type prRuns struct {
	Head    string   `json:"head"`
	Failing []string `json:"failing"`
	Passing []string `json:"passing"`
}

// prRetry is one failing check or open change request: the heads it failed on, oldest first,
// and whether Emil was asked.
type prRetry struct {
	Shas  []string `json:"shas"`
	Asked bool     `json:"asked,omitempty"`
}

// prRetries are the retries per PR check, keyed "NAME: CHECK" and then by item ("check build",
// "review by jens").
type prRetries map[string]map[string]*prRetry

func prRetriesPath() string { return filepath.Join(home(), "pr_retries.json") }

// loadPRRetries reads the counts; a damaged or missing file only restarts them.
func loadPRRetries() prRetries {
	m := prRetries{}
	if b, err := os.ReadFile(prRetriesPath()); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

// save keeps only the counts of checks still on a card.
func (r prRetries) save(vs []store.View) error {
	live := map[string]bool{}
	for _, v := range vs {
		if c := cardOf(v); c.Meta["check"] != "" {
			live[c.Name+": "+c.Meta["check"]] = true
		}
	}
	for k := range r {
		if !live[k] {
			delete(r, k)
		}
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(prRetriesPath(), append(b, '\n'))
}

// failed records that item fails at sha. act is "wake" for a head not seen failing before,
// "ask" once a head fails after prRetryLimit pushes, and "" otherwise. pushes counts the heads
// after the first.
func (r prRetries) failed(key, item, sha string) (pushes int, act string) {
	if r[key] == nil {
		r[key] = map[string]*prRetry{}
	}
	it := r[key][item]
	if it == nil {
		it = &prRetry{}
		r[key][item] = it
	}
	if slices.Contains(it.Shas, sha) {
		return len(it.Shas) - 1, ""
	}
	it.Shas = append(it.Shas, sha)
	pushes = len(it.Shas) - 1
	switch {
	case it.Asked:
		return pushes, ""
	case pushes >= prRetryLimit:
		it.Asked = true
		return pushes, "ask"
	}
	return pushes, "wake"
}

func (r prRetries) passed(key, item string) { delete(r[key], item) }

// tried is the heads pushed after item first failed, short, for an ask.
func (r prRetries) tried(key, item string) string {
	var out []string
	for _, s := range r[key][item].Shas[1:] {
		out = append(out, s[:min(len(s), 7)])
	}
	return strings.Join(out, ", ")
}

// trustedReviewer is whether login's review may wake a track: a named bot, or someone with write
// access to the PR's repo. A failed lookup counts as no.
func trustedReviewer(eval evaluator, dir, prArg, login string) bool {
	if slices.Contains(trustedBots, login) {
		return true
	}
	if !ghLogin.MatchString(login) {
		return false
	}
	got, err := eval(dir, check{"pr", prArg, "write " + login})
	return err == nil && got == yes
}

// ciWakes runs after the checks: for each desk track whose check names a PR, it wakes the
// session when a check fails on a head it has not failed on before, and asks Emil instead once
// it still fails after prRetryLimit pushes.
func ciWakes(st *store.Store, vs []store.View, only string, retries prRetries, eval evaluator, out, errw io.Writer) {
	for _, v := range vs {
		c := cardOf(v)
		text := c.Meta["check"]
		chk, ok := parseCheck(text)
		if !ok || chk.kind != "pr" || c.mode() == "parked" || only != "" && c.Name != only {
			continue
		}
		sid, err := st.TrackDeskSession(v.Track.ID)
		if err != nil || sid == "" {
			continue
		}
		got, err := eval(c.Meta["dir"], check{"pr", chk.arg, "runs"})
		if err != nil {
			continue // the check's own run already reported it
		}
		var runs prRuns
		if err := json.Unmarshal([]byte(got), &runs); err != nil || runs.Head == "" {
			continue
		}
		key := c.Name + ": " + text
		for _, n := range runs.Passing {
			retries.passed(key, "check "+n)
		}
		var wake []string
		pushes := 0
		for _, n := range runs.Failing {
			p, act := retries.failed(key, "check "+n, runs.Head)
			switch act {
			case "wake":
				wake, pushes = append(wake, fmt.Sprintf("%q", n)), max(pushes, p)
			case "ask":
				ask := fmt.Sprintf("PR %s: check %q still fails after %d pushes (%s), so Prism stopped waking the track for it. Recommend: open the track and decide what to try next.",
					chk.arg, n, p, retries.tried(key, "check "+n))
				if err := st.AddAsk(c.Name, ask); err != nil {
					fmt.Fprintf(errw, "%s: asking about the failing check: %v\n", c.Name, err)
				}
				fmt.Fprintf(out, "%s: pr %s check %q still fails after %d pushes, asked\n", c.Name, chk.arg, n, p)
			}
		}
		if len(wake) == 0 {
			continue
		}
		note := fmt.Sprintf("[ci] pr %s: %s failed on %s; find out why and fix it", chk.arg, strings.Join(wake, ", "), runs.Head[:min(len(runs.Head), 7)])
		if pushes > 0 {
			note += fmt.Sprintf(" (push %d; after %d that still fail, Prism asks Emil instead)", pushes, prRetryLimit)
		}
		fmt.Fprintf(out, "%s: pr %s checks failed, %s\n", c.Name, chk.arg, wakeCheck(c.Name, sid, note, errw))
	}
}
