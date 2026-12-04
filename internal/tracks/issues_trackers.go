package tracks

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	linearEndpoint = "https://api.linear.app/graphql"
	trackerTimeout = 15 * time.Second
)

// trackerFor is the client for key's tracker, read from TRACKS_ISSUE_URLS and these settings,
// or nil when the tracker has no credentials:
//
//	TRACKS_LINEAR_API_KEY                        a Linear personal API key
//	TRACKS_JIRA_EMAIL and TRACKS_JIRA_API_TOKEN  an Atlassian account and its API token
func trackerFor(key string) issueTracker {
	u, err := url.Parse(issueBase(key))
	if err != nil {
		return nil
	}
	switch host := u.Hostname(); {
	case host == "linear.app":
		if k := os.Getenv("TRACKS_LINEAR_API_KEY"); k != "" {
			return &linearClient{endpoint: linearEndpoint, key: k}
		}
	case strings.HasSuffix(host, ".atlassian.net"):
		email, token := os.Getenv("TRACKS_JIRA_EMAIL"), os.Getenv("TRACKS_JIRA_API_TOKEN")
		if email != "" && token != "" {
			return &jiraClient{site: "https://" + host, email: email, token: token}
		}
	}
	return nil
}

var trackerHTTP = &http.Client{Timeout: trackerTimeout}

func doJSON(req *http.Request, body any, into any) error {
	req.Header.Set("Content-Type", "application/json")
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		req.Body = io.NopCloser(bytes.NewReader(b))
	}
	resp, err := trackerHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(b)))
	}
	if into == nil || len(bytes.TrimSpace(b)) == 0 {
		return nil
	}
	return json.Unmarshal(b, into)
}

type linearClient struct{ endpoint, key string }

type linearState struct{ ID, Name, Type string }

func (l *linearClient) gql(query string, vars map[string]any, into any) error {
	req, err := http.NewRequest("POST", l.endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", l.key)
	var resp struct {
		Data   json.RawMessage
		Errors []struct{ Message string }
	}
	if err := doJSON(req, map[string]any{"query": query, "variables": vars}, &resp); err != nil {
		return err
	}
	if len(resp.Errors) > 0 {
		return fmt.Errorf("linear: %s", resp.Errors[0].Message)
	}
	return json.Unmarshal(resp.Data, into)
}

const linearIssueQuery = `query($id:String!){issue(id:$id){id state{name type} team{states{nodes{id name type}}}}}`

type linearIssue struct {
	Issue struct {
		ID    string
		State linearState
		Team  struct{ States struct{ Nodes []linearState } }
	}
}

func (l *linearClient) Status(key string) (issueStatus, error) {
	var r linearIssue
	if err := l.gql(linearIssueQuery, map[string]any{"id": key}, &r); err != nil {
		return issueStatus{}, err
	}
	return issueStatus{r.Issue.State.Name, linearCategory(r.Issue.State.Type)}, nil
}

func linearCategory(t string) string {
	switch t {
	case "started":
		return "started"
	case "completed", "canceled":
		return "done"
	}
	return "todo"
}

func (l *linearClient) Move(key, target string) (bool, error) {
	var r linearIssue
	if err := l.gql(linearIssueQuery, map[string]any{"id": key}, &r); err != nil {
		return false, err
	}
	for _, s := range r.Issue.Team.States.Nodes {
		if strings.EqualFold(s.Name, target) {
			var u struct{ IssueUpdate struct{ Success bool } }
			err := l.gql(`mutation($id:String!,$s:String!){issueUpdate(id:$id,input:{stateId:$s}){success}}`, map[string]any{"id": r.Issue.ID, "s": s.ID}, &u)
			if err == nil && !u.IssueUpdate.Success {
				err = fmt.Errorf("linear refused the update")
			}
			return err == nil, err
		}
	}
	return false, nil
}

type jiraClient struct{ site, email, token string }

func (j *jiraClient) do(method, path string, body, into any) error {
	req, err := http.NewRequest(method, j.site+path, nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(j.email, j.token)
	return doJSON(req, body, into)
}

func (j *jiraClient) Status(key string) (issueStatus, error) {
	var r struct {
		Fields struct {
			Status struct {
				Name           string
				StatusCategory struct{ Key string }
			}
		}
	}
	if err := j.do("GET", "/rest/api/3/issue/"+url.PathEscape(key)+"?fields=status", nil, &r); err != nil {
		return issueStatus{}, err
	}
	st := r.Fields.Status
	return issueStatus{st.Name, jiraCategory(st.StatusCategory.Key)}, nil
}

func jiraCategory(k string) string {
	switch k {
	case "indeterminate":
		return "started"
	case "done":
		return "done"
	}
	return "todo"
}

func (j *jiraClient) Move(key, target string) (bool, error) {
	path := "/rest/api/3/issue/" + url.PathEscape(key) + "/transitions"
	var r struct {
		Transitions []struct {
			ID string
			To struct{ Name string }
		}
	}
	if err := j.do("GET", path, nil, &r); err != nil {
		return false, err
	}
	for _, t := range r.Transitions {
		if strings.EqualFold(t.To.Name, target) {
			err := j.do("POST", path, map[string]any{"transition": map[string]string{"id": t.ID}}, nil)
			return err == nil, err
		}
	}
	return false, nil
}
