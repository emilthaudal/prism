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

// parkedWhere is the condition, on a sessions row s, that its track is parked: nothing reaches it.
const parkedWhere = `EXISTS (SELECT 1 FROM tracks pt WHERE pt.id = s.track_id AND pt.mode = 'parked')`

// DropPending deletes the rows from the desk and the system that session has not taken yet, and
// logs a note_drop event with kind why: a parked track must not hear the desk once Emil unparks it.
func (s *Store) DropPending(session, why string) (n int, err error) {
	if s.stale {
		return 0, ErrStale
	}
	err = s.tx(func(tx *wtx) error {
		n, err = dropPending(tx, `s.id = ? AND m.from_kind IN ('desk', 'system')`, s.now(), why, session)
		return err
	})
	return n, err
}

// dropPending deletes the rows past their session's cursor that where (on messages m and
// sessions s) selects, and logs one note_drop event per row with kind why.
func dropPending(tx *wtx, where string, at time.Time, why string, args ...any) (int, error) {
	rows, err := tx.Query(`SELECT m.id, COALESCE(t.id, 0), COALESCE(t.name, ''), length(m.text) FROM messages m
		JOIN sessions s ON s.id = m.session_id LEFT JOIN tracks t ON t.id = s.track_id
		WHERE `+pendingWhere+` AND `+where, args...)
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
		if _, err := tx.Exec(`UPDATE questions SET message_id = NULL WHERE message_id = ?`, id); err != nil {
			return 0, err
		}
		if err := logEvent(tx, evs[i]); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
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
