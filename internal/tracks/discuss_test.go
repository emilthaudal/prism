package tracks

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

// discussed starts a stream session on track cleanup whose card has D1284's ask, a second ask and
// a check, and opens the first to discuss it.
func discussed(t *testing.T) (id string, qid, other int64, st *streamTest, c serveClient) {
	t.Helper()
	id, _, st = streamStarted(t)
	_, c = serveHub(t, newLiveSource(newDeskRunner(io.Discard)))
	if err := writeServeInfo(serveInfo{URL: c.url, Token: serveToken, PID: os.Getpid(), Version: serveVersion}); err != nil {
		t.Fatal(err)
	}
	if out, code := cardIn("where: waits on Emil\ncheck: pr 7 approved\nasks:\n"+d1284+"\nRetry window? 1) 24h 2) 72h. Recommend: 2, the carrier retries for two days.\n", "card", "cleanup"); code != 0 {
		t.Fatal(out)
	}
	for _, q := range openQuestions(t) {
		if strings.HasPrefix(q.Question, "44 wholesaleDK") {
			qid = q.ID
		} else {
			other = q.ID
		}
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv(deskTokenEnv, "")
	if code, b := c.req(http.MethodPost, "/v1/questions/"+decisionLabel(qid)+"/discuss", serveToken, "{}"); code != http.StatusOK {
		t.Fatalf("discuss: %d %s", code, b)
	}
	return id, qid, other, st, c
}

// typed is a prompt and the reply to it in the Rex pane of session id.
func typed(t *testing.T, id, prompt, reply string) {
	t.Helper()
	if err := withBareStore(func(s *store.Store) error {
		if err := s.SessionHook(store.SessionEvent{ID: id, Event: store.SessionPrompt, Prompt: prompt}); err != nil {
			return err
		}
		return s.SessionHook(store.SessionEvent{ID: id, Event: store.SessionStop, LastAnswer: reply})
	}); err != nil {
		t.Fatal(err)
	}
}

// approvedCheck runs tracks check with pr 7 approved, as launchd does every ten minutes.
func approvedCheck(t *testing.T) {
	t.Helper()
	var out, errw bytes.Buffer
	if err := runChecksStore(false, func(_ string, c check) (string, error) {
		if c.want == "approved" {
			return yes, nil
		}
		return pending, nil
	}, &out, &errw); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "woke its session") {
		t.Fatalf("the check did not fire: %s%s", out.String(), errw.String())
	}
}

func TestDiscussPausesTheTrackUntilTheHandBack(t *testing.T) {
	id, qid, other, st, c := discussed(t)
	if st.running(id) || len(st.prompts) != 1 {
		t.Fatalf("running %v, panes %q", st.running(id), st.opened)
	}
	for _, want := range []string{"44 wholesaleDK orders", "1) one-off script writes", "production write, reviewed script", "3) leave them in OrderPlaced", "since #953 stops new cases", "root cause"} {
		if !strings.Contains(st.prompts[0], want) {
			t.Errorf("the pane's prompt lacks %q:\n%s", want, st.prompts[0])
		}
	}
	typed(t, id, st.prompts[0], "Here is the decision.")

	q := questionByID(t, qid)
	if !q.Open() || !q.Discussing() || apiQuestionOf(q, nil).DiscussingAt == nil {
		t.Errorf("not shown as being discussed: %+v", q)
	}
	if code, b := c.req(http.MethodPost, "/v1/questions/"+decisionLabel(qid)+"/answer", serveToken, `{"option": 0}`); code != http.StatusConflict {
		t.Errorf("answered while discussed: %d %s", code, b)
	}
	if code, b := c.req(http.MethodPost, "/v1/questions/"+decisionLabel(other)+"/discuss", serveToken, "{}"); code != http.StatusConflict {
		t.Errorf("a second discussion on the track: %d %s", code, b)
	}

	// Nothing wakes it or writes to it: the check's note waits, and the desk is refused.
	lines := len(st.lines(t))
	approvedCheck(t)
	st.h.tick(time.Now())
	if n := noteRows(t, id); len(n) != 1 || n[0].Delivered || n[0].Text != "[check] pr 7 approved" {
		t.Errorf("the check's note: %+v", n)
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", deskClaude)
	if out, code := seenDo("send", "cleanup", "go on"); code == 0 {
		t.Errorf("the desk wrote to it: %s", out)
	}
	if out, code := do("decision", "add", "cleanup", "--question", "Merge?", "--option", "yes", "--option", "no", "--recommend", "1"); code == 0 {
		t.Errorf("the desk raised a decision on it: %s", out)
	}
	if l := st.lines(t); len(l) != lines || st.running(id) {
		t.Errorf("the session was woken: %q", l[lines:])
	}

	// He objects, they agree, and a milestone reached meanwhile does not cost the conversation.
	typed(t, id, "where do these come from, and why can't we redrive?", "Agreed: fix the consumer, then redrive.")
	if out, code := do("milestones", "cleanup", "set", "one", "two"); code != 0 {
		t.Fatal(out)
	}
	if out, code := do("milestones", "cleanup", "tick", "1"); code != 0 {
		t.Fatal(out)
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	if q := questionByID(t, other); !q.Open() {
		t.Errorf("the track's other decision closed: %+v", q)
	}
	if code, b := c.req(http.MethodPost, "/v1/sessions/"+id+"/handback", serveToken, "{}"); code != http.StatusOK {
		t.Fatalf("handback: %d %s", code, b)
	}
	if s, _ := deskSessionRow(t, id); s.Owner != "desk" || !st.running(id) {
		t.Errorf("not the desk's again: %+v, running %v", s, st.running(id))
	}
	if q := questionByID(t, qid); q.Open() || q.Discussing() || q.AnswerText != "discussed in Rex: Agreed: fix the consumer, then redrive." {
		t.Errorf("the discussed decision: %+v", q)
	}
	if qs := openQuestions(t); len(qs) != 1 || qs[0].ID != other {
		t.Errorf("open after the hand back: %+v", qs)
	}
	eventually(t, "both notes to arrive", func() bool {
		return !slices.ContainsFunc(noteRows(t, id), func(n noteRow) bool { return !n.Delivered })
	})
	got := strings.Join(st.lines(t)[lines:], "\n")
	if !strings.Contains(got, "[discuss] Emil handed the track back after discussing "+decisionLabel(qid)) || !strings.Contains(got, "[check] pr 7 approved") {
		t.Errorf("the session went on from:\n%s", got)
	}
	if v, err := getView("cleanup"); err != nil || len(v.Asks) != 1 || !strings.HasPrefix(v.Asks[0].Text, "Retry window?") {
		t.Errorf("the card's asks: %+v %v", v.Asks, err)
	}
	if !slices.ContainsFunc(st.notified, func(l string) bool { return strings.Contains(l, "after discussing "+decisionLabel(qid)) }) {
		t.Errorf("the desk was not told: %q", st.notified)
	}
}

// Emil opens it and closes the pane without a word: the decision is open as before.
func TestADiscussionWithNothingSaidLeavesTheDecisionOpen(t *testing.T) {
	id, qid, _, st, c := discussed(t)
	typed(t, id, st.prompts[0], "Here is the decision.")
	st.mu.Lock()
	st.alive = false
	st.mu.Unlock()
	st.h.tick(time.Now())
	if q := questionByID(t, qid); !q.Open() || q.Discussing() {
		t.Errorf("the decision: %+v", q)
	}
	if n := noteRows(t, id); len(n) != 0 {
		t.Errorf("it was woken over nothing: %+v", n)
	}
	if code, b := c.req(http.MethodPost, "/v1/questions/"+decisionLabel(qid)+"/answer", serveToken, `{"option": 0}`); code != http.StatusOK {
		t.Errorf("answering it after: %d %s", code, b)
	}
}

func TestAPermissionPromptIsNotDiscussed(t *testing.T) {
	id, _, st := streamStarted(t)
	_, c := serveHub(t, newLiveSource(newDeskRunner(io.Discard)))
	var qid int64
	if err := withBareStore(func(s *store.Store) (err error) {
		qid, _, err = s.AddPermissionQuestion(id, "Allow Bash: ls?", []string{optAllowOnce, optDeny})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if code, b := c.req(http.MethodPost, "/v1/questions/"+decisionLabel(qid)+"/discuss", serveToken, "{}"); code != http.StatusConflict || len(st.opened) != 0 {
		t.Errorf("discuss: %d %s, panes %q", code, b, st.opened)
	}
}
