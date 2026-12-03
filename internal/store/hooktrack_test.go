package store

import "testing"

// A hook with no REX_SESSION still logs its prompt under the track its Claude session is bound to.
func TestPromptEventCarriesTheTrackOfItsClaudeSession(t *testing.T) {
	s := newStore(t)
	tr := mustTrack(t, s, "alpha")
	const sid = "0b9a6c1e-1111-4a4a-8888-aaaaaaaaaaaa"
	if err := s.SessionHook(SessionEvent{Event: SessionStart, ID: sid, Cwd: "/w"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE sessions SET track_id = ? WHERE id = ?`, tr.ID, sid); err != nil {
		t.Fatal(err)
	}
	if err := s.Hook(HookEvent{Event: "prompt", Kind: "direction", Len: 5, ClaudeSession: sid}); err != nil {
		t.Fatal(err)
	}
	eq(t, "events", eventNames(t, s, "alpha"), []string{"prompt"})
}
