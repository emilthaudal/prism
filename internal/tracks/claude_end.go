package tracks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

// Prism ends the Claude background sessions it is done with, so the agents list shows only
// live work (EMI-520). Closing a track ends its desk-started sessions; tracks close --sweep
// finds the ones left from earlier closes and the /compact copies, and the desk's watch runs
// that sweep on a schedule once Emil approved its first real run.
//
// A session is ended only when all of these hold: it is a background session; the desk
// started it and Emil has not taken it over (owner desk), or it is a /compact copy no track
// names; its track is closed; it is neither the desk's own session nor the one running the
// command; and its process has exited, or sits idle between turns with no prompt waiting and
// no subagent working. Ending is claude stop, then claude rm, which keeps the conversation
// (claude --resume still lists it) and refuses a worktree with unpushed work.

// compactName is the name claude --bg gives a session started with Prism's /compact prompt
// when it made a copy instead of resuming the session.
const compactName = compactPrompt

// agentsAllTimeout bounds claude agents --json --all, which lists finished sessions too.
var agentsAllTimeout = 10 * time.Second

// claudeAgentsAll is claude agents --json --all: every session, finished ones included.
var claudeAgentsAll = func() ([]claudeAgent, error) {
	ctx, cancel := context.WithTimeout(context.Background(), agentsAllTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "claude", "agents", "--json", "--all").Output()
	if err != nil {
		return nil, fmt.Errorf("claude agents --json --all: %w", err)
	}
	var list []claudeAgent
	return list, json.Unmarshal(out, &list)
}

// claudeTarget is a background session the cleanup looked at.
type claudeTarget struct {
	Agent claudeAgent
	Track string
	// Why it stays, "" when it may be ended.
	Why string
}

func (t claudeTarget) short() string {
	if t.Agent.ID != "" {
		return t.Agent.ID
	}
	return shortID(t.Agent.SessionID)
}

func (t claudeTarget) label() string {
	name := t.Track
	if name == "" {
		name = t.Agent.Name
	}
	state := "exited"
	if t.Agent.PID != 0 {
		state = "idle"
	}
	return fmt.Sprintf("%s %s (%s)", t.short(), name, state)
}

// claudeKeep says why background session a must stay, "" when Prism may end it. row is its
// store row (ok false when the store has none), closed whether row's track is closed, working
// its subagents still running, self the session running the command, desk the desk's own.
func claudeKeep(a claudeAgent, row store.Session, ok, closed bool, working int, self, desk string) string {
	switch {
	case a.Kind != "background":
		return "it is not a background session"
	case a.SessionID == "" || !claudeSessionID.MatchString(a.SessionID):
		return "it has no session id"
	case a.SessionID == self:
		return "it runs this command"
	case desk != "" && a.SessionID == desk:
		return "it is the desk's own session"
	}
	stray := a.Name == compactName && (!ok || row.Track == "" && row.Owner != "desk")
	if !stray {
		switch {
		case !ok:
			return "Prism did not start it"
		case row.Owner != "desk":
			return "it is Emil's"
		case !closed:
			return "its track is open"
		}
	}
	if a.PID == 0 {
		return ""
	}
	switch {
	case a.State == "working" || a.State == "blocked":
		return "the agents list says it is " + a.State
	case a.Status != "idle":
		if a.Status == "" {
			return "its process reports no status"
		}
		return "it is " + a.Status
	case ok && row.Status == "working":
		return "its turn is still running"
	case ok && row.Status == "blocked":
		return "it waits on a prompt"
	case working > 0:
		return "it waits on " + plural(working, "subagent")
	}
	return ""
}

// claudeTargets reads the agents list and the store and judges every background session the
// store or a /compact name ties to Prism; only names, when set, restricts it to those tracks'.
func claudeTargets(only map[string]bool) ([]claudeTarget, error) {
	agents, err := claudeAgentsAll()
	if err != nil {
		return nil, err
	}
	var (
		all, closed []store.Session
		working     map[string]int
		desk        string
	)
	err = withBareStore(func(st *store.Store) (err error) {
		if all, err = st.AllSessions(); err != nil {
			return err
		}
		if closed, err = st.ClosedTrackSessions(); err != nil {
			return err
		}
		if working, err = workingAgents(st); err != nil {
			return err
		}
		desk, err = st.DeskClaude()
		return err
	})
	if err != nil {
		return nil, err
	}
	rows := map[string]store.Session{}
	for _, s := range all {
		rows[s.ID] = s
	}
	isClosed := map[string]bool{}
	for _, s := range closed {
		isClosed[s.ID] = true
	}
	self := os.Getenv("CLAUDE_CODE_SESSION_ID")
	var out []claudeTarget
	for _, a := range agents {
		row, ok := rows[a.SessionID]
		if only != nil && (!ok || !only[row.Track]) {
			continue
		}
		if !ok && a.Name != compactName || a.Kind != "background" {
			continue // not Prism's: left out of the report altogether
		}
		out = append(out, claudeTarget{Agent: a, Track: row.Track,
			Why: claudeKeep(a, row, ok, isClosed[a.SessionID], working[a.SessionID], self, desk)})
	}
	return out, nil
}

// stopWaitEnd bounds one claude stop or claude rm.
var stopWaitEnd = 30 * time.Second

// runClaude runs claude with args, its own words in the error when it fails.
var runClaude = func(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), stopWaitEnd)
	defer cancel()
	cmd := exec.CommandContext(ctx, "claude", args...)
	cmd.Env = withoutDeskEnv()
	b, err := cmd.CombinedOutput()
	if err != nil {
		if msg := oneLine(string(b)); msg != "" {
			return fmt.Errorf("claude %s: %s", args[0], msg)
		}
		return fmt.Errorf("claude %s: %w", args[0], err)
	}
	return nil
}

// endClaude ends one background session: claude stop while its process runs, then claude rm.
func endClaude(t claudeTarget) error {
	// Judge it again right before acting: a sweep of many sessions takes minutes, and Emil
	// may have attached to one meanwhile.
	again, err := claudeTargets(nil)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(again, func(x claudeTarget) bool { return x.Agent.SessionID == t.Agent.SessionID })
	switch {
	case i < 0:
		return errors.New("it is no longer listed as Prism's")
	case again[i].Why != "":
		return errors.New(again[i].Why)
	}
	t = again[i]
	if t.Agent.PID != 0 {
		if err := runClaude("stop", t.short()); err != nil {
			return err
		}
		if err := awaitExit(t.Agent.SessionID); err != nil {
			return err
		}
	}
	return runClaude("rm", t.short())
}

// endTrackClaude ends the Claude sessions of track name, which was just closed, and says what
// it did for the close's note; "" when the track had none. The track's own agent closing it is
// mid-turn, so its session ends from a waiter once that turn is over.
func endTrackClaude(name string) string {
	if !storeOn() {
		return ""
	}
	var has bool
	err := withBareStore(func(st *store.Store) error {
		all, err := st.AllSessions()
		for _, s := range all {
			has = has || s.Track == name && (s.Host == "background" || s.Owner == "desk")
		}
		return err
	})
	if err != nil || !has {
		return "" // no background session ever ran on it: nothing to ask claude about
	}
	targets, err := claudeTargets(map[string]bool{name: true})
	if err != nil {
		return "could not read its Claude sessions: " + err.Error()
	}
	self := os.Getenv("CLAUDE_CODE_SESSION_ID")
	var ended int
	var notes []string
	for _, t := range targets {
		switch {
		case t.Agent.SessionID == self:
			if err := startClaudeEndWhenIdle(self); err != nil {
				notes = append(notes, "could not wait for its own Claude session: "+err.Error())
			} else {
				notes = append(notes, "its Claude session ends once its turn is over")
			}
		case t.Why != "":
			notes = append(notes, "kept Claude session "+t.short()+": "+t.Why)
		default:
			if err := endClaude(t); err != nil {
				notes = append(notes, "kept Claude session "+t.short()+": "+err.Error())
			} else {
				ended++
			}
		}
	}
	if ended > 0 {
		notes = append([]string{"ended " + plural(ended, "Claude session")}, notes...)
	}
	return strings.Join(notes, "; ")
}

// startClaudeEndWhenIdle starts `tracks close --end-claude-when-idle ID` in its own process
// session, so it outlives the agent that ran the close. It is a test seam.
var startClaudeEndWhenIdle = func(id string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "close", "--end-claude-when-idle", id)
	cmd.Env = withoutDeskEnv()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// endClaudeWhenIdle ends background session id once two polls in a row find it may be ended
// (claudeKeep), so a gap between two tool calls is not taken for the end of the turn. It gives
// up after endWait; the scheduled sweep then finds the session.
func endClaudeWhenIdle(id string) error {
	if !claudeSessionID.MatchString(id) {
		return fmt.Errorf("not a session id: %q", id)
	}
	// The waiter is not the session it waits for.
	os.Unsetenv("CLAUDE_CODE_SESSION_ID")
	calm := 0
	for deadline := time.Now().Round(0).Add(endWait); time.Now().Round(0).Before(deadline); {
		time.Sleep(endPoll)
		targets, err := claudeTargets(nil)
		if err != nil {
			calm = 0
			continue
		}
		var t *claudeTarget
		for i := range targets {
			if targets[i].Agent.SessionID == id {
				t = &targets[i]
			}
		}
		switch {
		case t == nil:
			return nil // gone, or no longer Prism's
		case t.Why != "":
			calm = 0
			continue
		}
		if calm++; calm < 2 {
			continue
		}
		return endClaude(*t)
	}
	return nil
}

// sweepClaude reports the Claude sessions Prism is done with and, with yes, ends them.
func sweepClaude(out io.Writer, yes bool) error {
	targets, err := claudeTargets(nil)
	if err != nil {
		// The Rex sweep before it did its work; this only says the Claude half could not run.
		fmt.Fprintf(out, "could not list Claude sessions: %v\n", err)
		return nil
	}
	var end []claudeTarget
	kept := map[string]int{}
	for _, t := range targets {
		if t.Why == "" {
			end = append(end, t)
		} else {
			kept[t.Why]++
		}
	}
	if !yes {
		fmt.Fprintf(out, "would end %s (dry run: tracks close --sweep --yes ends them and turns on the hourly sweep):\n", plural(len(end), "Claude session"))
		for _, t := range end {
			fmt.Fprintf(out, "  %s\n", t.label())
		}
	} else {
		n := 0
		for _, t := range end {
			if err := endClaude(t); err != nil {
				fmt.Fprintf(out, "kept %s: %v\n", t.label(), err)
				continue
			}
			fmt.Fprintf(out, "ended %s\n", t.label())
			n++
		}
		fmt.Fprintf(out, "ended %d of %s\n", n, plural(len(end), "Claude session"))
		if err := os.WriteFile(claudeSweepOn(), []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o644); err != nil {
			fmt.Fprintf(out, "could not turn on the hourly sweep: %v\n", err)
		}
	}
	whys := make([]string, 0, len(kept))
	for w := range kept {
		whys = append(whys, w)
	}
	sort.Strings(whys)
	for _, w := range whys {
		fmt.Fprintf(out, "kept %d: %s\n", kept[w], w)
	}
	return nil
}

// claudeSweepOn is the file whose presence lets the desk's watch sweep on its own: the first
// real sweep writes it, after Emil saw the dry run.
func claudeSweepOn() string { return filepath.Join(home(), "claude-sweep.on") }

// claudeSweepEvery is how often the desk's watch sweeps Claude sessions.
var claudeSweepEvery = time.Hour

var claudeSweepMu struct {
	sync.Mutex
	last    time.Time
	running bool
}

// claudeSweepDue starts a sweep in the background at most once per claudeSweepEvery, while
// the hourly sweep is on. It never blocks the watch.
func claudeSweepDue() {
	if !watchReaps {
		return
	}
	if _, err := os.Stat(claudeSweepOn()); err != nil {
		return
	}
	claudeSweepMu.Lock()
	if claudeSweepMu.running || time.Since(claudeSweepMu.last) < claudeSweepEvery {
		claudeSweepMu.Unlock()
		return
	}
	claudeSweepMu.last, claudeSweepMu.running = time.Now(), true
	claudeSweepMu.Unlock()
	go func() {
		defer func() {
			claudeSweepMu.Lock()
			claudeSweepMu.running = false
			claudeSweepMu.Unlock()
		}()
		_ = sweepClaude(io.Discard, true)
	}()
}
