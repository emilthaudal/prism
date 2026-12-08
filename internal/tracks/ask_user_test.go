package tracks

import (
	"strings"
	"testing"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

func askUserPayload(id string) map[string]any {
	return map[string]any{"hook_event_name": "PermissionRequest", "session_id": id, "tool_name": "AskUserQuestion",
		"tool_input": map[string]any{"questions": []any{
			map[string]any{"question": "Which colour?", "header": "Colour", "multiSelect": false,
				"options": []any{map[string]any{"label": "Red", "description": "Warm"}, map[string]any{"label": "Blue", "description": "Cool"}}},
			map[string]any{"question": "Which size?", "header": "Size", "multiSelect": false,
				"options": []any{map[string]any{"label": "S", "description": "Small"}, map[string]any{"label": "L", "description": "Large"}}},
		}}}
}

// sessionPrompts are the open questions of session, oldest first.
func sessionPrompts(t *testing.T, session string) []store.Question {
	t.Helper()
	var qs, out []store.Question
	if err := withBareStore(func(st *store.Store) (err error) { qs, err = st.OpenQuestions(); return err }); err != nil {
		t.Fatal(err)
	}
	for _, q := range qs {
		if q.SessionID == session {
			out = append(out, q)
		}
	}
	return out
}

// An AskUserQuestion of a desk session asks each of its questions in the queue at once, with
// its options, and the answers go back to the session as data: no claude attach.
func TestAskUserQuestionOfADeskSessionIsAnsweredFromTheQueue(t *testing.T) {
	id, _ := deskStarted(t)
	setTier(t, "cleanup", "2: product code")
	fastPermission(t, "1m")
	got := permissionHook(t, askUserPayload(id))
	var qs []store.Question
	for range 400 {
		if qs = sessionPrompts(t, id); len(qs) == 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(qs) != 2 || qs[0].Question != "Which colour?" || qs[1].Question != "Which size?" || qs[0].Options[1].Description != "Cool" {
		t.Fatalf("questions %+v", qs)
	}
	if _, err := answerQuestion(qs[0].ID, 1, "", "desk", ""); err == nil {
		t.Error("the desk answered the session's question to Emil")
	}
	// Emil answers in the pane: the hook passes the answers on, and nothing is typed in.
	for i, q := range qs {
		if _, err := answerQuestion(q.ID, 2-i, "", "emil", ""); err != nil {
			t.Fatal(err)
		}
	}
	d := hookDecisionOf(t, <-got)
	in, _ := d["updatedInput"].(map[string]any)
	answers, _ := in["answers"].(map[string]any)
	if d["behavior"] != "allow" || answers["Which colour?"] != "Blue" || answers["Which size?"] != "S" || in["questions"] == nil {
		t.Errorf("decision %v", d)
	}
	if n := notes(t, id); len(n) != 0 {
		t.Errorf("the answers were also sent as notes: %+v", n)
	}
}

// Unanswered in time, the hook says nothing, so the session's own picker stays for claude
// attach, and both questions close.
func TestAnUnansweredAskUserQuestionLeavesThePickerAndClosesItsQuestions(t *testing.T) {
	id, _ := deskStarted(t)
	setTier(t, "cleanup", "2: product code")
	fastPermission(t, "200ms")
	if out := <-permissionHook(t, askUserPayload(id)); strings.TrimSpace(out) != "" {
		t.Errorf("the hook decided: %q", out)
	}
	if open := sessionPrompts(t, id); len(open) != 0 {
		t.Errorf("still open: %+v", open)
	}
}
