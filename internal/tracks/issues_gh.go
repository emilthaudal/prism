package tracks

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

const issuePRLimit = "100"

// ghIssuePRs reads the PRs of the repo in dir, as ghEval picks the gh login, and reports the
// ones whose title, branch or body names key. Drafts do not count as open.
func ghIssuePRs(dir, key string) (prSignal, error) {
	var sig prSignal
	if !filepath.IsAbs(dir) {
		return sig, fmt.Errorf("dir %q is not an absolute path", dir)
	}
	remote, err := run(dir, "git", "remote", "get-url", "origin")
	if err != nil {
		return sig, fmt.Errorf("dir %s is not a git repo with an origin", dir)
	}
	env := os.Environ()
	if acct := ghAccountFor(dir, check{}, remote); acct != "" {
		token, err := run("", "gh", "auth", "token", "--user", acct)
		if err != nil {
			return sig, fmt.Errorf("gh auth token --user %s: %w", acct, withStderr(err))
		}
		env = append(env, "GH_TOKEN="+token)
	}
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", "pr", "list", "--state", "all", "--limit", issuePRLimit, "--search", key, "--json", "state,isDraft,title,headRefName,body")
	cmd.Dir, cmd.Env = dir, env
	b, err := cmd.Output()
	if err != nil {
		return sig, withStderr(err)
	}
	return issuePRSignal(b, key)
}

func issuePRSignal(b []byte, key string) (prSignal, error) {
	var prs []struct {
		State, Title, HeadRefName, Body string
		IsDraft                         bool
	}
	var sig prSignal
	if err := json.Unmarshal(b, &prs); err != nil {
		return sig, err
	}
	re := keyPattern(key)
	for _, p := range prs {
		if !re.MatchString(p.Title) && !re.MatchString(p.HeadRefName) && !re.MatchString(p.Body) {
			continue
		}
		switch {
		case p.State == "MERGED":
			sig.Merged = true
		case p.State == "OPEN" && !p.IsDraft:
			sig.Open = true
		}
	}
	return sig, nil
}
