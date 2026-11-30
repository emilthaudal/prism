package store

import "testing"

// Tracks made while lead mode existed carry role, parent and verify keys in their extra meta.
// They are ordinary tracks now: the keys are kept and ignored.
func TestOldLeadAndThreadFieldsStillLoad(t *testing.T) {
	s := newStore(t)
	for name, meta := range map[string]map[string]string{
		"boss": {"role": "lead"},
		"kid":  {"parent": "boss", "verify": "make test"},
	} {
		if _, err := s.NewTrack(NewTrackSpec{Name: name, Dir: "/work/" + name, Meta: meta}); err != nil {
			t.Fatal(err)
		}
	}

	if got := get(t, s, "kid").Track.Extra.Meta["parent"]; got != "boss" {
		t.Errorf("kid's parent key = %q, want it kept", got)
	}
	if _, err := s.Card("kid", CardUpdate{Where: ptr("did a thing")}); err != nil {
		t.Errorf("a card write on an old thread: %v", err)
	}
	if err := s.Rename("boss", "chief"); err != nil {
		t.Errorf("renaming an old lead: %v", err)
	}
	live, err := s.AllTracks()
	if err != nil {
		t.Fatal(err)
	}
	if len(live) != 2 {
		t.Errorf("%d live tracks, want 2", len(live))
	}
	if err := s.CloseTrack("kid"); err != nil {
		t.Errorf("closing an old thread: %v", err)
	}
}
