package store

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
)

func twoOptions() []QOption {
	return []QOption{{Label: "merge", Description: "now"}, {Label: "wait", Description: "for review"}}
}

func TestAddQuestionRefusesNoOptionsOrNoRecommendation(t *testing.T) {
	s := newStore(t)
	mustTrack(t, s, "alpha")
	for name, sp := range map[string]QuestionSpec{
		"no options":        {Track: "alpha", From: "desk", Question: "Merge?", Recommended: 1},
		"no recommendation": {Track: "alpha", From: "desk", Question: "Merge?", Options: twoOptions()},
		"recommend past":    {Track: "alpha", From: "desk", Question: "Merge?", Options: twoOptions(), Recommended: 3},
		"ten options":       {Track: "alpha", From: "desk", Question: "Merge?", Options: make([]QOption, 10), Recommended: 1},
		"bad from":          {Track: "alpha", From: "emil", Question: "Merge?", Options: twoOptions(), Recommended: 1},
	} {
		if _, err := s.AddQuestion(sp); err == nil {
			t.Errorf("%s: added", name)
		}
	}
	if qs, _ := s.OpenQuestions(); len(qs) != 0 {
		t.Fatalf("refused questions left rows: %v", qs)
	}
	q, err := s.AddQuestion(QuestionSpec{Track: "alpha", From: "desk", Question: "Merge?", Options: twoOptions(), Recommended: 1,
		Evidence: []Evidence{{"CI green", "circleci"}}, Links: []string{"https://x/1"}})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "question", []any{q.Track, q.From, q.Recommended, q.Evidence, q.Links, q.Options}, []any{"alpha", "desk", 1,
		[]Evidence{{"CI green", "circleci"}}, []string{"https://x/1"}, twoOptions()})
}

func TestDecideEachFormAndClose(t *testing.T) {
	s := newStore(t)
	mustTrack(t, s, "alpha")
	add := func() Question {
		q, err := s.AddQuestion(QuestionSpec{Track: "alpha", From: "desk", Question: "Merge?", Options: twoOptions(), Recommended: 1})
		if err != nil {
			t.Fatal(err)
		}
		return q
	}
	q := add()
	got, err := s.Decide(q.ID, 2, "", "emil")
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "option answer", []any{got.Answer(), got.AnsweredBy, got.Open()}, []any{"wait", "emil", false})
	if _, err := s.Decide(q.ID, 1, "", "emil"); err == nil {
		t.Error("answered a closed question")
	}
	q = add()
	got, _ = s.Decide(q.ID, 0, "  do it tomorrow ", "desk")
	eq(t, "text answer", []any{got.Answer(), got.AnsweredBy, got.AnswerOption}, []any{"do it tomorrow", "desk", 0})
	q = add()
	for _, bad := range []struct {
		opt  int
		text string
	}{{3, ""}, {0, ""}, {1, "both"}} {
		if _, err := s.Decide(q.ID, bad.opt, bad.text, "emil"); err == nil {
			t.Errorf("decided with %v", bad)
		}
	}
	if err := s.CloseQuestion(q.ID, "moot"); err != nil {
		t.Fatal(err)
	}
	if open, _ := s.OpenQuestions(); len(open) != 0 {
		t.Fatalf("open after close: %v", open)
	}
	if err := s.CloseQuestion(q.ID, ""); err == nil {
		t.Error("closed twice")
	}
	if undone, _ := s.UndeliveredAnswers(); len(undone) != 2 {
		t.Fatalf("undelivered answers %d, want the two answered", len(undone))
	}
	_ = s.MarkDelivered([]int64{1})
	if undone, _ := s.UndeliveredAnswers(); len(undone) != 1 {
		t.Fatalf("undelivered after delivery %d, want 1", len(undone))
	}
}

func TestATrackEmilRunsInRexRaisesNoDecisions(t *testing.T) {
	s := newStore(t)
	mustTrack(t, s, "alpha")
	card := func(asks ...string) {
		t.Helper()
		if _, err := s.Card("alpha", CardUpdate{Asks: asks, Where: ptr("w")}); err != nil {
			t.Fatal(err)
		}
	}
	card("Ship it yes/no? Recommend: yes")
	if qs, _ := s.OpenQuestions(); len(qs) != 1 {
		t.Fatalf("%d open before the bind, want 1", len(qs))
	}
	if _, err := s.Bind("alpha", "session:rex-1", ""); err != nil {
		t.Fatal(err)
	}
	card("Ship it yes/no? Recommend: yes", "Which index: 1) products 2) orders? Recommend: 2")
	if qs, _ := s.OpenQuestions(); len(qs) != 0 {
		t.Fatalf("%d open on a track Emil runs in Rex, want 0: %v", len(qs), qs)
	}
	if _, err := s.AddQuestion(QuestionSpec{Track: "alpha", From: "desk", Question: "Merge?", Options: twoOptions(), Recommended: 1}); !errors.Is(err, ErrEmilsTrack) {
		t.Fatalf("decision add on a track Emil runs: %v, want ErrEmilsTrack", err)
	}
	// Handed to the desk, the asks it never raised are decisions; the one closed while Emil had it stays closed.
	if _, err := s.db.Exec(`INSERT INTO sessions (id, track_id, owner, host, created_at, updated_at)
		SELECT 'd1', id, 'desk', 'background', '2030-01-01T00:00:00.000000000Z', '2030-01-01T00:00:00.000000000Z' FROM tracks WHERE name = 'alpha'`); err != nil {
		t.Fatal(err)
	}
	card("Ship it yes/no? Recommend: yes", "Which index: 1) products 2) orders? Recommend: 2", "A third? Recommend: yes")
	if qs, _ := s.OpenQuestions(); len(qs) != 2 || qs[0].Question != "Which index:" || qs[1].Question != "A third?" {
		t.Fatalf("open once the desk has it: %v, want Which index and A third", qs)
	}
}

func TestAsksMirrorWithAStableIDAndCloseOnRemoval(t *testing.T) {
	s := newStore(t)
	mustTrack(t, s, "alpha")
	card := func(asks ...string) {
		if _, err := s.Card("alpha", CardUpdate{Asks: asks, Where: ptr("w")}); err != nil {
			t.Fatal(err)
		}
	}
	card("Which index: 1) products 2) orders? Recommend: 2, it is smaller.", "Ship it yes/no? Recommend: yes", "Plain words?")
	qs, _ := s.OpenQuestions()
	if len(qs) != 3 {
		t.Fatalf("%d questions, want 3: %v", len(qs), qs)
	}
	a, b, c := qs[0], qs[1], qs[2]
	eq(t, "numbered", []any{a.Question, a.Options, a.Recommended, a.Recommendation, a.From},
		[]any{"Which index:", []QOption{{Label: "products"}, {Label: "orders"}}, 2, "2, it is smaller.", "agent"})
	eq(t, "yes recommendation makes yes/no options", []any{b.Options, b.Recommended, b.Recommendation}, []any{[]QOption{{Label: "Yes"}, {Label: "No"}}, 1, "yes"})
	eq(t, "bare", []any{len(c.Options), c.Recommended}, []any{0, 0})
	// A rewrite in another order, with one ask dropped and one added, keeps the ids of the kept.
	card("Plain words?", "Ship it yes/no? Recommend: yes", "A new one?")
	qs, _ = s.OpenQuestions()
	ids := map[string]int64{}
	for _, q := range qs {
		ids[q.Question] = q.ID
	}
	if len(qs) != 3 || ids["Plain words?"] != c.ID || ids["Ship it yes/no?"] != b.ID {
		t.Fatalf("ids after rewrite: %v (want plain %d, ship %d)", ids, c.ID, b.ID)
	}
	if gone, _ := s.GetQuestion(a.ID); gone.Open() {
		t.Error("the removed ask's question is still open")
	}
	// An answered question is not reopened by the ask staying on the card.
	if _, err := s.Decide(b.ID, 0, "yes", "emil"); err != nil {
		t.Fatal(err)
	}
	card("Plain words?", "Ship it yes/no? Recommend: yes", "A new one?")
	if qs, _ = s.OpenQuestions(); len(qs) != 2 {
		t.Fatalf("%d open, want 2", len(qs))
	}
	if err := s.CloseTrack("alpha"); err != nil {
		t.Fatal(err)
	}
	if qs, _ = s.OpenQuestions(); len(qs) != 0 {
		t.Fatalf("%d open after the track closed", len(qs))
	}
}

// A session that got its answer and still lists the same ask copied its old list: the ask is not
// asked again (EMI-526), and it leaves the card rather than sitting there with no question in the
// queue (seen before: a "yes, I'll sign in" answer, then the ask re-listed and the queue empty for
// hours). Asked in other words, it is a new ask.
func TestAnAskListedAgainAfterItsAnswerWasDeliveredIsNotAskedAgain(t *testing.T) {
	s := newStore(t)
	mustTrack(t, s, "alpha")
	ask := "Type the sign-in command here, then tell me. Recommend: yes"
	card := func(asks ...string) CardResult {
		t.Helper()
		r, err := s.Card("alpha", CardUpdate{Asks: asks, Where: ptr("w")})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	card(ask)
	qs, _ := s.OpenQuestions()
	if len(qs) != 1 {
		t.Fatalf("%d questions, want 1", len(qs))
	}
	first := qs[0]
	if _, err := s.DecideDelivered(first.ID, 1, "", "emil"); err != nil {
		t.Fatal(err)
	}
	r := card(ask)
	if len(r.Asks) != 0 || len(r.Repeated) != 1 || r.Repeated[0].ID != first.ID {
		t.Fatalf("after re-list: asks %+v repeated %+v", r.Asks, r.Repeated)
	}
	if qs, _ = s.OpenQuestions(); len(qs) != 0 {
		t.Fatalf("after re-list: %+v, want no new question", qs)
	}
	if got, _ := s.GetQuestion(first.ID); got.AnswerOption != 1 {
		t.Errorf("the first answer changed: %+v", got)
	}
	reworded := "I still can't sign in: type the command again, then tell me. Recommend: yes"
	if r = card(reworded); len(r.Asks) != 1 || len(r.Repeated) != 0 {
		t.Fatalf("reworded: asks %+v repeated %+v", r.Asks, r.Repeated)
	}
	if qs, _ = s.OpenQuestions(); len(qs) != 1 || qs[0].Question == first.Question {
		t.Fatalf("reworded: %+v, want one new question", qs)
	}
}

func TestParseAsk(t *testing.T) {
	for in, want := range map[string]ParsedAsk{
		"Which? (1) one (2) two (3) three or four Recommend: 1":      {"Which?", []QOption{{Label: "one"}, {Label: "two"}, {Label: "three or four"}}, 1, "1", nil},
		"Use a/b? Recommend: b because fast":                         {Question: "Use a/b?"},
		"Read Documents/la-delivery-model-audit first":               {Question: "Read Documents/la-delivery-model-audit first"},
		"Which? 1) one 2) two 3) three Recommend: 1, 2 and 5 first.": {"Which?", []QOption{{Label: "one"}, {Label: "two"}, {Label: "three"}}, 0, "1, 2 and 5 first.", nil},
		"Which? 1) one 2) two Recommend: 2 since 1 is slow":          {"Which?", []QOption{{Label: "one"}, {Label: "two"}}, 2, "2 since 1 is slow", nil},
		"Which? 1) one 2) two Recommend: yes":                        {"Which?", []QOption{{Label: "one"}, {Label: "two"}}, 0, "yes", nil},
		"1. only one":                                                {Question: "1. only one"},
		"Ship it? Recommend: yes, it is flagged":                     {"Ship it?", []QOption{{Label: "Yes"}, {Label: "No"}}, 1, "yes, it is flagged", nil},
		"Ship it? Recommend: No since CI is red":                     {"Ship it?", []QOption{{Label: "Yes"}, {Label: "No"}}, 2, "No since CI is red", nil},
		"Ship it? Recommend: YES.":                                   {"Ship it?", []QOption{{Label: "Yes"}, {Label: "No"}}, 1, "YES.", nil},
		"Which window? Recommend: nobody should":                     {Question: "Which window?"},
		"Retry window? Recommend: 72h since the carrier retries":     {Question: "Retry window?"},
		"Why is it red?":                                             {Question: "Why is it red?"},
	} {
		got := ParseAsk(in)
		if got.Question != want.Question || got.Recommended != want.Recommended || !reflect.DeepEqual(got.Options, want.Options) {
			t.Errorf("%q: got %+v, want %+v", in, got, want)
		}
	}
}

// Today's real asks that reached Prism malformed (EMI-519), as their sessions wrote them.
func TestParseAskReadsThe30NovAsks(t *testing.T) {
	for name, tc := range map[string]struct {
		in, question string
		opts         []QOption
		rec          int
	}{
		"D577 recommendation holds a second number": {
			"Conveyor won't queue #176 (add_review_prs: github-error, 4 tries; repo has no CODEOWNERS). 1) add it yourself in Conveyor 2) name a GitHub reviewer I should request 3) I retry later. Recommend: 1, it takes 10 seconds and tells us if Conveyor's GitHub token is broken.",
			"Conveyor won't queue #176 (add_review_prs: github-error, 4 tries; repo has no CODEOWNERS).",
			labels("add it yourself in Conveyor", "name a GitHub reviewer I should request", "I retry later"), 1},
		"D578 option 1 right after another number": {
			"Staging run of #177's branch (has both PRs) before review? The goal keeps deploys with you; the reviewer wants staging evidence for level 3. 1) yes, request the staging deploy 2) no, local screenshots are enough. Recommend: 1, one Conveyor confirm, then I check the real lists on staging.",
			"Staging run of #177's branch (has both PRs) before review? The goal keeps deploys with you; the reviewer wants staging evidence for level 3.",
			labels("yes, request the staging deploy", "no, local screenshots are enough"), 1},
		"D578 written with Recommended:": {
			"Ship #177? 1) yes 2) no. Recommended: 1, it is green.",
			"Ship #177?", labels("yes", "no"), 1},
		"D582 two courses joined by , or": {
			"Conveyor does not see #173's staging hold at 4111aa2 (CircleCI pipeline ae970021, hold_staging_feature on hold, all builds green), so my deploy_branch request is refused. Approve that hold in CircleCI or Conveyor, or tell me to keep retrying later?",
			"Conveyor does not see #173's staging hold at 4111aa2 (CircleCI pipeline ae970021, hold_staging_feature on hold, all builds green), so my deploy_branch request is refused. Approve that hold in CircleCI or Conveyor, or tell me to keep retrying later?",
			labels("Approve that hold in CircleCI or Conveyor", "Tell me to keep retrying later"), 0},
		"D583 already fine": {
			`Conveyor says #176 and #177 were "moved" into developer-acceleration's queue, but that queue lists empty (earlier adds failed with github-error). 1) check Conveyor's queue page yourself 2) name a GitHub reviewer I should request instead. Recommend: 1, it tells us whether Conveyor can read deployment-service from GitHub.`,
			`Conveyor says #176 and #177 were "moved" into developer-acceleration's queue, but that queue lists empty (earlier adds failed with github-error).`,
			labels("check Conveyor's queue page yourself", "name a GitHub reviewer I should request instead"), 1},
		", or picked by label": {
			"Hold is stuck. Approve it yourself, or wait for the webhook? Recommend: wait for the webhook, it fires within minutes.",
			"Hold is stuck. Approve it yourself, or wait for the webhook?",
			labels("Approve it yourself", "Wait for the webhook"), 2},
	} {
		got := ParseAsk(tc.in)
		if got.Question != tc.question || !reflect.DeepEqual(got.Options, tc.opts) || got.Recommended != tc.rec {
			t.Errorf("%s: got %q %+v %d, want %q %+v %d", name, got.Question, got.Options, got.Recommended, tc.question, tc.opts, tc.rec)
		}
	}
	for _, in := range []string{
		"Pick: a, or b?",                      // proseOptions' shape, refused there
		"Ship it now, or not?",                // one-word side
		"A, or b, or c, or d?",                // more than one ", or"
		"Merge it, or wait for CI to finish.", // no question mark
	} {
		if got := ParseAsk(in); len(got.Options) != 0 {
			t.Errorf("%q parsed as %+v", in, got.Options)
		}
	}
	if got := ParseAsk("Ship now, or wait until Monday? Recommend: yes, it is flagged."); got.Recommended != 1 || got.Options[0].Label != "Yes" {
		t.Errorf("yes/no recommendation lost to the , or reading: %+v", got)
	}
	if got := ParseAsk("Pick 1) a 2) b. Recommend: 1. The reviewer said recommendation: 2."); got.Recommended != 1 || len(got.Options) != 2 {
		t.Errorf("a lower-case recommendation: in the text was taken for the mark: %+v", got)
	}
}

func TestMigrationMirrorsTheOpenAsksAlreadyThere(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tracks.db")
	s := openAt(t, path, testClock())
	mustTrack(t, s, "alpha")
	if _, err := s.Card("alpha", CardUpdate{Asks: []string{"Go? 1) yes 2) no Recommend: 1"}}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`DELETE FROM questions`, `PRAGMA user_version = 8`} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	s2 := openAt(t, path, testClock())
	qs, _ := s2.OpenQuestions()
	if len(qs) != 1 || qs[0].Recommended != 1 || qs[0].Track != "alpha" {
		t.Fatalf("after migrating: %+v", qs)
	}
}

// oldDB is a database as schema from left it: the columns and table later schemas added are gone.
func oldDB(t *testing.T, from int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tracks.db")
	s := openAt(t, path, testClock())
	mustTrack(t, s, "alpha")
	if _, err := s.Card("alpha", CardUpdate{Asks: []string{"Go? 1) yes 2) no Recommend: 1"}}); err != nil {
		t.Fatal(err)
	}
	drops := []string{`ALTER TABLE questions DROP COLUMN attachments`}
	if from < 11 {
		drops = append(drops, `DROP TABLE conversation`, `ALTER TABLE desk DROP COLUMN claude_session`)
	}
	if from < 10 {
		drops = append(drops, `DELETE FROM questions`, `ALTER TABLE questions DROP COLUMN ask_id`, `ALTER TABLE questions DROP COLUMN recommendation`)
	}
	if from < 9 {
		drops = append(drops, `DROP TABLE desk_queue`)
	}
	for _, q := range append(drops, fmt.Sprintf(`PRAGMA user_version = %d`, from)) {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	return path
}

func TestDatabasesAt8To10MigrateToCurrentInOneOpenWithOneBackup(t *testing.T) {
	for _, from := range []int{8, 9, 10, 11} {
		path := oldDB(t, from)
		var backups []int
		s, err := Open(path, WithClock(testClock()), WithBackup(func(v int, copyDB func(string) error) error {
			backups = append(backups, v)
			return copyDB(filepath.Join(t.TempDir(), "copy.db"))
		}))
		if err != nil {
			t.Fatal(err)
		}
		eq(t, "backups from "+fmt.Sprint(from), backups, []int{from})
		eq(t, "version", userVersion(t, s), schemaVersion)
		qs, _ := s.OpenQuestions()
		if len(qs) != 1 || qs[0].Recommended != 1 {
			t.Errorf("from %d: asks not mirrored: %+v", from, qs)
		}
		for _, q := range []string{`SELECT count(*) FROM desk_queue`, `SELECT count(*) FROM conversation`, `SELECT claude_session FROM desk`} {
			if _, err := s.db.Exec(q); err != nil {
				t.Errorf("from %d: %v", from, err)
			}
		}
		s.Close()
	}
}

func TestMigrateFromSchema8AddsQuestionColumns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tracks.db")
	s := openAt(t, path, testClock())
	for _, q := range []string{`ALTER TABLE questions DROP COLUMN ask_id`, `ALTER TABLE questions DROP COLUMN recommendation`, `ALTER TABLE questions DROP COLUMN attachments`, `PRAGMA user_version = 8`} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	s2 := openAt(t, path, testClock())
	mustTrack(t, s2, "alpha")
	if _, err := s2.Card("alpha", CardUpdate{Asks: []string{"Go? yes/no"}}); err != nil {
		t.Fatal(err)
	}
	if qs, _ := s2.OpenQuestions(); len(qs) != 1 {
		t.Fatalf("%d questions after migrating", len(qs))
	}
}

func askedStore(t *testing.T, path string) *Store {
	t.Helper()
	s := openAt(t, path, testClock())
	mustTrack(t, s, "alpha")
	if _, err := s.Card("alpha", CardUpdate{Asks: []string{"Go? 1) yes 2) no Recommend: 1", "Ship? 1) yes 2) no Recommend: 1"}}); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAnAnswerIsQueuedUntilItIsMarkedDelivered(t *testing.T) {
	s := askedStore(t, filepath.Join(t.TempDir(), "tracks.db"))
	if _, err := s.Decide(1, 1, "", "emil"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DecideDelivered(2, 2, "", "emil"); err != nil {
		t.Fatal(err)
	}
	qs, err := s.QueuedAnswers()
	if err != nil || len(qs) != 1 || qs[0].ID != 1 || !qs[0].DeliveredAt.IsZero() {
		t.Fatalf("queued %+v %v", qs, err)
	}
	if err := s.MarkDelivered([]int64{1}); err != nil {
		t.Fatal(err)
	}
	if qs, _ := s.QueuedAnswers(); len(qs) != 0 {
		t.Errorf("still queued: %+v", qs)
	}
}

func TestReopenQuestionPutsAnUndeliveredAnswerBackWithANote(t *testing.T) {
	s := askedStore(t, filepath.Join(t.TempDir(), "tracks.db"))
	s.Decide(1, 1, "", "emil")
	s.DecideDelivered(2, 1, "", "emil")
	for _, id := range []int64{1, 2} {
		if err := s.ReopenQuestion(id, "could not type"); err != nil {
			t.Fatal(err)
		}
	}
	one, _ := s.GetQuestion(1)
	if !one.Open() || !one.AnsweredAt.IsZero() || one.Answer() != "" || len(one.Evidence) != 1 || one.Evidence[0].Text != "could not type" {
		t.Errorf("not reopened: %+v", one)
	}
	if two, _ := s.GetQuestion(2); two.Open() || two.AnsweredAt.IsZero() {
		t.Errorf("a delivered answer was taken back: %+v", two)
	}
}

func TestMigrationTo13MarksEarlierAgentAnswersDelivered(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tracks.db")
	s := askedStore(t, path)
	s.Decide(1, 1, "", "emil")
	if _, err := s.db.Exec(`PRAGMA user_version = 12`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = openAt(t, path, testClock())
	if qs, _ := s.QueuedAnswers(); len(qs) != 0 {
		t.Errorf("an answer from before the queue is queued: %+v", qs)
	}
	if q, _ := s.GetQuestion(1); q.DeliveredAt.IsZero() {
		t.Error("not marked delivered")
	}
}

// A "Confirm in …" card ask and the Elicitation hook's decision are one confirm: only the
// decision is one, whichever arrives first, and the card ask alone is none (D1231).
func TestAConfirmAskIsNotAskedTwice(t *testing.T) {
	const ask = "Confirm in Gatekeeper: pantry #429 to production — pop-up in this track's pane"
	open := func(s *Store) (n int) {
		qs, err := s.OpenQuestions()
		if err != nil {
			t.Fatal(err)
		}
		return len(qs)
	}
	setup := func(t *testing.T) *Store {
		s := newStore(t)
		mustTrack(t, s, "alpha")
		if _, err := s.db.Exec(`INSERT INTO sessions (id, track_id, owner, host, cwd, created_at, updated_at) VALUES ('s1', (SELECT id FROM tracks WHERE name = 'alpha'), 'desk', 'background', '', ?, ?)`,
			fmtTime(s.now()), fmtTime(s.now())); err != nil {
			t.Fatal(err)
		}
		return s
	}
	prompt := func(s *Store) {
		if _, ok, err := s.AddPromptQuestion("s1", "gatekeeper: Confirm", []string{"Done, continue", "Decline"}, []string{"https://x/1"}); err != nil || !ok {
			t.Fatalf("prompt: %v %v", ok, err)
		}
	}
	t.Run("ask first", func(t *testing.T) {
		s := setup(t)
		if _, err := s.Card("alpha", CardUpdate{Asks: []string{ask}, Where: ptr("w")}); err != nil {
			t.Fatal(err)
		}
		eq(t, "before the prompt", open(s), 0)
		prompt(s)
		eq(t, "after the prompt", open(s), 1)
	})
	t.Run("prompt first", func(t *testing.T) {
		s := setup(t)
		prompt(s)
		if _, err := s.Card("alpha", CardUpdate{Asks: []string{ask}, Where: ptr("w")}); err != nil {
			t.Fatal(err)
		}
		eq(t, "ask and prompt", open(s), 1)
	})
	t.Run("another ask stays", func(t *testing.T) {
		s := setup(t)
		prompt(s)
		if _, err := s.Card("alpha", CardUpdate{Asks: []string{ask, "Go? 1) yes 2) no Recommend: 1"}, Where: ptr("w")}); err != nil {
			t.Fatal(err)
		}
		eq(t, "the other ask and the prompt", open(s), 2)
	})
}
