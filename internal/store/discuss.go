package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// discussSchema is the schema from which a question can be discussed: discussing_at is set from
// Discuss to the hand back of its track's session, also when the question closes meanwhile.
const discussSchema = 22

// discussEvent is the events row of a discussion: kind "start" when it starts, and "said" for each
// thing Emil types in it.
const discussEvent = "discuss"

// closedByDiscussed is what closes the ask behind a decision Emil discussed.
const closedByDiscussed = "discussed"

// discussedMax is how much of the session's last reply a discussed decision keeps as its note.
const discussedMax = 400

var (
	// ErrDiscussing refuses what would reach a track while Emil discusses a decision on it.
	ErrDiscussing = errors.New("Emil is discussing a decision with this track: hand it back first")
	// ErrNotDiscussable is a question with no agent to discuss it with: a permission prompt, a
	// confirm page, or one the desk or a check raised.
	ErrNotDiscussable = errors.New("only a question from a track's card can be discussed")
)

func (q Question) Discussing() bool { return !q.DiscussingAt.IsZero() }

// Discussable is whether q came from a track's card, so there is an agent to discuss it with.
func (q Question) Discussable() bool { return q.From == "agent" && q.AskID != 0 && q.TrackID != 0 }

// discussing is the question Emil discusses with track trackID, ok false for none.
func discussing(q querier, trackID int64) (out Question, ok bool, err error) {
	list, err := queryQuestions(q, `q.track_id = ? AND q.discussing_at IS NOT NULL`, trackID)
	if err != nil || len(list) == 0 {
		return out, false, err
	}
	return list[len(list)-1], true, nil
}

// Discuss starts Emil's discussion of question id with session, which runs its track: the session
// is his until HandBack, and its own prompts close, since its process ends. Unlike a takeover
// (SetOwner), the track's decisions stay open.
func (s *Store) Discuss(id int64, session string) error {
	return s.tx(func(tx *wtx) error {
		q, err := questionByID(tx, id)
		switch {
		case err != nil:
			return err
		case !q.Open():
			return ErrQuestionClosed
		case !q.Discussable():
			return ErrNotDiscussable
		}
		if _, on, err := discussing(tx, q.TrackID); err != nil || on {
			return errors.Join(err, ErrDiscussing)
		}
		now := fmtTime(s.now())
		res, err := tx.Exec(`UPDATE sessions SET owner = 'emil' WHERE id = ? AND track_id = ?`, session, q.TrackID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNoSession
		}
		if _, err := tx.Exec(`UPDATE questions SET closed_at = ?, answer_text = ? WHERE closed_at IS NULL AND answered_at IS NULL
			AND session_id = ? AND ask_id IS NULL`, now, EmilsNowNote, session); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE questions SET discussing_at = ? WHERE id = ?`, now, id); err != nil {
			return err
		}
		return logEvent(tx, Event{At: s.now(), Event: discussEvent, Kind: "start", TrackID: q.TrackID, Len: int(id)})
	})
}

// saidInDiscussion notes that Emil typed into session while he discusses a decision with it.
func saidInDiscussion(tx *wtx, session string, now time.Time) error {
	var track sql.NullInt64
	if err := tx.QueryRow(`SELECT track_id FROM sessions WHERE id = ?`, session).Scan(&track); err != nil || !track.Valid {
		return err
	}
	q, on, err := discussing(tx, track.Int64)
	if err != nil || !on {
		return err
	}
	return logEvent(tx, Event{At: now, Event: discussEvent, Kind: "said", TrackID: track.Int64, Len: int(q.ID)})
}

// HandBack gives session back to the desk. When it ends a discussion, ok is true and q is the
// discussed question. If Emil typed anything, talked is true: the question and the ask behind it
// close, with the session's last reply as the note, and note(q) goes to the session as a row. If
// he typed nothing, the question is open again as it was.
func (s *Store) HandBack(session string, note func(Question) string) (q Question, talked, ok bool, err error) {
	err = s.tx(func(tx *wtx) error {
		var track sql.NullInt64
		var last string
		err := tx.QueryRow(`SELECT track_id, last_answer FROM sessions WHERE id = ?`, session).Scan(&track, &last)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoSession
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE sessions SET owner = 'desk' WHERE id = ?`, session); err != nil || !track.Valid {
			return err
		}
		if q, ok, err = discussing(tx, track.Int64); err != nil || !ok {
			return err
		}
		if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM events WHERE track_id = ? AND event = ? AND kind = 'said' AND at >= ?)`,
			track.Int64, discussEvent, fmtTime(q.DiscussingAt)).Scan(&talked); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE questions SET discussing_at = NULL WHERE id = ?`, q.ID); err != nil || !talked {
			return err
		}
		now := fmtTime(s.now())
		if q.Open() {
			what := strings.TrimSpace("discussed in Rex: " + clip(oneLineText(last), discussedMax))
			if _, err := tx.Exec(`UPDATE questions SET closed_at = ?, answer_text = ? WHERE id = ?`, now, what, q.ID); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE asks SET closed_at = ?, closed_by = ? WHERE id = ? AND closed_at IS NULL`, now, closedByDiscussed, q.AskID); err != nil {
				return err
			}
			tx.touch(track.Int64)
		}
		_, err = tx.Exec(`INSERT INTO messages (session_id, from_kind, kind, text, created_at) VALUES (?, 'system', 'note', ?, ?)`,
			session, note(q), now)
		return err
	})
	return q, talked, ok, err
}
