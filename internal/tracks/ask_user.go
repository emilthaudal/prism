package tracks

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

// askUserTool is Claude Code's tool that asks the user questions with options. In a session
// the desk owns it reaches tracks permission as a PermissionRequest; an allow that carries the
// answers in updatedInput answers it, so the session goes on without Emil typing into it.
const askUserTool = "AskUserQuestion"

// isAskUser is a question an AskUserQuestion of a desk session asked. Only a hook's prompt
// comes from an agent's session with no card ask and no recommendation (every other question
// needs one), and the others have their own first option.
func isAskUser(q store.Question) bool {
	return q.From == "agent" && q.SessionID != "" && q.AskID == 0 && q.Recommended == 0 && len(q.Options) > 0 &&
		!isPermission(q) && !isElicitation(q)
}

// answerAskUser records Emil's answer to an AskUserQuestion's question; the waiting hook
// passes it on. The desk doesn't answer it: it is the session asking Emil.
func answerAskUser(q store.Question, option int, words, by string) (string, error) {
	if by == "desk" {
		return "", errors.New("the session asks Emil this: he answers it in the pane")
	}
	if option > len(q.Options) {
		return "", fmt.Errorf("%d: %w", option, store.ErrBadOption)
	}
	if (option == 0) == (strings.TrimSpace(words) == "") {
		return "", store.ErrEmptyAnswer
	}
	var got store.Question
	if err := withBareStore(func(st *store.Store) (err error) { got, err = st.Decide(q.ID, option, words, by); return err }); err != nil {
		return "", err
	}
	return "answered " + decisionLabel(q.ID) + ": " + oneLine(got.Answer()), nil
}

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

// askOnCard puts each question of a timed-out AskUserQuestion on the track's card as an ask, so
// Emil's answer reaches the session as a message.
func askOnCard(track string, input json.RawMessage) error {
	var qs askUserInput
	if err := json.Unmarshal(input, &qs); err != nil {
		return err
	}
	return withBareStore(func(st *store.Store) error {
		for _, q := range qs.Questions {
			labels := make([]string, len(q.Options))
			for i, o := range q.Options {
				labels[i] = o.Label
			}
			text := "Question timed out, the session was told to wait: " + q.Question
			if len(labels) > 0 {
				text += " Options: " + strings.Join(labels, " / ") + "."
			}
			if err := st.AddAsk(track, text); err != nil {
				return err
			}
		}
		return nil
	})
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
// nothing, so the session's own picker stays open; a loop session's is denied.
func askUserCmd(h hookInput, out io.Writer) {
	wait, timeoutNote := permissionWait(), promptTimeoutNote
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
