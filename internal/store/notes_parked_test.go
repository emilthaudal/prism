package store

import (
	"errors"
	"testing"
)

// D951: nothing reaches a parked track's session, neither a new note nor one already held.
func TestAParkedTracksSessionGetsNoNote(t *testing.T) {
	s := newStore(t)
	heldNoteOnTrack(t, s, "alpha", "a1")
	if err := s.SetMode("alpha", "parked"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SendNote("a1", "desk", "go on", false, true); !errors.Is(err, ErrParked) {
		t.Errorf("SendNote to a parked track: %v", err)
	}
	notes, err := s.DeliverableNotes()
	if err != nil || len(notes) != 0 {
		t.Errorf("deliverable notes of a parked track: %+v, %v", notes, err)
	}
	if track, err := s.ParkedSession("a1"); err != nil || track != "alpha" {
		t.Errorf("ParkedSession = %q, %v", track, err)
	}
	if err := s.SetMode("alpha", "background"); err != nil {
		t.Fatal(err)
	}
	if track, _ := s.ParkedSession("a1"); track != "" {
		t.Errorf("ParkedSession of an unparked track = %q", track)
	}
}

func TestAnOptionMarkedAsAControlActionSaysWhich(t *testing.T) {
	for label, want := range map[string]string{
		"[park] Park the track": "park",
		"[no-pr] Hold the PR":   "no-pr",
		"Park the track":        "",
		"go on [park]":          "",
	} {
		eq(t, label, OptionControl(label), want)
	}
}
