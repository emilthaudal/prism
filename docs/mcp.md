# Per-repo MCP servers (EMI-514)

A track session carries every MCP server Claude Code knows, including all claude.ai connectors. To give a session only the servers its repo needs, write `$TRACKS_HOME/mcp.json` (default `~/.local/state/tracks/mcp.json`):

```json
{
  "dirs": {"~/Developer": "personal", "~/Developer/wag": "work"},
  "profiles": {
    "personal": {"mcpServers": {"linear": {"type": "http", "url": "https://mcp.linear.app/mcp"}}},
    "work": {"mcpServers": {"conveyor": {...}, "atlassian": {...}, "dash0": {...}, "aikido": {...}}}
  }
}
```

A dir covers itself and everything under it; the longest match wins. The session starts with `--mcp-config <profile> --strict-mcp-config`, so it gets exactly the profile's servers. No file, no matching dir, or a broken file: the session starts as before, with everything. The setting applies to new tracks, desk-started background tracks, threads, and resumes.

`--strict-mcp-config` also drops servers that come from plugins and project `.mcp.json` files, not only the claude.ai connectors. A profile must list every server the track needs, Conveyor included (its confirm flow, EMI-509, needs it).
