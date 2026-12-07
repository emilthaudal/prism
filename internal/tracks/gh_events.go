package tracks

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// EMI-472: prism server listens to GitHub PR events (gh event listen) for each open track whose
// check: names a PR. An event only runs that track's check sooner; it never decides an answer,
// and the poll stays the fallback.

const (
	ghEventTypes     = "com.github.pull_request.review.submitted.v1,com.github.pull_request.state.changed.v1,com.github.pull_request.head.changed.v1,com.github.pull_request.merge_conflict.v1,com.github.pull_request.check_suite.status.changed.v1"
	ghEventExpiry    = 23 * time.Hour // subscriptions expire after 24h
	ghEventReconcile = 30 * time.Second
	ghEventBackMin   = 5 * time.Second
	ghEventBackMax   = 5 * time.Minute
)

var errNotEnrolled = errors.New("account is not enrolled in GitHub Event Streams")

// eventSource listens to one PR's events as one account ("" is gh's own login). Listen calls
// onEvent per event and returns when the stream ends, ctx ends or after ghEventExpiry.
type eventSource interface {
	Listen(ctx context.Context, acct, prURL string, onEvent func()) error
	Delete(acct, prURL string) error
}

type prTarget struct{ acct, url string }

// ghTargets maps each open track whose check names a PR to the PR URL and the account that
// owns it, the same account ghEval would use.
func ghTargets(cards []*Card) map[string]prTarget {
	out := map[string]prTarget{}
	for _, c := range cards {
		chk, ok := parseCheck(c.Meta["check"])
		if !ok || chk.kind != "pr" || c.mode() == "parked" {
			continue
		}
		repo, n, named := strings.Cut(chk.arg, "#")
		remote := ""
		if !named {
			remote, _ = run(c.Meta["dir"], "git", "remote", "get-url", "origin")
			m := remoteRepo.FindStringSubmatch(remote)
			if m == nil {
				continue
			}
			repo, n = m[1], chk.arg
		}
		out[c.Name] = prTarget{ghAccountFor(c.Meta["dir"], chk, remote), "https://github.com/" + repo + "/pull/" + n}
	}
	return out
}

var remoteRepo = regexp.MustCompile(`github\.com[:/]([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+?)(?:\.git)?/?$`)

// ghWatch is one PR's listener and the tracks it wakes. Two tracks waiting on one PR share it:
// a listener of their own each would delete the other's subscription, which gh keys by the PR
// (as-1997 and agents-md-docs-prs on rma-platform#221, 7 Dec).
type ghWatch struct {
	cancel context.CancelFunc
	names  []string
}

type ghWatcher struct {
	src  eventSource
	wake func(track string)
	logf func(format string, a ...any)
	back func(failures int) time.Duration

	mu      sync.Mutex
	running map[prTarget]ghWatch
	denied  map[string]bool // accounts that answered 403
	wg      sync.WaitGroup
}

func newGhWatcher(src eventSource, wake func(string), logf func(string, ...any)) *ghWatcher {
	return &ghWatcher{src: src, wake: wake, logf: logf, running: map[prTarget]ghWatch{}, denied: map[string]bool{},
		back: func(n int) time.Duration { return min(ghEventBackMin<<min(n, 6), ghEventBackMax) }}
}

// reconcile starts a listener for each PR the open tracks newly name, and stops the one of each
// PR no track names any more, deleting its subscription.
func (w *ghWatcher) reconcile(ctx context.Context, want map[string]prTarget) {
	byPR := map[prTarget][]string{}
	for name, t := range want {
		byPR[t] = append(byPR[t], name)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for t, cur := range w.running {
		names, ok := byPR[t]
		if ok {
			cur.names = names
			w.running[t] = cur
			continue
		}
		cur.cancel()
		delete(w.running, t)
		go func() {
			if err := w.src.Delete(t.acct, t.url); err != nil {
				w.logf("deleting the event subscription for %s: %v", t.url, err)
			}
		}()
	}
	for t, names := range byPR {
		if _, ok := w.running[t]; ok || w.denied[t.acct] {
			continue
		}
		lctx, cancel := context.WithCancel(ctx)
		w.running[t] = ghWatch{cancel, names}
		w.wg.Add(1)
		go func() { defer w.wg.Done(); w.listen(lctx, t) }()
	}
}

// wakeAll wakes each track that names the PR.
func (w *ghWatcher) wakeAll(t prTarget) {
	w.mu.Lock()
	names := slices.Clone(w.running[t].names)
	w.mu.Unlock()
	for _, n := range names {
		w.wake(n)
	}
}

// listen keeps one listener alive, restarting it with backoff, until ctx ends or the account
// turns out not to be enrolled.
func (w *ghWatcher) listen(ctx context.Context, t prTarget) {
	failures := 0
	for ctx.Err() == nil {
		started := time.Now()
		err := w.src.Listen(ctx, t.acct, t.url, func() { w.wakeAll(t) })
		if ctx.Err() != nil {
			return
		}
		switch {
		case errors.Is(err, errNotEnrolled):
			w.mu.Lock()
			w.denied[t.acct] = true
			w.mu.Unlock()
			w.logf("GitHub account %q is not enrolled in Event Streams; tracks poll instead", t.acct)
			return
		case time.Since(started) >= ghEventExpiry:
			// Re-subscribe: the old subscription is about to expire, so a fresh one replaces it.
			failures = 0
			_ = w.src.Delete(t.acct, t.url)
			continue
		}
		w.logf("event listener for %s ended (%v); restarting", t.url, err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(w.back(failures)):
		}
		failures++
	}
}

func (w *ghWatcher) stop() {
	w.mu.Lock()
	for t, cur := range w.running {
		cur.cancel()
		delete(w.running, t)
	}
	w.mu.Unlock()
	w.wg.Wait()
}

// run reconciles from the open tracks until ctx ends. Events wake one track at a time, so a
// burst never runs two checks at once.
func (w *ghWatcher) run(ctx context.Context, cards func() []*Card) {
	defer w.stop()
	for {
		w.reconcile(ctx, ghTargets(cards()))
		select {
		case <-ctx.Done():
			return
		case <-time.After(ghEventReconcile):
		}
	}
}

// ghEvents is the real eventSource: gh event listen as the account, one process per PR.
type ghEvents struct{}

func ghEnv(acct string) ([]string, error) {
	env := os.Environ()
	if acct == "" {
		return env, nil
	}
	token, err := run("", "gh", "auth", "token", "--user", acct)
	if err != nil {
		return nil, fmt.Errorf("gh auth token --user %s: %w", acct, withStderr(err))
	}
	return append(env, "GH_TOKEN="+token), nil
}

func (ghEvents) Listen(ctx context.Context, acct, prURL string, onEvent func()) error {
	env, err := ghEnv(acct)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, ghEventExpiry)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", "event", "listen", "--follow", "--resource", prURL, "--event", ghEventTypes)
	cmd.Env, cmd.WaitDelay = env, waitDelay
	stderr := &strings.Builder{}
	cmd.Stderr = stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	sc := bufio.NewScanner(out)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		onEvent()
	}
	_, _ = io.Copy(io.Discard, out)
	err = cmd.Wait()
	if msg := stderr.String(); strings.Contains(msg, "403") {
		return errNotEnrolled
	} else if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(msg))
	}
	return err
}

// Delete removes the subscription for the PR: gh event listen does not delete it on exit.
func (ghEvents) Delete(acct, prURL string) error {
	env, err := ghEnv(acct)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	list := exec.CommandContext(ctx, "gh", "event", "subscription", "list", "--limit", "100", "--json", "id,resourceUrl", "--jq", ".[] | select(.resourceUrl == \""+prURL+"\") | .id")
	list.Env = env
	b, err := list.Output()
	if err != nil {
		return withStderr(err)
	}
	for _, id := range strings.Fields(string(b)) {
		del := exec.CommandContext(ctx, "gh", "event", "subscription", "delete", id)
		del.Env = env
		if err := del.Run(); err != nil {
			return err
		}
	}
	return nil
}

var (
	wakeMu sync.Mutex
	// wakeBusyWait and wakeBusyStep bound how long a wake waits out a check run that holds the
	// lock; vars so a test need not wait seconds.
	wakeBusyWait, wakeBusyStep = 2 * time.Minute, 5 * time.Second
)

// wakeTrack runs the one track's check now, outside the poll. A wake that lands while the poll
// runs waits for it, since the poll may have read the PR before the event and would leave the
// track asleep another ten minutes (security-bumps-dec7, 7 Dec).
func wakeTrack(name string, errw io.Writer) {
	if !storeOn() {
		return
	}
	wakeMu.Lock()
	defer wakeMu.Unlock()
	err := runChecksStoreFor(name, false, ghEval, io.Discard, errw)
	for end := time.Now().Add(wakeBusyWait); errors.Is(err, errChecksBusy) && time.Now().Before(end); {
		time.Sleep(wakeBusyStep)
		err = runChecksStoreFor(name, false, ghEval, io.Discard, errw)
	}
	if err != nil {
		fmt.Fprintf(errw, "prism server: waking %s's check: %v\n", name, err)
	}
}
