package tracks

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"
)

// The board's data: a track's headline, its PRs with title and stage time, reached times on its
// milestones, and the events log behind GET /v1/activity?since=TIME.
func TestTheSnapshotAndEventsCarryWhatTheBoardNeeds(t *testing.T) {
	t.Setenv(freshEnv, "off")
	id, _ := deskStarted(t)
	_, c := serveHub(t, newLiveSource(nil))
	before := time.Now().UTC().Add(-time.Minute)

	if out, code := do("headline", "cleanup", "Find and fix the slowest prod operations"); code != 0 {
		t.Fatalf("headline: %s", out)
	}
	if out, code := do("headline", "cleanup", strings.Repeat("x", 61)); code == 0 || !strings.Contains(out, "at most 60") {
		t.Errorf("a 61 character headline: %d %s", code, out)
	}
	if out, code := do("milestones", "cleanup", "set", "found", "fixed"); code != 0 {
		t.Fatal(out)
	}
	if out, code := do("milestones", "cleanup", "tick", "1"); code != 0 {
		t.Fatal(out)
	}
	prCreateHook(t, id, "gh pr create", "https://github.com/acme/api/pull/4\n")
	gh := &prGH{state: "open", title: "Index the slow query"}
	checks(t, false, gh.eval)
	gh.state = "approved"
	checks(t, false, gh.eval)

	_, b := c.req("GET", "/v1/snapshot", serveToken, "")
	var snap struct {
		Tracks []struct {
			Name       string `json:"name"`
			Headline   string `json:"headline"`
			Milestones []struct {
				Title     string `json:"title"`
				ReachedAt string `json:"reached_at"`
			} `json:"milestones"`
			PRs []struct {
				PR, Title, State string
				DeployState      string `json:"deploy_state"`
				Since            string
				Done             bool
			} `json:"prs"`
		} `json:"tracks"`
	}
	if err := json.Unmarshal(b, &snap); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, tr := range snap.Tracks {
		if tr.Name != "cleanup" {
			continue
		}
		found = true
		if tr.Headline != "Find and fix the slowest prod operations" {
			t.Errorf("headline %q", tr.Headline)
		}
		if len(tr.Milestones) != 2 || tr.Milestones[0].ReachedAt == "" || tr.Milestones[1].ReachedAt != "" {
			t.Errorf("milestones %+v", tr.Milestones)
		}
		if len(tr.PRs) != 1 || tr.PRs[0].PR != "acme/api#4" || tr.PRs[0].Title != "Index the slow query" || tr.PRs[0].State != "approved" || tr.PRs[0].Done {
			t.Fatalf("prs %+v", tr.PRs)
		}
		if at, err := time.Parse(time.RFC3339, tr.PRs[0].Since); err != nil || at.Before(before) {
			t.Errorf("since %q: %v", tr.PRs[0].Since, err)
		}
	}
	if !found {
		t.Fatal("track cleanup not in the snapshot")
	}

	code, b := c.req("GET", "/v1/activity?since="+url.QueryEscape(before.Format(time.RFC3339)), serveToken, "")
	if code != 200 {
		t.Fatalf("events: %d %s", code, b)
	}
	var ev struct {
		Events []struct{ At, Track, Kind, Text string } `json:"events"`
	}
	if err := json.Unmarshal(b, &ev); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range ev.Events {
		if e.Track != "cleanup" || e.At == "" {
			t.Errorf("event %+v", e)
		}
		got = append(got, e.Kind+": "+e.Text)
	}
	want := []string{"milestones: milestones set", "milestones: reached: found", "pr: acme/api#4 open", "pr: acme/api#4 approved"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("events %q, want %q", got, want)
	}
	if code, _ := c.req("GET", "/v1/activity?since="+url.QueryEscape(time.Now().UTC().Add(time.Hour).Format(time.RFC3339)), serveToken, ""); code != 200 {
		t.Errorf("events in the future: %d", code)
	}
}
