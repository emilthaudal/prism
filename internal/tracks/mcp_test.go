package tracks

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestMCPArgsPerRepo(t *testing.T) {
	h := t.TempDir()
	t.Setenv("TRACKS_HOME", h)
	if got := mcpArgs("/x/wag/shop"); got != nil {
		t.Fatalf("no config must change nothing, got %v", got)
	}
	cfg := `{"dirs":{"/x":"personal","/x/wag":"work"},
	 "profiles":{"work":{"mcpServers":{"conveyor":{"type":"http","url":"https://c"}}},
	             "personal":{"mcpServers":{"linear":{"type":"http","url":"https://l"}}}}}`
	if err := os.WriteFile(filepath.Join(h, "mcp.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	want := []string{"--mcp-config", filepath.Join(h, "mcp", "work.json"), "--strict-mcp-config"}
	if got := mcpArgs("/x/wag/shop"); !reflect.DeepEqual(got, want) {
		t.Fatalf("longest dir must win: got %v want %v", got, want)
	}
	if b, _ := os.ReadFile(want[1]); string(b) != `{"mcpServers":{"conveyor":{"type":"http","url":"https://c"}}}` {
		t.Fatalf("profile file: %s", b)
	}
	if got := mcpArgs("/x/prism"); len(got) != 3 || filepath.Base(got[1]) != "personal.json" {
		t.Fatalf("got %v", got)
	}
	if got := mcpArgs("/xy/other"); got != nil {
		t.Fatalf("a sibling prefix must not match, got %v", got)
	}
}
