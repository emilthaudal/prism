package store

import (
	"database/sql"
	"fmt"
	"time"
	"unicode/utf8"
)

// MaxHeadline is the longest headline, in characters.
const MaxHeadline = 60

// ErrLongHeadline refuses a headline over MaxHeadline characters.
var ErrLongHeadline = fmt.Errorf("a headline is at most %d characters", MaxHeadline)

// SetHeadline sets the track's headline: its work as a plain outcome. Empty clears it.
func (s *Store) SetHeadline(name, text string) error {
	if s.stale {
		return ErrStale
	}
	text = cleanTitle(text)
	if utf8.RuneCountInString(text) > MaxHeadline {
		return ErrLongHeadline
	}
	return s.tx(func(tx *wtx) error {
		t, err := openTrack(tx, name)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE tracks SET headline = ? WHERE id = ?`, text, t.ID)
		return err
	})
}

// AllHeadlines lists the headline of every open track that has one, by track id.
func (s *Store) AllHeadlines() (map[int64]string, error) {
	out := map[int64]string{}
	if s.stale {
		return out, nil
	}
	err := s.read(func(q querier) error {
		rows, err := q.Query(`SELECT id, headline FROM tracks WHERE closed_at IS NULL AND headline != ''`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var h string
			if err := rows.Scan(&id, &h); err != nil {
				return err
			}
			out[id] = h
		}
		return rows.Err()
	})
	return out, err
}

// ActivityEventKinds are the events rows the board's timeline reads.
var ActivityEventKinds = []string{milestonesEvent, "mode", "check", PREvent}

// EventsSince lists the milestone, mode, check and PR events of tracks at or after since, oldest
// first, at most limit (the newest ones when there are more).
func (s *Store) EventsSince(since time.Time, limit int) ([]Event, error) {
	if s.stale {
		return nil, ErrStale
	}
	var out []Event
	err := s.read(func(q querier) error {
		rows, err := q.Query(`SELECT at, event, coalesce(t.name, e.track_name), coalesce(kind, ''), text FROM (
		  SELECT * FROM events WHERE at >= ? AND track_id IS NOT NULL AND event IN (?, ?, ?, ?) ORDER BY at DESC, id DESC LIMIT ?) e
		  LEFT JOIN tracks t ON t.id = e.track_id ORDER BY e.at, e.id`,
			fmtTime(since), ActivityEventKinds[0], ActivityEventKinds[1], ActivityEventKinds[2], ActivityEventKinds[3], limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var (
				e  Event
				at string
			)
			if err := rows.Scan(&at, &e.Event, &e.TrackName, &e.Kind, &e.Text); err != nil {
				return err
			}
			if e.At, err = parseTime(sql.NullString{String: at, Valid: true}); err != nil {
				return err
			}
			out = append(out, e)
		}
		return rows.Err()
	})
	return out, err
}
