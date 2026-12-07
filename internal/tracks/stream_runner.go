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
	"time"

	"github.com/emilthaudal/prism/internal/store"
	"github.com/emilthaudal/prism/internal/streamrun"
)

// The stream runner is a spike (docs/stream-json-runner.md): a session the desk starts on a
// track runs as one long-lived claude -p stream-json process instead of claude --bg. Nothing
// in the default path calls it; only the realclaude test and a test track do. Messages go in at
// once, also mid-turn; permission prompts and AskUserQuestion go through the same decision
// queue as a --bg session's PermissionRequest hook; the session's row follows the stream.

// streamSessionEnv marks a stream session's process. Emil's global PermissionRequest hook
// (tracks permission) fires in print mode too, beside the stdio prompt: it steps aside there, so
// one prompt is one question.
const streamSessionEnv = "TRACKS_STREAM_SESSION"

// streamStart is one stream session to start, or to resume when Resume is set.
type streamStart struct {
	Track, Dir, Parent, Model, Prompt string
	Resume                            string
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
func startStreamSession(ctx context.Context, s streamStart) (*streamrun.Session, error) {
	id := s.Resume
	if id == "" {
		id = newUUID()
		err := withBareStore(func(st *store.Store) error {
			return st.StartDeskSession(store.DeskStart{ID: id, Parent: s.Parent, Track: s.Track, Name: s.Track, Cwd: s.Dir, Model: s.Model, Prompt: s.Prompt})
		})
		if err != nil {
			return nil, err
		}
	}
	settings, err := json.Marshal(streamSettings(s.Dir))
	if err != nil {
		return nil, err
	}
	args := []string{"--settings", string(settings)}
	if s.Model != "" {
		args = append(args, "--model", s.Model)
	}
	args = append(args, s.Args...)
	b := &streamBridge{session: id, track: s.Track}
	o := streamrun.Options{Claude: s.Claude, Dir: s.Dir, Env: append(streamEnv(), s.Env...), Args: args, Decide: b.decide, OnEvent: b.event, Log: s.Log}
	if s.Resume != "" {
		o.Resume = id
		b.hook(store.SessionEvent{Event: store.SessionStart, Source: "resume"})
	} else {
		o.SessionID = id
	}
	sess, err := streamrun.Start(ctx, o)
	if err != nil {
		return nil, err
	}
	if s.Resume == "" && s.Prompt != "" {
		if err := sess.Send(s.Prompt); err != nil {
			_ = sess.Stop()
			return nil, err
		}
	}
	return sess, nil
}

// streamSettings are a stream session's settings: the lean ones a --bg session gets, with no
// hooks. Its status, permissions and questions come from the stream itself.
func streamSettings(dir string) map[string]any {
	doc := leanSettings(dir, false)
	doc["env"] = map[string]string{"REX_SESSION": "", "REX_BLOCK": ""}
	return doc
}

// streamEnv is the process's environment: as the desk's, without the desk's token.
func streamEnv() []string {
	exe, _ := os.Executable()
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return slices.Contains(headlessEnvDrop, k) || k == "PATH" || k == "TRACKS_HOME"
	})
	return append(env, streamSessionEnv+"=1", "TRACKS_HOME="+home(), "PATH="+filepath.Dir(exe)+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// streamBridge records one stream session's events on its sessions row and answers its
// requests from the decision queue.
type streamBridge struct {
	session, track string
	result         string
}

func (b *streamBridge) hook(e store.SessionEvent) {
	e.ID, e.Background = b.session, true
	_ = withBareStore(func(st *store.Store) error { return st.SessionHook(e) })
}

// event maps the stream to the events the hooks of a --bg session would have written. Working
// is written as a tool event, not a prompt: a prompt event would hand the session to Emil, and
// nobody but the runner can type into a stream session.
func (b *streamBridge) event(e streamrun.Event) {
	switch e.Kind {
	case "tool":
		b.hook(store.SessionEvent{Event: store.SessionTool, Activity: e.Tool})
	case "request":
		b.hook(store.SessionEvent{Event: store.SessionBlocked, WaitingFor: permissionQuestion(e.Tool, e.Input)})
	case "result":
		b.result = e.Text
	case "status":
		switch e.Status {
		case streamrun.Working:
			b.hook(store.SessionEvent{Event: store.SessionTool})
		case streamrun.Done:
			b.hook(store.SessionEvent{Event: store.SessionStop, LastAnswer: b.result})
		case streamrun.Error:
			why := "error: " + oneLine(b.result)
			if b.result == "" {
				why = "error: the session's process ended mid-turn"
			}
			_ = withBareStore(func(st *store.Store) error {
				return st.MarkStalled([]store.Stall{{ID: b.session, Why: why}}, time.Now().Add(time.Second))
			})
		}
	}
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
		return streamrun.Decision{Message: "Nobody answered this permission prompt. Stop and wait for a note."}
	}
	d := h.Specific.Decision
	return streamrun.Decision{Allow: d.Behavior == "allow", Message: d.Message, UpdatedPermissions: d.UpdatedPermissions}
}

// askUser puts each question of an AskUserQuestion in the decision queue, with its options,
// and gives the tool the answers as data.
func (b *streamBridge) askUser(r streamrun.Request) streamrun.Decision {
	var in map[string]any
	var qs struct {
		Questions []struct {
			Question string `json:"question"`
			Header   string `json:"header"`
			Options  []struct {
				Label string `json:"label"`
			} `json:"options"`
		} `json:"questions"`
	}
	if json.Unmarshal(r.Input, &in) != nil || json.Unmarshal(r.Input, &qs) != nil {
		return streamrun.Decision{Message: "could not read the question"}
	}
	answers := map[string]string{}
	for _, q := range qs.Questions {
		var labels []string
		for _, o := range q.Options {
			labels = append(labels, o.Label)
		}
		var id int64
		var ok bool
		err := withBareStore(func(st *store.Store) (err error) {
			id, ok, err = st.AddPromptQuestion(b.session, q.Question, labels, nil)
			return err
		})
		if err != nil || !ok {
			return streamrun.Decision{Message: "could not ask: " + q.Question}
		}
		answer, ok := awaitPromptAnswer(b.session, id, permissionWait())
		if !ok {
			return streamrun.Decision{Message: "Nobody answered " + q.Question + " Stop and wait for a note."}
		}
		_ = withBareStore(func(st *store.Store) error { return st.MarkDelivered([]int64{id}) })
		answers[q.Question] = answer.Answer()
	}
	in["answers"] = answers
	updated, _ := json.Marshal(in)
	return streamrun.Decision{Allow: true, UpdatedInput: updated}
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
