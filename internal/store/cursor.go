package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// cursorSchema is the schema from which a session has a cursor: what it gets from the desk,
// Emil and the system is a messages row, and a row is delivered once the session's cursor, the
// id of the last row it took in, has passed it. An answer's delivered_at follows its row.
const cursorSchema = 19

// backfillCursors puts each session's cursor past the rows it already got.
const backfillCursors = `UPDATE sessions SET cursor = COALESCE((SELECT max(m.id) FROM messages m
	WHERE m.session_id = sessions.id AND m.kind IN ('note', 'answer') AND m.delivered_at IS NOT NULL), 0)`

// pendingWhere is the condition, on a messages row m and its sessions row s, that the row waits
// for its session: a note or answer from the desk, Emil or the system past the cursor.
const pendingWhere = `m.kind IN ('note', 'answer') AND m.from_kind IN ('desk', 'emil', 'system') AND m.id > s.cursor`

// Message is a row a session takes in from its cursor on.
type Message struct {
	ID         int64
	Session    string
	From, Kind string
	Text       string
}

// Post adds a row for session from from (desk, emil or system): a note, or an answer that carries
// the answers to questions. It goes to the newest running desk session on the track when a newer
// one replaced session. The desk writes only to its own sessions, and Emil to his and the desk's;
// nothing is written to a parked track.
func (s *Store) Post(session, from, kind, text string, questions []int64) (Message, error) {
	if s.stale {
		return Message{}, ErrStale
	}
	m := Message{Session: session, From: from, Kind: kind, Text: text}
	err := s.tx(func(tx *wtx) error {
		var owner string
		var trackID sql.NullInt64
		var parked bool
		if err := tx.QueryRow(`SELECT owner, track_id, `+parkedWhere+` FROM sessions s WHERE id = ?`, session).Scan(&owner, &trackID, &parked); err != nil {
			return err
		}
		if owner != "desk" && from != "emil" {
			// A check or review on a track Emil discusses a decision with waits for the hand back.
			on := false
			if from == "system" && trackID.Valid {
				var err error
				if _, on, err = discussing(tx, trackID.Int64); err != nil {
					return err
				}
			}
			if !on {
				return ErrEmils
			}
		}
		if parked {
			return ErrParked
		}
		if owner == "desk" && trackID.Valid {
			var next string
			err := tx.QueryRow(`SELECT n.id FROM sessions n, sessions o WHERE o.id = ? AND n.track_id = o.track_id AND n.owner = 'desk'
				AND n.host != 'stopped' AND n.created_at > o.created_at ORDER BY n.created_at DESC LIMIT 1`, session).Scan(&next)
			switch {
			case err == nil:
				m.Session = next
			case !errors.Is(err, sql.ErrNoRows):
				return err
			}
		}
		at := s.now()
		res, err := tx.Exec(`INSERT INTO messages (session_id, from_kind, kind, text, created_at) VALUES (?, ?, ?, ?, ?)`,
			m.Session, from, kind, text, fmtTime(at))
		if err != nil {
			return err
		}
		if m.ID, err = res.LastInsertId(); err != nil {
			return err
		}
		for _, q := range questions {
			if _, err := tx.Exec(`UPDATE questions SET message_id = ? WHERE id = ?`, m.ID, q); err != nil {
				return err
			}
		}
		if from == "emil" && trackID.Valid {
			return logEvent(tx, Event{At: at, Event: "note", Kind: "emil", TrackID: trackID.Int64, Len: len(text)})
		}
		return nil
	})
	return m, err
}

// Pending are the rows session has not taken in yet, oldest first: none while its track is parked
// or closed, or while Emil has a desk session and the row is not his.
func (s *Store) Pending(session string) ([]Message, error) {
	if s.stale {
		return nil, ErrStale
	}
	var out []Message
	err := s.read(func(q querier) error {
		rows, err := q.Query(`SELECT m.id, m.session_id, m.from_kind, m.kind, m.text FROM messages m JOIN sessions s ON s.id = m.session_id
			WHERE m.session_id = ? AND `+pendingWhere+` AND (s.owner = 'desk' OR m.from_kind = 'emil') AND NOT `+parkedWhere+`
			AND NOT EXISTS (SELECT 1 FROM tracks ct WHERE ct.id = s.track_id AND ct.closed_at IS NOT NULL)
			ORDER BY m.id`, session)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var m Message
			if err := rows.Scan(&m.ID, &m.Session, &m.From, &m.Kind, &m.Text); err != nil {
				return err
			}
			out = append(out, m)
		}
		return rows.Err()
	})
	return out, err
}

// Advance moves session's cursor to upto, the row it just took in: every row up to it is
// delivered now, and so are the answers those rows carry. A cursor never moves back.
func (s *Store) Advance(session string, upto int64) error {
	if s.stale {
		return ErrStale
	}
	return s.tx(func(tx *wtx) error {
		res, err := tx.Exec(`UPDATE sessions SET cursor = ? WHERE id = ? AND cursor < ?`, upto, session, upto)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		at := fmtTime(s.now())
		if _, err := tx.Exec(`UPDATE questions SET delivered_at = ? WHERE delivered_at IS NULL AND message_id IN
			(SELECT id FROM messages WHERE session_id = ? AND id <= ? AND delivered_at IS NULL)`, at, session, upto); err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE messages SET delivered_at = ? WHERE session_id = ? AND id <= ? AND delivered_at IS NULL
			AND kind IN ('note', 'answer')`, at, session, upto)
		return err
	})
}

// Cursor is the id of the last row session took in.
func (s *Store) Cursor(session string) (int64, error) {
	var c int64
	err := s.read(func(q querier) error {
		return q.QueryRow(`SELECT cursor FROM sessions WHERE id = ?`, session).Scan(&c)
	})
	return c, err
}

// carryOver gives session, which starts on track trackID, the rows the track's earlier sessions
// never took in: each is written again for it, after its start prompt, with the answers it
// carries, and the old row goes.
func carryOver(tx *wtx, trackID int64, session string) error {
	rows, err := tx.Query(`SELECT m.id, m.from_kind, m.kind, m.text, m.created_at FROM messages m JOIN sessions s ON s.id = m.session_id
		WHERE s.track_id = ? AND s.id != ? AND `+pendingWhere+` ORDER BY m.id`, trackID, session)
	if err != nil {
		return err
	}
	type row struct {
		id                   int64
		from, kind, text, at string
	}
	var list []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.from, &r.kind, &r.text, &r.at); err != nil {
			rows.Close()
			return err
		}
		list = append(list, r)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, r := range list {
		res, err := tx.Exec(`INSERT INTO messages (session_id, from_kind, kind, text, created_at) VALUES (?, ?, ?, ?, ?)`,
			session, r.from, r.kind, r.text, r.at)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE questions SET message_id = ? WHERE message_id = ?`, id, r.id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM messages WHERE id = ?`, r.id); err != nil {
			return err
		}
	}
	return nil
}

// EmilSaid is something Emil said on a track: an answer to one of its questions, or a note.
type EmilSaid struct {
	Seq  int64
	What string
}

// Seq is the newest event id: what a desk that read the database now has seen.
func (s *Store) Seq() (int64, error) {
	var n sql.NullInt64
	err := s.read(func(q querier) error { return q.QueryRow(`SELECT max(id) FROM events`).Scan(&n) })
	return n.Int64, err
}

// EmilSince is what Emil said on track after event seq, newest first: his answers to its
// questions and his notes to its sessions, each from the event that recorded it.
func (s *Store) EmilSince(track string, seq int64) ([]EmilSaid, error) {
	var out []EmilSaid
	err := s.read(func(q querier) error {
		r, err := resolve(q, track)
		if err != nil {
			return err
		}
		rows, err := q.Query(`SELECT e.id, e.event, e.at, COALESCE(e.len, 0) FROM events e
			WHERE e.track_id = ? AND e.id > ? AND e.kind = 'emil' AND e.event IN ('decide', 'note') ORDER BY e.id DESC`, r.Track.ID, seq)
		if err != nil {
			return err
		}
		type ev struct {
			id    int64
			event string
			at    string
			ref   int64
		}
		var evs []ev
		for rows.Next() {
			var e ev
			if err := rows.Scan(&e.id, &e.event, &e.at, &e.ref); err != nil {
				rows.Close()
				return err
			}
			evs = append(evs, e)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, e := range evs {
			what := ""
			if e.event == "decide" {
				qq, err := questionByID(q, e.ref)
				if err != nil {
					return err
				}
				what = fmt.Sprintf("D%d %q: %s", qq.ID, clip(oneLineText(qq.Question), quoteLen), qq.Answer())
			} else {
				var text string
				err := q.QueryRow(`SELECT m.text FROM messages m JOIN sessions s ON s.id = m.session_id WHERE s.track_id = ?
					AND m.from_kind = 'emil' AND m.created_at = ? ORDER BY m.id DESC LIMIT 1`, r.Track.ID, e.at).Scan(&text)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				}
				what = "a note: " + clip(oneLineText(text), quoteLen)
			}
			out = append(out, EmilSaid{Seq: e.id, What: what})
		}
		return nil
	})
	return out, err
}

// quoteLen is how much of a question or note a refusal quotes.
const quoteLen = 120

func oneLineText(s string) string { return strings.Join(strings.Fields(s), " ") }

// Senders maps the text of each note and answer written for session, trimmed, to who wrote it
// (desk, emil or system), so its transcript can say who sent each prompt.
func (s *Store) Senders(session string) (map[string]string, error) {
	if s.stale {
		return nil, ErrStale
	}
	out := map[string]string{}
	err := s.read(func(q querier) error {
		rows, err := q.Query(`SELECT from_kind, text FROM messages WHERE session_id = ? AND kind IN ('note', 'answer') ORDER BY id`, session)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var from, text string
			if err := rows.Scan(&from, &text); err != nil {
				return err
			}
			out[strings.TrimSpace(text)] = from
		}
		return rows.Err()
	})
	return out, err
}
