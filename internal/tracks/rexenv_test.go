package tracks

import (
	"os"
	"path/filepath"
	"testing"
)

// Rex 1.0 sets only REX_BLOCK in a pane: the session comes from rex whoami.
func TestTheRexSessionComesFromTheBlockWhenRexSetsNoSession(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\n[ \"$1 $2 $3\" = \"--autostart=false whoami --json\" ] || exit 1\necho '{\"session_id\": \"session:from-block\"}'\n"
	if err := os.WriteFile(filepath.Join(bin, "rex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("REX_SESSION", "")
	t.Setenv("REX_BLOCK", "block:1")
	rexBlockSessions.Delete("block:1")
	if got := currentRexSession(); got != "session:from-block" {
		t.Errorf("from the block: %q, want %q", got, "session:from-block")
	}
	t.Setenv("REX_SESSION", "session:set")
	if got := currentRexSession(); got != "session:set" {
		t.Errorf("set: %q, want %q", got, "session:set")
	}
	t.Setenv("REX_SESSION", "")
	t.Setenv("REX_BLOCK", "")
	if got := currentRexSession(); got != "" {
		t.Errorf("outside Rex: %q, want %q", got, "")
	}
}
