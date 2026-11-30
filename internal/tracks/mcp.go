package tracks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// mcpProfiles is $TRACKS_HOME/mcp.json (EMI-514): which MCP servers a track session in a
// repo carries. Without it, or for a dir no entry covers, sessions start as before with every
// server Claude Code knows, including all the claude.ai connectors.
//
//	{"dirs": {"~/Developer/wag": "work", "~/Developer": "personal"},
//	 "profiles": {"work": {"mcpServers": {...}}, "personal": {"mcpServers": {...}}}}
//
// A dir covers itself and everything under it; the longest match wins. A profile is an
// ordinary Claude Code MCP config, passed with --mcp-config and --strict-mcp-config, so a
// session gets exactly its servers.
type mcpProfiles struct {
	Dirs     map[string]string          `json:"dirs"`
	Profiles map[string]json.RawMessage `json:"profiles"`
}

func mcpConfigPath() string { return filepath.Join(home(), "mcp.json") }

// mcpArgs are the claude flags that give a session in dir its repo's MCP servers: nil when
// there is no config, no profile for the dir, or the profile is unreadable (the session then
// starts with everything, which is the safe failure).
func mcpArgs(dir string) []string {
	b, err := os.ReadFile(mcpConfigPath())
	if err != nil {
		return nil
	}
	var p mcpProfiles
	if json.Unmarshal(b, &p) != nil {
		return nil
	}
	name := p.profileFor(dir)
	raw, ok := p.Profiles[name]
	if name == "" || !ok || !json.Valid(raw) {
		return nil
	}
	path := filepath.Join(home(), "mcp", name+".json")
	if os.MkdirAll(filepath.Dir(path), 0o755) != nil {
		return nil
	}
	if cur, err := os.ReadFile(path); err != nil || string(cur) != string(raw) {
		if os.WriteFile(path, raw, 0o644) != nil {
			return nil
		}
	}
	return []string{"--mcp-config", path, "--strict-mcp-config"}
}

func (p mcpProfiles) profileFor(dir string) string {
	dir = filepath.Clean(dir)
	keys := make([]string, 0, len(p.Dirs))
	for k := range p.Dirs {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	for _, k := range keys {
		root := filepath.Clean(expandHome(k))
		if dir == root || strings.HasPrefix(dir, root+string(filepath.Separator)) {
			return p.Dirs[k]
		}
	}
	return ""
}
