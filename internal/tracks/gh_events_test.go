package tracks

import (
	"context"
	"sync"
	"testing"
	"time"
)

type fakeEvents struct {
	mu       sync.Mutex
	listens  map[string]int // acct -> Listen calls
	deleted  []string
	notEnrol map[string]bool
	events   map[string]chan struct{} // PR URL -> fire an event
}

func newFakeEvents() *fakeEvents {
	return &fakeEvents{listens: map[string]int{}, notEnrol: map[string]bool{}, events: map[string]chan struct{}{}}
}

func (f *fakeEvents) ch(url string) chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.events[url] == nil {
		f.events[url] = make(chan struct{})
	}
	return f.events[url]
}

func (f *fakeEvents) Listen(ctx context.Context, acct, url string, on func()) error {
	f.mu.Lock()
	f.listens[acct]++
	no := f.notEnrol[acct]
	f.mu.Unlock()
	if no {
		return errNotEnrolled
	}
	ch := f.ch(url)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
			on()
		}
	}
}

func (f *fakeEvents) Delete(acct, url string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, url)
	return nil
}

func prCard(name, check string) *Card {
	return &Card{Name: name, Meta: map[string]string{"check": check, "dir": "/x"}}
}

func ghEventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out: " + what)
}

// EMI-472: an event for PR 7 wakes the track that names PR 7 and no other.
func TestGhEventWakesOnlyTheTrackNamingThePR(t *testing.T) {
	t.Setenv("TRACKS_GH_ACCOUNTS", "acme=work")
	src, woke, mu := newFakeEvents(), []string{}, sync.Mutex{}
	w := newGhWatcher(src, func(n string) { mu.Lock(); woke = append(woke, n); mu.Unlock() }, t.Logf)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.reconcile(ctx, ghTargets([]*Card{prCard("a", "pr acme/app#7 merged"), prCard("b", "pr acme/app#8 merged"), prCard("c", "ci main green")}))
	if len(w.running) != 2 {
		t.Fatalf("listeners: %v", w.running)
	}
	src.ch("https://github.com/acme/app/pull/7") <- struct{}{}
	ghEventually(t, "wake", func() bool { mu.Lock(); defer mu.Unlock(); return len(woke) == 1 })
	if woke[0] != "a" {
		t.Fatalf("woke %v", woke)
	}
}

// A 403 marks the account as not enrolled and it is never tried again, other accounts are.
func TestGhEventForbiddenAccountIsNotTriedAgain(t *testing.T) {
	t.Setenv("TRACKS_GH_ACCOUNTS", "acme=work, me=personal")
	src := newFakeEvents()
	src.notEnrol["work"] = true
	w := newGhWatcher(src, func(string) {}, t.Logf)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cards := []*Card{prCard("a", "pr acme/app#7 merged"), prCard("b", "pr me/app#1 merged")}
	w.reconcile(ctx, ghTargets(cards))
	ghEventually(t, "denied", func() bool { w.mu.Lock(); defer w.mu.Unlock(); return w.denied["work"] })
	w.reconcile(ctx, ghTargets(append(cards, prCard("c", "pr acme/app#9 merged"))))
	time.Sleep(50 * time.Millisecond)
	src.mu.Lock()
	defer src.mu.Unlock()
	if src.listens["work"] != 1 || src.listens["personal"] != 1 {
		t.Fatalf("listens %v", src.listens)
	}
}

// Listeners follow the open tracks: a gone or changed check stops its listener and deletes the subscription.
func TestGhEventReconcileStopsGoneListeners(t *testing.T) {
	src := newFakeEvents()
	w := newGhWatcher(src, func(string) {}, t.Logf)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.reconcile(ctx, ghTargets([]*Card{prCard("a", "pr acme/app#7 merged"), prCard("b", "pr acme/app#8 merged")}))
	w.reconcile(ctx, ghTargets([]*Card{prCard("a", "pr acme/app#9 merged")}))
	ghEventually(t, "deleted", func() bool { src.mu.Lock(); defer src.mu.Unlock(); return len(src.deleted) == 2 })
	for pr := range w.running {
		if len(w.running) != 1 || pr.url != "https://github.com/acme/app/pull/9" {
			t.Fatalf("running %v", w.running)
		}
	}
}

// Two tracks on one PR share its listener: an event wakes both, and the one leaving neither stops
// it nor deletes the subscription the other still listens on.
func TestGhEventTracksOnOnePRShareItsListener(t *testing.T) {
	src, woke, mu := newFakeEvents(), map[string]int{}, sync.Mutex{}
	w := newGhWatcher(src, func(n string) { mu.Lock(); woke[n]++; mu.Unlock() }, t.Logf)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.reconcile(ctx, ghTargets([]*Card{prCard("a", "pr acme/app#7 merged"), prCard("b", "pr acme/app#7 approved")}))
	if len(w.running) != 1 {
		t.Fatalf("listeners: %v", w.running)
	}
	src.ch("https://github.com/acme/app/pull/7") <- struct{}{}
	ghEventually(t, "both woke", func() bool { mu.Lock(); defer mu.Unlock(); return woke["a"] == 1 && woke["b"] == 1 })
	w.reconcile(ctx, ghTargets([]*Card{prCard("b", "pr acme/app#7 approved")}))
	src.ch("https://github.com/acme/app/pull/7") <- struct{}{}
	ghEventually(t, "b woke again", func() bool { mu.Lock(); defer mu.Unlock(); return woke["b"] == 2 })
	src.mu.Lock()
	defer src.mu.Unlock()
	if len(src.deleted) != 0 || woke["a"] != 1 {
		t.Fatalf("deleted %v, woke %v", src.deleted, woke)
	}
}

// A listener that dies is restarted after the backoff.
func TestGhEventDeadListenerRestarts(t *testing.T) {
	t.Setenv("TRACKS_GH_ACCOUNTS", "") // the listener counts gh's own login, whatever the machine's env names
	src := &dyingEvents{fakeEvents: newFakeEvents()}
	w := newGhWatcher(src, func(string) {}, t.Logf)
	w.back = func(int) time.Duration { return time.Millisecond }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.reconcile(ctx, ghTargets([]*Card{prCard("a", "pr acme/app#7 merged")}))
	ghEventually(t, "restarts", func() bool { src.mu.Lock(); defer src.mu.Unlock(); return src.listens[""] >= 3 })
}

type dyingEvents struct{ *fakeEvents }

func (d *dyingEvents) Listen(ctx context.Context, acct, url string, on func()) error {
	d.mu.Lock()
	d.listens[acct]++
	d.mu.Unlock()
	return context.DeadlineExceeded
}
