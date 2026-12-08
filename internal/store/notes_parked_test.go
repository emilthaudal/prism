package store

import (
	"errors"
	"testing"
)

// D951: nothing reaches a parked track's session, neither a new row nor one already waiting.
func TestAParkedTracksSessionGetsNoNote(t *testing.T) {
	s := newStore(t)
	deskSessionOnTrack(t, s, "alpha", "a1")
	if _, err := s.Post("a1", "desk", "note", "later", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMode("alpha", "parked"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Post("a1", "desk", "note", "go on", nil); !errors.Is(err, ErrParked) {
		t.Errorf("Post to a parked track: %v", err)
	}
	if p, err := s.Pending("a1"); err != nil || len(p) != 0 {
		t.Errorf("pending rows of a parked track: %+v, %v", p, err)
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
