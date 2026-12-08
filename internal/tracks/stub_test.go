package tracks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

const bossSess = "session:0010-boss-aaaa"

// stubHome is a tracks.db with the send stub as rex: plain and boss are ordinary tracks, boss in
// bossSess, and the session the stub knows (ansSess) runs an idle agent.
func stubHome(t *testing.T) (th, bin string) {
	t.Helper()
	th, bin = setup(t)
	sendStub(t, bin)
	card(t, th, "plain", "focus", "session:x-sa", "w", "")
	card(t, th, "boss", "focus", bossSess, "w", "")
	importNow(t)
	ranOnTheStore(t)
	agentIs(t, bin, "idle", "")
	trustDirs(t, th)
	newSessionShows(t, "  ✻ Working… (2s · esc to interrupt)\n", rexResult{})
	return th, bin
}

// newSessionShows makes every new session's block show screen, with Rex reporting state, as
// watchStart watches it start.
func newSessionShows(t *testing.T, screen string, state rexResult) {
	t.Helper()
	oldScreen, oldState, oldWait, oldPoll := startScreen, startState, startWait, startPoll
	t.Cleanup(func() { startScreen, startState, startWait, startPoll = oldScreen, oldState, oldWait, oldPoll })
	startScreen = func(string, string) (string, error) { return screen, nil }
	startState = func(string, string) rexResult { return state }
	startWait, startPoll = 300*time.Millisecond, 10*time.Millisecond
}

func lsTracks(t *testing.T) map[string]lsTrack {
	t.Helper()
	out, code := do("ls", "--json")
	if code != 0 {
		t.Fatalf("ls --json: %d %s", code, out)
	}
	var doc lsDoc
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("ls --json is not json: %v\n%s", err, out)
	}
	m := map[string]lsTrack{}
	for _, tr := range doc.Tracks {
		m[tr.Name] = tr
	}
	return m
}

// trackIn adds a track whose agent runs in ansSess.
func trackIn(t *testing.T, name string) { t.Helper(); rawCard(t, name, nil) }

func ptr(s string) *string { return &s }

// trustDirs writes Claude's config in $HOME with dirs trusted, as accepting its trust prompt does.
func trustDirs(t *testing.T, dirs ...string) {
	t.Helper()
	projects := map[string]any{}
	for _, d := range dirs {
		projects[d] = map[string]any{"hasTrustDialogAccepted": true, "allowedTools": []string{}}
	}
	b, err := json.Marshal(map[string]any{"numStartups": 3, "projects": projects})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), ".claude.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// stubFile sets a switch of the rex stub without touching tracks.db, as writeFile would.
func stubFile(t *testing.T, bin, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

// rawCard writes a track with the given extra keys straight to the database. Its
// agent runs in ansSess.
func rawCard(t *testing.T, name string, meta map[string]string) {
	t.Helper()
	err := withStore(func(st *store.Store) error {
		_, err := st.NewTrack(store.NewTrackSpec{Name: name, Dir: t.TempDir(), Meta: meta})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := setMeta(name, "rex_session", ansSess); err != nil {
		t.Fatal(err)
	}
}

// nothingTyped fails when a refused send reached Rex's send or send-key.
func nothingTyped(t *testing.T, bin string) {
	t.Helper()
	if exists(filepath.Join(bin, "rex.sent")) || strings.Contains(rexCalls(bin), "send") || delivered(t, bin) != "" {
		t.Errorf("a refused send typed into an agent:\n%s", rexCalls(bin))
	}
}

// fakeAgents makes wait read states from f instead of Rex, and polls fast.
func fakeAgents(t *testing.T, f func(sess string) rexResult) {
	t.Helper()
	oldState, oldPoll := waitState, waitPoll
	waitState = func(sess, _ string) rexResult { return f(sess) }
	waitPoll = 5 * time.Millisecond
	t.Cleanup(func() { waitState, waitPoll = oldState, oldPoll })
}

func agentAtTime(state, msg string, at time.Time) rexResult {
	r := agentAt(state, "", msg)
	r.state.At = at
	return r
}

func agentAt(state, kind, msg string) rexResult {
	return rexResult{found: true, block: "block:b", id: "session:s", state: agentState{State: state, Kind: kind, Msg: msg, Owner: 1}}
}
