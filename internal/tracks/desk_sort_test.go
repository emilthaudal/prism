package tracks

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

// sortHome starts a desk track with check set and a desk runner past its first watch, and
// makes the sorter answer verdict, counting its calls.
func sortHome(t *testing.T, verdict string, err error) (desk *deskRunner, id string, calls *int) {
	t.Helper()
	th, bin := startHome(t)
	asDeskInClaude(t, bin)
	if out, code := do("start", "clean up", "--dir", th, "--name", "cleanup"); code != 0 {
		t.Fatal(out)
	}
	if out, code := cardIn("check: pr 12 green\n", "card", "cleanup"); code != 0 {
		t.Fatal(out)
	}
	desk = newDeskRunner(io.Discard)
	desk.watchOnce()
	calls = new(int)
	old := deskSorter
	deskSorter = func(_ context.Context, report string) (string, error) {
		*calls++
		return verdict, err
	}
	t.Cleanup(func() { deskSorter = old })
	return desk, fullID("aaaaaaa1"), calls
}

func TestAQuietDoneFromATrackWithACheckIsLoggedWithoutWakingTheDesk(t *testing.T) {
	desk, id, calls := sortHome(t, "quiet", nil)
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "Opened PR 12; CI runs.\nDetail."})
	lines, reports := desk.watchOnce()
	if len(lines) != 0 || len(reports) != 1 || *calls != 1 {
		t.Fatalf("lines %q, %d reports, %d sorter calls", lines, len(reports), *calls)
	}
	log := loggedByDesk(t)
	if len(log) != 1 || log[0].Track != "cleanup" || log[0].Did != "cleanup done, held back by the sorter: Opened PR 12; CI runs." {
		t.Fatalf("handled log: %+v", log)
	}
	old := heldWake
	heldWake = 0
	defer func() { heldWake = old }()
	if lines, _ := desk.watchOnce(); len(lines) != 1 || !strings.HasSuffix(lines[0], ": cleanup done") {
		t.Errorf("the batch line: %q", lines)
	}
}

func TestADoneTheSorterIsNotSureOfReachesTheDesk(t *testing.T) {
	for _, c := range []struct {
		name    string
		verdict string
		err     error
	}{
		{"desk", "desk", nil},
		{"not one word", "quiet, I think", nil},
		{"failed", "quiet", errors.New("timed out")},
	} {
		t.Run(c.name, func(t *testing.T) {
			desk, id, calls := sortHome(t, c.verdict, c.err)
			bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "Opened PR 12."})
			if lines, _ := desk.watchOnce(); len(lines) != 1 || lines[0] != "cleanup done: Opened PR 12." || *calls != 1 {
				t.Errorf("lines %q, %d calls", lines, *calls)
			}
			if n := len(loggedByDesk(t)); n != 0 {
				t.Errorf("logged %d", n)
			}
		})
	}
}

// The card guard: a done from a track with no check, an open ask or every milestone met
// reaches the desk without asking the sorter, and so does every done with the sorter off.
func TestADoneTheCardSaysMayNeedTheDeskSkipsTheSorter(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(t *testing.T)
	}{
		{"no check", func(t *testing.T) { cardIn("check:\n", "card", "cleanup") }},
		{"an ask", func(t *testing.T) { cardIn("asks:\nWhich window? Recommend: 72h.\n", "card", "cleanup") }},
		{"plan met", func(t *testing.T) {
			do("milestones", "cleanup", "set", "one")
			do("milestones", "cleanup", "tick", "1")
		}},
		{"sorter off", func(t *testing.T) { t.Setenv(deskSorterEnv, "off") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			desk, id, calls := sortHome(t, "quiet", nil)
			c.set(t)
			bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "Opened PR 12."})
			if lines, _ := desk.watchOnce(); len(lines) != 1 || *calls != 0 {
				t.Errorf("lines %q, %d calls", lines, *calls)
			}
		})
	}
}

func TestDeliveredNotesAndQueuedStartsAreHeld(t *testing.T) {
	for line, want := range map[string]string{
		deliveredNote + "cleanup":                          "note delivered to cleanup",
		"cleanup" + startedFromQueue + "aaaaaaa1":          "cleanup started from the queue",
		"cleanup started from the queue, but: no slot":     "",
		"could not deliver note to cleanup, it stays held": "",
		"cleanup done: delivered note to the reviewer":     "",
		"cleanup done: review started from the queue as x": "",
	} {
		if got := heldLine(line); got != want {
			t.Errorf("%q: %q, want %q", line, got, want)
		}
	}
}

// Events that come within deskSettle of each other go to an idle desk as one turn; Emil's
// message doesn't wait and takes the events queued so far.
func TestEventsWithinTheSettleShareOneTurn(t *testing.T) {
	decisionHome(t, "alpha")
	old := deskSettle
	deskSettle = 50 * time.Millisecond
	defer func() { deskSettle = old }()
	var stdin bytes.Buffer
	desk := newDeskRunner(io.Discard)
	desk.stdin, desk.alive, desk.session, desk.since = nopCloser{&stdin}, true, fakeDeskSession, time.Now()
	written := func() string {
		desk.mu.Lock()
		defer desk.mu.Unlock()
		return stdin.String()
	}

	desk.event("one done: a")
	desk.event("two done: b")
	if w := written(); w != "" {
		t.Fatalf("the desk's turn did not wait: %s", w)
	}
	eventually(t, "the settled turn", func() bool { return written() != "" })
	if w := written(); w != string(userMessage("Events:\n- one done: a\n- two done: b")) {
		t.Fatalf("turn: %s", w)
	}

	deskResult(desk)
	desk.mu.Lock()
	stdin.Reset()
	desk.mu.Unlock()
	desk.event("three done: c")
	if _, err := desk.post("hello"); err != nil {
		t.Fatal(err)
	}
	if w := written(); !strings.Contains(w, "Emil: hello") || !strings.Contains(w, "three done: c") {
		t.Fatalf("Emil's message waited, or left the event behind: %s", w)
	}
	time.Sleep(80 * time.Millisecond)
	if n := strings.Count(written(), "\n"); n != 1 {
		t.Errorf("the settle started a second turn: %s", written())
	}
}
