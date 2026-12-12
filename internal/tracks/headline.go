package tracks

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/emilthaudal/prism/internal/store"
)

const headlineUsage = "usage: tracks headline NAME \"text\" (at most 60 characters: the work as a plain outcome) | headline NAME"

// headlineCmd sets a track's headline, the plain outcome the board shows under its name; the
// track's agent sets it whenever it sets milestones. With no text it prints the headline.
func headlineCmd(args []string, out io.Writer) error {
	if !storeOn() {
		return errors.New("tracks headline " + needsStore)
	}
	if len(args) < 1 || len(args) > 2 || !validName.MatchString(args[0]) || strings.HasPrefix(args[0], "-") {
		return errors.New(headlineUsage)
	}
	name := args[0]
	if len(args) == 1 {
		var h string
		if err := withBareStore(func(st *store.Store) error {
			m, err := st.AllHeadlines()
			if err != nil {
				return err
			}
			views, err := st.LiveTracks()
			if err != nil {
				return err
			}
			for _, v := range views {
				if strings.EqualFold(v.Track.Name, name) {
					h = m[v.Track.ID]
				}
			}
			return nil
		}); err != nil {
			return err
		}
		fmt.Fprintln(out, h)
		return nil
	}
	err := withStore(func(st *store.Store) error { return st.SetHeadline(name, args[1]) })
	switch {
	case errors.Is(err, store.ErrNoTrack):
		return fmt.Errorf("no card for %s: run tracks bind %s first", name, name)
	case errors.Is(err, store.ErrClosed):
		return fmt.Errorf("%s is closed", name)
	case err != nil:
		return fmt.Errorf("refused: %w", err)
	}
	fmt.Fprintf(out, "headline for %s: %s\n", name, strings.Join(strings.Fields(args[1]), " "))
	return nil
}
