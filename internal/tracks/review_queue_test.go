package tracks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emilthaudal/prism/internal/store"
)

// readyGH fakes gh for a milestone PR that is green with no reviewer asked.
type readyGH struct{ unreviewed string }

func (g readyGH) eval(_ string, c check) (string, error) {
	switch c.want {
	case "state":
		return store.PRGreen, nil
	case "unreviewed":
		return g.unreviewed, nil
	}
	return no, nil
}

// queueScript is a TRACKS_REVIEW_QUEUE_CMD that exits code: 0 means the PR is queued.
func queueScript(t *testing.T, code string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "queue")
	if err := os.WriteFile(p, []byte("#!/bin/sh\nexit "+code+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TRACKS_REVIEW_QUEUE_CMD", p)
}

func greenPRTrack(t *testing.T) (id, bin string) {
	t.Helper()
	t.Setenv(freshEnv, "off")
	id, bin = deskStarted(t)
	if out, code := do("milestones", "cleanup", "set", "api change"); code != 0 {
		t.Fatal(out)
	}
	if out, code := do("milestones", "cleanup", "pr", "1", "acme/api#4"); code != 0 {
		t.Fatal(out)
	}
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "PR is up."})
	return id, bin
}

// EMI-540: a green PR nobody was asked to review, outside the review queue, wakes its track.
func TestGreenPRNotQueuedWakesTheTrack(t *testing.T) {
	_, bin := greenPRTrack(t)
	queueScript(t, "1")
	out, errs := checks(t, false, readyGH{yes}.eval)
	if errs != "" || !strings.Contains(out, "woke its session") {
		t.Fatalf("check: %q %q", out, errs)
	}
	if n := fileText(t, filepath.Join(bin, "claude.notes")); n != "[check] pr acme/api#4 ready, not queued\n<end>\n" {
		t.Errorf("delivered %q", n)
	}
}

func TestGreenPRInTheQueueOrWithAReviewerKeepsTheMilestoneNote(t *testing.T) {
	for name, tc := range map[string]struct{ code, unreviewed string }{"queued": {"0", yes}, "reviewer asked": {"1", no}} {
		t.Run(name, func(t *testing.T) {
			_, bin := greenPRTrack(t)
			queueScript(t, tc.code)
			checks(t, false, readyGH{tc.unreviewed}.eval)
			if n := fileText(t, filepath.Join(bin, "claude.notes")); !strings.HasPrefix(n, "[milestone] 1. api change: acme/api#4 is now green") {
				t.Errorf("delivered %q", n)
			}
		})
	}
}

// Without the env setting the rule is off.
func TestReadyRuleIsOffWithoutAQueueSetting(t *testing.T) {
	_, bin := greenPRTrack(t)
	checks(t, false, readyGH{yes}.eval)
	if n := fileText(t, filepath.Join(bin, "claude.notes")); !strings.HasPrefix(n, "[milestone]") {
		t.Errorf("delivered %q", n)
	}
}

// Emil's own track gets an ask, and no note.
func TestGreenPRNotQueuedOnEmilsTrackAsksEmil(t *testing.T) {
	id, bin := greenPRTrack(t)
	if err := withBareStore(func(st *store.Store) error { return st.SetOwner(id, "emil") }); err != nil {
		t.Fatal(err)
	}
	queueScript(t, "1")
	checks(t, false, readyGH{yes}.eval)
	if a := cleanupAsks(t); len(a) != 1 || !strings.Contains(a[0].Text, "acme/api#4") || !strings.Contains(a[0].Text, "not in the review queue") {
		t.Errorf("asks %+v", a)
	}
	if exists(filepath.Join(bin, "claude.notes")) {
		t.Errorf("sent a note to Emil's session")
	}
}

func TestUnreviewedAnswer(t *testing.T) {
	green := `[{"name":"build","status":"COMPLETED","conclusion":"SUCCESS"}]`
	for _, tc := range []struct{ json, want string }{
		{`{"state":"OPEN","reviewDecision":"","reviewRequests":[],"statusCheckRollup":` + green + "}", yes},
		{`{"state":"OPEN","reviewDecision":"","reviewRequests":[{"login":"x"}],"statusCheckRollup":` + green + "}", no},
		{`{"state":"OPEN","reviewDecision":"APPROVED","reviewRequests":[],"statusCheckRollup":` + green + "}", no},
		{`{"state":"OPEN","reviewDecision":"","reviewRequests":[],"statusCheckRollup":[]}`, no},
	} {
		got, err := check{"pr", "acme/api#4", "unreviewed"}.answer([]byte(tc.json))
		if err != nil || got != tc.want {
			t.Errorf("%s: %q %v", tc.json, got, err)
		}
	}
}
