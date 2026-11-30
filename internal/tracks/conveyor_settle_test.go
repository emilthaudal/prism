package tracks

import (
	"strings"
	"testing"
)

func askConveyor(t *testing.T, id, message string) <-chan string {
	t.Helper()
	t.Setenv(elicitationWaitEnv, "1m")
	return elicitationHook(t, map[string]any{"hook_event_name": "Elicitation", "session_id": id, "mcp_server_name": "conveyor",
		"message": message, "mode": "url", "url": "https://deployment-service.example.com/confirm/abc", "elicitation_id": "e1"})
}

func TestConveyorSettlesItsOwnConfirmQuestionOnceTheRequestIsOver(t *testing.T) {
	id, _ := deskStarted(t)
	fastPermission(t, "1m")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("REX_SESSION", "")
	seen := map[string]deskSeen{}
	got := askApproval(t, id, "url") // a gatekeeper question is not Conveyor's to settle
	questionOf(t, seen)
	if out, code := do("decision", "settle", "D1", "confirmed"); code != 1 || !strings.Contains(out, "not a Conveyor confirm question") {
		t.Errorf("settled a gatekeeper question: %d %q", code, out)
	}
	if out, code := do("decide", "D1", "2"); code != 0 {
		t.Fatalf("decline: %d %q", code, out)
	}
	<-got

	got = askConveyor(t, id, "Confirm 1 agent action in Deploy Gate: release staging")
	questionOf(t, seen)
	if out, code := do("decision", "settle", "D2", "pending"); code != 1 || !strings.Contains(out, "want confirmed, denied or expired") {
		t.Errorf("settled a pending request: %d %q", code, out)
	}
	if out, code := do("decision", "settle", "D2", "confirmed"); code != 0 || out != "settled D2 as confirmed in Conveyor\n" {
		t.Fatalf("settle: %d %q", code, out)
	}
	if doc := elicitationOf(t, <-got); doc.HookSpecificOutput.Action != "accept" {
		t.Errorf("confirmed: %+v", doc)
	}
	if out, code := do("decision", "settle", "D2", "confirmed"); code != 1 {
		t.Errorf("settled a closed question twice: %d %q", code, out)
	}

	got = askConveyor(t, id, "Confirm 1 agent action in Deploy Gate: release production")
	questionOf(t, seen)
	if out, code := do("decision", "settle", "D3", "expired"); code != 0 {
		t.Fatalf("settle: %d %q", code, out)
	}
	if doc := elicitationOf(t, <-got); doc.HookSpecificOutput.Action != "decline" || doc.Reason != "Conveyor: the request expired unconfirmed" {
		t.Errorf("expired: %+v", doc)
	}
}
