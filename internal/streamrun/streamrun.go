// Package streamrun runs one Claude Code session as a long-lived
// `claude -p --input-format stream-json --output-format stream-json` process with stdin kept
// open: a spike (docs/stream-json-runner.md) of running factory sessions without claude --bg.
//
// A message sent with Send goes to stdin at once, also mid-turn: Claude Code folds it into the
// running turn after the next tool result, or starts the next turn with it as soon as the
// running one ends. Permission prompts and AskUserQuestion come back as can_use_tool control
// requests, which Decide answers as data. The session's status comes from the stream alone.
package streamrun

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// Status is what the session is doing, read from the stream.
type Status string

const (
	Idle    Status = "idle"    // started, no message yet
	Working Status = "working" // in a turn
	Blocked Status = "blocked" // in a turn, waiting on a permission or question Decide has not answered
	Done    Status = "done"    // the last turn's result came, with no error
	Error   Status = "error"   // the last turn ended in an error, or the process died mid-turn
)

// Request is a can_use_tool control request: a permission prompt, or a tool that asks the user,
// such as AskUserQuestion (Interactive).
type Request struct {
	ID          string
	Tool        string
	Input       json.RawMessage
	Suggestions json.RawMessage
	Reason      string
	ToolUseID   string
	Interactive bool
}

// Decision answers a Request. An allow with no UpdatedInput runs the tool with its own input.
type Decision struct {
	Allow              bool
	UpdatedInput       json.RawMessage
	UpdatedPermissions []map[string]any
	Message            string
}

// Event is one thing the stream said, for the caller to record.
type Event struct {
	Kind      string // "status", "text", "tool", "replay", "result", "request", "task_started", "task_ended"
	Status    Status
	Text      string // the reply's text, the tool's name, the replayed message, the result or the task's description
	Tool      string
	Task      Task // the background task a task event is about
	Input     json.RawMessage
	IsError   bool
	SessionID string
}

// Options start a session.
type Options struct {
	// Claude is the claude binary; "claude" when empty.
	Claude string
	Dir    string
	Env    []string
	// SessionID starts a new session under this id; Resume resumes one. Set at most one.
	SessionID, Resume string
	// Args are more flags for claude, such as --model and --settings.
	Args []string
	// Decide answers each permission prompt and question; it runs on its own goroutine and may
	// block until a person answers. With no Decide every request is denied.
	Decide func(context.Context, Request) Decision
	// OnEvent is called for each event, in order, on the reading goroutine.
	OnEvent func(Event)
	// Log, when set, gets every line read and written, for the spike's transcript.
	Log io.Writer
}

// Session is one running claude process.
type Session struct {
	opts   Options
	cmd    *exec.Cmd
	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	stdin   io.WriteCloser
	id      string
	status  Status
	pending int
	// tasks are the background tasks (shells, subagents) started and not yet ended, by task id.
	tasks map[string]Task
	done  chan struct{}
	err   error
}

// Start starts the process. The session is Idle until the first Send.
func Start(ctx context.Context, o Options) (*Session, error) {
	if o.SessionID != "" && o.Resume != "" {
		return nil, errors.New("streamrun: SessionID and Resume both set")
	}
	bin := o.Claude
	if bin == "" {
		bin = "claude"
	}
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--replay-user-messages", "--permission-prompt-tool", "stdio"}
	if o.SessionID != "" {
		args = append(args, "--session-id", o.SessionID)
	}
	if o.Resume != "" {
		args = append(args, "--resume", o.Resume)
	}
	args = append(args, o.Args...)
	ctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir, cmd.Env = o.Dir, o.Env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	s := &Session{opts: o, cmd: cmd, ctx: ctx, cancel: cancel, stdin: stdin, id: o.SessionID + o.Resume, status: Idle, done: make(chan struct{})}
	go s.read(stdout)
	return s, nil
}

// ID is the Claude session id: the one asked for, else the one the stream reported.
func (s *Session) ID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.id
}

// PID is the process's id.
func (s *Session) PID() int { return s.cmd.Process.Pid }

// Task is a background task the session started: a subagent (Type local_agent), a shell
// (local_bash) or another kind Claude Code reports.
type Task struct{ ID, Type, Description string }

// Agent is whether the task is a subagent.
func (t Task) Agent() bool { return t.Type == "local_agent" }

// Tasks are the background tasks the session started that have not ended.
func (s *Session) Tasks() []Task {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Task, 0, len(s.tasks))
	for _, t := range s.tasks {
		out = append(out, t)
	}
	return out
}

// Background is how many background tasks the session started that have not ended: Claude Code
// starts a turn of its own when one ends.
func (s *Session) Background() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.tasks)
}

// Status is the session's status now.
func (s *Session) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

// Send writes a user message to the session now, whatever it is doing.
func (s *Session) Send(text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status != Blocked {
		s.setStatus(Working)
	}
	return s.write(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": text}})
}

// Stop ends the process and its process group, as a prism server restart would, and waits.
func (s *Session) Stop() error {
	s.mu.Lock()
	_ = s.stdin.Close()
	s.mu.Unlock()
	s.cancel()
	<-s.done
	return s.err
}

// Wait waits for the process to exit.
func (s *Session) Wait() error {
	<-s.done
	return s.err
}

// Close closes stdin, which ends the process once its turn is over, and waits.
func (s *Session) Close() error {
	s.mu.Lock()
	_ = s.stdin.Close()
	s.mu.Unlock()
	return s.Wait()
}

// CloseWithin closes stdin and waits up to d for the process to end its turn and exit, then
// stops it.
func (s *Session) CloseWithin(d time.Duration) error {
	s.mu.Lock()
	_ = s.stdin.Close()
	s.mu.Unlock()
	select {
	case <-s.done:
		return s.err
	case <-time.After(d):
		return s.Stop()
	}
}

// write sends one line; s.mu is held.
func (s *Session) write(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.logLine(">>> ", b)
	_, err = s.stdin.Write(append(b, '\n'))
	return err
}

func (s *Session) logLine(prefix string, b []byte) {
	if s.opts.Log != nil {
		fmt.Fprintf(s.opts.Log, "%s%s\n", prefix, b)
	}
}

// setStatus changes the status and reports it; s.mu is held.
func (s *Session) setStatus(st Status) {
	if s.status == st {
		return
	}
	s.status = st
	s.emit(Event{Kind: "status", Status: st})
}

// working marks a turn under way: Claude Code starts one of its own after a background task ends,
// or for a message that came too late for the last turn; s.mu is held.
func (s *Session) working() {
	if s.status != Working && s.status != Blocked {
		s.setStatus(Working)
	}
}

// emit calls OnEvent; s.mu is held, so OnEvent must not call back into the session.
func (s *Session) emit(e Event) {
	if s.opts.OnEvent != nil {
		e.SessionID = s.id
		s.opts.OnEvent(e)
	}
}

// line is the part of a stream-json line the runner reads.
type line struct {
	Type      string          `json:"type"`
	Subtype   string          `json:"subtype"`
	SessionID string          `json:"session_id"`
	IsReplay  bool            `json:"isReplay"`
	IsError   bool            `json:"is_error"`
	Result    string          `json:"result"`
	Parent    *string         `json:"parent_tool_use_id"`
	RequestID string          `json:"request_id"`
	TaskID    string          `json:"task_id"`
	TaskType  string          `json:"task_type"`
	Desc      string          `json:"description"`
	Request   json.RawMessage `json:"request"`
	Message   struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type block struct {
	Type  string          `json:"type"`
	Text  string          `json:"text"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

type canUseTool struct {
	Subtype     string          `json:"subtype"`
	Tool        string          `json:"tool_name"`
	Input       json.RawMessage `json:"input"`
	Suggestions json.RawMessage `json:"permission_suggestions"`
	Reason      string          `json:"decision_reason"`
	ToolUseID   string          `json:"tool_use_id"`
	Interactive bool            `json:"requires_user_interaction"`
}

func (s *Session) read(stdout io.Reader) {
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		s.logLine("", sc.Bytes())
		var l line
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue
		}
		s.handle(l)
	}
	err := s.cmd.Wait()
	s.mu.Lock()
	// A process that dies mid-turn leaves the turn unfinished: that is an error, as a session
	// whose Stop hook never came is.
	if s.status == Working || s.status == Blocked {
		s.setStatus(Error)
	}
	s.err = err
	s.mu.Unlock()
	close(s.done)
}

func (s *Session) handle(l line) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l.SessionID != "" && s.id == "" {
		s.id = l.SessionID
	}
	sub := l.Parent != nil && *l.Parent != ""
	switch l.Type {
	case "assistant":
		if sub {
			return
		}
		s.working()
		var blocks []block
		_ = json.Unmarshal(l.Message.Content, &blocks)
		for _, b := range blocks {
			switch b.Type {
			case "text":
				s.emit(Event{Kind: "text", Text: b.Text})
			case "tool_use":
				s.emit(Event{Kind: "tool", Tool: b.Name, Input: b.Input})
			}
		}
	case "user":
		// --replay-user-messages: a message of ours, echoed when Claude Code takes it into the
		// conversation. Mid-turn that is after the next tool result.
		var text string
		if l.IsReplay && json.Unmarshal(l.Message.Content, &text) == nil {
			s.working()
			s.emit(Event{Kind: "replay", Text: text})
		}
	case "system":
		switch l.Subtype {
		case "task_started":
			if s.tasks == nil {
				s.tasks = map[string]Task{}
			}
			t := Task{ID: l.TaskID, Type: l.TaskType, Description: l.Desc}
			s.tasks[l.TaskID] = t
			s.emit(Event{Kind: "task_started", Task: t, Text: t.Description})
		case "task_notification":
			if t, ok := s.tasks[l.TaskID]; ok {
				delete(s.tasks, l.TaskID)
				s.emit(Event{Kind: "task_ended", Task: t, Text: t.Description})
			}
		}
	case "result":
		s.emit(Event{Kind: "result", Text: l.Result, IsError: l.IsError})
		s.pending = 0
		if l.IsError {
			s.setStatus(Error)
		} else {
			s.setStatus(Done)
		}
	case "control_request":
		var r canUseTool
		_ = json.Unmarshal(l.Request, &r)
		if r.Subtype != "can_use_tool" {
			_ = s.write(map[string]any{"type": "control_response", "response": map[string]any{
				"subtype": "error", "request_id": l.RequestID, "error": "streamrun: unsupported control request " + r.Subtype}})
			return
		}
		req := Request{ID: l.RequestID, Tool: r.Tool, Input: r.Input, Suggestions: r.Suggestions, Reason: r.Reason, ToolUseID: r.ToolUseID, Interactive: r.Interactive}
		s.pending++
		s.setStatus(Blocked)
		s.emit(Event{Kind: "request", Tool: r.Tool, Input: r.Input})
		go s.decide(req)
	}
}

// decide asks Decide and writes its answer back as the control response.
func (s *Session) decide(r Request) {
	d := Decision{Message: "no one answers permission prompts for this session"}
	if s.opts.Decide != nil {
		d = s.opts.Decide(s.ctx, r)
	}
	resp := map[string]any{"behavior": "deny", "message": d.Message}
	if d.Allow {
		in := d.UpdatedInput
		if len(in) == 0 {
			in = r.Input
		}
		resp = map[string]any{"behavior": "allow", "updatedInput": in}
		if len(d.UpdatedPermissions) > 0 {
			resp["updatedPermissions"] = d.UpdatedPermissions
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.write(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": r.ID, "response": resp}})
	if s.pending > 0 {
		s.pending--
		if s.pending == 0 && s.status == Blocked {
			s.setStatus(Working)
		}
	}
}
