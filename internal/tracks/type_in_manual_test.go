//go:build manual

package tracks

import (
	"os"
	"testing"

	"github.com/emilthaudal/prism/internal/store"
)

// TestTypeIntoBgManual types TYPE_TEXT into the live background session TYPE_SESSION:
// go test -tags manual -run TestTypeIntoBgManual ./internal/tracks/
func TestTypeIntoBgManual(t *testing.T) {
	t.Setenv("HOME", os.Getenv("REAL_HOME"))
	s := store.Session{ID: os.Getenv("TYPE_SESSION"), Cwd: os.Getenv("TYPE_CWD")}
	if err := typeIntoBg(s, os.Getenv("TYPE_TEXT")); err != nil {
		t.Fatal(err)
	}
}
