package tracks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

const (
	permissionWaitEnv = "TRACKS_PERMISSION_WAIT"
	// defaultPermissionWait keeps a prompt answerable in Prism for as long as a session would
	// sit on it: a prompt that times out leaves its session blocked, answerable only by claude
	// attach.
	defaultPermissionWait = 55 * time.Minute
	// permissionHookTimeout is the seconds Claude Code gives tracks permission: past the wait.
	permissionHookTimeout = 3600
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

// deskSendCmd is tracks send to a session the desk started: the text joins the session's held
// note, which is delivered now unless the session waits on a prompt, where a working session
// queues it as typed input, or with now (--now) at once, for a session confirmed stuck.
func deskSendCmd(s store.Session, text string, replace, now bool, out io.Writer) error {
	_, err := deskSend(s, text, replace, now, out)
	return err
}

// deskSend is deskSendCmd that also says whether the text was held for the session's stop or
// the desk's watch rather than delivered now.
func deskSend(s store.Session, text string, replace, now bool, out io.Writer) (held bool, err error) {
	label := sessionLabel(s.Track, s.Name, s.ID)
	from := "emil"
	if p := os.Getenv("CLAUDE_CODE_SESSION_ID"); p != "" && p == s.ParentID {
		from = "desk"
	}
	if s.Owner == "emil" && !emilsHand() {
		return false, fmt.Errorf("refused: %s is Emil's", label)
	}
	var n store.NoteSend
	// A stream session takes a note mid-turn and beside a prompt, which the note can't answer.
	err = withBareStore(func(st *store.Store) (err error) {
		n, err = st.SendNote(s.ID, from, text, replace, now || isStream(s.ID))
		return err
	})
	if errors.Is(err, store.ErrEmils) {
		return false, fmt.Errorf("refused: %s is Emil's", label)
	}
	if errors.Is(err, store.ErrParked) {
		return false, fmt.Errorf("refused: %w", errParkedFor(s.Track, err))
	}
	if err != nil {
		return false, err
	}
	if !n.Deliver {
		fmt.Fprintf(out, "held for %s: it waits on a prompt, so the note goes in when it stops\n", label)
		return true, nil
	}
	if why := holdFor(s, n); !now && why != "" {
		if err := withBareStore(func(st *store.Store) error { return st.ReleaseNote(n.ID) }); err != nil {
			return false, err
		}
		fmt.Fprintf(out, "held for %s: %s, then the watch delivers it\n", label, why)
		return true, nil
	}
	if err := deliverNote(s, n.ID, n.Text); err != nil {
		rerr := withBareStore(func(st *store.Store) error { return st.ReleaseNote(n.ID) })
		return rerr == nil, fmt.Errorf("could not deliver to %s, so the note is held for the desk's watch: %w", label, errors.Join(err, rerr))
	}
	fmt.Fprintf(out, "delivered to %s\n", label)
	return false, nil
}

// deskDropCmd is tracks send --drop: it deletes the session's held note, which a closed or
// gone track leaves failing at every stop.
func deskDropCmd(s store.Session, out io.Writer) error {
	label := sessionLabel(s.Track, s.Name, s.ID)
	var n int
	err := withBareStore(func(st *store.Store) (err error) { n, err = st.DropNote(s.ID); return err })
	if errors.Is(err, store.ErrEmils) {
		return fmt.Errorf("refused: %s is Emil's", label)
	}
	if err != nil {
		return err
	}
	if n == 0 {
		fmt.Fprintf(out, "no held note for %s\n", label)
		return nil
	}
	fmt.Fprintf(out, "dropped the held note for %s\n", label)
	return nil
}

// bgSession is the session the desk started for track, which runs as claude --bg with no Rex
// pane: an answer reaches it as a note, the way tracks send does. ok is false when the desk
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

// noteAnswer gives text to the background session s of track name as tracks send does:
// delivered now, typed into a working session, unless it waits on a prompt, held until it stops then.
// held is true when the text waits; a delivery that failed leaves it held for the desk's watch,
// and failed says why, so the caller can tell that apart from a session that is still working.
func noteAnswer(name string, s store.Session, from, text string) (held bool, failed, err error) {
	var n store.NoteSend
	err = withBareStore(func(st *store.Store) (err error) {
		if s.Owner == "emil" && !emilsHand() {
			return store.ErrEmils
		}
		n, err = st.SendNote(s.ID, from, text, false, isStream(s.ID))
		return err
	})
	if errors.Is(err, store.ErrEmils) {
		return false, nil, fmt.Errorf("%s's session is Emil's now: answer it in claude attach %s", name, shortID(s.ID))
	}
	if err != nil {
		return false, nil, errParkedFor(name, err)
	}
	if !n.Deliver {
		return true, nil, nil
	}
	if holdFor(s, n) != "" {
		return true, nil, withBareStore(func(st *store.Store) error { return st.ReleaseNote(n.ID) })
	}
	if err := deliverNote(s, n.ID, n.Text); err != nil {
		if rerr := withBareStore(func(st *store.Store) error { return st.ReleaseNote(n.ID) }); rerr != nil {
			return false, nil, fmt.Errorf("could not deliver to %s: %w", name, errors.Join(err, rerr))
		}
		return true, err, nil
	}
	return false, nil, nil
}

// withoutDeskEnv is this process's environment without what would make claude, or the
// background service it starts, look like the desk's own session.
func withoutDeskEnv() []string {
	return slices.DeleteFunc(os.Environ(), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return slices.Contains(deskOnlyEnv, k)
	})
}

// deliverNote gives a background session text, note id note (0 for none), as its next prompt: a
// stream session gets it on stdin at once (streamSend); a --bg one has it typed into its running
// process, where a turn in progress queues it as Emil's typing would, so the session never stops
// and its subagents run on; resumed once it stopped. A process that is idle but can't be typed
// into is stopped and resumed as before. Each turn the desk gives a session carries the orders
// in force now, which may have changed since its tracks bind printed them.
func deliverNote(s store.Session, note int64, text string) error {
	text = withOrders(text)
	if isStream(s.ID) {
		return streamSend(s.ID, note, text)
	}
	a, running := runningAgent(s.ID)
	if !running {
		return resumeWith(s, text)
	}
	if a.Kind == "interactive" {
		return typeIntoPane(s, a.PID, text)
	}
	err := typeIntoBg(s, text)
	if err != nil && !errors.Is(err, errDialog) && a.Status == "idle" {
		if rerr := resumeWith(s, text); rerr != nil {
			return errors.Join(err, rerr)
		}
		return nil
	}
	return err
}

// typeIntoPane gives text to a session whose process runs in a terminal, such as a Rex pane
// that resumed it: claude attach can't open it and claude stop can't end it, so the text is
// pasted into the pane of its track's rex_session and Enter pressed, as the pane's answers are.
// A turn in progress queues it; a prompt, an error or an exited agent refuses it, and the
// note stays held for the watch, as it does when the pane's agent is not pid, the session's own
// process: the card's pane may run another Claude, such as Emil's.
func typeIntoPane(s store.Session, pid int, text string) error {
	c, err := loadCard(s.Track)
	if err != nil {
		return fmt.Errorf("it runs in a terminal and %s has no card to find its Rex pane in", s.Track)
	}
	refuse := func(name string, st agentState) string {
		if st.Owner != pid {
			return fmt.Sprintf("%s's Rex pane runs another Claude than session %s", name, shortID(s.ID))
		}
		if st.State == "working" && st.Owner != 0 && !st.Exited {
			return ""
		}
		return refusal(name, st)
	}
	if _, fail := typeInto(s.Track, c.Meta["rex_session"], "", "\x1b[200~"+cleanText(text)+"\x1b[201~", refuse); fail != nil {
		return errors.New(strings.TrimPrefix(fail.status, "Not sent: "))
	}
	return nil
}

// resumeWith wakes a background session with prompt: claude stop, then claude --bg --resume
// with no other flag, since any other flag starts a copy of the session; -- keeps a prompt that
// starts with - from reading as a flag.
func resumeWith(s store.Session, prompt string) error {
	if isStream(s.ID) {
		return streamSend(s.ID, 0, prompt)
	}
	ctx, cancel := context.WithTimeout(context.Background(), bgTimeout)
	defer cancel()
	run := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "claude", args...)
		if s.Cwd != "" {
			cmd.Dir = s.Cwd
		}
		cmd.Env = withoutDeskEnv()
		b, err := cmd.CombinedOutput()
		if err != nil {
			if msg := oneLine(string(b)); msg != "" {
				return b, fmt.Errorf("claude %s: %s", args[0], msg)
			}
			return b, fmt.Errorf("claude %s: %w", args[0], err)
		}
		return b, nil
	}
	if _, err := run("stop", shortID(s.ID)); err != nil && s.Host != "stopped" {
		return err
	}
	// claude --resume of a session whose process still runs starts a copy of it under a new
	// id, which gets the note instead (EMI-426: as-1701's 15:08 note went to a copy).
	if err := awaitExit(s.ID); err != nil {
		return err
	}
	b, err := run("--bg", "--resume", s.ID, "--", prompt)
	if err != nil {
		return err
	}
	if m := backgrounded.FindSubmatch(b); m != nil && string(m[1]) != shortID(s.ID) {
		_, _ = run("stop", string(m[1]))
		return fmt.Errorf("claude resumed a copy %s instead of the session, so it was stopped", m[1])
	}
	return nil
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

// deliverHeld delivers the held notes of the desk's sessions that stopped working, once per
// note per watch: a note whose delivery failed stays held for the next watch or send. A
// session that reached a milestone with more left goes on in a fresh session, which gets the
// note at its first stop (freshDue); one past trackCompactAt is compacted first, and its note
// waits until that is done.
func deliverHeld(seen map[string]deskSeen) ([]string, error) {
	var lines []string
	var dropped int
	if err := withBareStore(func(st *store.Store) (err error) { dropped, err = st.DropClosedNotes(); return err }); err != nil {
		return nil, err
	}
	if dropped > 0 {
		lines = append(lines, fmt.Sprintf("dropped %d held note(s) of closed tracks", dropped))
	}
	var notes []store.HeldNote
	if err := withBareStore(func(st *store.Store) (err error) { notes, err = st.DeliverableNotes(); return err }); err != nil {
		return nil, err
	}
	for _, n := range notes {
		// Keyed on the session too: a note freshStart moved to a fresh session is a new delivery
		// there, not one this watch already tried (it sat held until another send pushed it).
		key := "note:" + strconv.FormatInt(n.ID, 10) + ":" + n.Session.ID
		if _, tried := seen[key]; tried {
			continue
		}
		label := sessionLabel(n.Session.Track, n.Session.Name, n.Session.ID)
		running, ended := compactState(n.Session.ID)
		if running {
			continue
		}
		if next, ok := replacement(n.Session); ok {
			// The track went on in a fresh session: resuming this one would put a second
			// session on the track (EMI-527), so its note goes to the new one.
			if err := withBareStore(func(st *store.Store) error { return st.MoveNote(n.ID, next) }); err == nil {
				lines = append(lines, "moved a note of "+label+" to its fresh session "+shortID(next))
			}
			continue
		}
		if freshDue(n.Session) {
			var took bool
			if err := withBareStore(func(st *store.Store) (err error) { took, err = st.ClaimNote(n.ID); return err }); err != nil || !took {
				continue
			}
			seen[key] = deskSeen{status: "fresh"}
			lines = append(lines, freshStart(n.Session, n.ID, n.Text))
			continue
		}
		if tokens, _ := transcriptContext(n.Session.ID); n.Session.Owner != "emil" && !ended && tokens >= trackCompactAt && !isStream(n.Session.ID) {
			err := compactSession(n.Session)
			if err == nil {
				lines = append(lines, fmt.Sprintf("compacting %s's context (%dk tokens) before its note", label, tokens/1000))
				continue
			}
			lines = append(lines, "could not compact "+label+"'s context, so its note goes in as it is: "+oneLine(err.Error()))
		}
		var took bool
		if err := withBareStore(func(st *store.Store) (err error) { took, err = st.ClaimNote(n.ID); return err }); err != nil || !took {
			continue
		}
		if err := deliverNote(n.Session, n.ID, n.Text); err != nil {
			seen[key] = deskSeen{status: "failed"}
			rerr := withBareStore(func(st *store.Store) error { return st.ReleaseNote(n.ID) })
			lines = append(lines, "could not deliver note to "+label+", it stays held: "+oneLine(errors.Join(err, rerr).Error()))
			continue
		}
		lines = append(lines, deliveredNote+label)
	}
	return lines, nil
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
// question and prints nothing, so the session's own prompt stays for claude attach. It never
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
		// Before the rules: an allow without answers would leave its picker for claude attach.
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
	wait, timeoutNote := permissionWait(), "timed out: answer with claude attach "+shortID(h.SessionID)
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
// reaches the session as his note (EMI-549).
func timedOutPermission(out io.Writer, session, question string) {
	track := sessionTrack(session)
	if track == "" {
		return
	}
	ask := "Permission timed out, the session was told to wait: " + question + " Answer allow to let it go on, or say what to do instead."
	if withBareStore(func(st *store.Store) error { return st.AddAsk(track, ask) }) != nil {
		return // no ask, so leave the prompt itself for claude attach
	}
	msg := "Nobody answered this permission prompt in time. It is denied for now: stop and wait. Emil's answer arrives as a note; if he allows it, run the command again."
	b, err := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PermissionRequest", "decision": map[string]any{"behavior": "deny", "message": msg}}})
	if err == nil {
		fmt.Fprintf(out, "%s\n", b)
	}
}

// awaitPromptAnswer waits for the answer to question id, which a hook of session asked. ok is
// false when Emil took the session over, the question closed unanswered, or nobody answered
// before wait ran out: then it closes the question, so the session's own prompt stays for
// claude attach. Emil taking the session over closes it at once.
func awaitPromptAnswer(session string, id int64, wait time.Duration) (q store.Question, ok bool) {
	return awaitPromptAnswerNote(session, id, wait, "timed out: answer with claude attach "+shortID(session))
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
