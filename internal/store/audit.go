package store

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

// AuditLog is what tracks audit reads: every question, message, session, track and the events
// that change a track's mode, as stored.
type AuditLog struct {
	Tracks    []AuditTrack
	Sessions  []AuditSession
	Questions []Question
	// QuestionRow is the messages row that carries each answered question, from schema 19 on.
	QuestionRow map[int64]int64
	Messages    []AuditMessage
	Events      []AuditEvent
	// Conversation is the desk chat: Emil's messages, the desk's replies and reports.
	Conversation []Entry
	// Newest is the time of the newest row read, the end of the log.
	Newest time.Time
	// Milestones are each track's list in order, and MilestoneEvents the logged sets, ticks and unticks.
	Milestones      map[int64][]AuditMilestone
	MilestoneEvents []AuditEvent
}

type AuditMilestone struct {
	Title     string
	ReachedAt time.Time
}

type AuditTrack struct {
	ID                             int64
	Name, Mode, CheckText, Waiting string
	ClosedAt                       time.Time
	// CreatedAt and UpdatedAt are the card's: UpdatedAt is its last write of any kind.
	CreatedAt, UpdatedAt time.Time
}

type AuditSession struct {
	ID, Owner, Host, Status string
	TrackID                 int64
	// Cursor is the id of the last row the session took in.
	Cursor                        int64
	CreatedAt, UpdatedAt, EndedAt time.Time
}

type AuditMessage struct {
	ID                     int64
	Session, From, Kind    string
	Text                   string
	Held                   bool
	CreatedAt, DeliveredAt time.Time
}

// AuditEvent is a mode, close or open event.
type AuditEvent struct {
	ID          int64
	At          time.Time
	Event, Kind string
	TrackID     int64
}

// ReadAudit opens the database at path read-only and reads the AuditLog. It never migrates or
// writes: an older schema fails on a missing column instead.
func ReadAudit(path string) (AuditLog, error) {
	var log AuditLog
	abs, err := filepath.Abs(path)
	if err != nil {
		return log, err
	}
	if _, err := os.Stat(abs); err != nil {
		return log, err
	}
	q := url.Values{}
	q.Set("mode", "ro")
	q.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", DefaultBusyTimeout.Milliseconds()))
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: abs, RawQuery: q.Encode()}).String())
	if err != nil {
		return log, err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return log, err
	}
	defer tx.Rollback()

	if log.Questions, err = queryQuestions(tx, "1 = 1"); err != nil {
		return log, err
	}
	log.QuestionRow = map[int64]int64{}
	err = eachRow(tx, `SELECT id, message_id FROM questions WHERE message_id IS NOT NULL`, func(r *sql.Rows) error {
		var q, m int64
		if err := r.Scan(&q, &m); err != nil {
			return err
		}
		log.QuestionRow[q] = m
		return nil
	})
	if err != nil {
		return log, err
	}
	err = eachRow(tx, `SELECT id, name, mode, check_text, waiting_on, closed_at, created_at, updated_at FROM tracks`, func(r *sql.Rows) error {
		var t AuditTrack
		var closed, created, updated sql.NullString
		if err := r.Scan(&t.ID, &t.Name, &t.Mode, &t.CheckText, &t.Waiting, &closed, &created, &updated); err != nil {
			return err
		}
		log.Tracks = append(log.Tracks, t)
		last := &log.Tracks[len(log.Tracks)-1]
		return parseTimes(closed, &last.ClosedAt, created, &last.CreatedAt, updated, &last.UpdatedAt)
	})
	if err != nil {
		return log, err
	}
	err = eachRow(tx, `SELECT id, COALESCE(track_id, 0), owner, host, status, cursor, created_at, updated_at, ended_at FROM sessions ORDER BY created_at`, func(r *sql.Rows) error {
		var s AuditSession
		var created, updated, ended sql.NullString
		if err := r.Scan(&s.ID, &s.TrackID, &s.Owner, &s.Host, &s.Status, &s.Cursor, &created, &updated, &ended); err != nil {
			return err
		}
		if err := parseTimes(created, &s.CreatedAt, updated, &s.UpdatedAt, ended, &s.EndedAt); err != nil {
			return err
		}
		log.Sessions = append(log.Sessions, s)
		return nil
	})
	if err != nil {
		return log, err
	}
	err = eachRow(tx, `SELECT id, session_id, from_kind, kind, text, held, created_at, delivered_at FROM messages ORDER BY created_at, id`, func(r *sql.Rows) error {
		var m AuditMessage
		var created, delivered sql.NullString
		if err := r.Scan(&m.ID, &m.Session, &m.From, &m.Kind, &m.Text, &m.Held, &created, &delivered); err != nil {
			return err
		}
		if err := parseTimes(created, &m.CreatedAt, delivered, &m.DeliveredAt); err != nil {
			return err
		}
		log.Messages = append(log.Messages, m)
		return nil
	})
	if err != nil {
		return log, err
	}
	err = eachRow(tx, `SELECT id, at, event, COALESCE(kind, ''), COALESCE(track_id, 0) FROM events
		WHERE event IN ('mode', 'close', 'open') ORDER BY at, id`, func(r *sql.Rows) error {
		var e AuditEvent
		var at sql.NullString
		if err := r.Scan(&e.ID, &at, &e.Event, &e.Kind, &e.TrackID); err != nil {
			return err
		}
		if err := parseTimes(at, &e.At); err != nil {
			return err
		}
		log.Events = append(log.Events, e)
		return nil
	})
	if err != nil {
		return log, err
	}
	log.Milestones = map[int64][]AuditMilestone{}
	err = eachRow(tx, `SELECT track_id, title, reached_at FROM milestones ORDER BY track_id, position`, func(r *sql.Rows) error {
		var (
			id      int64
			m       AuditMilestone
			reached sql.NullString
		)
		if err := r.Scan(&id, &m.Title, &reached); err != nil {
			return err
		}
		if err := parseTimes(reached, &m.ReachedAt); err != nil {
			return err
		}
		log.Milestones[id] = append(log.Milestones[id], m)
		return nil
	})
	if err != nil {
		return log, err
	}
	err = eachRow(tx, `SELECT id, at, event, COALESCE(kind, ''), COALESCE(track_id, 0) FROM events
		WHERE event = 'milestones' ORDER BY at, id`, func(r *sql.Rows) error {
		var e AuditEvent
		var at sql.NullString
		if err := r.Scan(&e.ID, &at, &e.Event, &e.Kind, &e.TrackID); err != nil {
			return err
		}
		if err := parseTimes(at, &e.At); err != nil {
			return err
		}
		log.MilestoneEvents = append(log.MilestoneEvents, e)
		return nil
	})
	if err != nil {
		return log, err
	}
	if log.Conversation, err = queryEntries(tx, `SELECT `+entryCols+` FROM conversation ORDER BY at, id`); err != nil {
		return log, err
	}
	var newest sql.NullString
	if err := tx.QueryRow(`SELECT max(at) FROM (SELECT max(at) AS at FROM events UNION ALL SELECT max(created_at) FROM messages
		UNION ALL SELECT max(created_at) FROM questions UNION ALL SELECT max(answered_at) FROM questions)`).Scan(&newest); err != nil {
		return log, err
	}
	return log, parseTimes(newest, &log.Newest)
}

func eachRow(q querier, query string, f func(*sql.Rows) error) error {
	rows, err := q.Query(query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := f(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}
