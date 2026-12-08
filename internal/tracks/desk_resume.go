package tracks

import (
	"fmt"
	"slices"

	"github.com/emilthaudal/prism/internal/store"
)

// resumeTries is how many watches try to bring one death back: a second try covers a login
// that expired, which the first resume's claude call fails on (EMI-544).
const resumeTries = 2

// resumeDead resumes every desk session that ended in error or exited while its track is open
// and not parked, and returns a line for the desk per session, by a row from the system that
// tells it to carry on. A session with rows waiting is woken by those. Tries are counted per session, not per death: a resumed session that
// dies again in its turn gets a new update time, and must not restart claude in a loop.
func (r *deskRunner) resumeDead() []string {
	var list []store.Session
	var closed []store.Session
	err := withBareStore(func(st *store.Store) (err error) {
		if list, err = st.DeskSessions(); err != nil {
			return err
		}
		closed, err = st.ClosedTrackSessions()
		return err
	})
	if err != nil {
		r.logf("looking for dead sessions: %v", err)
		return nil
	}
	var lines []string
	for _, s := range list {
		// A turn a restart cut off waits for the desk to send again (stream_host.go).
		if s.Owner != "desk" || s.Track == "" || s.Status != "error" || s.WaitingFor == interruptedWhy ||
			slices.ContainsFunc(closed, func(c store.Session) bool { return c.ID == s.ID }) || hasPending(s.ID) {
			continue
		}
		if c, err := loadCard(s.Track); err != nil || c.mode() == "parked" {
			continue
		}
		key, done := "resume:"+s.ID, "resumed:"+s.ID+":"+s.UpdatedAt.String()
		r.mu.Lock()
		if r.tries == nil {
			r.tries = map[string]int{}
		}
		if r.tries[done] > 0 || r.tries[key] >= resumeTries {
			r.mu.Unlock()
			continue
		}
		r.tries[key]++
		n := r.tries[key]
		r.mu.Unlock()
		label := sessionLabel(s.Track, s.Name, s.ID)
		why := oneLine(s.WaitingFor)
		if why == "" {
			why = "no reason recorded"
		}
		if _, err := postTo(s, "system", "note", "Your session ended early ("+why+"). Carry on where you left off.", nil); err != nil {
			lines = append(lines, fmt.Sprintf("%s ended in error (%s) and could not be resumed (try %d of %d): %s", label, why, n, resumeTries, oneLine(err.Error())))
			continue
		}
		r.mu.Lock()
		r.tries[done] = 1
		r.mu.Unlock()
		lines = append(lines, fmt.Sprintf("%s ended in error (%s): resumed it", label, why))
	}
	return lines
}
