package tracks

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// deskCall is one call of the desk's turn: an assistant line whose usage puts the desk's
// context at tokens.
func deskCall(r *deskRunner, tokens int, text string) {
	b, _ := json.Marshal(map[string]any{"type": "assistant", "message": map[string]any{
		"content": []map[string]string{{"type": "text", "text": text}},
		"usage":   map[string]int{"input_tokens": 2, "cache_creation_input_tokens": 1000, "cache_read_input_tokens": tokens - 1002},
	}})
	r.handle(r.gen, b)
}

func deskResult(r *deskRunner) { r.handle(r.gen, []byte(`{"type":"result","subtype":"success"}`)) }

// A desk past its threshold is compacted once its turn ends, never inside it, and what queued
// meanwhile goes in after the compaction; a desk under it gets its next batch at once.
func TestADeskPastItsThresholdIsCompactedBetweenTurns(t *testing.T) {
	decisionHome(t, "alpha")
	var stdin bytes.Buffer
	desk := newDeskRunner(io.Discard)
	desk.stdin, desk.alive, desk.session, desk.since = nopCloser{&stdin}, true, fakeDeskSession, time.Now()

	desk.event("one")
	stdin.Reset()
	deskCall(desk, 120_000, "reading")
	deskCall(desk, deskCompactAt+10_000, "still working")
	desk.event("solo done: PR 7 open")
	if stdin.Len() != 0 {
		t.Fatalf("written to the desk mid-turn: %s", stdin.String())
	}
	deskResult(desk)
	if got := stdin.String(); got != string(userMessage(compactPrompt)) {
		t.Fatalf("after a turn past %d: %q", deskCompactAt, got)
	}
	if !desk.busy {
		t.Fatal("the compaction is not a turn: the batch could go in during it")
	}
	stdin.Reset()
	desk.event("bun-rollout done")
	if stdin.Len() != 0 {
		t.Fatalf("written to the desk while it compacts: %s", stdin.String())
	}
	deskResult(desk)
	if got := stdin.String(); !strings.Contains(got, "solo done: PR 7 open") || !strings.Contains(got, "bun-rollout done") || strings.Contains(got, compactPrompt) {
		t.Fatalf("after the compaction: %q", got)
	}

	// Under the threshold: no compaction, the next batch goes in at once.
	stdin.Reset()
	deskCall(desk, deskCompactAt-10_000, "done")
	desk.event("later")
	deskResult(desk)
	if got := stdin.String(); strings.Contains(got, compactPrompt) || !strings.Contains(got, "later") {
		t.Errorf("a desk under the threshold: %q", got)
	}
}

// writeContext writes the Claude transcript of session id with an assistant call at tokens
// of context, as Claude Code keeps it under ~/.claude/projects.
func writeContext(t *testing.T, id string, tokens int) string {
	t.Helper()
	path := filepath.Join(transcriptsDir(), "-proj", id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	lines := []string{
		`{"type":"user","isSidechain":false,"message":{"role":"user","content":"/track cleanup"}}`,
		fmt.Sprintf(`{"type":"assistant","isSidechain":true,"message":{"usage":{"input_tokens":1,"cache_read_input_tokens":%d}}}`, 900_000),
		fmt.Sprintf(`{"type":"assistant","isSidechain":false,"message":{"usage":{"input_tokens":3,"cache_creation_input_tokens":2000,"cache_read_input_tokens":%d,"output_tokens":400}}}`, tokens-2003),
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func appendLine(t *testing.T, path, line string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fmt.Fprintln(f, line)
}
