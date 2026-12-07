package tracks

import (
	"strings"
	"testing"
)

// Emil's global tracks permission hook fires in a stream session too: it steps aside there, so
// the runner's control request is the prompt's one question.
func TestThePermissionHookStepsAsideInAStreamSession(t *testing.T) {
	id, _ := deskStarted(t)
	fastPermission(t, "1m")
	t.Setenv(streamSessionEnv, "1")
	var out strings.Builder
	permissionCmd(strings.NewReader(`{"hook_event_name":"PermissionRequest","session_id":"`+id+`","tool_name":"Bash","tool_input":{"command":"gh pr create"}}`), &out)
	if out.Len() != 0 {
		t.Errorf("the hook decided: %q", out.String())
	}
	if out, _ := do("decisions", "--json"); strings.Contains(out, "gh pr create") {
		t.Errorf("the hook asked:\n%s", out)
	}
}
