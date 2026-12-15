package tracks

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

const (
	decisionUsage = `usage: tracks decision add (TRACK | --desk) --question Q --option "label|description" (1-9 times) --recommend N [--evidence "text|source"]... [--link URL]... [--session ID] [--from desk|agent|check] [--force]
       tracks decision close ID [--note TEXT]
       tracks decision settle ID confirmed|denied|expired`
	decideUsage    = "usage: tracks decide ID (N | --text '…') [--by emil|desk --seen SEQ]"
	decisionsUsage = "usage: tracks decisions [--json]"
	decisionsDoc   = 1
	questionCol    = 60
)

type listFlag []string

func (l *listFlag) String() string     { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error { *l = append(*l, v); return nil }

// parseMixed parses flags that may come after the positional arguments.
func parseMixed(fl *flag.FlagSet, args []string) (pos []string, err error) {
	for {
		if err := fl.Parse(args); err != nil {
			return nil, err
		}
		if fl.NArg() == 0 {
			return pos, nil
		}
		pos = append(pos, fl.Arg(0))
		args = fl.Args()[1:]
	}
}

// questionID reads D12 or 12.
func questionID(s string) (int64, error) {
	n, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimPrefix(s, "D"), "d"), 10, 64)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("not a decision id: %q", s)
	}
	return n, nil
}

func decisionLabel(id int64) string { return "D" + strconv.FormatInt(id, 10) }

func splitBar(s string) (string, string) {
	a, b, _ := strings.Cut(s, "|")
	return strings.TrimSpace(a), strings.TrimSpace(b)
}

func decisionCmd(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New(decisionUsage)
	}
	if !storeOn() {
		return errors.New("tracks decision " + needsStore)
	}
	fl := flag.NewFlagSet("decision", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	switch args[0] {
	case "add":
		var opts, evidence, links listFlag
		question := fl.String("question", "", "")
		recommend := fl.Int("recommend", 0, "")
		session := fl.String("session", "", "")
		from := fl.String("from", "desk", "")
		fl.Var(&opts, "option", "")
		fl.Var(&evidence, "evidence", "")
		fl.Var(&links, "link", "")
		desk := fl.Bool("desk", false, "")
		force := fl.Bool("force", false, "")
		pos, err := parseMixed(fl, args[1:])
		// --desk takes no TRACK: an install or a repo-wide question belongs to no one track.
		if err != nil || len(pos) != 1 && !*desk || len(pos) != 0 && *desk || *desk && *from != "desk" {
			return errors.New(decisionUsage)
		}
		track := ""
		if !*desk {
			track = pos[0]
		}
		sp := store.QuestionSpec{Track: track, SessionID: *session, From: *from, Question: *question, Recommended: *recommend, Links: links, Force: *force}
		for _, o := range opts {
			label, desc := splitBar(o)
			sp.Options = append(sp.Options, store.QOption{Label: label, Description: desc})
		}
		for _, e := range evidence {
			text, src := splitBar(e)
			sp.Evidence = append(sp.Evidence, store.Evidence{Text: text, Source: src})
		}
		text, labels := *question, []string{}
		for _, o := range sp.Options {
			text += " " + o.Label + " " + o.Description
			labels = append(labels, o.Label)
		}
		if why := emilActsProblem(text, labels); why != "" {
			return fmt.Errorf("refused: the decision has Emil act (%s). %s, in the question or the option's effect", why, emilActsFix)
		}
		var q store.Question
		var recent []store.Question
		err = withBareStore(func(st *store.Store) (err error) {
			if q, err = st.AddQuestion(sp); err != nil || q.TrackID == 0 {
				return err
			}
			recent, err = st.AnsweredQuestions(q.CreatedAt.Add(-time.Hour))
			return err
		})
		if err != nil {
			return fmt.Errorf("refused: %w", err)
		}
		fmt.Fprintln(out, decisionLabel(q.ID))
		for _, e := range sp.Evidence {
			text += " " + e.Text
		}
		if why := noCauseProblem(*question, text); why != "" {
			fmt.Fprintf(out, "note: %s is about bad data or stuck work (%q) and names no cause. %s. Close it and raise it again.\n", decisionLabel(q.ID), why, noCauseFix)
		}
		// D884: a re-ask that ignored an answer from a minute before. Show the track's recent
		// answers so the asker acts on one, or names it and what changed.
		for _, a := range recent {
			if a.TrackID == q.TrackID && a.ID != q.ID {
				fmt.Fprintf(out, "note: %s answered %s ago: %q: %s. If %s asks the same, act on that answer and close it; else name %s and what changed.\n",
					decisionLabel(a.ID), q.CreatedAt.Sub(a.AnsweredAt).Round(time.Minute), a.Question, a.Answer(), decisionLabel(q.ID), decisionLabel(a.ID))
			}
		}
		return nil
	case "close":
		note := fl.String("note", "", "")
		pos, err := parseMixed(fl, args[1:])
		if err != nil || len(pos) != 1 {
			return errors.New(decisionUsage)
		}
		id, err := questionID(pos[0])
		if err != nil {
			return err
		}
		if err := withBareStore(func(st *store.Store) error { return st.CloseQuestion(id, *note) }); err != nil {
			return fmt.Errorf("refused: %w", err)
		}
		fmt.Fprintf(out, "closed %s\n", decisionLabel(id))
		return nil
	case "settle":
		pos, err := parseMixed(fl, args[1:])
		if err != nil || len(pos) != 2 {
			return errors.New(decisionUsage)
		}
		id, err := questionID(pos[0])
		if err != nil {
			return err
		}
		status, err := settleConveyor(id, pos[1])
		if err != nil {
			return fmt.Errorf("refused: %w", err)
		}
		fmt.Fprintln(out, status)
		return nil
	}
	return errors.New(decisionUsage)
}

type decisionsDocJSON struct {
	Schema      int    `json:"schema"`
	GeneratedAt string `json:"generated_at"`
	// Seq is the newest event id when the list was read: the desk names it as --seen.
	Seq       int64          `json:"seq"`
	Decisions []decisionJSON `json:"decisions"`
}

type decisionOptionJSON struct {
	N           int    `json:"n"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

type decisionJSON struct {
	ID             string               `json:"id"`
	N              int64                `json:"n"`
	Track          *string              `json:"track"`
	Session        *string              `json:"session"`
	From           string               `json:"from"`
	Question       string               `json:"question"`
	Options        []decisionOptionJSON `json:"options"`
	Recommended    *int                 `json:"recommended"`
	Recommendation string               `json:"recommendation"`
	Evidence       []store.Evidence     `json:"evidence"`
	Links          []string             `json:"links"`
	CreatedAt      string               `json:"created_at"`
}

func decisionOf(q store.Question) decisionJSON {
	d := decisionJSON{ID: decisionLabel(q.ID), N: q.ID, From: q.From, Question: q.Question, Recommendation: q.Recommendation,
		Options: []decisionOptionJSON{}, Evidence: q.Evidence, Links: q.Links, CreatedAt: q.CreatedAt.UTC().Format(time.RFC3339)}
	if q.Track != "" {
		d.Track = &q.Track
	}
	if q.SessionID != "" {
		d.Session = &q.SessionID
	}
	if q.Recommended > 0 {
		d.Recommended = &q.Recommended
	}
	for i, o := range q.Options {
		d.Options = append(d.Options, decisionOptionJSON{i + 1, o.Label, o.Description})
	}
	if d.Evidence == nil {
		d.Evidence = []store.Evidence{}
	}
	if d.Links == nil {
		d.Links = []string{}
	}
	return d
}

func decisionsCmd(args []string, out io.Writer) error {
	fl := flag.NewFlagSet("decisions", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	asJSON := fl.Bool("json", false, "")
	if err := fl.Parse(args); err != nil || fl.NArg() != 0 {
		return errors.New(decisionsUsage)
	}
	if !storeOn() {
		return errors.New("tracks decisions " + needsStore)
	}
	var (
		qs  []store.Question
		seq int64
	)
	if err := withBareStore(func(st *store.Store) (err error) {
		if seq, err = st.Seq(); err != nil {
			return err
		}
		qs, err = st.OpenQuestions()
		return err
	}); err != nil {
		return err
	}
	if *asJSON {
		doc := decisionsDocJSON{decisionsDoc, time.Now().UTC().Format(time.RFC3339), seq, []decisionJSON{}}
		for _, q := range qs {
			doc.Decisions = append(doc.Decisions, decisionOf(q))
		}
		b, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "%s\n", b)
		return err
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tTRACK\tAGE\tQUESTION\tRECOMMENDED")
	for _, q := range qs {
		track := q.Track
		if track == "" {
			track = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", decisionLabel(q.ID), track, shortDur(time.Since(q.CreatedAt)), clipRunes(oneLine(q.Question), questionCol), recommendedLabel(q))
	}
	return tw.Flush()
}

// recommendedLabel is the recommended option, or the recommendation in words.
func recommendedLabel(q store.Question) string {
	if q.Recommended >= 1 && q.Recommended <= len(q.Options) {
		return fmt.Sprintf("%d %s", q.Recommended, q.Options[q.Recommended-1].Label)
	}
	return shortRec(q.Recommendation, 40)
}

func decideCmd(args []string, out io.Writer) error {
	fl := flag.NewFlagSet("decide", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	text := fl.String("text", "", "")
	by := fl.String("by", "emil", "")
	seen := fl.String("seen", "", "")
	pos, err := parseMixed(fl, args)
	if err != nil || len(pos) < 1 || len(pos) > 2 || (len(pos) == 2) == (*text != "") {
		return errors.New(decideUsage)
	}
	if *by != "emil" && *by != "desk" {
		return errors.New(decideUsage)
	}
	id, err := questionID(pos[0])
	if err != nil {
		return err
	}
	option := 0
	if len(pos) == 2 {
		if option, err = strconv.Atoi(pos[1]); err != nil || option < 1 {
			return fmt.Errorf("not an option number: %q", pos[1])
		}
	}
	if !storeOn() {
		return errors.New("tracks decide " + needsStore)
	}
	if *by == "emil" {
		// The desk answers --by desk; an answer recorded as Emil's from its own session would
		// pass as his decision.
		deskSess, err := deskSessionNow()
		if err != nil {
			return err
		}
		if caller := callerSession(); caller != "" && caller == deskSess {
			return errors.New("refused: the desk's session answers --by desk; --by emil is for Emil")
		}
	}
	if *by == "desk" && !emilsHand() {
		// The desk's answer reaches the track: it names what it has read, as tracks send does.
		q, err := withBareStoreErr(func(st *store.Store) (store.Question, error) { return st.GetQuestion(id) })
		if err != nil {
			return err
		}
		fl := map[string]string{}
		if *seen != "" {
			fl["--seen"] = *seen
		}
		if q.Track != "" {
			if err := staleRefusal(q.Track, fl); err != nil {
				return err
			}
		}
	}
	status, err := answerQuestion(id, option, *text, *by, "")
	if err != nil {
		return fmt.Errorf("refused: %w", err)
	}
	fmt.Fprintln(out, status)
	return nil
}

// answerText is what a track's agent is told for an answer: the ask it answers, quoted, so the
// agent can't mistake which ask it is (a bare "Ask 1: go with 2, No." was read as answers to two
// asks), then the option picked by its label, or the words given.
func answerText(q store.Question, askN, option int, words string) string {
	what := words
	if what == "" {
		what = strings.TrimSuffix(q.Options[option-1].Label, ".") + "."
	}
	ask := "your ask " + quoteAsk(q.Question)
	if askN > 0 {
		ask = fmt.Sprintf("your ask %d, %s", askN, quoteAsk(q.Question))
	}
	return fmt.Sprintf("Emil's answer to %s: %s", ask, what)
}

// withMilestoneNote adds the reminder to text, the answer to q that goes to a track agent: an
// answer that changes the plan is the moment the milestones drift from the work. sep joins it
// to the answer, as batchText does.
func withMilestoneNote(q store.Question, text, sep string) string {
	if q.From != "agent" || q.Track == "" {
		return text
	}
	return text + sep + "If this changes the plan, rewrite the milestones (tracks milestones " + q.Track + " set …)."
}

// deliverAnswer is the one place an answer leaves for whoever asked. A track agent's question
// gets the answer typed into its pane as the pane's reply does; a question the desk or a check
// raised has no one to type to, and tracks wait hands its answer to the desk. Step 3 replaces
// this with a message to the asker's session.
func deliverAnswer(q store.Question, text, hint string) error {
	if q.From != "agent" || q.Track == "" {
		return nil
	}
	return typeAnswer(q.Track, []store.Question{q}, text, hint)
}

// typeAnswer gives text to track's agent as the answer to qs: a row for the session the desk runs
// on the stream runner, else typed into the agent of Emil's own Rex pane, the one path that still
// types (Emil runs those tracks himself, and they have no cursor).
func typeAnswer(track string, qs []store.Question, text, hint string) error {
	var asks []int
	var ids []int64
	for _, q := range qs {
		if q.AskID == 0 {
			continue
		}
		v, err := getView(track)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(v.Asks, func(a store.Ask) bool { return a.ID == q.AskID })
		if i < 0 {
			return fmt.Errorf("the ask behind %s is gone from %s's card", decisionLabel(q.ID), track)
		}
		asks, ids = append(asks, v.Asks[i].N), append(ids, q.AskID)
	}
	if hint == "" {
		if v, err := getView(track); err == nil {
			hint = agentBlock(readEvents(), v.Track.RexSession)
		}
	}
	msg := answerMsg{}
	if bg, ok := bgSession(track); ok && isStream(bg.ID) {
		v, _ := getView(track)
		msg = sendBgAnswer(track, bg, text, v.Track.Dir, ids, questionIDs(qs))
	} else {
		msg = sendAnswer(track, text, hint, asks, ids)
	}
	switch {
	case msg.sent && msg.posted:
		return postedNote{msg.status}
	case msg.sent:
		return nil
	case msg.busy && !msg.typed:
		return busyError{msg.status}
	}
	return errors.New(msg.status)
}

// busyError is a delivery refused only because the agent works or waits on a prompt: nothing
// was typed, so the answer can wait for it to stop.
type busyError struct{ status string }

func (e busyError) Error() string { return e.status }

// postedNote is a delivery written as a row for a session the desk runs: an answer it carries is
// recorded with delivered_at empty, and the session's cursor passing the row stamps it.
type postedNote struct{ status string }

func (e postedNote) Error() string { return e.status }

// isPosted is whether err is a delivery written as a row.
func isPosted(err error) bool {
	var h postedNote
	return errors.As(err, &h)
}

// askNumber is the number of the card ask a question mirrors, 0 when it mirrors none.
func askNumber(q store.Question) int {
	if q.AskID == 0 || q.Track == "" {
		return 0
	}
	if v, err := getView(q.Track); err == nil {
		if i := slices.IndexFunc(v.Asks, func(a store.Ask) bool { return a.ID == q.AskID }); i >= 0 {
			return v.Asks[i].N
		}
	}
	return 0
}

// answerQuestion answers question id with option (1-based) or words, by emil or desk, delivers
// the answer and records it. Nothing is recorded when delivery fails, so the question stays open,
// except that Emil's answer to an agent that is only busy is recorded as queued (see answerQuestionQueued).
func answerQuestion(id int64, option int, words, by, hint string) (string, error) {
	status, _, err := answerQuestionQueued(id, option, words, by, hint)
	return status, err
}

// answerQuestionQueued is answerQuestion that also says whether the answer was only recorded:
// Emil's answer to a track agent's question that the agent was too busy to take is kept with
// delivered_at empty, and prism server types it when the agent stops.
func answerQuestionQueued(id int64, option int, words, by, hint string) (status string, queued bool, err error) {
	var q store.Question
	if err := withBareStore(func(st *store.Store) (err error) {
		q, err = st.GetQuestion(id)
		return err
	}); err != nil {
		return "", false, err
	}
	if !q.Open() {
		return "", false, store.ErrQuestionClosed
	}
	if q.Discussing() {
		return "", false, store.ErrDiscussing
	}
	if isPermission(q) {
		status, err := answerPermission(q, option, words, by)
		return status, false, err
	}
	if isElicitation(q) {
		status, err := answerElicitation(q, option, words, by)
		return status, false, err
	}
	if isAskUser(q) {
		status, err := answerAskUser(q, option, words, by)
		return status, false, err
	}
	if by == "desk" && q.From == "agent" {
		return "", false, errors.New("the desk does not answer a track's own question: Emil does, in the pane, or the desk uses tracks desk answer")
	}
	if option > len(q.Options) {
		return "", false, fmt.Errorf("%d: %w", option, store.ErrBadOption)
	}
	if (option == 0) == (strings.TrimSpace(words) == "") {
		return "", false, store.ErrEmptyAnswer
	}
	read := answerReading(q, option, words, by)
	if isControl(read) {
		return controlAnswer([]store.Question{q}, []store.Decision{{ID: id, Option: option, Text: words, Control: read}}, by, read)
	}
	// Words go out with the ask they answer quoted, as a picked option does: a bare "you close it"
	// in a note that carries other answers names no ask (D900).
	text := withMilestoneNote(q, answerText(q, askNumber(q), option, strings.TrimSpace(words)), " ")
	typed := q.From == "agent" && q.Track != ""
	posted := false
	if err := deliverAnswer(q, text, hint); err != nil {
		var wait busyError
		switch {
		case isPosted(err):
			posted = true
		case !errors.As(err, &wait) || by != "emil":
			return "", false, err
		default:
			queued = true
		}
	}
	got, err := recordBatch([]store.Decision{{ID: id, Option: option, Text: words, Control: read}}, by, typed && !queued && !posted)
	if err != nil {
		return "", false, fmt.Errorf("answered %s, but could not record it: %w", decisionLabel(id), err)
	}
	if queued {
		return queuedStatus(q), true, nil
	}
	if posted {
		return fmt.Sprintf("answered %s: %s; sent to %s", decisionLabel(id), got[0].Answer(), q.Track), false, nil
	}
	return fmt.Sprintf("answered %s: %s", decisionLabel(id), got[0].Answer()), false, nil
}

// controlAnswer records the answers ds to qs, one asker's, as delivered, since what they ask for
// is done in code: the track is parked and its session stopped. Nothing is typed to the agent.
func controlAnswer(qs []store.Question, ds []store.Decision, by, read string) (string, bool, error) {
	labels := make([]string, len(qs))
	for i, q := range qs {
		labels[i] = decisionLabel(q.ID)
	}
	if _, err := recordBatch(ds, by, true); err != nil {
		return "", false, fmt.Errorf("answered %s, but could not record it: %w", strings.Join(labels, ", "), err)
	}
	did, err := parkForAnswer(qs[0].Track, qs[0].ID, read)
	if err != nil {
		return "", false, fmt.Errorf("answered %s, read as %s, but %w", strings.Join(labels, ", "), read, err)
	}
	return fmt.Sprintf("answered %s, read as %s: %s", strings.Join(labels, ", "), read, did), false, nil
}

func queuedStatus(q store.Question) string {
	return fmt.Sprintf("queued %s: typed into %s when its agent stops", decisionLabel(q.ID), q.Track)
}

// answeredLines are the answers to questions the desk or a check raised that nobody has read
// yet, as tracks wait prints them. Reading them marks them delivered.
func answeredLines() ([]string, error) {
	var lines []string
	err := withBareStore(func(st *store.Store) error {
		qs, err := st.UndeliveredAnswers()
		if err != nil || len(qs) == 0 {
			return err
		}
		var ids []int64
		for _, q := range qs {
			lines = append(lines, fmt.Sprintf("answered %s: %s", decisionLabel(q.ID), oneLine(q.Answer())))
			ids = append(ids, q.ID)
		}
		return st.MarkDelivered(ids)
	})
	return lines, err
}

// questionIDs are the ids of qs.
func questionIDs(qs []store.Question) []int64 {
	ids := make([]int64, len(qs))
	for i, q := range qs {
		ids[i] = q.ID
	}
	return ids
}
