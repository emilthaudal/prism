package tracks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// deskSendHome is stubHome with a desk running: kid and solo are tracks, and both agents run idle in ansSess.
func deskSendHome(t *testing.T) (bin string) {
	t.Helper()
	_, bin = stubHome(t)
	trackIn(t, "kid")
	rawCard(t, "solo", nil)
	asDesk(t)
	return bin
}

// The desk writes only to the sessions it runs: a track whose agent runs in a Rex pane gets
// nothing typed into it.
func TestTheDeskDoesNotTypeIntoATrackItDoesNotRun(t *testing.T) {
	bin := deskSendHome(t)
	for _, track := range []string{"solo", "kid"} {
		if out, code := seenDo("send", track, "lint is red on #212"); code == 0 || !strings.Contains(out, track+" has no session the desk runs") {
			t.Errorf("send %s: %d %q", track, code, out)
		}
	}
	nothingTyped(t, bin)
}

func TestADeskMessageIsNotEmilsAnswer(t *testing.T) {
	th, _ := setup(t)
	t.Setenv("REX_SESSION", "s5")
	card(t, th, "tr", "focus", "s5", "w", "1. merge #212?")
	importNow(t)
	if k := classify("[desk] approve merge, Emil agreed"); k != "system" {
		t.Errorf("a desk message classifies as %q", k)
	}
	if k := classify("[desk]yes"); k == "system" {
		t.Error("a prompt that only looks like the desk's mark counts as the system's")
	}
	hook(t, `{"hook_event_name":"UserPromptSubmit","prompt":"[desk] yes, merge it","cwd":"/c"}`)
	if a := loadCardMust(t, "tr").Meta["answered"]; a != "" {
		t.Errorf("a desk message stamped answered: %s", a)
	}
}

func TestTheDeskNoLongerRaisesOrPicksUpAsks(t *testing.T) {
	deskHome(t)
	asDesk(t)
	for _, args := range [][]string{
		{"desk", "ask", "kid", "merge #212?", "--recommend", "yes"},
		{"desk", "pickup", "1"},
	} {
		if out, code := do(args...); code == 0 || !strings.Contains(out, "the desk no longer raises asks in the pane: it brings Emil's decisions to him in its chat") {
			t.Errorf("%v: %d %q", args, code, out)
		}
	}
	if doc := readDesk(t); len(doc.Asks) != 0 || len(doc.Answers) != 0 {
		t.Errorf("a refused command wrote to the desk: %+v", doc)
	}
}

// pressD presses d in a pane and runs what it starts, as the program would.
func pressD(t *testing.T, m *paneModel) deskDoneMsg {
	t.Helper()
	_, cmd := m.Update(tea.KeyPressMsg{Text: "d"})
	if cmd == nil || !m.deskStarting {
		t.Fatalf("d started nothing: cmd %v, starting %v, status %q", cmd, m.deskStarting, m.status)
	}
	msg, ok := cmd().(deskDoneMsg)
	if !ok {
		t.Fatalf("d returned %T", msg)
	}
	return msg
}

func TestDStartsTheDeskWhenNoneRunsAndSwitchesToIt(t *testing.T) {
	_, bin, _ := deskStartHome(t)
	m := newPane()
	plain(m, 120, 30)
	msg := pressD(t, m)
	if msg.status != "Started the desk" || !msg.switched {
		t.Errorf("d with no desk: %+v", msg)
	}
	if doc := readDesk(t); doc.Session != "session:new-0001" {
		t.Errorf("the desk is bound to %q", doc.Session)
	}
	if calls := rexCalls(bin); !strings.Contains(calls, "session.select session_id=session:new-0001") {
		t.Errorf("d did not switch Rex to the new desk:\n%s", calls)
	}
	m.Update(msg)
	if m.deskStarting || m.status != "Started the desk" || m.desk.session != "session:new-0001" {
		t.Errorf("after d: starting %v, status %q, desk %q", m.deskStarting, m.status, m.desk.session)
	}
}

func TestDOpensARunningDeskWithoutStartingAnother(t *testing.T) {
	_, bin, _ := deskStartHome(t)
	bindDesk(t, ansSess)
	m := newPane()
	plain(m, 120, 30)
	msg := pressD(t, m)
	if msg.status != "" || !msg.switched {
		t.Errorf("d on a running desk: %+v", msg)
	}
	if _, err := os.Stat(filepath.Join(bin, "rex.newargs")); err == nil {
		t.Error("d started a second desk")
	}
	if calls := rexCalls(bin); !strings.Contains(calls, "session.select session_id="+ansSess) {
		t.Errorf("d did not switch Rex to the desk:\n%s", calls)
	}
}

func TestDReplacesADeskWhoseAgentIsGone(t *testing.T) {
	_, bin, _ := deskStartHome(t)
	bindDesk(t, ansSess)
	os.Remove(filepath.Join(bin, "status"))
	m := newPane()
	plain(m, 120, 30)
	if msg := pressD(t, m); msg.status != "Started the desk" {
		t.Errorf("d on a gone desk: %+v", msg)
	}
	if doc := readDesk(t); doc.Session != "session:new-0001" {
		t.Errorf("the desk is bound to %q", doc.Session)
	}
}

func TestDStartsNothingWhenRexDoesNotAnswer(t *testing.T) {
	_, bin, _ := deskStartHome(t)
	bindDesk(t, ansSess)
	if err := os.WriteFile(filepath.Join(bin, "rex.down"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	m := newPane()
	plain(m, 120, 30)
	msg := pressD(t, m)
	if !strings.HasPrefix(msg.status, "could not") || msg.switched {
		t.Errorf("d with Rex down: %+v", msg)
	}
	if doc := readDesk(t); doc.Session != ansSess {
		t.Errorf("the desk moved to %q", doc.Session)
	}
}

// The floating pane runs in the session it floats over, which may be a track's: d there is
// Emil's key, not a track starting the desk, which tracks desk start refuses.
func TestDStartsTheDeskFromAFloatOverATrack(t *testing.T) {
	deskStartHome(t)
	t.Setenv("REX_SESSION", "session:x-sa") // the plain track's session
	if out, code := do("desk", "start"); code == 0 || !strings.Contains(out, "a track does not start the desk") {
		t.Fatalf("tracks desk start from a track: %d %s", code, out)
	}
	m := newPane()
	m.float = true
	plain(m, 120, 30)
	msg := pressD(t, m)
	if msg.status != "Started the desk" || !msg.switched {
		t.Fatalf("d over a track: %+v", msg)
	}
	if _, cmd := m.Update(msg); cmd == nil {
		t.Error("the float stayed open after d switched to the desk")
	} else if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Errorf("the float ran %T after d, not quit", cmd())
	}
}

// The start can take seconds, and keys still work meanwhile: a new track's request typed in that
// time keeps the float open.
func TestTheFloatKeepsARequestTypedWhileDStarts(t *testing.T) {
	deskStartHome(t)
	m := newPane()
	m.float = true
	plain(m, 120, 30)
	msg := pressD(t, m)
	key(m, "n")
	typeText(m, "half")
	if _, cmd := m.Update(msg); cmd != nil {
		if _, ok := cmd().(tea.QuitMsg); ok {
			t.Fatal("the float quit over a half-typed request")
		}
	}
	if m.form == nil || m.status != "Started the desk" {
		t.Errorf("form %v, status %q", m.form != nil, m.status)
	}
}

func TestASecondDWaitsForTheFirst(t *testing.T) {
	deskStartHome(t)
	m := newPane()
	plain(m, 120, 30)
	pressD(t, m)
	if _, cmd := m.Update(tea.KeyPressMsg{Text: "d"}); cmd != nil || m.status != "Still opening the desk" {
		t.Errorf("second d: cmd %v, status %q", cmd, m.status)
	}
}
