package tracks

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBashRules(t *testing.T) {
	cwd := realPath(t.TempDir())
	for cmd, want := range map[string]bool{
		"go test ./...":                          true,
		"go build ./cmd/tracks":                  true,
		"make test":                              true,
		"make -j4 build test":                    true,
		"cargo clippy":                           true,
		"npm run lint":                           true,
		"git status":                             true,
		"git diff main":                          true,
		"git add internal/tracks/x.go":           true,
		`git commit -m "Allow rules; tier 1-2"`:  true,
		`git commit -m 'Allow tier 1-2 prompts'`: true,
		"gh pr create --fill":                    true,
		"grep -rn foo internal":                  true,
		"cat " + cwd + "/go.mod":                 true,
		"cat /etc/passwd":                        false,
		"cat ../other/secret":                    false,
		"ls ~/.ssh":                              false,
		"git push origin main":                   false,
		"git push":                               false,
		"git commit --amend --no-edit":           false,
		"git -C /tmp status":                     false,
		"git diff --output=/tmp/x":               false,
		"gh pr merge 12":                         false,
		"gh pr create --repo other/repo":         false,
		"make install":                           false,
		"make":                                   false,
		"make PREFIX=/usr install":               false,
		"go test ./... && rm -rf /":              false,
		"go test ./... | tee out":                false,
		"go run ./cmd/x":                         false,
		"cat $HOME/.netrc":                       false,
		`git commit -m "$(rm -rf /)"`:            false,
		"FOO=1 go test ./...":                    false,
		"./script.sh":                            false,
		"find . -name x -delete":                 false,
		"find . -exec rm {} ;":                   false,
		"rg --pre cat foo":                       false,
		"rm -rf build":                           false,
		"npm install":                            false,
		"npm run deploy":                         false,
		"git commit -m 'unterminated":            false,
		// From the review: attached short-flag values, double-dash Go flags, abbreviations.
		"gh pr create -F/Users/x/.ssh/id_ed25519 --title x": false,
		"gh pr create -F../../secret --title x":             false,
		"gh pr create -Rsomeone/other-repo --title x":       false,
		"gh pr create --rep=someone/other-repo":             false,
		"git commit -F/etc/passwd":                          false,
		"grep -f/etc/passwd x":                              false,
		"go vet --toolexec=echo ./internal/store":           false,
		"go build --toolexec=rm ./...":                      false,
		"git commit --amen --no-edit":                       false,
		"git commit --no-verif -m x":                        false,
		"git commit -m 'a/b: fix'":                          true,
		"grep -rn foo internal/tracks":                      true,
		// From review round two: bundled -R, flag lists, cargo --config, -n groups, bfs -rm.
		"gh pr create -dR other/repo --fill":                      false,
		"gh pr create -dR=other/repo --fill":                      false,
		"gh pr create -wfdR other/repo":                           false,
		"gh pr create --body-file notes.md":                       false,
		"gh pr create -e":                                         false,
		"gh pr create --draft --title 'Fix a/b' --body 'see #12'": true,
		"go build -ldflags=-o=/tmp/zz":                            false,
		"go test -ldflags=-o=/tmp/zz ./...":                       false,
		"go build -gcflags=-o=/tmp/zz":                            false,
		"go test -run=TestA/B ./internal/tracks":                  true,
		`cargo build --config 'build.target-dir="/tmp/zzcargo"'`:  false,
		`cargo build --config 'target.x.linker="/usr/bin/true"'`:  false,
		"git commit -nm x":                                        false,
		"git commit -anm x":                                       false,
		"git commit -qn -m x":                                     false,
		"git commit --am -m x":                                    false,
		"git commit -am x":                                        true,
		"find . -name f -rm":                                      false,
		"git add :/":                                              false,
		"cat " + cwd + "/../" + "x":                               false,
	} {
		if _, got := bashRule(cmd, cwd, cwd); got != want {
			t.Errorf("%q: allowed %v, want %v", cmd, got, want)
		}
	}
}

func TestALinkInTheFolderThatPointsOutCountsAsOutside(t *testing.T) {
	dir := realPath(t.TempDir())
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "out")); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"cat out/secret", "grep -R x out", "go test -coverprofile=out/cov ./...", "cargo build --target-dir out", "find out/ -name x"} {
		if _, ok := bashRule(cmd, dir, dir); ok {
			t.Errorf("%q through a link out of the folder was allowed", cmd)
		}
	}
	if _, ok := bashRule("cat in/file", dir, dir); !ok {
		t.Error("a plain relative path was refused")
	}
}

func TestReadToolRules(t *testing.T) {
	dir := realPath(t.TempDir())
	for in, want := range map[string]bool{
		`{"file_path":"` + dir + `/a.go"}`:           true,
		`{"path":"sub"}`:                             true,
		`{"file_path":"/etc/hosts"}`:                 false,
		`{"path":"../x"}`:                            false,
		`{"file_path":"/etc/hosts","File_path":"x"}`: false,
	} {
		if _, got := permissionRule("Read", json.RawMessage(in), dir, dir); got != want {
			t.Errorf("Read %s: allowed %v, want %v", in, got, want)
		}
	}
	for in, want := range map[string]bool{
		`{"pattern":"**/*.go"}`:             true,
		`{"pattern":"` + dir + `/**/*.go"}`: true,
		`{"pattern":"/Users/x/.ssh/*"}`:     false,
		`{"pattern":"../**/*"}`:             false,
		`{"pattern":"*.go","path":"/etc"}`:  false,
		`{"pattern":"{/etc,x}/*"}`:          false,
		`{"pattern":"*/../../x"}`:           false,
	} {
		if _, got := permissionRule("Glob", json.RawMessage(in), dir, dir); got != want {
			t.Errorf("Glob %s: allowed %v, want %v", in, got, want)
		}
	}
	if _, ok := permissionRule("Write", json.RawMessage(`{"file_path":"`+dir+`/a.go"}`), dir, dir); ok {
		t.Error("a write was allowed by rule")
	}
}

// rulePrompt asks the permission hook about command, run from cwd, for session id.
func rulePrompt(t *testing.T, id, cwd, command string) <-chan string {
	t.Helper()
	return permissionHook(t, map[string]any{"hook_event_name": "PermissionRequest", "session_id": id, "cwd": cwd,
		"tool_name": "Bash", "tool_input": map[string]any{"command": command}})
}

func cardDir(t *testing.T, track string) string {
	t.Helper()
	v, err := getView(track)
	if err != nil || v.Track.Dir == "" {
		t.Fatalf("no dir for %s: %v", track, err)
	}
	return v.Track.Dir
}

func TestTheHookAllowsATier2BuildByRuleWithoutTheDesk(t *testing.T) {
	id, _ := deskStarted(t)
	setTier(t, "cleanup", "2: product code")
	fastPermission(t, "1m")
	th := cardDir(t, "cleanup")
	seen := map[string]deskSeen{}
	if _, err := pollDesk(seen, true); err != nil {
		t.Fatal(err)
	}
	select {
	case out := <-rulePrompt(t, id, th, "go test ./..."):
		if d := hookDecisionOf(t, out); d["behavior"] != "allow" || len(d) != 1 {
			t.Errorf("decision %v", d)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the hook waited on a prompt a rule allows")
	}
	if lines, _ := pollDesk(seen, false); len(lines) != 0 {
		t.Errorf("the desk heard of a prompt a rule allowed: %q", lines)
	}
	h := readDesk(t).Handled
	if len(h) != 2 || h[1].Kind != "answered" || h[1].Did != "allowed by rule: a build or test in the track's folder" ||
		h[1].Asked != "Allow Bash: go test ./...?" {
		t.Errorf("not logged in Handled: %+v", h)
	}
	// Outside the folder, or a command no rule names, still goes to the desk.
	for i, c := range []struct{ cwd, cmd string }{{th, "git push origin main"}, {t.TempDir(), "go test ./..."}, {th, "make install"}} {
		got := rulePrompt(t, id, c.cwd, c.cmd)
		if line := questionOf(t, seen); !strings.Contains(line, c.cmd) {
			t.Errorf("%q from %s: question %q", c.cmd, c.cwd, line)
		}
		if out, code := do("permission-answer", fmt.Sprintf("D%d", i+1), "deny"); code != 0 {
			t.Fatalf("deny: %d %q", code, out)
		}
		<-got
	}
}

func TestNoRuleAllowsOnTier3OrNoTierOrEmilsSession(t *testing.T) {
	id, _ := deskStarted(t)
	fastPermission(t, "150ms")
	th := cardDir(t, "cleanup")
	for _, tier := range []string{"", "3: sends text to agents"} {
		if tier != "" {
			setTier(t, "cleanup", tier)
		}
		if out := <-rulePrompt(t, id, th, "go test ./..."); strings.Contains(out, `"allow"`) {
			t.Errorf("tier %q: the hook answered %q", tier, out)
		}
	}
	setTier(t, "cleanup", "2: product code")
	bgHook(t, map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": id, "prompt": "mine now"})
	if out := <-rulePrompt(t, id, th, "go test ./..."); strings.Contains(out, `"allow"`) {
		t.Errorf("the hook answered for Emil's session: %q", out)
	}
	for _, e := range readDesk(t).Handled {
		if strings.HasPrefix(e.Did, "allowed by rule") {
			t.Errorf("logged a rule's allow: %+v", e)
		}
	}
}
