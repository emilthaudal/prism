package tracks

import (
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheWatchResumesADeskSessionThatDiedOnAnOpenTrack(t *testing.T) {
	id, bin := deskStarted(t)
	desk := newDeskRunner(io.Discard)
	desk.watchOnce()
	bgHook(t, map[string]any{"hook_event_name": "SessionEnd", "session_id": id})
	lines, _ := desk.watchOnce()
	if n := delivered(t, bin); !strings.Contains(n, "Your session ended early") {
		t.Fatalf("the dead session was not resumed: %q", n)
	}
	if !strings.Contains(strings.Join(lines, "\n"), "resumed it") {
		t.Errorf("no desk event: %q", lines)
	}
	// A death that was resumed is not resumed again.
	desk.watchOnce()
	if n := strings.Count(delivered(t, bin), "Your session ended early"); n != 1 {
		t.Errorf("resumed %d times", n)
	}
}

func TestTheWatchLeavesAParkedTracksDeadSessionAlone(t *testing.T) {
	id, bin := deskStarted(t)
	if out, code := do("mode", "cleanup", "parked"); code != 0 {
		t.Fatal(out)
	}
	desk := newDeskRunner(io.Discard)
	desk.watchOnce()
	bgHook(t, map[string]any{"hook_event_name": "SessionEnd", "session_id": id})
	desk.watchOnce()
	if calls := fileText(t, filepath.Join(bin, "claude.calls")); strings.Contains(calls, "resume") {
		t.Errorf("resumed a parked track:\n%s", calls)
	}
}

func TestResumeFallsBackToTheNewestSessionOfTheTrack(t *testing.T) {
	id, _ := deskStarted(t)
	c, err := loadCard("cleanup")
	if err != nil {
		t.Fatal(err)
	}
	c.Meta["claude_session"], c.Meta["rex_session"] = "", ""
	got, _, why := resumeTarget(c, "")
	if why != "" || got != id {
		t.Errorf("target %q, %q; want %s", got, why, id)
	}
}
