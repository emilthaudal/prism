package tracks

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/emilthaudal/prism/internal/deskui"
	"github.com/emilthaudal/prism/internal/store"
)

const (
	intakeSlots = 3
	intakeLabel = "agent-ready"
	intakeJQL   = `project in ("AS", "IM", "LAI") AND labels = agent-ready AND status = "To Do" AND assignee is EMPTY ORDER BY priority DESC, created ASC`
)

// intakeIssue is a Jira ticket the factory may pick up. Description is plain text.
type intakeIssue struct {
	Key, Summary, Description string
	Blocked                   bool // an "is blocked by" link to an issue that is not done
}

// intakeJira is the part of Jira that intake uses. jiraClient is the live one.
type intakeJira interface {
	Search(jql string) ([]intakeIssue, error)
	Assign(key string) error // to the account the client acts as
	Move(key, target string) (bool, error)
	Comment(key, text string) error
	Unlabel(key, label string) error
}

type intakeDeps struct {
	jira        intakeJira
	now         time.Time
	usage       *deskui.Usage
	factoryOpen int
	link        func(key string) string
	start       func(name, goal string) error
	// force skips the hours and pace checks (a test run by hand); the slot cap still holds.
	force   bool
	logPick func(name, asked, did string) error
}

// intakeGate is why intake picks nothing now, or "" when it may: weekdays 08:00-17:00 local, fewer
// than intakeSlots factory tracks open, and the factory under its pace.
func intakeGate(now time.Time, factoryOpen int, u *deskui.Usage) string {
	switch wd := now.Weekday(); {
	case wd == time.Saturday || wd == time.Sunday:
		return "weekend"
	case now.Hour() < 8 || now.Hour() >= 17:
		return "outside hours (08:00-17:00)"
	case factoryOpen >= intakeSlots:
		return fmt.Sprintf("no free slot (%d of %d factory tracks open)", factoryOpen, intakeSlots)
	case !factoryUnderPace(u, now, factoryReserve):
		return "over pace (usage too high or unknown)"
	}
	return ""
}

// intakeMissing is what makes a ticket not agent-ready: no description, or no acceptance criteria in it.
func intakeMissing(is intakeIssue) []string {
	switch d := strings.TrimSpace(is.Description); {
	case d == "":
		return []string{"a description", "acceptance criteria"}
	case !strings.Contains(strings.ToLower(d), "acceptance"):
		return []string{"acceptance criteria"}
	}
	return nil
}

func sevenDay(u *deskui.Usage) string {
	if u == nil || u.SevenDay == nil {
		return "unknown"
	}
	return fmt.Sprintf("%.0f%%", u.SevenDay.UsedPercentage)
}

// runIntake picks at most one agent-ready ticket, claims it and starts a factory track on it. With
// dry it only says what it would do.
func runIntake(dry bool, d intakeDeps, out io.Writer) error {
	why := intakeGate(d.now, d.factoryOpen, d.usage)
	if d.force && d.factoryOpen < intakeSlots {
		why = ""
	}
	if why != "" {
		fmt.Fprintln(out, "intake: nothing picked:", why)
		return nil
	}
	issues, err := d.jira.Search(intakeJQL)
	if err != nil {
		return fmt.Errorf("searching Jira: %w", err)
	}
	for _, is := range issues {
		if is.Blocked {
			continue
		}
		if missing := intakeMissing(is); missing != nil {
			text := strings.Join(missing, " and ")
			fmt.Fprintf(out, "intake: %s is not agent-ready, missing %s\n", is.Key, text)
			if dry {
				return nil
			}
			if err := d.jira.Comment(is.Key, "The factory did not pick this up: it is missing "+text+". Add it and set the agent-ready label again."); err != nil {
				return err
			}
			return d.jira.Unlabel(is.Key, intakeLabel)
		}
		name := strings.ToLower(is.Key)
		if dry {
			fmt.Fprintf(out, "intake: would pick %s (%s) as track %s\n", is.Key, is.Summary, name)
			return nil
		}
		if err := d.jira.Assign(is.Key); err != nil {
			return err
		}
		if _, err := d.jira.Move(is.Key, statusInProgress); err != nil {
			return err
		}
		if err := d.jira.Comment(is.Key, "The factory picked this up as track "+name+"."); err != nil {
			return err
		}
		goal := is.Key + ": " + is.Summary
		if l := d.link(is.Key); l != "" {
			goal += " (" + l + ")"
		}
		if err := d.start(name, goal); err != nil {
			return fmt.Errorf("claimed %s but could not start %s: %w", is.Key, name, err)
		}
		fmt.Fprintf(out, "intake: picked %s as track %s\n", is.Key, name)
		return d.logPick(name, goal, "picked up "+is.Key+" from Jira; 7-day usage "+sevenDay(d.usage))
	}
	fmt.Fprintln(out, "intake: nothing picked: no ready ticket")
	return nil
}

func intakeCmd(args []string, out io.Writer) error {
	fl := flag.NewFlagSet("intake", flag.ContinueOnError)
	dry := fl.Bool("dry-run", false, "print what would be picked and change nothing")
	force := fl.Bool("force", false, "skip the hours and pace checks; the slot cap still holds")
	if err := fl.Parse(args); err != nil {
		return err
	}
	jc, _ := trackerFor("AS-1").(*jiraClient)
	if jc == nil {
		return fmt.Errorf("intake: no Jira credentials (TRACKS_ISSUE_URLS, TRACKS_JIRA_EMAIL, TRACKS_JIRA_API_TOKEN)")
	}
	cards, err := openCards()
	if err != nil {
		return err
	}
	open := 0
	for _, c := range cards {
		if c.mode() == store.CanonMode("factory") {
			open++
		}
	}
	return runIntake(*dry, intakeDeps{
		jira: jc, force: *force, now: time.Now(), usage: readUsage(), factoryOpen: open,
		link: func(key string) string { return issueBase(key) + key },
		// A factory track runs as a desk background session, so its check wakes it like any desk
		// session's; a Rex session started from here was never the track's, and its wakes became asks.
		start: func(name, goal string) error {
			var parent string
			if err := withBareStore(func(st *store.Store) (err error) { parent, err = st.DeskClaude(); return err }); err != nil {
				return err
			}
			if !claudeSessionID.MatchString(parent) {
				return errors.New("no desk session to start it under: is prism server running?")
			}
			dir, err := defaultDir()
			if err != nil {
				return err
			}
			return deskStartAs(parent, goal, dir, "sonnet", name, store.CanonMode("factory"), nil, io.Discard)
		},
		logPick: func(name, asked, did string) error {
			return withStore(func(st *store.Store) error { _, err := st.LogDesk(name, "noted", asked, did); return err })
		},
	}, out)
}

func (j *jiraClient) Search(jql string) ([]intakeIssue, error) {
	var r struct {
		Issues []struct {
			Key    string
			Fields struct {
				Summary     string
				Description adfNode
				Issuelinks  []struct {
					Type        struct{ Inward string }
					InwardIssue *struct {
						Fields struct {
							Status struct{ StatusCategory struct{ Key string } }
						}
					}
				}
			}
		}
	}
	body := map[string]any{"jql": jql, "maxResults": 20, "fields": []string{"summary", "description", "issuelinks"}}
	if err := j.do("POST", "/rest/api/3/search/jql", body, &r); err != nil {
		return nil, err
	}
	var out []intakeIssue
	for _, i := range r.Issues {
		is := intakeIssue{Key: i.Key, Summary: i.Fields.Summary, Description: i.Fields.Description.text()}
		for _, l := range i.Fields.Issuelinks {
			if l.Type.Inward == "is blocked by" && l.InwardIssue != nil && l.InwardIssue.Fields.Status.StatusCategory.Key != "done" {
				is.Blocked = true
			}
		}
		out = append(out, is)
	}
	return out, nil
}

// adfNode is an Atlassian Document Format node; a null description decodes to the zero node.
type adfNode struct {
	Text    string
	Content []adfNode
}

func (n adfNode) text() string {
	var b strings.Builder
	b.WriteString(n.Text)
	for _, c := range n.Content {
		b.WriteString(c.text())
		b.WriteString("\n")
	}
	return b.String()
}

func (j *jiraClient) Assign(key string) error {
	var me struct {
		AccountID string `json:"accountId"`
	}
	if err := j.do("GET", "/rest/api/3/myself", nil, &me); err != nil {
		return err
	}
	return j.do("PUT", "/rest/api/3/issue/"+url.PathEscape(key)+"/assignee", map[string]string{"accountId": me.AccountID}, nil)
}

func (j *jiraClient) Comment(key, text string) error {
	doc := map[string]any{"type": "doc", "version": 1, "content": []any{
		map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": text}}}}}
	return j.do("POST", "/rest/api/3/issue/"+url.PathEscape(key)+"/comment", map[string]any{"body": doc}, nil)
}

func (j *jiraClient) Unlabel(key, label string) error {
	update := map[string]any{"update": map[string]any{"labels": []any{map[string]string{"remove": label}}}}
	return j.do("PUT", "/rest/api/3/issue/"+url.PathEscape(key), update, nil)
}
