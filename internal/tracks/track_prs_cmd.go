package tracks

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

const prsUsage = "usage: tracks prs NAME [--json] | prs NAME add OWNER/REPO#N"

type trackPRJSON struct {
	Track        string `json:"track"`
	PR           string `json:"pr"`
	State        string `json:"state"`
	MergeSHA     string `json:"merge_sha"`
	DeployState  string `json:"deploy_state"`
	DeployDetail string `json:"deploy_detail"`
	UpdatedAt    string `json:"updated_at"`
	Done         bool   `json:"done"`
}

func trackPRsDoc(list []store.TrackPR) []trackPRJSON {
	doc := []trackPRJSON{}
	for _, p := range list {
		doc = append(doc, trackPRJSON{p.Track, p.PR, p.State, p.MergeSHA, p.DeployState, p.DeployDetail, p.UpdatedAt.UTC().Format(time.RFC3339), !p.DoneAt.IsZero()})
	}
	return doc
}

// prsCmd lists the PRs a track's sessions opened and tracks check follows, or adds one by hand.
func prsCmd(args []string, out io.Writer) error {
	if !storeOn() {
		return errors.New("tracks prs " + needsStore)
	}
	if len(args) == 0 || !validName.MatchString(args[0]) {
		return errors.New(prsUsage)
	}
	name, rest := args[0], args[1:]
	switch {
	case len(rest) == 0 || len(rest) == 1 && rest[0] == "--json":
		var list []store.TrackPR
		if err := withBareStore(func(st *store.Store) (err error) { list, err = st.TrackPRs(name); return err }); err != nil {
			return fmt.Errorf("refused: %w", err)
		}
		if len(rest) == 1 {
			b, err := json.MarshalIndent(map[string]any{"prs": trackPRsDoc(list)}, "", "  ")
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(out, "%s\n", b)
			return err
		}
		if len(list) == 0 {
			fmt.Fprintln(out, "no PRs")
		}
		for _, p := range list {
			line := p.PR + "  " + p.State
			if p.DeployState != "" {
				line += "  deploy: " + p.DeployState
				if p.DeployDetail != "" {
					line += ": " + p.DeployDetail
				}
			}
			if !p.DoneAt.IsZero() {
				line += "  (done)"
			}
			fmt.Fprintln(out, line)
		}
		return nil
	case len(rest) == 2 && rest[0] == "add":
		if err := withStore(func(st *store.Store) error { return st.AddTrackPR(name, rest[1], "") }); err != nil {
			return fmt.Errorf("refused: %w", err)
		}
		fmt.Fprintf(out, "%s follows %s\n", name, rest[1])
		return nil
	}
	return errors.New(prsUsage)
}
