package tracks

import (
	"os"
	"os/exec"
	"strings"
)

// notQueued says a PR is green, has no reviewer requested and is not in the review queue.
// TRACKS_REVIEW_QUEUE_CMD names the queue: a command that gets the PR ref (owner/repo#N) as its
// last argument and exits 0 when the PR is queued. Unset, the rule is off. A command that
// cannot run says nothing, so a broken queue never wakes anyone.
func notQueued(eval evaluator, dir, pr string) bool {
	argv := strings.Fields(os.Getenv("TRACKS_REVIEW_QUEUE_CMD"))
	if len(argv) == 0 {
		return false
	}
	chk, ok := parseCheck("pr " + pr + " merged")
	if !ok {
		return false
	}
	chk.want = "unreviewed"
	if got, err := eval(dir, chk); err != nil || got != yes {
		return false
	}
	err := exec.Command(argv[0], append(argv[1:], pr)...).Run()
	ee, exited := err.(*exec.ExitError)
	return exited && ee.ExitCode() == 1
}
