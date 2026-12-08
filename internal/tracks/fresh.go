package tracks

import (
	"errors"
	"os"
	"slices"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

const (
	// freshEnv set to "off" keeps a desk session going past its milestones, compacted at
	// trackCompactAt as before EMI-522.
	freshEnv = "TRACKS_FRESH_SESSION"
	// freshStarted joins the watch's line for a session ended for a fresh one: news to the
	// desk, never work for it.
	freshStarted = " reached a milestone, so it goes on in a fresh session as "
)

// freshDue is whether the desk's session s reached a milestone of its track and more remain:
// at its next quiet moment the watch ends it and the track goes on in a fresh session from its
// card, which with the milestones and reports carries the state over. A session Emil owns is
// never ended, and neither is a loop's, whose next run starts from its own prompt. A session a
// newer desk session on its track already replaced is never due again, so a note that lands on it
// later can't start a second fresh session beside the first.
func freshDue(s store.Session) bool {
	if os.Getenv(freshEnv) == "off" || s.Owner != "desk" || s.ParentID == "" || s.Track == "" || s.CreatedAt.IsZero() || isLoopSession(s.ID) {
		return false
	}
	var (
		list []store.Milestone
		desk []store.Session
	)
	if err := withBareStore(func(st *store.Store) (err error) {
		if list, err = st.Milestones(s.Track); err != nil {
			return err
		}
		desk, err = st.DeskSessions()
		return err
	}); err != nil || superseded(desk, s) {
		return false
	}
	reached := slices.ContainsFunc(list, func(m store.Milestone) bool { return m.ReachedAt.After(s.CreatedAt) })
	return reached && slices.ContainsFunc(list, func(m store.Milestone) bool { return !m.Done() })
}

// freshStart ends the desk's session s, which stopped working, starts its track in a fresh
// session from its card, and holds the claimed note id for that session's first stop. When the
// fresh session does not start, the note goes to s as it would have.
func freshStart(s store.Session, id int64, text string) string {
	label := sessionLabel(s.Track, s.Name, s.ID)
	release := func(why error) string {
		if rerr := withBareStore(func(st *store.Store) error { return st.ReleaseNote(id) }); rerr != nil {
			why = errors.Join(why, rerr)
		}
		return "could not end " + label + " for a fresh session, its note stays held: " + oneLine(why.Error())
	}
	if isStream(s.ID) {
		if err := streamClose(s.ID); err != nil {
			return release(err)
		}
	} else {
		if err := runClaude("stop", shortID(s.ID)); err != nil && s.Host != "stopped" {
			return release(err)
		}
		if err := awaitExit(s.ID); err != nil {
			return release(err)
		}
	}
	// Its process is gone, so its row says so before the fresh session binds the track: a stream
	// session has no SessionEnd hook, and a --bg one's can come after the fresh session's bind,
	// which then refuses the track (as-1865: bb43be73 did no work).
	if err := withBareStore(func(st *store.Store) error { return st.MarkStopped([]string{s.ID}, time.Now().Add(time.Second)) }); err != nil {
		return release(err)
	}
	fresh, err := launchDeskSession(bgStart{track: s.Track, dir: s.Cwd, model: s.Model, parent: s.ParentID, prompt: trackPrompt(s.Track)})
	if fresh == "" {
		if derr := deliverNote(s, id, text); derr != nil {
			return release(errors.Join(err, derr))
		}
		return "could not start " + label + " in a fresh session, so its note went to its session: " + oneLine(err.Error())
	}
	line := label + freshStarted + shortID(fresh)
	if err != nil {
		line += ", but: " + oneLine(err.Error())
	}
	if merr := withBareStore(func(st *store.Store) error { return st.MoveNote(id, fresh) }); merr != nil {
		line += "; its note could not move to it: " + oneLine(merr.Error())
	}
	if lerr := withStore(func(st *store.Store) error {
		_, err := st.LogDesk(s.Track, "started", "", "started "+s.Track+" in a fresh session ("+shortID(fresh)+") after a milestone; ended "+shortID(s.ID))
		return err
	}); lerr != nil {
		line += "; not logged: " + oneLine(lerr.Error())
	}
	return line
}

// replacement is the newest desk session that replaced s on its track, as after freshStart.
func replacement(s store.Session) (string, bool) {
	var desk []store.Session
	if s.Owner != "desk" || withBareStore(func(st *store.Store) (err error) { desk, err = st.DeskSessions(); return err }) != nil || !superseded(desk, s) {
		return "", false
	}
	next := s
	for _, x := range desk {
		if x.Track == s.Track && x.ParentID != "" && x.Owner == "desk" && x.CreatedAt.After(next.CreatedAt) {
			next = x
		}
	}
	return next.ID, true
}

// superseded is whether a newer session the desk started runs on s's track, as after freshStart.
func superseded(list []store.Session, s store.Session) bool {
	return s.Track != "" && slices.ContainsFunc(list, func(x store.Session) bool {
		return x.ID != s.ID && x.Track == s.Track && x.ParentID != "" && x.CreatedAt.After(s.CreatedAt)
	})
}
