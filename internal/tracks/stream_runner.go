package tracks

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/emilthaudal/prism/internal/store"
	"github.com/emilthaudal/prism/internal/streamrun"
)

// A session the desk starts on a track runs as one long-lived claude -p stream-json process
// hosted by prism server (stream_host.go, docs/stream-json-runner.md). Messages go in at once,
// also mid-turn; permission prompts and AskUserQuestion go through the same decision queue as a
// --bg session's PermissionRequest hook; the session's row follows the stream.

// streamSessionEnv marks a stream session's process. Emil's global PermissionRequest hook
// (tracks permission) fires in print mode too, beside the stdio prompt: it steps aside there, so
// one prompt is one question.
const streamSessionEnv = "TRACKS_STREAM_SESSION"

// streamStart is one stream session to start, or to resume when Resume is set.
type streamStart struct {
	Track, Dir, Parent, Model, Prompt string
	// ID is a new session's id, made up when empty; Resume resumes that session instead.
	ID, Resume string
	// Claude is the claude binary, "claude" when empty; Args are more flags for it.
	Claude string
	Args   []string
	// Env is more environment for the process, over Prism's own.
	Env []string
	Log io.Writer
}

// startStreamSession starts (or resumes) the desk's session on a track as a stream-json
// process. A new session gets its id up front (--session-id), so its row exists, owned by the
// desk, before the first event; the start prompt is sent as its first message.
func startStreamSession(ctx context.Context, s streamStart) (*streamrun.Session, *streamBridge, error) {
	id := s.Resume
	if id == "" {
		id = s.ID
		if id == "" {
			id = newUUID()
		}
		err := withBareStore(func(st *store.Store) error {
			return st.StartDeskSession(store.DeskStart{ID: id, Parent: s.Parent, Track: s.Track, Name: s.Track, Cwd: s.Dir, Model: s.Model, Prompt: s.Prompt})
		})
		if err != nil {
			return nil, nil, err
		}
	}
	settings, err := json.Marshal(streamSettings(s.Dir))
	if err != nil {
		return nil, nil, err
	}
	args := []string{"--settings", string(settings)}
	args = append(args, modelArgs(s.Model)...)
	args = append(args, mcpArgs(s.Dir)...)
	args = append(args, s.Args...)
	b := &streamBridge{session: id, track: s.Track, status: streamrun.Idle, active: time.Now()}
	o := streamrun.Options{Claude: s.Claude, Dir: s.Dir, Env: append(streamEnv(), s.Env...), Args: args, Decide: b.decide, OnEvent: b.event, Log: s.Log}
	if s.Resume != "" {
		o.Resume = id
		b.hook(store.SessionEvent{Event: store.SessionStart, Source: "resume"})
	} else {
		o.SessionID = id
	}
	sess, err := streamrun.Start(ctx, o)
	if err != nil {
		return nil, nil, err
	}
	b.sess = sess
	if s.Resume == "" && s.Prompt != "" {
		if err := sess.Send(s.Prompt); err != nil {
			_ = sess.Stop()
			return nil, nil, err
		}
	}
	return sess, b, nil
}

// streamSettings are a stream session's settings: the lean ones a --bg session gets, with only
// the Elicitation hook, which shows Conveyor's approval pages. Its status, permissions and
// questions come from the stream itself, and the runner runs tracks verify after each turn.
func streamSettings(dir string) map[string]any {
	doc := leanSettings(dir, false)
	doc["env"] = map[string]string{"REX_SESSION": "", "REX_BLOCK": ""}
	if exe, err := os.Executable(); err == nil {
		doc["hooks"] = map[string][]any{"Elicitation": {map[string]any{"hooks": []any{map[string]any{
			"type": "command", "command": shellJoin([]string{exe, "elicitation"}), "timeout": elicitationHookTimeout}}}}}
	}
	return doc
}

// streamCredentials switch claude off Emil's plan sign-in; a session never runs on them.
var streamCredentials = []string{"CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX",
	"CLAUDE_CODE_USE_FOUNDRY", "AWS_BEARER_TOKEN_BEDROCK"}

// streamEnv is the process's environment: as the desk's, without the desk's token or any
// Anthropic credentials.
func streamEnv() []string {
	exe, _ := os.Executable()
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return slices.Contains(headlessEnvDrop, k) || slices.Contains(streamCredentials, k) || strings.HasPrefix(k, "ANTHROPIC_") ||
			k == "PATH" || k == "TRACKS_HOME"
	})
	return append(env, streamSessionEnv+"=1", "TRACKS_HOME="+home(), "PATH="+filepath.Dir(exe)+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// sentNote is a row written to the session and not yet echoed back.
type sentNote struct {
	id   int64
	text string
}

// streamBridge records one stream session's events on its sessions row, answers its requests
// from the decision queue, runs tracks verify when a turn ends, and moves the session's cursor past
// a row when the session echoes it.
type streamBridge struct {
	session, track string
	sess           *streamrun.Session

	mu     sync.Mutex
	result string
	status streamrun.Status
	// active is when the status last changed; turn counts the turns started, so a turn's end
	// that a new message overtook is not recorded.
	active time.Time
	turn   int
	// verifying is a tracks verify under way; reverified is a turn that verify sent back once,
	// whose next end is recorded whatever verify says.
	verifying, reverified bool
	// quiet is a process closed on purpose (a restart, Open in Rex, idle): its end is no error.
	quiet bool
	notes []sentNote
}

func (b *streamBridge) hook(e store.SessionEvent) {
	e.ID, e.Background = b.session, true
	_ = withBareStore(func(st *store.Store) error { return st.SessionHook(e) })
}

// event maps the stream to the events the hooks of a --bg session would have written. Working
// is written as a tool event, not a prompt: a prompt event would hand the session to Emil, and
// nobody but the runner can type into a stream session. It runs with the session's lock held, so
// it never calls back into the session.
func (b *streamBridge) event(e streamrun.Event) {
	switch e.Kind {
	case "tool":
		b.hook(store.SessionEvent{Event: store.SessionTool, Activity: e.Tool})
	case "request":
		b.hook(store.SessionEvent{Event: store.SessionBlocked, WaitingFor: permissionQuestion(e.Tool, e.Input)})
	case "result":
		b.mu.Lock()
		b.result = e.Text
		b.mu.Unlock()
	case "replay":
		b.echoed(e.Text)
	case "task_started":
		// A subagent gets a row of its own, as SubagentStart writes for a --bg session, so the
		// watch sees the session as busy while it runs: no fresh start, no note typed over it.
		if e.Task.Agent() {
			b.hook(store.SessionEvent{Event: store.SessionAgentStart, AgentID: e.Task.ID, AgentName: e.Task.Description})
		}
	case "task_ended":
		if e.Task.Agent() {
			b.hook(store.SessionEvent{Event: store.SessionAgentStop, AgentID: e.Task.ID, AgentName: e.Task.Description})
		}
	case "status":
		b.mu.Lock()
		b.status, b.active = e.Status, time.Now()
		if e.Status == streamrun.Working {
			b.turn++
		}
		turn, result, quiet := b.turn, b.result, b.quiet
		b.mu.Unlock()
		if quiet {
			return
		}
		switch e.Status {
		case streamrun.Working:
			b.hook(store.SessionEvent{Event: store.SessionTool})
		case streamrun.Done:
			go b.endTurn(turn, result)
		case streamrun.Error:
			why := "error: " + oneLine(result)
			if result == "" {
				why = "error: the session's process ended mid-turn"
			}
			_ = withBareStore(func(st *store.Store) error {
				return st.MarkStalled([]store.Stall{{ID: b.session, Why: why}}, time.Now().Add(time.Second))
			})
		}
	}
}

// streamVerify runs tracks verify on a turn's end, as the Stop hook of a --bg session does: block
// is set, with the reason to go on, when the session must keep working.
var streamVerify = func(track, session, answer string, again bool) (reason string, block bool) {
	in, _ := json.Marshal(map[string]any{"session_id": session, "stop_hook_active": again, "last_assistant_message": answer})
	var errw bytes.Buffer
	if err := verifyCmd([]string{track}, bytes.NewReader(in), io.Discard, &errw); err == exitBlockStop {
		return strings.TrimSpace(errw.String()), true
	}
	return "", false
}

// endTurn runs tracks verify on the turn's answer and records the turn's end, or sends the
// session back to work with verify's reason. A turn a new message started meanwhile is not ended.
func (b *streamBridge) endTurn(turn int, answer string) {
	if b.track != "" {
		b.mu.Lock()
		b.verifying = true
		again := b.reverified
		b.mu.Unlock()
		reason, block := streamVerify(b.track, b.session, answer, again)
		b.mu.Lock()
		b.verifying = false
		send := block && b.turn == turn && !b.quiet
		if send {
			b.reverified = true
		}
		b.mu.Unlock()
		if send && b.sess.Send(reason) == nil {
			return
		}
	}
	b.mu.Lock()
	current := b.turn == turn && !b.quiet
	if current {
		b.reverified = false
	}
	b.mu.Unlock()
	if current {
		b.hook(stopEvent(answer, b.sess.Tasks()))
	}
}

// stopEvent is the Stop a --bg session's hook would write with tasks still running: its
// subagents stay working, and its shells and other tasks are watchers (EMI-516).
func stopEvent(answer string, tasks []streamrun.Task) store.SessionEvent {
	e := store.SessionEvent{Event: store.SessionStop, LastAnswer: answer, BackgroundTasks: len(tasks)}
	for _, t := range tasks {
		if !t.Agent() && t.ID != "" {
			e.Watchers = append(e.Watchers, store.BgTask{ID: t.ID, Name: strings.TrimPrefix(t.Type, "local_") + ": " + t.Description})
		}
	}
	return e
}

// expect notes a row written to the session, whose echo moves the cursor past it.
func (b *streamBridge) expect(id int64, text string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.notes = append(b.notes, sentNote{id, text})
}

func (b *streamBridge) unexpect(id int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.notes = slices.DeleteFunc(b.notes, func(n sentNote) bool { return n.id == id })
}

// inFlight is whether row id was written to the session and not echoed yet.
func (b *streamBridge) inFlight(id int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.ContainsFunc(b.notes, func(n sentNote) bool { return n.id == id })
}

// echoed moves the session's cursor past the row it echoed back: it is in the conversation now.
func (b *streamBridge) echoed(text string) {
	b.mu.Lock()
	i := slices.IndexFunc(b.notes, func(n sentNote) bool { return n.text == text })
	if i < 0 {
		b.mu.Unlock()
		return
	}
	n := b.notes[i]
	b.mu.Unlock()
	// The cursor moves before the row stops counting as in flight, so no pull between the two
	// sends it again.
	_ = withBareStore(func(st *store.Store) error { return st.Advance(b.session, n.id) })
	b.unexpect(n.id)
}

// exited forgets the rows the process never echoed, which stay past the cursor for the next
// pull, and the subagents and watchers that ended with the process.
func (b *streamBridge) exited() {
	_ = withBareStore(func(st *store.Store) error { return st.EndSubagents(b.session) })
	b.mu.Lock()
	b.notes = nil
	b.mu.Unlock()
}

func (b *streamBridge) setQuiet() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.quiet = true
}

// busy is whether the session is in a turn, verify runs on the one that ended, or a background
// task it started still runs: a restart would end that task with the process.
func (b *streamBridge) busy() bool {
	if b.sess.Background() > 0 {
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.status == streamrun.Working || b.status == streamrun.Blocked || b.verifying
}

// idleFor is how long the session has been between turns with nothing in flight; 0 while it is not.
// A background task in flight counts: its end starts a turn.
func (b *streamBridge) idleFor(now time.Time) time.Duration {
	bg := b.sess.Background()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.status == streamrun.Working || b.status == streamrun.Blocked || b.verifying || len(b.notes) > 0 || bg > 0 {
		return 0
	}
	return now.Sub(b.active)
}

// decide answers a permission prompt as the --bg session's PermissionRequest hook does, by
// running that hook's own code on the request, and an AskUserQuestion by asking each of its
// questions in the decision queue.
func (b *streamBridge) decide(ctx context.Context, r streamrun.Request) streamrun.Decision {
	if r.Tool == "AskUserQuestion" {
		return b.askUser(r)
	}
	in, _ := json.Marshal(map[string]any{"hook_event_name": "PermissionRequest", "session_id": b.session,
		"tool_name": r.Tool, "tool_input": r.Input, "permission_suggestions": r.Suggestions})
	var out bytes.Buffer
	permissionCmd(bytes.NewReader(in), &out)
	var h struct {
		Specific struct {
			Decision struct {
				Behavior           string           `json:"behavior"`
				Message            string           `json:"message"`
				UpdatedPermissions []map[string]any `json:"updatedPermissions"`
			} `json:"decision"`
		} `json:"hookSpecificOutput"`
	}
	if json.Unmarshal(out.Bytes(), &h) != nil || h.Specific.Decision.Behavior == "" {
		return streamrun.Decision{Message: "Nobody answered this permission prompt, and it could not be put on your card. Go on without it if a safe, reversible choice exists and say which you took; else write it as an ask on your card and end your turn."}
	}
	d := h.Specific.Decision
	return streamrun.Decision{Allow: d.Behavior == "allow", Message: d.Message, UpdatedPermissions: d.UpdatedPermissions}
}

// askUser answers an AskUserQuestion from the decision queue, as tracks permission does for a
// --bg session.
func (b *streamBridge) askUser(r streamrun.Request) streamrun.Decision {
	updated, ok := askUserAnswers(b.session, r.Input, permissionWait(), promptTimeoutNote)
	if !ok {
		if b.track != "" && askOnCard(b.track, r.Input) == nil {
			return streamrun.Decision{Message: "Nobody answered in time. The question is now an ask on your card; end your turn. Emil's answer arrives as a message."}
		}
		return streamrun.Decision{Message: "Nobody answered in time, and the question could not be put on your card. Go on without it if a safe, reversible choice exists and say which you took; else write it as an ask on your card and end your turn."}
	}
	return streamrun.Decision{Allow: true, UpdatedInput: updated}
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
