package tracks

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// milestonesFor sets the track's milestones and ticks the first n.
func milestonesFor(t *testing.T, track string, n int, titles ...string) {
	t.Helper()
	if out, code := do(append([]string{"milestones", track, "set"}, titles...)...); code != 0 {
		t.Fatalf("set: %s", out)
	}
	for i := 1; i <= n; i++ {
		if out, code := do("milestones", track, "tick", string(rune('0'+i))); code != 0 {
			t.Fatalf("tick %d: %s", i, out)
		}
	}
}

// freshHome is the desk's start of cleanup on a runner whose claude ends each turn, as a
// session between turns does; its first turn is over.
func freshHome(t *testing.T) (id, bin string) {
	t.Helper()
	th, bin := startHome(t)
	asDeskInClaude(t, bin)
	streams.env = append(streams.env, fakeStreamSilentEnv+"=0")
	if out, code := do("start", "clean up", "--dir", th, "--name", "cleanup"); code != 0 {
		t.Fatal(out)
	}
	id = fullID("aaaaaaa1")
	eventually(t, "the start's turn to end", func() bool { s, _ := deskSessionRow(t, id); return s.Status == "done" })
	return id, bin
}

// A desk session between turns that reached a milestone with more left is ended when a row
// comes for it, and its track goes on in a fresh session from its card, which takes the row in:
// nothing is held or moved by hand, the row goes with the track (D929, D932, EMI-527).
func TestARowForASessionPastAMilestoneGoesToItsFreshSession(t *testing.T) {
	id, bin := freshHome(t)
	milestonesFor(t, "cleanup", 1, "design agreed", "store done")
	if out, code := seenDo("send", "cleanup", "review found two things"); code != 0 || out != "sent to cleanup\n" {
		t.Fatalf("send: %d %q", code, out)
	}
	fresh := fullID("aaaaaaa2")
	if s, ok := deskSessionRow(t, fresh); !ok || s.Owner != "desk" || s.Track != "cleanup" || s.ParentID != deskClaude {
		t.Fatalf("the fresh session's row: %+v %v", s, ok)
	}
	// The ended session is stopped before the fresh one binds the track (as-1865).
	if s, _ := deskSessionRow(t, id); s.Host != "stopped" {
		t.Errorf("the ended session's host: %q", s.Host)
	}
	if n := notes(t, id); len(n) != 0 {
		t.Errorf("the row stayed on the ended session: %+v", n)
	}
	if n := notes(t, fresh); len(n) != 1 || n[0].Text != "review found two things" || !n[0].Delivered {
		t.Fatalf("the fresh session's rows: %+v", n)
	}
	if n := delivered(t, bin); n != "review found two things\n<end>\n" {
		t.Errorf("delivered %q", n)
	}
	// A row written later for the ended session goes to the fresh one, which takes it in.
	var sb strings.Builder
	if got := wakeCheck("cleanup", id, "[milestone] 2. store done: merged", &sb); got != "woke its session" {
		t.Fatalf("wake: %q %s", got, sb.String())
	}
	if n := notes(t, fresh); len(n) != 2 || n[1].Text != "[milestone] 2. store done: merged" || !n[1].Delivered {
		t.Errorf("the fresh session's rows: %+v", n)
	}
	if recs := streamRecords(); len(recs) != 1 || recs[0].ID != fresh {
		t.Errorf("stream sessions: %+v", recs)
	}
}

// The fresh session starts from the track and its milestones, to confirm or rewrite.
func TestAFreshSessionsStartTextCarriesTheMilestones(t *testing.T) {
	freshHome(t)
	milestonesFor(t, "cleanup", 1, "design agreed", "store done")
	want := "/track cleanup\nMilestones so far:\n1. [x] design agreed\n2. [ ] store done\nConfirm the list still fits the work, or rewrite it (tracks milestones cleanup set …)."
	if got := freshPrompt("cleanup"); got != want {
		t.Errorf("start text %q, want %q", got, want)
	}
}

// A session in a turn is never ended for a milestone: the row goes in at once.
func TestARowGoesIntoAWorkingSessionPastAMilestone(t *testing.T) {
	id, bin := freshHome(t)
	if out, code := seenDo("send", "cleanup", "HANG on the review"); code != 0 {
		t.Fatalf("send: %d %q", code, out)
	}
	milestonesFor(t, "cleanup", 1, "design agreed", "store done")
	if out, code := seenDo("send", "cleanup", "CI is red"); code != 0 || out != "sent to cleanup\n" {
		t.Fatalf("send: %d %q", code, out)
	}
	if n := notes(t, id); len(n) != 2 || !n[1].Delivered {
		t.Errorf("rows %+v", n)
	}
	if n := delivered(t, bin); !strings.HasSuffix(n, "CI is red\n<end>\n") {
		t.Errorf("delivered %q", n)
	}
	if recs := streamRecords(); len(recs) != 1 {
		t.Errorf("a fresh session started: %+v", recs)
	}
}

// A session Emil took over is never ended, whatever its milestones say: his row goes in as it is.
func TestEmilsSessionIsNeverEndedAtAMilestone(t *testing.T) {
	id, bin := freshHome(t)
	milestonesFor(t, "cleanup", 1, "design agreed", "store done")
	bgHook(t, map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": id, "prompt": "I'll take this one"})
	asEmil(t)
	if out, code := do("send", "cleanup", "go with 1"); code != 0 || out != "sent to cleanup\n" {
		t.Fatalf("Emil's send: %d %q", code, out)
	}
	if n := delivered(t, bin); n != "go with 1\n<end>\n" {
		t.Errorf("delivered %q", n)
	}
	if recs := streamRecords(); len(recs) != 1 {
		t.Errorf("a fresh session started: %+v", recs)
	}
}

// With TRACKS_FRESH_SESSION=off, or no milestone left, the row goes to the session as it is.
func TestNoFreshSessionWhenSwitchedOffOrTheLastMilestoneIsReached(t *testing.T) {
	for _, tc := range []struct {
		name, env string
		ticked    int
	}{{"switched off", "off", 1}, {"last milestone", "", 2}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(freshEnv, tc.env)
			_, bin := freshHome(t)
			milestonesFor(t, "cleanup", tc.ticked, "design agreed", "store done")
			if out, code := seenDo("send", "cleanup", "next"); code != 0 || out != "sent to cleanup\n" {
				t.Fatalf("send: %q", out)
			}
			if n := delivered(t, bin); n != "next\n<end>\n" {
				t.Errorf("delivered %q", n)
			}
			if recs := streamRecords(); len(recs) != 1 {
				t.Errorf("a fresh session started: %+v", recs)
			}
		})
	}
}

func TestContextHint(t *testing.T) {
	for _, tc := range []struct {
		tokens int
		owner  string
		want   string
	}{
		{0, "emil", ""},
		{120_000, "emil", "context 120k"},
		{trackCompactAt + 30_000, "emil", "context 280k · /clear or /compact at the next break"},
		{trackCompactAt + 30_000, "desk", "context 280k"},
	} {
		if got := contextHint(tc.tokens, tc.owner); got != tc.want {
			t.Errorf("contextHint(%d, %s) = %q, want %q", tc.tokens, tc.owner, got, tc.want)
		}
	}
}

// The snapshot carries each session's context, and for Emil's own past trackCompactAt the hint.
func TestSnapshotCarriesTheContextHint(t *testing.T) {
	id, _ := deskStarted(t)
	writeContext(t, id, trackCompactAt+30_000)
	bgHook(t, map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": id, "prompt": "I'll take this one"})
	_, c := serveHub(t, newLiveSource(newDeskRunner(io.Discard)))
	_, b := c.req(http.MethodGet, "/v1/snapshot", serveToken, "")
	var raw struct {
		Sessions []map[string]any `json:"sessions"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(raw.Sessions, func(s map[string]any) bool { return s["id"] == id })
	if i < 0 {
		t.Fatalf("session missing: %s", b)
	}
	s := raw.Sessions[i]
	if s["owner"] != "emil" || s["context_tokens"] != float64(trackCompactAt+30_000) || s["context_hint"] != "context 280k · /clear or /compact at the next break" {
		t.Errorf("owner %v, context %v, hint %v", s["owner"], s["context_tokens"], s["context_hint"])
	}
}
