package store

import "testing"

// 10 Dec: five closed tracks held four of the desk's slots until their rows were stopped by hand.
// Closing a track frees its slot.
func TestClosingATrackFreesItsDeskSlot(t *testing.T) {
	s := newStore(t)
	deskSessionOnTrack(t, s, "open-one", "sess-open")
	deskSessionOnTrack(t, s, "closed-one", "sess-closed")
	active := func() int {
		t.Helper()
		n, err := s.DeskActive()
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := active(); n != 2 {
		t.Fatalf("before close: %d active, want 2", n)
	}
	if err := s.CloseTrack("closed-one"); err != nil {
		t.Fatal(err)
	}
	if n := active(); n != 1 {
		t.Errorf("after close: %d active, want 1", n)
	}
}
