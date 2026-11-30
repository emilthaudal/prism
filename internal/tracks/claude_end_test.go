package tracks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emilthaudal/prism/internal/store"
)

func TestClaudeKeep(t *testing.T) {
	const id, self, desk = "s1-0000", "me-0000", "desk-000"
	bg := func(pid int, status string) claudeAgent {
		return claudeAgent{ID: "s1", SessionID: id, Kind: "background", PID: pid, Status: status, Name: "x"}
	}
	deskRow := store.Session{ID: id, Owner: "desk", Track: "x", Status: "done"}
	for _, c := range []struct {
		name    string
		a       claudeAgent
		row     store.Session
		ok      bool
		closed  bool
		working int
		want    string
	}{
		{"exited, closed track", bg(0, ""), deskRow, true, true, 0, ""},
		{"idle, closed track", bg(7, "idle"), deskRow, true, true, 0, ""},
		{"open track", bg(0, ""), deskRow, true, false, 0, "its track is open"},
		{"busy", bg(7, "busy"), deskRow, true, true, 0, "it is busy"},
		{"waiting on permission", bg(7, "waiting"), deskRow, true, true, 0, "it is waiting"},
		{"turn running", bg(7, "idle"), store.Session{Owner: "desk", Track: "x", Status: "working"}, true, true, 0, "its turn is still running"},
		{"blocked turn", bg(7, "idle"), store.Session{Owner: "desk", Track: "x", Status: "blocked"}, true, true, 0, "it waits on a prompt"},
		{"subagents", bg(7, "idle"), deskRow, true, true, 2, "it waits on 2 subagents"},
		{"agents list says blocked", claudeAgent{SessionID: id, Kind: "background", PID: 7, Status: "idle", State: "blocked"}, deskRow, true, true, 0, "the agents list says it is blocked"},
		{"agents list says done", claudeAgent{SessionID: id, Kind: "background", PID: 7, Status: "idle", State: "done"}, deskRow, true, true, 0, ""},
		{"taken over", bg(0, ""), store.Session{Owner: "emil", Track: "x"}, true, true, 0, "it is Emil's"},
		{"not Prism's", bg(0, ""), store.Session{}, false, false, 0, "Prism did not start it"},
		{"compact copy", claudeAgent{SessionID: id, Kind: "background", Name: "/compact"}, store.Session{Owner: "emil"}, true, false, 0, ""},
		{"compact copy on a track", claudeAgent{SessionID: id, Kind: "background", Name: "/compact"}, store.Session{Owner: "emil", Track: "x"}, true, false, 0, "it is Emil's"},
		{"compact copy, busy", claudeAgent{SessionID: id, Kind: "background", Name: "/compact", PID: 7, Status: "busy"}, store.Session{}, false, false, 0, "it is busy"},
		{"interactive", claudeAgent{SessionID: id, Kind: "interactive"}, deskRow, true, true, 0, "it is not a background session"},
		{"self", claudeAgent{SessionID: self, Kind: "background"}, deskRow, true, true, 0, "it runs this command"},
		{"desk", claudeAgent{SessionID: desk, Kind: "background"}, deskRow, true, true, 0, "it is the desk's own session"},
	} {
		if got := claudeKeep(c.a, c.row, c.ok, c.closed, c.working, self, desk); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// idleAgents marks every listed fake session idle, as claude agents does between turns.
func idleAgents(t *testing.T, bin string) {
	t.Helper()
	f := filepath.Join(bin, "claude.agents")
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte(strings.ReplaceAll(string(b), `"kind":"background"`, `"kind":"background","status":"idle"`)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func claudeCalls(bin string) string {
	b, _ := os.ReadFile(filepath.Join(bin, "claude.calls"))
	return string(b)
}

func TestClosingADeskTrackEndsItsIdleClaudeSession(t *testing.T) {
	if !storeMode() {
		t.Skip("background sessions live in tracks.db")
	}
	th, bin := startHome(t)
	asDeskInClaude(t, bin)
	if out, code := do("start", "fix refunds", "--dir", th, "--name", "refunds"); code != 0 {
		t.Fatalf("start: %d %s", code, out)
	}
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": fullID("aaaaaaa1"), "last_assistant_message": "Merged."})
	idleAgents(t, bin)
	out, code := do("close", "--yes", "refunds")
	if code != 0 {
		t.Fatalf("close: %d %s", code, out)
	}
	if calls := claudeCalls(bin); !strings.Contains(calls, "stop aaaaaaa1\nrm aaaaaaa1\n") {
		t.Errorf("claude calls:\n%s", calls)
	}
	if !strings.Contains(out, "ended 1 Claude session") {
		t.Errorf("out:\n%s", out)
	}
}

func TestClosingKeepsABusyOrTakenOverClaudeSession(t *testing.T) {
	if !storeMode() {
		t.Skip("background sessions live in tracks.db")
	}
	th, bin := startHome(t)
	asDeskInClaude(t, bin)
	for _, n := range []string{"busy", "mine"} {
		if out, code := do("start", "work on "+n, "--dir", th, "--name", n); code != 0 {
			t.Fatalf("start: %d %s", code, out)
		}
	}
	// busy is mid-turn; Emil typed into mine, which makes it his.
	bgHook(t, map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": fullID("aaaaaaa2"), "prompt": "let me look myself"})
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": fullID("aaaaaaa2"), "last_assistant_message": "ok"})
	idleAgents(t, bin)
	b, _ := os.ReadFile(filepath.Join(bin, "claude.agents"))
	os.WriteFile(filepath.Join(bin, "claude.agents"), []byte(strings.Replace(string(b), `"status":"idle"`, `"status":"busy"`, 1)), 0o644)
	for _, n := range []string{"busy", "mine"} {
		out, code := do("close", "--yes", n)
		if code != 0 {
			t.Fatalf("close %s: %d %s", n, code, out)
		}
		if n == "busy" && !strings.Contains(out, "kept Claude session aaaaaaa1: it is busy") {
			t.Errorf("close busy:\n%s", out)
		}
	}
	if calls := claudeCalls(bin); strings.Contains(calls, "stop ") || strings.Contains(calls, "rm ") {
		t.Errorf("ended a session it must keep:\n%s", calls)
	}
}

func TestSweepIsADryRunUntilYes(t *testing.T) {
	if !storeMode() {
		t.Skip("background sessions live in tracks.db")
	}
	th, bin := startHome(t)
	asDeskInClaude(t, bin)
	for _, n := range []string{"gone", "open"} {
		if out, code := do("start", "work on "+n, "--dir", th, "--name", n); code != 0 {
			t.Fatalf("start: %d %s", code, out)
		}
	}
	// gone closed while its session was still busy, then the session exited.
	b, _ := os.ReadFile(filepath.Join(bin, "claude.agents"))
	os.WriteFile(filepath.Join(bin, "claude.agents"), []byte(strings.Replace(string(b), `"kind":"background"`, `"kind":"background","status":"busy"`, 1)), 0o644)
	if out, code := do("close", "--yes", "gone"); code != 0 || !strings.Contains(out, "kept Claude session aaaaaaa1: it is busy") {
		t.Fatalf("close: %d %s", code, out)
	}
	b, _ = os.ReadFile(filepath.Join(bin, "claude.agents"))
	os.WriteFile(filepath.Join(bin, "claude.agents"), []byte(strings.Replace(string(b), `"pid":4001`, `"pid":0`, 1)), 0o644)
	// A /compact copy no track names, and a session Prism knows nothing of.
	f, _ := os.OpenFile(filepath.Join(bin, "claude.agents"), os.O_APPEND|os.O_WRONLY, 0o644)
	f.WriteString(`{"id":"ccccccc1","sessionId":"ccccccc1-1111-4a4a-8888-aaaaaaaaaaaa","kind":"background","name":"/compact"}` + "\n")
	f.WriteString(`{"id":"eeeeeee1","sessionId":"eeeeeee1-1111-4a4a-8888-aaaaaaaaaaaa","kind":"background","name":"prod-poller"}` + "\n")
	f.Close()
	os.Remove(filepath.Join(bin, "claude.calls"))

	out, code := do("close", "--sweep")
	if code != 0 {
		t.Fatalf("sweep: %d %s", code, out)
	}
	if calls := claudeCalls(bin); calls != "" {
		t.Errorf("the dry run ran claude:\n%s", calls)
	}
	for _, want := range []string{"would end 2 Claude sessions", "aaaaaaa1 gone (exited)", "ccccccc1 /compact (exited)", "kept 1: its track is open"} {
		if !strings.Contains(out, want) {
			t.Errorf("dry run lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "eeeeeee1") || exists(claudeSweepOn()) {
		t.Errorf("dry run: %s (sweep on: %v)", out, exists(claudeSweepOn()))
	}

	out, code = do("close", "--sweep", "--yes")
	if code != 0 {
		t.Fatalf("sweep --yes: %d %s", code, out)
	}
	if calls := claudeCalls(bin); calls != "rm aaaaaaa1\nrm ccccccc1\n" {
		t.Errorf("claude calls:\n%s", calls)
	}
	if !strings.Contains(out, "ended 2 of 2 Claude sessions") || !exists(claudeSweepOn()) {
		t.Errorf("sweep --yes:\n%s", out)
	}
}
