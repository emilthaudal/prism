package tracks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServePlistPathHasLocalBin(t *testing.T) {
	h, _ := os.UserHomeDir()
	got := string(servePlist("/x/tracks"))
	if !strings.Contains(got, "<key>PATH</key><string>"+filepath.Join(h, ".local", "bin")+":") {
		t.Fatalf("serve.plist PATH lacks ~/.local/bin:\n%s", got)
	}
}
