package tracks

import (
	"strings"
	"testing"
)

// focusCards makes one focus track, a, and two factory tracks, b and c.
func focusCards(t *testing.T) {
	t.Helper()
	th, _ := setup(t)
	card(t, th, "a", "focus", "", "w", "")
	card(t, th, "b", "background", "", "w", "")
	card(t, th, "c", "background", "", "w", "")
}

func TestAThirdFocusTrackIsRefusedOnTheCLIAndNamesTheTwo(t *testing.T) {
	focusCards(t)
	out, code := do("mode", "c", "focus")
	if code == 0 || !strings.Contains(out, "focus is full with a") || loadCardMust(t, "c").mode() != "background" {
		t.Fatalf("third focus: %d %q, mode %q", code, out, loadCardMust(t, "c").mode())
	}
	if out, code := do("mode", "a", "focus"); code != 0 {
		t.Errorf("a track already in focus was refused: %d %q", code, out)
	}
	if out, code := do("mode", "c", "focus", "--swap", "c"); code == 0 || !strings.Contains(out, "not in focus") {
		t.Errorf("a swap with a track outside focus: %d %q", code, out)
	}
	if out, code := do("mode", "c", "focus", "--swap", "a"); code != 0 {
		t.Fatalf("swap: %d %q", code, out)
	}
	if got := [3]string{loadCardMust(t, "a").mode(), loadCardMust(t, "b").mode(), loadCardMust(t, "c").mode()}; got != [3]string{"background", "background", "focus"} {
		t.Errorf("after the swap a, b, c are %v", got)
	}
}

func TestStartInFocusIsRefusedWhenFocusIsFullAndMakesNothing(t *testing.T) {
	th, bin := startHome(t)
	asDeskInClaude(t, bin)
	// startHome's two focus tracks, boss and plain, fill focus.
	out, code := do("start", "work on d", "--dir", th, "--name", "d", "--mode", "focus")
	if code == 0 || !strings.Contains(out, "focus is full with boss and plain") {
		t.Fatalf("start in full focus: %d %q", code, out)
	}
	if storeNameTaken("d") {
		t.Error("the refused start made a track")
	}
}

func TestThePaneAsksWhichFocusTrackMovesToFactory(t *testing.T) {
	focusCards(t)
	m := newPane()
	selectTrack(t, m, "c")
	press(m, "f")
	if m.swap == nil || loadCardMust(t, "c").mode() != "background" {
		t.Fatalf("no swap question: %+v", m.swap)
	}
	if f := m.footer(); !strings.Contains(f, "Focus is full") || !strings.Contains(f, "a") {
		t.Errorf("footer %q", f)
	}
	press(m, "esc")
	if m.swap != nil || loadCardMust(t, "c").mode() != "background" || loadCardMust(t, "a").mode() != "focus" {
		t.Fatal("esc changed something")
	}
	press(m, "f")
	press(m, "1")
	if got := [3]string{loadCardMust(t, "a").mode(), loadCardMust(t, "b").mode(), loadCardMust(t, "c").mode()}; got != [3]string{"background", "background", "focus"} {
		t.Errorf("after picking a, a, b, c are %v", got)
	}
}

func TestServeAThirdFocusTrackAnswers409WithTheFocusTracks(t *testing.T) {
	_, c := liveHome(t)
	snap := c.snapshot()
	var focus []string
	var other string
	for _, tr := range snap.Tracks {
		if tr.Mode == "focus" {
			focus = append(focus, tr.Name)
		} else if other == "" {
			other = tr.ID
		}
	}
	if len(focus) < maxFocus || other == "" {
		t.Skipf("the fixture has %d focus tracks", len(focus))
	}
	code, v := c.post("/v1/tracks/"+other+"/mode", `{"mode":"focus"}`)
	if code != 409 || v["focus"] == nil {
		t.Fatalf("third focus: %d %v", code, v)
	}
	if code, _ := c.post("/v1/tracks/"+other+"/mode", `{"mode":"focus","swap":"`+focus[0]+`"}`); code != 200 {
		t.Errorf("swap: %d", code)
	}
}

func TestStartInFocusOpensAnInteractiveSessionInRex(t *testing.T) {
	th, bin := startHome(t)
	asDeskInClaude(t, bin)
	for _, n := range []string{"plain", "boss"} {
		if out, code := do("mode", n, "background"); code != 0 {
			t.Fatalf("mode: %d %q", code, out)
		}
	}
	var got []string
	was := openFocusPane
	openFocusPane = func(name, dir, model, prompt string) (string, error) {
		got = []string{name, dir, prompt}
		return "rex-1", nil
	}
	t.Cleanup(func() { openFocusPane = was })
	out, code := do("start", "work on d", "--dir", th, "--name", "d", "--mode", "focus")
	if code != 0 || !strings.Contains(out, "interactive session in Rex") {
		t.Fatalf("start in focus: %d %q", code, out)
	}
	if len(got) != 3 || got[0] != "d" || got[1] != th || got[2] != "/track d" {
		t.Fatalf("pane opened with %q", got)
	}
	if _, ok := bgSession("d"); ok {
		t.Error("a focus start also started a desk session")
	}
}
