package tracks

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/creack/pty"

	"github.com/emilthaudal/prism/internal/store"
)

// typeWait is how long typing into a session waits for claude attach to draw its prompt.
var typeWait = 20 * time.Second

// typeSettle is how long the attached screen gets after its prompt is drawn before the text
// goes in, and how long the text has to land before Enter and before the detach.
var typeSettle = 800 * time.Millisecond

// promptMark is what claude attach draws in the prompt box once it takes input.
const promptMark = "❯"

// dialogMarks are what a permission prompt or a question draws: Enter there would pick an
// option, so a session showing one is not typed into.
var dialogMarks = []string{"Do you want to proceed", "Would you like to proceed", "Do you trust", "Esc to cancel", "Enter to select", "Enter to confirm"}

// errDialog is a session that shows a prompt or question, which typed text would answer.
var errDialog = errors.New("it shows a prompt or question, which typing would answer")

// runningAgent is the background session id as claude agents lists it, ok only while its
// process runs: a stopped session is listed with no pid.
func runningAgent(id string) (a claudeAgent, ok bool) {
	list, err := claudeAgents()
	if err != nil {
		return a, false
	}
	i := slices.IndexFunc(list, func(a claudeAgent) bool { return a.SessionID == id && a.PID != 0 })
	if i < 0 {
		return a, false
	}
	return list[i], true
}

// typeIntoBg gives text to the running background session s the way Emil does in a terminal:
// claude attach under a pseudo-terminal, the text pasted into the prompt box and Enter. A
// session mid-turn queues it for when its turn allows, as typed input; its process and its
// subagents run on. The paste is bracketed, so a note's line breaks stay in one message.
func typeIntoBg(s store.Session, text string) error {
	ctx, cancel := context.WithTimeout(context.Background(), typeWait+5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "claude", "attach", shortID(s.ID))
	if s.Cwd != "" {
		cmd.Dir = s.Cwd
	}
	cmd.Env = append(withoutDeskEnv(), "TERM=xterm-256color")
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 50, Cols: 200})
	if err != nil {
		return fmt.Errorf("claude attach: %w", err)
	}
	defer func() {
		tty.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	scr := &screen{}
	go func() { _, _ = io.Copy(scr, tty) }()
	if err := scr.await(typeWait, func(b []byte) bool { return bytes.Contains(b, []byte(promptMark)) }); err != nil {
		return fmt.Errorf("claude attach drew no prompt: %s", oneLine(scr.tail()))
	}
	// A busy session's spinner never stops drawing, so the screen gets a fixed moment to settle.
	time.Sleep(typeSettle)
	if scr.has(dialogMarks) {
		return errDialog
	}
	if _, err := tty.Write([]byte("\x1b[200~" + text + "\x1b[201~")); err != nil {
		return err
	}
	time.Sleep(typeSettle)
	if scr.has(dialogMarks) {
		return errDialog
	}
	if _, err := tty.Write([]byte("\r")); err != nil {
		return err
	}
	time.Sleep(typeSettle)
	return nil
}

// screen collects what claude attach draws.
type screen struct {
	mu  sync.Mutex
	buf []byte
}

func (s *screen) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.buf = append(s.buf, p...)
	return len(p), nil
}

func (s *screen) snapshot() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.buf)
}

// await waits until ok holds for what was drawn, or within errors.
func (s *screen) await(within time.Duration, ok func([]byte) bool) error {
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if ok(s.snapshot()) {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return errors.New("timed out")
}

// has is whether the screen drawn since the last full clear shows any of marks.
func (s *screen) has(marks []string) bool {
	b := s.snapshot()
	if i := bytes.LastIndex(b, []byte("\x1b[2J")); i >= 0 {
		b = b[i:]
	}
	// The screen moves the cursor between words instead of drawing spaces, so marks are
	// compared without spaces.
	plain := squeeze(ansi.Strip(string(b)))
	return slices.ContainsFunc(marks, func(m string) bool { return strings.Contains(plain, squeeze(m)) })
}

// tail is the end of what was drawn, as plain text, for an error.
func (s *screen) tail() string {
	b := s.snapshot()
	plain := []rune(ansi.Strip(string(b)))
	if len(plain) > 200 {
		plain = plain[len(plain)-200:]
	}
	return string(plain)
}

// squeeze is s without whitespace.
func squeeze(s string) string { return strings.Join(strings.Fields(s), "") }
