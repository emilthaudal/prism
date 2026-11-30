package tracks

import (
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

// finishedCloseAsk is the ask tracks check puts on one of Emil's own tracks that sits finished
// (EMI-516). The desk hears of its own finished tracks from its watch instead (idleSignals).
const finishedCloseAsk = "Close this track? Every milestone is met and its session has sat idle since. Recommend: yes, unless something is left."

// askFinishedTracks gives each of Emil's tracks whose milestones are all met, with no open ask,
// no check and a session idle for stuckAfter with nothing in flight, a "Close this track?" ask.
// Once per finish: a close ask added since the last milestone was met, answered or not, holds it.
func askFinishedTracks(st *store.Store, dry bool, out, errw io.Writer) {
	views, err := st.LiveTracks()
	if err != nil {
		fmt.Fprintf(errw, "finished tracks: %v\n", err)
		return
	}
	ms, err := st.AllMilestones()
	if err != nil {
		fmt.Fprintf(errw, "finished tracks: %v\n", err)
		return
	}
	sessions, err := st.Sessions()
	if err != nil {
		fmt.Fprintf(errw, "finished tracks: %v\n", err)
		return
	}
	agents, err := st.Subagents()
	if err != nil {
		fmt.Fprintf(errw, "finished tracks: %v\n", err)
		return
	}
	watchers, err := st.Watching()
	if err != nil {
		fmt.Fprintf(errw, "finished tracks: %v\n", err)
		return
	}
	agents = append(agents, watchers...)
	loops := activeLoops()
	now := time.Now()
	for _, v := range views {
		t := v.Track
		if t.Mode == "parked" || len(v.Asks) > 0 || t.Check != "" || cardOf(v).Meta["parent"] != "" {
			continue
		}
		if _, ok := loops[t.Name]; ok {
			continue
		}
		met, ok := allMet(ms[t.ID])
		if !ok || !idleEmilTrack(t.ID, sessions, agents, now) {
			continue
		}
		asked, err := st.AskedSince(t.ID, "Close this track?", met)
		if err != nil {
			fmt.Fprintf(errw, "%s: finished: %v\n", t.Name, err)
			continue
		}
		if asked {
			continue
		}
		if dry {
			fmt.Fprintf(out, "%s: every milestone met and idle, would ask to close\n", t.Name)
			continue
		}
		if err := st.AddAsk(t.Name, finishedCloseAsk); err != nil {
			fmt.Fprintf(errw, "%s: finished: %v\n", t.Name, err)
			continue
		}
		fmt.Fprintf(out, "%s: every milestone met and idle, asked to close\n", t.Name)
	}
}

// allMet is when the last of ms was met, and false when there are none or one is still open.
func allMet(ms []store.Milestone) (time.Time, bool) {
	var last time.Time
	for _, m := range ms {
		if !m.Done() {
			return time.Time{}, false
		}
		if m.ReachedAt.After(last) {
			last = m.ReachedAt
		}
	}
	return last, len(ms) > 0
}

// idleEmilTrack is true when the track's newest session is Emil's, has sat for stuckAfter, and
// none of its sessions is working, blocked, or has a subagent or background watcher in flight.
// A track with no session is left alone, and so is one the desk runs: the desk hears of it.
func idleEmilTrack(id int64, sessions []store.Session, agents []store.Subagent, now time.Time) bool {
	var newest *store.Session
	for i, s := range sessions {
		if s.TrackID != id {
			continue
		}
		if s.Host != "stopped" && (s.Status == "working" || s.Status == "blocked") {
			return false
		}
		if slices.ContainsFunc(agents, func(a store.Subagent) bool { return a.Session == s.ID && a.Status == "working" }) {
			return false
		}
		if newest == nil || s.UpdatedAt.After(newest.UpdatedAt) {
			newest = &sessions[i]
		}
	}
	return newest != nil && newest.Owner != "desk" && now.Sub(newest.UpdatedAt) >= stuckAfter
}
