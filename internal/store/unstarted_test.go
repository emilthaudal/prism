package store

import (
	"strings"
	"testing"
)

// DeleteUnstarted is for a track whose agent never started; anything with work, asks or an
// outcome stays.
func TestDeleteUnstartedOnlyTakesATrackThatNeverStarted(t *testing.T) {
	s := newStore(t)
	mustTrack(t, s, "plain")
	mustTrack(t, s, "fresh")
	mustTrack(t, s, "worked")
	mustTrack(t, s, "asking")
	mustTrack(t, s, "closed")
	if _, err := s.Card("worked", CardUpdate{Where: ptr("did a lot of work")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Card("asking", CardUpdate{Asks: []string{"Which one? Recommend: A."}}); err != nil {
		t.Fatal(err)
	}
	if err := s.CloseTrack("closed"); err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]string{
		"worked": "has started work",
		"asking": "has asks",
		"closed": "is closed",
	} {
		if err := s.DeleteUnstarted(name); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("DeleteUnstarted(%s) = %v, want an error with %q", name, err, want)
		}
		if _, err := s.Get(name); err != nil {
			t.Errorf("%s is gone after a refused delete: %v", name, err)
		}
	}
	// plain waits on fresh: deleting fresh drops it from plain's blocked_by.
	if _, err := s.Card("plain", CardUpdate{BlockedBy: &[]string{"fresh"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUnstarted("fresh"); err != nil {
		t.Fatalf("DeleteUnstarted(fresh) = %v", err)
	}
	if _, err := s.Get("fresh"); err == nil {
		t.Error("fresh is still there")
	}
	if p := get(t, s, "plain"); p.Track.BlockedBy != nil {
		t.Errorf("plain still waits on the deleted track: %v", p.Track.BlockedBy)
	}
}
