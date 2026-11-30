package tracks

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

const (
	stopHook       = `{"session_id":"s1","hook_event_name":"Stop","stop_hook_active":false}`
	stopHookActive = `{"session_id":"s1","hook_event_name":"Stop","stop_hook_active":true}`
	prePushYML     = "pre-push:\n  commands:\n    test:\n      run: ./test.sh\n"
)

// verifyTrack is the track kid working in a fresh dir.
func verifyTrack(t *testing.T) (dir string) {
	t.Helper()
	stubHome(t)
	dir = t.TempDir()
	err := withStore(func(st *store.Store) error {
		_, err := st.NewTrack(store.NewTrackSpec{Name: "kid", Dir: dir, Goal: "do kid"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// fakeLefthook puts a lefthook in dir's node_modules/.bin that runs body as sh.
func fakeLefthook(t *testing.T, dir, body string) {
	t.Helper()
	bin := filepath.Join(dir, "node_modules", ".bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "lefthook"), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func writeIn(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// runVerify runs tracks verify kid with the hook input and returns stdout, stderr and the exit code.
func runVerify(hookInput string, args ...string) (string, string, int) {
	var out, errb bytes.Buffer
	code := Run(append([]string{"verify", "kid"}, args...), strings.NewReader(hookInput), &out, &errb)
	return out.String(), errb.String(), code
}

func verifiedOf(t *testing.T, name string) string {
	t.Helper()
	v := lsTracks(t)[name].Verified
	if v == nil {
		return ""
	}
	return *v
}

func TestVerifyWritesWhereFromTheReportOfADeskStartedSession(t *testing.T) {
	verifyTrack(t)
	t.Setenv("REX_SESSION", "")
	stop := func(report string) {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"session_id": "s1", "hook_event_name": "Stop", "last_assistant_message": report})
		if _, errs, code := runVerify(string(b)); code != 0 {
			t.Fatalf("exit %d: %s", code, errs)
		}
	}
	stop("First report.")
	stop("Committed abc123; the desk checks it next.\nMore.")
	if got := whereFirstLine(loadCardMust(t, "kid")); got != "Committed abc123; the desk checks it next." {
		t.Errorf("where %q", got)
	}
}

func TestVerifyWithNothingToRunPassesAndSaysSo(t *testing.T) {
	verifyTrack(t)
	out, errs, code := runVerify(stopHook)
	if code != 0 || !strings.Contains(out, "nothing to verify") {
		t.Fatalf("exit %d, out %q, err %q", code, out, errs)
	}
	if v := verifiedOf(t, "kid"); !strings.HasPrefix(v, "pass ") || !strings.Contains(v, "nothing to run") {
		t.Errorf("verified: %q", v)
	}
}

func TestVerifyIgnoresALefthookConfigWithoutPrePush(t *testing.T) {
	dir := verifyTrack(t)
	writeIn(t, dir, "lefthook.yml", "pre-commit:\n  commands:\n    lint:\n      run: exit 1\n")
	fakeLefthook(t, dir, "exit 1\n")
	if _, errs, code := runVerify(stopHook); code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	if v := verifiedOf(t, "kid"); !strings.Contains(v, "nothing to run") {
		t.Errorf("verified: %q", v)
	}
}

func TestVerifyRunsLefthookPrePush(t *testing.T) {
	dir := verifyTrack(t)
	writeIn(t, dir, "lefthook.yml", prePushYML)
	fakeLefthook(t, dir, `echo "$@" > lefthook.args; pwd > lefthook.pwd`+"\n")
	out, errs, code := runVerify(stopHook)
	if code != 0 {
		t.Fatalf("exit %d, out %q, err %q", code, out, errs)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "lefthook.args")); strings.TrimSpace(string(b)) != "run pre-push" {
		t.Errorf("lefthook ran with %q, want run pre-push", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "lefthook.pwd")); !sameDir(strings.TrimSpace(string(b)), dir) {
		t.Errorf("lefthook ran in %q, want the card's dir %q", b, dir)
	}
	v := verifiedOf(t, "kid")
	if !strings.HasPrefix(v, "pass ") || !strings.Contains(v, "lefthook pre-push") {
		t.Errorf("verified: %q", v)
	}
	f := strings.Fields(v)
	if ts, err := time.Parse(time.RFC3339, f[1]); err != nil || time.Since(ts) > time.Minute {
		t.Errorf("verified has no fresh time: %q", v)
	}
	if f[2] != "in" || f[3] != dir+":" {
		t.Errorf("verified does not name the dir it ran in: %q", v)
	}
}

func TestVerifyFindsLefthookAtTheRepoRootOfASubdir(t *testing.T) {
	_, bin := setup(t)
	if err := os.Remove(filepath.Join(bin, "git")); err != nil { // the real git finds the root
		t.Fatal(err)
	}
	card(t, t.TempDir(), "boss", "focus", bossSess, "w", "")
	importNow(t)
	ranOnTheStore(t)
	root := t.TempDir()
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	sub := filepath.Join(root, "pkg", "calc")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	writeIn(t, root, "lefthook.yml", prePushYML)
	fakeLefthook(t, root, "pwd > lefthook.pwd\n")
	if err := withStore(func(st *store.Store) error {
		_, err := st.NewTrack(store.NewTrackSpec{Name: "kid", Dir: sub, Goal: "g"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, errs, code := runVerify(stopHook); code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "lefthook.pwd")); !sameDir(strings.TrimSpace(string(b)), root) {
		t.Errorf("lefthook ran in %q, want the repo root %q", b, root)
	}
	if v := verifiedOf(t, "kid"); !strings.Contains(v, " in "+sub+": lefthook pre-push") {
		t.Errorf("verified: %q", v)
	}
}

func sameDir(a, b string) bool {
	ra, _ := filepath.EvalSymlinks(a)
	rb, _ := filepath.EvalSymlinks(b)
	return ra == rb
}

func TestVerifyFailureExits2WithTheLast40LinesAndKeepsTheAgentWorking(t *testing.T) {
	dir := verifyTrack(t)
	writeIn(t, dir, "lefthook.yml", prePushYML)
	fakeLefthook(t, dir, "i=1; while [ $i -le 100 ]; do echo \"line $i\"; i=$((i+1)); done; exit 1\n")
	out, errs, code := runVerify(stopHook)
	if code != 2 {
		t.Fatalf("exit %d, want 2; out %q err %q", code, out, errs)
	}
	if !strings.Contains(errs, "lefthook pre-push failed") || !strings.Contains(errs, "line 61\n") || !strings.Contains(errs, "line 100") {
		t.Errorf("stderr lacks the failure or the last 40 lines:\n%s", errs)
	}
	if strings.Contains(errs, "line 60\n") {
		t.Errorf("stderr has more than the last 40 lines:\n%s", errs)
	}
	if v := verifiedOf(t, "kid"); !strings.HasPrefix(v, "fail ") || !strings.Contains(v, "lefthook pre-push failed") {
		t.Errorf("verified: %q", v)
	}
}

func TestVerifyHandsBackOutputWithoutTerminalEscapes(t *testing.T) {
	dir := verifyTrack(t)
	writeIn(t, dir, "lefthook.yml", prePushYML)
	fakeLefthook(t, dir, `printf '\033[31mFAIL: add\033[0m NO_COLOR=%s\n' "$NO_COLOR"; exit 1`+"\n")
	_, errs, code := runVerify(stopHook)
	if code != 2 || !strings.Contains(errs, "FAIL: add NO_COLOR=1") || strings.Contains(errs, "\x1b") {
		t.Fatalf("exit %d, err %q", code, errs)
	}
}

func TestVerifyLetsTheAgentStopWhenStopHookIsActive(t *testing.T) {
	dir := verifyTrack(t)
	writeIn(t, dir, "lefthook.yml", prePushYML)
	fakeLefthook(t, dir, "exit 1\n")
	out, errs, code := runVerify(stopHookActive)
	if code != 0 {
		t.Fatalf("exit %d with stop_hook_active, want 0: out %q err %q", code, out, errs)
	}
	if v := verifiedOf(t, "kid"); !strings.HasPrefix(v, "fail ") || !strings.Contains(v, "already sent back once") {
		t.Errorf("verified: %q", v)
	}
}

func TestVerifyTimesOutAndKillsTheCheck(t *testing.T) {
	dir := verifyTrack(t)
	writeIn(t, dir, "lefthook.yml", prePushYML)
	fakeLefthook(t, dir, "sleep 30 & wait\n")
	start := time.Now()
	_, errs, code := runVerify(stopHook, "--timeout", "500ms")
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("verify took %s with a 500ms timeout", took)
	}
	if code != 2 || !strings.Contains(errs, "did not finish within 500ms") {
		t.Fatalf("exit %d, err %q", code, errs)
	}
	if v := verifiedOf(t, "kid"); !strings.HasPrefix(v, "fail ") || !strings.Contains(v, "did not finish") {
		t.Errorf("verified: %q", v)
	}
}

func TestVerifyFailsWhenPrePushHasNoLefthookToRunIt(t *testing.T) {
	dir := verifyTrack(t)
	writeIn(t, dir, "lefthook.yml", prePushYML)
	_, errs, code := runVerify(stopHook)
	if code != 2 || !strings.Contains(errs, "lefthook is in neither node_modules/.bin nor PATH") {
		t.Fatalf("exit %d, err %q", code, errs)
	}
}

func TestVerifyUsesLefthookOnPath(t *testing.T) {
	dir := verifyTrack(t)
	writeIn(t, dir, ".lefthook.toml", "[pre-push.commands.test]\nrun = \"x\"\n")
	bin := filepath.SplitList(os.Getenv("PATH"))[0]
	if err := os.WriteFile(filepath.Join(bin, "lefthook"), []byte("#!/bin/sh\necho on-path; exit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, errs, code := runVerify(stopHook)
	if code != 2 || !strings.Contains(errs, "on-path") {
		t.Fatalf("exit %d, err %q", code, errs)
	}
}

func TestVerifyFindsPrePushInEachConfigFormat(t *testing.T) {
	cases := map[string]string{
		"lefthook.yml":       prePushYML,
		".lefthook.yaml":     "'pre-push':\n  jobs: []\n",
		"lefthook.toml":      "[pre-push]\nparallel = true\n",
		"lefthook.json":      `{"pre-push": {"commands": {}}}`,
		"lefthook-local.yml": prePushYML,
	}
	for f, body := range cases {
		dir := t.TempDir()
		fakeLefthook(t, dir, "")
		writeIn(t, dir, f, body)
		if checks, why := verifyChecks(dir); len(checks) != 1 || why != "" {
			t.Errorf("%s: %v %q", f, checks, why)
		}
	}
	dir := t.TempDir()
	writeIn(t, dir, "lefthook.yml", "pre-commit:\n  commands:\n    pre-push-ish:\n      run: x\n")
	if checks, _ := verifyChecks(dir); len(checks) != 0 {
		t.Errorf("a nested pre-push key counted as the hook: %v", checks)
	}
}

func TestVerifyPassesWhenTheCardIsGone(t *testing.T) {
	verifyTrack(t)
	if err := withStore(func(st *store.Store) error { return st.CloseTrack("kid") }); err != nil {
		t.Fatal(err)
	}
	if _, errs, code := runVerify(stopHook); code != 0 || !strings.Contains(errs, "nothing checked") {
		t.Fatalf("exit %d, err %q", code, errs)
	}
}

func TestStartRefusesAFolderClaudeHasNotTrusted(t *testing.T) {
	th, bin := startHome(t)
	fakeClaude(t, bin)
	if err := os.Remove(filepath.Join(os.Getenv("HOME"), ".claude.json")); err != nil {
		t.Fatal(err)
	}
	parent := t.TempDir()
	inside := filepath.Join(parent, "repo")
	if err := os.Mkdir(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	trustDirs(t, th)
	before := len(lsTracks(t))
	out, code := do("start", "t", "--dir", inside, "--model", "sonnet")
	if code == 0 || !strings.Contains(out, "refused: Claude has not trusted "+inside) {
		t.Fatalf("exit %d: %s", code, out)
	}
	if n := len(lsTracks(t)); n != before || exists(filepath.Join(bin, "rex.newargs")) {
		t.Fatalf("a refused start left a card or a session")
	}
	// Trust is inherited from a folder above, and matched on the real path too.
	real, _ := filepath.EvalSymlinks(parent)
	trustDirs(t, th, real)
	if out, code := do("start", "t", "--dir", inside, "--model", "sonnet"); code != 0 {
		t.Fatalf("a dir under a trusted folder: %d %s", code, out)
	}
	if err := os.Remove(filepath.Join(os.Getenv("HOME"), ".claude.json")); err != nil {
		t.Fatal(err)
	}
	if out, code := do("start", "t", "--dir", th, "--model", "sonnet"); code == 0 || !strings.Contains(out, "could not read Claude's trusted folders") {
		t.Fatalf("no Claude config: %d %s", code, out)
	}
}

// Screens Claude Code 2.1.330 showed at start, captured with rex capture --trim.
const (
	trustScreen = `────────────────────────────────────────────────────────────────────────────────
 Accessing workspace:

 /Users/me/Developer/worktrees/tracks-probe-adddir

 Quick safety check: Is this a project you created or one you trust? (Like your
 own code, a well-known open source project, or work from your team). If not,
 take a moment to review what's in this folder first.

 ⚠ This folder adds 1 directory to the workspace in .claude/settings.json:
   /tmp

 ❯ No, continue without these permissions
   Yes, I trust this folder

 Enter to confirm · Esc to cancel
`
	mcpScreen = `────────────────────────────────────────────────────────────────────────────────
  New MCP server found in this project: probe
  MCP servers may execute code or access system resources. All tool calls
  require approval. Learn more in the MCP documentation.

    Use this MCP server
    Use this and all future MCP servers in this project
  ❯ Continue without using this MCP server

  Enter to confirm · Esc to cancel
`
)

func TestDialogTextReadsTheQuestion(t *testing.T) {
	if d := dialogText(trustScreen); d != "Claude asks whether to trust the folder: ⚠ This folder adds 1 directory to the workspace in .claude/settings.json: /tmp" {
		t.Errorf("trust: %q", d)
	}
	if d := dialogText(mcpScreen); !strings.HasPrefix(d, "New MCP server found in this project: probe") {
		t.Errorf("mcp: %q", d)
	}
	if d := dialogText("❯ \n  ✻ Working… (esc to interrupt)\n"); d != "" {
		t.Errorf("a working agent read as a dialog: %q", d)
	}
}
