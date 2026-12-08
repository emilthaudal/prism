package store

import (
	"path/filepath"
	"testing"
)

func TestReadAuditReadsTheLogItNeeds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tracks.db")
	s := openAt(t, path, testClock())
	tr := mustTrack(t, s, "flags")
	rows := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO sessions (id, track_id, owner, host, created_at, updated_at) VALUES ('s1', ?, 'desk', 'background', '2026-12-08T19:00:00.000000000Z', '2026-12-08T19:00:00.000000000Z')`, []any{tr.ID}},
		{`INSERT INTO messages (session_id, from_kind, kind, text, created_at, held) VALUES ('s1', 'emil', 'note', 'Emil''s answer: park', '2026-12-08T19:26:34.000000000Z', 1)`, nil},
		{`INSERT INTO events (at, event, kind, track_id) VALUES ('2026-12-08T19:30:00.000000000Z', 'mode', 'parked', ?)`, []any{tr.ID}},
		{`INSERT INTO events (at, event, kind, track_id) VALUES ('2026-12-08T19:31:00.000000000Z', 'prompt', 'status', ?)`, []any{tr.ID}},
	}
	for _, r := range rows {
		if _, err := s.db.Exec(r.sql, r.args...); err != nil {
			t.Fatal(err)
		}
	}
	log, err := ReadAudit(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(log.Tracks) != 1 || len(log.Sessions) != 1 || log.Sessions[0].TrackID != tr.ID {
		t.Fatalf("tracks %+v sessions %+v", log.Tracks, log.Sessions)
	}
	if len(log.Messages) != 1 || !log.Messages[0].Held || !log.Messages[0].DeliveredAt.IsZero() {
		t.Fatalf("messages %+v", log.Messages)
	}
	if len(log.Events) != 1 || log.Events[0].Kind != "parked" {
		t.Fatalf("want only the mode event, got %+v", log.Events)
	}
	if log.Newest.Format("15:04") != "19:31" {
		t.Fatalf("newest %v", log.Newest)
	}
	if _, err := ReadAudit(filepath.Join(t.TempDir(), "missing.db")); err == nil {
		t.Fatal("a missing database read as empty")
	}
}
