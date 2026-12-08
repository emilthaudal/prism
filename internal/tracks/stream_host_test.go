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
)

// The test binary stands in for claude -p in stream-json mode when fakeStreamEnv is set: it
// echoes each message (after fakeStreamDelayEnv) and answers it with a result, except a message
// with HANG, whose turn never ends. A message with BG starts a background task that ends a second
// after the result, and Claude Code's own turn on it then answers "bg finished". It logs its starts, messages and exit to fakeStreamLogEnv.
const (
	fakeStreamEnv      = "TRACKS_FAKE_STREAM"
	fakeStreamLogEnv   = "TRACKS_FAKE_STREAM_LOG"
	fakeStreamDelayEnv = "TRACKS_FAKE_STREAM_DELAY"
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
		time.Sleep(delay)
		_ = out.Encode(map[string]any{"type": "user", "isReplay": true, "session_id": id, "message": map[string]any{"role": "user", "content": text}})
		if strings.Contains(text, "HANG") {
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
	alive    bool
}

func newStreamTest(t *testing.T, log string) *streamTest {
	t.Helper()
	st := &streamTest{log: log, alive: true}
	h := newStreamHost(func(string, ...any) {}, func(l string) { st.mu.Lock(); st.notified = append(st.notified, l); st.mu.Unlock() })
	h.claude = os.Args[0]
	h.env = []string{fakeStreamEnv + "=1", fakeStreamLogEnv + "=" + log, fakeStreamDelayEnv + "=200ms"}
	h.openPane = func(label, dir, id string) (string, error) {
		st.mu.Lock()
		defer st.mu.Unlock()
		st.opened = append(st.opened, label+"|"+dir+"|"+id)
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

// New desk starts run on the stream runner prism server hosts; TRACKS_RUNNER=bg keeps claude --bg.
func TestADeskStartRunsOnTheStreamRunnerByDefault(t *testing.T) {
	id, th, st := streamStarted(t)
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

	t.Setenv(runnerEnv, "bg")
	if out, code := do("start", "tidy up", "--dir", th, "--name", "tidy"); code != 0 {
		t.Fatal(out)
	}
	if n := len(streamRecords()); n != 1 {
		t.Errorf("TRACKS_RUNNER=bg started a stream session (%d records)", n)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("PATH")[:strings.Index(os.Getenv("PATH"), ":")], "claude.bgargs")); err != nil {
		t.Errorf("TRACKS_RUNNER=bg did not run claude --bg: %v", err)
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
		WHERE session_id = ? AND kind = 'note' AND text NOT LIKE '/track %' ORDER BY id`, session)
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
	if out, code := do("send", "cleanup", "check the logs"); code != 0 || !strings.Contains(out, "delivered to cleanup") {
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
	if out, code := do("send", "cleanup", "HANG on this"); code != 0 {
		t.Fatal(out)
	}
	eventually(t, "the turn to run", func() bool { s, _ := deskSessionRow(t, id); return s.Status == "working" })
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
	if out, code := do("send", "cleanup", "next step"); code != 0 {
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
	if out, code := do("send", "cleanup", "go on"); code == 0 || !strings.Contains(out, "Emil's") {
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
	if out, code := do("send", "cleanup", "BG job"); code != 0 {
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
// session, and the note it never echoed is held again.
func TestARestartAfterACrashEndsTheOrphanAndHoldsItsNoteAgain(t *testing.T) {
	id, _, st := streamStarted(t)
	st.h.shutdown()
	crashed := newStreamTest(t, st.log)
	crashed.h.env = append(slices.Clone(crashed.h.env), fakeStreamDelayEnv+"=30s")
	if out, code := do("send", "cleanup", "late note"); code != 0 {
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
	if n := noteRows(t, id); len(n) != 1 || !n[0].Held {
		t.Errorf("the note after the restart: %+v", n)
	}
	if !next.running(id) {
		t.Error("the session was not resumed")
	}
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
