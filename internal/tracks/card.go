package tracks

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/emilthaudal/prism/internal/store"
)

const (
	maxWhereLines = 3 // where it stands, then at most two lines of detail
	cardUsage     = "usage: tracks card NAME < fields (where:, tier:, goal:, dir:, links:, check:, waiting_on:, asks:, later:; Emil's and the desk's: rank:, today:, blocked_by:)"
)

// afterCardRead runs between tracks card reading the card and writing it; tests write there.
var afterCardRead = func() {}

var (
	errNoCard = errors.New("no card")
	// cardFields are the fields tracks card writes; where, asks and later take the lines that
	// follow. portfolioFields among them are Emil's and the desk's, like mode.
	cardFields      = []string{"where", "tier", "goal", "dir", "links", "check", "waiting_on", "asks", "later", "rank", "today", "blocked_by"}
	portfolioFields = []string{"rank", "today", "blocked_by"}
	tierInput       = regexp.MustCompile(`^[Tt]?([123])(?:\s*[:.,;–—-]\s*|\s+|$)(.*)$`)
	askPrefix       = regexp.MustCompile(`^(?:[0-9]+[.)]|[-*])\s+`)
	// joinedAsk is where a session joined two asks on one line ("… e2e. | 2. Production cutover …",
	// D581): each part is an ask of its own.
	joinedAsk = regexp.MustCompile(`\s+\|\s+[0-9]+[.)]\s+`)
)

// cardUpdate is what an agent sent to tracks card. A nil slice or a missing key is a field
// left out, which stays as it is on the card.
type cardUpdate struct {
	meta    map[string]string // frontmatter: tier, dir, links, check, waiting_on
	tierWhy string
	goal    *string
	where   []string
	asks    []string
	later   []string
	joined  int // asks lines that held several asks joined with " | N. ", split into one ask each
}

// askNotes tells the session what tracks card did with its asks, so it can write them better
// next time (EMI-519): lines it split, and asks Prism shows with no options Emil can pick.
// A confirm ask is the Elicitation hook's decision, so it is left alone.
func askNotes(u *cardUpdate, asks []string, out io.Writer) {
	if u == nil || u.asks == nil {
		return
	}
	if u.joined > 0 {
		fmt.Fprintf(out, "note: %d asks line(s) held several asks joined with \" | N.\"; each is now an ask of its own. Write one ask per line.\n", u.joined)
	}
	for i, a := range asks {
		if a == "" || !slices.Contains(u.asks, a) || strings.HasPrefix(strings.TrimSpace(a), "Confirm in ") {
			continue
		}
		p := store.ParseAsk(a)
		switch {
		case len(p.Options) == 0:
			fmt.Fprintf(out, "note: ask %d has no options Emil can pick. Rewrite it as one question, then 1) … 2) … and Recommend: N, or end a yes/no question with Recommend: yes or no.\n", i+1)
		case p.Recommendation == "":
			fmt.Fprintf(out, "note: ask %d has no Recommend:. End it with Recommend: N, because ….\n", i+1)
		case p.Recommended == 0:
			fmt.Fprintf(out, "note: ask %d's Recommend: picks none of its options. Start it with the option's number: Recommend: N, because ….\n", i+1)
		}
		if why := emilActsProblem(a, optionLabels(p.Options)); why != "" {
			fmt.Fprintf(out, "note: ask %d has Emil act (%s). %s.\n", i+1, why, emilActsFix)
		}
		if why := noCauseProblem(a, a); why != "" {
			fmt.Fprintf(out, "note: ask %d is about bad data or stuck work (%q) and names no cause. %s.\n", i+1, why, noCauseFix)
		}
	}
}

// emilActs and actReason find an ask that hands Emil an action with no word on why the agent
// can't take it (D900, D1098, D1164, D1228: he answered "you do it"). An option labelled done
// is one too (D1164: steps for Emil, options done|not now). tracks card notes it; tracks
// decision add refuses it, since the desk can rewrite before Emil sees it.
var (
	emilActs  = regexp.MustCompile(`\bEmil (runs|installs|closes|edits|adds|removes|deletes|restarts|copies|pastes|opens|does|types)\b`)
	actReason = regexp.MustCompile(`(?i)refused|blocked|signs?[ -]?in|password|2fa|permission|grant|only Emil|can't|cannot|no access`)
)

// emilActsProblem says what in an ask has Emil act with no reason why the agent can't, else "".
func emilActsProblem(text string, labels []string) string {
	if actReason.MatchString(text) {
		return ""
	}
	if m := emilActs.FindString(text); m != "" {
		return fmt.Sprintf("%q", m)
	}
	for _, l := range labels {
		if strings.EqualFold(strings.TrimSpace(l), "done") {
			return "an option done"
		}
	}
	return ""
}

func optionLabels(os []store.QOption) []string {
	ls := make([]string, len(os))
	for i, o := range os {
		ls[i] = o.Label
	}
	return ls
}

const emilActsFix = "If the tier, a standing order or ~/.claude/CLAUDE.md lets the agent do it, do it instead; else name what stops the agent (auto mode refused it, a sign-in, a permission grant), or ask for the go-ahead for the agent to do it"

// badData and namesCause find an ask about bad data or stuck work that never says what caused it
// (D1284: three ways to clean up 44 stuck orders, no cause; it ended in a code fix and a redrive).
// Only these words: "fails" and "error" misfired on about half of 756 past decisions. Both
// commands note it and neither refuses, since the cause can be there in words this can't read.
var (
	badData    = regexp.MustCompile(`(?i)\b(DLQs?|dead[- ]letter|stuck|outage|incident|corrupt\w*|orphan\w*|redrive|backfill|data loss)\b`)
	namesCause = regexp.MustCompile(`(?i)\bcaus(e|es|ed|ing)\b|\bdue to\b|\b(comes?|came) from\b`)
)

// noCauseProblem is the word that makes question one about bad data when text, all the ask says,
// names no cause, else "".
func noCauseProblem(question, text string) string {
	if namesCause.MatchString(text) {
		return ""
	}
	return badData.FindString(question)
}

const noCauseFix = "Name the root cause and how it is known, and say for each option whether it removes the cause or only cleans up; if the cause is unknown, find it before asking, or say cause unknown and why this can't wait"

// splitNames reads a list of track names separated by commas or spaces.
func splitNames(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
}

func fieldKey(l string) (key, value string, ok bool) {
	k, v, ok := strings.Cut(l, ":")
	if !ok || !slices.Contains(cardFields, k) {
		return "", "", false
	}
	return k, strings.TrimSpace(v), true
}

// parseCardInput reads `key: value` lines. where:, asks: and later: also take every line after
// them up to the next field, so the input is easy to write as a heredoc.
func parseCardInput(s string) (*cardUpdate, error) {
	u := &cardUpdate{meta: map[string]string{}}
	seen := map[string]bool{}
	block := ""
	add := func(v string) {
		switch block {
		case "where":
			u.where = append(u.where, v)
		case "asks":
			parts := joinedAsk.Split(askPrefix.ReplaceAllString(v, ""), -1)
			if len(parts) > 1 {
				u.joined++
			}
			u.asks = append(u.asks, parts...)
		case "later":
			u.later = append(u.later, v)
		}
	}
	for i, raw := range strings.Split(s, "\n") {
		l := strings.TrimRight(raw, " \t\r")
		if k, v, ok := fieldKey(l); ok {
			if seen[k] {
				return nil, fmt.Errorf("line %d: %s: is given twice", i+1, k)
			}
			seen[k], block = true, ""
			switch k {
			case "where", "asks", "later":
				block = k
				switch k {
				case "where":
					u.where = []string{}
				case "asks":
					u.asks = []string{}
				case "later":
					u.later = []string{}
				}
				if v != "" {
					add(v)
				}
			case "tier":
				if v == "" {
					u.meta["tier"] = ""
					break
				}
				m := tierInput.FindStringSubmatch(v)
				if m == nil {
					return nil, fmt.Errorf("line %d: tier must be 1, 2 or 3, optionally followed by why: %q", i+1, v)
				}
				u.meta["tier"], u.tierWhy = m[1], strings.TrimSpace(m[2])
			case "goal":
				u.goal = &v
			case "rank":
				if n, err := strconv.Atoi(v); v != "" && (err != nil || n < 1) {
					return nil, fmt.Errorf("line %d: rank must be a whole number from 1, or empty to clear it: %q", i+1, v)
				}
				u.meta["rank"] = v
			case "blocked_by":
				for _, n := range splitNames(v) {
					if !validName.MatchString(n) {
						return nil, fmt.Errorf("line %d: blocked_by takes track names separated by commas: %q", i+1, n)
					}
				}
				u.meta["blocked_by"] = strings.Join(splitNames(v), ", ")
			default:
				u.meta[k] = v
			}
			continue
		}
		t := strings.TrimSpace(l)
		if t == "" {
			continue
		}
		if block == "" {
			return nil, fmt.Errorf("line %d: %q is not a field; the fields are %s", i+1, t, strings.Join(cardFields, ", "))
		}
		if block == "later" {
			add(l)
		} else {
			add(t)
		}
	}
	if len(seen) == 0 {
		return nil, errors.New("no fields on stdin; " + cardUsage)
	}
	return u, u.check()
}

// cardCheckEval runs a new check once as the card is written. A var so tests need no gh.
var cardCheckEval evaluator = ghEval

// vetNewCheck refuses a check: that errors when run, so a track is never left waiting on a check
// that cannot wake it (EMI-543), and one outside the vocabulary, which tracks check never runs
// (as-1668-order-service-rename logged "unknown check" some 350 times). A check the card already
// holds passes.
func vetNewCheck(name string, u *cardUpdate) error {
	text := u.meta["check"]
	chk, ok := parseCheck(text)
	if !ok {
		if strings.TrimSpace(text) == "" {
			return nil
		}
		return fmt.Errorf("check: %q is not a check tracks check can run. Write one of: pr N approved | pr N merged | pr N green | pr owner/repo#N approved | ci BRANCH green | at YYYY-MM-DD HH:MM; else leave check: empty and say how to check under waiting_on:", text)
	}
	if v, err := getView(name); err == nil && strings.TrimSpace(v.Track.Check) == text {
		return nil
	}
	dir := u.meta["dir"]
	if dir == "" {
		if v, err := getView(name); err == nil {
			dir = v.Track.Dir
		}
	}
	if _, err := cardCheckEval(dir, chk); err != nil {
		return fmt.Errorf("check: %q errors when run: %v. Set dir: to the repo, or write pr owner/repo#N, so it can wake the track", text, err)
	}
	return nil
}

func (u *cardUpdate) check() error {
	if u.where != nil && (len(u.where) == 0 || len(u.where) > maxWhereLines) {
		return fmt.Errorf("where: takes one line of where it stands and at most %d lines of detail, got %d lines", maxWhereLines-1, len(u.where))
	}
	body := slices.Concat(u.where, u.asks, u.later, []string{u.tierWhy})
	if u.goal != nil {
		body = append(body, *u.goal)
	}
	for _, l := range body {
		if strings.HasPrefix(strings.TrimSpace(l), "## ") {
			return fmt.Errorf("a line cannot start with ## (it would start a card section): %q", l)
		}
	}
	for k, v := range u.meta {
		if comment.MatchString(v) {
			return fmt.Errorf("%s: %q has \" # \", which the card reads as a comment", k, v)
		}
	}
	if d, ok := u.meta["dir"]; ok && d != "" && !cardValueOK(d) {
		return fmt.Errorf("dir: must be an absolute path: %q", d)
	}
	return nil
}

// applyCardUpdate writes the agent's fields into the card text and stamps updated:. Everything
// else stays: mode, Goal (unless goal: is given), Standing orders, rex_session, claude_*,
// answered, and every check ask under Needs me that answered says Emil has not seen yet.
func applyCardUpdate(name, text string, u *cardUpdate, answered func(string) bool, now time.Time) (string, error) {
	c := parseCard(name, text)
	var err error
	keys := make([]string, 0, len(u.meta))
	for k := range u.meta {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if text, err = upsertMetaText(name, text, k, u.meta[k]); err != nil {
			return "", err
		}
	}
	if u.goal != nil {
		text = setSection(text, "Goal", []string{*u.goal}, "Where it is", "Needs me", "Standing orders", "Later")
	}
	if u.where != nil || u.tierWhy != "" {
		where, tierLn := u.where, ""
		for _, l := range strings.Split(c.Sections["Where it is"], "\n") {
			l = strings.TrimSpace(l)
			switch {
			case tierLine.MatchString(l):
				tierLn = l
			case u.where == nil && l != "":
				where = append(where, l)
			}
		}
		if u.tierWhy != "" {
			tierLn = "Tier " + u.meta["tier"] + ": " + u.tierWhy
		}
		if tierLn != "" {
			where = append(where, tierLn)
		}
		text = setSection(text, "Where it is", where, "Needs me", "Standing orders", "Later")
	}
	if u.asks != nil {
		var lines []string
		have := map[string]bool{}
		push := func(a string) {
			if a != "" && !have[a] {
				have[a] = true
				lines = append(lines, fmt.Sprintf("%d. %s", len(lines)+1, a))
			}
		}
		for _, a := range u.asks {
			push(a)
		}
		for _, a := range c.askList() {
			if isCheckAsk(a.text) && !answered(a.text) {
				push(a.text)
			}
		}
		text = setSection(text, "Needs me", lines, "Standing orders", "Later")
	}
	if u.later != nil {
		text = setSection(text, "Later", u.later)
	}
	return upsertMetaText(name, text, "updated", now.Format(time.RFC3339))
}

// setSection replaces the body of the card's last `## title` section (the one parseCard
// reads). A card without one gets it before the first of the before headings, or at the end.
func setSection(text, title string, body []string, before ...string) string {
	lines := strings.Split(text, "\n")
	bodyStart := 0
	if strings.TrimSpace(lines[0]) == "---" {
		for i := 1; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == "---" {
				bodyStart = i + 1
				break
			}
		}
	}
	start := -1
	for i := bodyStart; i < len(lines); i++ {
		if h, ok := heading(lines[i]); ok && h == title {
			start = i
		}
	}
	if start >= 0 {
		end := len(lines)
		for i := start + 1; i < len(lines); i++ {
			if _, ok := heading(lines[i]); ok {
				end = i
				break
			}
		}
		return strings.Join(slices.Replace(lines, start+1, end, append(slices.Clone(body), "")...), "\n")
	}
	sec := append(append([]string{"## " + title}, body...), "")
	for i := bodyStart; i < len(lines); i++ {
		if h, ok := heading(lines[i]); ok && slices.Contains(before, h) {
			return strings.Join(slices.Insert(lines, i, sec...), "\n")
		}
	}
	for len(lines) > bodyStart && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > bodyStart {
		lines = append(lines, "")
	}
	return strings.Join(append(lines, sec...), "\n")
}

// resolveCard is the card a write for name goes to: name's own while it is there, or the name
// it was renamed to. closed is true when that card was archived; errNoCard when there is none.
func resolveCard(name string) (cur string, closed bool, err error) {
	cur = name
	for range 2 { // renamedAway already follows a chain of renames to its end
		if _, err := os.Stat(cardPath(cur)); err == nil {
			return cur, false, nil
		}
		if archivedCard(cur) != "" {
			return cur, true, nil
		}
		to := renamedAway(cur)
		if to == "" || to == cur {
			break
		}
		cur = to
	}
	return cur, false, errNoCard
}

func cardCmd(args []string, in io.Reader, out io.Writer) error {
	if len(args) != 1 {
		return errors.New(cardUsage)
	}
	name := args[0]
	if !validName.MatchString(name) {
		return fmt.Errorf("not a track name: %q", name)
	}
	b, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	u, err := parseCardInput(string(b))
	if err != nil {
		return err
	}
	if err := vetNewCheck(name, u); err != nil {
		return err
	}
	if storeOn() {
		return cardStore(name, u, out)
	}
	for _, k := range portfolioFields {
		if _, ok := u.meta[k]; ok {
			return fmt.Errorf("%s: needs tracks.db: run tracks migrate first", k)
		}
	}
	var (
		cur    string
		closed bool
		asks   []ask
	)
	// The name is resolved under the cards lock, so a rename in progress is finished and logged
	// first. Only a hand-deleted card can vanish in between: look again once.
	for try := 0; ; try++ {
		err = withFileLock(func() error {
			if cur, closed, err = resolveCard(name); err != nil || closed {
				return err
			}
			answered := checkAskAnswered(cur)
			return updateCard(cur, func(text string) (string, error) {
				afterCardRead()
				t, err := applyCardUpdate(cur, text, u, answered, time.Now())
				asks = parseCard(cur, t).askList()
				return t, err
			})
		})
		if errors.Is(err, fs.ErrNotExist) && try == 0 {
			continue
		}
		if errors.Is(err, errSwitched) {
			return cardStore(name, u, out)
		}
		if errors.Is(err, errNoCard) {
			return fmt.Errorf("no card for %s: run tracks bind %s first", cur, cur)
		}
		if err != nil {
			return err
		}
		break
	}
	if cur != name {
		fmt.Fprintf(out, "renamed to %s\n", cur)
	}
	if closed {
		fmt.Fprintln(out, "closed")
		return nil
	}
	if len(asks) == 0 {
		fmt.Fprintln(out, "no asks")
	}
	texts := make([]string, 0, len(asks))
	for _, a := range asks {
		fmt.Fprintf(out, "%d. %s\n", a.n, a.text)
		texts = append(texts, a.text)
	}
	askNotes(u, texts, out)
	return nil
}

// bindCmd ties the calling session to the track: it makes the card when there is none, records
// $REX_SESSION on it and prints it. A closed or renamed track is reported and left alone. On
// tracks.db it refuses a track another live session holds, unless --force (EMI-427).
func bindCmd(args []string, out io.Writer) error {
	force := false
	if len(args) == 2 && args[0] == "--force" {
		force, args = true, args[1:]
	}
	if len(args) != 1 {
		return errors.New("usage: tracks bind [--force] NAME")
	}
	name := args[0]
	if !validName.MatchString(name) {
		return fmt.Errorf("not a track name: %q", name)
	}
	if storeOn() {
		return bindStore(name, force, out)
	}
	// Resolving, creating and recording the session all happen under the cards lock, so a rename
	// in progress is finished first and its old name is never made into a second card.
	var res bytes.Buffer
	err := withFileLock(func() error {
		cur, closed, err := resolveCard(name)
		switch {
		case closed || cur != name:
			if cur != name {
				fmt.Fprintf(&res, "renamed to %s\n", cur)
			}
			if closed {
				fmt.Fprintln(&res, "closed")
			}
			return nil
		case errors.Is(err, errNoCard):
			dir, _ := os.Getwd()
			if !cardValueOK(dir) {
				dir = ""
			}
			if err := createCard(name, []byte(cardText(name, defaultStartMode, "", dir, defaultGoal))); err != nil && !errors.Is(err, errExists) {
				return err
			}
		case err != nil:
			return err
		}
		if sess := currentRexSession(); sess != "" {
			err := updateCard(name, func(text string) (string, error) {
				return upsertMetaText(name, text, "rex_session", sess)
			})
			if err != nil {
				return err
			}
		}
		b, err := os.ReadFile(cardPath(name))
		res.Write(b)
		return err
	})
	if errors.Is(err, errSwitched) {
		return bindStore(name, force, out)
	}
	if err != nil {
		return err
	}
	_, err = out.Write(res.Bytes())
	return err
}
