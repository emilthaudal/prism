package tracks

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

const (
	permissionWaitEnv = "TRACKS_PERMISSION_WAIT"
	// defaultPermissionWait keeps a prompt answerable in Prism for as long as a session would
	// sit on it: a prompt that times out is denied and becomes an ask on the card.
	defaultPermissionWait = 55 * time.Minute
	// notedQuiet is how long after a note's delivery the watch says nothing of its session
	// stopping: delivering to a stopped session, or compacting one, resumes it.
	notedQuiet = time.Minute
	// closedQuiet is how far back the watch looks for questions that closed.
	closedQuiet = 10 * time.Minute

	optAllowOnce    = "Allow once"
	optAllowSession = "Allow for this session"
	optDeny         = "Deny"

	permissionAnswerUsage = "usage: tracks permission-answer ID allow|deny|session [--text '…']"
)

// permissionPoll is how often tracks permission reads its question for an answer.
var permissionPoll = time.Second

// deskTarget is the session the desk started that target names: its id, its short id, or its
// track's name, a running session before a stopped one. ok is false when none does.
func deskTarget(target string) (s store.Session, ok bool, err error) {
	var list []store.Session
	if err := withBareStore(func(st *store.Store) (err error) { list, err = st.DeskSessions(); return err }); err != nil {
		return s, false, err
	}
	var byTrack []store.Session
	for _, x := range list {
		if x.ID == target || len(target) >= len(shortID(x.ID)) && strings.HasPrefix(x.ID, target) {
			return x, true, nil
		}
		if x.Track != "" && strings.EqualFold(x.Track, target) {
			byTrack = append(byTrack, x)
		}
	}
	if i := slices.IndexFunc(byTrack, func(x store.Session) bool { return x.Host != "stopped" }); i >= 0 {
		return byTrack[i], true, nil
	}
	if len(byTrack) > 0 {
		return byTrack[0], true, nil
	}
	return s, false, nil
}

// deskSend is tracks send to a session the desk started: the text is a row for the session,
// which the stream runner sends it at once, also mid-turn (postTo).
func deskSend(s store.Session, text string, out io.Writer) error {
	m, err := postTo(s, senderFor(s), "note", text, nil)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "sent to %s\n", sessionLabel(s.Track, s.Name, m.Session))
	return nil
}

// senderFor is who a send from this process to the desk's session s is from: the desk when its
// own session runs it, or the headless desk's process (its desk token) does, else Emil.
func senderFor(s store.Session) string {
	if os.Getenv(deskTokenEnv) != "" {
		return "desk"
	}
	if p := os.Getenv("CLAUDE_CODE_SESSION_ID"); p != "" && p == s.ParentID {
		return "desk"
	}
	return "emil"
}

// postTo writes text for the desk's session s as a row from from, a note or an answer that carries
// the answers to questions, and has the stream runner pull it now. A row is the one way anything
// reaches a session the desk runs: it is delivered when the session's cursor passes it.
func postTo(s store.Session, from, kind, text string, questions []int64) (store.Message, error) {
	label := sessionLabel(s.Track, s.Name, s.ID)
	if s.Owner == "emil" && from != "system" && !emilsHand() {
		return store.Message{}, fmt.Errorf("refused: %s is Emil's", label)
	}
	// A row for a session a fresh one replaced goes to the fresh one (store.Post).
	target := s.ID
	if next, ok := replacement(s); ok {
		target = next
	}
	if !isStream(target) {
		return store.Message{}, fmt.Errorf("refused: %s does not run on the stream runner, so nothing can reach it: open it in Rex or start the track again", label)
	}
	var m store.Message
	err := withBareStore(func(st *store.Store) (err error) { m, err = st.Post(s.ID, from, kind, text, questions); return err })
	switch {
	case errors.Is(err, store.ErrEmils):
		return m, fmt.Errorf("refused: %s is Emil's", label)
	case errors.Is(err, store.ErrParked):
		return m, fmt.Errorf("refused: %w", errParkedFor(s.Track, err))
	case err != nil:
		return m, err
	}
	if err := streamPull(m.Session); err != nil {
		return m, fmt.Errorf("wrote row %d for %s, which the runner sends at its next look: %w", m.ID, label, err)
	}
	return m, nil
}

// bgSession is the session the desk started for track, which runs on the stream runner with no
// Rex pane: an answer reaches it as a row, the way tracks send does. ok is false when the desk
// started none for track.
func bgSession(track string) (s store.Session, ok bool) {
	if !storeOn() {
		return s, false
	}
	s, ok, err := deskTarget(track)
	if err != nil || !ok || !strings.EqualFold(s.Track, track) {
		return store.Session{}, false
	}
	return s, true
}

// emilsHand is whether Emil runs this command himself, from Prism, the pane or a terminal: no
// Claude session and no desk token in its environment. Only his words reach a session he took
// over (EMI-510); an agent's tracks send to it stays refused.
func emilsHand() bool {
	return os.Getenv("CLAUDE_CODE_SESSION_ID") == "" && os.Getenv(deskTokenEnv) == ""
}

// exitWait is how long a delivery waits for a stopped session's process to exit.
var exitWait = 15 * time.Second

// awaitExit waits until claude agents no longer lists the session with a process.
func awaitExit(id string) error {
	deadline := time.Now().Add(exitWait)
	for {
		list, err := claudeAgents()
		if err == nil && !slices.ContainsFunc(list, func(a claudeAgent) bool { return a.SessionID == id && a.PID != 0 }) {
			return nil
		}
		if time.Now().After(deadline) {
			if err == nil {
				err = errors.New("its process still runs after claude stop")
			}
			return fmt.Errorf("not resumed, so no copy starts: %w", err)
		}
		time.Sleep(agentsPoll)
	}
}

// withoutDeskEnv is this process's environment without what would make claude, or the
// background service it starts, look like the desk's own session.
func withoutDeskEnv() []string {
	return slices.DeleteFunc(os.Environ(), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return slices.Contains(deskOnlyEnv, k)
	})
}

// questionLines prints each open question of the desk's sessions once per watch, and a
// question it printed that closed unanswered.
func questionLines(qs []store.Question, seen map[string]deskSeen) []string {
	var lines []string
	for _, q := range qs {
		key := "q:" + strconv.FormatInt(q.ID, 10)
		old, known := seen[key]
		label := sessionLabel(q.Track, "", q.SessionID)
		switch {
		case q.Open() && !known:
			lines = append(lines, fmt.Sprintf("%s asks: %s %s", label, oneLine(q.Question), decisionLabel(q.ID)))
			seen[key] = deskSeen{status: "open"}
		case !q.Open() && old.status == "open" && q.AnsweredAt.IsZero():
			lines = append(lines, fmt.Sprintf("%s %s closed: %s", label, decisionLabel(q.ID), oneLine(q.AnswerText)))
			seen[key] = deskSeen{status: "closed"}
		case !q.Open():
			seen[key] = deskSeen{status: "closed"}
		}
	}
	return lines
}

// permissionQuestion is "Allow TOOL: INPUT?" with the whole input on one line (see wholePrompt).
func permissionQuestion(tool string, input json.RawMessage) string {
	if full := permissionInputFull(input); full != "" {
		return "Allow " + tool + ": " + wholePrompt(full) + "?"
	}
	return "Allow " + tool + "?"
}

func permissionWait() time.Duration {
	if d, err := time.ParseDuration(os.Getenv(permissionWaitEnv)); err == nil && d > 0 {
		return d
	}
	return defaultPermissionWait
}

// permissionCmd is the PermissionRequest hook of a session the desk started. For a session the
// desk owns it asks the permission as a question, waits for its answer and prints the decision,
// unless Emil took the session over meanwhile; when nobody answers in time it closes the
// question and prints nothing, so the session is left unanswered. It never
// fails: Claude Code would show a failed hook.
func permissionCmd(in io.Reader, out io.Writer) {
	defer func() { recover() }()
	if os.Getenv(streamSessionEnv) != "" {
		return // a stream session's prompts come to its runner as control requests (stream_runner.go)
	}
	var h hookInput
	if json.NewDecoder(in).Decode(&h) != nil || !claudeSessionID.MatchString(h.SessionID) || !storeOn() {
		return
	}
	if h.ToolName == askUserTool {
		// Before the rules: an allow without answers would leave its picker unanswered.
		askUserCmd(h, out)
		return
	}
	if track, rule, ok := ruleAllowed(h); ok {
		allowByRule(out, track, rule, permissionQuestion(h.ToolName, h.ToolInput))
		return
	}
	question := permissionQuestion(h.ToolName, h.ToolInput)
	// Emil allowed this very prompt on the track before: allow it again, as a rule would (EMI-549).
	if track := sessionTrack(h.SessionID); emilAllowedBefore(track, question) {
		allowByRule(out, track, "Emil allowed the same prompt earlier on this track", question)
		return
	}
	opts := []string{optAllowOnce}
	if rules := permissionRules(h.Suggestions); rules != "" {
		opts = append(opts, optAllowSession+": "+rules)
	}
	opts = append(opts, optDeny)
	var (
		id int64
		ok bool
	)
	err := withBareStore(func(st *store.Store) (err error) {
		id, ok, err = st.AddPermissionQuestion(h.SessionID, question, opts)
		return err
	})
	if err != nil || !ok {
		return
	}
	wait, timeoutNote := permissionWait(), promptTimeoutNote
	loop := isLoopSession(h.SessionID)
	if loop {
		wait, timeoutNote = loopPermissionWait, loopDenyNote
	}
	q, ok := awaitPromptAnswerNote(h.SessionID, id, wait, timeoutNote)
	if !ok {
		if loop && loopDenied(id) {
			writePromptDecision(out, id, map[string]any{"hookEventName": "PermissionRequest", "decision": map[string]any{"behavior": "deny", "message": loopDenyText}}, nil)
		} else if !loop && promptTimedOut(id) {
			timedOutPermission(out, h.SessionID, question)
		}
		return
	}
	writePromptDecision(out, id, map[string]any{"hookEventName": "PermissionRequest", "decision": permissionDecision(q, h.Suggestions)}, nil)
}

// promptTimeoutNote closes a prompt nobody answered in time; promptTimedOut matches its prefix.
const promptTimeoutNote = "timed out: nobody answered in Prism in time"

// promptTimedOut is whether question id closed unanswered because nobody answered in time.
func promptTimedOut(id int64) bool {
	var q store.Question
	if withBareStore(func(st *store.Store) (err error) { q, err = st.GetQuestion(id); return err }) != nil {
		return false
	}
	return !q.Open() && q.AnsweredAt.IsZero() && strings.HasPrefix(q.AnswerText, "timed out")
}

// timedOutPermission unblocks a session whose prompt timed out: it denies the prompt with a
// message to wait, and puts the prompt on the track's card as an ask for Emil, whose answer
// reaches the session as a message.
func timedOutPermission(out io.Writer, session, question string) {
	track := sessionTrack(session)
	if track == "" {
		return
	}
	ask := "Permission timed out, the session was told to wait: " + question + " Answer allow to let it go on, or say what to do instead."
	if withBareStore(func(st *store.Store) error { return st.AddAsk(track, ask) }) != nil {
		return // no ask, so the session gets no decision
	}
	msg := "Nobody answered this permission prompt in time. It is denied for now: stop and wait. Emil's answer arrives as a note; if he allows it, run the command again."
	b, err := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PermissionRequest", "decision": map[string]any{"behavior": "deny", "message": msg}}})
	if err == nil {
		fmt.Fprintf(out, "%s\n", b)
	}
}

// awaitPromptAnswer waits for the answer to question id, which a hook of session asked. ok is
// false when Emil took the session over, the question closed unanswered, or nobody answered
// before wait ran out: then it closes the question. Emil taking the session over closes it at once.
func awaitPromptAnswer(session string, id int64, wait time.Duration) (q store.Question, ok bool) {
	return awaitPromptAnswerNote(session, id, wait, promptTimeoutNote)
}

// awaitPromptAnswerNote is awaitPromptAnswer with the note a question that timed out closes with.
func awaitPromptAnswerNote(session string, id int64, wait time.Duration, timeoutNote string) (q store.Question, ok bool) {
	deadline := time.Now().Add(wait)
	for {
		time.Sleep(permissionPoll)
		var owner string
		err := withBareStore(func(st *store.Store) (err error) {
			if q, err = st.GetQuestion(id); err == nil {
				owner, _, err = st.SessionOwner(session)
			}
			return err
		})
		switch {
		case err != nil:
		case !q.AnsweredAt.IsZero():
			return q, owner == "desk"
		case !q.Open():
			return q, false
		case owner != "desk":
			_ = withBareStore(func(st *store.Store) error {
				_, err := st.TimeOutQuestion(id, store.EmilsNowNote)
				return err
			})
			return q, false
		case time.Now().After(deadline):
			var closed bool
			err := withBareStore(func(st *store.Store) (err error) {
				closed, err = st.TimeOutQuestion(id, timeoutNote)
				return err
			})
			if err != nil || closed {
				return q, false
			}
		}
	}
}

// writePromptDecision prints a hook's decision for the answer to question id and marks the
// answer delivered; top holds fields beside hookSpecificOutput, such as a reason.
func writePromptDecision(out io.Writer, id int64, specific map[string]any, top map[string]any) {
	m := map[string]any{"hookSpecificOutput": specific}
	for k, v := range top {
		m[k] = v
	}
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	fmt.Fprintf(out, "%s\n", b)
	_ = withBareStore(func(st *store.Store) error { return st.MarkDelivered([]int64{id}) })
}

// permissionDecision is the PermissionRequest decision an answer makes: allow once, allow with
// the prompt's suggested rules kept for the session, or deny with the answer's words.
func permissionDecision(q store.Question, suggestions json.RawMessage) map[string]any {
	label := ""
	if q.AnswerOption > 0 {
		label = q.Answer()
	}
	switch {
	case label == optAllowOnce:
		return map[string]any{"behavior": "allow"}
	case strings.HasPrefix(label, optAllowSession):
		d := map[string]any{"behavior": "allow"}
		if perms := sessionPermissions(suggestions); len(perms) > 0 {
			d["updatedPermissions"] = perms
		}
		return d
	}
	msg := "denied by " + q.AnsweredBy
	if q.AnswerOption == 0 {
		msg = q.AnswerText
	}
	return map[string]any{"behavior": "deny", "message": msg}
}

// sessionPermissions are the permission prompt's suggestions, each kept for this session only.
func sessionPermissions(suggestions json.RawMessage) []map[string]any {
	var list []map[string]any
	if json.Unmarshal(suggestions, &list) != nil {
		return nil
	}
	for _, p := range list {
		p["destination"] = "session"
	}
	return list
}

// permissionRules is what the suggestions would allow, as Claude's settings write it:
// Bash(gh pr:*) for a rule, the folder for an added directory, the mode for a mode change.
func permissionRules(suggestions json.RawMessage) string {
	var list []struct {
		Type  string `json:"type"`
		Mode  string `json:"mode"`
		Rules []struct {
			ToolName    string `json:"toolName"`
			RuleContent string `json:"ruleContent"`
		} `json:"rules"`
		Directories []string `json:"directories"`
	}
	if json.Unmarshal(suggestions, &list) != nil {
		return ""
	}
	var parts []string
	for _, p := range list {
		for _, r := range p.Rules {
			if r.RuleContent != "" {
				parts = append(parts, r.ToolName+"("+r.RuleContent+")")
			} else {
				parts = append(parts, r.ToolName)
			}
		}
		for _, d := range p.Directories {
			parts = append(parts, "files in "+d)
		}
		if p.Mode != "" {
			parts = append(parts, "mode "+p.Mode)
		}
		if len(p.Rules) == 0 && len(p.Directories) == 0 && p.Mode == "" && p.Type != "" {
			parts = append(parts, p.Type)
		}
	}
	return strings.Join(parts, ", ")
}

// isPermission is a question a desk session's permission prompt asked.
func isPermission(q store.Question) bool {
	return q.From == "agent" && q.SessionID != "" && q.AskID == 0 && len(q.Options) > 0 && q.Options[0].Label == optAllowOnce
}

// answerPermission records the answer to a permission question, which the waiting hook passes
// on. The desk answers only Allow once or Deny, only for a session it still owns, and only on
// a tier 1 or 2 track; everything else is Emil's.
func answerPermission(q store.Question, option int, words, by string) (string, error) {
	if option > len(q.Options) {
		return "", fmt.Errorf("%d: %w", option, store.ErrBadOption)
	}
	if by == "desk" {
		if why := deskPermissionRefusal(q, option); why != "" {
			return "", errors.New(why)
		}
	}
	var got store.Question
	if err := withBareStore(func(st *store.Store) (err error) { got, err = st.Decide(q.ID, option, words, by); return err }); err != nil {
		return "", err
	}
	answer := oneLine(got.Answer())
	if by == "desk" && q.Track != "" {
		if err := withStore(func(st *store.Store) error {
			_, err := st.LogDesk(q.Track, "answered", q.Question, "answered "+decisionLabel(q.ID)+": "+answer)
			return err
		}); err != nil {
			return "", fmt.Errorf("answered %s, but could not log it: %w", decisionLabel(q.ID), err)
		}
	}
	return "answered " + decisionLabel(q.ID) + ": " + answer, nil
}

func deskPermissionRefusal(q store.Question, option int) string {
	var owner string
	if err := withBareStore(func(st *store.Store) (err error) { owner, _, err = st.SessionOwner(q.SessionID); return err }); err != nil {
		return err.Error()
	}
	if owner != "desk" {
		return "the session is Emil's now: he answers its prompt himself"
	}
	if option > 0 {
		if l := q.Options[option-1].Label; l != optAllowOnce && l != optDeny {
			return "the desk answers a permission with Allow once or Deny only: " + decisionLabel(q.ID) + " is Emil's"
		}
	}
	if q.Track == "" {
		return "the session has no track, so no tier: " + decisionLabel(q.ID) + " is Emil's"
	}
	v, err := getView(q.Track)
	if err != nil {
		return err.Error()
	}
	if tier := strings.TrimSpace(v.Track.Tier); tier != "1" && tier != "2" {
		return q.Track + " is not tier 1 or 2: " + decisionLabel(q.ID) + " is Emil's"
	}
	return ""
}

// permissionAnswerCmd is tracks permission-answer: Emil's or the desk's answer to a
// permission question, as tracks decide records it. Deny with --text is an answer in words,
// which the session gets as the reason.
func permissionAnswerCmd(args []string, out io.Writer) error {
	pos, fl, err := valueFlags(args, "--text")
	if err != nil || len(pos) != 2 {
		return errors.New(permissionAnswerUsage)
	}
	id, err := questionID(pos[0])
	if err != nil {
		return err
	}
	text := strings.TrimSpace(fl["--text"])
	if text != "" && pos[1] != "deny" {
		return errors.New("refused: --text goes with deny")
	}
	if !storeOn() {
		return errors.New("tracks permission-answer " + needsStore)
	}
	var (
		q      store.Question
		parent string
	)
	if err := withBareStore(func(st *store.Store) (err error) {
		if q, err = st.GetQuestion(id); err == nil {
			_, parent, err = st.SessionOwner(q.SessionID)
		}
		return err
	}); err != nil {
		return fmt.Errorf("%s: %w", decisionLabel(id), err)
	}
	if !isPermission(q) {
		return fmt.Errorf("refused: %s is not a permission prompt: answer it with tracks decide", decisionLabel(id))
	}
	option := slices.IndexFunc(q.Options, func(o store.QOption) bool {
		switch pos[1] {
		case "allow":
			return o.Label == optAllowOnce
		case "session":
			return strings.HasPrefix(o.Label, optAllowSession)
		case "deny":
			return o.Label == optDeny
		}
		return false
	}) + 1
	switch {
	case pos[1] != "allow" && pos[1] != "session" && pos[1] != "deny":
		return errors.New(permissionAnswerUsage)
	case option == 0:
		return fmt.Errorf("refused: %s does not offer %s", decisionLabel(id), pos[1])
	case text != "":
		option = 0
	}
	by := "emil"
	if p := os.Getenv("CLAUDE_CODE_SESSION_ID"); p != "" && p == parent {
		by = "desk"
	}
	status, err := answerQuestion(id, option, text, by, "")
	if err != nil {
		return fmt.Errorf("refused: %w", err)
	}
	fmt.Fprintln(out, status)
	return nil
}
