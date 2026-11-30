package store

import (
	"fmt"
	"strings"
)

// DeleteUnstarted removes an open track that never got to work, as when its agent stopped at a
// prompt at start: its rows go, its name is free again, and its events stay without the track.
func (s *Store) DeleteUnstarted(name string) error {
	_, err := s.commit(func(tx *wtx) error {
		r, err := resolve(tx, name)
		switch {
		case err != nil:
			return err
		case r.Closed:
			return fmt.Errorf("%s is closed: its outcome stays", name)
		case strings.TrimSpace(r.Track.Where) != notStarted:
			return fmt.Errorf("%s has started work: only a track that never started can be deleted", name)
		}
		id := r.Track.ID
		// The tracks that wait on this track drop it from their blocked_by, and re-render.
		if err := touchBlocked(tx, id); err != nil {
			return err
		}
		var asks int
		if err := tx.QueryRow(`SELECT count(*) FROM asks WHERE track_id = ?`, id).Scan(&asks); err != nil {
			return err
		}
		if asks > 0 {
			return fmt.Errorf("%s has asks: only a track that never started can be deleted", name)
		}
		qs := []string{
			`UPDATE events SET track_id = NULL WHERE track_id = ?`,
			`DELETE FROM asks WHERE track_id = ?`,
			`DELETE FROM checks WHERE track_id = ?`,
			`DELETE FROM names WHERE track_id = ?`,
			`DELETE FROM blockers WHERE track_id = ?1 OR blocker_id = ?1`,
			`DELETE FROM milestones WHERE track_id = ?`,
		}
		if !s.stale {
			qs = append(qs, `UPDATE sessions SET track_id = NULL WHERE track_id = ?`, `UPDATE questions SET track_id = NULL WHERE track_id = ?`,
				`DELETE FROM desk_queue WHERE track_id = ?`)
		}
		for _, q := range append(qs, `DELETE FROM tracks WHERE id = ?`) {
			if _, err := tx.Exec(q, id); err != nil {
				return err
			}
		}
		return nil
	})
	return err
}
