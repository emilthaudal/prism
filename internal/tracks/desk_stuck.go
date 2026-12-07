package tracks

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

// stuckAfter is how long a desk session may sit done before the watch reads its card for a wait
// nothing will end or a goal already met (EMI-511). A var so tests can make it zero.
var stuckAfter = 3 * time.Minute

// waitWords spots a where: line that says the track waits or will try again later.
var waitWords = regexp.MustCompile(`(?i)\b(wait(s|ing)?|retry|retrying|check(ing)? (back|again))\b`)

// idleSignal reads the card of a track whose session sits done with no live subagent, and says
// what the desk should hear: "stuck" when it waits on something with no check to wake it,
// "finished" when every milestone is met. An open ask or a check is already someone's to act
// on, so neither says anything then.
func idleSignal(v store.View, ms []store.Milestone) (reason, detail string) {
	t := v.Track
	// A parked track is Emil's deliberate stop: nothing about it is the desk's to chase.
	if t.Mode == "parked" || len(v.Asks) > 0 {
		return "", ""
	}
	// A check that errors every run wakes nothing, so it reads as no check (EMI-543).
	failing := false
	if c := strings.TrimSpace(t.Check); c != "" {
		if loadCheckErrors()[t.Name+": "+c].Count < checkErrorLimit {
			return "", ""
		}
		failing = true
	}
	if len(ms) > 0 && !slices.ContainsFunc(ms, func(m store.Milestone) bool { return !m.Done() }) {
		return "finished", "every milestone is met and its session is idle: finish it, or tell it what is left"
	}
	if w := oneLine(t.WaitingOn); w != "" {
		return "stuck", fmt.Sprintf("waits on %q with %s and no live agent to wake it", w, noWake(failing))
	}
	first, _, _ := strings.Cut(strings.TrimSpace(t.Where), "\n")
	if waitWords.MatchString(first) {
		return "stuck", fmt.Sprintf("says %q with %s and no live agent to wake it", oneLine(first), noWake(failing))
	}
	return "", ""
}

// newestPerTrack is the id of each track's most recently updated session.
func newestPerTrack(list []store.Session) map[int64]string {
	out, at := map[int64]string{}, map[int64]time.Time{}
	for _, s := range list {
		if s.TrackID != 0 && (out[s.TrackID] == "" || s.UpdatedAt.After(at[s.TrackID])) {
			out[s.TrackID], at[s.TrackID] = s.ID, s.UpdatedAt
		}
	}
	return out
}

func noWake(failing bool) string {
	if failing {
		return "a check that keeps erroring"
	}
	return "no check"
}

// idleSignals is the stuck and finished lines for the desk's sessions that have sat done for
// stuckAfter, each once per turn: seen keeps the turn it was said for. Unlike the other events,
// the first poll prints them too: a desk that restarts would otherwise never hear of a track
// that got stuck before it.
func idleSignals(list []store.Session, agents []store.Subagent, asking, reported map[string]bool, seen map[string]deskSeen, self string, now time.Time) ([]deskEvent, error) {
	var due []store.Session
	// A loop's session sits done between its rounds and through a pause; the loop wakes it, and
	// its own restart recovery must keep the session's done line (loop.go stalledLoopEvents).
	loops := activeLoops()
	newest := newestPerTrack(list)
	for _, s := range list {
		if l, ok := loops[s.Track]; ok && l.owns(s.ID) {
			continue
		}
		// Only a track's newest session speaks for it: its earlier, ended runs sit done too, and
		// each said the same "stuck" line at once (as-1668-finish had five, 7 Dec).
		if newest[s.TrackID] != s.ID {
			continue
		}
		if s.ID == self || s.Owner != "desk" || s.Status != "done" || s.TrackID == 0 ||
			asking[s.ID] || reported[s.ID] || now.Sub(s.UpdatedAt) < stuckAfter ||
			slices.ContainsFunc(agents, func(a store.Subagent) bool { return a.Session == s.ID && a.Status == "working" }) {
			continue
		}
		due = append(due, s)
	}
	if len(due) == 0 {
		return nil, nil
	}
	var (
		views    []store.View
		ms       map[int64][]store.Milestone
		watchers []store.Subagent
	)
	if err := withBareStore(func(st *store.Store) (err error) {
		if views, err = st.LiveTracks(); err != nil {
			return err
		}
		if watchers, err = st.Watching(); err != nil {
			return err
		}
		ms, err = st.AllMilestones()
		return err
	}); err != nil {
		return nil, err
	}
	var out []deskEvent
	for _, s := range due {
		// A background shell, Monitor or wakeup still in flight wakes the session when it ends.
		if slices.ContainsFunc(watchers, func(a store.Subagent) bool { return a.Session == s.ID }) {
			continue
		}
		i := slices.IndexFunc(views, func(v store.View) bool { return v.Track.ID == s.TrackID })
		if i < 0 {
			continue
		}
		reason, detail := idleSignal(views[i], ms[s.TrackID])
		if reason == "" {
			continue
		}
		key := reason + "@" + s.UpdatedAt.UTC().Format(time.RFC3339Nano)
		cur := seen[s.ID]
		if cur.flagged == key {
			continue
		}
		cur.flagged = key
		seen[s.ID] = cur
		label := sessionLabel(s.Track, s.Name, s.ID)
		out = append(out, deskEvent{line: label + " " + reason + ": " + detail, session: s.ID, outcome: reason, text: detail, track: s.Track})
	}
	return out, nil
}
