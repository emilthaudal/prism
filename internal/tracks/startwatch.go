package tracks

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

const (
	// dialogFooter ends every Claude Code start-up dialog (folder trust, a project's MCP
	// servers); a background session has nobody to answer one.
	dialogFooter = "Enter to confirm · Esc to cancel"
	// workingMark is on Claude's screen while it works on a turn.
	workingMark = "esc to interrupt"
)

var (
	// startWait is how long watchStart watches a new session for its agent to take its prompt or
	// stop at a dialog; startPoll is how often it looks.
	startWait = 10 * time.Second
	startPoll = 500 * time.Millisecond
	// startScreen and startState read the new session's block; tests replace them.
	startScreen = func(sid, block string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), rexTimeout)
		defer cancel()
		b, err := rexRun(ctx, "capture", "-s", sid, "-b", block, "--trim")
		return string(b), err
	}
	startState = func(sid, block string) rexResult { return fetchSession(sid, block, "") }
)

// claudeConfigPath is the file Claude Code keeps its per-folder trust in.
func claudeConfigPath() string {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return filepath.Join(d, ".claude.json")
	}
	return filepath.Join(userHome(), ".claude.json")
}

// noTrustedFolder says why Claude would surely stop a new session in dir at its trust prompt:
// neither dir nor a folder above it is trusted. Whether a trusted folder still prompts (for
// its own settings or MCP servers) is seen only once the session runs, by watchStart.
func noTrustedFolder(dir string) string {
	path := claudeConfigPath()
	b, err := os.ReadFile(path)
	if err != nil {
		return "could not read Claude's trusted folders in " + path + ": " + err.Error()
	}
	var doc struct {
		Projects map[string]struct {
			HasTrustDialogAccepted bool `json:"hasTrustDialogAccepted"`
		} `json:"projects"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return "could not read Claude's trusted folders in " + path + ": " + err.Error()
	}
	dirs := []string{dir}
	if real, err := filepath.EvalSymlinks(dir); err == nil && real != dir {
		dirs = append(dirs, real)
	}
	for _, d := range dirs {
		for p := d; ; p = filepath.Dir(p) {
			if doc.Projects[p].HasTrustDialogAccepted {
				return ""
			}
			if p == filepath.Dir(p) {
				break
			}
		}
	}
	return "Claude has not trusted " + dir + " or a folder above it, so the session would wait at the trust prompt with nobody to answer: open claude in " + dir + " once and trust it, or start in a folder Claude already trusts"
}

// dialogText is the question of the dialog on screen: the lines above its footer, back to the
// rule Claude draws above it, made one line.
func dialogText(screen string) string {
	lines := strings.Split(ansi.Strip(screen), "\n")
	end := -1
	for i, l := range lines {
		if strings.Contains(l, dialogFooter) {
			end = i
		}
	}
	if end < 0 {
		return ""
	}
	start := 0
	for i := end - 1; i >= 0; i-- {
		if t := strings.TrimSpace(lines[i]); t != "" && strings.Trim(t, "─") == "" {
			start = i + 1
			break
		}
	}
	body := lines[start:end]
	if !strings.Contains(strings.Join(body, " "), "Quick safety check") {
		return oneLine(strings.Join(body, " "))
	}
	// The trust dialog's own paragraph is the same every time; its reason sits under the ⚠.
	q := "Claude asks whether to trust the folder"
	for i, l := range body {
		if !strings.HasPrefix(strings.TrimSpace(l), "⚠") {
			continue
		}
		j := i
		for j < len(body) && strings.TrimSpace(body[j]) != "" {
			j++
		}
		q += ": " + oneLine(strings.Join(body[i:j], " "))
		break
	}
	return q
}

// watchStart watches a new session's block until its agent takes its prompt (Rex says it is
// working, or Claude's screen says so) or stops at a start-up dialog. dialog is that dialog's
// text; started is false when neither showed within startWait.
func watchStart(sid, block string) (dialog string, started bool) {
	deadline := time.Now().Add(startWait)
	for {
		screen, err := startScreen(sid, block)
		if err == nil {
			if d := dialogText(screen); d != "" {
				return d, false
			}
			if strings.Contains(screen, workingMark) {
				return "", true
			}
		}
		if r := startState(sid, block); !r.failed && r.found && !r.state.Exited && r.state.State == "working" {
			return "", true
		}
		if time.Now().After(deadline) {
			return "", false
		}
		time.Sleep(startPoll)
	}
}
