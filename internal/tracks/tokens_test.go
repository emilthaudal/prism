package tracks

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/emilthaudal/prism/internal/deskui"
)

func TestTranscriptSpent(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := filepath.Join(transcriptsDir(), "proj")
	os.MkdirAll(dir, 0o755)
	lines := `{"type":"user","message":{"content":"hi"}}
{"type":"assistant","message":{"id":"m1","usage":{"input_tokens":10,"output_tokens":5,"cache_creation_input_tokens":100,"cache_read_input_tokens":1000}}}
{"type":"assistant","message":{"id":"m1","usage":{"input_tokens":10,"output_tokens":5,"cache_creation_input_tokens":100,"cache_read_input_tokens":1000}}}
{"type":"assistant","message":{"id":"m2","usage":{"input_tokens":1,"output_tokens":2}}}
`
	os.WriteFile(filepath.Join(dir, "abc.jsonl"), []byte(lines), 0o600)
	if got := transcriptSpent("abc"); got != 1115+3 {
		t.Errorf("spent = %d, want 1118", got)
	}
	if got := transcriptSpent("none"); got != 0 {
		t.Errorf("missing transcript = %d", got)
	}
}

func TestFactoryPace(t *testing.T) {
	at := func(s string) time.Time { x, _ := time.Parse("2006-01-02 15:04", s); return x }
	usage := func(five, seven float64, reset string) *deskui.Usage {
		r := at(reset)
		return &deskui.Usage{FiveHour: &deskui.UsageLimit{UsedPercentage: five}, SevenDay: &deskui.UsageLimit{UsedPercentage: seven, ResetsAt: &r}}
	}
	// Fri 4 Dec 2026; Mon 7 .. Fri 11 are the next work days.
	tests := []struct {
		name  string
		u     *deskui.Usage
		now   string
		share float64
		under bool
	}{
		{"friday, reset next friday 08:00: 5 work days", usage(10, 30, "2026-12-11 08:00"), "2026-12-04 09:00", 40.0 / 5, true},
		{"monday, reset sunday: 5 work days", usage(10, 0, "2026-12-13 00:00"), "2026-12-07 09:00", 14, true},
		{"five-hour at 70", usage(70, 10, "2026-12-11 08:00"), "2026-12-04 09:00", 60.0 / 5, false},
		{"reserve eaten", usage(10, 75, "2026-12-11 08:00"), "2026-12-04 09:00", 0, false},
		{"weekend before reset on saturday", usage(10, 0, "2026-12-06 08:00"), "2026-12-05 09:00", 0, false},
		{"no usage", nil, "2026-12-04 09:00", 0, false},
	}
	for _, tt := range tests {
		now := at(tt.now)
		if got := factoryShare(tt.u, now, factoryReserve); got < tt.share-1e-9 || got > tt.share+1e-9 {
			t.Errorf("%s: share = %v, want %v", tt.name, got, tt.share)
		}
		if got := factoryUnderPace(tt.u, now, factoryReserve); got != tt.under {
			t.Errorf("%s: under = %v, want %v", tt.name, got, tt.under)
		}
	}
}

func TestLoopTokenBudget(t *testing.T) {
	now := time.Now()
	l := loopState{Turns: 5, Turn: 1, Until: now.Add(time.Hour), Budget: 70, TokenBudget: 1000}
	if s := loopNext(l, loopInput{now: now, spent: 999}); s.kind != loopRunning {
		t.Errorf("under budget: %+v", s)
	}
	if s := loopNext(l, loopInput{now: now, spent: 1000}); s.kind != loopEnded {
		t.Errorf("at budget: %+v", s)
	}
	l.TokenBudget = 0
	if s := loopNext(l, loopInput{now: now, spent: 1 << 30}); s.kind != loopRunning {
		t.Errorf("no budget: %+v", s)
	}
}
