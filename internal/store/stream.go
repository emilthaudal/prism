package store

// InterruptSession marks a session whose turn a prism server restart cut off: status error with
// why, its open prompts closed with why (the process that asked them is gone), and why reported to
// its parent. A session that was not mid-turn is left as it is; ok says whether it was.
func (s *Store) InterruptSession(id, why string) (ok bool, err error) {
	if s.stale {
		return false, ErrStale
	}
	err = s.tx(func(tx *wtx) error {
		at := fmtTime(s.now())
		res, err := tx.Exec(`UPDATE sessions SET status = 'error', waiting_for = ?, activity = '', updated_at = ?
			WHERE id = ? AND status IN ('working', 'blocked')`, why, at, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		ok = true
		if _, err := tx.Exec(`UPDATE questions SET closed_at = ?, answer_text = ? WHERE closed_at IS NULL AND answered_at IS NULL
			AND session_id = ? AND ask_id IS NULL`, at, why, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM session_subagents WHERE session_id = ? AND status != 'done'`, id); err != nil {
			return err
		}
		return reportToParent(tx, id, why, at)
	})
	return ok, err
}

// EndSubagents forgets the subagents and watchers session id still had running: its process
// ended, and they with it. Left working, they would hold its notes for good.
func (s *Store) EndSubagents(id string) error {
	if s.stale {
		return ErrStale
	}
	return s.tx(func(tx *wtx) error {
		_, err := tx.Exec(`DELETE FROM session_subagents WHERE session_id = ? AND status != 'done'`, id)
		return err
	})
}
