package tracks

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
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

func startCount(t *testing.T, bin string) string {
	t.Helper()
	return strings.TrimSpace(fileText(t, filepath.Join(bin, "claude.n")))
}

// A desk session that reached a milestone with more left takes a note at once while it works,
// typed in. Stopped, it is ended before the next note it would get, and its track goes on in a
// fresh session from its card, which gets the note at its first stop.
func TestADeskSessionPastAMilestoneGoesOnInAFreshSession(t *testing.T) {
	id, bin := deskStarted(t)
	calls := filepath.Join(bin, "claude.calls")
	milestonesFor(t, "cleanup", 1, "design agreed", "store done")

	if out, code := do("send", "cleanup", "CI is red"); code != 0 || out != "delivered to cleanup\n" {
		t.Fatalf("send to the working session: %d %q", code, out)
	}
	if c := fileText(t, calls); c != "attach aaaaaaa1\n" {
		t.Fatalf("a working session was not typed into: %q", c)
	}
	os.Remove(calls)

	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "Design agreed, ticked 1."})
	if out, code := do("send", "cleanup", "review found two things"); code != 0 || !strings.HasPrefix(out, "held for cleanup: it goes on in a fresh session first") {
		t.Fatalf("send to the stopped session: %d %q", code, out)
	}
	if out := waitDesk(t); !strings.Contains(out, "cleanup"+freshStarted+"aaaaaaa2\n") || strings.Contains(out, "delivered") {
		t.Fatalf("wait --desk at the stop:\n%s", out)
	}
	if c := fileText(t, calls); c != "stop aaaaaaa1\n" {
		t.Errorf("claude calls: %q", c)
	}
	if args := fileText(t, filepath.Join(bin, "claude.bgargs")); !strings.HasPrefix(args, "--bg\n-n\ncleanup\n") || !strings.HasSuffix(args, "\n/track cleanup\n") {
		t.Errorf("the fresh session started with:\n%s", args)
	}
	fresh := fullID("aaaaaaa2")
	if s, ok := deskSessionRow(t, fresh); !ok || s.Owner != "desk" || s.Track != "cleanup" || s.ParentID != deskClaude {
		t.Fatalf("the fresh session's row: %+v %v", s, ok)
	}
	// The ended session is stopped before its SessionEnd hook comes, so the fresh one can bind
	// the track (as-1865: bb43be73's bind was refused while 440cead3 still looked alive).
	if s, _ := deskSessionRow(t, id); s.Host != "stopped" {
		t.Errorf("the ended session's host: %q", s.Host)
	}
	if n := notes(t, id); len(n) != 1 || n[0].Text != "CI is red" {
		t.Errorf("the held note stayed on the ended session: %+v", n)
	}
	if n := notes(t, fresh); len(n) != 1 || !n[0].Held || n[0].Text != "review found two things" {
		t.Fatalf("the fresh session's note: %+v", n)
	}

	// The ended session's stop is no news, and the fresh one is not ended again for the same milestone.
	bgHook(t, map[string]any{"hook_event_name": "SessionEnd", "session_id": id})
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": fresh, "last_assistant_message": "Bound to cleanup."})
	if out := waitDesk(t); strings.Contains(out, "stopped") || strings.Contains(out, freshStarted) || !strings.Contains(out, "delivered note to cleanup\n") {
		t.Fatalf("after the fresh session's first stop:\n%s", out)
	}
	if c := fileText(t, calls); !strings.HasSuffix(c, "attach aaaaaaa2\n") {
		t.Errorf("claude calls:\n%s", c)
	}
	if n := fileText(t, filepath.Join(bin, "claude.notes")); !strings.Contains(n, "review found two things") {
		t.Errorf("delivered %q", n)
	}
	if got := heldLine("cleanup" + freshStarted + "aaaaaaa2"); got != "cleanup went on in a fresh session" {
		t.Errorf("the sorter reads the line as %q", got)
	}
}

// tracks send to an idle desk session past a milestone holds the note for the watch.
func TestSendHoldsANoteForASessionPastAMilestone(t *testing.T) {
	id, bin := deskStarted(t)
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "ok"})
	milestonesFor(t, "cleanup", 1, "design agreed", "store done")
	if out, code := do("send", "cleanup", "next"); code != 0 || out != "held for cleanup: it goes on in a fresh session first, then the watch delivers it\n" {
		t.Fatalf("send: %d %q", code, out)
	}
	if exists(filepath.Join(bin, "claude.calls")) {
		t.Errorf("send touched the session: %s", fileText(t, filepath.Join(bin, "claude.calls")))
	}
}

// A session Emil took over is never ended, whatever its milestones say: his note goes in as it is.
func TestTheWatchNeverEndsEmilsSessionAtAMilestone(t *testing.T) {
	id, bin := deskStarted(t)
	milestonesFor(t, "cleanup", 1, "design agreed", "store done")
	bgHook(t, map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": id, "prompt": "I'll take this one"})
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	if out, code := do("send", "cleanup", "go with 1"); code != 0 || out != "delivered to cleanup\n" {
		t.Fatalf("Emil's send: %d %q", code, out)
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", deskClaude)
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "ok"})
	if out := waitDesk(t); strings.Contains(out, freshStarted) {
		t.Fatalf("wait --desk:\n%s", out)
	}
	if n := startCount(t, bin); n != "1" {
		t.Errorf("started %s sessions", n)
	}
	if c := fileText(t, filepath.Join(bin, "claude.calls")); c != "attach aaaaaaa1\n" {
		t.Errorf("Emil's note did not go to his session:\n%s", c)
	}
}

// With TRACKS_FRESH_SESSION=off, or no milestone left, the note goes to the session as before.
func TestNoFreshSessionWhenSwitchedOffOrTheLastMilestoneIsReached(t *testing.T) {
	for _, tc := range []struct {
		name, env string
		ticked    int
	}{{"switched off", "off", 1}, {"last milestone", "", 2}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(freshEnv, tc.env)
			id, bin := deskStarted(t)
			milestonesFor(t, "cleanup", tc.ticked, "design agreed", "store done")
			bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "ok"})
			if out, code := do("send", "cleanup", "next"); code != 0 || out != "delivered to cleanup\n" {
				t.Fatalf("send: %q", out)
			}
			if out := waitDesk(t); strings.Contains(out, freshStarted) {
				t.Fatalf("wait --desk:\n%s", out)
			}
			if n := startCount(t, bin); n != "1" {
				t.Errorf("started %s sessions", n)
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

// A note held for a session after its track went on in a fresh one moves to the fresh session:
// the watch never resumes the ended one beside it (EMI-527).
func TestAHeldNoteOfAReplacedSessionGoesToItsReplacement(t *testing.T) {
	id, bin := deskStarted(t)
	calls := filepath.Join(bin, "claude.calls")
	milestonesFor(t, "cleanup", 1, "design agreed", "store done")
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "Design agreed, ticked 1."})
	if out, code := do("send", "cleanup", "first"); code != 0 {
		t.Fatalf("send: %d %q", code, out)
	}
	waitDesk(t)
	bgHook(t, map[string]any{"hook_event_name": "SessionEnd", "session_id": id})
	fresh := fullID("aaaaaaa2")
	before := fileText(t, calls)

	db, err := sql.Open("sqlite", "file:"+dbPath())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO messages (session_id, from_kind, kind, text, created_at, held) VALUES (?, 'system', 'note', 'milestone 4', '2026-12-01T10:23:30', 1)`, id); err != nil {
		t.Fatal(err)
	}
	waitDesk(t)
	if c := fileText(t, calls); c != before {
		t.Errorf("the watch touched the ended session:\n%s", c)
	}
	if n := notes(t, id); len(n) != 0 {
		t.Errorf("the note stayed on the ended session: %+v", n)
	}
	if n := notes(t, fresh); !slices.ContainsFunc(n, func(x noteRow) bool { return x.Text == "milestone 4" && x.Held }) {
		t.Errorf("the fresh session's notes: %+v", n)
	}
}

// The same watch that started a fresh session delivers the moved note at that session's first
// stop. With one seen map across polls, as prism server keeps, the note used to stay held until
// another send to the track pushed it (D929, D932 on 8 Dec).
func TestOneWatchDeliversTheMovedNoteAtTheFreshSessionsFirstStop(t *testing.T) {
	id, _ := deskStarted(t)
	milestonesFor(t, "cleanup", 1, "design agreed", "store done")
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "Design agreed, ticked 1."})
	if out, code := do("send", "cleanup", "Emil's answer: ink"); code != 0 || !strings.HasPrefix(out, "held for cleanup") {
		t.Fatalf("send to the stopped session: %d %q", code, out)
	}
	seen := map[string]deskSeen{}
	lines, err := pollDesk(seen, false)
	if err != nil || !slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, freshStarted) }) {
		t.Fatalf("first poll: %v %q", err, lines)
	}
	fresh := fullID("aaaaaaa2")
	bgHook(t, map[string]any{"hook_event_name": "SessionEnd", "session_id": id})
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": fresh, "last_assistant_message": "Bound to cleanup."})
	lines, err = pollDesk(seen, false)
	if err != nil || !slices.Contains(lines, "delivered note to cleanup") {
		t.Fatalf("the fresh session's first stop: %v %q", err, lines)
	}
	if n := notes(t, fresh); len(n) != 1 || n[0].Held {
		t.Errorf("the fresh session's note: %+v", n)
	}
}
