package tracks

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

const (
	sendUsage = "usage: tracks send TARGET \"text\" [--replace] [--now]\n       tracks send TARGET --drop"
	waitUsage = "usage: tracks wait --all [--follow] [--timeout D] [--idle D]\n       tracks wait --desk [--follow] [--timeout D]"

	needsStore   = "needs tracks.db: run tracks migrate first"
	maxWaitMsg   = 200
	exitTimedOut = exitCode(2)
)

// A track starts on Opus at medium effort unless the desk passes a model:
// Sonnet is for easy, well-specified work (EMI-449).
const (
	defaultModel  = "opus"
	defaultEffort = "medium"
)

// modelArgs is the claude flags for a model, the default when none is named. Haiku takes no effort.
func modelArgs(model string) []string {
	if model == "" {
		model = defaultModel
	}
	if model == "haiku" {
		return []string{"--model", model}
	}
	return []string{"--model", model, "--effort", defaultEffort}
}

var (
	startModels = []string{"sonnet", "opus", "haiku"}
	// startModes are the modes a track can start in: waiting is not chosen (EMI-423).
	startModes = []string{"focus", "background", "parked"}
)

// deskMessage is what tracks send types in front of the desk's text. The hook counts such a
// prompt as the system's, not Emil's: it never marks asks seen or answered.
var deskMessage = regexp.MustCompile(`^\[desk\] `)

// valueFlags splits args into positionals and the value flags in want (--f V or --f=V).
func valueFlags(args []string, want ...string) (pos []string, flags map[string]string, err error) {
	flags = map[string]string{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, val, hasVal := strings.Cut(a, "=")
		if !strings.HasPrefix(a, "--") {
			pos = append(pos, a)
			continue
		}
		if !slices.Contains(want, name) {
			return nil, nil, fmt.Errorf("unknown flag %s", name)
		}
		if _, dup := flags[name]; dup {
			return nil, nil, fmt.Errorf("%s is given twice", name)
		}
		if !hasVal {
			if i+1 >= len(args) {
				return nil, nil, fmt.Errorf("%s needs a value", name)
			}
			i++
			val = args[i]
		}
		flags[name] = val
	}
	return pos, flags, nil
}

// getView reads the live-or-closed track name points to, with the reason it cannot be used as
// a card when it is missing, closed or renamed away.
func getView(name string) (store.View, error) {
	var v store.View
	err := withStore(func(st *store.Store) (err error) {
		v, err = st.Get(name)
		return err
	})
	switch {
	case errors.Is(err, store.ErrNoTrack):
		return v, fmt.Errorf("no card for %s", name)
	case err != nil:
		return v, err
	case v.Closed:
		return v, fmt.Errorf("%s is closed", name)
	case v.RenamedTo != "":
		return v, fmt.Errorf("%s was renamed to %s", name, v.RenamedTo)
	}
	return v, nil
}

// sendCmd is tracks send: a note to a session the desk started (deskSendCmd), else [desk] text
// typed into any open track's agent by the desk, only while Rex says the agent is idle or done.
func sendCmd(args []string, out io.Writer) error {
	replace, now, drop := slices.Contains(args, "--replace"), slices.Contains(args, "--now"), slices.Contains(args, "--drop")
	args = slices.DeleteFunc(slices.Clone(args), func(a string) bool { return a == "--replace" || a == "--now" || a == "--drop" })
	if drop {
		if replace || now || len(args) != 1 || !storeOn() {
			return errors.New(sendUsage)
		}
		s, ok, err := deskTarget(args[0])
		switch {
		case err != nil:
			return err
		case !ok:
			return fmt.Errorf("no session the desk started matches %q", args[0])
		}
		return deskDropCmd(s, out)
	}
	pos, _, err := valueFlags(args)
	if err != nil || len(pos) != 2 {
		return errors.New(sendUsage)
	}
	if storeOn() {
		s, ok, err := deskTarget(pos[0])
		if err != nil {
			return err
		}
		if ok {
			text := strings.TrimSpace(pos[1])
			if text == "" {
				return errors.New("refused: the text is empty")
			}
			return deskSendCmd(s, text, replace, now, out)
		}
	}
	if replace || now {
		return errors.New("refused: --replace and --now are for a session the desk started")
	}
	child, text := pos[0], sanitizeAnswer(pos[1])
	switch {
	case !validName.MatchString(child):
		return fmt.Errorf("not a track name: %q", child)
	case text == "":
		return errors.New("refused: the text is empty")
	case !storeOn():
		return errors.New("tracks send " + needsStore)
	}
	caller := callerSession()
	deskSess, err := deskSessionNow()
	if err != nil {
		return err
	}
	if caller == "" || caller != deskSess {
		return errors.New("refused: only the desk may send to a track")
	}
	why := deskCallerRefusal(deskSess, caller)
	if why == "" {
		why = deskSendRefusal(child, deskSess)
	}
	if why != "" {
		return errors.New("refused: " + why)
	}
	c, err := loadCard(child)
	if err != nil {
		return fmt.Errorf("refused: no card for %s", child)
	}
	hint := ""
	if sess := c.Meta["rex_session"]; sess != "" {
		hint = agentBlock(readEvents(), sess)
	}
	_, fail := typeIntoAgent(child, c.Meta["rex_session"], hint, deskMark+text)
	if fail != nil {
		return errors.New(fail.status)
	}
	fmt.Fprintf(out, "sent to %s\n", child)
	return nil
}

var (
	waitPoll = rexEvery
	// waitState is where wait reads an agent's state; tests replace it with a fake.
	waitState = func(sess, hint string) rexResult { return fetchSession(sess, hint, "") }
)

// seenState is what wait last saw of a track.
type seenState struct {
	state string
	// at and owner identify the report behind a done, blocked or error state, so a whole turn
	// that began and ended between two polls still shows as a new report.
	at    time.Time
	owner int
	asks  map[int64]bool
	// kind and msg come with state; answered is whether Rex has answered about this thread, so
	// an empty state means its agent is gone rather than not looked at yet.
	kind, msg string
	answered  bool
}

// oneLine makes agent-written text one short line to read.
func oneLine(s string) string {
	s = strings.Join(strings.Fields(cleanText(s)), " ")
	if r := []rune(s); len(r) > maxWaitMsg {
		s = string(r[:maxWaitMsg]) + "…"
	}
	return s
}

// waitCmd is tracks wait --all or --desk: it blocks until a track changes and prints a line
// per change; exit 2 on timeout.
func waitCmd(args []string, out, errw io.Writer) error {
	if i := slices.Index(args, "--all"); i >= 0 {
		return waitAllCmd(slices.Delete(slices.Clone(args), i, i+1), out, errw)
	}
	if i := slices.Index(args, "--desk"); i >= 0 {
		return waitDeskCmd(slices.Delete(slices.Clone(args), i, i+1), out, errw)
	}
	return errors.New(waitUsage)
}

// durationFlag is the value of flag as a positive duration, zero when it is not given.
func durationFlag(fl map[string]string, flag string) (time.Duration, error) {
	v, ok := fl[flag]
	if !ok {
		return 0, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s is a duration such as 90s or 30m: %q", flag, v)
	}
	return d, nil
}

// pollCards reads every card once and returns the changes since the last poll. The first poll
// only records what is there; a track that appears later starts from nothing.
func pollCards(threads []*Card, seen map[string]*seenState, blocks map[string]string, first bool) ([]string, error) {
	var lines []string
	var evs []Event
	// A thread that dropped out was closed, or renamed: a renamed one carries on under its new name.
	for _, name := range slices.Sorted(maps.Keys(seen)) {
		if slices.ContainsFunc(threads, func(c *Card) bool { return c.Name == name }) {
			continue
		}
		var v store.View
		err := withStore(func(st *store.Store) (err error) {
			v, err = st.Get(name)
			return err
		})
		switch {
		case err == nil && v.RenamedTo != "":
			seen[v.RenamedTo] = seen[name]
		case errors.Is(err, store.ErrNoTrack), err == nil && v.Closed:
			lines = append(lines, name+" closed")
		default:
			continue // not readable now: look again next poll
		}
		delete(seen, name)
	}
	for _, c := range threads {
		s := seen[c.Name]
		if s == nil {
			s = &seenState{asks: map[int64]bool{}}
			seen[c.Name] = s
		}
		state, msg, at, owner, kind, answered := s.state, s.msg, s.at, s.owner, s.kind, s.answered
		if sess := c.Meta["rex_session"]; sess != "" {
			hint := blocks[sess]
			if hint == "" {
				if evs == nil {
					evs = readEvents()
				}
				hint = agentBlock(evs, sess)
			}
			if r := waitState(sess, hint); !r.failed {
				state, msg, at, owner, kind, answered = "", "", time.Time{}, 0, "", true
				if r.found && !r.state.Exited {
					state, msg, at, owner, kind = r.state.State, r.state.Msg, r.state.At, r.state.Owner, r.state.Kind
					if msg == "" {
						msg = r.state.Kind
					}
					blocks[sess] = r.block
				}
			}
		}
		reportable := state == "done" || state == "blocked" || state == "error"
		switch {
		case state == "" && s.state != "":
			lines = append(lines, c.Name+" exited: its agent is gone")
		case reportable && (state != s.state || at.After(s.at) || owner != s.owner):
			if msg = oneLine(msg); msg == "" {
				msg = "no message"
			}
			lines = append(lines, fmt.Sprintf("%s %s: %s", c.Name, state, msg))
		}
		s.state, s.at, s.owner, s.kind, s.msg, s.answered = state, at, owner, kind, msg, answered
		for i, a := range c.askList() {
			if i >= len(c.askIDs) || s.asks[c.askIDs[i]] {
				continue
			}
			s.asks[c.askIDs[i]] = true
			lines = append(lines, fmt.Sprintf("%s ask: %s", c.Name, oneLine(a.text)))
		}
	}
	if first {
		return nil, nil
	}
	return lines, nil
}
