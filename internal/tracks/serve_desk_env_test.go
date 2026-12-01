package tracks

import (
	"slices"
	"testing"
)

// The desk runs in print mode, which follows an MCP task only with CLAUDE_AUTO_BACKGROUND_TASKS set:
// without it Conveyor's request_* come back as a plain result and the desk polls (IM-193).
func TestTheHeadlessDeskFollowsMCPTasks(t *testing.T) {
	t.Setenv("CLAUDE_AUTO_BACKGROUND_TASKS", "0")
	env, err := headlessEnv("tok")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(env, "CLAUDE_AUTO_BACKGROUND_TASKS=1") || slices.Contains(env, "CLAUDE_AUTO_BACKGROUND_TASKS=0") {
		t.Errorf("want CLAUDE_AUTO_BACKGROUND_TASKS=1 once in the desk's environment")
	}
}
