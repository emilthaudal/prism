package store

import (
	"testing"
)

// EMI-526 repro, from lai-523 on 30 Nov: a desk session's turn ended while its implementer ran;
// Emil answered its two asks, the answers went to a held note, and the questions were stamped
// delivered at once. The note never went in, the session's next card write listed the same asks,
// and Emil was asked them again.

// heldTrack is a desk session "sess" on track "lai" whose turn ended with a subagent running, and
// one open agent ask with its question.
func heldTrack(t *testing.T, s *Store, ask string) Question {
	t.Helper()
	mustTrack(t, s, "lai")
	if err := s.StartDeskSession(DeskStart{ID: "sess", Parent: "desk-parent", Track: "lai", Prompt: "/track lai"}); err != nil {
		t.Fatal(err)
	}
	hookSession(t, s, SessionEvent{Event: SessionAgentStart, ID: "sess", AgentID: "impl", AgentName: "workflows:implementer"})
	hookSession(t, s, SessionEvent{Event: SessionStop, ID: "sess", BackgroundTasks: 1})
	if _, err := s.Card("lai", CardUpdate{Asks: []string{ask}, Where: ptr("w")}); err != nil {
		t.Fatal(err)
	}
	qs, err := s.OpenQuestions()
	if err != nil || len(qs) != 1 {
		t.Fatalf("open questions: %+v, %v", qs, err)
	}
	return qs[0]
}

const brandAsk = "The LPH brand key can't be changed once applied. 1) lavprishvidevarer 2) lph. Recommend: 1, otherwise the portal never gets its theme."

func TestAnAnswerHeldBehindASubagentIsDeliveredAtTheNextStopAndOnlyThenStamped(t *testing.T) {
	s := newStore(t)
	q := heldTrack(t, s, brandAsk)

	// The answer goes to the held note, and is recorded undelivered.
	n, err := s.SendNote("sess", "emil", "Emil's answer to your ask 1: lavprishvidevarer.", false, false)
	if err != nil || n.Deliver {
		t.Fatalf("note while the implementer runs: %+v, %v", n, err)
	}
	if _, err := s.Decide(q.ID, 1, "", "emil"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetQuestion(q.ID); !got.DeliveredAt.IsZero() {
		t.Fatalf("stamped delivered while the note is held: %+v", got)
	}
	// prism server's queue leaves it to the note, so it is not typed twice.
	if qs, err := s.QueuedAnswers(); err != nil || len(qs) != 0 {
		t.Fatalf("queued while the note carries it: %+v, %v", qs, err)
	}

	// The session's next card write lists the ask again: it is the same ask, not a new decision.
	res, err := s.Card("lai", CardUpdate{Asks: []string{brandAsk}, Where: ptr("w2")})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Asks) != 1 || res.Asks[0].ID != q.AskID {
		t.Fatalf("asks after the re-list: %+v, want ask %d alone", res.Asks, q.AskID)
	}
	if qs, _ := s.OpenQuestions(); len(qs) != 0 {
		t.Fatalf("a new decision for an answered ask: %+v", qs)
	}

	// The watch still holds the note; the Stop hook claims it, and that stamps the answer.
	if notes, _ := s.DeliverableNotes(); len(notes) != 0 {
		t.Fatalf("deliverable while the implementer runs: %+v", notes)
	}
	h, ok, err := s.ClaimNoteAtStop("sess")
	if err != nil || !ok || h.Text != "Emil's answer to your ask 1: lavprishvidevarer." {
		t.Fatalf("claim at stop: %+v, %v, %v", h, ok, err)
	}
	if got, _ := s.GetQuestion(q.ID); got.DeliveredAt.IsZero() {
		t.Fatalf("not stamped delivered after the note went in: %+v", got)
	}
	if _, ok, _ := s.ClaimNoteAtStop("sess"); ok {
		t.Fatal("claimed the same note twice")
	}
	eq(t, "held notes", heldCount(t, s, "sess"), 0)

	// Delivered now, a re-list is still not a new decision; it is reported with the answer.
	res, err = s.Card("lai", CardUpdate{Asks: []string{brandAsk}, Where: ptr("w3")})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Asks) != 0 || len(res.Repeated) != 1 || res.Repeated[0].ID != q.ID || res.Repeated[0].Answer() != "lavprishvidevarer" {
		t.Fatalf("after delivery: asks %+v repeated %+v", res.Asks, res.Repeated)
	}
	if qs, _ := s.OpenQuestions(); len(qs) != 0 {
		t.Fatalf("a new decision after delivery: %+v", qs)
	}
}

func TestClaimNoteAtStopLeavesANoteTheWatchCanDeliver(t *testing.T) {
	s := newStore(t)
	heldTrack(t, s, brandAsk)
	if _, err := s.SendNote("sess", "desk", "heads-up", false, false); err != nil {
		t.Fatal(err)
	}
	hookSession(t, s, SessionEvent{Event: SessionAgentStop, ID: "sess", AgentID: "impl"})
	if _, ok, err := s.ClaimNoteAtStop("sess"); err != nil || ok {
		t.Fatalf("claimed at stop with no subagent running: %v, %v", ok, err)
	}
	if notes, _ := s.DeliverableNotes(); len(notes) != 1 {
		t.Fatalf("the watch lost the note: %+v", notes)
	}
}

func TestAReleasedNoteTakesBackTheDeliveredStampOfItsAnswers(t *testing.T) {
	s := newStore(t)
	q := heldTrack(t, s, brandAsk)
	if _, err := s.SendNote("sess", "emil", "answer", false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Decide(q.ID, 1, "", "emil"); err != nil {
		t.Fatal(err)
	}
	hookSession(t, s, SessionEvent{Event: SessionAgentStop, ID: "sess", AgentID: "impl"})
	notes, err := s.DeliverableNotes()
	if err != nil || len(notes) != 1 {
		t.Fatalf("deliverable: %+v, %v", notes, err)
	}
	if took, err := s.ClaimNote(notes[0].ID); err != nil || !took {
		t.Fatalf("claim: %v, %v", took, err)
	}
	if got, _ := s.GetQuestion(q.ID); got.DeliveredAt.IsZero() {
		t.Fatal("claim did not stamp the answer")
	}
	// The resume failed: the note is held again, and so is the answer.
	if err := s.ReleaseNote(notes[0].ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetQuestion(q.ID); !got.DeliveredAt.IsZero() {
		t.Fatalf("still stamped after the release: %+v", got)
	}
}

// An ask the agent dropped and lists again later is not a new decision when Emil answered it;
// one he never answered is asked again.
func TestAClosedAskIsAskedAgainOnlyWhenEmilNeverAnsweredIt(t *testing.T) {
	s := newStore(t)
	mustTrack(t, s, "alpha")
	card := func(asks ...string) CardResult {
		t.Helper()
		r, err := s.Card("alpha", CardUpdate{Asks: asks, Where: ptr("w")})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	answered := "Retry window? 1) 24h 2) 72h. Recommend: 2"
	unanswered := "Ship behind the flag? Recommend: yes"
	card(answered, unanswered)
	qs, _ := s.OpenQuestions()
	if len(qs) != 2 {
		t.Fatalf("%d questions, want 2", len(qs))
	}
	if _, err := s.DecideDelivered(qs[0].ID, 2, "", "emil"); err != nil {
		t.Fatal(err)
	}
	card() // the agent drops both
	r := card(answered, unanswered)
	if len(r.Asks) != 1 || r.Asks[0].Text != unanswered {
		t.Fatalf("asks: %+v, want only the unanswered one", r.Asks)
	}
	if len(r.Repeated) != 1 || r.Repeated[0].ID != qs[0].ID {
		t.Fatalf("repeated: %+v", r.Repeated)
	}
	if open, _ := s.OpenQuestions(); len(open) != 1 || open[0].Question != qs[1].Question {
		t.Fatalf("open questions: %+v", open)
	}
}

// A claimed note moved to a fresh session has not reached anyone yet: its answers lose the stamp.
func TestAMovedNoteTakesBackTheDeliveredStampOfItsAnswers(t *testing.T) {
	s := newStore(t)
	q := heldTrack(t, s, brandAsk)
	if _, err := s.SendNote("sess", "emil", "answer", false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Decide(q.ID, 1, "", "emil"); err != nil {
		t.Fatal(err)
	}
	hookSession(t, s, SessionEvent{Event: SessionAgentStop, ID: "sess", AgentID: "impl"})
	notes, _ := s.DeliverableNotes()
	if len(notes) != 1 {
		t.Fatalf("deliverable: %+v", notes)
	}
	if took, err := s.ClaimNote(notes[0].ID); err != nil || !took {
		t.Fatalf("claim: %v, %v", took, err)
	}
	if err := s.StartDeskSession(DeskStart{ID: "fresh", Parent: "desk-parent", Track: "lai", Prompt: "/track lai"}); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveNote(notes[0].ID, "fresh"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetQuestion(q.ID); !got.DeliveredAt.IsZero() {
		t.Fatalf("still stamped after the move: %+v", got)
	}
}
