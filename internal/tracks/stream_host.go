package tracks

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/emilthaudal/prism/internal/store"
	"github.com/emilthaudal/prism/internal/streamrun"
)

// prism server hosts the desk's sessions as stream-json processes (stream_runner.go), modelled on
// Superego's Claude Agent threads: one process per session while it is in use, closed after a few
// idle minutes and resumed by the next message, with the session id the only state kept. A server
// restart ends the processes; a turn it cut off is marked interrupted, never replayed. Emil takes
// a session over by opening it in Rex, which stops the process and runs claude --resume in a pane,
// and hands it back when that claude ends.

const (
	// interruptedWhy is a session whose turn a prism server restart cut off.
	interruptedWhy = "interrupted: send again"
	// rexTerminal is a session Emil opened when Rex was not there: he runs claude --resume himself.
	rexTerminal = "terminal"
	// rexOpening holds a session while Open in Rex stops its process, so no note resumes it.
	rexOpening = "opening"
)

var (
	// streamIdle is how long a session's process waits between turns before it closes.
	streamIdle = 5 * time.Minute
	// streamTick is how often the host looks for idle processes and Rex panes that ended.
	streamTick = 5 * time.Second
	// streamCloseWait is how long a closing process gets to end its turn before it is stopped.
	streamCloseWait = 10 * time.Second
)

// streams is prism server's stream host; nil in any other process, which asks serve instead.
var streams *streamHost

// errNoServe is a stream call with no prism server to take it.
var errNoServe = errors.New("prism server is not running")

// errNotStream is a session the stream runner does not host.
var errNotStream = errors.New("not a stream session")

// streamRecord is what the host keeps of a session across restarts: how to resume it, and the
// Rex session Emil has it open in.
type streamRecord struct {
	ID     string    `json:"id"`
	Track  string    `json:"track"`
	Dir    string    `json:"dir"`
	Model  string    `json:"model,omitempty"`
	Parent string    `json:"parent,omitempty"`
	Rex    string    `json:"rex,omitempty"`
	RexAt  time.Time `json:"rex_at,omitzero"`
	// PID is the process last started for it, ended on the next server start if it outlived a crash.
	PID int `json:"pid,omitempty"`
}

func streamPath(id string) string { return filepath.Join(home(), "streams", id+".json") }

func readStream(id string) (streamRecord, bool) {
	var r streamRecord
	if !claudeSessionID.MatchString(id) {
		return r, false
	}
	b, err := os.ReadFile(streamPath(id))
	if err != nil || json.Unmarshal(b, &r) != nil {
		return r, false
	}
	return r, true
}

// isStream is whether the stream runner hosts session id.
func isStream(id string) bool {
	_, ok := readStream(id)
	return ok
}

func writeStream(r streamRecord) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(streamPath(r.ID)), 0o755); err != nil {
		return err
	}
	return writeAtomic(streamPath(r.ID), append(b, '\n'))
}

func streamRecords() []streamRecord {
	files, _ := filepath.Glob(filepath.Join(home(), "streams", "*.json"))
	var out []streamRecord
	for _, f := range files {
		if r, ok := readStream(strings.TrimSuffix(filepath.Base(f), ".json")); ok {
			out = append(out, r)
		}
	}
	return out
}

type streamProc struct {
	sess *streamrun.Session
	b    *streamBridge
}

// newStreamID is a new stream session's id (tests number them).
var newStreamID = newUUID

// streamHost runs the stream sessions of prism server.
type streamHost struct {
	ctx    context.Context
	cancel context.CancelFunc
	logf   func(string, ...any)
	// notify tells the desk something, as an event of its watch would.
	notify func(string)

	mu sync.Mutex
	// moving is held through Open in Rex and Hand Back, so neither runs twice at once; pulling
	// through a pull, so no row goes out twice.
	moving  sync.Mutex
	pulling sync.Mutex
	procs   map[string]*streamProc
	closing bool
	wg      sync.WaitGroup

	// claude, args and env start each process (tests); the rest reach Rex and Claude's agents list.
	claude    string
	args, env []string
	openPane  func(label, dir, id, prompt string) (string, error)
	paneAlive func(rex string) (alive, known bool)
	closePane func(rex string) error
	// running is whether a claude process other than the host's runs session id.
	running   func(id string) bool
	awaitExit func(id string) error
	// resumeRunning says whether a claude --resume of the session runs anywhere (a Rex pane's).
	resumeRunning func(id string) bool
}

func newStreamHost(logf func(string, ...any), notify func(string)) *streamHost {
	ctx, cancel := context.WithCancel(context.Background())
	return &streamHost{ctx: ctx, cancel: cancel, logf: logf, notify: notify, procs: map[string]*streamProc{},
		openPane: openRexPane, paneAlive: rexSessionAlive, closePane: killRexSession,
		running: func(id string) bool { _, ok := runningAgent(id); return ok }, awaitExit: awaitExit,
		resumeRunning: resumeRunning}
}

// launch starts a process for rec: a new session with prompt, or rec's resumed. Callers hold h.mu.
func (h *streamHost) launch(rec streamRecord, prompt string, resume bool) (*streamProc, error) {
	if h.closing {
		return nil, errors.New("prism server is stopping")
	}
	if h.procs[rec.ID] != nil {
		return nil, errors.New("its process already runs")
	}
	st := streamStart{Track: rec.Track, Dir: rec.Dir, Parent: rec.Parent, Model: rec.Model, Prompt: prompt, ID: rec.ID, Claude: h.claude, Args: h.args, Env: h.env}
	if resume {
		st.Resume = rec.ID
		// A session that moved into a worktree resumes there, where Claude Code keeps it.
		if d := sessionDir(rec.ID); d != "" && d != rec.Dir {
			rec.Dir, st.Dir = d, d
			_ = writeStream(rec)
		}
	}
	sess, b, err := startStreamSession(h.ctx, st)
	if err != nil {
		return nil, err
	}
	p := &streamProc{sess, b}
	h.procs[rec.ID] = p
	if cur, ok := readStream(rec.ID); ok {
		cur.PID = sess.PID()
		if err := writeStream(cur); err != nil {
			h.logf("recording %s's process: %v", shortID(rec.ID), err)
		}
	}
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		_ = sess.Wait()
		b.exited()
		h.mu.Lock()
		if h.procs[rec.ID] == p {
			delete(h.procs, rec.ID)
		}
		h.mu.Unlock()
	}()
	return p, nil
}

// start starts a new session on track, owned by the desk session parent. The rows the track's
// earlier sessions never took in are its own now (store.StartDeskSession); the next pull sends them.
func (h *streamHost) start(track, dir, model, parent, prompt string) (string, error) {
	rec := streamRecord{ID: newStreamID(), Track: track, Dir: dir, Model: model, Parent: parent}
	if err := writeStream(rec); err != nil {
		return "", err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, err := h.launch(rec, prompt, false); err != nil {
		os.Remove(streamPath(rec.ID))
		return "", err
	}
	return rec.ID, nil
}

// writing is whether a row written to one of the host's sessions waits for its echo.
func (h *streamHost) writing() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, p := range h.procs {
		p.b.mu.Lock()
		n := len(p.b.notes)
		p.b.mu.Unlock()
		if n > 0 {
			return true
		}
	}
	return false
}

// ensure is session id's running process, resumed when it has none.
func (h *streamHost) ensure(id string) (*streamProc, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if p := h.procs[id]; p != nil {
		return p, nil
	}
	rec, ok := readStream(id)
	switch {
	case !ok:
		return nil, errNotStream
	case rec.Rex != "":
		return nil, errors.New("Emil has it open in Rex")
	}
	return h.launch(rec, "", true)
}

// pull is the one way anything reaches a session the desk runs: it sends the rows past the
// session's cursor that are not on their way yet, whatever the session is doing, resuming its
// process when it has none. The cursor moves when the session echoes a row (streamBridge.echoed),
// so a row cut off by a restart goes out again and an echoed one never does. A session between
// turns that reached a milestone goes on in a fresh session instead, which takes the rows over.
func (h *streamHost) pull(id string) error {
	h.pulling.Lock()
	defer h.pulling.Unlock()
	return h.pullLocked(id)
}

// pullLocked is pull for a caller that holds h.pulling.
func (h *streamHost) pullLocked(id string) error {
	rec, ok := readStream(id)
	switch {
	case !ok:
		return errNotStream
	case rec.Rex != "":
		return nil // Emil has it in Rex; its rows wait for him to hand it back
	}
	var rows []store.Message
	if err := withBareStore(func(st *store.Store) (err error) { rows, err = st.Pending(id); return err }); err != nil {
		return err
	}
	h.mu.Lock()
	p := h.procs[id]
	h.mu.Unlock()
	if p != nil {
		rows = slices.DeleteFunc(rows, func(m store.Message) bool { return p.b.inFlight(m.ID) })
	}
	if len(rows) == 0 {
		return nil
	}
	if p == nil || !p.b.busy() {
		// What Emil just agreed in a discussion is only in this session's own conversation.
		talked := slices.ContainsFunc(rows, func(m store.Message) bool { return strings.HasPrefix(m.Text, discussMark) })
		if row, ok := streamRow(id); ok && !talked && freshDue(row) {
			line, fresh := freshStart(row)
			h.logf("%s", line)
			if fresh == "" {
				return nil
			}
			return h.pullLocked(fresh)
		}
	}
	p, err := h.ensure(id)
	if err != nil {
		return err
	}
	for _, m := range rows {
		text := withOrders(m.Text)
		p.b.expect(m.ID, text)
		if err := p.sess.Send(text); err != nil {
			p.b.unexpect(m.ID)
			return err
		}
	}
	return nil
}

// closeProc ends session id's process, letting it finish its turn for streamCloseWait, waits for
// it to exit, and removes it from procs.
func (h *streamHost) closeProc(id string) {
	h.mu.Lock()
	p := h.procs[id]
	h.mu.Unlock()
	if p == nil {
		return
	}
	p.b.setQuiet()
	_ = p.sess.CloseWithin(streamCloseWait)
	p.b.exited()
	// The exit goroutine may not have run yet: Open in Rex and Hand Back must see no process.
	h.mu.Lock()
	if h.procs[id] == p {
		delete(h.procs, id)
	}
	h.mu.Unlock()
}

// between is whether no session is in a turn, so a restart cuts none off.
func (h *streamHost) between() bool {
	if h == nil {
		return true
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return !slices.ContainsFunc(slices.Collect(maps.Values(h.procs)), func(p *streamProc) bool { return p.b.busy() })
}

// streamRow is session id's row, ok false when it has none.
func streamRow(id string) (s store.Session, ok bool) {
	var list []store.Session
	if withBareStore(func(st *store.Store) (err error) { list, err = st.DeskSessions(); return err }) != nil {
		return s, false
	}
	i := slices.IndexFunc(list, func(x store.Session) bool { return x.ID == id })
	if i < 0 {
		return s, false
	}
	return list[i], true
}

// gone is whether the record's session is over: its row ended, or its track closed. A store that
// can't be read (a migration running) says nothing is.
func streamGone(rec streamRecord, closed []store.Session) bool {
	var list []store.Session
	if withBareStore(func(st *store.Store) (err error) { list, err = st.DeskSessions(); return err }) != nil {
		return false
	}
	i := slices.IndexFunc(list, func(x store.Session) bool { return x.ID == rec.ID })
	return i < 0 || list[i].Host == "stopped" || slices.ContainsFunc(closed, func(c store.Session) bool { return c.ID == rec.ID })
}

func closedSessions() []store.Session {
	var closed []store.Session
	_ = withBareStore(func(st *store.Store) (err error) { closed, err = st.ClosedTrackSessions(); return err })
	return closed
}

// resumeAll resumes, idle, the sessions that were open when prism server last stopped; a turn
// that stop cut off is marked interrupted and reported, not replayed.
func (h *streamHost) resumeAll() {
	closed := closedSessions()
	for _, rec := range streamRecords() {
		if rec.Rex != "" {
			continue // Emil has it in Rex; the watch hands it back when its claude ends
		}
		if streamGone(rec, closed) {
			os.Remove(streamPath(rec.ID))
			continue
		}
		if err := endOrphan(rec); err != nil {
			h.logf("not resuming %s: %v", shortID(rec.ID), err)
			continue
		}
		row, _ := streamRow(rec.ID)
		if row.Owner != "desk" || parkedSessionRefusal(rec.ID) != "" {
			continue
		}
		if row.Status == "working" || row.Status == "blocked" {
			var cut bool
			if err := withBareStore(func(st *store.Store) (err error) { cut, err = st.InterruptSession(rec.ID, interruptedWhy); return err }); err != nil {
				h.logf("marking %s interrupted: %v", shortID(rec.ID), err)
			} else if cut {
				h.logf("%s: its turn was cut off by the restart", sessionLabel(rec.Track, "", rec.ID))
			}
		}
		h.mu.Lock()
		_, err := h.launch(rec, "", true)
		h.mu.Unlock()
		if err != nil {
			h.logf("resuming %s: %v", shortID(rec.ID), err)
			continue
		}
		if err := h.pull(rec.ID); err != nil {
			h.logf("pulling for %s: %v", shortID(rec.ID), err)
		}
	}
}

// run closes idle processes and hands back sessions whose Rex pane ended, until ctx ends; it then
// stops every process, and waits for them.
func (h *streamHost) run(ctx context.Context) {
	t := time.NewTicker(streamTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			h.shutdown()
			return
		case <-t.C:
			h.tick(time.Now())
		}
	}
}

func (h *streamHost) tick(now time.Time) {
	h.mu.Lock()
	idle := map[string]*streamProc{}
	for id, p := range h.procs {
		if p.b.idleFor(now) >= streamIdle {
			idle[id] = p
		}
	}
	h.mu.Unlock()
	for id := range idle {
		h.closeProc(id)
	}
	closed := closedSessions()
	for _, rec := range streamRecords() {
		switch {
		case rec.Rex == rexOpening:
		case rec.Rex != "":
			if !h.paneEnded(rec) {
				continue
			}
			if slices.ContainsFunc(closed, func(c store.Session) bool { return c.ID == rec.ID }) {
				os.Remove(streamPath(rec.ID))
				continue
			}
			if err := h.handBack(rec.ID); err != nil {
				h.logf("handing %s back from Rex: %v", shortID(rec.ID), err)
			}
		case streamGone(rec, closed):
			h.closeProc(rec.ID)
			os.Remove(streamPath(rec.ID))
		default:
			if err := h.pull(rec.ID); err != nil {
				h.logf("pulling for %s: %v", shortID(rec.ID), err)
			}
		}
	}
}

// paneEnded is whether the claude Emil opened the session in has ended: its SessionEnd hook
// marked the row stopped after he opened it, or its Rex session is gone.
func (h *streamHost) paneEnded(rec streamRecord) bool {
	if row, ok := streamRow(rec.ID); ok && row.Host == "stopped" && row.UpdatedAt.After(rec.RexAt) {
		return true
	}
	if rec.Rex == rexTerminal {
		return false
	}
	alive, known := h.paneAlive(rec.Rex)
	return known && !alive
}

// shutdown stops every process, quietly: the rows keep the turn they were in, so the next start
// marks it interrupted.
func (h *streamHost) shutdown() {
	h.mu.Lock()
	h.closing = true
	for _, p := range h.procs {
		p.b.setQuiet()
	}
	h.mu.Unlock()
	h.cancel()
	h.wg.Wait()
}

// openInRex stops session id's process and opens it in a Rex session running claude --resume in
// its folder; the session becomes Emil's, so it stops reporting and its open prompts close. With
// no Rex it answers the command for Emil to run himself.
func (h *streamHost) openInRex(id string) (command string, err error) {
	return h.openWith(id, "", func(st *store.Store) error { return st.SetOwner(id, "emil") })
}

// openWith is openInRex with the write that makes the session Emil's, and the prompt its claude
// starts from in the pane, "" for none.
func (h *streamHost) openWith(id, prompt string, own func(*store.Store) error) (command string, err error) {
	h.moving.Lock()
	defer h.moving.Unlock()
	rec, ok := readStream(id)
	if !ok {
		return "", errNotStream
	}
	if rec.Rex != "" {
		return "", nil
	}
	row, _ := streamRow(id)
	dir := cmp.Or(sessionDir(id), row.Cwd, rec.Dir)
	rec.Rex = rexOpening
	if err := writeStream(rec); err != nil {
		return "", err
	}
	h.closeProc(id)
	if err := withBareStore(own); err != nil {
		rec.Rex = ""
		return "", errors.Join(err, writeStream(rec))
	}
	rec.Rex, rec.RexAt = rexTerminal, time.Now()
	pane, perr := h.openPane(sessionLabel(rec.Track, row.Name, id), dir, id, prompt)
	if perr == nil && pane != "" {
		rec.Rex = pane
	}
	if err := writeStream(rec); err != nil {
		return "", err
	}
	if rec.Rex == rexTerminal {
		command = "cd " + shellQuote(dir) + " && claude --resume " + id
		if prompt != "" {
			command += " " + shellQuote(prompt)
		}
		return command, nil
	}
	return "", nil
}

// handBack gives a session Emil had in Rex back to the desk: the pane's claude must be gone, so
// the session never runs twice; it then resumes, idle, on the stream runner.
func (h *streamHost) handBack(id string) error {
	h.moving.Lock()
	defer h.moving.Unlock()
	rec, ok := readStream(id)
	if !ok {
		return errNotStream
	}
	if rec.Rex == "" {
		return errors.New("it is not open in Rex")
	}
	// The pane is closed whenever one is named: claude agents does not always list an
	// interactive claude --resume, so h.running alone could resume beside it.
	if rec.Rex != rexTerminal && rec.Rex != rexOpening {
		if err := h.closePane(rec.Rex); err != nil {
			return fmt.Errorf("closing its Rex session: %w", err)
		}
	}
	if h.running(id) || h.resumeRunning(id) {
		if err := h.awaitExit(id); err != nil {
			return fmt.Errorf("end claude in its pane first: %w", err)
		}
		if h.resumeRunning(id) {
			return errors.New("end claude in its pane first: a claude --resume of it still runs")
		}
	}
	var (
		q                 store.Question
		talked, discussed bool
	)
	if err := withStore(func(st *store.Store) (err error) {
		q, talked, discussed, err = st.HandBack(id, discussedNote)
		return err
	}); err != nil {
		return err
	}
	rec.Rex, rec.RexAt = "", time.Time{}
	if err := writeStream(rec); err != nil {
		return err
	}
	h.mu.Lock()
	_, err := h.launch(rec, "", true)
	h.mu.Unlock()
	if err != nil {
		return err
	}
	line := sessionLabel(rec.Track, "", id) + " is yours again: Emil handed it back from Rex (" + shortID(id) + ")"
	switch {
	case talked:
		line += " after discussing " + decisionLabel(q.ID) + ", which is closed; the session goes on from what they agreed"
	case discussed:
		line += "; he opened " + decisionLabel(q.ID) + " to discuss it and typed nothing, so it is open again"
	}
	h.notify(line)
	if discussed {
		// Now, not at the next tick: what he agreed, then the checks that waited.
		return h.pull(id)
	}
	return nil
}

// endOrphan ends the process a crashed prism server left running for rec, so the resume never runs
// beside it: its process group is stopped, and killed if it outlives streamCloseWait.
func endOrphan(rec streamRecord) error {
	if rec.PID <= 0 {
		return nil
	}
	alive := func() bool {
		out, err := exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(rec.PID)).Output()
		return err == nil && strings.Contains(string(out), rec.ID)
	}
	if !alive() {
		return nil
	}
	_ = syscall.Kill(-rec.PID, syscall.SIGTERM)
	for end := time.Now().Add(streamCloseWait); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if !alive() {
			return nil
		}
	}
	_ = syscall.Kill(-rec.PID, syscall.SIGKILL)
	time.Sleep(100 * time.Millisecond)
	if alive() {
		return fmt.Errorf("its old process %d still runs", rec.PID)
	}
	return nil
}

// cwdField is a cwd as a session's transcript records it.
var cwdField = regexp.MustCompile(`"cwd":"([^"]+)"`)

// sessionDir is the folder Claude Code keeps session id under: of the folders its transcript
// names, the one whose project folder holds the transcript (a worktree it moved into, say).
// "" when there is no transcript or no such folder.
func sessionDir(id string) string {
	files, _ := filepath.Glob(filepath.Join(transcriptsDir(), "*", id+".jsonl"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		project := filepath.Base(filepath.Dir(f))
		for _, m := range cwdField.FindAllSubmatch(b, -1) {
			d := string(m[1])
			if projectSlug(d) != project {
				continue
			}
			if fi, err := os.Stat(d); err == nil && fi.IsDir() {
				return d
			}
		}
	}
	return ""
}

// projectSlug is the name Claude Code gives a folder's project under ~/.claude/projects.
func projectSlug(dir string) string { return nonSlug.ReplaceAllString(dir, "-") }

var nonSlug = regexp.MustCompile(`[^A-Za-z0-9]`)

// runningAgent is the background session id as claude agents lists it, ok only while its
// process runs: a stopped session is listed with no pid.
func runningAgent(id string) (a claudeAgent, ok bool) {
	list, err := claudeAgents()
	if err != nil {
		return a, false
	}
	i := slices.IndexFunc(list, func(a claudeAgent) bool { return a.SessionID == id && a.PID != 0 })
	if i < 0 {
		return a, false
	}
	return list[i], true
}

// resumeRunning says whether any claude --resume ID process runs, whatever lists it.
func resumeRunning(id string) bool {
	return exec.Command("pgrep", "-f", "claude.*--resume "+id).Run() == nil
}

// openRexPane opens claude --resume ID in a new Rex session in dir, starting from prompt when there
// is one, and shows it; it answers the Rex session's id.
func openRexPane(label, dir, id, prompt string) (string, error) {
	claude, err := exec.LookPath("claude")
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(label, "-") {
		label = shortID(id)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	args := []string{"new", label, "--json", "--cwd", dir, "--", claude, "--resume", id}
	if prompt != "" {
		args = append(args, prompt)
	}
	b, err := rexRun(ctx, args...)
	if err != nil {
		return "", err
	}
	var created struct {
		ID        string `json:"id"`
		SessionID string `json:"session_id"`
	}
	_ = json.Unmarshal(b, &created)
	rex := cmp.Or(created.SessionID, created.ID)
	if rex != "" {
		_, _ = rexRun(ctx, "do", "session.select", "session_id="+rex)
	}
	return rex, nil
}

// rexSessionAlive is whether Rex lists Rex session rex; known is false when Rex did not answer.
func rexSessionAlive(rex string) (alive, known bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b, err := rexRun(ctx, "ls", "--json")
	if err != nil {
		return false, false
	}
	var doc struct {
		Sessions []struct {
			ID string `json:"session_id"`
		} `json:"sessions"`
	}
	if json.Unmarshal(b, &doc) != nil {
		return false, false
	}
	return slices.ContainsFunc(doc.Sessions, func(s struct {
		ID string `json:"session_id"`
	}) bool {
		return s.ID == rex
	}), true
}

func killRexSession(rex string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := rexRun(ctx, "session", "kill", rex)
	return err
}

// The calls below reach the stream host: in prism server directly, elsewhere through its API.

// serveCall posts body to prism server's API at path and reads its JSON reply into out.
func serveCall(path string, body, out any) error {
	si, err := readServeInfo()
	if err != nil || !strings.HasPrefix(si.URL, "http://127.0.0.1:") {
		return errNoServe
	}
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, si.URL+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+si.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: time.Minute}).Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", errNoServe, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&e)
		return errors.New(cmp.Or(e.Error, resp.Status))
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

// launchDeskSession starts a desk session on the stream runner prism server hosts; with no
// prism server running there is nothing to run it. claude -p skips the trust prompt, so a folder
// Claude has not trusted is refused here, for starts from the queue and fresh sessions too.
func launchDeskSession(s bgStart) (string, error) {
	if why := noTrustedFolder(s.dir); why != "" {
		return "", errors.New(why)
	}
	if streams != nil {
		return streams.start(s.track, s.dir, s.model, s.parent, s.prompt)
	}
	var r struct {
		ID string `json:"id"`
	}
	err := serveCall("/v1/streams/start", map[string]string{"track": s.track, "dir": s.dir, "model": s.model, "parent": s.parent, "prompt": s.prompt}, &r)
	return r.ID, err
}

// streamPull has prism server send stream session id the rows waiting for it now. With no
// prism server running they wait: its start pulls for every session it resumes.
func streamPull(id string) error {
	if streams != nil {
		return streams.pull(id)
	}
	if err := serveCall("/v1/streams/pull", map[string]any{"session": id}, nil); err != nil && !errors.Is(err, errNoServe) {
		return err
	}
	return nil
}

// streamClose ends stream session id's process and forgets it: the track goes on without it.
func streamClose(id string) error {
	if streams != nil {
		streams.closeProc(id)
		os.Remove(streamPath(id))
		return nil
	}
	return serveCall("/v1/streams/close", map[string]string{"session": id}, nil)
}

// stoppedWhy is a stream session Emil stopped mid-turn.
const stoppedWhy = "stopped by Emil: send again"

// streamAct is the stream host's API for tracks commands outside prism server.
func streamAct(action, track, dir, model, parent, prompt, session string) (int, any, error) {
	if streams == nil {
		return 0, nil, errorf(http.StatusConflict, "prism server runs no stream sessions")
	}
	switch action {
	case "start":
		id, err := streams.start(track, dir, model, parent, prompt)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, map[string]string{"id": id}, nil
	case "pull":
		if err := streams.pull(session); err != nil {
			return 0, nil, err
		}
	case "close":
		streams.closeProc(session)
		os.Remove(streamPath(session))
	default:
		return 0, nil, errorf(http.StatusNotFound, "no stream action %s", action)
	}
	return http.StatusOK, nil, nil
}

// streamRex is Open in Rex on a stream session: the reply names the command to run when Rex is
// not there.
func streamRex(id string) (int, any, error) {
	if streams == nil {
		return 0, nil, errorf(http.StatusConflict, "prism server runs no stream sessions")
	}
	cmd, err := streams.openInRex(id)
	if err != nil {
		return 0, nil, err
	}
	if cmd != "" {
		return http.StatusOK, map[string]string{"command": cmd}, nil
	}
	return http.StatusOK, nil, nil
}

func streamHandBack(id string) (int, any, error) {
	if streams == nil {
		return 0, nil, errorf(http.StatusConflict, "prism server runs no stream sessions")
	}
	if err := streams.handBack(id); err != nil {
		return 0, nil, errorf(http.StatusConflict, "%s", err.Error())
	}
	return http.StatusOK, nil, nil
}

// streamStop ends a stream session's process; a turn it cut off is marked so, for the desk.
func streamStop(id string) (int, any, error) {
	if streams == nil {
		return 0, nil, errorf(http.StatusConflict, "prism server runs no stream sessions")
	}
	streams.closeProc(id)
	if err := withBareStore(func(st *store.Store) error { _, err := st.InterruptSession(id, stoppedWhy); return err }); err != nil {
		return 0, nil, err
	}
	return http.StatusOK, nil, nil
}

// takeStreamCmd is tracks rex TARGET, which opens a session the desk started in Rex as Emil's, and
// tracks handback TARGET, which gives it back to the desk. Both are Emil's to run.
func takeStreamCmd(action string, args []string, out io.Writer) error {
	if len(args) != 1 {
		return errors.New("usage: tracks rex TARGET | tracks handback TARGET")
	}
	if !emilsHand() {
		return errors.New("refused: opening a session in Rex and handing it back are Emil's")
	}
	if !storeOn() {
		return errors.New("tracks " + action + " " + needsStore)
	}
	s, ok, err := deskTarget(args[0])
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("no session the desk started is %q", args[0])
	}
	var reply struct {
		Command string `json:"command"`
	}
	if err := serveCall("/v1/sessions/"+url.PathEscape(s.ID)+"/"+action, map[string]string{}, &reply); err != nil {
		return err
	}
	label := sessionLabel(s.Track, s.Name, s.ID)
	switch {
	case reply.Command != "":
		fmt.Fprintf(out, "%s is yours: Rex is not running, so run it yourself:\n  %s\n", label, reply.Command)
	case action == "rex":
		fmt.Fprintf(out, "opened %s in Rex: it is yours until its claude ends or you hand it back\n", label)
	default:
		fmt.Fprintf(out, "handed %s back to the desk\n", label)
	}
	return nil
}
