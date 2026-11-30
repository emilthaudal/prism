package tracks

import (
	"strings"
	"testing"
)

// Cards written while lead mode existed carry role: and parent: lines. They are ordinary
// tracks now: the keys are kept and ignored, in every reader.
func TestCardsWithOldLeadAndThreadFieldsStillLoad(t *testing.T) {
	setup(t)
	metaCard(t, "boss", "focus", "rex_session: "+bossSess, "role: lead")
	metaCard(t, "kid", "focus", "rex_session: "+ansSess, "parent: boss", "verify: make test")
	importNow(t)
	ranOnTheStore(t)

	ls := lsTracks(t)
	for _, name := range []string{"boss", "kid"} {
		if tr, ok := ls[name]; !ok || tr.Error != nil {
			t.Errorf("ls --json %s: %+v", name, tr)
		}
	}

	m := newPane()
	var rows []string
	for _, c := range m.cards {
		rows = append(rows, c.Name)
	}
	if got := strings.Join(rows, " "); !strings.Contains(got, "boss") || !strings.Contains(got, "kid") {
		t.Errorf("the pane lists %q, want boss and kid as plain rows", got)
	}

	if out, code := cardIn("where: carried on\n", "card", "kid"); code != 0 {
		t.Errorf("card write on an old thread: %d %s", code, out)
	}
	if out, code := do("rename", "boss", "chief"); code != 0 {
		t.Errorf("rename of an old lead: %d %s", code, out)
	}
	if out, code := do("close", "--yes", "kid"); code != 0 {
		t.Errorf("close of an old thread: %d %s", code, out)
	}
}
