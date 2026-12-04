package tracks

import (
	"testing"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

func at(h, m int) time.Time { return time.Date(2026, 12, 4, h, m, 0, 0, time.Local) }

func dq(id int64, text string, created time.Time) store.Question {
	return store.Question{ID: id, Question: text, CreatedAt: created, Options: []store.QOption{{Label: "yes"}}}
}

func TestNextAndLastDigest(t *testing.T) {
	for _, c := range []struct{ now, next, last time.Time }{
		{at(8, 0), at(9, 0), at(13, 30).AddDate(0, 0, -1)},
		{at(9, 0), at(13, 30), at(9, 0)},
		{at(13, 29), at(13, 30), at(9, 0)},
		{at(14, 0), at(9, 0).AddDate(0, 0, 1), at(13, 30)},
	} {
		if got := nextDigest(c.now); !got.Equal(c.next) {
			t.Errorf("next %v: %v, want %v", c.now, got, c.next)
		}
		if got := lastDigest(c.now); !got.Equal(c.last) {
			t.Errorf("last %v: %v, want %v", c.now, got, c.last)
		}
	}
}

func TestFactoryDecisionsAreHeldUntilTheDigest(t *testing.T) {
	q := dq(1, "Merge #4 now?", at(10, 0))
	if !decisionHeld(q, true, false, at(11, 0)) {
		t.Error("a factory decision should be held before the digest")
	}
	if decisionHeld(q, true, false, at(13, 30)) {
		t.Error("the decision should be released at 13:30")
	}
	if decisionHeld(q, false, false, at(11, 0)) {
		t.Error("a focus or desk decision stays immediate")
	}
	late := dq(2, "Plan?", at(14, 0))
	if !decisionHeld(late, true, false, at(20, 0)) || decisionHeld(late, true, false, at(9, 0).AddDate(0, 0, 1)) {
		t.Error("an afternoon decision waits for next morning's digest")
	}
}

func TestInterruptsAtOnce(t *testing.T) {
	for _, c := range []struct {
		name string
		q    store.Question
		all  bool
		want bool
	}{
		{"plain", dq(1, "Which name?", at(10, 0)), false, false},
		{"tier 3 in the question", dq(1, "Tier 3 go for the deploy?", at(10, 0)), false, true},
		{"tier-3 in an option", store.Question{Question: "Go?", Options: []store.QOption{{Label: "go", Description: "tier-3 change"}}}, false, true},
		{"production unhealthy", dq(1, "Production is unhealthy after the deploy: roll back?", at(10, 0)), false, true},
		{"production fine", dq(1, "Production deploy went fine, merge next?", at(10, 0)), false, false},
		{"blocks every slot", dq(1, "Which name?", at(10, 0)), true, true},
		{"conveyor confirm, expiry unknown", dq(1, "conveyor: Confirm merging x#1", at(10, 0)), false, true},
	} {
		if got := interruptsAtOnce(c.q, c.all); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
		if got := decisionHeld(c.q, true, c.all, at(11, 0)); got == c.want {
			t.Errorf("%s: held %v", c.name, got)
		}
	}
}

func TestFactoryBlocked(t *testing.T) {
	open := []store.Question{{Track: "a"}, {Track: "b"}}
	if !factoryBlocked([]string{"a", "b"}, open) || factoryBlocked([]string{"a", "b", "c"}, open) || factoryBlocked(nil, open) {
		t.Error("blocked only when every factory track has an open decision")
	}
}

func TestDigestOrder(t *testing.T) {
	got := digestOrder([]store.Question{dq(1, "Rename it?", at(9, 0)), dq(2, "Change of scope?", at(9, 0)), dq(3, "Merge #9?", at(9, 0)), dq(4, "Merge #8?", at(9, 0))})
	want := []int64{3, 4, 2, 1}
	for i, q := range got {
		if q.ID != want[i] {
			t.Fatalf("order %v, want %v", got, want)
		}
	}
}
