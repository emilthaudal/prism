package store

import (
	"errors"
	"testing"
)

// EMI-510: an ask on a session Emil took over could not be answered from Prism, since a note
// to a session he owns was refused whoever sent it. His own words now reach it; the desk's don't.
func TestEmilsNoteReachesASessionHeTookOverAndTheDesksWaits(t *testing.T) {
	s := newStore(t)
	startDeskOwned(t, s, "mine")
	hookSession(t, s, SessionEvent{Event: SessionPrompt, ID: "mine", Prompt: "go", StartPrompt: "go"})
	if n, err := s.SendNote("mine", "desk", "desk heads-up", false, false); err != nil || n.Deliver {
		t.Fatalf("desk note while working: %+v, %v", n, err)
	}
	if err := s.SetOwner("mine", "emil"); err != nil {
		t.Fatal(err)
	}

	if _, err := s.SendNote("mine", "desk", "more", false, false); !errors.Is(err, ErrEmils) {
		t.Fatalf("desk note to Emil's session: %v, want ErrEmils", err)
	}
	n, err := s.SendNote("mine", "emil", "Emil's answer: 1", false, false)
	if err != nil || n.Deliver || n.Text != "Emil's answer: 1" {
		t.Fatalf("Emil's note while working: %+v, %v", n, err)
	}
	if notes, err := s.DeliverableNotes(); err != nil || len(notes) != 0 {
		t.Fatalf("deliverable while working: %+v, %v", notes, err)
	}

	hookSession(t, s, SessionEvent{Event: SessionStop, ID: "mine"})
	notes, err := s.DeliverableNotes()
	if err != nil || len(notes) != 1 || notes[0].Text != "Emil's answer: 1" {
		t.Fatalf("deliverable after stop: %+v, %v", notes, err)
	}
	if took, err := s.ClaimNote(notes[0].ID); err != nil || !took {
		t.Fatalf("claim Emil's note: %v, %v", took, err)
	}
	if err := s.ReleaseNote(notes[0].ID); err != nil {
		t.Fatal(err)
	}
	if notes, err := s.DeliverableNotes(); err != nil || len(notes) != 1 || notes[0].Text != "Emil's answer: 1" {
		t.Fatalf("released note took the desk's text: %+v, %v", notes, err)
	}
	eq(t, "held notes", heldCount(t, s, "mine"), 2)

	// Given back, the desk's held note goes first again.
	if err := s.SetOwner("mine", "desk"); err != nil {
		t.Fatal(err)
	}
	if notes, err := s.DeliverableNotes(); err != nil || len(notes) != 1 || notes[0].Text != "desk heads-up" {
		t.Fatalf("given back: %+v, %v", notes, err)
	}
}

func TestADesksNoteHeldBeforeATakeoverIsNotClaimed(t *testing.T) {
	s := newStore(t)
	startDeskOwned(t, s, "taken")
	hookSession(t, s, SessionEvent{Event: SessionPrompt, ID: "taken", Prompt: "go", StartPrompt: "go"})
	if _, err := s.SendNote("taken", "desk", "desk heads-up", false, false); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := s.db.QueryRow(`SELECT id FROM messages WHERE session_id = 'taken' AND kind = 'note'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := s.SetOwner("taken", "emil"); err != nil {
		t.Fatal(err)
	}
	hookSession(t, s, SessionEvent{Event: SessionStop, ID: "taken"})
	if took, err := s.ClaimNote(id); err != nil || took {
		t.Fatalf("claimed the desk's note on Emil's session: %v, %v", took, err)
	}
}
