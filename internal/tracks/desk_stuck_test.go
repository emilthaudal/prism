package tracks

import (
	"errors"
	"slices"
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

func TestAParkedTrackSaysNothingWhenIdle(t *testing.T) {
	v := store.View{Track: store.Track{Name: "x", Mode: "parked"}}
	done := store.Milestone{Title: "a", ReachedAt: time.Now()}
	if reason, _ := idleSignal(v, []store.Milestone{done}); reason != "" {
		t.Errorf("parked track said %q", reason)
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

func TestABackgroundWatcherIsSomethingToWakeIt(t *testing.T) {
	id, seen := stuckSession(t)
	if out, code := cardIn("waiting_on: CI on main\n", "card", "cleanup"); code != 0 {
		t.Fatal(out)
	}
	poll := func() []string {
		t.Helper()
		pollDesk(seen, false) // delivers the stop's report
		lines, err := pollDesk(seen, false)
		if err != nil {
			t.Fatal(err)
		}
		return lines
	}
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "watching CI",
		"background_tasks": []any{map[string]any{"id": "b1", "type": "shell", "status": "running", "description": "watch CI"}}})
	if lines := poll(); len(lines) != 0 {
		t.Errorf("a live shell watcher read as stuck: %q", lines)
	}
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "still waiting",
		"background_tasks": []any{}, "session_crons": []any{map[string]any{"id": "c1", "schedule": "*/5 * * * *", "recurring": true, "prompt": "check CI"}}})
	if lines := poll(); len(lines) != 0 {
		t.Errorf("a scheduled wakeup read as stuck: %q", lines)
	}
	// The watcher ended, which woke the session, and this turn ended with nothing in flight.
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "still waiting", "background_tasks": []any{}})
	if lines := poll(); len(lines) != 1 || !strings.HasPrefix(lines[0], "cleanup stuck: waits on") {
		t.Fatalf("a watcher that ended still counted: %q", lines)
	}
	var agents []store.Subagent
	if err := withBareStore(func(st *store.Store) (err error) { agents, err = st.Subagents(); return err }); err != nil || len(agents) != 0 {
		t.Errorf("a watcher showed as a subagent: %v %+v", err, agents)
	}
}

func TestEmilsOwnFinishedTrackGetsACloseAskOnce(t *testing.T) {
	id, _ := stuckSession(t)
	// Emil types into the session: it is his now, and the desk no longer hears of it.
	bgHook(t, map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": id, "prompt": "finish it up"})
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "Done.", "background_tasks": []any{}})
	if out, code := do("milestones", "cleanup", "set", "one"); code != 0 {
		t.Fatal(out)
	}
	run := func() string {
		t.Helper()
		var out, errb strings.Builder
		if err := runChecks(false, func(string, check) (string, error) { return yes, nil }, &out, &errb); err != nil {
			t.Fatal(err)
		}
		return out.String() + errb.String()
	}
	asks := func() []store.Ask {
		t.Helper()
		var v store.View
		if err := withStore(func(st *store.Store) (err error) { v, err = st.Get("cleanup"); return err }); err != nil {
			t.Fatal(err)
		}
		return v.Asks
	}
	if out := run(); strings.Contains(out, "asked to close") || len(asks()) != 0 {
		t.Fatalf("asked with a milestone open: %q", out)
	}
	if out, code := do("milestones", "cleanup", "tick", "1"); code != 0 {
		t.Fatal(out)
	}
	if out := run(); !strings.Contains(out, "cleanup: every milestone met and idle, asked to close") {
		t.Fatalf("no close ask: %q", out)
	}
	if a := asks(); len(a) != 1 || a[0].Text != finishedCloseAsk {
		t.Fatalf("asks: %+v", a)
	}
	// Emil drops the ask: the next run does not put it back.
	if out, code := cardIn("asks:\n", "card", "cleanup"); code != 0 {
		t.Fatal(out)
	}
	if out := run(); strings.Contains(out, "asked to close") || len(asks()) != 0 {
		t.Errorf("asked again: %q", out)
	}
}

// EMI-543: a check that errors every run wakes nothing, so the track reads as stuck.
func TestAnErroringCheckDoesNotCountAsSomethingToWakeIt(t *testing.T) {
	_, seen := stuckSession(t)
	if out, code := cardIn("waiting_on: review\ncheck: pr 7 approved\n", "card", "cleanup"); code != 0 {
		t.Fatal(out)
	}
	// Past the limit the failing run has asked, and that ask is already someone's to act on;
	// stuck speaks when the count stands without one.
	if err := saveCheckErrors(map[string]checkFailure{"cleanup: pr 7 approved": {Count: checkErrorLimit, Last: errors.New("boom").Error()}}); err != nil {
		t.Fatal(err)
	}
	lines, err := pollDesk(seen, false)
	if err != nil || len(lines) != 1 || !strings.Contains(lines[0], "stuck: waits on \"review\" with a check that keeps erroring") {
		t.Fatalf("%v %q", err, lines)
	}
}

// A track's earlier, ended runs sit done too; only its newest session may say it is stuck.
func TestOnlyATracksNewestSessionSpeaksForIt(t *testing.T) {
	now := time.Now()
	list := []store.Session{
		{ID: "old1", TrackID: 7, UpdatedAt: now.Add(-72 * time.Hour)},
		{ID: "live", TrackID: 7, UpdatedAt: now},
		{ID: "old2", TrackID: 7, UpdatedAt: now.Add(-24 * time.Hour)},
		{ID: "other", TrackID: 8, UpdatedAt: now.Add(-time.Hour)},
		{ID: "loose"},
	}
	got := newestPerTrack(list)
	if len(got) != 2 || got[7] != "live" || got[8] != "other" {
		t.Errorf("%v", got)
	}
}

func TestAStoppedSessionWaitingWithNothingToWakeItIsStuck(t *testing.T) {
	id, seen := stuckSession(t)
	bgHook(t, map[string]any{"hook_event_name": "SessionEnd", "session_id": id, "reason": "other"})
	if out, code := cardIn("waiting_on: review\n", "card", "cleanup"); code != 0 {
		t.Fatal(out)
	}
	if lines, _ := pollDesk(seen, false); !slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, "cleanup stuck:") }) {
		t.Fatalf("%q", lines)
	}
}

// A check outside the vocabulary is refused with the forms listed, instead of sitting on the card
// unrun; an empty check: still clears it.
func TestCardRefusesACheckOutsideTheVocabulary(t *testing.T) {
	deskStarted(t)
	out, code := cardIn("check: whiteaway/order-service#781 deployed to production\n", "card", "cleanup")
	if code == 0 || !strings.Contains(out, "not a check") || !strings.Contains(out, "ci BRANCH green") {
		t.Fatalf("%d %q", code, out)
	}
	if v, _ := getView("cleanup"); v.Track.Check != "" {
		t.Errorf("check kept: %q", v.Track.Check)
	}
	if out, code := cardIn("check:\nwaiting_on: the deploy\n", "card", "cleanup"); code != 0 {
		t.Fatalf("clearing: %d %q", code, out)
	}
}

func TestCardRefusesACheckThatErrors(t *testing.T) {
	deskStarted(t)
	old := cardCheckEval
	t.Cleanup(func() { cardCheckEval = old })
	cardCheckEval = func(string, check) (string, error) { return "", errors.New("dir is not a git repo") }
	out, code := cardIn("check: pr 7 approved\n", "card", "cleanup")
	if code == 0 || !strings.Contains(out, "errors when run") || !strings.Contains(out, "pr owner/repo#N") {
		t.Fatalf("%d %q", code, out)
	}
	if v, _ := getView("cleanup"); v.Track.Check != "" {
		t.Errorf("check kept: %q", v.Track.Check)
	}
}
