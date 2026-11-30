package tracks

import (
	"strings"
	"testing"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

// stuckSession starts a desk track whose session has ended a turn, with stuckAfter zero.
func stuckSession(t *testing.T) (id string, seen map[string]deskSeen) {
	t.Helper()
	th, bin := startHome(t)
	asDeskInClaude(t, bin)
	old := stuckAfter
	stuckAfter = 0
	t.Cleanup(func() { stuckAfter = old })
	if out, code := do("start", "clean up", "--dir", th, "--name", "cleanup"); code != 0 {
		t.Fatal(out)
	}
	id = fullID("aaaaaaa1")
	seen = map[string]deskSeen{}
	if _, err := pollDesk(seen, true); err != nil {
		t.Fatal(err)
	}
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "waiting"})
	// The poll that delivers the stop's report says nothing else about the session.
	if _, err := pollDesk(seen, false); err != nil {
		t.Fatal(err)
	}
	return id, seen
}

func TestADeskTrackWaitingWithNothingToWakeItIsStuck(t *testing.T) {
	_, seen := stuckSession(t)
	if out, code := cardIn("waiting_on: the production deploy of PR 175\n", "card", "cleanup"); code != 0 {
		t.Fatal(out)
	}
	lines, err := pollDesk(seen, false)
	want := `cleanup stuck: waits on "the production deploy of PR 175" with no check and no live agent to wake it`
	if err != nil || len(lines) != 1 || lines[0] != want {
		t.Fatalf("%v %q", err, lines)
	}
	if lines, _ := pollDesk(seen, false); len(lines) != 0 {
		t.Errorf("said it twice in one turn: %q", lines)
	}
}

func TestAWhereThatSaysItWaitsIsStuckWithoutACheck(t *testing.T) {
	_, seen := stuckSession(t)
	if out, code := cardIn("where: Deploy is rolling out; retry in 15 min.\n", "card", "cleanup"); code != 0 {
		t.Fatal(out)
	}
	lines, err := pollDesk(seen, false)
	if err != nil || len(lines) != 1 || !strings.HasPrefix(lines[0], `cleanup stuck: says "Deploy is rolling out; retry in 15 min."`) {
		t.Fatalf("%v %q", err, lines)
	}
}

func TestACheckOrAnAskOrAWorkingSubagentIsSomethingToWakeIt(t *testing.T) {
	_, seen := stuckSession(t)
	if out, code := cardIn("waiting_on: review\ncheck: pr 7 approved\n", "card", "cleanup"); code != 0 {
		t.Fatal(out)
	}
	if lines, _ := pollDesk(seen, false); len(lines) != 0 {
		t.Errorf("with a check: %q", lines)
	}
	if out, code := cardIn("check:\nasks:\nWhich window? Recommend: 72h.\n", "card", "cleanup"); code != 0 {
		t.Fatal(out)
	}
	if lines, _ := pollDesk(seen, false); len(lines) != 0 {
		t.Errorf("with an ask: %q", lines)
	}
}

func TestADeskTrackWithEveryMilestoneMetIsFinished(t *testing.T) {
	_, seen := stuckSession(t)
	if out, code := do("milestones", "cleanup", "set", "one", "two"); code != 0 {
		t.Fatal(out)
	}
	if out, code := do("milestones", "cleanup", "tick", "1"); code != 0 {
		t.Fatal(out)
	}
	if lines, _ := pollDesk(seen, false); len(lines) != 0 {
		t.Errorf("one milestone left: %q", lines)
	}
	if out, code := do("milestones", "cleanup", "tick", "2"); code != 0 {
		t.Fatal(out)
	}
	lines, err := pollDesk(seen, false)
	if err != nil || len(lines) != 1 || !strings.HasPrefix(lines[0], "cleanup finished: every milestone is met") {
		t.Fatalf("%v %q", err, lines)
	}
}

func TestIdleSignalReadsTheCard(t *testing.T) {
	done := store.Milestone{Title: "a", ReachedAt: time.Now()}
	cases := []struct {
		name   string
		v      store.View
		ms     []store.Milestone
		reason string
	}{
		{"nothing", store.View{Resolved: store.Resolved{Track: store.Track{Where: "Building the parser."}}}, nil, ""},
		{"waits in where", store.View{Resolved: store.Resolved{Track: store.Track{Where: "Waiting 10 min for CI.\nmore"}}}, nil, "stuck"},
		{"waits on second line only", store.View{Resolved: store.Resolved{Track: store.Track{Where: "PR merged.\nwaiting on nothing"}}}, nil, ""},
		{"check", store.View{Resolved: store.Resolved{Track: store.Track{WaitingOn: "x", Check: "pr 1 merged"}}}, nil, ""},
		{"all met", store.View{}, []store.Milestone{done, done}, "finished"},
		{"one open", store.View{}, []store.Milestone{done, {Title: "b"}}, ""},
		{"ask", store.View{Asks: []store.Ask{{}}, Resolved: store.Resolved{Track: store.Track{WaitingOn: "x"}}}, nil, ""},
	}
	for _, c := range cases {
		if got, _ := idleSignal(c.v, c.ms); got != c.reason {
			t.Errorf("%s: %q, want %q", c.name, got, c.reason)
		}
	}
}
