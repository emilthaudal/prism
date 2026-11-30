package tracks

import (
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

// waitHome is stubHome with two more tracks, kid and kid2, each in a session of its own.
func waitHome(t *testing.T) {
	t.Helper()
	stubHome(t)
	for _, n := range []string{"kid", "kid2"} {
		rawCard(t, n, nil)
		if err := setMeta(n, "rex_session", "sess-"+n); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWaitSeesAWholeTurnBetweenTwoPolls(t *testing.T) {
	waitHome(t)
	t0 := time.Date(2026, 11, 22, 21, 0, 0, 0, time.UTC)
	var polls atomic.Int32
	fakeAgents(t, func(sess string) rexResult {
		if sess == "sess-kid" && polls.Add(1) > 3 {
			return agentAtTime("done", "second turn", t0.Add(time.Minute))
		}
		return agentAtTime("done", "first turn", t0)
	})
	out, code := do("wait", "--all", "--timeout", "5s")
	if code != 0 || out != "kid done: second turn\n" {
		t.Errorf("exit %d, output %q", code, out)
	}
}

func TestWaitReportsAnAgentThatExits(t *testing.T) {
	waitHome(t)
	var polls atomic.Int32
	fakeAgents(t, func(sess string) rexResult {
		if sess == "sess-kid2" && polls.Add(1) > 3 {
			return rexResult{} // Rex reports no agent
		}
		return agentAt("working", "", "")
	})
	out, code := do("wait", "--all", "--timeout", "5s")
	if code != 0 || out != "kid2 exited: its agent is gone\nkid2 stalled: its agent has exited and the card is still open\n" {
		t.Errorf("exit %d, output %q", code, out)
	}
}

func TestWaitReportsAnAgentThatCrashedBackToItsShell(t *testing.T) {
	waitHome(t)
	var polls atomic.Int32
	fakeAgents(t, func(sess string) rexResult {
		if sess == "sess-kid" && polls.Add(1) > 3 {
			r := agentAt("idle", "", "")
			r.state.Exited = true
			return r
		}
		return agentAt("working", "", "")
	})
	out, code := do("wait", "--all", "--timeout", "5s")
	if code != 0 || out != "kid exited: its agent is gone\nkid stalled: its agent has exited and the card is still open\n" {
		t.Errorf("exit %d, output %q", code, out)
	}
}

func TestWaitReportsATrackThatIsClosed(t *testing.T) {
	waitHome(t)
	var polls atomic.Int32
	fakeAgents(t, func(string) rexResult {
		if polls.Add(1) == 5 {
			if err := withStore(func(st *store.Store) error { return st.CloseTrack("kid2") }); err != nil {
				t.Error(err)
			}
		}
		return agentAt("working", "", "")
	})
	out, code := do("wait", "--all", "--timeout", "5s")
	if code != 0 || out != "kid2 closed\n" {
		t.Errorf("exit %d, output %q", code, out)
	}
}

func TestWaitDoesNotCallAnUnreadableStoreAClose(t *testing.T) {
	waitHome(t)
	var polls atomic.Int32
	fakeAgents(t, func(string) rexResult {
		// While the store is unreadable no track is polled, so this runs only before it.
		if polls.Add(1) == 5 {
			if err := os.Chmod(dbPath(), 0); err != nil {
				t.Error(err)
			}
		}
		return agentAt("working", "", "")
	})
	t.Cleanup(func() { _ = os.Chmod(dbPath(), 0o600) })
	out, code := do("wait", "--all", "--timeout", "3s")
	if code != 2 || strings.Contains(out, "closed") {
		t.Errorf("exit %d, output %q; want a timeout with no track reported", code, out)
	}
}

func TestWaitPrintsATrackThatTurnsDone(t *testing.T) {
	waitHome(t)
	var polls atomic.Int32
	fakeAgents(t, func(sess string) rexResult {
		if sess == "sess-kid" && polls.Add(1) > 3 {
			return agentAt("done", "", "all tests green")
		}
		return agentAt("working", "", "busy")
	})
	out, code := do("wait", "--all", "--timeout", "5s")
	if code != 0 || out != "kid done: all tests green\n" {
		t.Errorf("exit %d, output %q", code, out)
	}
}

func TestWaitReportsBlockedAndErrorWithOneLinePerTrack(t *testing.T) {
	waitHome(t)
	var rounds atomic.Int32 // boss is polled first in every round, so a flip at boss reaches kid and kid2 together
	fakeAgents(t, func(sess string) rexResult {
		if sess == bossSess {
			rounds.Add(1)
		}
		if rounds.Load() <= 2 {
			return agentAt("working", "", "")
		}
		switch sess {
		case "sess-kid":
			return agentAt("blocked", "permission", "")
		case "sess-kid2":
			return agentAt("error", "", "it broke\n\x1b[31mbadly")
		}
		return agentAt("working", "", "")
	})
	out, code := do("wait", "--all", "--timeout", "5s")
	if code != 0 || !strings.HasPrefix(out, "kid blocked: permission\nkid2 error: it broke badly\n") {
		t.Errorf("exit %d, output %q", code, out)
	}
}

func TestWaitPrintsANewAsk(t *testing.T) {
	waitHome(t)
	var polls atomic.Int32
	fakeAgents(t, func(string) rexResult {
		if polls.Add(1) == 5 {
			if out, code := cardIn("asks:\n1. which database?\n", "card", "kid2"); code != 0 {
				t.Errorf("card: %d %s", code, out)
			}
		}
		return agentAt("working", "", "")
	})
	out, code := do("wait", "--all", "--timeout", "5s")
	if code != 0 || out != "kid2 ask: which database?\n" {
		t.Errorf("exit %d, output %q", code, out)
	}
}

func TestWaitDoesNotReportWhatWasAlreadyThereWhenItStarted(t *testing.T) {
	waitHome(t)
	if out, code := cardIn("asks:\n1. old question?\n", "card", "kid"); code != 0 {
		t.Fatal(out)
	}
	fakeAgents(t, func(sess string) rexResult {
		if sess == "sess-kid" {
			return agentAt("done", "", "finished before wait began")
		}
		return agentAt("working", "", "")
	})
	out, code := do("wait", "--all", "--timeout", "100ms")
	if code != 2 || out != "tracks: no change in any track within 100ms\n" {
		t.Errorf("exit %d, output %q", code, out)
	}
}

func TestWaitTimesOutWithExit2AndNoOutputLines(t *testing.T) {
	waitHome(t)
	fakeAgents(t, func(string) rexResult { return agentAt("working", "", "") })
	start := time.Now()
	out, code := do("wait", "--all", "--timeout", "150ms")
	if code != 2 || strings.Contains(out, "kid ") {
		t.Errorf("exit %d, output %q", code, out)
	}
	if took := time.Since(start); took < 150*time.Millisecond || took > 3*time.Second {
		t.Errorf("took %v for a 150ms timeout", took)
	}
}

func TestWaitRefusals(t *testing.T) {
	waitHome(t)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"wait", "--all", "--timeout", "soon"}, "--timeout is a duration"},
		{[]string{"wait", "boss"}, "usage: tracks wait"},
		{[]string{"wait"}, "usage: tracks wait"},
	} {
		out, code := do(c.args...)
		if code == 0 || !strings.Contains(out, c.want) {
			t.Errorf("%v: exit %d, output %q, want %q", c.args, code, out, c.want)
		}
	}
}
