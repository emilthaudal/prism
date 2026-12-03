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
// and not parked, and returns a line for the desk per session. Sessions a held note will wake
// are left to that delivery. A death is keyed by its last update, so a session that dies again
// gets its own tries.
func (r *deskRunner) resumeDead() []string {
	var list []store.Session
	var closed []store.Session
	var notes []store.HeldNote
	err := withBareStore(func(st *store.Store) (err error) {
		if list, err = st.DeskSessions(); err != nil {
			return err
		}
		if closed, err = st.ClosedTrackSessions(); err != nil {
			return err
		}
		notes, err = st.DeliverableNotes()
		return err
	})
	if err != nil {
		r.logf("looking for dead sessions: %v", err)
		return nil
	}
	var lines []string
	for _, s := range list {
		if s.Owner != "desk" || s.Track == "" || s.Status != "error" ||
			slices.ContainsFunc(closed, func(c store.Session) bool { return c.ID == s.ID }) ||
			slices.ContainsFunc(notes, func(n store.HeldNote) bool { return n.Session.ID == s.ID }) {
			continue
		}
		if c, err := loadCard(s.Track); err != nil || c.mode() == "parked" {
			continue
		}
		key := "resume:" + s.ID + ":" + s.UpdatedAt.String()
		r.mu.Lock()
		if r.tries == nil {
			r.tries = map[string]int{}
		}
		r.tries[key]++
		n := r.tries[key]
		r.mu.Unlock()
		if n > resumeTries {
			continue
		}
		label := sessionLabel(s.Track, s.Name, s.ID)
		why := oneLine(s.WaitingFor)
		if why == "" {
			why = "no reason recorded"
		}
		if err := resumeWith(s, withOrders("Your session ended early ("+why+"). Carry on where you left off.")); err != nil {
			lines = append(lines, fmt.Sprintf("%s ended in error (%s) and could not be resumed (try %d of %d): %s", label, why, n, resumeTries, oneLine(err.Error())))
			continue
		}
		r.mu.Lock()
		r.tries[key] = resumeTries
		r.mu.Unlock()
		lines = append(lines, fmt.Sprintf("%s ended in error (%s): resumed it", label, why))
	}
	return lines
}
