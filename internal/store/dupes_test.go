package store

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func dupStore(t *testing.T) (*Store, func(time.Duration)) {
	t.Helper()
	var off atomic.Int64
	base := testClock()
	s := openAt(t, t.TempDir()+"/tracks.db", func() time.Time { return base().Add(time.Duration(off.Load())) })
	mustTrack(t, s, "alpha")
	return s, func(d time.Duration) { off.Add(int64(d)) }
}

func conveyorQ(t *testing.T, s *Store) Question {
	t.Helper()
	q, err := s.AddQuestion(QuestionSpec{Track: "alpha", From: "agent", Question: "conveyor: Confirm merging whiteaway/shop#348",
		Options: []QOption{{Label: "Done, continue"}}, Recommended: 1, Links: []string{"https://conveyor.example/confirm/abc123"}})
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func TestRefsOfReadsPRsTicketsAndLinks(t *testing.T) {
	got := refsOf("Merge #348 (whiteaway/shop#349, https://github.com/whiteaway/shop/pull/350) for LAI-523, see https://x.example/a.")
	for _, w := range []string{"#348", "#349", "#350", "LAI-523", "https://x.example/a"} {
		if !got[w] {
			t.Errorf("missing %q in %v", w, got)
		}
	}
	if len(refsOf("Which icon? 1) owl 2) parcel. Recommend: 1")) != 0 {
		t.Error("refs found in plain words")
	}
}

func TestACardAskRestatingAConveyorConfirmIsNotADecision(t *testing.T) {
	s, _ := dupStore(t)
	conveyorQ(t, s)
	for _, ask := range []string{
		"Approve the Conveyor confirm https://conveyor.example/confirm/abc123 for the merge. 1) done 2) not now. Recommend: 1",
		"Merge #348 through Conveyor. 1) yes 2) no. Recommend: 1",
	} {
		if _, err := s.Card("alpha", CardUpdate{Asks: []string{ask}, Where: ptr("w")}); err != nil {
			t.Fatal(err)
		}
		if qs, _ := s.OpenQuestions(); len(qs) != 1 {
			t.Fatalf("%q: %d open questions, want only the conveyor one", ask, len(qs))
		}
	}
	// A different PR is its own decision.
	if _, err := s.Card("alpha", CardUpdate{Asks: []string{"Merge #999? 1) yes 2) no. Recommend: 1"}, Where: ptr("w")}); err != nil {
		t.Fatal(err)
	}
	if qs, _ := s.OpenQuestions(); len(qs) != 2 {
		t.Fatalf("%d open, want 2", len(qs))
	}
}

func TestACardAskRestatingARecentlyAnsweredConveyorConfirmIsNotADecision(t *testing.T) {
	s, wait := dupStore(t)
	q := conveyorQ(t, s)
	if _, err := s.Decide(q.ID, 1, "", "emil"); err != nil {
		t.Fatal(err)
	}
	ask := "Merge #348 through Conveyor. 1) yes 2) no. Recommend: 1"
	if _, err := s.Card("alpha", CardUpdate{Asks: []string{ask}, Where: ptr("w")}); err != nil {
		t.Fatal(err)
	}
	if qs, _ := s.OpenQuestions(); len(qs) != 0 {
		t.Fatalf("%+v", qs)
	}
	wait(2 * time.Hour)
	if _, err := s.Card("alpha", CardUpdate{Asks: []string{ask + " Again."}, Where: ptr("w")}); err != nil {
		t.Fatal(err)
	}
	if qs, _ := s.OpenQuestions(); len(qs) != 1 {
		t.Fatalf("after two hours: %d open, want 1", len(qs))
	}
}

func TestDecisionAddRefusesAnOpenQuestionOnTheSameRefsUnlessForced(t *testing.T) {
	s, wait := dupStore(t)
	add := func(force bool, q string) (Question, error) {
		return s.AddQuestion(QuestionSpec{Track: "alpha", From: "desk", Question: q, Options: []QOption{{Label: "yes"}}, Recommended: 1, Force: force})
	}
	first, err := add(false, "Merge #348?")
	if err != nil {
		t.Fatal(err)
	}
	_, err = add(false, "Is PR whiteaway/shop#348 good to go?")
	var de DuplicateError
	if !errors.As(err, &de) || de.ID != first.ID || !strings.Contains(err.Error(), "D1") {
		t.Fatalf("want a duplicate of D1, got %v", err)
	}
	if _, err := add(false, "Merge #349?"); err != nil {
		t.Fatalf("another PR: %v", err)
	}
	if _, err := add(true, "Merge #348 now?"); err != nil {
		t.Fatalf("--force: %v", err)
	}
	wait(11 * time.Minute)
	if _, err := add(false, "Merge #348 later?"); err != nil {
		t.Fatalf("after ten minutes: %v", err)
	}
}

func TestAnAskRestatingAnAnswerFromTheLastHourIsRepeatedWithTheAnswer(t *testing.T) {
	s, wait := dupStore(t)
	q, err := s.AddQuestion(QuestionSpec{Track: "alpha", From: "agent", Question: "Retry LAI-523 sync?", Options: []QOption{{Label: "retry"}, {Label: "skip"}}, Recommended: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Decide(q.ID, 2, "", "emil"); err != nil {
		t.Fatal(err)
	}
	ask := "The LAI-523 sync failed again, retry? 1) retry 2) skip. Recommend: 1"
	r, err := s.Card("alpha", CardUpdate{Asks: []string{ask}, Where: ptr("w")})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Asks) != 0 || len(r.Repeated) != 1 || r.Repeated[0].ID != q.ID || r.Repeated[0].Answer() != "skip" {
		t.Fatalf("asks %+v repeated %+v", r.Asks, r.Repeated)
	}
	wait(2 * time.Hour)
	if r, _ = s.Card("alpha", CardUpdate{Asks: []string{ask}, Where: ptr("w")}); len(r.Asks) != 1 {
		t.Fatalf("after two hours: %+v", r.Asks)
	}
}

func TestNearSame(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"Confirm in Conveyor: merge b2b-customers-service #239 (tar 8.0.0) — pop-up in this track's pane",
			"Confirm in Conveyor: merge whiteaway/b2b-customers-service#239 (tar 8.1.5) — pop-up in this track's pane", true},
		{"Confirm in Conveyor: merge rma-platform #232 (lockfile bump) — pop-up in this track's pane",
			"Confirm in Conveyor: merge rma-platform #236 (lockfile bump) — pop-up in this track's pane", false},
		{"Which retry window should the carrier sync use for failed orders?", "Which icon should the board use?", false},
		{"Go?", "go? ", true},
		{"Go?", "Stop?", false},
	} {
		if got := nearSame(c.a, c.b); got != c.want {
			t.Errorf("nearSame(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

// D1231: an open question asked again in nearly the same words is refused at any age.
func TestDecisionAddRefusesANearIdenticalOpenQuestionAtAnyAge(t *testing.T) {
	s, wait := dupStore(t)
	add := func(q string) (Question, error) {
		return s.AddQuestion(QuestionSpec{Track: "alpha", From: "desk", Question: q, Options: []QOption{{Label: "yes"}}, Recommended: 1})
	}
	first, err := add("Should the carrier sync retry failed orders for two days?")
	if err != nil {
		t.Fatal(err)
	}
	wait(3 * time.Hour)
	var de DuplicateError
	if _, err := add("Should the carrier sync retry failed orders for 2 days?"); !errors.As(err, &de) || de.ID != first.ID {
		t.Fatalf("want a duplicate of D%d, got %v", first.ID, err)
	}
	if _, err := add("Should the webshop show the delivery date on the receipt?"); err != nil {
		t.Fatalf("another question: %v", err)
	}
}

// D1231: a card rewrite that rewords an open ask keeps its decision instead of asking anew.
func TestARewordedCardAskKeepsItsDecision(t *testing.T) {
	s, _ := dupStore(t)
	ask := func(text string) Question {
		t.Helper()
		if _, err := s.Card("alpha", CardUpdate{Asks: []string{text}, Where: ptr("w")}); err != nil {
			t.Fatal(err)
		}
		qs, err := s.OpenQuestions()
		if err != nil || len(qs) != 1 {
			t.Fatalf("%d open, want 1 (%v)", len(qs), err)
		}
		return qs[0]
	}
	a := ask("Retry window for the carrier sync? 1) 24h 2) 72h. Recommend: 2, since the carrier retries for two days.")
	b := ask("Retry window for the carrier sync? 1) 24h 2) 72h. Recommend: 2, as the carrier retries for two days.")
	if a.ID != b.ID || !strings.Contains(b.Recommendation, "as the carrier") {
		t.Fatalf("D%d became D%d (%q)", a.ID, b.ID, b.Recommendation)
	}
	if c := ask("Which icon for the board? 1) owl 2) parcel. Recommend: 1"); c.ID == a.ID {
		t.Fatal("a different ask kept the old decision")
	}
}
