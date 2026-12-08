package store

import (
	"database/sql"
	"errors"
	"time"
)

// ErrEmils is a send to a session Emil owns: the desk sends only to its own. Emil's own words
// reach a session he took over, as a note of their own (EMI-510).
var ErrEmils = errors.New("the session is Emil's")

// ErrParked is a send to a session whose track is parked: only Emil unparks it.
var ErrParked = errors.New("the track is parked")

// ParkedSession is the name of session id's track when that track is parked, "" otherwise.
func (s *Store) ParkedSession(id string) (track string, err error) {
	err = s.read(func(q querier) error {
		err := q.QueryRow(`SELECT t.name FROM sessions s JOIN tracks t ON t.id = s.track_id WHERE s.id = ? AND t.mode = 'parked'`, id).Scan(&track)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	})
	return track, err
}

// noteFor is the condition, on a messages row m and a sessions row s, under which a held note
// may go to its session: the desk owns the session, or Emil does and the note is his, and its
// track is not parked. A desk note held when Emil took the session over waits until he gives it back.
const noteFor = `((s.owner = 'desk' OR (s.owner = 'emil' AND m.from_kind = 'emil')) AND NOT ` + parkedWhere + `)`

// parkedWhere is the condition, on a sessions row s, that its track is parked: nothing reaches it.
const parkedWhere = `EXISTS (SELECT 1 FROM tracks pt WHERE pt.id = s.track_id AND pt.mode = 'parked')`

// NoteSend is what SendNote did: the note's message id and its whole text, whether the caller
// must deliver it now or it stays held (the session is blocked), and whether the session is busy
// (busyWhere), when the note goes into its running turn as typed input.
type NoteSend struct {
	ID      int64
	Text    string
	Deliver bool
	Busy    bool
}

// noteSep goes between a held note and the text a later send adds to it.
const noteSep = "\n\n"

// busyWhere is the condition, on a sessions row s, under which the watch leaves a held note
// alone: the session works, is blocked, or ended its turn while its subagents still run. A
// background watcher does not count: a recurring wakeup is listed again at every Stop and would
// hold a note for good.
const busyWhere = `(s.status IN ('working', 'blocked') OR EXISTS (
	SELECT 1 FROM session_subagents a WHERE a.session_id = s.id AND a.status = 'working' AND a.agent_id NOT LIKE 'bg:%'))`

// SendNote adds text to the session's one held note, or replaces it, and unless the session is
// blocked, or when now is true, claims the note for delivery: it is stamped delivered before the
// caller types it in or resumes the session, so the hook reads the prompt it brings as the
// desk's. A busy session takes it as typed input, queued until its turn allows, so neither its
// turn nor its subagents stop; a blocked one holds it, since typing would answer its prompt.
// now is for a session the desk or Emil confirmed is stuck.
func (s *Store) SendNote(session, from, text string, replace, now bool) (NoteSend, error) {
	if s.stale {
		return NoteSend{}, ErrStale
	}
	var out NoteSend
	err := s.tx(func(tx *wtx) error {
		var owner string
		var blocked bool
		if err := tx.QueryRow(`SELECT owner, s.status = 'blocked', `+busyWhere+` FROM sessions s WHERE id = ?`, session).Scan(&owner, &blocked, &out.Busy); err != nil {
			return err
		}
		if owner != "desk" && (owner != "emil" || from != "emil") {
			return ErrEmils
		}
		var parked bool
		if err := tx.QueryRow(`SELECT `+parkedWhere+` FROM sessions s WHERE id = ?`, session).Scan(&parked); err != nil {
			return err
		}
		if parked {
			return ErrParked
		}
		at := fmtTime(s.now())
		var held string
		err := tx.QueryRow(`SELECT m.id, m.text FROM messages m JOIN sessions s ON s.id = m.session_id
			WHERE m.session_id = ? AND m.kind = 'note' AND m.held = 1 AND m.delivered_at IS NULL AND `+noteFor+`
			ORDER BY m.id LIMIT 1`, session).Scan(&out.ID, &held)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			res, err := tx.Exec(`INSERT INTO messages (session_id, from_kind, kind, text, created_at, held) VALUES (?, ?, 'note', ?, ?, 1)`,
				session, from, text, at)
			if err != nil {
				return err
			}
			if out.ID, err = res.LastInsertId(); err != nil {
				return err
			}
			out.Text = text
		case err != nil:
			return err
		default:
			out.Text = text
			if !replace {
				out.Text = held + noteSep + text
			}
			if _, err := tx.Exec(`UPDATE messages SET text = ?, from_kind = ? WHERE id = ?`, out.Text, from, out.ID); err != nil {
				return err
			}
		}
		if blocked && !now {
			return nil
		}
		out.Deliver = true
		if _, err = tx.Exec(`UPDATE messages SET held = 0, delivered_at = ? WHERE id = ?`, at, out.ID); err != nil {
			return err
		}
		return stampNoteAnswers(tx, session, at)
	})
	return out, err
}

// heldAnswers is the condition, on a questions row q, under which an answer waits in a held note
// of a desk-owned session on q's track: an answer to a track agent's question that went to the
// note while the session was busy is recorded with delivered_at empty, and the note carries it.
const heldAnswers = `EXISTS (SELECT 1 FROM messages m JOIN sessions s ON s.id = m.session_id
	WHERE s.track_id = q.track_id AND m.kind = 'note' AND m.held = 1 AND m.delivered_at IS NULL AND ` + noteFor + `)`

// stampNoteAnswers stamps delivered_at at on the answers a note to session carried: the answered,
// undelivered answers to its track agent's questions, recorded at or before at. A held note is the
// only way such an answer waits for a desk-owned session (QueuedAnswers leaves them out), so
// delivered_at means the session got the answer, not that it was recorded (EMI-526).
func stampNoteAnswers(tx *wtx, session, at string) error {
	_, err := tx.Exec(`UPDATE questions SET delivered_at = ? WHERE from_kind = 'agent' AND answered_at IS NOT NULL
		AND delivered_at IS NULL AND answered_at <= ? AND track_id = (SELECT track_id FROM sessions WHERE id = ?)`, at, at, session)
	return err
}

// ClaimNoteAtStop claims the held note of session at its Stop when the session's subagents still
// run, which keeps the watch from delivering it (busyWhere): the Stop hook hands the text to the
// session as the reason to go on, so the session takes it in its own process and its subagents
// keep running. ok is false when there is no such note (EMI-526: an answer held behind a
// subagent never reached a session that went on taking turns).
func (s *Store) ClaimNoteAtStop(session string) (n HeldNote, ok bool, err error) {
	if s.stale {
		return n, false, ErrStale
	}
	err = s.tx(func(tx *wtx) error {
		err := tx.QueryRow(`SELECT m.id, m.text FROM messages m JOIN sessions s ON s.id = m.session_id
			WHERE m.session_id = ? AND m.kind = 'note' AND m.held = 1 AND m.delivered_at IS NULL AND `+noteFor+`
			AND EXISTS (SELECT 1 FROM session_subagents a WHERE a.session_id = s.id AND a.status = 'working' AND a.agent_id NOT LIKE 'bg:%')
			ORDER BY m.id LIMIT 1`, session).Scan(&n.ID, &n.Text)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		at := fmtTime(s.now())
		if _, err := tx.Exec(`UPDATE messages SET held = 0, delivered_at = ? WHERE id = ?`, at, n.ID); err != nil {
			return err
		}
		ok = true
		return stampNoteAnswers(tx, session, at)
	})
	return n, ok, err
}

// HeldNote is a note held for a session that is neither working nor blocked now, and that the
// desk owns, or Emil does and the note is his.
type HeldNote struct {
	ID      int64
	Session Session
	Text    string
}

// DeliverableNotes are the held notes that may go to their session (noteFor) once it has
// stopped working.
func (s *Store) DeliverableNotes() ([]HeldNote, error) {
	if s.stale {
		return nil, ErrStale
	}
	list, err := s.sessionsWhere(`s.owner IN ('desk', 'emil') AND NOT ` + busyWhere)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	var out []HeldNote
	err = s.read(func(q querier) error {
		for _, x := range list {
			var n HeldNote
			err := q.QueryRow(`SELECT m.id, m.text FROM messages m JOIN sessions s ON s.id = m.session_id
				WHERE m.session_id = ? AND m.kind = 'note' AND m.held = 1 AND m.delivered_at IS NULL AND `+noteFor+`
				ORDER BY m.id LIMIT 1`, x.ID).Scan(&n.ID, &n.Text)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			n.Session = x
			out = append(out, n)
		}
		return nil
	})
	return out, err
}

// ClaimNote stamps a held note delivered, false when another process claimed it first or the
// note may no longer go to its session (noteFor), as when Emil took a desk session over.
func (s *Store) ClaimNote(id int64) (bool, error) {
	var n int64
	err := s.tx(func(tx *wtx) error {
		at := fmtTime(s.now())
		res, err := tx.Exec(`UPDATE messages SET held = 0, delivered_at = ? WHERE id = ? AND held = 1 AND delivered_at IS NULL
			AND EXISTS (SELECT 1 FROM messages m JOIN sessions s ON s.id = m.session_id WHERE m.id = messages.id AND `+noteFor+`)`,
			at, id)
		if err == nil {
			n, err = res.RowsAffected()
		}
		if err != nil || n != 1 {
			return err
		}
		var session string
		if err := tx.QueryRow(`SELECT session_id FROM messages WHERE id = ?`, id).Scan(&session); err != nil {
			return err
		}
		return stampNoteAnswers(tx, session, at)
	})
	return n == 1, err
}

// ReleaseNote holds a claimed note again, after its delivery failed, with the text of any note
// held for the session since added after it, so the session keeps one held note. On a session
// Emil owns only his own later note joins it: a desk note there waits for him to give it back.
func (s *Store) ReleaseNote(id int64) error {
	return s.tx(func(tx *wtx) error {
		// The answers the claim stamped were not delivered after all: they wait in the note again.
		if err := unstampNoteAnswers(tx, id); err != nil {
			return err
		}
		var session, text string
		if err := tx.QueryRow(`SELECT session_id, text FROM messages WHERE id = ?`, id).Scan(&session, &text); err != nil {
			return err
		}
		var later int64
		var more string
		err := tx.QueryRow(`SELECT m.id, m.text FROM messages m JOIN sessions s ON s.id = m.session_id
			WHERE m.session_id = ? AND m.kind = 'note' AND m.held = 1 AND m.delivered_at IS NULL AND m.id != ? AND `+noteFor+`
			ORDER BY m.id LIMIT 1`, session, id).Scan(&later, &more)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return err
		default:
			text += noteSep + more
			if _, err := tx.Exec(`DELETE FROM messages WHERE id = ?`, later); err != nil {
				return err
			}
		}
		_, err = tx.Exec(`UPDATE messages SET held = 1, delivered_at = NULL, text = ? WHERE id = ?`, text, id)
		return err
	})
}

// MoveNote holds a claimed note again for session to, so it goes in at that session's next stop.
// The answers the claim stamped wait in it again, so their stamps go too.
func (s *Store) MoveNote(id int64, to string) error {
	if s.stale {
		return ErrStale
	}
	return s.tx(func(tx *wtx) error {
		if err := unstampNoteAnswers(tx, id); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE messages SET session_id = ?, held = 1, delivered_at = NULL WHERE id = ?`, to, id)
		return err
	})
}

// unstampNoteAnswers takes back the delivered stamps the claim of note id gave its answers.
func unstampNoteAnswers(tx *wtx, id int64) error {
	var session string
	var claimed sql.NullString
	if err := tx.QueryRow(`SELECT session_id, delivered_at FROM messages WHERE id = ?`, id).Scan(&session, &claimed); err != nil {
		return err
	}
	if !claimed.Valid {
		return nil
	}
	_, err := tx.Exec(`UPDATE questions SET delivered_at = NULL WHERE from_kind = 'agent' AND delivered_at = ?
		AND track_id = (SELECT track_id FROM sessions WHERE id = ?)`, claimed.String, session)
	return err
}

// DropNote deletes the held note of a session the desk owns, by hand, and logs it; n is how many
// notes it removed (0 when none was held). A claimed or delivered note stays.
func (s *Store) DropNote(session string) (n int, err error) {
	if s.stale {
		return 0, ErrStale
	}
	err = s.tx(func(tx *wtx) error {
		var owner string
		if err := tx.QueryRow(`SELECT owner FROM sessions WHERE id = ?`, session).Scan(&owner); err != nil {
			return err
		}
		if owner != "desk" {
			return ErrEmils
		}
		n, err = dropHeld(tx, `session_id = ?`, s.now(), "drop", session)
		return err
	})
	return n, err
}

// dropHeld deletes the held notes that where selects, and logs one note_drop event per track
// with kind why; a session with no track logs one with no track.
func dropHeld(tx *wtx, where string, at time.Time, why string, args ...any) (int, error) {
	rows, err := tx.Query(`SELECT m.id, COALESCE(t.id, 0), COALESCE(t.name, ''), length(m.text) FROM messages m
		JOIN sessions s ON s.id = m.session_id LEFT JOIN tracks t ON t.id = s.track_id
		WHERE m.kind = 'note' AND m.held = 1 AND m.delivered_at IS NULL AND m.`+where, args...)
	if err != nil {
		return 0, err
	}
	var ids []int64
	var evs []Event
	for rows.Next() {
		var id int64
		e := Event{At: at, Event: "note_drop", Kind: why}
		if err := rows.Scan(&id, &e.TrackID, &e.TrackName, &e.Len); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
		evs = append(evs, e)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	for i, id := range ids {
		if _, err := tx.Exec(`DELETE FROM messages WHERE id = ?`, id); err != nil {
			return 0, err
		}
		if err := logEvent(tx, evs[i]); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}

// DropClosedNotes deletes the held notes of sessions whose track is closed, which no session
// takes: delivering one fails at every stop. It returns how many it removed.
func (s *Store) DropClosedNotes() (n int, err error) {
	if s.stale {
		return 0, ErrStale
	}
	err = s.tx(func(tx *wtx) error {
		n, err = dropHeld(tx, `session_id IN (SELECT s.id FROM sessions s JOIN tracks t ON t.id = s.track_id
			WHERE s.owner = 'desk' AND t.closed_at IS NOT NULL)`, s.now(), "closed")
		return err
	})
	return n, err
}

// NotedSessions are the sessions a note was delivered to at or after since: delivering stops
// and resumes them. A session's first note is its start prompt, which stopped nothing.
func (s *Store) NotedSessions(since time.Time) (map[string]bool, error) {
	out := map[string]bool{}
	err := s.read(func(q querier) error {
		rows, err := q.Query(`SELECT DISTINCT session_id FROM messages WHERE kind = 'note' AND delivered_at >= ?
			AND id > (SELECT min(f.id) FROM messages f WHERE f.session_id = messages.session_id AND f.kind = 'note')`, fmtTime(since))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			out[id] = true
		}
		return rows.Err()
	})
	return out, err
}
