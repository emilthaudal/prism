//go:build realclaude

package tracks

// The stream runner spike's acceptance check, against a real claude (docs/stream-json-runner.md):
//
//	go test -tags realclaude -run TestStreamRunner -v -timeout 15m ./internal/tracks
//
// STREAM_SPIKE_MODEL picks the model (sonnet by default); STREAM_SPIKE_LOG keeps the raw
// stream-json transcript at that path.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emilthaudal/prism/internal/store"
	"github.com/emilthaudal/prism/internal/streamrun"
)

func TestStreamRunnerAgainstRealClaude(t *testing.T) {
	claude, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("no claude on PATH")
	}
	model := os.Getenv("STREAM_SPIKE_MODEL")
	if model == "" {
		model = "sonnet"
	}
	// The test home replaces HOME; claude needs Emil's own to be logged in.
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=" + me.HomeDir}
	th, _ := startHome(t)
	fastPermission(t, "5m")
	work := filepath.Join(th, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	logPath := os.Getenv("STREAM_SPIKE_LOG")
	if logPath == "" {
		logPath = filepath.Join(t.TempDir(), "stream.jsonl")
	}
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()
	start := time.Now()
	logw := &stampWriter{w: logFile, start: start}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// What Prism sees: the session's row, read from tracks.db, every 50ms.
	var rowsMu sync.Mutex
	var statuses []string
	session := func() store.Session {
		var list []store.Session
		_ = withBareStore(func(st *store.Store) (err error) { list, err = st.DeskSessions(); return err })
		for _, s := range list {
			if s.Track == "solo" && s.Host != "stopped" {
				return s
			}
		}
		return store.Session{}
	}
	go func() {
		last := ""
		for ctx.Err() == nil {
			if s := session(); s.ID != "" && s.Status != last {
				last = s.Status
				line := fmt.Sprintf("%5.1fs %s %s", time.Since(start).Seconds(), s.Status, oneLine(s.WaitingFor))
				rowsMu.Lock()
				statuses = append(statuses, line)
				rowsMu.Unlock()
				t.Log("row:", line)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	waitStatus := func(want string, d time.Duration) store.Session {
		t.Helper()
		end := time.Now().Add(d)
		for time.Now().Before(end) {
			if s := session(); s.Status == want {
				return s
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("the session never became %s", want)
		return store.Session{}
	}
	// Emil, in Prism: answers each open question of the session as data.
	answered := map[int64]bool{}
	answerOpen := func(id string, pick func(store.Question) int) {
		var qs []store.Question
		_ = withBareStore(func(st *store.Store) (err error) { qs, err = st.DeskQuestions(start); return err })
		for _, q := range qs {
			if q.SessionID != id || !q.Open() || answered[q.ID] {
				continue
			}
			answered[q.ID] = true
			n := pick(q)
			t.Logf("decision queue: D%d %q options %v -> %d", q.ID, q.Question, labels(q), n)
			fmt.Fprintf(logw, "### Emil answers D%d %q with option %d\n", q.ID, q.Question, n)
			if err := withBareStore(func(st *store.Store) error { _, err := st.Decide(q.ID, n, "", "emil"); return err }); err != nil {
				t.Fatal(err)
			}
		}
	}

	var sess *streamrun.Session
	waitBash := func() {
		t.Helper()
		for end := time.Now().Add(2 * time.Minute); session().Activity != "Bash"; time.Sleep(100 * time.Millisecond) {
			if time.Now().After(end) || sess.Status() == streamrun.Error {
				t.Fatalf("the session never ran Bash: %+v", session())
			}
		}
	}
	args := []string{"--permission-mode", "default", "--allowedTools", "Bash"}
	sess, _, err = startStreamSession(ctx, streamStart{Track: "solo", Dir: work, Parent: deskClaude, Model: model, Claude: claude, Args: args, Env: env, Log: logw,
		Prompt: "Do these steps in order. 1) Run `sleep 12 && echo done` with the Bash tool. 2) Write the word hello into note.txt with the Write tool. " +
			"3) Use the AskUserQuestion tool to ask me which colour I prefer, red or blue. 4) Reply in one short line with the command's output and my colour."})
	if err != nil {
		t.Fatal(err)
	}
	id := sess.ID()

	// 1. A message mid-turn: sent while the Bash command sleeps.
	waitBash()
	time.Sleep(2 * time.Second)
	fmt.Fprintf(logw, "### mid-turn: sending a message while Bash runs\n")
	if err := sess.Send("Also: include the word PINEAPPLE in your final reply."); err != nil {
		t.Fatal(err)
	}
	// 2. The Write permission and the AskUserQuestion reach the decision queue.
	deadline := time.Now().Add(5 * time.Minute)
	for sess.Status() != streamrun.Done && sess.Status() != streamrun.Error && time.Now().Before(deadline) {
		answerOpen(id, func(q store.Question) int {
			for i, o := range q.Options {
				if o.Label == optAllowOnce || o.Label == "Blue" || strings.EqualFold(o.Label, "blue") {
					return i + 1
				}
			}
			return 1
		})
		time.Sleep(200 * time.Millisecond)
	}
	s := waitStatus("done", 30*time.Second)
	t.Logf("first turn's answer: %q", s.LastAnswer)
	if !strings.Contains(s.LastAnswer, "PINEAPPLE") {
		t.Errorf("the mid-turn message did not land in the turn: %q", s.LastAnswer)
	}
	if !strings.Contains(strings.ToLower(s.LastAnswer), "blue") {
		t.Errorf("the AskUserQuestion answer did not reach the session: %q", s.LastAnswer)
	}
	if b, _ := os.ReadFile(filepath.Join(work, "note.txt")); strings.TrimSpace(string(b)) != "hello" {
		t.Errorf("note.txt: %q", b)
	}
	if n := len(answered); n < 2 {
		t.Errorf("%d questions reached the decision queue, want the Write permission and the colour", n)
	}

	// 4. prism server restarts: the process is killed, and a new runner resumes the recorded id.
	fmt.Fprintf(logw, "### restart: killing the process, resuming %s\n", id)
	_ = sess.Stop()
	recorded := session().ID // read back from tracks.db, as a restarted server would
	if recorded != id {
		t.Fatalf("recorded session %q, want %q", recorded, id)
	}
	sess, _, err = startStreamSession(ctx, streamStart{Track: "solo", Dir: work, Model: model, Claude: claude, Args: args, Env: env, Log: logw, Resume: recorded})
	if err != nil {
		t.Fatal(err)
	}
	waitStatus("idle", 10*time.Second)
	if err := sess.Send("Which word did I ask you to include in your last reply? Answer with only that word."); err != nil {
		t.Fatal(err)
	}
	s = waitStatus("done", 2*time.Minute)
	t.Logf("after the restart: %q", s.LastAnswer)
	if !strings.Contains(s.LastAnswer, "PINEAPPLE") {
		t.Errorf("the resumed session lost its conversation: %q", s.LastAnswer)
	}

	// 3. A process that dies mid-turn is an error.
	if err := sess.Send("Run `sleep 60` with the Bash tool."); err != nil {
		t.Fatal(err)
	}
	waitBash()
	fmt.Fprintf(logw, "### killing the process mid-turn\n")
	_ = sess.Stop()
	waitStatus("error", 10*time.Second)

	cancel()
	time.Sleep(100 * time.Millisecond)
	rowsMu.Lock()
	t.Logf("row statuses:\n%s", strings.Join(statuses, "\n"))
	rowsMu.Unlock()
}

// The runner as prism server hosts it, against a real claude: a note is delivered on its echo, a
// restart marks the cut turn interrupted and resumes the session idle, and Open in Rex stops the
// process so another claude can resume the same transcript. That claude runs headless
// (claude -p --resume), standing in for the Rex pane.
func TestStreamRunnerHostAgainstRealClaude(t *testing.T) {
	claude, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("no claude on PATH")
	}
	model := os.Getenv("STREAM_SPIKE_MODEL")
	if model == "" {
		model = "sonnet"
	}
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	th, bin := startHome(t)
	asDeskInClaude(t, bin)
	old := streamVerify
	streamVerify = func(string, string, string, bool) (string, bool) { return "", false }
	t.Cleanup(func() { streamVerify = old })
	start := time.Now()
	host := func() *streamHost {
		h := newStreamHost(t.Logf, func(l string) { t.Log("desk told:", l) })
		h.claude, h.env = claude, []string{"HOME=" + me.HomeDir}
		h.args = []string{"--permission-mode", "default", "--allowedTools", "Bash"}
		h.openPane = func(string, string, string, string) (string, error) { return "", errors.New("no Rex in this test") }
		streams = h
		return h
	}
	h := host()
	t.Cleanup(func() { streams.shutdown(); streams = nil })
	row := func(id string) store.Session { s, _ := deskSessionRow(t, id); return s }
	waitRow := func(id, what string, ok func(store.Session) bool, d time.Duration) store.Session {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if s := row(id); ok(s) {
				return s
			}
		}
		t.Fatalf("%s never happened: %+v", what, row(id))
		return store.Session{}
	}
	status := func(want string) func(store.Session) bool {
		return func(s store.Session) bool { return s.Status == want }
	}
	at := func() string { return fmt.Sprintf("%5.1fs", time.Since(start).Seconds()) }

	if out, code := do("start", "Run `sleep 15 && echo done` with the Bash tool, then reply in one short line with its output. More steps follow: keep the track open.",
		"--dir", th, "--name", "fruit", "--model", model); code != 0 {
		t.Fatalf("start: %d %q", code, out)
	}
	recs := streamRecords()
	if len(recs) != 1 {
		t.Fatalf("stream records: %+v", recs)
	}
	id := recs[0].ID
	waitRow(id, "the Bash call", func(s store.Session) bool { return s.Activity == "Bash" }, 2*time.Minute)

	// 1. A note sent mid-turn is delivered when claude echoes it, not when it is written.
	if out, code := seenDo("send", "fruit", "Also: include the word PINEAPPLE in your final reply."); code != 0 {
		t.Fatal(out)
	}
	if n := noteRows(t, id); len(n) != 1 || n[0].Delivered {
		t.Fatalf("the note right after the send: %+v", n)
	}
	t.Logf("%s note sent, not yet delivered", at())
	for end := time.Now().Add(2 * time.Minute); ; time.Sleep(100 * time.Millisecond) {
		if n := noteRows(t, id); n[0].Delivered {
			t.Logf("%s note delivered on its echo", at())
			break
		}
		if time.Now().After(end) {
			t.Fatal("the note was never echoed")
		}
	}
	s := waitRow(id, "the turn's end", status("done"), 3*time.Minute)
	t.Logf("%s first answer: %q", at(), s.LastAnswer)
	if !strings.Contains(s.LastAnswer, "PINEAPPLE") {
		t.Errorf("the note did not reach the turn: %q", s.LastAnswer)
	}

	// 2. prism server stops mid-turn; the next start marks the turn interrupted and resumes idle.
	if out, code := seenDo("send", "fruit", "Run `sleep 60` with the Bash tool."); code != 0 {
		t.Fatal(out)
	}
	waitRow(id, "the second Bash call", func(s store.Session) bool { return s.Activity == "Bash" }, 2*time.Minute)
	t.Logf("%s stopping the host mid-turn", at())
	h.shutdown()
	if s := row(id); s.Status != "working" {
		t.Errorf("the stop wrote the row: %+v", s)
	}
	h = host()
	h.resumeAll()
	waitRow(id, "the idle resume", status("idle"), 30*time.Second)
	told, err := pollDesk(map[string]deskSeen{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(told, func(l string) bool { return strings.HasSuffix(l, ": "+interruptedWhy) }) {
		t.Errorf("the desk was not told the turn was interrupted: %q", told)
	}
	t.Logf("%s resumed idle; the desk was told: %q", at(), told)
	if out, code := seenDo("send", "fruit", "Which word did I ask you to include earlier? Answer with only that word."); code != 0 {
		t.Fatal(out)
	}
	s = waitRow(id, "the resumed turn", status("done"), 2*time.Minute)
	t.Logf("%s resumed answer: %q", at(), s.LastAnswer)
	if !strings.Contains(s.LastAnswer, "PINEAPPLE") {
		t.Errorf("the resumed session lost its conversation: %q", s.LastAnswer)
	}

	// 3. A background command's end starts a turn of Claude Code's own: it is tracked, verified and reported.
	if out, code := seenDo("send", "fruit", "Run `sleep 6 && echo bgdone` with the Bash tool with run_in_background set to true. Then reply only STARTED and end your turn; don't wait for it."); code != 0 {
		t.Fatal(out)
	}
	s = waitRow(id, "the STARTED turn", func(s store.Session) bool { return s.Status == "done" && strings.Contains(s.LastAnswer, "STARTED") }, 2*time.Minute)
	t.Logf("%s turn ended with the command in the background: %q", at(), s.LastAnswer)
	s = waitRow(id, "the turn Claude Code started itself", func(s store.Session) bool {
		return s.Status == "done" && strings.Contains(s.LastAnswer, "bgdone")
	}, 2*time.Minute)
	t.Logf("%s its own turn, recorded: %q", at(), s.LastAnswer)

	// 4. Open in Rex stops the process; claude --resume continues the same transcript.
	cmd, err := h.openInRex(id)
	if err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	still := h.procs[id] != nil
	h.mu.Unlock()
	if still || row(id).Owner != "emil" || !strings.HasSuffix(cmd, "claude --resume "+id) {
		t.Fatalf("after Open in Rex: process %v, row %+v, command %q", still, row(id), cmd)
	}
	t.Logf("%s open in Rex: %s", at(), cmd)
	pane := exec.Command(claude, "-p", "--resume", id, "--model", model, "Which fruit word did I ask you to include? Answer with only that word.")
	pane.Dir, pane.Env = th, append(streamEnv(), "HOME="+me.HomeDir)
	got, err := pane.CombinedOutput()
	t.Logf("%s claude -p --resume: %q", at(), strings.TrimSpace(string(got)))
	if err != nil || !strings.Contains(string(got), "PINEAPPLE") {
		t.Errorf("claude --resume did not continue the transcript: %v %q", err, got)
	}
	if err := h.handBack(id); err != nil {
		t.Fatal(err)
	}
	waitRow(id, "the hand back", func(s store.Session) bool { return s.Owner == "desk" && s.Status == "idle" }, 30*time.Second)
	if rec, _ := readStream(id); rec.Rex != "" {
		t.Errorf("the record still says Rex: %+v", rec)
	}
	t.Logf("%s handed back, idle on the stream runner", at())
}

func labels(q store.Question) []string {
	var out []string
	for _, o := range q.Options {
		out = append(out, o.Label)
	}
	return out
}

// stampWriter prefixes each line with the seconds since start.
type stampWriter struct {
	mu    sync.Mutex
	w     *os.File
	start time.Time
}

func (s *stampWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fmt.Fprintf(s.w, "[%6.1f] %s", time.Since(s.start).Seconds(), p)
	return len(p), nil
}
