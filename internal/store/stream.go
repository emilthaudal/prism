package store

// A stream session (prism server's stream runner) takes a note on stdin and says when the note
// entered its conversation by echoing it back. The note is stamped delivered on that echo.

// NoteSent marks a claimed note as written to its stream session and not yet taken in: neither
// held nor delivered, so the watch leaves it alone until NoteEchoed or ReleaseNote.
func (s *Store) NoteSent(id int64) error {
	if s.stale {
		return ErrStale
	}
	return s.tx(func(tx *wtx) error {
		if err := unstampNoteAnswers(tx, id); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE messages SET held = 0, delivered_at = NULL WHERE id = ?`, id)
		return err
	})
}

// UnechoedNotes are the notes NoteSent marked for session and no echo stamped.
func (s *Store) UnechoedNotes(session string) ([]int64, error) {
	if s.stale {
		return nil, ErrStale
	}
	rows, err := s.db.Query(`SELECT id FROM messages WHERE session_id = ? AND kind = 'note' AND held = 0 AND delivered_at IS NULL ORDER BY id`, session)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// NoteEchoed stamps a sent note delivered: its session took it into the conversation.
func (s *Store) NoteEchoed(id int64) error {
	if s.stale {
		return ErrStale
	}
	return s.tx(func(tx *wtx) error {
		at := fmtTime(s.now())
		res, err := tx.Exec(`UPDATE messages SET held = 0, delivered_at = ? WHERE id = ? AND delivered_at IS NULL`, at, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		var session string
		if err := tx.QueryRow(`SELECT session_id FROM messages WHERE id = ?`, id).Scan(&session); err != nil {
			return err
		}
		return stampNoteAnswers(tx, session, at)
	})
}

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
