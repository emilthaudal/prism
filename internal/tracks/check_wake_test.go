package tracks

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

// checkedDeskTrack is the desk-started track cleanup waiting on PR 12's approval, with a check
// that answers what ans says.
func checkedDeskTrack(t *testing.T) (id, bin string, ans *string, eval evaluator) {
	t.Helper()
	id, bin = deskStarted(t)
	if out, code := cardIn("where: PR 12 waits on review\ncheck: pr 12 approved\n", "card", "cleanup"); code != 0 {
		t.Fatalf("card: %d %s", code, out)
	}
	a := no
	return id, bin, &a, func(string, check) (string, error) { return a, nil }
}

func cleanupAsks(t *testing.T) []store.Ask {
	t.Helper()
	v, err := getView("cleanup")
	if err != nil {
		t.Fatal(err)
	}
	return v.Asks
}

// EMI-431: a desk track whose PR gets approved is woken by the next check run, with a note in
// its session and no ask for Emil.
func TestApprovedCheckWakesAnIdleDeskSession(t *testing.T) {
	id, bin, ans, eval := checkedDeskTrack(t)
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "PR 12 is in the queue."})
	checks(t, false, eval)
	*ans = yes
	out, errs := checks(t, false, eval)
	if !strings.Contains(out, `cleanup: "pr 12 approved" is yes, woke its session`) || errs != "" {
		t.Fatalf("check: %q %q", out, errs)
	}
	if n := delivered(t, bin); n != "[check] pr 12 approved\n<end>\n" {
		t.Errorf("delivered %q", n)
	}
	if n := notes(t, id); len(n) != 1 || n[0].From != "system" || !n[0].Delivered {
		t.Errorf("notes %+v", n)
	}
	if a := cleanupAsks(t); len(a) != 0 {
		t.Errorf("Emil got an ask: %+v", a)
	}
	// The same answer again wakes nobody; a flip back says so.
	if out, _ := checks(t, false, eval); !strings.Contains(out, "unchanged") {
		t.Errorf("repeat: %q", out)
	}
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "Merged."})
	*ans = no
	checks(t, false, eval)
	if n := delivered(t, bin); !strings.HasSuffix(n, "[check] pr 12 approved: no longer true\n<end>\n") {
		t.Errorf("flip back delivered %q", n)
	}
}

// While the desk's session works, the note goes in at once as a row, as tracks send's does.
func TestCheckNoteGoesIntoAWorkingDeskSessionAtOnce(t *testing.T) {
	id, bin, ans, eval := checkedDeskTrack(t)
	*ans = yes
	if out, _ := checks(t, false, eval); !strings.Contains(out, "woke its session") {
		t.Fatalf("check: %q", out)
	}
	if n := delivered(t, bin); n != "[check] pr 12 approved\n<end>\n" {
		t.Errorf("delivered %q", n)
	}
	if n := notes(t, id); len(n) != 1 || n[0].Text != "[check] pr 12 approved" || n[0].Held || !n[0].Delivered {
		t.Errorf("notes %+v", n)
	}
	if a := cleanupAsks(t); len(a) != 0 {
		t.Errorf("Emil got an ask: %+v", a)
	}
}

// A track whose session Emil took over keeps today's behaviour: the ask is his.
func TestCheckOnATrackEmilTookOverAsksEmil(t *testing.T) {
	id, bin, ans, eval := checkedDeskTrack(t)
	if err := withBareStore(func(st *store.Store) error { return st.SetOwner(id, "emil") }); err != nil {
		t.Fatal(err)
	}
	*ans = yes
	if out, _ := checks(t, false, eval); !strings.Contains(out, "added an ask") {
		t.Fatalf("check: %q", out)
	}
	if a := cleanupAsks(t); len(a) != 1 || !strings.HasPrefix(a[0].Text, `Check "pr 12 approved" is now yes.`) {
		t.Errorf("asks %+v", a)
	}
	if delivered(t, bin) != "" || len(notes(t, id)) != 0 {
		t.Errorf("sent a note to Emil's session")
	}
}

// Prism's row shows the check and its last answer.
func TestSnapshotTrackCarriesItsCheck(t *testing.T) {
	_, _, ans, eval := checkedDeskTrack(t)
	snapCheck := func() *apiCheck {
		t.Helper()
		s, err := newLiveSource(nil).snapshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, tr := range s.(apiSnapshot).Tracks {
			if tr.Name == "cleanup" {
				return tr.Check
			}
		}
		t.Fatal("no cleanup in the snapshot")
		return nil
	}
	if c := snapCheck(); c == nil || c.Text != "pr 12 approved" || c.Answer != nil || c.RanAt != nil {
		t.Errorf("before a run: %+v", c)
	}
	*ans = yes
	checks(t, false, eval)
	if c := snapCheck(); c == nil || c.Answer == nil || *c.Answer != "yes" || c.RanAt == nil {
		t.Errorf("after a yes: %+v", c)
	}
}

// EMI-439: a check that fails three runs in a row asks, once, so a track is never left with
// nothing watching.
func TestFailingCheckAsksAfterThreeRuns(t *testing.T) {
	checkedDeskTrack(t)
	boom := func(string, check) (string, error) { return "", errors.New("not a git repository") }
	for i := 0; i < 5; i++ {
		checks(t, false, boom)
	}
	asks := cleanupAsks(t)
	if len(asks) != 1 || !strings.Contains(asks[0].Text, "failed 3 runs in a row") {
		t.Fatalf("asks %+v", asks)
	}
}

// EMI-439: a check that was already true when the session stopped wakes it, once per stop.
func TestAlreadyTrueCheckWakesAStoppedSession(t *testing.T) {
	id, _, ans, eval := checkedDeskTrack(t)
	*ans = yes
	checks(t, false, eval) // the first yes finds the session working: the note is held
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "Waiting."})
	// The flip already sent its note, so stopping again must not wake it every run.
	for i := 0; i < 3; i++ {
		if out, _ := checks(t, false, eval); !strings.Contains(out, "unchanged") {
			t.Fatalf("run %d woke again: %q", i, out)
		}
	}
	if n := notes(t, id); len(n) != 1 {
		t.Errorf("notes %+v", n)
	}
}

func TestPRCheckNamesItsRepo(t *testing.T) {
	t.Setenv("TRACKS_GH_ACCOUNTS", "acme=me-at-acme, /Users/e/Developer/acme=me-at-acme")
	c, ok := parseCheck("pr acme/pantry#191 approved")
	if !ok || c != (check{"pr", "acme/pantry#191", "approved"}) {
		t.Fatalf("%+v %v", c, ok)
	}
	if got := strings.Join(c.ghArgs(), " "); got != "pr view 191 --repo acme/pantry --json state,reviewDecision,statusCheckRollup" {
		t.Errorf("args %q", got)
	}
	if ghAccountFor("/x", c, "") != "me-at-acme" || ghAccountFor("/Users/e/Developer/acme", check{"pr", "1", "green"}, "") != "me-at-acme" || ghAccountFor("/Users/e/Developer/acme-not", check{"pr", "1", "green"}, "") != "" || ghAccountFor("/Users/e/Developer/tracks", check{"pr", "1", "green"}, "") != "" {
		t.Error("accounts")
	}
	if _, ok := parseCheck("pr -x/y#1 approved"); ok {
		t.Error("leading dash accepted")
	}
}

func TestStaleCheckStalls(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	p := stallProbe{Name: "t", Mode: "waiting", Session: true, Answered: true, State: "idle", At: now.Add(-3 * time.Hour), CheckStuck: `"pr 1 green" is already yes`}
	got := detectStalls(now, 30*time.Minute, []stallProbe{p})
	if len(got) != 1 || !strings.Contains(got[0].Detail, "already yes") {
		t.Errorf("%+v", got)
	}
	p.CheckStuck = ""
	if got := detectStalls(now, 30*time.Minute, []stallProbe{p}); len(got) != 0 {
		t.Errorf("a healthy waiting track stalled: %+v", got)
	}
}

// Retro of im-165: a review on a watched PR wakes the desk's session though the check's own
// answer (here, not merged) stays the same, once per review, and never for a review that was
// there before the check first ran.
func TestNewReviewWakesTheDeskSession(t *testing.T) {
	id, bin := deskStarted(t)
	if out, code := cardIn("where: #232 waits on platform\ncheck: pr acme/infra#232 merged\n", "card", "cleanup"); code != 0 {
		t.Fatalf("card: %d %s", code, out)
	}
	review := "2026-11-30T10:20:00Z platform-bot COMMENTED"
	eval := func(_ string, c check) (string, error) {
		switch c.want {
		case "review":
			return review, nil
		case "write jensrotne":
			return yes, nil
		case "state": // the check's PR is watched too
			return store.PROpen, nil
		}
		return no, nil
	}
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "#232 is queued."})
	if out, _ := checks(t, false, eval); strings.Contains(out, "new review") {
		t.Fatalf("an old review woke it: %q", out)
	}
	review = "2026-11-30T12:05:00Z jensrotne COMMENTED"
	out, errs := checks(t, false, eval)
	if !strings.Contains(out, "cleanup: new review on pr acme/infra#232, woke its session") || errs != "" {
		t.Fatalf("check: %q %q", out, errs)
	}
	want := "[review] pr acme/infra#232: jensrotne reviewed it (COMMENTED); read it and act on it (gh pr view 232 --repo acme/infra --comments)\n<end>\n"
	if n := delivered(t, bin); n != want {
		t.Errorf("delivered %q", n)
	}
	if out, _ := checks(t, false, eval); strings.Contains(out, "new review") {
		t.Errorf("the same review woke it twice: %q", out)
	}
	if a := cleanupAsks(t); len(a) != 0 {
		t.Errorf("Emil got an ask: %+v", a)
	}
}

func TestReviewAnswerSkipsThePRAuthor(t *testing.T) {
	c := check{"pr", "12", "review"}
	got, err := c.answer([]byte(`{"author":{"login":"me"},"reviews":[
		{"author":{"login":"jens"},"state":"COMMENTED","submittedAt":"2026-11-30T12:05:00Z"},
		{"author":{"login":"me"},"state":"COMMENTED","submittedAt":"2026-11-30T12:15:00Z"},
		{"author":{"login":"emil"},"state":"APPROVED","submittedAt":"2026-11-30T12:40:00Z"}]}`))
	if err != nil || got != "2026-11-30T12:40:00Z emil APPROVED" {
		t.Errorf("got %q %v", got, err)
	}
	if got, _ := c.answer([]byte(`{"author":{"login":"me"},"reviews":[{"author":{"login":"me"},"state":"COMMENTED","submittedAt":"x"}]}`)); got != "" {
		t.Errorf("own review: %q", got)
	}
}

// 11 Dec, whiteaway#6133: a green check fired, the session pushed fixes and kept the same check,
// and the second green read as unchanged. Checks running again re-arm it, so it wakes again.
func TestGreenCheckWakesAgainAfterAPush(t *testing.T) {
	id, bin := deskStarted(t)
	if out, code := cardIn("where: #6133 waits on CI\ncheck: pr whiteaway/whiteaway#6133 green\n", "card", "cleanup"); code != 0 {
		t.Fatalf("card: %d %s", code, out)
	}
	a := yes
	eval := func(_ string, c check) (string, error) {
		if c.want == "state" { // the check's PR is watched too
			return "", nil
		}
		return a, nil
	}
	if out, _ := checks(t, false, eval); !strings.Contains(out, "woke its session") {
		t.Fatalf("first green: %q", out)
	}
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "Pushed fixes; CI reruns."})
	a = pending
	if out, errs := checks(t, false, eval); !strings.Contains(out, "pending again, re-armed") || errs != "" {
		t.Fatalf("pending: %q", out)
	}
	if out, _ := checks(t, false, eval); !strings.Contains(out, "is pending, not recorded") {
		t.Fatalf("pending twice: %q", out)
	}
	a = yes
	if out, _ := checks(t, false, eval); !strings.Contains(out, "woke its session") {
		t.Fatalf("second green: %q", out)
	}
	if n := delivered(t, bin); strings.Count(n, "[check] pr whiteaway/whiteaway#6133 green\n") != 2 {
		t.Errorf("delivered %q", n)
	}
	if a := cleanupAsks(t); len(a) != 0 {
		t.Errorf("Emil got an ask: %+v", a)
	}
}
