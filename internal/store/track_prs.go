package store

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"
)

// headlineSchema is the schema that added a track's headline, a PR's title and stage_at, and the
// text of an events row (the board's data).
const headlineSchema = 21

// trackPRsSchema is the schema that added the track_prs table: every PR a track's sessions open,
// watched by tracks check from open through merge to production.
const trackPRsSchema = 20

// CardPR is the session_id of a PR tracks check found on the track's card (links: or check:)
// rather than one a session was seen opening.
const CardPR = "card"

// TrackPR is a PR a track's session opened.
type TrackPR struct {
	TrackID      int64
	Track        string
	Dir          string
	PR           string // owner/repo#N
	Session      string // the session that opened it, empty when added by hand
	State        string // one of the PR states, empty until tracks check has looked
	MergeSHA     string
	DeployState  string // what TRACKS_DEPLOY_CMD last said
	DeployDetail string
	CreatedAt    time.Time
	UpdatedAt    time.Time
	DoneAt       time.Time // zero while the PR is watched
	Title        string
	StageAt      time.Time // when its state or deploy state last changed; the creation time before that
}

func addTrackPR(tx *wtx, trackID int64, pr, session string, now time.Time) error {
	_, err := tx.Exec(`INSERT OR IGNORE INTO track_prs (track_id, pr, session_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		trackID, pr, session, fmtTime(now), fmtTime(now))
	return err
}

// AddTrackPR watches pr for the open track name; a PR already on the track stays as it is.
func (s *Store) AddTrackPR(name, pr, session string) error {
	if s.stale {
		return ErrStale
	}
	if !prRef.MatchString(pr) {
		return fmt.Errorf("%w: %q", ErrBadPR, pr)
	}
	return s.tx(func(tx *wtx) error {
		t, err := openTrack(tx, name)
		if err != nil {
			return err
		}
		return addTrackPR(tx, t.ID, pr, session, s.now())
	})
}

// AddSessionPR watches pr for the track session belongs to; a session with no track adds nothing.
func (s *Store) AddSessionPR(session, pr string) error {
	if s.stale || !prRef.MatchString(pr) {
		return nil
	}
	return s.tx(func(tx *wtx) error {
		var id sql.NullInt64
		err := tx.QueryRow(`SELECT s.track_id FROM sessions s JOIN tracks t ON t.id = s.track_id WHERE s.id = ? AND t.closed_at IS NULL`, session).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) || err == nil && !id.Valid {
			return nil
		}
		if err != nil {
			return err
		}
		return addTrackPR(tx, id.Int64, pr, session, s.now())
	})
}

const trackPRCols = `t.id, t.name, t.dir, p.pr, p.session_id, p.state, p.merge_sha, p.deploy_state, p.deploy_detail, p.created_at, p.updated_at, p.done_at, p.title, p.stage_at`

func scanTrackPR(sc interface{ Scan(...any) error }) (TrackPR, error) {
	var (
		p                        TrackPR
		created, upd, don, stage sql.NullString
	)
	if err := sc.Scan(&p.TrackID, &p.Track, &p.Dir, &p.PR, &p.Session, &p.State, &p.MergeSHA, &p.DeployState, &p.DeployDetail, &created, &upd, &don, &p.Title, &stage); err != nil {
		return TrackPR{}, err
	}
	var err error
	if p.CreatedAt, err = parseTime(created); err != nil {
		return TrackPR{}, err
	}
	if p.UpdatedAt, err = parseTime(upd); err != nil {
		return TrackPR{}, err
	}
	if p.DoneAt, err = parseTime(don); err != nil {
		return TrackPR{}, err
	}
	if p.StageAt, err = parseTime(stage); err != nil {
		return TrackPR{}, err
	}
	if p.StageAt.IsZero() {
		p.StageAt = p.CreatedAt
	}
	return p, nil
}

func (s *Store) trackPRs(where string, args ...any) ([]TrackPR, error) {
	if s.stale {
		return nil, ErrStale
	}
	var out []TrackPR
	err := s.read(func(q querier) error {
		rows, err := q.Query(`SELECT `+trackPRCols+` FROM track_prs p JOIN tracks t ON t.id = p.track_id WHERE `+where+` ORDER BY t.id, p.created_at, p.pr`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			p, err := scanTrackPR(rows)
			if err != nil {
				return err
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	return out, err
}

// WatchedTrackPRs lists the PRs not yet done on open tracks that are not parked.
func (s *Store) WatchedTrackPRs() ([]TrackPR, error) {
	return s.trackPRs(`t.closed_at IS NULL AND t.mode != 'parked' AND p.done_at IS NULL`)
}

// TrackPRs lists every PR of the track name points to, done or not.
func (s *Store) TrackPRs(name string) ([]TrackPR, error) {
	if s.stale {
		return nil, ErrStale
	}
	var id int64
	if err := s.read(func(q querier) error {
		r, err := resolve(q, name)
		id = r.Track.ID
		return err
	}); err != nil {
		return nil, err
	}
	return s.trackPRs(`t.id = ?`, id)
}

// TrackPRUpdate is what tracks check found: an empty field leaves the stored one as it is.
// Notify wakes the session beyond a change of state, which always does.
// Quiet records without waking anyone: the first look at a PR found on the card, whose state so
// far the track's session already knows.
type TrackPRUpdate struct {
	State, MergeSHA, DeployState, DeployDetail string
	Notify, Done, Quiet                        bool
}

// TrackPRResult says what RecordTrackPR did.
type TrackPRResult struct {
	Old  string // the state before, empty when none was recorded
	Wake string // the desk session to tell, empty when nobody needs to hear
}

// RecordTrackPR stores what tracks check found for a PR of the track. A change of state wakes the
// track's newest session when the desk owns it; a first state of open is recorded without a wake,
// since the agent just opened the PR. It does nothing for a PR that is done or not on the track.
func (s *Store) RecordTrackPR(trackID int64, pr string, u TrackPRUpdate) (TrackPRResult, error) {
	var res TrackPRResult
	if u.State != "" && !slices.Contains(prStates, u.State) {
		return res, fmt.Errorf("unknown PR state %q", u.State)
	}
	err := s.tx(func(tx *wtx) error {
		var cur, sha, dstate, ddetail string
		var done sql.NullString
		err := tx.QueryRow(`SELECT state, merge_sha, deploy_state, deploy_detail, done_at FROM track_prs WHERE track_id = ? AND pr = ?`, trackID, pr).Scan(&cur, &sha, &dstate, &ddetail, &done)
		if errors.Is(err, sql.ErrNoRows) || err == nil && done.Valid {
			return nil
		}
		if err != nil {
			return err
		}
		res.Old = cur
		if u.State == "" {
			u.State = cur
		}
		if u.MergeSHA == "" {
			u.MergeSHA = sha
		}
		if u.DeployState == "" {
			u.DeployState, u.DeployDetail = dstate, ddetail
		}
		if u.State == cur && u.MergeSHA == sha && u.DeployState == dstate && u.DeployDetail == ddetail && !u.Done {
			return nil
		}
		now := s.now()
		var doneAt any
		if u.Done {
			doneAt = fmtTime(now)
		}
		stageChanged := u.State != cur || u.DeployState != dstate
		if _, err := tx.Exec(`UPDATE track_prs SET state = ?, merge_sha = ?, deploy_state = ?, deploy_detail = ?, updated_at = ?, done_at = ?,
		  stage_at = CASE WHEN ? THEN ? ELSE stage_at END WHERE track_id = ? AND pr = ?`,
			u.State, u.MergeSHA, u.DeployState, u.DeployDetail, fmtTime(now), doneAt, stageChanged, fmtTime(now), trackID, pr); err != nil {
			return err
		}
		if stageChanged && !u.Quiet {
			what := u.State
			if u.State == cur {
				what = "deploy " + u.DeployState
			}
			t, err := trackByID(tx, trackID)
			if err != nil {
				return err
			}
			if err := logEvent(tx, Event{At: now, Event: PREvent, TrackID: trackID, TrackName: t.Name, Kind: what, Text: pr + " " + what}); err != nil {
				return err
			}
		}
		if u.Quiet || !u.Notify && (u.State == cur || cur == "" && u.State == PROpen) {
			return nil
		}
		var sid, owner string
		err = tx.QueryRow(`SELECT id, owner FROM sessions WHERE track_id = ? ORDER BY updated_at DESC, created_at DESC LIMIT 1`, trackID).Scan(&sid, &owner)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if owner == "desk" {
			res.Wake = sid
		}
		return nil
	})
	return res, err
}

// PREvent is the events row kind for a PR whose state or deploy state changed.
const PREvent = "pr"

// SetTrackPRTitle stores the title tracks check read for a PR of the track.
func (s *Store) SetTrackPRTitle(trackID int64, pr, title string) error {
	if s.stale || title == "" {
		return nil
	}
	return s.tx(func(tx *wtx) error {
		_, err := tx.Exec(`UPDATE track_prs SET title = ? WHERE track_id = ? AND pr = ? AND title != ?`, title, trackID, pr, title)
		return err
	})
}

// DonePRsSince lists the PRs of open tracks that were done at or after since.
func (s *Store) DonePRsSince(since time.Time) ([]TrackPR, error) {
	return s.trackPRs(`t.closed_at IS NULL AND p.done_at IS NOT NULL AND p.done_at >= ?`, fmtTime(since))
}
