package tracks

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emilthaudal/prism/internal/store"
)

// EMI-526 repro, from lai-523 on 30 Nov: the desk session's turn ended while its implementer ran.
// Emil answered its asks from the app; the answer went to a held note, the decision was stamped
// delivered at once, and the note never went in: the session took more turns (its subagents'
// reports wake it) and listed the same asks again, so Emil was asked them a second and third time.
func TestEmilsAnswerHeldBehindASubagentGoesInAtTheSessionsNextStop(t *testing.T) {
	id, bin := bgAsked(t)
	// As on lai-523, a milestone was reached since the session began: it is due a fresh session,
	// which the watch can't start while the implementer runs.
	milestonesFor(t, "cleanup", 1, "first", "second")
	bgHook(t, map[string]any{"hook_event_name": "SubagentStart", "session_id": id, "agent_id": "impl1", "agent_type": "workflows:implementer"})
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "Waiting on the implementer.",
		"background_tasks": []map[string]string{{"id": "impl1", "type": "subagent", "description": "implement"}}})
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("REX_SESSION", "")

	out, code := do("decide", "D1", "1")
	if code != 0 || !strings.Contains(out, "answered D1") || !strings.Contains(out, "held for cleanup") {
		t.Fatalf("decide: %d %q", code, out)
	}
	if exists(filepath.Join(bin, "claude.calls")) {
		t.Errorf("woke a session whose implementer runs")
	}
	if n := notes(t, id); len(n) != 1 || !n[0].Held {
		t.Fatalf("notes %+v", n)
	}
	if q := question(t, 1); q.AnsweredAt.IsZero() || !q.DeliveredAt.IsZero() {
		t.Fatalf("D1 after a held answer: answered %v, delivered %v; want answered, not delivered", q.AnsweredAt, q.DeliveredAt)
	}

	// The session's subagent report wakes it, and it writes the same ask again: no new decision.
	if out, code := cardIn("where: still waiting\nasks:\nMerge PR 12? Recommend: yes\n", "card", "cleanup"); code != 0 {
		t.Fatalf("card: %d %s", code, out)
	}
	if open := openQuestions(t); len(open) != 0 {
		t.Fatalf("a re-listed answered ask opened %+v", open)
	}

	// Its next stop takes the held note in, without stopping the session.
	stop, _ := json.Marshal(map[string]any{"session_id": id, "last_assistant_message": "Implementer still running."})
	out, code = cardIn(string(stop), "verify", "cleanup")
	if code != 2 || !strings.Contains(out, heldAtStopLead) || !strings.Contains(out, `Emil's answer to your ask 1, "Merge PR 12?": Yes.`) {
		t.Fatalf("verify at the next stop: %d %q", code, out)
	}
	if exists(filepath.Join(bin, "claude.calls")) {
		t.Errorf("delivering at the stop stopped the session")
	}
	if n := notes(t, id); len(n) != 1 || n[0].Held || !n[0].Delivered {
		t.Fatalf("notes after the stop %+v", n)
	}
	if q := question(t, 1); q.DeliveredAt.IsZero() {
		t.Fatalf("D1 not stamped delivered once the note went in")
	}
	// The stop after that has nothing held: verify runs as before.
	if out, code = cardIn(string(stop), "verify", "cleanup"); code == 2 && strings.Contains(out, heldAtStopLead) {
		t.Fatalf("the note went in twice: %q", out)
	}

	// Listed again after delivery, the ask is still not asked again, and the session is told why.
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
