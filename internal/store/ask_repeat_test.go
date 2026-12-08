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
