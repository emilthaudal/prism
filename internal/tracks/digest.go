package tracks

import (
	"regexp"
	"strings"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

// digestTimes are the local times of day (hour, minute) at which the decisions held for factory
// tracks reach Emil as one digest (EMI-550). Change the pair here.
var digestTimes = [][2]int{{9, 0}, {13, 30}}

// nextDigest is the first digest time after t, in t's location.
func nextDigest(t time.Time) time.Time {
	for day := 0; day < 2; day++ {
		for _, hm := range digestTimes {
			at := time.Date(t.Year(), t.Month(), t.Day()+day, hm[0], hm[1], 0, 0, t.Location())
			if at.After(t) {
				return at
			}
		}
	}
	return t
}

// lastDigest is the latest digest time at or before t. It changes only when a digest is due, so
// the server uses it to look again then.
func lastDigest(t time.Time) time.Time {
	var best time.Time
	for day := -1; day <= 0; day++ {
		for _, hm := range digestTimes {
			at := time.Date(t.Year(), t.Month(), t.Day()+day, hm[0], hm[1], 0, 0, t.Location())
			if !at.After(t) && at.After(best) {
				best = at
			}
		}
	}
	return best
}

var (
	tier3Re   = regexp.MustCompile("(?i)tier[ -]?3")
	prodBadRe = regexp.MustCompile("(?i)production.*(unhealthy|failing|down|rollback)|(unhealthy|failing|down|rollback).*production")
)

// interruptsAtOnce is whether a decision on a factory track skips the digest: a tier-3 go, a
// report that production is unhealthy after a deploy, or one that blocks every factory slot.
// A Conveyor confirm is immediate too: the store holds no expiry for its request, so it cannot
// be told to outlast the next digest (EMI-550).
func interruptsAtOnce(q store.Question, blocksAllSlots bool) bool {
	text := q.Question
	for _, o := range q.Options {
		text += " " + o.Label + " " + o.Description
	}
	return blocksAllSlots || strings.HasPrefix(q.Question, "conveyor:") || tier3Re.MatchString(text) || prodBadRe.MatchString(text)
}

// decisionHeld is whether a decision waits for the next digest at now: it is open, on a factory
// track, interrupts for none of the reasons above, and no digest has come since it was raised.
func decisionHeld(q store.Question, factory, blocksAllSlots bool, now time.Time) bool {
	return factory && q.Open() && q.AnsweredAt.IsZero() && !interruptsAtOnce(q, blocksAllSlots) &&
		now.Before(nextDigest(q.CreatedAt.In(now.Location())))
}

// factoryBlocked is whether every open factory track has an open decision.
func factoryBlocked(factory []string, open []store.Question) bool {
	if len(factory) == 0 {
		return false
	}
	has := map[string]bool{}
	for _, q := range open {
		if q.AnsweredAt.IsZero() && q.Open() {
			has[q.Track] = true
		}
	}
	for _, name := range factory {
		if !has[name] {
			return false
		}
	}
	return true
}
