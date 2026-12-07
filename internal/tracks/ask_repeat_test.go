package tracks

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emilthaudal/prism/internal/store"
)

// EMI-526 repro, from lai-523 on 30 Nov: the desk session's turn ended while its implementer ran.
// Emil answered its asks from the app; the answer went to a held note that never went in, and
// the session listed the same asks again. Now the answer is typed into the session at once,
// without stopping it or its implementer, and a re-listed answered ask opens nothing.
func TestEmilsAnswerToASessionWhoseSubagentRunsGoesInAtOnce(t *testing.T) {
	id, bin := bgAsked(t)
	// As on lai-523, a milestone was reached since the session began: it is due a fresh session,
	// which doesn't hold an answer to a session whose implementer runs.
	milestonesFor(t, "cleanup", 1, "first", "second")
	bgHook(t, map[string]any{"hook_event_name": "SubagentStart", "session_id": id, "agent_id": "impl1", "agent_type": "workflows:implementer"})
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "Waiting on the implementer.",
		"background_tasks": []map[string]string{{"id": "impl1", "type": "subagent", "description": "implement"}}})
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("REX_SESSION", "")

	out, code := do("decide", "D1", "1")
	if code != 0 || !strings.Contains(out, "answered D1") || strings.Contains(out, "held") {
		t.Fatalf("decide: %d %q", code, out)
	}
	if calls := fileText(t, filepath.Join(bin, "claude.calls")); calls != "attach aaaaaaa1\n" {
		t.Errorf("claude calls, want only the attach that types the answer: %q", calls)
	}
	if n := fileText(t, filepath.Join(bin, "claude.notes")); !strings.Contains(n, `Emil's answer to your ask 1, "Merge PR 12?": Yes.`) {
		t.Errorf("typed %q", n)
	}
	if n := notes(t, id); len(n) != 1 || n[0].Held || !n[0].Delivered {
		t.Fatalf("notes %+v", n)
	}
	if q := question(t, 1); q.DeliveredAt.IsZero() {
		t.Fatalf("D1 not stamped delivered once the answer went in")
	}
	// Its next stop has nothing held: verify runs as before.
	stop, _ := json.Marshal(map[string]any{"session_id": id, "last_assistant_message": "Implementer still running."})
	if out, code = cardIn(string(stop), "verify", "cleanup"); code == 2 && strings.Contains(out, heldAtStopLead) {
		t.Fatalf("the answer went in twice: %q", out)
	}

	// Listed again after delivery, the ask is not asked again, and the session is told why.
	out, code = cardIn("where: done\nasks:\nMerge PR 12? Recommend: yes\n", "card", "cleanup")
	if code != 0 || !strings.Contains(out, "note: Emil already answered") || !strings.Contains(out, "you were sent the answer") {
		t.Fatalf("card after delivery: %d %q", code, out)
	}
	if open := openQuestions(t); len(open) != 0 {
		t.Fatalf("a re-listed delivered ask opened %+v", open)
	}
}

func question(t *testing.T, id int64) (q store.Question) {
	t.Helper()
	if err := withBareStore(func(st *store.Store) (err error) { q, err = st.GetQuestion(id); return err }); err != nil {
		t.Fatal(err)
	}
	return q
}

func openQuestions(t *testing.T) (qs []store.Question) {
	t.Helper()
	if err := withBareStore(func(st *store.Store) (err error) { qs, err = st.OpenQuestions(); return err }); err != nil {
		t.Fatal(err)
	}
	return qs
}
