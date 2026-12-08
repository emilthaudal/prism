package tracks

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

// compactPrompt is Claude Code's own compaction: the session keeps its id, card and reports,
// and goes on from Claude Code's summary of what it did.
const compactPrompt = "/compact"

// Past these, prism server compacts a session at its next quiet moment: the desk once its turn
// ends, a session the desk started before the next note it gets.
var (
	deskCompactAt  = 150_000
	trackCompactAt = 250_000
)

const (
	// compactWait is how long a note waits for its session's compaction to show in the
	// transcript before it goes in anyway.
	compactWait = 10 * time.Minute
	// contextTail is how much of the end of a transcript is read for its context size.
	contextTail = 8 << 20
)

// callUsage is the usage of one model call, which together is the context it sent.
type callUsage struct {
	Input       int `json:"input_tokens"`
	CacheCreate int `json:"cache_creation_input_tokens"`
	CacheRead   int `json:"cache_read_input_tokens"`
}

func (u callUsage) context() int { return u.Input + u.CacheCreate + u.CacheRead }

// transcriptContext is the context of session id's last call, 0 after a compaction, and when
// the transcript's newest compaction happened; zero values without a transcript.
func transcriptContext(id string) (tokens int, compacted time.Time) {
	files := newestFirst(id + ".jsonl")
	if len(files) == 0 {
		return 0, time.Time{}
	}
	f, err := os.Open(files[0])
	if err != nil {
		return 0, time.Time{}
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > contextTail {
		if _, err := f.Seek(st.Size()-contextTail, io.SeekStart); err != nil {
			return 0, time.Time{}
		}
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), transcriptMaxLine)
	for sc.Scan() {
		var rec struct {
			Type        string `json:"type"`
			Subtype     string `json:"subtype"`
			IsSidechain bool   `json:"isSidechain"`
			Timestamp   string `json:"timestamp"`
			Message     struct {
				Usage *callUsage `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &rec) != nil || rec.IsSidechain {
			continue
		}
		switch {
		case rec.Type == "system" && rec.Subtype == "compact_boundary":
			tokens = 0
			if at, err := time.Parse(time.RFC3339Nano, rec.Timestamp); err == nil {
				compacted = at
			}
		case rec.Type == "assistant" && rec.Message.Usage != nil:
			tokens = rec.Message.Usage.context()
		}
	}
	return tokens, compacted
}

// compactingPath marks a compaction prism server started for session id; its time is when.
func compactingPath(id string) string { return filepath.Join(home(), "compacting", id) }

// compactMarked is whether a compaction of session id was started and not yet seen to end.
func compactMarked(id string) bool { _, err := os.Stat(compactingPath(id)); return err == nil }

// compactState is where a compaction prism server started for session id stands: running
// while it is not in the transcript yet and started less than compactWait ago, ended (and
// unmarked) once it is in the transcript or that wait ran out.
func compactState(id string) (running, ended bool) {
	st, err := os.Stat(compactingPath(id))
	if err != nil {
		return false, false
	}
	if _, done := transcriptContext(id); done.Before(st.ModTime()) && time.Since(st.ModTime()) < compactWait {
		return true, false
	}
	os.Remove(compactingPath(id))
	return false, true
}

const compactFirst = "its context is compacted first"

// holdFor says why the note n, which SendNote claimed for session s, waits for the watch, ""
// when it goes in now. A busy session takes it as typed input, so only a compaction already
// running holds it there; an idle one may first be compacted or go on in a fresh session.
func holdFor(s store.Session, n store.NoteSend) string {
	if !n.Busy {
		return holdForWatch(s)
	}
	if running, _ := compactState(s.ID); running {
		return compactFirst
	}
	return ""
}

// holdForWatch says why a note for the idle session s waits for the watch, "" when it goes in
// now: s is being compacted or is past trackCompactAt, or it reached a milestone and goes on in
// a fresh session (freshDue). A session Emil owns is never compacted or ended by the watch:
// its context is his to keep.
func holdForWatch(s store.Session) string {
	running, ended := compactState(s.ID)
	switch {
	case running:
		return compactFirst
	case s.Owner == "emil":
		return ""
	case freshDue(s):
		return "it goes on in a fresh session first"
	}
	// Claude Code compacts a stream session's context itself.
	if tokens, _ := transcriptContext(s.ID); !ended && tokens >= trackCompactAt && !isStream(s.ID) {
		return compactFirst
	}
	return ""
}

// contextHint is what a card shows of a session's context: its size, and for a session Emil
// owns past trackCompactAt a nudge to clear or compact it, since Prism never types into his.
func contextHint(tokens int, owner string) string {
	if tokens <= 0 {
		return ""
	}
	hint := fmt.Sprintf("context %dk", tokens/1000)
	if owner == "emil" && tokens >= trackCompactAt {
		hint += " · /clear or /compact at the next break"
	}
	return hint
}

type contextSeen struct {
	path   string
	mod    time.Time
	size   int64
	tokens int
}

// contextCache keeps each session's context by its transcript's size and time, so the pane
// and the snapshot read a transcript again only once it changed.
var contextCache sync.Map

// sessionContext is transcriptContext's tokens for session id, read again only when its
// transcript changed.
func sessionContext(id string) int {
	if id == "" {
		return 0
	}
	files := newestFirst(id + ".jsonl")
	if len(files) == 0 {
		return 0
	}
	st, err := os.Stat(files[0])
	if err != nil {
		return 0
	}
	if v, ok := contextCache.Load(id); ok {
		if c := v.(contextSeen); c.path == files[0] && c.mod.Equal(st.ModTime()) && c.size == st.Size() {
			return c.tokens
		}
	}
	tokens, _ := transcriptContext(id)
	contextCache.Store(id, contextSeen{files[0], st.ModTime(), st.Size(), tokens})
	return tokens
}

// compactSession resumes session s, which stopped working, with /compact and marks it compacting.
func compactSession(s store.Session) error {
	path := compactingPath(s.ID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		return err
	}
	if err := resumeWith(s, compactPrompt); err != nil {
		os.Remove(path)
		return err
	}
	return nil
}
