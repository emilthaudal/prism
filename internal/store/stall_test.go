package store

import (
	"path/filepath"
	"testing"
	"time"
)

// startDeskOwned starts a session the desk owns.
func startDeskOwned(t *testing.T, s *Store, id string) {
	t.Helper()
	hookSession(t, s, SessionEvent{Event: SessionStart, ID: "desk-parent", Background: true})
	hookSession(t, s, SessionEvent{Event: SessionStart, ID: id, Background: true, DeskParent: "desk-parent"})
}

func TestAStallHoldsAUsageLimitedSessionAndFreesAnyOther(t *testing.T) {
	now := time.Date(2026, 11, 25, 15, 40, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	s := openAt(t, filepath.Join(t.TempDir(), "tracks.db"), clock)
	for _, id := range []string{"limited", "cut", "fresh"} {
		startDeskOwned(t, s, id)
		hookSession(t, s, SessionEvent{Event: SessionPrompt, ID: id, Prompt: "go", StartPrompt: "go"})
	}
	hookSession(t, s, SessionEvent{Event: SessionAgentStart, ID: "limited", AgentID: "a1", AgentName: "impl"})
	before := now.Add(time.Second)
	now = now.Add(2 * time.Second)
	hookSession(t, s, SessionEvent{Event: SessionTool, ID: "fresh", Activity: "Bash: ls"})
	err := s.MarkStalled([]Stall{
		{ID: "limited", Hold: true, Why: UsageLimitWhy("17:00")},
		{ID: "cut", Why: "its turn ended without a Stop hook"},
		{ID: "fresh", Why: "its turn ended without a Stop hook"},
	}, before)
	if err != nil {
		t.Fatal(err)
	}
	x := session(t, s, "limited")
	eq(t, "limited", []string{x.Status, x.WaitingFor}, []string{"blocked", "usage limit: resets 17:00"})
	if !UsageLimited(x.WaitingFor) {
		t.Error("UsageLimited is false for its own text")
	}
	if agents, _ := s.Subagents(); len(agents) != 0 {
		t.Errorf("subagents outlive the cut turn: %+v", agents)
	}
	eq(t, "cut", session(t, s, "cut").Status, "error")

	// A lost Stop while subagents run is a wait on them, not a cut turn: no stall.
	startDeskOwned(t, s, "waiting")
	hookSession(t, s, SessionEvent{Event: SessionPrompt, ID: "waiting", Prompt: "go", StartPrompt: "go"})
	hookSession(t, s, SessionEvent{Event: SessionAgentStart, ID: "waiting", AgentID: "w1", AgentName: "review"})
	now = now.Add(time.Second)
	if err := s.MarkStalled([]Stall{{ID: "waiting", Why: "its turn ended without a Stop hook"}}, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	eq(t, "waiting on its subagent", session(t, s, "waiting").Status, "working")
	eq(t, "fresh, touched after the read", session(t, s, "fresh").Status, "working")
}
