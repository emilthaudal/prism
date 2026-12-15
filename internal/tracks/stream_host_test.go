package tracks

import (
	"bufio"
	"database/sql"

	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emilthaudal/prism/internal/store"
	"github.com/emilthaudal/prism/internal/streamrun"
)

// The test binary stands in for claude -p in stream-json mode when fakeStreamEnv is set: it
// echoes each message (after fakeStreamDelayEnv) and answers it with a result, except a message
// with HANG, whose turn never ends. A message with BG starts a background task that ends a second
// after the result, and Claude Code's own turn on it then answers "bg finished". It logs its starts, messages and exit to fakeStreamLogEnv.
const (
	fakeStreamEnv      = "TRACKS_FAKE_STREAM"
	fakeStreamLogEnv   = "TRACKS_FAKE_STREAM_LOG"
	fakeStreamDelayEnv = "TRACKS_FAKE_STREAM_DELAY"
	// fakeStreamNotesEnv names a file each message after the start prompt is appended to, with
	// an <end> line, as tests of what reached a session read it.
	fakeStreamNotesEnv = "TRACKS_FAKE_STREAM_NOTES"
	// fakeStreamSilentEnv set to 1 echoes every message and ends no turn: the session's state is
	// what the test's hooks make it, as for a session in a real claude.
	fakeStreamSilentEnv = "TRACKS_FAKE_STREAM_SILENT"
)

func fakeSessionClaude() {
	args := os.Args[1:]
	id, how := "", ""
	for i, a := range args {
		if (a == "--session-id" || a == "--resume") && i+1 < len(args) {
			id, how = args[i+1], strings.TrimPrefix(a, "--")
		}
	}
	logf := func(format string, a ...any) {
		f, err := os.OpenFile(os.Getenv(fakeStreamLogEnv), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err == nil {
			fmt.Fprintf(f, format+"\n", a...)
			f.Close()
		}
	}
	logf("start %s %s", how, id)
	out := json.NewEncoder(os.Stdout)
	_ = out.Encode(map[string]any{"type": "system", "subtype": "init", "session_id": id})
	delay, _ := time.ParseDuration(os.Getenv(fakeStreamDelayEnv))
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		var m struct {
			Type    string `json:"type"`
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil || m.Type != "user" {
			continue
		}
		text := m.Message.Content
		logf("in %s", strconv.Quote(text))
		if p := os.Getenv(fakeStreamNotesEnv); p != "" && !strings.HasPrefix(text, "/track ") {
			if f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
				fmt.Fprintf(f, "%s\n<end>\n", text)
				f.Close()
			}
		}
		time.Sleep(delay)
		_ = out.Encode(map[string]any{"type": "user", "isReplay": true, "session_id": id, "message": map[string]any{"role": "user", "content": text}})
		if strings.Contains(text, "HANG") || os.Getenv(fakeStreamSilentEnv) == "1" {
			continue
		}
		bg := strings.Contains(text, "BG")
		if bg {
			_ = out.Encode(map[string]any{"type": "system", "subtype": "task_started", "task_id": "t1", "task_type": "local_agent", "description": "inventory", "session_id": id})
		}
		_ = out.Encode(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": "echo: " + text, "session_id": id})
		if bg {
			time.Sleep(time.Second)
			_ = out.Encode(map[string]any{"type": "system", "subtype": "task_notification", "task_id": "t1", "status": "completed", "session_id": id})
			_ = out.Encode(map[string]any{"type": "assistant", "session_id": id, "message": map[string]any{"content": []map[string]any{{"type": "text", "text": "bg finished"}}}})
			_ = out.Encode(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": "bg finished", "session_id": id})
		}
	}
	logf("exit %s", id)
}

// streamTest is a prism server's stream host running the fake claude, with Rex stubbed.
type streamTest struct {
	h        *streamHost
	log      string
	mu       sync.Mutex
	notified []string
	opened   []string
	prompts  []string // what each pane's claude started from
	alive    bool
}

func newStreamTest(t *testing.T, log string) *streamTest {
	t.Helper()
	return newStreamTestDelay(t, log, "200ms")
}

// trackRunner is the stream runner of a prism server for tests of what the desk starts: the fake
// claude echoes at once and ends no turn of its own, and its sessions are numbered as fullID("aaaaaaa1"), fullID("aaaaaaa2")…
// What its sessions take in after their start prompt goes to claude.notes in bin (delivered).
func trackRunner(t *testing.T, bin string) *streamTest {
	t.Helper()
	n := 0
	old := newStreamID
	newStreamID = func() string { n++; return fullID("aaaaaaa" + strconv.Itoa(n)) }
	t.Cleanup(func() { newStreamID = old })
	// Its turns end without tracks verify, which a test runs itself where it matters.
	oldVerify := streamVerify
	streamVerify = func(string, string, string, bool) (string, bool) { return "", false }
	t.Cleanup(func() { streamVerify = oldVerify })
	st := newStreamTestDelay(t, filepath.Join(t.TempDir(), "claude.log"), "0s")
	st.h.env = append(st.h.env, fakeStreamNotesEnv+"="+filepath.Join(bin, "claude.notes"), fakeStreamSilentEnv+"=1")
	return st
}

// delivered is what the sessions of trackRunner took in, once every row written to them is echoed.
func delivered(t *testing.T, bin string) string {
	t.Helper()
	settleStreams()
	b, _ := os.ReadFile(filepath.Join(bin, "claude.notes"))
	return string(b)
}

// settleStreams waits, up to 3s, until every row the stream runner wrote is echoed.
func settleStreams() {
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if streams == nil || !streams.writing() {
			return
		}
	}
}

// streamRuns is whether the stream runner has a process for session id.
func streamRuns(id string) bool {
	if streams == nil {
		return false
	}
	streams.mu.Lock()
	defer streams.mu.Unlock()
	return streams.procs[id] != nil
}

func newStreamTestDelay(t *testing.T, log, delay string) *streamTest {
	t.Helper()
	st := &streamTest{log: log, alive: true}
	h := newStreamHost(func(string, ...any) {}, func(l string) { st.mu.Lock(); st.notified = append(st.notified, l); st.mu.Unlock() })
	h.claude = os.Args[0]
	h.env = []string{fakeStreamEnv + "=1", fakeStreamLogEnv + "=" + log, fakeStreamDelayEnv + "=" + delay}
	h.openPane = func(label, dir, id, prompt string) (string, error) {
		st.mu.Lock()
		defer st.mu.Unlock()
		st.opened = append(st.opened, label+"|"+dir+"|"+id)
		st.prompts = append(st.prompts, prompt)
		return "session:rex-1", nil
	}
	h.paneAlive = func(string) (bool, bool) { st.mu.Lock(); defer st.mu.Unlock(); return st.alive, true }
	h.closePane = func(string) error { return nil }
	h.running = func(string) bool { return false }
	h.awaitExit = func(string) error { return nil }
	old := streams
	streams = h
	t.Cleanup(func() { h.shutdown(); streams = old })
	st.h = h
	return st
}

func (st *streamTest) lines(t *testing.T) []string {
	t.Helper()
	b, _ := os.ReadFile(st.log)
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func (st *streamTest) running(id string) bool {
	st.h.mu.Lock()
	defer st.h.mu.Unlock()
	return st.h.procs[id] != nil
}

// streamStarted is the desk's start of track cleanup on the stream runner, its first turn done.
func streamStarted(t *testing.T) (id, th string, st *streamTest) {
	t.Helper()
	th, bin := startHome(t)
	asDeskInClaude(t, bin)
	old := streamVerify
	streamVerify = func(string, string, string, bool) (string, bool) { return "", false }
	t.Cleanup(func() { streamVerify = old })
	st = newStreamTest(t, filepath.Join(t.TempDir(), "claude.log"))
	if out, code := do("start", "clean up", "--dir", th, "--name", "cleanup"); code != 0 || !strings.HasPrefix(out, "started cleanup in the background as ") {
		t.Fatalf("start: %d %q", code, out)
	}
	recs := streamRecords()
	if len(recs) != 1 {
		t.Fatalf("stream records: %+v", recs)
	}
	id = recs[0].ID
	eventually(t, "the start's turn to end", func() bool { s, _ := deskSessionRow(t, id); return s.Status == "done" })
	return id, th, st
}

// New desk starts run on the stream runner prism server hosts.
func TestADeskStartRunsOnTheStreamRunnerByDefault(t *testing.T) {
	id, _, st := streamStarted(t)
	s, _ := deskSessionRow(t, id)
	if s.Owner != "desk" || s.ParentID != deskClaude || s.Track != "cleanup" || s.LastAnswer != "echo: /track cleanup" {
		t.Errorf("the row: %+v", s)
	}
	if l := st.lines(t); len(l) < 2 || l[0] != "start session-id "+id || l[1] != `in "/track cleanup"` {
		t.Errorf("claude saw:\n%s", strings.Join(l, "\n"))
	}
	// claude agents never lists it: tracks sessions must not take it for gone.
	if out, code := do("sessions", "--json"); code != 0 {
		t.Fatal(out)
	}
	if s, _ := deskSessionRow(t, id); s.Host == "stopped" {
		t.Errorf("tracks sessions marked the stream session stopped: %+v", s)
	}
}

// noteRows are the notes sent to session after its start prompt, read while the runner writes.
func noteRows(t *testing.T, session string) []noteRow {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+dbPath()+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT from_kind, text, held, delivered_at IS NOT NULL FROM messages
		WHERE session_id = ? AND kind IN ('note', 'answer') AND text NOT LIKE '/track %' ORDER BY id`, session)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []noteRow
	for rows.Next() {
		var n noteRow
		if err := rows.Scan(&n.From, &n.Text, &n.Held, &n.Delivered); err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	return out
}

// A note goes to a stream session at once, also while it waits on a prompt, and counts as
// delivered only once the session echoes it back.
func TestANoteToAStreamSessionIsDeliveredOnItsEcho(t *testing.T) {
	id, _, st := streamStarted(t)
	if err := withBareStore(func(s *store.Store) error {
		return s.SessionHook(store.SessionEvent{ID: id, Event: store.SessionBlocked, WaitingFor: "Allow Bash: ls?", Background: true})
	}); err != nil {
		t.Fatal(err)
	}
	if out, code := seenDo("send", "cleanup", "check the logs"); code != 0 || !strings.Contains(out, "sent to cleanup") {
		t.Fatalf("send: %d %q", code, out)
	}
	n := noteRows(t, id)
	if len(n) != 1 || n[0].Held || n[0].Delivered {
		t.Fatalf("right after the write the note is %+v, want sent and not delivered", n)
	}
	eventually(t, "the echo to stamp the note delivered", func() bool { n := noteRows(t, id); return len(n) == 1 && n[0].Delivered })
	if !slices.ContainsFunc(st.lines(t), func(l string) bool { return strings.HasPrefix(l, "in ") && strings.Contains(l, "check the logs") }) {
		t.Errorf("claude never got the note:\n%s", strings.Join(st.lines(t), "\n"))
	}
}

// A restart cuts off the turn in progress: the session comes back idle on its own id, marked and
// reported interrupted, and nothing is sent to it again.
func TestARestartMarksTheCutTurnInterruptedAndResumesIdle(t *testing.T) {
	id, _, st := streamStarted(t)
	if out, code := seenDo("send", "cleanup", "HANG on this"); code != 0 {
		t.Fatal(out)
	}
	eventually(t, "the turn to run", func() bool { s, _ := deskSessionRow(t, id); return s.Status == "working" })
	eventually(t, "the session to take the row in", func() bool { n := noteRows(t, id); return len(n) == 1 && n[0].Delivered })
	if st.h.between() {
		t.Error("a restart would not wait for the stream session's turn")
	}
	st.h.shutdown()
	if s, _ := deskSessionRow(t, id); s.Status != "working" {
		t.Errorf("the stop wrote the row itself: %+v", s)
	}
	before := len(st.lines(t))

	next := newStreamTest(t, st.log)
	next.h.resumeAll()
	eventually(t, "the session to be resumed idle", func() bool { s, _ := deskSessionRow(t, id); return s.Status == "idle" && next.running(id) })
	time.Sleep(300 * time.Millisecond)
	after := st.lines(t)[before:]
	if len(after) != 1 || after[0] != "start resume "+id {
		t.Errorf("after the restart claude saw:\n%s", strings.Join(after, "\n"))
	}
	lines, err := pollDesk(map[string]deskSeen{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(lines, func(l string) bool {
		return strings.HasPrefix(l, "cleanup ") && strings.HasSuffix(l, ": "+interruptedWhy)
	}) {
		t.Errorf("the desk was not told: %q", lines)
	}
	var r deskRunner
	if got := r.resumeDead(); len(got) != 0 {
		t.Errorf("the interrupted session was resumed with a prompt: %q", got)
	}
}

// An idle process closes after streamIdle, and the next note resumes the session.
func TestAnIdleStreamSessionClosesAndTheNextNoteResumesIt(t *testing.T) {
	id, _, st := streamStarted(t)
	old := streamIdle
	streamIdle = 10 * time.Millisecond
	t.Cleanup(func() { streamIdle = old })
	time.Sleep(20 * time.Millisecond)
	st.h.tick(time.Now())
	eventually(t, "the idle process to close", func() bool { return !st.running(id) })
	if l := st.lines(t); l[len(l)-1] != "exit "+id {
		t.Errorf("claude did not exit: %q", l)
	}
	if out, code := seenDo("send", "cleanup", "next step"); code != 0 {
		t.Fatal(out)
	}
	eventually(t, "the note to be delivered", func() bool { n := noteRows(t, id); return len(n) == 1 && n[0].Delivered })
	l := st.lines(t)
	if i := slices.Index(l, "start resume "+id); i < 0 || !slices.ContainsFunc(l[i:], func(x string) bool { return strings.Contains(x, "next step") }) {
		t.Errorf("the note did not resume the session:\n%s", strings.Join(l, "\n"))
	}
}

// tracks verify runs when a turn ends: a failure sends the session back once with its reason, and
// the turn after it is recorded.
func TestVerifyRunsAfterEachResultOfAStreamSession(t *testing.T) {
	th, bin := startHome(t)
	asDeskInClaude(t, bin)
	old := streamVerify
	var calls []bool
	streamVerify = func(track, _, _ string, again bool) (string, bool) {
		calls = append(calls, again)
		return "Verification failed: fix the test", !again
	}
	t.Cleanup(func() { streamVerify = old })
	st := newStreamTest(t, filepath.Join(t.TempDir(), "claude.log"))
	if out, code := do("start", "clean up", "--dir", th, "--name", "cleanup"); code != 0 {
		t.Fatal(out)
	}
	id := streamRecords()[0].ID
	eventually(t, "the turn after verify's reason to end", func() bool { s, _ := deskSessionRow(t, id); return s.Status == "done" })
	if s, _ := deskSessionRow(t, id); s.LastAnswer != "echo: Verification failed: fix the test" {
		t.Errorf("the recorded answer: %q", s.LastAnswer)
	}
	if !slices.Equal(calls, []bool{false, true}) {
		t.Errorf("verify ran %v", calls)
	}
	if !slices.Contains(st.lines(t), `in "Verification failed: fix the test"`) {
		t.Errorf("the session never got verify's reason:\n%s", strings.Join(st.lines(t), "\n"))
	}
}

// Open in Rex stops the process, makes the session Emil's, withdraws its prompts and opens
// claude --resume in Rex; when that pane ends, or Emil hands it back, it works for the desk again.
func TestOpenInRexAndHandBack(t *testing.T) {
	id, th, st := streamStarted(t)
	_, c := serveHub(t, newLiveSource(newDeskRunner(io.Discard)))
	if err := writeServeInfo(serveInfo{URL: c.url, Token: serveToken, PID: os.Getpid(), Version: serveVersion}); err != nil {
		t.Fatal(err)
	}
	var qid int64
	if err := withBareStore(func(s *store.Store) (err error) {
		qid, _, err = s.AddPermissionQuestion(id, "Allow Bash: ls?", []string{optAllowOnce, optDeny})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	asEmil := func() { t.Setenv("CLAUDE_CODE_SESSION_ID", ""); t.Setenv(deskTokenEnv, "") }
	asEmil()
	if out, code := do("rex", "cleanup"); code != 0 || !strings.Contains(out, "opened cleanup in Rex") {
		t.Fatalf("rex: %d %q", code, out)
	}
	if st.running(id) {
		t.Error("the stream process still runs")
	}
	if l := st.lines(t); l[len(l)-1] != "exit "+id {
		t.Errorf("claude did not exit before the pane opened: %q", l)
	}
	if s, _ := deskSessionRow(t, id); s.Owner != "emil" {
		t.Errorf("owner %q", s.Owner)
	}
	if q := questionByID(t, qid); q.Open() {
		t.Errorf("its prompt is still open: %+v", q)
	}
	if want := "cleanup|" + th + "|" + id; !slices.Equal(st.opened, []string{want}) {
		t.Errorf("Rex opened %q, want %q", st.opened, want)
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", deskClaude)
	if out, code := seenDo("send", "cleanup", "go on"); code == 0 || !strings.Contains(out, "Emil's") {
		t.Errorf("the desk's note went to Emil's session: %d %q", code, out)
	}

	// The pane's claude ends: the watch hands it back.
	st.mu.Lock()
	st.alive = false
	st.mu.Unlock()
	st.h.tick(time.Now())
	if s, _ := deskSessionRow(t, id); s.Owner != "desk" || !st.running(id) {
		t.Errorf("not handed back: %+v, running %v", s, st.running(id))
	}
	if !slices.ContainsFunc(st.notified, func(l string) bool { return strings.Contains(l, "cleanup is yours again") }) {
		t.Errorf("the desk was not told: %q", st.notified)
	}
	eventually(t, "claude --resume on the stream runner", func() bool { l := st.lines(t); return l[len(l)-1] == "start resume "+id })

	// Emil presses Hand back.
	st.mu.Lock()
	st.alive = true
	st.mu.Unlock()
	asEmil()
	if out, code := do("rex", "cleanup"); code != 0 {
		t.Fatal(out)
	}
	if code, b := c.req(http.MethodPost, "/v1/sessions/"+id+"/handback", serveToken, "{}"); code != http.StatusOK {
		t.Fatalf("handback: %d %s", code, b)
	}
	if s, _ := deskSessionRow(t, id); s.Owner != "desk" || !st.running(id) {
		t.Errorf("Hand back left %+v, running %v", s, st.running(id))
	}
	if r, _ := readStream(id); r.Rex != "" {
		t.Errorf("still marked open in Rex: %+v", r)
	}
}

func questionByID(t *testing.T, id int64) store.Question {
	t.Helper()
	var q store.Question
	if err := withBareStore(func(s *store.Store) (err error) { q, err = s.GetQuestion(id); return err }); err != nil {
		t.Fatal(err)
	}
	return q
}

// A turn Claude Code starts itself, when a background task ends, is tracked like any other: it is
// verified and reported, and the session does not count as idle while the task runs.
func TestATurnClaudeStartsItselfIsVerifiedAndReported(t *testing.T) {
	id, _, st := streamStarted(t)
	var mu sync.Mutex
	var verified []string
	streamVerify = func(_, _, answer string, _ bool) (string, bool) {
		mu.Lock()
		defer mu.Unlock()
		verified = append(verified, answer)
		return "", false
	}
	if out, code := seenDo("send", "cleanup", "BG job"); code != 0 {
		t.Fatal(out)
	}
	eventually(t, "the turn's own end", func() bool { s, _ := deskSessionRow(t, id); return s.LastAnswer == "echo: BG job" })
	st.h.mu.Lock()
	p := st.h.procs[id]
	st.h.mu.Unlock()
	if d := p.b.idleFor(time.Now().Add(time.Hour)); d != 0 {
		t.Errorf("idle for %v while its background task runs", d)
	}
	// The subagent holds the session busy, as SubagentStart does for a --bg session, so the watch
	// neither starts a fresh session over it nor counts it idle (as-1865: 440cead3's died), and a
	// restart waits for it.
	if a := streamAgents(t, id); len(a) != 1 || a[0].Status != "working" || a[0].Name != "inventory" {
		t.Errorf("subagents while it runs: %+v", a)
	}
	if !p.b.busy() {
		t.Error("not busy while its subagent runs")
	}
	eventually(t, "the turn Claude Code started", func() bool {
		s, _ := deskSessionRow(t, id)
		return s.Status == "done" && s.LastAnswer == "bg finished"
	})
	eventually(t, "verify on that turn", func() bool { mu.Lock(); defer mu.Unlock(); return slices.Contains(verified, "bg finished") })
	if p.b.idleFor(time.Now().Add(time.Hour)) == 0 {
		t.Error("not idle once the background task and its turn ended")
	}
	if a := streamAgents(t, id); len(a) != 1 || a[0].Status != "done" {
		t.Errorf("subagents once it ended: %+v", a)
	}
}

// Two quick Open in Rex presses open one pane, and two hand backs (Emil's and the tick's) start one
// process.
func TestOpenInRexAndHandBackTwiceAtOnceStartOneOfEach(t *testing.T) {
	id, _, st := streamStarted(t)
	twice := func(f func() error) []error {
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i := range errs {
			wg.Add(1)
			go func() { defer wg.Done(); errs[i] = f() }()
		}
		wg.Wait()
		return errs
	}
	twice(func() error { _, err := st.h.openInRex(id); return err })
	if len(st.opened) != 1 {
		t.Errorf("panes opened: %q", st.opened)
	}
	before := len(st.lines(t))
	errs := twice(func() error { return st.h.handBack(id) })
	if errs[0] != nil && errs[1] != nil || errs[0] == nil && errs[1] == nil {
		t.Errorf("hand backs: %v", errs)
	}
	eventually(t, "the resume", func() bool { return st.running(id) })
	time.Sleep(300 * time.Millisecond)
	var resumes int
	for _, l := range st.lines(t)[before:] {
		if l == "start resume "+id {
			resumes++
		}
	}
	if resumes != 1 {
		t.Errorf("%d processes resumed the session:\n%s", resumes, strings.Join(st.lines(t)[before:], "\n"))
	}
}

// A process a crashed prism server left running is ended before the next start resumes its
// session, and the row it never echoed goes to the resumed session: the cursor never passed it.
func TestARestartAfterACrashEndsTheOrphanAndSendsItsRowAgain(t *testing.T) {
	id, _, st := streamStarted(t)
	st.h.shutdown()
	crashed := newStreamTest(t, st.log)
	crashed.h.env = append(slices.Clone(crashed.h.env), fakeStreamDelayEnv+"=30s")
	if out, code := seenDo("send", "cleanup", "late note"); code != 0 {
		t.Fatal(out)
	}
	eventually(t, "the note to be sent", func() bool { return slices.Contains(st.lines(t), `in "late note"`) })
	crashed.h.mu.Lock()
	orphan := crashed.h.procs[id]
	crashed.h.mu.Unlock()
	orphan.b.mu.Lock()
	orphan.b.notes = nil // the crashed server never releases it
	orphan.b.mu.Unlock()
	if n := noteRows(t, id); len(n) != 1 || n[0].Held || n[0].Delivered {
		t.Fatalf("the note before the restart: %+v", n)
	}

	next := newStreamTest(t, st.log)
	next.h.resumeAll()
	ended := make(chan struct{})
	go func() { _ = orphan.sess.Wait(); close(ended) }()
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("the orphan still runs after the resume")
	}
	eventually(t, "the resumed session to take the row in", func() bool { n := noteRows(t, id); return len(n) == 1 && n[0].Delivered })
	if !next.running(id) {
		t.Error("the session was not resumed")
	}
	if n := countLines(st.lines(t), `in "late note"`); n != 2 {
		t.Errorf("claude got the row %d times, want once from the orphan and once after the restart", n)
	}
}

// An answer the session took in is never sent again: its cursor survives prism server's
// restart, so the resumed session gets nothing it had, and the answer is delivered once.
func TestAnAnswerIsDeliveredExactlyOnceAcrossARestart(t *testing.T) {
	id, _, st := streamStarted(t)
	if out, code := cardIn("where: PR 12 is open\nasks:\nMerge PR 12? Recommend: yes\n", "card", "cleanup"); code != 0 {
		t.Fatalf("card: %d %s", code, out)
	}
	asEmil(t)
	if out, code := do("decide", "D1", "1"); code != 0 {
		t.Fatalf("decide: %d %q", code, out)
	}
	eventually(t, "the answer to be taken in", func() bool { n := noteRows(t, id); return len(n) == 1 && n[0].Delivered })
	var cursor int64
	if err := withBareStore(func(s *store.Store) (err error) { cursor, err = s.Cursor(id); return err }); err != nil {
		t.Fatal(err)
	}
	if q := question(t, 1); q.DeliveredAt.IsZero() {
		t.Fatal("D1 is not stamped delivered")
	}
	eventually(t, "the turn to end", func() bool { return st.h.between() })
	st.h.shutdown()

	next := newStreamTest(t, st.log)
	next.h.resumeAll()
	eventually(t, "the session to be resumed", func() bool { return next.running(id) })
	if err := next.h.pull(id); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if n := countLines(st.lines(t), `in "Emil's answer to your ask 1, \"Merge PR 12?\": Yes.`+planNote("cleanup")+`"`); n != 1 {
		t.Errorf("claude got the answer %d times:\n%s", n, strings.Join(st.lines(t), "\n"))
	}
	var after int64
	if err := withBareStore(func(s *store.Store) (err error) { after, err = s.Cursor(id); return err }); err != nil || after != cursor {
		t.Errorf("cursor %d after the restart, %d before (%v)", after, cursor, err)
	}
}

// A timed-out AskUserQuestion is not lost: its questions go on the card as asks, the session is
// told to end its turn, and Emil's answer reaches it as a row through the cursor.
func TestATimedOutQuestionAnsweredLaterReachesTheSession(t *testing.T) {
	id, _, st := streamStarted(t)
	fastPermission(t, "150ms")
	b := &streamBridge{session: id, track: "cleanup"}
	input := json.RawMessage(`{"questions":[{"question":"Which index?","options":[{"label":"orders","description":"a"},{"label":"products","description":"b"}]}]}`)
	d := b.askUser(streamrun.Request{Tool: "AskUserQuestion", Input: input})
	if d.Allow || !strings.Contains(d.Message, "ask on your card") || strings.Contains(d.Message, "wait for a note") {
		t.Fatalf("decision %+v", d)
	}
	v, err := getView("cleanup")
	if err != nil || !strings.Contains(fmt.Sprint(v.Asks), "Which index? Options: orders / products.") {
		t.Fatalf("no ask on the card: %v %+v", err, v.Asks)
	}
	asEmil(t)
	if out, code := do("decide", "D2", "--text", "orders"); code != 0 {
		t.Fatalf("decide: %d %q", code, out)
	}
	eventually(t, "the answer to be taken in", func() bool { n := noteRows(t, id); return len(n) == 1 && n[0].Delivered })
	if n := countLines(st.lines(t), `in "Emil's answer to your ask 1, \"Question timed out, the session was told to wait: Which index? Options: orders…\": orders`+planNote("cleanup")+`"`); n != 1 {
		t.Errorf("claude got the answer %d times:\n%s", n, strings.Join(st.lines(t), "\n"))
	}
}

func countLines(lines []string, want string) (n int) {
	for _, l := range lines {
		if l == want {
			n++
		}
	}
	return n
}

// A session never runs on API keys or another provider from prism server's environment.
func TestAStreamSessionRunsWithoutAnthropicCredentials(t *testing.T) {
	for _, k := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK"} {
		t.Setenv(k, "x")
	}
	for _, kv := range streamEnv() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "ANTHROPIC_") || slices.Contains(streamCredentials, k) {
			t.Errorf("the session gets %s", k)
		}
	}
}

// A store that can't be read (tracks migrate holds it) closes no session and drops no record.
func TestAnUnreadableStoreClosesNoStreamSession(t *testing.T) {
	id, _, st := streamStarted(t)
	if err := os.Chmod(dbPath(), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dbPath(), 0o644) })
	if streamGone(streamRecord{ID: id}, nil) {
		t.Error("an unreadable store reads as the session gone")
	}
	st.h.tick(time.Now())
	if _, ok := readStream(id); !ok || !st.running(id) {
		t.Errorf("the tick closed the session: record %v, running %v", ok, st.running(id))
	}
}

// streamAgents are session id's subagents as the store has them.
func streamAgents(t *testing.T, id string) []store.Subagent {
	t.Helper()
	var all []store.Subagent
	if err := withBareStore(func(st *store.Store) (err error) { all, err = st.Subagents(); return err }); err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(all, func(a store.Subagent) bool { return a.Session != id })
}
