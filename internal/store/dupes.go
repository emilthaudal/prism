package store

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"strings"
	"time"
)

// EMI-529: the same question reached Emil twice. Questions are compared by the PRs, tickets and
// links they name, and (D1231) by near-identical wording that names the same refs.

const (
	// dupOpenWindow is how recently a track's open question blocks a new one on the same refs.
	dupOpenWindow = 10 * time.Minute
	// dupAnsweredWindow is how long an answered question blocks its restatement.
	dupAnsweredWindow = time.Hour
)

// ErrDuplicateQuestion is AddQuestion refusing a question the track has open already.
var ErrDuplicateQuestion = errors.New("the track has an open question that asks the same")

// DuplicateError carries the open question a new one repeats.
type DuplicateError struct{ ID int64 }

func (e DuplicateError) Error() string {
	return fmt.Sprintf("D%d is open on this track and asks the same: answer or close it, or add --force", e.ID)
}
func (e DuplicateError) Unwrap() error { return ErrDuplicateQuestion }

var (
	refURL    = regexp.MustCompile(`https?://[^\s<>"')\]]+`)
	refGHPR   = regexp.MustCompile(`^https?://github\.com/[\w.-]+/[\w.-]+/pull/(\d+)`)
	refRepoPR = regexp.MustCompile(`[\w.-]+/[\w.-]+#(\d+)`)
	refPRNum  = regexp.MustCompile(`(?:^|[^\w/&])#(\d+)\b`)
	refKey    = regexp.MustCompile(`\b[A-Z][A-Z0-9]+-\d+\b`)
)

// refsOf are the PRs, tickets and links a text names. A PR is "#N" whichever way it is written:
// the comparison is within one track, so its repo is not told apart.
func refsOf(text string) map[string]bool {
	out := map[string]bool{}
	for _, u := range refURL.FindAllString(text, -1) {
		if m := refGHPR.FindStringSubmatch(u); m != nil {
			out["#"+m[1]] = true
		} else {
			out[strings.TrimRight(u, ".,;:!?")] = true
		}
	}
	text = refURL.ReplaceAllString(text, " ")
	for _, m := range refRepoPR.FindAllStringSubmatch(text, -1) {
		out["#"+m[1]] = true
	}
	text = refRepoPR.ReplaceAllString(text, " ")
	for _, m := range refPRNum.FindAllStringSubmatch(text, -1) {
		out["#"+m[1]] = true
	}
	for _, k := range refKey.FindAllString(text, -1) {
		out[k] = true
	}
	return out
}

func sharesRef(a, b map[string]bool) bool {
	for k := range a {
		if b[k] {
			return true
		}
	}
	return false
}

// questionRefs are the refs a question names in its words, options, evidence and links.
func questionRefs(q Question) map[string]bool {
	parts := []string{q.Question, q.Recommendation, strings.Join(q.Links, " ")}
	for _, o := range q.Options {
		parts = append(parts, o.Label, o.Description)
	}
	for _, e := range q.Evidence {
		parts = append(parts, e.Text, e.Source)
	}
	return refsOf(strings.Join(parts, " "))
}

// sharedQuestion is the first of the track's questions matching where that names a ref refs has.
func sharedQuestion(tx *wtx, trackID int64, refs map[string]bool, where string, args ...any) (Question, bool, error) {
	if len(refs) == 0 {
		return Question{}, false, nil
	}
	qs, err := queryQuestions(tx, `q.track_id = ? AND `+where, append([]any{trackID}, args...)...)
	if err != nil {
		return Question{}, false, err
	}
	for i := len(qs) - 1; i >= 0; i-- {
		if sharesRef(refs, questionRefs(qs[i])) {
			return qs[i], true, nil
		}
	}
	return Question{}, false, nil
}

// conveyorCovers is whether an open or lately answered "conveyor:" question on the track links the
// same confirm URL or names the same PRs as the ask text (the card ask restates the confirm).
func conveyorCovers(tx *wtx, trackID int64, text string, now time.Time) (bool, error) {
	_, ok, err := sharedQuestion(tx, trackID, refsOf(text),
		`q.question LIKE 'conveyor:%' AND ((q.answered_at IS NULL AND q.closed_at IS NULL) OR q.answered_at >= ?)`,
		fmtTime(now.Add(-dupAnsweredWindow)))
	return ok, err
}

// answeredRestated is the question the track answered in the last hour that names what the ask names.
func (s *Store) answeredRestated(tx *wtx, trackID int64, text string) (Question, bool, error) {
	return sharedQuestion(tx, trackID, refsOf(text), `q.answered_at IS NOT NULL AND q.answered_at >= ?`,
		fmtTime(s.now().Add(-dupAnsweredWindow)))
}

// openDuplicate is the track's open question that sp repeats: one raised in the last 10 minutes
// that names something sp names, or one of any age worded nearly as sp is.
func (s *Store) openDuplicate(tx *wtx, trackID int64, sp QuestionSpec) (Question, bool, error) {
	q := Question{Question: sp.Question, Links: sp.Links, Evidence: sp.Evidence, Options: sp.Options}
	dup, ok, err := sharedQuestion(tx, trackID, questionRefs(q),
		`q.answered_at IS NULL AND q.closed_at IS NULL AND q.created_at >= ?`, fmtTime(s.now().Add(-dupOpenWindow)))
	if ok || err != nil {
		return dup, ok, err
	}
	open, err := queryQuestions(tx, `q.track_id = ? AND q.answered_at IS NULL AND q.closed_at IS NULL`, trackID)
	if err != nil {
		return Question{}, false, err
	}
	for _, o := range open {
		if nearSame(o.Question, sp.Question) {
			return o, true, nil
		}
	}
	return Question{}, false, nil
}

var wordRE = regexp.MustCompile(`[\p{L}\p{N}]+`)

// nearSame is whether two questions say nearly the same thing (D1231: "merge
// b2b-customers-service #239 (tar 8.0.0)" and "merge whiteaway/b2b-customers-service#239 (tar
// 8.1.5)"): at least 80% of their words shared, and the same PRs, tickets and links, so "merge #232"
// and "merge #236" stay two questions.
func nearSame(a, b string) bool {
	if !maps.Equal(refsOf(a), refsOf(b)) {
		return false
	}
	wa, wb := words(a), words(b)
	if len(wa) < 4 || len(wb) < 4 {
		return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
	}
	shared := 0
	for w := range wa {
		if wb[w] {
			shared++
		}
	}
	return shared*5 >= (len(wa)+len(wb)-shared)*4
}

func words(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range wordRE.FindAllString(strings.ToLower(s), -1) {
		out[w] = true
	}
	return out
}
