package tracks

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/emilthaudal/prism/internal/store"
)

// Discuss opens a decision's track in Rex on the question, so Emil can object to it instead of
// answering. The track is paused until he hands it back or ends the pane's claude: the session is
// his, so the desk can't write to it, and what the system would wake it with waits as rows.

// discussMark starts what Prism writes into a session about a discussion; it is never Emil typing.
const discussMark = "[discuss] "

// discussPrompt is what the session starts from in the pane: the decision as Emil saw it.
func discussPrompt(q store.Question) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%sEmil wants to discuss %s with you before he decides. The track is paused: start no work and leave the card as it is until he hands the track back.\n\nQuestion: %s\n", discussMark, decisionLabel(q.ID), q.Question)
	for i, o := range q.Options {
		fmt.Fprintf(&b, "%d) %s", i+1, o.Label)
		if o.Description != "" {
			b.WriteString(": " + o.Description)
		}
		b.WriteString("\n")
	}
	if q.Recommendation != "" {
		fmt.Fprintf(&b, "Recommended: %s\n", q.Recommendation)
	} else if q.Recommended > 0 {
		fmt.Fprintf(&b, "Recommended: %d\n", q.Recommended)
	}
	for _, e := range q.Evidence {
		fmt.Fprintf(&b, "Evidence: %s", e.Text)
		if e.Source != "" {
			fmt.Fprintf(&b, " (%s)", e.Source)
		}
		b.WriteString("\n")
	}
	for _, l := range q.Links {
		fmt.Fprintf(&b, "Link: %s\n", l)
	}
	for _, a := range q.Attachments {
		fmt.Fprintf(&b, "See: %s\n", a.URL)
	}
	b.WriteString("\nIn at most six lines: the root cause and how you know it, where the options come from, and what you are least sure of. Then wait for what he says.")
	return b.String()
}

// discussedNote is what the session goes on from once Emil has handed it back.
func discussedNote(q store.Question) string {
	return fmt.Sprintf("%sEmil handed the track back after discussing %s, your ask %s. That decision is closed. Do what you two agreed and write it in where:. If something is still his to decide, put it in asks: as a new ask. If you agreed nothing, ask again with what he said taken in.",
		discussMark, decisionLabel(q.ID), quoteAsk(q.Question))
}

// discuss is POST /v1/questions/{id}/discuss; the reply names the command to run when Rex is not there.
func discuss(id int64) (int, any, error) {
	if streams == nil {
		return 0, nil, errorf(http.StatusConflict, "prism server runs no stream sessions")
	}
	q, err := withBareStoreErr(func(st *store.Store) (store.Question, error) { return st.GetQuestion(id) })
	switch {
	case err != nil:
		return 0, nil, storeErr(err)
	case !q.Open():
		return 0, nil, storeErr(store.ErrQuestionClosed)
	case q.From != "agent" || q.AskID == 0 || q.Track == "":
		return 0, nil, storeErr(store.ErrNotDiscussable)
	case q.Discussing():
		return 0, nil, storeErr(store.ErrDiscussing)
	}
	s, ok := bgSession(q.Track)
	if !ok || !isStream(s.ID) {
		return 0, nil, errorf(http.StatusConflict, "%s has no session prism server runs: open the track instead", q.Track)
	}
	if rec, _ := readStream(s.ID); rec.Rex != "" {
		return 0, nil, storeErr(store.ErrDiscussing) // its pane is open already, on another decision
	}
	cmd, err := streams.openWith(s.ID, discussPrompt(q), func(st *store.Store) error { return st.Discuss(id, s.ID) })
	if err != nil {
		return 0, nil, storeErr(err)
	}
	if cmd != "" {
		return http.StatusOK, map[string]string{"command": cmd}, nil
	}
	return http.StatusOK, nil, nil
}
