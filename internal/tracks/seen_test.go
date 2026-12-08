package tracks

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

// seq is the seq tracks decisions --json gives the desk now.
func seq(t *testing.T) string {
	t.Helper()
	out, code := do("decisions", "--json")
	var doc struct{ Seq *int64 }
	if code != 0 || json.Unmarshal([]byte(out), &doc) != nil || doc.Seq == nil {
		t.Fatalf("decisions --json: %d %s", code, out)
	}
	return strconv.FormatInt(*doc.Seq, 10)
}

// The desk names what it has read on every write to a track: one without --seen is refused.
func TestADeskWriteWithoutSeenIsRefused(t *testing.T) {
	id, bin := bgAsked(t)
	for _, args := range [][]string{
		{"send", "cleanup", "go on"},
		{"desk", "answer", "cleanup", "1", "yes"},
		{"decide", "D1", "1", "--by", "desk"},
	} {
		if out, code := do(args...); code == 0 || !strings.Contains(out, "names what it has read: --seen SEQ") {
			t.Errorf("%v: %d %q", args, code, out)
		}
	}
	if n := notes(t, id); len(n) != 0 || delivered(t, bin) != "" {
		t.Errorf("a refused write reached the session: %+v", n)
	}
}

// Emil answered on the track after what the desk read: its write is refused, quoting him, so
// it can't overrule him (D951). Read again, the same write goes through.
func TestAStaleSeenIsRefusedWithEmilsAnswerAndAFreshOneGoesThrough(t *testing.T) {
	id, bin := bgAsked(t)
	read := seq(t)
	asEmil(t)
	if out, code := do("decide", "D1", "--text", "no, close the PR"); code != 0 {
		t.Fatalf("decide: %d %q", code, out)
	}
	asDeskInClaude(t, bin)
	for _, args := range [][]string{
		{"send", "cleanup", "Desk: merge PR 12"},
		{"desk", "answer", "cleanup", "1", "yes"},
	} {
		out, code := do(append(args, "--seen", read)...)
		if code == 0 || !strings.Contains(out, "refused: Emil said this on cleanup after seq "+read) ||
			!strings.Contains(out, `D1 "Merge PR 12?": no, close the PR`) {
			t.Errorf("%v: %d %q", args, code, out)
		}
	}
	if n := notes(t, id); len(n) != 1 || n[0].From != "emil" {
		t.Fatalf("rows %+v, want only Emil's answer", n)
	}
	if out, code := do("send", "cleanup", "Desk: close PR 12 as Emil said", "--seen", seq(t)); code != 0 || out != "sent to cleanup\n" {
		t.Fatalf("send with a fresh seq: %d %q", code, out)
	}
	if n := delivered(t, bin); !strings.HasSuffix(n, "Desk: close PR 12 as Emil said\n<end>\n") {
		t.Errorf("delivered %q", n)
	}
}

// A note from Emil to the track counts as much as an answer.
func TestEmilsNoteMakesTheDesksSeenStale(t *testing.T) {
	_, bin := bgAsked(t)
	read := seq(t)
	asEmil(t)
	if out, code := do("send", "cleanup", "hold off on the merge"); code != 0 {
		t.Fatalf("Emil's send: %d %q", code, out)
	}
	asDeskInClaude(t, bin)
	if out, code := do("send", "cleanup", "merge it", "--seen", read); code == 0 || !strings.Contains(out, "a note: hold off on the merge") {
		t.Errorf("send: %d %q", code, out)
	}
}

// The events line prism server sends the desk carries the seq to name.
func TestTheDesksEventsLineCarriesTheSeq(t *testing.T) {
	if got := batch("", nil, []string{"solo done: ok"}, 42); got != "Events: seq 42\n- solo done: ok" {
		t.Errorf("batch %q", got)
	}
}
