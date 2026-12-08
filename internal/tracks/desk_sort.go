package tracks

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

// The desk's sorter (EMI-512). Every event prism server holds for the desk used to start an
// Opus turn, and three in four of those turns only noted it (23-30 Nov: 924 of 1,235). So a
// line that never needs the desk goes to its handled log without a turn, and a done report from
// a track that a check will wake again goes past Haiku first: only Haiku's "quiet" holds it back.

const (
	// deskSorterEnv set to "off" sends every done report to the desk, as before EMI-512.
	deskSorterEnv = "TRACKS_DESK_SORTER"
	// deliveredNote and startedFromQueue begin and join the watch's lines for a held note that
	// went out and a queued start that began: news to the desk, never work for it.
	deliveredNote    = "delivered note to "
	startedFromQueue = " started from the queue as "
)

var (
	// deskSettle is how long an idle desk waits for the events to stop before its turn, and
	// deskSettleMax how long at most after the first, so a burst goes in as one turn (Superego's
	// report batching). Emil's messages never wait.
	deskSettle    = 5 * time.Second
	deskSettleMax = 30 * time.Second
	// deskSortWait bounds one sorter call; past it the report goes to the desk.
	deskSortWait = 20 * time.Second
	// deskSorter is Haiku's verdict on one report; tests replace it.
	deskSorter = haikuSort
)

// sortPrompt is the sorter's system prompt. On 80 done reports from 23-30 Nov it held back 13
// of 40 the desk only noted and let through 35 of 40 it acted on; the card guard (doneSortable)
// catches the misses that were nudges for a session nothing would wake.
const sortPrompt = `You sort reports for the desk, an agent that oversees Emil's coding sessions. A session just ended its turn with the report below. Waking the desk costs a lot, and most reports are progress it only notes.

The desk acts only to:
- merge or install a branch the session says is finished and left for the desk or Emil to merge
- close a track whose session says the goal is met, or that it closed
- answer a question, decision, approval or permission the session asks for
- nudge a session that stopped with nothing set to wake it, or that is stuck, failing or blocked
- pass a fact from one track to another

Answer desk when the report needs one of these, or when you are unsure. Answer quiet when the session reports progress and carries on by itself: it names its own next step, or it waits on CI, a review, a deploy, a pipeline or a check it has set. Work the session did itself, such as a merge, a deploy or a fix it pushed, is progress, not a reason to wake the desk.

Reply with exactly one word: quiet or desk.`

// haikuSort asks Haiku about one report, with no tools, settings, hooks or saved session, so
// the call can't act or write a card.
func haikuSort(ctx context.Context, report string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, deskSortWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, "claude", "-p", "--model", "haiku", "--tools", "", "--strict-mcp-config",
		"--setting-sources", "", "--settings", `{"disableAllHooks":true}`, "--no-session-persistence",
		"--output-format", "text", "--system-prompt", sortPrompt, "--", report)
	cmd.Dir = os.TempDir()
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return slices.Contains(headlessEnvDrop, k)
	})
	out, err := cmd.Output()
	return strings.ToLower(strings.TrimSpace(string(out))), err
}

// doneSortable is whether a done report may skip the desk when the sorter calls it quiet: its
// track has a check that wakes the session again, asks Emil nothing, and has a milestone left.
// Without a check the session may be stuck, an ask needs someone, and a met plan may be finished
// work to merge or close, so each of those always reaches the desk.
func doneSortable(v store.View, ms []store.Milestone) bool {
	if len(v.Asks) > 0 || strings.TrimSpace(v.Track.Check) == "" {
		return false
	}
	return len(ms) == 0 || slices.ContainsFunc(ms, func(m store.Milestone) bool { return !m.Done() })
}

// sortDone is the indexes of evs whose done reports the sorter held back. It reads the cards
// only when there is a done report to sort, and anything that fails sends the report on.
func (r *deskRunner) sortDone(evs []deskEvent) map[int]bool {
	if os.Getenv(deskSorterEnv) == "off" {
		return nil
	}
	var idx []int
	loops := activeLoops()
	for i, e := range evs {
		if text := strings.TrimSpace(e.text); e.outcome != "done" || e.interim || e.session == "" || e.track == "" || text == "" || text == "no message" {
			continue
		}
		if l, ok := loops[e.track]; ok && l.owns(e.session) {
			continue
		}
		idx = append(idx, i)
	}
	if len(idx) == 0 {
		return nil
	}
	var (
		views []store.View
		ms    map[int64][]store.Milestone
	)
	if err := withBareStore(func(st *store.Store) (err error) {
		if views, err = st.LiveTracks(); err != nil {
			return err
		}
		ms, err = st.AllMilestones()
		return err
	}); err != nil {
		r.logf("reading the cards to sort done reports: %v", err)
		return nil
	}
	held := map[int]bool{}
	for _, i := range idx {
		e := evs[i]
		j := slices.IndexFunc(views, func(v store.View) bool { return v.Track.Name == e.track })
		if j < 0 || !doneSortable(views[j], ms[views[j].Track.ID]) {
			continue
		}
		verdict, err := deskSorter(context.Background(), cleanText(e.text))
		if err != nil {
			r.logf("sorting %s's done report: %v; it goes to the desk", e.track, err)
			continue
		}
		if verdict != "quiet" {
			continue
		}
		label := sessionLabel(e.track, "", e.session)
		if r.hold(e.track, heldDid(label, "done, held back by the sorter", e.text), label+" done") {
			held[i] = true
		}
	}
	return held
}

// heldLine is the label of a watch line that never needs the desk, "" for any other line.
func heldLine(line string) string {
	if label, ok := strings.CutPrefix(line, deliveredNote); ok {
		return "note delivered to " + label
	}
	// The track name has no spaces, so a report that quotes the phrase is never taken for one.
	if track, _, ok := strings.Cut(line, startedFromQueue); ok && track != "" && !strings.ContainsAny(track, " :") {
		return track + " started from the queue"
	}
	if track, rest, ok := strings.Cut(line, freshStarted); ok && track != "" && !strings.ContainsAny(track, " :") && !strings.Contains(rest, " ") {
		return track + " went on in a fresh session"
	}
	return ""
}
