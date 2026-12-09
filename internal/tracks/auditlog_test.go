package tracks

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

var auditT0 = time.Date(2026, 12, 8, 19, 0, 0, 0, time.UTC)

func atMin(min float64) time.Time { return auditT0.Add(time.Duration(min * float64(time.Minute))) }

// auditFixture is one track, flags, with a desk session s1 and Emil's question D951.
func auditFixture() store.AuditLog {
	return store.AuditLog{
		Tracks:   []store.AuditTrack{{ID: 1, Name: "flags", Mode: "background", CheckText: "pr 1 green"}},
		Sessions: []store.AuditSession{{ID: "s1", TrackID: 1, Owner: "desk", Host: "background", Status: "idle", CreatedAt: atMin(0), UpdatedAt: atMin(0)}},
		Questions: []store.Question{{ID: 951, TrackID: 1, Track: "flags", From: "agent", Question: "Where does the flags API run? None of the 50 contexts fits.",
			Options: []store.QOption{{Label: "add a feature-flags context"}, {Label: "use infrastructure"}}, CreatedAt: atMin(23)}},
		Newest: atMin(120),
	}
}

func answer(l *store.AuditLog, id int64, words string, answered, delivered time.Time) {
	for i := range l.Questions {
		if l.Questions[i].ID == id {
			l.Questions[i].AnswerText, l.Questions[i].AnsweredBy = words, "emil"
			l.Questions[i].AnsweredAt, l.Questions[i].DeliveredAt, l.Questions[i].ClosedAt = answered, delivered, answered
		}
	}
}

func ruleFindings(l store.AuditLog, rule int) []auditFinding {
	var out []auditFinding
	for _, f := range audit(l, auditT0.Add(-time.Hour), l.Newest) {
		if f.Rule == rule {
			out = append(out, f)
		}
	}
	return out
}

func TestAuditRule1FindsAnAnswerHeldInANoteThatNeverLanded(t *testing.T) {
	l := auditFixture()
	answer(&l, 951, "lets park the track", atMin(26), atMin(26))
	l.Messages = []store.AuditMessage{{ID: 2648, Session: "s1", From: "emil", Kind: "note", Held: true, CreatedAt: atMin(26),
		Text: "Emil's answer to your ask 1, \"Where does the flags API run?\": lets park the track"}}
	fs := ruleFindings(l, 1)
	if len(fs) != 1 || fs[0].D != 951 || !slices.Equal(fs[0].Messages, []int64{2648}) || fs[0].Session != "s1" {
		t.Fatalf("want D951 held in note 2648, got %+v", fs)
	}
}

// From the cursor model on, an answer's row is delivered once its session's cursor has passed it.
func TestAuditRule1JudgesAnAnswerRowByItsSessionsCursor(t *testing.T) {
	for _, c := range []struct {
		cursor int64
		want   int
	}{{2647, 1}, {2648, 0}, {3000, 0}} {
		l := auditFixture()
		answer(&l, 951, "lets park the track", atMin(26), time.Time{})
		l.Sessions[0].Cursor = c.cursor
		l.QuestionRow = map[int64]int64{951: 2648}
		l.Messages = []store.AuditMessage{{ID: 2648, Session: "s1", From: "emil", Kind: "answer", CreatedAt: atMin(26), Text: "lets park the track"}}
		if fs := ruleFindings(l, 1); len(fs) != c.want || (c.want == 1 && !slices.Equal(fs[0].Messages, []int64{2648})) {
			t.Errorf("cursor %d: want %d findings, got %+v", c.cursor, c.want, fs)
		}
	}
}

// After the cursor model began, an answer with no row went back through the hook's reply (a
// permission prompt, a Conveyor confirm): the audit passes it (9 Dec: 43 such were flagged).
func TestAuditRule1PassesAHookAnswerAfterTheCursor(t *testing.T) {
	l := auditFixture()
	l.Questions = append(l.Questions, store.Question{ID: 952, TrackID: 1, Track: "flags", From: "agent", Question: "Merge PR 3?", CreatedAt: atMin(30)})
	answer(&l, 951, "use infrastructure", atMin(26), atMin(27))
	answer(&l, 952, "yes", atMin(40), atMin(40))
	l.Sessions[0].Cursor = 2648
	l.QuestionRow = map[int64]int64{951: 2648}
	l.Messages = []store.AuditMessage{{ID: 2648, Session: "s1", From: "emil", Kind: "answer", CreatedAt: atMin(26), Text: "use infrastructure"}}
	if fs := ruleFindings(l, 1); len(fs) != 0 {
		t.Fatalf("a hook answer was flagged: %+v", fs)
	}
}

func TestAuditRule1PassesAnAnswerWhoseNoteLandedOnce(t *testing.T) {
	l := auditFixture()
	answer(&l, 951, "use infrastructure", atMin(26), atMin(27))
	l.Messages = []store.AuditMessage{{ID: 2648, Session: "s1", From: "emil", Kind: "note", CreatedAt: atMin(26), DeliveredAt: atMin(27),
		Text: "Emil's answer to your ask 1, \"Where does the flags API run?\": use infrastructure"}}
	if fs := ruleFindings(l, 1); len(fs) != 0 {
		t.Fatalf("a delivered answer was flagged: %+v", fs)
	}
}

func TestAuditRule1FindsTheDeskPassingOnAnAnswerTheSessionHad(t *testing.T) {
	l := auditFixture()
	answer(&l, 951, "use infrastructure", atMin(26), atMin(26))
	l.Messages = []store.AuditMessage{{ID: 2650, Session: "s1", From: "desk", Kind: "note", CreatedAt: atMin(30), DeliveredAt: atMin(30),
		Text: "Desk: Emil answered D951: use infrastructure."}}
	fs := ruleFindings(l, 1)
	if len(fs) != 1 || fs[0].D != 951 || !slices.Equal(fs[0].Messages, []int64{2650}) {
		t.Fatalf("want the relay of D951 as a second delivery, got %+v", fs)
	}
}

func TestAuditRule2FindsAQuestionRaisedAgainAfterItsAnswer(t *testing.T) {
	l := auditFixture()
	answer(&l, 951, "use infrastructure", atMin(26), atMin(26))
	l.Questions = append(l.Questions, store.Question{ID: 960, TrackID: 1, From: "agent", CreatedAt: atMin(40),
		Question: "Where does the flags API run?  None of the 50 contexts fits"})
	fs := ruleFindings(l, 2)
	if len(fs) != 1 || fs[0].D != 960 || fs[0].Earlier != 951 {
		t.Fatalf("want D960 as a repeat of D951, got %+v", fs)
	}
}

func TestAuditRule2FindsAShortQuestionAskedAgainWhileOpen(t *testing.T) {
	l := auditFixture()
	l.Questions = []store.Question{
		{ID: 50, TrackID: 1, From: "agent", Question: "Which findings become slices?", CreatedAt: atMin(1)},
		{ID: 54, TrackID: 1, From: "agent", Question: "Which findings become slices?", CreatedAt: atMin(2)},
	}
	fs := ruleFindings(l, 2)
	if len(fs) != 1 || fs[0].D != 54 || fs[0].Earlier != 50 {
		t.Fatalf("want D54 as a repeat of open D50, got %+v", fs)
	}
}

func TestAuditRule2PassesTheSameWordsAboutAnotherPR(t *testing.T) {
	l := auditFixture()
	l.Questions = []store.Question{
		{ID: 1, TrackID: 1, From: "agent", Question: "Confirm in Conveyor: deploy order-service #682 to staging for the e2e", CreatedAt: atMin(1), AnsweredAt: atMin(2), AnsweredBy: "emil", ClosedAt: atMin(2)},
		{ID: 2, TrackID: 1, From: "agent", Question: "Confirm in Conveyor: deploy order-service #683 to staging for the e2e", CreatedAt: atMin(10)},
		{ID: 3, TrackID: 2, From: "agent", Question: "Confirm in Conveyor: deploy order-service #682 to staging for the e2e", CreatedAt: atMin(11)},
	}
	if fs := ruleFindings(l, 2); len(fs) != 0 {
		t.Fatalf("another PR, or another track, was read as a repeat: %+v", fs)
	}
}

func TestAuditRule3FindsANoteSentAfterAnAnswerSaidPark(t *testing.T) {
	l := auditFixture()
	answer(&l, 951, "lets park the track, this was meant as a side experiment", atMin(26), atMin(26))
	l.Messages = []store.AuditMessage{{ID: 2660, Session: "s1", From: "desk", Kind: "note", CreatedAt: atMin(30), DeliveredAt: atMin(30),
		Text: "Desk: rerun the review of PR #2 in the foreground."}}
	fs := ruleFindings(l, 3)
	if len(fs) != 1 || fs[0].D != 951 || !slices.Equal(fs[0].Messages, []int64{2660}) {
		t.Fatalf("want note 2660 sent to a track D951 parked, got %+v", fs)
	}
}

func TestAuditRule3PassesANoteThatLandedBeforeThePark(t *testing.T) {
	l := auditFixture()
	answer(&l, 951, "lets park the track", atMin(26), atMin(26))
	l.Messages = []store.AuditMessage{{ID: 2647, Session: "s1", From: "desk", Kind: "note", CreatedAt: atMin(23.9), DeliveredAt: atMin(24),
		Text: "Desk: rerun the review of PR #2 in the foreground. D951 is with Emil."}}
	l.Events = []store.AuditEvent{{ID: 1, At: atMin(50), Event: "mode", Kind: "focus", TrackID: 1}}
	l.Messages = append(l.Messages, store.AuditMessage{ID: 2700, Session: "s1", From: "system", Kind: "note", CreatedAt: atMin(60), DeliveredAt: atMin(60), Text: "[check] pr 1 green"})
	if fs := ruleFindings(l, 3); len(fs) != 0 {
		t.Fatalf("a note before the park, or after Emil unparked, was flagged: %+v", fs)
	}
}

func TestAuditRule4FindsTheDeskCallingAnAnsweredQuestionOpen(t *testing.T) {
	l := auditFixture()
	answer(&l, 951, "lets park the track", atMin(26), atMin(26))
	l.Conversation = []store.Entry{{ID: 4223, At: atMin(27), Role: store.RoleDesk, Text: "Two things:\n- **D951:** where the flags API runs is still open. I recommend 1."}}
	l.Questions = append(l.Questions, store.Question{ID: 941, TrackID: 1, From: "agent", Question: "Repo name?", CreatedAt: atMin(1), AnsweredBy: "emil", AnsweredAt: atMin(13), DeliveredAt: atMin(13), ClosedAt: atMin(13)})
	l.Messages = []store.AuditMessage{{ID: 2606, Session: "s1", From: "desk", Kind: "note", CreatedAt: atMin(12.9), DeliveredAt: atMin(14), Text: "Desk: keep your session alive."}}
	fs := ruleFindings(l, 4)
	if len(fs) != 2 || fs[0].D != 941 || !slices.Equal(fs[0].Messages, []int64{2606}) || fs[1].D != 951 || fs[1].Track != "flags" {
		t.Fatalf("want note 2606 overtaken by D941 and chat 4223 on D951, got %+v", fs)
	}
}

func TestAuditRule4PassesADeskThatKnowsTheAnswer(t *testing.T) {
	l := auditFixture()
	answer(&l, 951, "lets park the track", atMin(26), atMin(26))
	l.Conversation = []store.Entry{
		{ID: 4224, At: atMin(27), Role: store.RoleDesk, Text: "You answered D951 with park, so nothing is still waiting on you."},
		{ID: 4225, At: atMin(20), Role: store.RoleDesk, Text: "D951 is still open."},
	}
	l.Messages = []store.AuditMessage{{ID: 2647, Session: "s1", From: "desk", Kind: "note", CreatedAt: atMin(23.9), DeliveredAt: atMin(24), Text: "Desk: D951 is with Emil."}}
	if fs := ruleFindings(l, 4); len(fs) != 0 {
		t.Fatalf("a desk that knew the answer, or wrote before it, was flagged: %+v", fs)
	}
}

func TestAuditRule5FindsAStoppedSessionOnlyTheDeskWoke(t *testing.T) {
	l := auditFixture()
	l.Sessions[0].Status, l.Sessions[0].EndedAt = "done", atMin(10)
	l.Messages = []store.AuditMessage{{ID: 3000, Session: "s1", From: "desk", Kind: "note", CreatedAt: atMin(100), DeliveredAt: atMin(100), Text: "Desk: you stopped with nothing to wake you."}}
	fs := ruleFindings(l, 5)
	if len(fs) != 1 || fs[0].Session != "s1" || fs[0].At != atMin(10) {
		t.Fatalf("want s1 stalled from minute 10, got %+v", fs)
	}
}

func TestAuditRule5PassesASessionItsCheckWoke(t *testing.T) {
	l := auditFixture()
	l.Sessions[0].Status, l.Sessions[0].EndedAt = "done", atMin(10)
	l.Messages = []store.AuditMessage{{ID: 3001, Session: "s1", From: "system", Kind: "note", CreatedAt: atMin(100), DeliveredAt: atMin(100), Text: "[check] pr 1 green"}}
	l.Questions[0].CreatedAt = atMin(200)
	if fs := ruleFindings(l, 5); len(fs) != 0 {
		t.Fatalf("a check wake was read as a stall: %+v", fs)
	}
}

func TestAuditRule5FindsADeskTrackWaitingNowWithNothingToWakeIt(t *testing.T) {
	l := auditFixture()
	l.Tracks[0].CheckText = ""
	l.Questions = nil
	fs := ruleFindings(l, 5)
	if len(fs) != 1 || !fs[0].Now || fs[0].Track != "flags" {
		t.Fatalf("want flags waiting now, got %+v", fs)
	}
}

func TestAuditKeepsOnlyTheWindow(t *testing.T) {
	l := auditFixture()
	answer(&l, 951, "lets park the track", atMin(26), atMin(26))
	l.Messages = []store.AuditMessage{{ID: 2660, Session: "s1", From: "desk", Kind: "note", CreatedAt: atMin(30), DeliveredAt: atMin(30), Text: "Desk: go on."}}
	if fs := audit(l, atMin(31), l.Newest); len(fs) != 0 {
		t.Fatalf("a finding before the window was kept: %+v", fs)
	}
}

func TestAuditRule6FindsMilestonesThatDriftFromTheWork(t *testing.T) {
	l := auditFixture()
	l.Tracks[0].CreatedAt, l.Tracks[0].UpdatedAt = atMin(0), atMin(0).Add(30*time.Hour)
	var list []store.AuditMilestone
	for i := 0; i < 8; i++ {
		list = append(list, store.AuditMilestone{Title: "m" + string(rune('1'+i))})
	}
	list[2].ReachedAt = atMin(60)
	l.Milestones = map[int64][]store.AuditMilestone{1: list}
	fs := ruleFindings(l, 6)
	if len(fs) != 3 {
		t.Fatalf("want drift, out of order and too long, got %+v", fs)
	}
	for i, want := range []string{"ticked out of order: milestone 3 reached while an earlier one was open", "after the milestones last changed", "8 milestones, more than 7"} {
		if !strings.Contains(fs[i].Why, want) {
			t.Errorf("finding %d: %q lacks %q", i, fs[i].Why, want)
		}
	}
	l.MilestoneEvents = []store.AuditEvent{{At: atMin(0).Add(29 * time.Hour), Event: "milestones", Kind: "tick", TrackID: 1}}
	l.Milestones[1] = []store.AuditMilestone{{Title: "a", ReachedAt: atMin(60)}, {Title: "b"}}
	if fs := ruleFindings(l, 6); len(fs) != 0 {
		t.Errorf("clean track flagged: %+v", fs)
	}
}

func TestAuditCommandReadsTheDatabaseWithoutWritingIt(t *testing.T) {
	setup(t)
	st, err := store.Open(dbPath(), store.WithCreate())
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	before := dbFileBytes(t)
	var out bytes.Buffer
	if code := Run([]string{"audit", "--json", "--since", "3d"}, nil, &out, &out); code != 0 {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	var got struct {
		Counts   map[string]int
		Findings []auditFinding
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	if len(got.Counts) != 6 || got.Findings == nil {
		t.Fatalf("want six zero counts and an empty list: %s", out.String())
	}
	if !bytes.Equal(before, dbFileBytes(t)) {
		t.Fatal("tracks audit changed tracks.db")
	}
	if code := Run([]string{"audit", "--since", "soon"}, nil, &out, &out); code == 0 {
		t.Fatal("a bad --since was taken")
	}
}

func dbFileBytes(t *testing.T) []byte {
	t.Helper()
	var all []byte
	for _, suffix := range []string{"", "-wal"} {
		b, err := os.ReadFile(filepath.Clean(dbPath() + suffix))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		all = append(all, b...)
	}
	return all
}
