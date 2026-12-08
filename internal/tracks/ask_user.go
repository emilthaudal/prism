package tracks

import (
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

// askUserTool is Claude Code's tool that asks the user questions with options. In a session
// the desk owns it reaches tracks permission as a PermissionRequest; an allow that carries the
// answers in updatedInput answers it, so the session goes on without claude attach.
const askUserTool = "AskUserQuestion"

// askUserInput is the part of an AskUserQuestion's input tracks reads.
type askUserInput struct {
	Questions []struct {
		Question string          `json:"question"`
		Options  []store.QOption `json:"options"`
	} `json:"questions"`
}

// askUserAnswers puts each question of an AskUserQuestion in the decision queue at once, with
// its options and their descriptions, and waits for every answer. It returns the tool's input
// with the answers added (question text to the picked label, or Emil's own words). ok is false
// when one was not answered in wait, or Emil took the session over: the others close then too.
func askUserAnswers(session string, input json.RawMessage, wait time.Duration, timeoutNote string) (updated json.RawMessage, ok bool) {
	var in map[string]any
	var qs askUserInput
	if json.Unmarshal(input, &in) != nil || json.Unmarshal(input, &qs) != nil || len(qs.Questions) == 0 {
		return nil, false
	}
	ids := make([]int64, len(qs.Questions))
	for i, q := range qs.Questions {
		var added bool
		err := withBareStore(func(st *store.Store) (err error) {
			ids[i], added, err = st.AddPromptOptions(session, q.Question, q.Options, nil)
			return err
		})
		if err != nil || !added {
			closePrompts(ids[:i], timeoutNote)
			return nil, false
		}
	}
	answers := map[string]string{}
	deadline := time.Now().Add(wait)
	for i, q := range qs.Questions {
		a, answered := awaitPromptAnswerNote(session, ids[i], max(time.Until(deadline), permissionPoll), timeoutNote)
		if !answered {
			closePrompts(ids[i+1:], timeoutNote)
			return nil, false
		}
		answers[q.Question] = a.Answer()
	}
	_ = withBareStore(func(st *store.Store) error { return st.MarkDelivered(ids) })
	in["answers"] = answers
	updated, err := json.Marshal(in)
	return updated, err == nil
}

// closePrompts closes questions that will never be answered, with note as why.
func closePrompts(ids []int64, note string) {
	_ = withBareStore(func(st *store.Store) error {
		for _, id := range ids {
			if _, err := st.TimeOutQuestion(id, note); err != nil {
				return err
			}
		}
		return nil
	})
}

// askUserCmd is tracks permission for an AskUserQuestion of a session the desk owns: it asks
// the questions in the queue and allows the tool with the answers. Unanswered, it prints
// nothing, so the session's own picker stays for claude attach; a loop session's is denied.
func askUserCmd(h hookInput, out io.Writer) {
	wait, timeoutNote := permissionWait(), "timed out: answer with claude attach "+shortID(h.SessionID)
	loop := isLoopSession(h.SessionID)
	if loop {
		wait, timeoutNote = loopPermissionWait, loopDenyNote
	}
	updated, ok := askUserAnswers(h.SessionID, h.ToolInput, wait, timeoutNote)
	decision := map[string]any{"behavior": "allow", "updatedInput": updated}
	switch {
	case ok:
	case loop && sessionOwnedByDesk(h.SessionID):
		decision = map[string]any{"behavior": "deny", "message": loopDenyText}
	default:
		return
	}
	b, err := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PermissionRequest", "decision": decision}})
	if err == nil {
		fmt.Fprintf(out, "%s\n", b)
	}
}

// sessionOwnedByDesk is whether the desk still owns session.
func sessionOwnedByDesk(session string) bool {
	var owner string
	_ = withBareStore(func(st *store.Store) (err error) { owner, _, err = st.SessionOwner(session); return err })
	return owner == "desk"
}
