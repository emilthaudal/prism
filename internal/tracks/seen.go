package tracks

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/emilthaudal/prism/internal/store"
)

// seenUsage is how the desk says what it has read: the newest event id it saw, which tracks
// decisions --json and the server's Events: lines carry as seq.
const seenUsage = "--seen SEQ, the seq of the newest tracks decisions --json or Events: line you read"

// staleRefusal is why a write the desk makes to track must not go, nil when it may: it named no
// --seen, or Emil said something on the track after that event, which the refusal quotes. Emil's
// own commands pass without it.
func staleRefusal(track string, fl map[string]string) error {
	if emilsHand() {
		return nil
	}
	v, ok := fl["--seen"]
	if !ok {
		return errors.New("refused: a write to a track from the desk names what it has read: " + seenUsage)
	}
	seq, err := strconv.ParseInt(v, 10, 64)
	if err != nil || seq < 0 {
		return fmt.Errorf("refused: --seen is an event id: %q", v)
	}
	if track == "" {
		return nil
	}
	said, err := withBareStoreErr(func(st *store.Store) ([]store.EmilSaid, error) { return st.EmilSince(track, seq) })
	if err != nil {
		return fmt.Errorf("refused: %s: %w", track, err)
	}
	if len(said) == 0 {
		return nil
	}
	quotes := make([]string, len(said))
	for i, s := range said {
		quotes[i] = s.What
	}
	return fmt.Errorf("refused: Emil said this on %s after seq %d, which you had not read: %s. Act on what he said; send again with --seen %d only if it still holds",
		track, seq, strings.Join(quotes, "; "), said[0].Seq)
}
