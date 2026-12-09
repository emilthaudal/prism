package tracks

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

const auditUsage = "usage: tracks audit [--since DURATION | --from TIME] [--json]"

// The rules of docs/audit.md, numbered as there.
var auditRules = []string{
	1: "every answer reaches its session exactly once",
	2: "no question is raised again once answered",
	3: "nothing is sent to a parked or closed track",
	4: "no desk send lands after an answer it hadn't seen",
	5: "no session waits with nothing that would wake it",
	6: "milestones follow the work",
}

const (
	// auditGrace is how long an answer may take to reach its session, and how long a desk
	// session may sit idle before rule 5 reads it as waiting.
	auditGrace = 10 * time.Minute
	// auditSameNote is how far apart an answer and the note that carries it are stamped.
	auditSameNote = 2 * time.Second
	// auditOverlap is the share of words two questions on a track must share to mean the same.
	auditOverlap  = 0.6
	auditMinWords = 4
	// auditMilestoneDrift is how long a card may keep changing after its milestones last did.
	auditMilestoneDrift = 24 * time.Hour
	// auditMaxMilestones is the longest list a track keeps.
	auditMaxMilestones = 7
)

type auditFinding struct {
	Rule     int       `json:"rule"`
	At       time.Time `json:"at"`
	Track    string    `json:"track,omitempty"`
	D        int64     `json:"d,omitempty"`
	Earlier  int64     `json:"earlier_d,omitempty"`
	Messages []int64   `json:"messages,omitempty"`
	Session  string    `json:"session,omitempty"`
	// Now marks a rule 5 or 6 finding about the state at the end of the log, kept whatever the window.
	Now bool   `json:"now,omitempty"`
	Why string `json:"why"`
}

func auditCmd(args []string, out io.Writer) error {
	fl := flag.NewFlagSet("audit", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	since := fl.String("since", "14d", "")
	fromText := fl.String("from", "", "")
	asJSON := fl.Bool("json", false, "")
	if err := fl.Parse(args); err != nil || fl.NArg() != 0 {
		return errors.New(auditUsage)
	}
	if !dbExists() {
		return errors.New("tracks audit " + needsStore)
	}
	log, err := store.ReadAudit(dbPath())
	if err != nil {
		return err
	}
	to := log.Newest
	if to.IsZero() {
		to = time.Now()
	}
	var from time.Time
	if *fromText != "" {
		if from, err = parseAuditTime(*fromText); err != nil {
			return fmt.Errorf("--from: %w", err)
		}
	} else {
		d, err := parseAuditDuration(*since)
		if err != nil {
			return fmt.Errorf("--since: %w", err)
		}
		from = to.Add(-d)
	}
	fs := audit(log, from, to)
	if *asJSON {
		counts := map[string]int{}
		for r := 1; r < len(auditRules); r++ {
			counts[fmt.Sprint(r)] = 0
		}
		for _, f := range fs {
			counts[fmt.Sprint(f.Rule)]++
		}
		if fs == nil {
			fs = []auditFinding{}
		}
		b, err := json.MarshalIndent(map[string]any{"from": from.UTC(), "to": to.UTC(), "counts": counts, "findings": fs}, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, string(b))
		return err
	}
	_, err = fmt.Fprint(out, renderAudit(fs, from, to))
	return err
}

// parseAuditDuration is time.ParseDuration that also takes whole days, as 14d.
func parseAuditDuration(s string) (time.Duration, error) {
	var days int
	if _, err := fmt.Sscanf(s, "%dd", &days); err == nil && fmt.Sprintf("%dd", days) == s && days > 0 {
		return time.Duration(days) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err == nil && d <= 0 {
		err = errors.New("must be positive")
	}
	return d, err
}

func parseAuditTime(s string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("%q is not a time: use 2006-01-02, 2006-01-02T15:04 or RFC 3339", s)
}

func renderAudit(fs []auditFinding, from, to time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "tracks audit, %s to %s\n", from.Local().Format("Jan 2 15:04"), to.Local().Format("Jan 2 15:04"))
	byRule := map[int][]auditFinding{}
	for _, f := range fs {
		byRule[f.Rule] = append(byRule[f.Rule], f)
	}
	var counts []string
	for r := 1; r < len(auditRules); r++ {
		counts = append(counts, fmt.Sprintf("rule %d: %d", r, len(byRule[r])))
	}
	fmt.Fprintf(&b, "summary: %s (%d in all)\n", strings.Join(counts, " · "), len(fs))
	for r := 1; r < len(auditRules); r++ {
		fmt.Fprintf(&b, "\nRule %d, %s: %d\n", r, auditRules[r], len(byRule[r]))
		for _, f := range byRule[r] {
			ids := []string{f.At.Local().Format("Jan 2 15:04")}
			if f.D != 0 {
				ids = append(ids, decisionLabel(f.D))
			}
			if f.Earlier != 0 {
				ids = append(ids, "earlier "+decisionLabel(f.Earlier))
			}
			if f.Track != "" {
				ids = append(ids, f.Track)
			}
			for _, m := range f.Messages {
				ids = append(ids, fmt.Sprintf("message #%d", m))
			}
			if f.Session != "" {
				ids = append(ids, "session "+shortSession(f.Session))
			}
			fmt.Fprintf(&b, "  %s\n      %s\n", strings.Join(ids, " · "), f.Why)
		}
	}
	return b.String()
}

func shortSession(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func clock(t time.Time) string { return t.Local().Format("Jan 2 15:04") }

// auditIndex is the log arranged for the rules.
type auditIndex struct {
	log          store.AuditLog
	track        map[int64]store.AuditTrack
	sessionTrack map[string]int64
	sessions     map[int64][]store.AuditSession
	cursor       map[string]int64
	message      map[int64]store.AuditMessage
	// cursorFrom is when the first answer went out as a row, the start of the cursor model.
	cursorFrom time.Time
	questions  map[int64]store.Question
	// emilAnswers are Emil's answers to questions on a track, oldest first.
	emilAnswers map[int64][]store.Question
	// states are each track's parked and closed spans.
	states map[int64][]trackSpan
}

func indexAudit(log store.AuditLog) *auditIndex {
	x := &auditIndex{log: log, track: map[int64]store.AuditTrack{}, sessionTrack: map[string]int64{},
		cursor: map[string]int64{}, message: map[int64]store.AuditMessage{},
		sessions: map[int64][]store.AuditSession{}, questions: map[int64]store.Question{}, emilAnswers: map[int64][]store.Question{}}
	for _, t := range log.Tracks {
		x.track[t.ID] = t
	}
	for _, s := range log.Sessions {
		x.sessionTrack[s.ID] = s.TrackID
		x.sessions[s.TrackID] = append(x.sessions[s.TrackID], s)
		x.cursor[s.ID] = s.Cursor
	}
	for _, m := range log.Messages {
		x.message[m.ID] = m
	}
	for _, q := range log.Questions {
		x.questions[q.ID] = q
		if _, ok := log.QuestionRow[q.ID]; ok && !q.AnsweredAt.IsZero() && (x.cursorFrom.IsZero() || q.AnsweredAt.Before(x.cursorFrom)) {
			x.cursorFrom = q.AnsweredAt
		}
		if q.TrackID != 0 && q.AnsweredBy == "emil" && !q.AnsweredAt.IsZero() {
			x.emilAnswers[q.TrackID] = append(x.emilAnswers[q.TrackID], q)
		}
	}
	for id := range x.emilAnswers {
		slices.SortFunc(x.emilAnswers[id], func(a, b store.Question) int { return a.AnsweredAt.Compare(b.AnsweredAt) })
	}
	x.states = trackSpans(log, x.emilAnswers)
	return x
}

func (x *auditIndex) trackName(id int64) string { return x.track[id].Name }

// audit checks the log against the six rules and returns each break whose time falls from
// from to to, by rule and then time. The snapshots of rules 5 and 6 are always kept.
func audit(log store.AuditLog, from, to time.Time) []auditFinding {
	x := indexAudit(log)
	var all []auditFinding
	all = append(all, x.ruleDelivery(to)...)
	all = append(all, x.ruleRepeat()...)
	all = append(all, x.ruleParked()...)
	all = append(all, x.ruleUnseen()...)
	all = append(all, x.ruleWake(to)...)
	all = append(all, x.ruleMilestones()...)
	var out []auditFinding
	for _, f := range all {
		if !f.Now && (f.At.Before(from) || f.At.After(to)) {
			continue
		}
		out = append(out, f)
	}
	slices.SortStableFunc(out, func(a, b auditFinding) int {
		if a.Rule != b.Rule {
			return a.Rule - b.Rule
		}
		return a.At.Compare(b.At)
	})
	return out
}

func isAnswerNote(m store.AuditMessage) bool {
	return m.From == "emil" && m.Kind == "note" && strings.HasPrefix(m.Text, "Emil's answer")
}

func isDeskSend(m store.AuditMessage) bool {
	return (m.From == "desk" || m.From == "system") && m.Kind == "note" && !strings.HasPrefix(m.Text, "/track ")
}

// carrier is the note that took q's answer to its session: one of Emil's answer notes to a
// session of q's track, stamped with the answer.
func (x *auditIndex) carrier(q store.Question) (store.AuditMessage, bool) {
	for _, m := range x.log.Messages {
		if isAnswerNote(m) && x.sessionTrack[m.Session] == q.TrackID && absDur(m.CreatedAt.Sub(q.AnsweredAt)) <= auditSameNote {
			return m, true
		}
	}
	return store.AuditMessage{}, false
}

func absDur(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

var relayRe = regexp.MustCompile(`(?i)\banswered (D\d+)\b`)

// ruleDelivery is rule 1: an answer to a track's question that never reached its session, or
// reached it twice. An answer carried by a row is judged by its session's cursor; one from before
// the cursor model by its stamps and notes, as before.
func (x *auditIndex) ruleDelivery(to time.Time) []auditFinding {
	var out []auditFinding
	for _, q := range x.log.Questions {
		if q.From != "agent" || q.TrackID == 0 || q.AnsweredAt.IsZero() || to.Sub(q.AnsweredAt) < auditGrace {
			continue
		}
		f := auditFinding{Rule: 1, At: q.AnsweredAt, Track: x.trackName(q.TrackID), D: q.ID, Session: q.SessionID}
		if id, ok := x.log.QuestionRow[q.ID]; ok {
			m := x.message[id]
			f.Messages, f.Session = []int64{id}, m.Session
			if c := x.cursor[m.Session]; c < id {
				f.Why = fmt.Sprintf("answered by %s at %s; row #%d that carries it is past its session's cursor (%d): never taken in", q.AnsweredBy, clock(q.AnsweredAt), id, c)
				out = append(out, f)
			}
			continue
		}
		if !x.cursorFrom.IsZero() && !q.AnsweredAt.Before(x.cursorFrom) && !q.DeliveredAt.IsZero() {
			f.Why = fmt.Sprintf("answered by %s at %s and typed into a Rex pane, outside the cursor: no row shows it was taken in once", q.AnsweredBy, clock(q.AnsweredAt))
			out = append(out, f)
			continue
		}
		note, carried := x.carrier(q)
		if carried {
			f.Messages, f.Session = []int64{note.ID}, note.Session
		}
		switch {
		case q.DeliveredAt.IsZero():
			f.Why = fmt.Sprintf("answered by %s at %s and never stamped delivered", q.AnsweredBy, clock(q.AnsweredAt))
			if carried {
				f.Why += fmt.Sprintf("; note #%d that carries it is still held", note.ID)
			}
		case carried && note.DeliveredAt.IsZero():
			f.Why = fmt.Sprintf("stamped delivered at %s, but note #%d that carries it was never delivered (held): the session never got it", clock(q.DeliveredAt), note.ID)
		default:
			continue
		}
		out = append(out, f)
	}
	// Twice: the same answer note delivered again, or a desk note that relays an answer the
	// session already had.
	seen := map[string]store.AuditMessage{}
	for _, m := range x.log.Messages {
		if m.DeliveredAt.IsZero() {
			continue
		}
		tid := x.sessionTrack[m.Session]
		if isAnswerNote(m) {
			key := fmt.Sprint(tid, "\x00", strings.TrimSpace(m.Text))
			if first, ok := seen[key]; ok {
				f := auditFinding{Rule: 1, At: m.DeliveredAt, Track: x.trackName(tid), Messages: []int64{first.ID, m.ID}, Session: m.Session,
					Why: fmt.Sprintf("the same answer note was delivered twice, at %s and %s", clock(first.DeliveredAt), clock(m.DeliveredAt))}
				for _, q := range x.emilAnswers[tid] {
					if absDur(first.CreatedAt.Sub(q.AnsweredAt)) <= auditSameNote {
						f.D = q.ID
					}
				}
				out = append(out, f)
			} else {
				seen[key] = m
			}
			continue
		}
		if !isDeskSend(m) {
			continue
		}
		for _, sub := range relayRe.FindAllStringSubmatch(m.Text, -1) {
			var id int64
			fmt.Sscanf(sub[1][1:], "%d", &id)
			q, ok := x.questions[id]
			if !ok || q.From != "agent" || q.TrackID != tid || q.DeliveredAt.IsZero() || !q.DeliveredAt.Before(m.CreatedAt) {
				continue
			}
			out = append(out, auditFinding{Rule: 1, At: m.DeliveredAt, Track: x.trackName(tid), D: id, Messages: []int64{m.ID}, Session: m.Session,
				Why: fmt.Sprintf("the answer reached the session at %s; %s note #%d passed it on again", clock(q.DeliveredAt), m.From, m.ID)})
		}
	}
	return out
}

var (
	auditDIDRe   = regexp.MustCompile(`\b[dD]\d+\b`)
	auditPunctRe = regexp.MustCompile(`[^\p{L}\p{N}]+`)
)

// normQuestion is a question's text without case, punctuation or D ids.
func normQuestion(s string) string {
	s = auditDIDRe.ReplaceAllString(strings.ToLower(s), " ")
	return strings.Join(strings.Fields(auditPunctRe.ReplaceAllString(s, " ")), " ")
}

func questionWords(s string) map[string]bool {
	w := map[string]bool{}
	for _, f := range strings.Fields(normQuestion(s)) {
		if len([]rune(f)) >= 3 {
			w[f] = true
		}
	}
	return w
}

// overlap is the Jaccard index of two word sets, 0 when either is shorter than auditMinWords.
func overlap(a, b map[string]bool) float64 {
	if len(a) < auditMinWords || len(b) < auditMinWords {
		return 0
	}
	both := 0
	for w := range a {
		if b[w] {
			both++
		}
	}
	return float64(both) / float64(len(a)+len(b)-both)
}

var auditNumberRe = regexp.MustCompile(`\S*\d\S*`)

// sameNumbers is whether two texts name the same PR numbers, shas and versions: "deploy #682"
// and "deploy #683" share their words but not their meaning.
func sameNumbers(a, b string) bool {
	set := func(s string) map[string]bool {
		m := map[string]bool{}
		for _, n := range auditNumberRe.FindAllString(auditDIDRe.ReplaceAllString(normQuestion(s), ""), -1) {
			m[n] = true
		}
		return m
	}
	return maps.Equal(set(a), set(b))
}

// ruleRepeat is rule 2: a question raised on a track that already had it: answered, open, or
// closed without an answer.
func (x *auditIndex) ruleRepeat() []auditFinding {
	byTrack := map[int64][]store.Question{}
	for _, q := range x.log.Questions {
		if q.TrackID != 0 {
			byTrack[q.TrackID] = append(byTrack[q.TrackID], q)
		}
	}
	var out []auditFinding
	for tid, qs := range byTrack {
		for i, q := range qs {
			norm, words := normQuestion(q.Question), questionWords(q.Question)
			for j := i - 1; j >= 0; j-- {
				p := qs[j]
				answered := !p.AnsweredAt.IsZero() && p.AnsweredAt.Before(q.CreatedAt)
				open := (p.AnsweredAt.IsZero() || !p.AnsweredAt.Before(q.CreatedAt)) && (p.ClosedAt.IsZero() || p.ClosedAt.After(q.CreatedAt))
				same := norm != "" && normQuestion(p.Question) == norm
				var why string
				switch {
				case same && answered:
					why = fmt.Sprintf("same text as %s, which %s answered at %s", decisionLabel(p.ID), p.AnsweredBy, clock(p.AnsweredAt))
				case same && open:
					why = fmt.Sprintf("same text as %s, still open when this was raised", decisionLabel(p.ID))
				case same && p.AnsweredAt.IsZero() && !p.ClosedAt.IsZero():
					why = fmt.Sprintf("same text as %s, which closed unanswered at %s", decisionLabel(p.ID), clock(p.ClosedAt))
				case answered && !isHookPrompt(q) && sameNumbers(q.Question, p.Question) && overlap(words, questionWords(p.Question)) >= auditOverlap:
					why = fmt.Sprintf("shares %.0f%% of its words with %s, which %s answered at %s", 100*overlap(words, questionWords(p.Question)), decisionLabel(p.ID), p.AnsweredBy, clock(p.AnsweredAt))
				default:
					continue
				}
				out = append(out, auditFinding{Rule: 2, At: q.CreatedAt, Track: x.trackName(tid), D: q.ID, Earlier: p.ID, Session: q.SessionID,
					Why: why + ": " + oneLine(q.Question)})
				break
			}
		}
	}
	return out
}

// trackSpan is a stretch of time a track was parked or closed, and what said so.
type trackSpan struct {
	state      string
	start, end time.Time // end is zero while it lasts
	source     string
	fromAnswer bool
}

func (s trackSpan) covers(t time.Time) bool {
	return !t.Before(s.start) && (s.end.IsZero() || t.Before(s.end))
}

var (
	parkRe    = regexp.MustCompile(`(?i)\bpark(ed|ing)?\b`)
	notParkRe = regexp.MustCompile(`(?i)\b(don'?t|do not|not|no need to|never)\s+(\w+\s+)?park`)
)

// saysPark is whether an answer, in words or by its option, tells the track to park.
func saysPark(q store.Question) bool {
	a := q.Answer()
	return parkRe.MatchString(a) && !notParkRe.MatchString(a)
}

// trackSpans reads each track's parked and closed spans from its mode, close and open events,
// its closed_at, and Emil's answers that say park.
func trackSpans(log store.AuditLog, answers map[int64][]store.Question) map[int64][]trackSpan {
	type mark struct {
		at     time.Time
		state  string // "parked", "closed", "" for neither
		source string
		answer bool
	}
	marks := map[int64][]mark{}
	closedByEvent := map[int64]bool{}
	for _, e := range log.Events {
		if e.TrackID == 0 {
			continue
		}
		src := fmt.Sprintf("%s event #%d", e.Event, e.ID)
		switch {
		case e.Event == "mode" && e.Kind == "parked":
			marks[e.TrackID] = append(marks[e.TrackID], mark{e.At, "parked", "mode parked (event #" + fmt.Sprint(e.ID) + ")", false})
		case e.Event == "close":
			closedByEvent[e.TrackID] = true
			marks[e.TrackID] = append(marks[e.TrackID], mark{e.At, "closed", "closed (event #" + fmt.Sprint(e.ID) + ")", false})
		default:
			marks[e.TrackID] = append(marks[e.TrackID], mark{e.At, "", src, false})
		}
	}
	for _, t := range log.Tracks {
		if !t.ClosedAt.IsZero() && !closedByEvent[t.ID] {
			marks[t.ID] = append(marks[t.ID], mark{t.ClosedAt, "closed", "closed_at", false})
		}
	}
	for tid, qs := range answers {
		for _, q := range qs {
			if saysPark(q) {
				marks[tid] = append(marks[tid], mark{q.AnsweredAt, "parked", decisionLabel(q.ID) + " answered park", true})
			} else {
				marks[tid] = append(marks[tid], mark{q.AnsweredAt, "", decisionLabel(q.ID) + " answered", true})
			}
		}
	}
	out := map[int64][]trackSpan{}
	for tid, ms := range marks {
		slices.SortStableFunc(ms, func(a, b mark) int { return a.at.Compare(b.at) })
		var cur *trackSpan
		for _, m := range ms {
			// A closed track stays closed through answers and mode events until it is opened.
			if cur != nil && cur.state == "closed" && m.state != "closed" && !strings.HasPrefix(m.source, "open ") {
				continue
			}
			if cur != nil && cur.state == m.state {
				continue
			}
			// An answer that doesn't say park ends only a park read from an earlier answer.
			if m.state == "" && m.answer && (cur == nil || !cur.fromAnswer) {
				continue
			}
			if cur != nil {
				cur.end = m.at
				out[tid] = append(out[tid], *cur)
				cur = nil
			}
			if m.state != "" {
				cur = &trackSpan{state: m.state, start: m.at, source: m.source, fromAnswer: m.answer}
			}
		}
		if cur != nil {
			out[tid] = append(out[tid], *cur)
		}
	}
	return out
}

// ruleParked is rule 3: a desk or system note sent to, or landing in, a session of a track while
// it was parked or closed, and a desk session started on one.
func (x *auditIndex) ruleParked() []auditFinding {
	var out []auditFinding
	for _, m := range x.log.Messages {
		if !isDeskSend(m) {
			continue
		}
		tid := x.sessionTrack[m.Session]
		for _, s := range x.states[tid] {
			f := auditFinding{Rule: 3, Track: x.trackName(tid), Messages: []int64{m.ID}, Session: m.Session}
			switch {
			case s.covers(m.CreatedAt):
				f.At, f.Why = m.CreatedAt, fmt.Sprintf("%s note sent while the track was %s since %s (%s)", m.From, s.state, clock(s.start), s.source)
			case !m.DeliveredAt.IsZero() && m.CreatedAt.Before(s.start) && s.covers(m.DeliveredAt):
				f.At, f.Why = m.DeliveredAt, fmt.Sprintf("%s note written at %s landed after the track was %s at %s (%s)", m.From, clock(m.CreatedAt), s.state, clock(s.start), s.source)
			default:
				continue
			}
			f.D = spanD(s)
			out = append(out, f)
			break
		}
	}
	for tid, ss := range x.sessions {
		for _, sess := range ss {
			if sess.Owner != "desk" {
				continue
			}
			for _, s := range x.states[tid] {
				if s.covers(sess.CreatedAt) {
					out = append(out, auditFinding{Rule: 3, At: sess.CreatedAt, Track: x.trackName(tid), Session: sess.ID, D: spanD(s),
						Why: fmt.Sprintf("desk session started while the track was %s since %s (%s)", s.state, clock(s.start), s.source)})
					break
				}
			}
		}
	}
	return out
}

func spanD(s trackSpan) int64 {
	var id int64
	if strings.HasPrefix(s.source, "D") {
		fmt.Sscanf(s.source, "D%d", &id)
	}
	return id
}

// ruleUnseen is rule 4: a desk send written without an answer Emil had given. Either a desk note
// written before the answer landed in the track's session after the answer did, or a desk note or
// chat message names a D id answered before it was written and doesn't say it was answered.
func (x *auditIndex) ruleUnseen() []auditFinding {
	var out []auditFinding
	for _, m := range x.log.Messages {
		if m.From != "desk" || !isDeskSend(m) {
			continue
		}
		tid := x.sessionTrack[m.Session]
		if f, ok := x.overtaken(m, tid); ok {
			out = append(out, f)
			continue
		}
		for _, f := range x.namesAnswered(m.Text, m.CreatedAt) {
			f.Track, f.Messages, f.Session = x.trackName(tid), []int64{m.ID}, m.Session
			f.Why = "desk note " + f.Why
			out = append(out, f)
		}
	}
	for _, e := range x.log.Conversation {
		if e.Role != store.RoleDesk {
			continue
		}
		for _, f := range x.namesAnswered(e.Text, e.At) {
			f.Why = fmt.Sprintf("desk chat message #%d %s", e.ID, f.Why)
			out = append(out, f)
		}
	}
	return out
}

// overtaken is a desk note m to track tid written before one of Emil's answers on the track
// and delivered after the answer reached the session, so the track read the stale note last.
func (x *auditIndex) overtaken(m store.AuditMessage, tid int64) (auditFinding, bool) {
	for _, a := range x.emilAnswers[tid] {
		if !a.AnsweredAt.After(m.CreatedAt) || a.DeliveredAt.IsZero() || m.DeliveredAt.IsZero() || !m.DeliveredAt.After(a.DeliveredAt) {
			continue
		}
		return auditFinding{Rule: 4, At: m.DeliveredAt, Track: x.trackName(tid), D: a.ID, Messages: []int64{m.ID}, Session: m.Session,
			Why: fmt.Sprintf("desk note written at %s, before Emil answered %s at %s; the answer reached the session at %s and the note landed after it, at %s",
				clock(m.CreatedAt), decisionLabel(a.ID), clock(a.AnsweredAt), clock(a.DeliveredAt), clock(m.DeliveredAt))}, true
	}
	return auditFinding{}, false
}

var (
	auditDRe = regexp.MustCompile(`\bD(\d+)\b`)
	// claimsOpen is a sentence saying a decision still waits on Emil.
	claimsOpen = regexp.MustCompile(`(?i)\b(still (open|waits|waiting)|is open|waits on (you|emil)|waiting (on|for) (you|emil)|is with (you|emil)|in your queue|needs your (answer|decision|pick))\b`)
	// knowsAnswered is a sentence that says the decision was answered after all.
	knowsAnswered = regexp.MustCompile(`(?i)answered|confirmed|approved|you said|no longer|is closed`)
	sentenceEnd   = regexp.MustCompile(`[.!?]\s|\n`)
)

// sentenceAt is the sentence of text that holds the bytes from lo to hi.
func sentenceAt(text string, lo, hi int) string {
	start := 0
	for _, m := range sentenceEnd.FindAllStringIndex(text[:lo], -1) {
		start = m[1]
	}
	end := len(text)
	if m := sentenceEnd.FindStringIndex(text[hi:]); m != nil {
		end = hi + m[0] + 1
	}
	return text[start:end]
}

// namesAnswered is a finding for each D id in text, written at at, that Emil had answered
// before then while the sentence naming it says it still waits on him.
func (x *auditIndex) namesAnswered(text string, at time.Time) []auditFinding {
	var out []auditFinding
	seen := map[int64]bool{}
	for _, loc := range auditDRe.FindAllStringSubmatchIndex(text, -1) {
		var id int64
		fmt.Sscanf(text[loc[2]:loc[3]], "%d", &id)
		q, ok := x.questions[id]
		if !ok || seen[id] || q.AnsweredBy != "emil" || q.AnsweredAt.IsZero() || !q.AnsweredAt.Before(at) {
			continue
		}
		s := sentenceAt(text, loc[0], loc[1])
		if !claimsOpen.MatchString(s) || knowsAnswered.MatchString(s) {
			continue
		}
		seen[id] = true
		out = append(out, auditFinding{Rule: 4, At: at, Track: x.trackName(q.TrackID), D: id,
			Why: fmt.Sprintf("says %s still waits on Emil %s after he answered it: %q", decisionLabel(id), at.Sub(q.AnsweredAt).Round(time.Second), oneLine(s))})
	}
	return out
}

// ruleWake is rule 5: a desk session that stopped on a live track that nothing then woke. It
// counts when the first thing to reach the track after the stop came from the desk or Emil by
// hand, more than auditStall later, or never and the track waits now; and a desk-owned track that
// waits now with no session working, no open question, no check and no waiting_on.
func (x *auditIndex) ruleWake(to time.Time) []auditFinding {
	var out []auditFinding
	inSpan := func(tid int64, t time.Time) bool {
		return slices.ContainsFunc(x.states[tid], func(s trackSpan) bool { return s.covers(t) })
	}
	for tid, ss := range x.sessions {
		if tid == 0 {
			continue
		}
		for _, s := range ss {
			stop := s.EndedAt
			if s.Owner != "desk" || stop.IsZero() || inSpan(tid, stop) || x.asking(tid, stop) {
				continue
			}
			at, what, auto := x.nextWake(tid, stop)
			if auto || (!at.IsZero() && at.Sub(stop) <= auditStall) {
				continue
			}
			why := fmt.Sprintf("session %s at %s and nothing woke the track", s.Status, clock(stop))
			if !at.IsZero() {
				why = fmt.Sprintf("session %s at %s; nothing woke the track until %s %s later", s.Status, clock(stop), what, at.Sub(stop).Round(time.Minute))
			} else if inSpan(tid, to) || !x.track[tid].ClosedAt.IsZero() {
				continue
			}
			out = append(out, auditFinding{Rule: 5, At: stop, Track: x.trackName(tid), Session: s.ID, Why: why})
		}
	}
	stalled := map[string]bool{}
	for _, f := range out {
		stalled[f.Session] = true
	}
	for _, t := range x.log.Tracks {
		ss := x.sessions[t.ID]
		if !t.ClosedAt.IsZero() || t.Mode == "parked" || len(ss) == 0 || x.asking(t.ID, to) || t.CheckText != "" || t.Waiting != "" {
			continue
		}
		s := ss[len(ss)-1]
		if s.Owner != "desk" || s.Status == "working" || stalled[s.ID] || to.Sub(s.UpdatedAt) < auditGrace {
			continue
		}
		out = append(out, auditFinding{Rule: 5, At: s.UpdatedAt, Track: t.Name, Session: s.ID, Now: true,
			Why: fmt.Sprintf("waiting now: session %s since %s, with no check, no waiting_on and no open question", s.Status, clock(s.UpdatedAt))})
	}
	return out
}

// ruleMilestones is rule 6: on an open track with milestones, a card written more than
// auditMilestoneDrift after the milestones last changed (the last set, tick or untick, else the
// newest reached time, else the card's start), a milestone reached while an earlier one is open or before an earlier one was, and
// a list longer than auditMaxMilestones. All three read the state at the end of the log.
func (x *auditIndex) ruleMilestones() []auditFinding {
	changed := map[int64]time.Time{}
	for _, e := range x.log.MilestoneEvents {
		if e.At.After(changed[e.TrackID]) {
			changed[e.TrackID] = e.At
		}
	}
	var out []auditFinding
	for _, t := range x.log.Tracks {
		list := x.log.Milestones[t.ID]
		if !t.ClosedAt.IsZero() || len(list) == 0 {
			continue
		}
		last := changed[t.ID]
		if last.IsZero() {
			last = t.CreatedAt
		}
		var ahead []string
		var open bool
		var newest time.Time
		for i, m := range list {
			if m.ReachedAt.After(last) {
				last = m.ReachedAt
			}
			switch {
			case m.ReachedAt.IsZero():
				open = true
			case open || m.ReachedAt.Before(newest):
				ahead = append(ahead, fmt.Sprint(i+1))
			}
			if m.ReachedAt.After(newest) {
				newest = m.ReachedAt
			}
		}
		if t.UpdatedAt.Sub(last) > auditMilestoneDrift {
			out = append(out, auditFinding{Rule: 6, At: t.UpdatedAt, Track: t.Name, Now: true,
				Why: fmt.Sprintf("card written %s, %s after the milestones last changed (%s)", clock(t.UpdatedAt), t.UpdatedAt.Sub(last).Round(time.Hour), clock(last))})
		}
		if len(ahead) > 0 {
			out = append(out, auditFinding{Rule: 6, At: last, Track: t.Name, Now: true,
				Why: fmt.Sprintf("ticked out of order: milestone %s reached while an earlier one was open or before it", strings.Join(ahead, ", "))})
		}
		if len(list) > auditMaxMilestones {
			out = append(out, auditFinding{Rule: 6, At: t.UpdatedAt, Track: t.Name, Now: true,
				Why: fmt.Sprintf("%d milestones, more than %d", len(list), auditMaxMilestones)})
		}
	}
	return out
}

// auditStall is how long a stopped desk session may wait before a hand wake counts as a stall.
const auditStall = time.Hour

// asking is whether track tid had a question open for Emil at t, which his answer wakes.
func (x *auditIndex) asking(tid int64, t time.Time) bool {
	for _, q := range x.log.Questions {
		if q.TrackID == tid && !q.CreatedAt.After(t) && (q.AnsweredAt.IsZero() || q.AnsweredAt.After(t)) && (q.ClosedAt.IsZero() || q.ClosedAt.After(t)) {
			return true
		}
	}
	return false
}

// nextWake is the first thing to reach track tid after t: a note delivered to one of its
// sessions, a new session, an answer, or a mode, close or open event. auto is whether it came
// by itself (a check or system note, an answer, a mode change) rather than from the desk or Emil.
func (x *auditIndex) nextWake(tid int64, t time.Time) (at time.Time, what string, auto bool) {
	take := func(when time.Time, w string, a bool) {
		if when.After(t) && (at.IsZero() || when.Before(at)) {
			at, what, auto = when, w, a
		}
	}
	for _, m := range x.log.Messages {
		if m.Kind == "note" && x.sessionTrack[m.Session] == tid && !m.DeliveredAt.IsZero() {
			take(m.DeliveredAt, fmt.Sprintf("%s note #%d", m.From, m.ID), m.From == "system")
		}
	}
	for _, s := range x.sessions[tid] {
		take(s.CreatedAt, "a new session "+shortSession(s.ID), false)
	}
	for _, q := range x.emilAnswers[tid] {
		take(q.AnsweredAt, "Emil's answer to "+decisionLabel(q.ID), true)
	}
	for _, e := range x.log.Events {
		if e.TrackID == tid {
			take(e.At, fmt.Sprintf("%s event #%d", e.Event, e.ID), true)
		}
	}
	return at, what, auto
}
