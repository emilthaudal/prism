package tracks

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/emilthaudal/prism/internal/deskui"
)

type fakeJira struct {
	issues []intakeIssue
	calls  []string
	err    error
}

func (f *fakeJira) Search(string) ([]intakeIssue, error) { return f.issues, f.err }
func (f *fakeJira) Assign(k string) error                { f.calls = append(f.calls, "assign "+k); return nil }
func (f *fakeJira) Move(k, t string) (bool, error) {
	f.calls = append(f.calls, "move "+k+" "+t)
	return true, nil
}
func (f *fakeJira) Comment(k, _ string) error { f.calls = append(f.calls, "comment "+k); return nil }
func (f *fakeJira) Unlabel(k, l string) error {
	f.calls = append(f.calls, "unlabel "+k+" "+l)
	return nil
}

func okUsage() *deskui.Usage {
	r := time.Date(2026, 12, 11, 8, 0, 0, 0, time.Local)
	return &deskui.Usage{FiveHour: &deskui.UsageLimit{UsedPercentage: 10}, SevenDay: &deskui.UsageLimit{UsedPercentage: 20, ResetsAt: &r}}
}

func TestIntakeGate(t *testing.T) {
	at := func(s string) time.Time { x, _ := time.ParseInLocation("2006-01-02 15:04", s, time.Local); return x }
	hot := okUsage()
	hot.FiveHour.UsedPercentage = 95
	tests := []struct {
		name string
		now  string
		open int
		u    *deskui.Usage
		want string
	}{
		{"open", "2026-12-04 10:00", 2, okUsage(), ""},
		{"starts at eight", "2026-12-04 08:00", 0, okUsage(), ""},
		{"before hours", "2026-12-04 07:59", 0, okUsage(), "outside hours"},
		{"after hours", "2026-12-04 17:00", 0, okUsage(), "outside hours"},
		{"saturday", "2026-12-05 10:00", 0, okUsage(), "weekend"},
		{"sunday", "2026-12-06 10:00", 0, okUsage(), "weekend"},
		{"slots full", "2026-12-04 10:00", 3, okUsage(), "no free slot"},
		{"over pace", "2026-12-04 10:00", 0, hot, "over pace"},
		{"no usage", "2026-12-04 10:00", 0, nil, "over pace"},
	}
	for _, tt := range tests {
		if got := intakeGate(at(tt.now), tt.open, tt.u); !strings.Contains(got, tt.want) || (tt.want == "") != (got == "") {
			t.Errorf("%s: gate = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestIntakeMissing(t *testing.T) {
	tests := []struct{ name, desc, want string }{
		{"empty", "  ", "a description and acceptance criteria"},
		{"no criteria", "Do the thing", "acceptance criteria"},
		{"ready", "Do it.\nAcceptance criteria:\n- works", ""},
	}
	for _, tt := range tests {
		if got := strings.Join(intakeMissing(intakeIssue{Description: tt.desc}), " and "); got != tt.want {
			t.Errorf("%s: missing = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func intakeRun(t *testing.T, dry bool, f *fakeJira, startErr error) (string, []string, error) {
	t.Helper()
	var started []string
	var out bytes.Buffer
	err := runIntake(dry, intakeDeps{
		jira: f, now: time.Date(2026, 12, 4, 10, 0, 0, 0, time.Local), usage: okUsage(),
		link:  func(k string) string { return "https://x/" + k },
		start: func(n, g string) error { started = append(started, n+"|"+g); return startErr },
		logPick: func(n, a, d string) error {
			started = append(started, "log "+n+" "+d)
			return nil
		},
	}, &out)
	return out.String(), started, err
}

func TestRunIntake(t *testing.T) {
	ready := "Acceptance criteria: works"
	f := &fakeJira{issues: []intakeIssue{
		{Key: "AS-1", Description: ready, Blocked: true},
		{Key: "AS-2", Summary: "Fix it", Description: ready},
		{Key: "AS-3", Description: ready},
	}}
	out, started, err := intakeRun(t, false, f, nil)
	if err != nil || !strings.Contains(out, "picked AS-2 as track as-2") {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if got := strings.Join(f.calls, ","); got != "assign AS-2,move AS-2 In Progress,comment AS-2" {
		t.Errorf("calls = %s", got)
	}
	if len(started) != 2 || started[0] != "as-2|AS-2: Fix it (https://x/AS-2)" || !strings.Contains(started[1], "7-day usage 20%") {
		t.Errorf("started = %v", started)
	}

	f = &fakeJira{issues: []intakeIssue{{Key: "AS-2", Summary: "Fix it", Description: ready}}}
	out, started, _ = intakeRun(t, true, f, nil)
	if len(f.calls) != 0 || len(started) != 0 || !strings.Contains(out, "would pick AS-2") {
		t.Errorf("dry run changed things: %v %v %q", f.calls, started, out)
	}

	f = &fakeJira{issues: []intakeIssue{{Key: "AS-4", Description: "no criteria"}, {Key: "AS-5", Description: ready}}}
	_, started, _ = intakeRun(t, false, f, nil)
	if got := strings.Join(f.calls, ","); got != "comment AS-4,unlabel AS-4 agent-ready" || len(started) != 0 {
		t.Errorf("not-ready: calls=%s started=%v", got, started)
	}

	out, _, _ = intakeRun(t, false, &fakeJira{}, nil)
	if !strings.Contains(out, "no ready ticket") {
		t.Errorf("out = %q", out)
	}
	if _, _, err := intakeRun(t, false, &fakeJira{err: errors.New("down")}, nil); err == nil {
		t.Error("a failing search must return an error")
	}
}
