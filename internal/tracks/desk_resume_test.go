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
	calls := fileText(t, filepath.Join(bin, "claude.calls"))
	if !strings.Contains(calls, "resume "+id) {
		t.Fatalf("the dead session was not resumed:\n%s", calls)
	}
	if !strings.Contains(strings.Join(lines, "\n"), "resumed it") {
		t.Errorf("no desk event: %q", lines)
	}
	// A death that was resumed is not resumed again.
	desk.watchOnce()
	if n := strings.Count(fileText(t, filepath.Join(bin, "claude.calls")), "resume "+id); n != 1 {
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
