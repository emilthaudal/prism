package store

import (
	"errors"
	"strconv"
	"strings"
	"testing"
)

// deskSessionOnTrack starts a desk session id on a new track, as tracks start does.
func deskSessionOnTrack(t *testing.T, s *Store, track, id string) {
	t.Helper()
	mustTrack(t, s, track)
	if err := s.StartDeskSession(DeskStart{ID: id, Parent: "desk-parent", Track: track, Prompt: "/track " + track}); err != nil {
		t.Fatal(err)
	}
}

func pendingTexts(t *testing.T, s *Store, id string) []string {
	t.Helper()
	p, err := s.Pending(id)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, m := range p {
		out = append(out, m.Text)
	}
	return out
}

func noteDropEvents(t *testing.T, s *Store, kind string) (n int) {
	t.Helper()
	if err := s.db.QueryRow(`SELECT count(*) FROM events WHERE event = 'note_drop' AND kind = ?`, kind).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A row waits past the cursor until the session takes it in; moving the cursor delivers it and
// every row before it, once, and the cursor never moves back.
func TestARowIsDeliveredWhenTheCursorPassesIt(t *testing.T) {
	s := newStore(t)
	deskSessionOnTrack(t, s, "alpha", "a1")
	eq(t, "pending after the start prompt", pendingTexts(t, s, "a1"), []string{})
	one, err := s.Post("a1", "desk", "note", "one", nil)
	if err != nil {
		t.Fatal(err)
	}
	two, err := s.Post("a1", "system", "note", "two", nil)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "pending", pendingTexts(t, s, "a1"), []string{"one", "two"})
	if err := s.Advance("a1", one.ID); err != nil {
		t.Fatal(err)
	}
	eq(t, "after one", pendingTexts(t, s, "a1"), []string{"two"})
	if err := s.Advance("a1", two.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Advance("a1", one.ID); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Cursor("a1"); c != two.ID {
		t.Errorf("cursor %d, want %d", c, two.ID)
	}
	eq(t, "after two", pendingTexts(t, s, "a1"), []string{})
	var delivered int
	if err := s.db.QueryRow(`SELECT count(*) FROM messages WHERE session_id = 'a1' AND delivered_at IS NOT NULL`).Scan(&delivered); err != nil {
		t.Fatal(err)
	}
	eq(t, "delivered rows, with the start prompt", delivered, 3)
}

// EMI-510: Emil's own words reach a session he took over; the desk's wait until he gives it back.
func TestEmilsRowsReachASessionHeTookOverAndTheDesksWait(t *testing.T) {
	s := newStore(t)
	deskSessionOnTrack(t, s, "alpha", "mine")
	if _, err := s.Post("mine", "desk", "note", "desk heads-up", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.SetOwner("mine", "emil"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Post("mine", "desk", "note", "more", nil); !errors.Is(err, ErrEmils) {
		t.Fatalf("desk row to Emil's session: %v, want ErrEmils", err)
	}
	if _, err := s.Post("mine", "emil", "note", "Emil's answer: 1", nil); err != nil {
		t.Fatal(err)
	}
	eq(t, "while Emil has it", pendingTexts(t, s, "mine"), []string{"Emil's answer: 1"})
	if err := s.SetOwner("mine", "desk"); err != nil {
		t.Fatal(err)
	}
	eq(t, "given back", pendingTexts(t, s, "mine"), []string{"desk heads-up", "Emil's answer: 1"})
}

// An answer's delivered_at follows the row that carries it: never at the answer, only when the
// cursor passes the row, and a fresh session on the track takes over rows its predecessor never got.
func TestAnAnswersDeliveryFollowsItsRowAcrossAFreshSession(t *testing.T) {
	s := newStore(t)
	q := heldTrack(t, s, brandAsk)
	m, err := s.Post("sess", "emil", "answer", "Emil's answer to your ask 1: lavprishvidevarer.", []int64{q.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Decide(q.ID, 1, "", "emil"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetQuestion(q.ID); !got.DeliveredAt.IsZero() {
		t.Fatalf("stamped delivered before the cursor moved: %+v", got)
	}
	if qs, err := s.QueuedAnswers(); err != nil || len(qs) != 0 {
		t.Fatalf("queued for typing while a row carries it: %+v, %v", qs, err)
	}

	if err := s.StartDeskSession(DeskStart{ID: "fresh", Parent: "desk-parent", Track: "lai", Prompt: "/track lai"}); err != nil {
		t.Fatal(err)
	}
	eq(t, "the old session's rows", pendingTexts(t, s, "sess"), []string{})
	p, err := s.Pending("fresh")
	if err != nil || len(p) != 1 || p[0].Text != m.Text || p[0].ID <= m.ID {
		t.Fatalf("the fresh session's rows: %+v, %v", p, err)
	}
	// A row the desk writes to the replaced session goes to the fresh one.
	if late, err := s.Post("sess", "desk", "note", "late", nil); err != nil || late.Session != "fresh" {
		t.Fatalf("a row to the replaced session: %+v, %v", late, err)
	}
	if err := s.Advance("fresh", p[0].ID); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetQuestion(q.ID)
	if got.DeliveredAt.IsZero() {
		t.Fatalf("not delivered after the cursor passed its row: %+v", got)
	}
	// The answer is recorded after its row went in: the stamp stays.
	eq(t, "pending", pendingTexts(t, s, "fresh"), []string{"late"})
}

// Closing a track drops what its sessions never took in, and parking drops the desk's rows only.
func TestClosingOrParkingDropsPendingRowsAndLogsIt(t *testing.T) {
	s := newStore(t)
	deskSessionOnTrack(t, s, "alpha", "a1")
	deskSessionOnTrack(t, s, "beta", "b1")
	for _, id := range []string{"a1", "b1"} {
		if _, err := s.Post(id, "desk", "note", "later", nil); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Post(id, "emil", "note", "mine", nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CloseTrack("alpha"); err != nil {
		t.Fatal(err)
	}
	eq(t, "close drops logged", noteDropEvents(t, s, "close"), 2)
	n, err := s.DropPending("b1", "park")
	if err != nil || n != 1 {
		t.Fatalf("DropPending = %d, %v", n, err)
	}
	eq(t, "beta keeps Emil's", pendingTexts(t, s, "b1"), []string{"mine"})
	eq(t, "park drops logged", noteDropEvents(t, s, "park"), 1)
}

// What Emil said on a track after the event a caller saw: his answers and notes, newest first.
func TestEmilSinceListsHisAnswersAfterTheSeq(t *testing.T) {
	s := newStore(t)
	q := heldTrack(t, s, brandAsk)
	seen, err := s.Seq()
	if err != nil {
		t.Fatal(err)
	}
	if said, err := s.EmilSince("lai", seen); err != nil || len(said) != 0 {
		t.Fatalf("before the answer: %+v, %v", said, err)
	}
	if _, err := s.Decide(q.ID, 0, "park it", "emil"); err != nil {
		t.Fatal(err)
	}
	said, err := s.EmilSince("lai", seen)
	if err != nil || len(said) != 1 {
		t.Fatalf("after the answer: %+v, %v", said, err)
	}
	if want := "D" + strconv.FormatInt(q.ID, 10); !strings.Contains(said[0].What, want) || !strings.Contains(said[0].What, "park it") {
		t.Errorf("quote %q", said[0].What)
	}
	now, _ := s.Seq()
	if said, _ := s.EmilSince("lai", now); len(said) != 0 {
		t.Errorf("after reading it: %+v", said)
	}
}
