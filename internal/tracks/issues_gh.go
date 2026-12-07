package tracks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

const issuePRLimit = "100"

// ghIssuePRs reads the PRs of the repo in dir, as ghEval picks the gh login, and reports the
// ones whose title, branch or body names key. Drafts do not count as open.
// When dir is no repo, such as a folder of repos, it reads the recent PRs of repos, the repos the
// track names, instead.
func ghIssuePRs(dir string, repos []string, key string) (prSignal, error) {
	var sig prSignal
	if !filepath.IsAbs(dir) {
		return sig, fmt.Errorf("dir %q is not an absolute path", dir)
	}
	remote, err := run(dir, "git", "remote", "get-url", "origin")
	if err != nil && len(repos) > 0 {
		return reposIssuePRs(dir, repos, key)
	}
	if err != nil {
		return sig, fmt.Errorf("dir %s is not a git repo with an origin, and the track links no PR to find the repo by", dir)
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

// repoPRsTTL keeps one listing of a repo's PRs for every issue key a check run asks about: a
// track with nine keys over nine repos makes nine gh calls, not eighty-one.
const repoPRsTTL = time.Minute

type repoPRs struct {
	at  time.Time
	b   []byte
	err error
}

var (
	repoPRsMu    sync.Mutex
	repoPRsCache = map[string]repoPRs{}
	// listRepoPRs is gh pr list for one owner/repo; a var so tests need no gh.
	listRepoPRs = ghListRepoPRs
)

// reposIssuePRs joins what each repo's recent PRs say about key. An error from one repo is
// reported, and the others still count.
func reposIssuePRs(dir string, repos []string, key string) (prSignal, error) {
	var sig prSignal
	var errs []error
	for _, repo := range repos {
		repoPRsMu.Lock()
		c, ok := repoPRsCache[repo]
		if !ok || time.Since(c.at) > repoPRsTTL {
			c.b, c.err = listRepoPRs(dir, repo)
			c.at = time.Now()
			repoPRsCache[repo] = c
		}
		repoPRsMu.Unlock()
		if c.err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", repo, c.err))
			continue
		}
		s, err := issuePRSignal(c.b, key)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", repo, err))
			continue
		}
		sig.Open, sig.Merged = sig.Open || s.Open, sig.Merged || s.Merged
	}
	return sig, errors.Join(errs...)
}

func ghListRepoPRs(dir, repo string) ([]byte, error) {
	env := os.Environ()
	if acct := ghAccountFor(dir, check{kind: "pr", arg: repo + "#0"}, ""); acct != "" {
		token, err := run("", "gh", "auth", "token", "--user", acct)
		if err != nil {
			return nil, fmt.Errorf("gh auth token --user %s: %w", acct, withStderr(err))
		}
		env = append(env, "GH_TOKEN="+token)
	}
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", "pr", "list", "--repo", repo, "--state", "all", "--limit", issuePRLimit, "--json", "state,isDraft,title,headRefName,body")
	cmd.Env = env
	b, err := cmd.Output()
	return b, withStderr(err)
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
