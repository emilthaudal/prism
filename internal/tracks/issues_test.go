package tracks

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestIssueDecision(t *testing.T) {
	todo, prog := issueStatus{"Todo", "todo"}, issueStatus{"In Progress", "started"}
	rev, done, canc := issueStatus{"In Review", "started"}, issueStatus{"Done", "done"}, issueStatus{"Canceled", "done"}
	cases := []struct {
		name    string
		working bool
		pr      prSignal
		cur     issueStatus
		target  string
		move    bool
	}{
		{"working from todo", true, prSignal{}, todo, statusInProgress, true},
		{"working already in progress", true, prSignal{}, prog, statusInProgress, false},
		{"working never moves back from review", true, prSignal{}, rev, statusInProgress, false},
		{"open PR from progress", true, prSignal{Open: true}, prog, statusInReview, true},
		{"open PR from todo", false, prSignal{Open: true}, todo, statusInReview, true},
		{"open PR already in review", false, prSignal{Open: true}, rev, statusInReview, false},
		{"merged from review", false, prSignal{Merged: true}, rev, statusDone, true},
		{"merged with another PR open stays in review", false, prSignal{Open: true, Merged: true}, prog, statusInReview, true},
		{"merged never touches done", false, prSignal{Merged: true}, done, statusDone, false},
		{"canceled untouched", true, prSignal{Open: true}, canc, statusInReview, false},
		{"review never moves back to progress", false, prSignal{Open: true}, rev, statusInReview, false},
		{"nothing to do", false, prSignal{}, todo, "", false},
	}
	for _, c := range cases {
		got := issueTarget(c.working, c.pr)
		if got != c.target {
			t.Errorf("%s: target %q, want %q", c.name, got, c.target)
		}
		if got != "" && shouldMove(c.cur, got) != c.move {
			t.Errorf("%s: shouldMove = %v, want %v", c.name, !c.move, c.move)
		}
	}
}

type fakeTracker struct {
	st    issueStatus
	moves []string
	noWay bool
}

func (f *fakeTracker) Status(string) (issueStatus, error) { return f.st, nil }
func (f *fakeTracker) Move(key, target string) (bool, error) {
	if f.noWay {
		return false, nil
	}
	f.moves = append(f.moves, key+"->"+target)
	return true, nil
}

func issueCard(links string) *Card {
	return &Card{Name: "t", Meta: map[string]string{"dir": "/x", "links": links}}
}

func TestSyncIssues(t *testing.T) {
	t.Setenv("TRACKS_ISSUE_URLS", "EMI=https://linear.app/x/issue/,*=https://x.atlassian.net/browse/")
	t.Setenv("TRACKS_HOME", t.TempDir())
	ft := &fakeTracker{st: issueStatus{"Todo", "todo"}}
	deps := func(p prSignal, working bool, tr issueTracker) issueDeps {
		return issueDeps{
			tracker: func(k string) issueTracker {
				if strings.HasPrefix(k, "AS-") {
					return nil
				}
				return tr
			},
			prs:     func(string, []string, string) (prSignal, error) { return p, nil },
			working: func() map[string]bool { return map[string]bool{"t": working} },
		}
	}
	var out, errw bytes.Buffer
	syncIssues([]*Card{issueCard("EMI-1, AS-2, https://example.com")}, nil, false, deps(prSignal{Open: true}, true, ft), &out, &errw)
	if len(ft.moves) != 1 || ft.moves[0] != "EMI-1->In Review" {
		t.Fatalf("moves %v (out %q err %q)", ft.moves, out.String(), errw.String())
	}
	if !strings.Contains(out.String(), "EMI-1: Todo -> In Review, moved") {
		t.Errorf("out %q", out.String())
	}
	ft.moves, out = nil, bytes.Buffer{}
	syncIssues([]*Card{issueCard("EMI-1")}, nil, true, deps(prSignal{Open: true}, true, ft), &out, &errw)
	if len(ft.moves) != 0 || !strings.Contains(out.String(), "would move") {
		t.Errorf("dry run moved %v, out %q", ft.moves, out.String())
	}
	out = bytes.Buffer{}
	syncIssues([]*Card{issueCard("EMI-1")}, nil, false, deps(prSignal{}, false, ft), &out, &errw)
	if len(ft.moves) != 0 || out.Len() != 0 {
		t.Errorf("no signal moved %v, out %q", ft.moves, out.String())
	}
}

func TestIssuePRSignal(t *testing.T) {
	b := []byte(`[{"state":"OPEN","isDraft":false,"title":"x","headRefName":"emil/emi-5-foo","body":""},
{"state":"MERGED","title":"EMI-50: other","headRefName":"a","body":""},
{"state":"OPEN","isDraft":true,"title":"EMI-5 draft","headRefName":"a","body":""}]`)
	s, err := issuePRSignal(b, "EMI-5")
	if err != nil || !s.Open || s.Merged {
		t.Errorf("got %+v %v", s, err)
	}
}

func TestTrackerClients(t *testing.T) {
	var posted []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/graphql":
			var req struct{ Query string }
			json.NewDecoder(r.Body).Decode(&req)
			if strings.Contains(req.Query, "issueUpdate") {
				posted = append(posted, "linear")
				w.Write([]byte(`{"data":{"issueUpdate":{"success":true}}}`))
				return
			}
			w.Write([]byte(`{"data":{"issue":{"id":"i1","state":{"name":"Todo","type":"unstarted"},"team":{"states":{"nodes":[{"id":"s1","name":"In Review","type":"started"}]}}}}}`))
		case strings.HasSuffix(r.URL.Path, "/transitions") && r.Method == "GET":
			w.Write([]byte(`{"transitions":[{"id":"31","name":"Ship it","to":{"name":"Done"}}]}`))
		case strings.HasSuffix(r.URL.Path, "/transitions"):
			posted = append(posted, "jira")
			w.WriteHeader(204)
		default:
			w.Write([]byte(`{"fields":{"status":{"name":"In Progress","statusCategory":{"key":"indeterminate"}}}}`))
		}
	}))
	defer srv.Close()
	l := &linearClient{endpoint: srv.URL + "/graphql", key: "k"}
	if st, err := l.Status("EMI-1"); err != nil || st != (issueStatus{"Todo", "todo"}) {
		t.Errorf("linear status %+v %v", st, err)
	}
	if ok, err := l.Move("EMI-1", statusInReview); !ok || err != nil {
		t.Errorf("linear move %v %v", ok, err)
	}
	if ok, _ := l.Move("EMI-1", statusDone); ok {
		t.Error("linear moved to a status the team lacks")
	}
	j := &jiraClient{site: srv.URL, email: "e", token: "t"}
	if st, err := j.Status("AS-1"); err != nil || st != (issueStatus{"In Progress", "started"}) {
		t.Errorf("jira status %+v %v", st, err)
	}
	if ok, err := j.Move("AS-1", statusDone); !ok || err != nil {
		t.Errorf("jira move %v %v", ok, err)
	}
	if ok, _ := j.Move("AS-1", statusInReview); ok {
		t.Error("jira moved without a transition")
	}
	if len(posted) != 2 {
		t.Errorf("posted %v", posted)
	}
}

func TestTrackerForNeedsCredentials(t *testing.T) {
	t.Setenv("TRACKS_ISSUE_URLS", "EMI=https://linear.app/x/issue/,*=https://x.atlassian.net/browse/")
	t.Setenv("TRACKS_LINEAR_API_KEY", "")
	t.Setenv("TRACKS_JIRA_EMAIL", "")
	t.Setenv("TRACKS_JIRA_API_TOKEN", "")
	if trackerFor("EMI-1") != nil || trackerFor("AS-1") != nil {
		t.Fatal("tracker without credentials")
	}
	t.Setenv("TRACKS_LINEAR_API_KEY", "k")
	t.Setenv("TRACKS_JIRA_EMAIL", "e")
	t.Setenv("TRACKS_JIRA_API_TOKEN", "t")
	if trackerFor("EMI-1") == nil || trackerFor("AS-1") == nil {
		t.Fatal("no tracker with credentials")
	}
}

// A track whose dir is a folder of repos finds an issue's PRs in the repos it names: its PR links
// and its milestones' PRs, each listed once per run however many keys ask (stalled-prs-dec7 and
// security-bumps-dec7 logged "not a git repo" for every key, every ten minutes).
func TestIssuePRsInTheReposATrackNames(t *testing.T) {
	c := issueCard("AS-1, AS-2, https://github.com/acme/web/pull/7")
	repos := trackRepos(c, []string{"acme/api#3", "acme/web#9"})
	if !slices.Equal(repos, []string{"acme/web", "acme/api"}) {
		t.Fatalf("repos %v", repos)
	}
	lists := map[string]string{
		"acme/web": `[{"state":"MERGED","title":"AS-1 fix"}]`,
		"acme/api": `[{"state":"OPEN","headRefName":"as-2-bump"}]`,
	}
	calls := 0
	orig := listRepoPRs
	t.Cleanup(func() { listRepoPRs = orig; repoPRsCache = map[string]repoPRs{} })
	repoPRsCache = map[string]repoPRs{}
	listRepoPRs = func(_, repo string) ([]byte, error) { calls++; return []byte(lists[repo]), nil }
	dir := t.TempDir() // no git repo
	one, err := ghIssuePRs(dir, repos, "AS-1")
	if err != nil || one != (prSignal{Merged: true}) {
		t.Errorf("AS-1: %+v %v", one, err)
	}
	two, err := ghIssuePRs(dir, repos, "AS-2")
	if err != nil || two != (prSignal{Open: true}) {
		t.Errorf("AS-2: %+v %v", two, err)
	}
	if calls != 2 {
		t.Errorf("gh calls %d, want one per repo", calls)
	}
	if _, err := ghIssuePRs(dir, nil, "AS-1"); err == nil {
		t.Error("no repo and no links: want the error")
	}
}
