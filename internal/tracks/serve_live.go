package tracks

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/emilthaudal/prism/internal/deskui"
	"github.com/emilthaudal/prism/internal/store"
)

const (
	// conversationPage is how many entries of the desk's conversation a snapshot or a page holds.
	conversationPage = 200
	handledPage      = 100
	transcriptMax    = 300
	// serveRecent is how long a stopped session or a closed question stays in the snapshot.
	serveRecent = 24 * time.Hour
	// diffTTL is how long a session's diff stats are reused before git runs again.
	diffTTL   = time.Minute
	gitTimout = 10 * time.Second
	stopWait  = 30 * time.Second
)

type apiTrack struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Goal string `json:"goal"`
	Mode string `json:"mode"`
	// ShownMode is the mode the track is shown in: waiting is computed from check or
	// waiting_on, no open ask and no working session (EMI-423). Prism groups by it.
	ShownMode string `json:"shown_mode"`
	Tier      string `json:"tier"`
	Rank      int    `json:"rank"`
	Today     string `json:"today"`
	Where     string `json:"where"`
	WaitingOn string `json:"waiting_on"`
	// Check is the track's check: line and its last answer, null when it has none (EMI-431).
	Check     *apiCheck `json:"check"`
	Links     []string  `json:"links"`
	BlockedBy []string  `json:"blocked_by"`
	UpdatedAt time.Time `json:"updated_at"`
	// Milestones are the steps to the goal, in order (EMI-485), left out when the track has none.
	Milestones []apiMilestone `json:"milestones,omitempty"`
	// MilestonesChangedAt is the last milestones set, tick or untick, left out until one is logged.
	MilestonesChangedAt *time.Time `json:"milestones_changed_at,omitempty"`
	// Headline is the track's work as a plain outcome, left out until its agent sets one.
	Headline string `json:"headline,omitempty"`
	// PRs are the PRs the track watches, and the ones done in the last day.
	PRs []apiPR `json:"prs,omitempty"`
}

type apiPR struct {
	PR          string    `json:"pr"`
	Title       string    `json:"title"`
	State       string    `json:"state"`
	DeployState string    `json:"deploy_state"`
	Since       time.Time `json:"since"`
	Done        bool      `json:"done"`
}

func apiPRs(list []store.TrackPR) []apiPR {
	var out []apiPR
	for _, p := range list {
		out = append(out, apiPR{PR: p.PR, Title: p.Title, State: p.State, DeployState: p.DeployState, Since: apiTime(p.StageAt), Done: !p.DoneAt.IsZero()})
	}
	return out
}

// apiActivity is one row of GET /v1/activity?since=TIME.
type apiActivity struct {
	At    time.Time `json:"at"`
	Track string    `json:"track"`
	Kind  string    `json:"kind"`
	Text  string    `json:"text"`
}

// activityText says an events row in words for the board's feed.
func activityText(e store.Event) string {
	switch e.Event {
	case "milestones":
		switch e.Kind {
		case "tick":
			return "reached: " + e.Text
		case "untick":
			return "reopened: " + e.Text
		}
		return "milestones set"
	case "mode":
		return "mode " + e.Kind
	case "check":
		if e.Kind == "yes" {
			return "check woke the track"
		}
		return "check went no"
	}
	return e.Text
}

// eventsMax is how many events GET /v1/activity?since=TIME returns.
const eventsMax = 2000

func (l *liveSource) activity(ctx context.Context, since time.Time) (any, error) {
	var evs []store.Event
	if err := withBareStore(func(st *store.Store) (err error) { evs, err = st.EventsSince(since, eventsMax); return err }); err != nil {
		return nil, err
	}
	out := []apiActivity{}
	for _, e := range evs {
		out = append(out, apiActivity{At: apiTime(e.At), Track: e.TrackName, Kind: e.Event, Text: activityText(e)})
	}
	return map[string]any{"events": out}, nil
}

type apiMilestone struct {
	Title     string     `json:"title"`
	Done      bool       `json:"done"`
	ReachedAt *time.Time `json:"reached_at,omitempty"`
	PR        string     `json:"pr,omitempty"`
	PRState   string     `json:"pr_state,omitempty"`
}

func apiMilestones(list []store.Milestone) []apiMilestone {
	var out []apiMilestone
	for _, m := range list {
		out = append(out, apiMilestone{Title: m.Title, Done: m.Done(), ReachedAt: apiTimePtr(m.ReachedAt), PR: m.PR, PRState: m.PRState})
	}
	return out
}

// apiCheck is a track's check: line as tracks check last answered it: answer is "yes" or "no",
// null with ran_at until it has an answer.
type apiCheck struct {
	Text   string     `json:"text"`
	Answer *string    `json:"answer"`
	RanAt  *time.Time `json:"ran_at"`
}

// trackCheck is a track's check text with the answer recorded for that exact text, if any.
func trackCheck(text string, rec store.Check, ok bool) *apiCheck {
	if text == "" {
		return nil
	}
	c := &apiCheck{Text: text}
	if ok && !rec.RanAt.IsZero() {
		a := "no"
		if rec.Answer {
			a = "yes"
		}
		c.Answer, c.RanAt = &a, apiTimePtr(rec.RanAt)
	}
	return c
}

type apiChanges struct {
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Files   int    `json:"files"`
	Branch  string `json:"branch"`
	Merged  bool   `json:"merged"`
}

type apiSubagent struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

type apiSession struct {
	ID         string        `json:"id"`
	Short      string        `json:"short"`
	Track      *string       `json:"track"`
	Parent     *string       `json:"parent"`
	Owner      string        `json:"owner"`
	Host       string        `json:"host"`
	Name       string        `json:"name"`
	Status     string        `json:"status"`
	WaitingFor string        `json:"waiting_for"`
	Activity   string        `json:"activity"`
	Subagents  []apiSubagent `json:"subagents"`
	LastAnswer string        `json:"last_answer"`
	// ContextTokens is the context of the session's last call (EMI-522); ContextHint is the
	// card's line for it, which past trackCompactAt nudges Emil to clear or compact his own.
	ContextTokens int         `json:"context_tokens"`
	ContextHint   string      `json:"context_hint,omitempty"`
	Changes       *apiChanges `json:"changes"`
	SeenAt        *time.Time  `json:"seen_at"`
	UpdatedAt     time.Time   `json:"updated_at"`
	// Loop is the session's loop (EMI-466), left out when it runs none.
	Loop *apiLoop `json:"loop,omitempty"`
}

type apiQuestion struct {
	ID             string             `json:"id"`
	Track          *string            `json:"track"`
	Session        *string            `json:"session"`
	From           string             `json:"from"`
	Question       string             `json:"question"`
	Options        []store.QOption    `json:"options"`
	Recommended    *int               `json:"recommended"`
	Recommendation *string            `json:"recommendation"`
	Evidence       []store.Evidence   `json:"evidence"`
	Links          []string           `json:"links"`
	Attachments    []store.Attachment `json:"attachments"`
	CreatedAt      time.Time          `json:"created_at"`
	Answer         map[string]any     `json:"answer"`
	// Delivery is "queued" while Emil's answer to a track agent's question waits to be typed into
	// the agent, "delivered" once it was, null for everything else.
	Delivery *string `json:"delivery"`
	// Held is true while a factory track's decision waits for the next digest (EMI-550): it stays
	// in the queue, but raises no notification or sound.
	Held bool `json:"held,omitempty"`
	// DiscussingAt is when Emil opened it to discuss with its track, left out when he is not: until
	// the hand back it takes no answer.
	DiscussingAt *time.Time `json:"discussing_at,omitempty"`
	// CanDiscuss is whether Emil can discuss it with its track: an open question from its card.
	CanDiscuss bool `json:"can_discuss,omitempty"`
}

type apiEntry struct {
	ID      string    `json:"id"`
	At      time.Time `json:"at"`
	Role    string    `json:"role"`
	Text    string    `json:"text"`
	Steps   int       `json:"steps,omitempty"`
	Session string    `json:"session,omitempty"`
	Outcome string    `json:"outcome,omitempty"`
}

type apiHandled struct {
	ID    string    `json:"id"`
	At    time.Time `json:"at"`
	Track string    `json:"track"`
	Kind  string    `json:"kind"`
	Did   string    `json:"did"`
	// Undone is true once Emil took the entry back; undoable kinds are answered, started, closed.
	Undone bool `json:"undone"`
}

type apiDesk struct {
	Session      string        `json:"session"`
	Status       string        `json:"status"`
	QueuedEvents int           `json:"queued_events"`
	Usage        *deskui.Usage `json:"usage"`
}

type apiSnapshot struct {
	Desk         apiDesk       `json:"desk"`
	Tracks       []apiTrack    `json:"tracks"`
	Sessions     []apiSession  `json:"sessions"`
	Questions    []apiQuestion `json:"questions"`
	Conversation []apiEntry    `json:"conversation"`
	Handled      []apiHandled  `json:"handled"`
}

// apiTime is t in UTC to the second, or the zero time.
func apiTime(t time.Time) time.Time { return t.UTC().Truncate(time.Second) }

func apiTimePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	v := apiTime(t)
	return &v
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func entryOf(e store.Entry) apiEntry {
	return apiEntry{ID: "m" + strconv.FormatInt(e.ID, 10), At: apiTime(e.At), Role: e.Role, Text: e.Text, Steps: e.Steps, Session: e.Session, Outcome: e.Outcome}
}

func apiQuestionOf(q store.Question, trackID map[string]string) apiQuestion {
	a := apiQuestion{ID: decisionLabel(q.ID), Track: strPtr(trackID[q.Track]), Session: strPtr(q.SessionID), From: q.From, Question: q.Question,
		Options: nonNil(q.Options), Evidence: nonNil(q.Evidence), Links: nonNil(q.Links), Attachments: nonNil(q.Attachments), CreatedAt: apiTime(q.CreatedAt), Recommendation: strPtr(q.Recommendation)}
	if q.Recommended > 0 {
		r := q.Recommended - 1
		a.Recommended = &r
	}
	switch {
	case !q.AnsweredAt.IsZero():
		a.Answer = map[string]any{"option": nil, "text": nil, "by": q.AnsweredBy, "at": apiTime(q.AnsweredAt)}
		if q.AnswerOption > 0 {
			a.Answer["option"] = q.AnswerOption - 1
		} else {
			a.Answer["text"] = q.AnswerText
		}
		if q.Control != "" {
			a.Answer["read_as"] = q.Control
		}
	case !q.ClosedAt.IsZero():
		a.Answer = map[string]any{"note": q.AnswerText, "by": "", "at": apiTime(q.ClosedAt)}
	}
	if q.Open() {
		a.DiscussingAt = apiTimePtr(q.DiscussingAt)
		a.CanDiscuss = !q.Discussing() && q.Discussable()
	}
	if q.From == "agent" && !q.AnsweredAt.IsZero() && !isHookPrompt(q) {
		d := "delivered"
		if q.DeliveredAt.IsZero() {
			d = "queued"
		}
		a.Delivery = &d
	}
	return a
}

// liveSource serves tracks.db and the headless desk.
type liveSource struct {
	desk        *deskRunner
	diffs       *diffCache
	transcripts transcriptCache
	stamp       string
	dirty       atomic.Bool
}

func newLiveSource(desk *deskRunner) *liveSource {
	l := &liveSource{desk: desk}
	l.diffs = &diffCache{m: map[string]diffEntry{}, changed: func() { l.dirty.Store(true) }}
	return l
}

func (l *liveSource) changed() bool {
	s := storeStamp() + usageStamp() + loopsStamp() + lastDigest(time.Now()).String()
	if l.desk != nil {
		s += l.desk.stamp()
	}
	moved := s != l.stamp || l.dirty.Swap(false)
	l.stamp = s
	return moved
}

func (l *liveSource) snapshot(ctx context.Context) (any, error) {
	var (
		views   []store.View
		list    []store.Session
		agents  []store.Subagent
		qs      []store.Question
		conv    []store.Entry
		handled []store.DeskLogEntry
		deskID  string
		checks  []store.NamedCheck
		miles   map[int64][]store.Milestone
		changed map[int64]time.Time
		heads   map[int64]string
		prs     []store.TrackPR
	)
	now := time.Now()
	err := withBareStore(func(st *store.Store) (err error) {
		if views, err = st.LiveTracks(); err != nil {
			return err
		}
		if checks, err = st.AllChecks(); err != nil {
			return err
		}
		if miles, err = st.AllMilestones(); err != nil {
			return err
		}
		if changed, err = st.MilestonesChanged(); err != nil {
			return err
		}
		if heads, err = st.AllHeadlines(); err != nil {
			return err
		}
		if prs, err = st.WatchedTrackPRs(); err != nil {
			return err
		}
		done, err := st.DonePRsSince(now.Add(-serveRecent))
		if err != nil {
			return err
		}
		prs = append(prs, done...)
		if list, err = st.Sessions(); err != nil {
			return err
		}
		if agents, err = st.Subagents(); err != nil {
			return err
		}
		if qs, err = st.RecentQuestions(now.Add(-serveRecent)); err != nil {
			return err
		}
		if conv, err = st.Conversation(0, conversationPage); err != nil {
			return err
		}
		if handled, err = st.DeskLogRecent(handledPage); err != nil {
			return err
		}
		deskID, err = st.DeskClaude()
		return err
	})
	if err != nil {
		return nil, err
	}
	snap := apiSnapshot{Tracks: []apiTrack{}, Sessions: []apiSession{}, Questions: []apiQuestion{}, Conversation: []apiEntry{}, Handled: []apiHandled{}}
	trackID := map[string]string{}
	working := map[string]bool{}
	loops := snapshotLoops()
	for _, s := range list {
		if s.Track != "" && s.Status == "working" && s.Host != "stopped" {
			working[s.Track] = true
		}
	}
	prsOf := map[int64][]store.TrackPR{}
	for _, p := range prs {
		prsOf[p.TrackID] = append(prsOf[p.TrackID], p)
	}
	checkOf := map[string]store.Check{}
	for _, c := range checks {
		checkOf[c.Track+": "+c.Text] = c.Check
	}
	for _, v := range views {
		t := v.Track
		id := strconv.FormatInt(t.ID, 10)
		rec, recOK := checkOf[t.Name+": "+t.Check]
		trackID[t.Name] = id
		shown := shownMode(t.Mode, idle(t.Check, t.WaitingOn, len(v.Asks), working[t.Name]))
		snap.Tracks = append(snap.Tracks, apiTrack{ID: id, Name: t.Name, Goal: t.Goal, Mode: t.Mode, ShownMode: shown, Tier: t.Tier, Rank: t.Rank, Today: t.Today,
			Where: t.Where, WaitingOn: t.WaitingOn, Check: trackCheck(t.Check, rec, recOK), Links: nonNil(splitLinks(t.Links)), BlockedBy: nonNil(t.BlockedBy), UpdatedAt: apiTime(t.UpdatedAt), Milestones: apiMilestones(miles[t.ID]), MilestonesChangedAt: apiTimePtr(changed[t.ID]), Headline: heads[t.ID], PRs: apiPRs(prsOf[t.ID])})
	}
	for _, s := range list {
		if s.Host == "stopped" && now.Sub(s.UpdatedAt) > serveRecent {
			continue
		}
		// The desk shows as the desk, and a session of Emil's with no track (any Claude he runs
		// outside tracks) is nothing the desk or the board has to show.
		if s.ID == deskID || (s.Owner == "emil" && trackID[s.Track] == "") {
			continue
		}
		a := apiSession{ID: s.ID, Short: shortID(s.ID), Track: strPtr(trackID[s.Track]), Parent: strPtr(s.ParentID), Owner: s.Owner, Host: s.Host,
			Name: s.Name, Status: s.Status, WaitingFor: s.WaitingFor, Activity: s.Activity, Subagents: []apiSubagent{}, LastAnswer: s.LastAnswer, SeenAt: apiTimePtr(s.SeenAt), UpdatedAt: apiTime(s.UpdatedAt)}
		if s.Host == "stopped" {
			a.Status = "stopped"
		} else {
			a.ContextTokens = sessionContext(s.ID)
			a.ContextHint = contextHint(a.ContextTokens, s.Owner)
		}
		if s.ParentID != "" {
			a.Loop = loops[s.Track]
		}
		if a.Name == "" {
			a.Name = s.Track
		}
		running := 0
		for _, x := range agents {
			if x.Session == s.ID {
				a.Subagents = append(a.Subagents, apiSubagent{Name: x.Name, Status: x.Status})
				if x.Status == "working" {
					running++
				}
			}
		}
		// A turn that ended while its subagents run is not the session's end: it waits on them
		// (EMI-426).
		if running > 0 && (a.Status == "done" || a.Status == "idle") {
			a.Status, a.Activity = "working", waitingOnAgents(running)
		}
		// A usage limit holds the session blocked so its notes wait; it asks nothing of Emil.
		if a.Status == "blocked" && store.UsageLimited(s.WaitingFor) {
			a.Status = "error"
		}
		if s.ID != deskID && s.Cwd != "" {
			a.Changes = l.diffs.get(s.Cwd)
		}
		snap.Sessions = append(snap.Sessions, a)
	}
	factory, factoryOf := []string{}, map[string]bool{}
	for _, v := range views {
		if m := v.Track.Mode; m != "focus" && m != "parked" {
			factory = append(factory, v.Track.Name)
			factoryOf[v.Track.Name] = true
		}
	}
	blocked := factoryBlocked(factory, qs)
	for _, q := range qs {
		a := apiQuestionOf(q, trackID)
		a.Held = decisionHeld(q, q.Track != "" && factoryOf[q.Track], blocked, now)
		snap.Questions = append(snap.Questions, a)
	}
	for _, e := range conv {
		snap.Conversation = append(snap.Conversation, entryOf(e))
	}
	slices.Reverse(handled)
	for _, e := range handled {
		tr := e.Track
		if id, ok := trackID[tr]; ok {
			tr = id
		}
		snap.Handled = append(snap.Handled, apiHandled{ID: "e" + strconv.FormatInt(e.ID, 10), At: apiTime(e.At), Track: tr, Kind: e.Kind, Did: e.Did, Undone: !e.UndoneAt.IsZero()})
	}
	snap.Desk = apiDesk{Session: deskID, Status: "idle", Usage: readUsage()}
	if l.desk != nil {
		snap.Desk.Status, snap.Desk.QueuedEvents = l.desk.state()
	}
	return snap, nil
}

func splitLinks(s string) []string {
	var out []string
	for _, l := range strings.Split(s, ",") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func (l *liveSource) conversation(ctx context.Context, before string) (any, error) {
	var id int64
	if before != "" {
		n, err := strconv.ParseInt(strings.TrimPrefix(before, "m"), 10, 64)
		if err != nil {
			return nil, errorf(http.StatusBadRequest, "not a conversation id: %q", before)
		}
		id = n
	}
	var conv []store.Entry
	if err := withBareStore(func(st *store.Store) (err error) { conv, err = st.Conversation(id, conversationPage); return err }); err != nil {
		return nil, err
	}
	out := []apiEntry{}
	for _, e := range conv {
		out = append(out, entryOf(e))
	}
	return map[string]any{"conversation": out}, nil
}

func (l *liveSource) act(ctx context.Context, kind, id, action string, body json.RawMessage) (int, any, error) {
	var in struct {
		Text   string `json:"text"`
		Option *int   `json:"option"`
		Note   string `json:"note"`
		Mode   string `json:"mode"`
		Swap   string `json:"swap"`
		// DeskToken is the restarting desk's own secret: prism desk restart run by the desk.
		DeskToken string `json:"desk_token"`

		ShowOptions bool          `json:"show_options"`
		Answers     []answerInput `json:"answers"`

		// A stream session to start (track, dir, model, parent, prompt), or to write to or close.
		Track, Dir, Model, Parent, Prompt, Session string
		NoteID                                     int64 `json:"note_id"`
	}
	if len(body) > 0 {
		if err := json.Unmarshal(body, &in); err != nil {
			return 0, nil, errorf(http.StatusBadRequest, "bad body: %v", err)
		}
	}
	switch kind {
	case "desk":
		if action == "restart" {
			if l.desk == nil {
				return 0, nil, errorf(http.StatusConflict, "prism server runs no desk")
			}
			msg, err := l.desk.restart(in.DeskToken != "" && l.desk.isDesk(in.DeskToken))
			if err != nil {
				return 0, nil, err
			}
			return http.StatusAccepted, map[string]string{"status": msg}, nil
		}
		if strings.TrimSpace(in.Text) == "" {
			return 0, nil, errorf(http.StatusBadRequest, "the message is empty")
		}
		e, err := l.desk.post(in.Text)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusAccepted, entryOf(e), nil
	case "answers":
		return l.answers(in.Answers)
	case "questions":
		if action == "ask" {
			return l.ask(id, in.Text, in.ShowOptions)
		}
		if action == "discuss" {
			qid, err := questionID(id)
			if err != nil {
				return 0, nil, errorf(http.StatusNotFound, "%s", err.Error())
			}
			return discuss(qid)
		}
		return l.question(id, action, in.Option, in.Text, in.Note)
	case "sessions":
		return l.session(ctx, id, action)
	case "tracks":
		return l.track(ctx, id, action, in.Mode, in.Swap)
	case "handled":
		return l.undoHandled(id, action)
	case "streams":
		return streamAct(action, in.Track, in.Dir, in.Model, in.Parent, in.Prompt, in.Session)
	}
	return 0, nil, errorf(http.StatusNotFound, "no such action")
}

func storeErr(err error) error {
	switch {
	case errors.Is(err, store.ErrNoQuestion), errors.Is(err, store.ErrNoSession), errors.Is(err, store.ErrNoTrack):
		return errorf(http.StatusNotFound, "%s", err.Error())
	case errors.Is(err, store.ErrQuestionClosed), errors.Is(err, store.ErrDiscussing), errors.Is(err, store.ErrNotDiscussable):
		return errorf(http.StatusConflict, "%s", err.Error())
	case errors.Is(err, store.ErrBadOption), errors.Is(err, store.ErrEmptyAnswer):
		return errorf(http.StatusBadRequest, "%s", err.Error())
	}
	return err
}

// answerInput is one answer of POST /v1/answers; option counts from 0.
type answerInput struct {
	ID     string `json:"id"`
	Option *int   `json:"option"`
	Text   string `json:"text"`
}

func deliveryReply(status string, queued bool) map[string]string {
	delivery := "delivered"
	if queued {
		delivery = "queued"
	}
	return map[string]string{"status": status, "delivery": delivery}
}

// answers is POST /v1/answers: one asker's answers, recorded and delivered as one message.
func (l *liveSource) answers(in []answerInput) (int, any, error) {
	items := make([]batchAnswer, len(in))
	for i, a := range in {
		qid, err := questionID(a.ID)
		if err != nil {
			return 0, nil, errorf(http.StatusNotFound, "%s", err.Error())
		}
		items[i] = batchAnswer{ID: qid, Text: a.Text}
		if a.Option != nil {
			if *a.Option < 0 {
				return 0, nil, errorf(http.StatusBadRequest, "option %d: %v", *a.Option, store.ErrBadOption)
			}
			items[i].Option, items[i].Text = *a.Option+1, ""
		}
	}
	status, queued, err := answerBatch(items, "emil")
	if err != nil {
		return 0, nil, storeErr(err)
	}
	return http.StatusOK, deliveryReply(status, queued), nil
}

// ask is POST /v1/questions/{id}/ask: Emil asks the agent about its question without answering it.
func (l *liveSource) ask(id, text string, showOptions bool) (int, any, error) {
	qid, err := questionID(id)
	if err != nil {
		return 0, nil, errorf(http.StatusNotFound, "%s", err.Error())
	}
	var toDesk func(string) error
	if l.desk != nil {
		toDesk = func(s string) error { _, err := l.desk.post(s); return err }
	}
	status, queued, err := askQuestion(qid, text, showOptions, toDesk)
	if err != nil {
		return 0, nil, storeErr(err)
	}
	return http.StatusOK, deliveryReply(status, queued), nil
}

// question answers or closes a question as Emil. Options count from 0 here and from 1 in the store.
func (l *liveSource) question(id, action string, option *int, text, note string) (int, any, error) {
	qid, err := questionID(id)
	if err != nil {
		return 0, nil, errorf(http.StatusNotFound, "%s", err.Error())
	}
	switch action {
	case "answer":
		opt := 0
		if option != nil {
			if *option < 0 {
				return 0, nil, errorf(http.StatusBadRequest, "option %d: %v", *option, store.ErrBadOption)
			}
			opt, text = *option+1, ""
		}
		status, queued, err := answerQuestionQueued(qid, opt, text, "emil", "")
		if err != nil {
			return 0, nil, storeErr(err)
		}
		delivery := "delivered"
		if queued {
			delivery = "queued"
		}
		return http.StatusOK, map[string]string{"status": status, "delivery": delivery}, nil
	case "close":
		if err := withBareStore(func(st *store.Store) error { return st.CloseQuestion(qid, note) }); err != nil {
			return 0, nil, storeErr(err)
		}
	default:
		return 0, nil, errorf(http.StatusNotFound, "no action %s on a question", action)
	}
	return http.StatusOK, nil, nil
}

func (l *liveSource) findSession(id string) (store.Session, error) {
	var list []store.Session
	if err := withBareStore(func(st *store.Store) (err error) { list, err = st.Sessions(); return err }); err != nil {
		return store.Session{}, err
	}
	i := slices.IndexFunc(list, func(s store.Session) bool { return s.ID == id })
	if i < 0 {
		return store.Session{}, errorf(http.StatusNotFound, "no session %s", id)
	}
	return list[i], nil
}

func (l *liveSource) session(ctx context.Context, id, action string) (int, any, error) {
	s, err := l.findSession(id)
	if err != nil {
		return 0, nil, err
	}
	short := shortID(s.ID)
	label := sessionLabel(s.Track, s.Name, s.ID)
	if isStream(s.ID) {
		// Taking a stream session over opens it in Rex.
		switch action {
		case "takeover", "rex":
			return streamRex(s.ID)
		case "giveback", "handback":
			return streamHandBack(s.ID)
		case "stop":
			return streamStop(s.ID)
		}
	}
	switch action {
	case "rex":
		action = "takeover"
	case "handback":
		action = "giveback"
	}
	switch action {
	case "takeover":
		var deskID string
		if err := withBareStore(func(st *store.Store) (err error) { deskID, err = st.DeskClaude(); return err }); err != nil {
			return 0, nil, err
		}
		if s.ID == deskID {
			return 0, nil, errorf(http.StatusConflict, "the desk's own session is not taken over: write to it in the conversation")
		}
		if err := withBareStore(func(st *store.Store) error { return st.SetOwner(s.ID, "emil") }); err != nil {
			return 0, nil, storeErr(err)
		}
	case "giveback":
		if err := withBareStore(func(st *store.Store) error { return st.SetOwner(s.ID, "desk") }); err != nil {
			return 0, nil, storeErr(err)
		}
		if s.Owner != "desk" && l.desk != nil {
			l.desk.event(label + " is yours again: Emil gave it back (" + short + ")")
		}
	case "seen":
		if err := withBareStore(func(st *store.Store) error { return st.MarkSeen(s.ID) }); err != nil {
			return 0, nil, storeErr(err)
		}
	case "stop":
		return 0, nil, errorf(http.StatusConflict, "%s is not a stream session: end it in its Rex pane", label)
	default:
		return 0, nil, errorf(http.StatusNotFound, "no action %s on a session", action)
	}
	return http.StatusOK, nil, nil
}

func (l *liveSource) track(ctx context.Context, id, action, mode, swap string) (int, any, error) {
	var views []store.View
	if err := withBareStore(func(st *store.Store) (err error) { views, err = st.LiveTracks(); return err }); err != nil {
		return 0, nil, err
	}
	i := slices.IndexFunc(views, func(v store.View) bool { return strconv.FormatInt(v.Track.ID, 10) == id })
	if i < 0 {
		return 0, nil, errorf(http.StatusNotFound, "no open track %s", id)
	}
	name := views[i].Track.Name
	switch action {
	case "mode":
		if !slices.Contains(cardModes, mode) {
			return 0, nil, errorf(http.StatusBadRequest, "mode must be one of %s", strings.Join(cardModes, ", "))
		}
		// A third focus track answers 409 with the tracks in focus, older first, so Prism asks
		// which one moves to background and sends the answer back as swap (EMI-423).
		if err := setModeChecked(name, mode, swap); err != nil {
			var full *focusFullError
			if errors.As(err, &full) {
				return 0, nil, apiError{code: http.StatusConflict, msg: err.Error(), focus: full.focus}
			}
			return 0, nil, err
		}
	case "open":
		// A track the desk runs in the background has no Rex session of its own: Open in Rex
		// takes its session over.
		if s, ok := bgSession(name); ok && s.Host != "stopped" {
			if isStream(s.ID) {
				return 0, nil, errorf(http.StatusConflict, "%s runs on prism server's stream runner: Open in Rex takes it over", name)
			}
			return 0, nil, errorf(http.StatusConflict, "%s's session is not one prism server runs: end it in its Rex pane", name)
		}
		if err := open([]string{name}, io.Discard, palette{}); err != nil {
			return 0, nil, err
		}
	case "close":
		// As tracks close --yes NAME, which the app confirmed first. The close is logged for the
		// handled log, so Emil sees it there and can reopen it; the desk is not told, so it costs
		// no turn.
		_, note, err := closeTrack(name, time.Now(), "")
		if err != nil {
			return 0, nil, err
		}
		if err := withStore(func(st *store.Store) error {
			_, err := st.LogDesk(name, "closed", "", "Emil closed it from Prism")
			return err
		}); err != nil {
			return 0, nil, fmt.Errorf("%s, but could not log it: %w", note, err)
		}
		return http.StatusOK, map[string]string{"status": note}, nil
	case "loop/stop":
		msg, err := requestLoopStop(name)
		if errors.Is(err, errNoLoop) {
			return 0, nil, errorf(http.StatusNotFound, "%s", err.Error())
		}
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, map[string]string{"status": msg}, nil
	default:
		return 0, nil, errorf(http.StatusNotFound, "no action %s on a track", action)
	}
	return http.StatusOK, nil, nil
}

// transcript reads the session's Claude JSONL: Emil's prompts, the assistant's text with its
// tool calls folded into steps, the newest transcriptMax entries.
func (l *liveSource) transcript(ctx context.Context, id string) (any, error) {
	if !claudeSessionID.MatchString(id) {
		return nil, errorf(http.StatusNotFound, "not a session id: %q", id)
	}
	paths, _ := filepath.Glob(filepath.Join(transcriptsDir(), "*", id+".jsonl"))
	entries := []apiTranscriptEntry{}
	if len(paths) == 0 {
		if s, err := l.findSession(id); err == nil && s.LastAnswer != "" {
			entries = append(entries, apiTranscriptEntry{Role: "assistant", Text: s.LastAnswer, At: apiTime(s.UpdatedAt)})
		}
		return map[string]any{"entries": entries}, nil
	}
	entries, err := l.transcripts.entries(paths[0])
	if err != nil {
		return nil, err
	}
	var senders map[string]string
	_ = withBareStore(func(st *store.Store) (err error) { senders, err = st.Senders(id); return err })
	for i, e := range entries {
		if e.Role == "user" {
			entries[i].From = senderOf(e.Text, senders)
		}
	}
	return map[string]any{"entries": entries}, nil
}

// senderOf is who sent a prompt: the writer of the session's row with its text, else what its
// first word says (the desk's mark, a system wake), else Emil, who typed it.
func senderOf(text string, senders map[string]string) string {
	text = strings.TrimSpace(text)
	if from, ok := senders[text]; ok {
		return from
	}
	switch {
	case strings.HasPrefix(text, deskMark):
		return "desk"
	case strings.HasPrefix(text, "[check] "), strings.HasPrefix(text, "[review] "), strings.HasPrefix(text, "[milestone] "), strings.HasPrefix(text, discussMark):
		return "system"
	}
	return "emil"
}

// apiTranscriptEntry is a prompt (role user, from emil, desk or system), an assistant turn with
// its tool calls counted as steps and named as work, or a compaction with its summary. A
// compaction's text is empty, so an app that doesn't know the role leaves it out.
type apiTranscriptEntry struct {
	Role    string    `json:"role"`
	From    string    `json:"from,omitempty"`
	Text    string    `json:"text"`
	Steps   int       `json:"steps,omitempty"`
	Work    string    `json:"work,omitempty"`
	Summary string    `json:"summary,omitempty"`
	At      time.Time `json:"at"`
	tally   *workTally
}

// foldLines folds r's complete transcript lines onto out and returns how many bytes they took: a
// user prompt is one entry, and the assistant's messages up to the next prompt are one, their
// tool calls counted as steps. A last line without its newline is left for the next read: the
// session may be midway through writing it.
func foldLines(out []apiTranscriptEntry, r io.Reader) ([]apiTranscriptEntry, int64) {
	br := bufio.NewReaderSize(r, 64<<10)
	var n int64
	for {
		line, err := br.ReadBytes('\n')
		if err != nil {
			return out, n
		}
		n += int64(len(line))
		out = foldLine(out, line)
	}
}

func foldLine(out []apiTranscriptEntry, line []byte) []apiTranscriptEntry {
	var rec struct {
		Type      string    `json:"type"`
		Timestamp time.Time `json:"timestamp"`
		IsMeta    bool      `json:"isMeta"`
		// The summary a compaction writes as a user line is not a prompt anyone sent: Claude's
		// window shows it as a divider, and so does the track view.
		IsCompactSummary          bool `json:"isCompactSummary"`
		IsVisibleInTranscriptOnly bool `json:"isVisibleInTranscriptOnly"`
		Message                   struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		// A prompt delivered mid-turn is written as a queued command, not a user line.
		Attachment struct {
			Type        string `json:"type"`
			Prompt      string `json:"prompt"`
			CommandMode string `json:"commandMode"`
		} `json:"attachment"`
	}
	if json.Unmarshal(line, &rec) != nil || rec.IsMeta {
		return out
	}
	at := apiTime(rec.Timestamp)
	if rec.Type == "attachment" {
		if a := rec.Attachment; a.Type == "queued_command" && a.CommandMode == "prompt" && strings.TrimSpace(a.Prompt) != "" {
			out = append(out, apiTranscriptEntry{Role: "user", Text: a.Prompt, At: at})
		}
		return out
	}
	text, uses, prompt := contentOf(rec.Message.Content)
	switch {
	case rec.IsCompactSummary:
		return append(out, apiTranscriptEntry{Role: "compaction", Summary: text, At: at})
	case rec.IsVisibleInTranscriptOnly:
		return out
	}
	switch rec.Type {
	case "user":
		if prompt && strings.TrimSpace(text) != "" {
			out = append(out, apiTranscriptEntry{Role: "user", Text: commandText(text), At: at})
		}
	case "assistant":
		if text == "" && len(uses) == 0 {
			return out
		}
		n := len(out)
		if n == 0 || out[n-1].Role != "assistant" {
			out = append(out, apiTranscriptEntry{Role: "assistant", tally: &workTally{}})
			n++
		}
		e := &out[n-1]
		e.Text = joinText(e.Text, text)
		e.Steps += len(uses)
		e.At = at
		if e.tally == nil {
			e.tally = &workTally{}
		}
		for _, u := range uses {
			e.tally.add(u)
		}
		e.Work = e.tally.label()
	}
	return out
}

// commandText is a slash command as it was typed ("/track NAME"), not the tags Claude writes it
// down as; other text is as it was.
func commandText(text string) string {
	name, ok := between(text, "<command-name>", "</command-name>")
	if !ok {
		return text
	}
	if args, _ := between(text, "<command-args>", "</command-args>"); strings.TrimSpace(args) != "" {
		return name + " " + args
	}
	return name
}

func between(s, open, close string) (string, bool) {
	_, rest, ok := strings.Cut(s, open)
	if !ok {
		return "", false
	}
	in, _, ok := strings.Cut(rest, close)
	return in, ok
}

// toolCall is a tool call in an assistant message: its tool and the file it names, if any.
type toolCall struct {
	Name  string `json:"name"`
	Input struct {
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
	} `json:"input"`
}

// workTally counts a turn's tool calls by what they did, as opencode-rune names a turn's work:
// "Edited 2 files · 3 reads, 1 command".
type workTally struct {
	edited                         map[string]bool
	reads, searches, commands, web int
	agents, other                  int
}

func (w *workTally) add(u toolCall) {
	switch u.Name {
	case "Edit", "MultiEdit", "Write", "NotebookEdit":
		if w.edited == nil {
			w.edited = map[string]bool{}
		}
		w.edited[u.Input.FilePath+u.Input.NotebookPath] = true
	case "Read":
		w.reads++
	case "Grep", "Glob":
		w.searches++
	case "Bash":
		w.commands++
	case "WebFetch", "WebSearch":
		w.web++
	case "Agent", "Task":
		w.agents++
	default:
		w.other++
	}
}

func (w *workTally) label() string {
	var parts []string
	count := func(n int, one, many string) {
		if n == 1 {
			parts = append(parts, "1 "+one)
		} else if n > 1 {
			parts = append(parts, fmt.Sprintf("%d %s", n, many))
		}
	}
	count(w.reads, "read", "reads")
	count(w.searches, "search", "searches")
	count(w.commands, "command", "commands")
	count(w.web, "web lookup", "web lookups")
	count(w.agents, "agent", "agents")
	count(w.other, "other tool", "other tools")
	rest := strings.Join(parts, ", ")
	if n := len(w.edited); n > 0 {
		head := fmt.Sprintf("Edited %d file%s", n, map[bool]string{true: "", false: "s"}[n == 1])
		if rest == "" {
			return head
		}
		return head + " · " + rest
	}
	if rest == "" {
		return ""
	}
	return strings.ToUpper(rest[:1]) + rest[1:]
}

// transcriptCache keeps the folded tail of the transcripts read lately and how far each was
// read, so the app asking again after a session wrote more folds only the new lines: a long
// session's transcript is tens of megabytes, and the app asks on each of the session's updates.
type transcriptCache struct {
	mu sync.Mutex
	m  map[string]*foldedTranscript
}

type foldedTranscript struct {
	read    int64
	entries []apiTranscriptEntry
	used    time.Time
}

// transcriptCacheMax is how many transcripts the cache keeps folded.
const transcriptCacheMax = 8

// entries is the newest transcriptMax entries of the transcript at path.
func (c *transcriptCache) entries(path string) ([]apiTranscriptEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]*foldedTranscript{}
	}
	t := c.m[path]
	// A file shorter than what was read was replaced: fold it again from the start.
	if t == nil || fi.Size() < t.read {
		t = &foldedTranscript{}
	}
	if fi.Size() > t.read {
		if _, err := f.Seek(t.read, io.SeekStart); err != nil {
			return nil, err
		}
		var n int64
		t.entries, n = foldLines(t.entries, io.LimitReader(f, fi.Size()-t.read))
		t.read += n
		// Folding only ever changes the last entry, so the older ones can go.
		if len(t.entries) > transcriptMax {
			t.entries = slices.Clone(t.entries[len(t.entries)-transcriptMax:])
		}
	}
	t.used = time.Now()
	c.m[path] = t
	if len(c.m) > transcriptCacheMax {
		oldest := path
		for p, e := range c.m {
			if e.used.Before(c.m[oldest].used) {
				oldest = p
			}
		}
		delete(c.m, oldest)
	}
	return slices.Clone(t.entries), nil
}

// contentOf reads a message's content: its text, its tool calls, and whether it is a prompt
// (text a person or a delivered message wrote) rather than tool results.
func contentOf(raw json.RawMessage) (text string, uses []toolCall, prompt bool) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, nil, true
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
		toolCall
	}
	_ = json.Unmarshal(raw, &blocks)
	prompt = len(blocks) > 0
	for _, b := range blocks {
		switch b.Type {
		case "text":
			text = joinText(text, b.Text)
		case "tool_use":
			uses = append(uses, b.toolCall)
		case "tool_result":
			prompt = false
		}
	}
	return text, uses, prompt
}

func joinText(a, b string) string {
	switch {
	case strings.TrimSpace(b) == "":
		return a
	case a == "":
		return b
	}
	return a + "\n\n" + b
}

type diffEntry struct {
	at      time.Time
	changes *apiChanges
	running bool
}

// diffCache keeps each folder's diff stats against main for diffTTL, computing them off the
// request path: a snapshot shows what is cached and a later change brings the fresh stats.
type diffCache struct {
	mu      sync.Mutex
	m       map[string]diffEntry
	changed func()
}

func (d *diffCache) get(cwd string) *apiChanges {
	d.mu.Lock()
	defer d.mu.Unlock()
	e := d.m[cwd]
	if !e.running && time.Since(e.at) > diffTTL {
		e.running = true
		d.m[cwd] = e
		go func() {
			c := gitChanges(cwd)
			d.mu.Lock()
			old := d.m[cwd].changes
			d.m[cwd] = diffEntry{at: time.Now(), changes: c}
			d.mu.Unlock()
			if fmt.Sprint(old) != fmt.Sprint(c) {
				d.changed()
			}
		}()
	}
	return e.changes
}

// gitOut runs git in a session's folder without anything the folder's config can run: no
// fsmonitor, no hooks, no external diff or textconv, and only PATH and HOME from serve's
// environment, so no secret of serve's reaches it.
func gitOut(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "-C", dir}, args...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0"}
	b, err := cmd.Output()
	return strings.TrimSpace(string(b)), err
}

// gitChanges is the committed work in dir against main (or master) since they parted; nil
// outside a repository or on the base branch itself. Comparing two commits never reads the
// working tree, so no clean filter of the folder's runs.
func gitChanges(dir string) *apiChanges {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimout)
	defer cancel()
	branch, err := gitOut(ctx, dir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return nil
	}
	base := ""
	for _, b := range []string{"main", "master"} {
		if _, err := gitOut(ctx, dir, "rev-parse", "--verify", "-q", b); err == nil {
			base = b
			break
		}
	}
	if base == "" || branch == base {
		return nil
	}
	fork, err := gitOut(ctx, dir, "merge-base", base, "HEAD")
	if err != nil {
		return nil
	}
	out, err := gitOut(ctx, dir, "diff", "--numstat", "--no-ext-diff", "--no-textconv", fork, "HEAD")
	if err != nil {
		return nil
	}
	c := &apiChanges{Branch: branch}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) < 3 {
			continue
		}
		c.Files++
		a, _ := strconv.Atoi(f[0])
		r, _ := strconv.Atoi(f[1])
		c.Added += a
		c.Removed += r
	}
	if _, err := gitOut(ctx, dir, "merge-base", "--is-ancestor", "HEAD", base); err == nil && c.Files == 0 {
		c.Merged = true
	}
	return c
}

// undoHandled is u in the pane's handled log: it takes back the desk's entry id ("e501"), which
// opens again a track the desk closed, or disregards an answer, or ends a start. Only this route
// and the pane's keypress reach undoEntry, so only Emil's click reopens a track from the app.
func (l *liveSource) undoHandled(id, action string) (int, any, error) {
	if action != "undo" {
		return 0, nil, errorf(http.StatusNotFound, "no action %s on a handled entry", action)
	}
	n, err := strconv.ParseInt(strings.TrimPrefix(id, "e"), 10, 64)
	if err != nil {
		return 0, nil, errorf(http.StatusNotFound, "no handled entry %s", id)
	}
	var e store.DeskLogEntry
	if err := withBareStore(func(st *store.Store) (err error) { e, err = st.DeskEntry(n); return err }); err != nil {
		if errors.Is(err, store.ErrNoEntry) {
			return 0, nil, errorf(http.StatusNotFound, "no handled entry %s", id)
		}
		return 0, nil, err
	}
	switch {
	case e.Kind != "answered" && e.Kind != "started" && e.Kind != "closed":
		return 0, nil, errorf(http.StatusBadRequest, "only the desk's answers, starts and closes can be taken back")
	case !e.UndoneAt.IsZero():
		return 0, nil, errorf(http.StatusConflict, "that was taken back already")
	}
	return http.StatusOK, map[string]any{"status": undoEntry(cleanDeskEntry(e), "")}, nil
}
