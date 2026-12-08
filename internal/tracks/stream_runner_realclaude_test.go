//go:build realclaude

package tracks

// The stream runner spike's acceptance check, against a real claude (docs/stream-json-runner.md):
//
//	go test -tags realclaude -run TestStreamRunnerAgainstRealClaude -v -timeout 15m ./internal/tracks
//
// STREAM_SPIKE_MODEL picks the model (sonnet by default); STREAM_SPIKE_LOG keeps the raw
// stream-json transcript at that path.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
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
	sess, err = startStreamSession(ctx, streamStart{Track: "solo", Dir: work, Parent: deskClaude, Model: model, Claude: claude, Args: args, Env: env, Log: logw,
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
	sess, err = startStreamSession(ctx, streamStart{Track: "solo", Dir: work, Model: model, Claude: claude, Args: args, Env: env, Log: logw, Resume: recorded})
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
