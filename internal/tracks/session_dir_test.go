package tracks

import (
	"os"
	"path/filepath"
	"testing"
)

// A session that moved into a worktree is kept under the worktree's project: it resumes there,
// not in the folder it started in.
func TestSessionDirIsTheFolderItsTranscriptIsKeptUnder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	start := filepath.Join(home, "repo")
	wt := filepath.Join(start, ".claude", "worktrees", "repo-AS-1")
	sub := filepath.Join(wt, "packages", "api")
	for _, d := range []string{sub} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	id := "91fb87ea-ca2e-4b8f-95ce-743b67c95f4e"
	proj := filepath.Join(home, ".claude", "projects", projectSlug(wt))
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	lines := `{"cwd":"` + start + `"}
{"cwd":"` + wt + `"}
{"cwd":"` + sub + `"}
`
	if err := os.WriteFile(filepath.Join(proj, id+".jsonl"), []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := sessionDir(id); got != wt {
		t.Fatalf("sessionDir = %q, want the worktree %q", got, wt)
	}
	if got := sessionDir("00000000-0000-0000-0000-000000000000"); got != "" {
		t.Fatalf("no transcript: %q", got)
	}
}
