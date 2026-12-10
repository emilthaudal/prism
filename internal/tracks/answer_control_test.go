package tracks

import (
	"context"
	"errors"
	"strings"
	"testing"
)

const d951Answer = "lets park the track, this was meant of a side experiment as soon as we create a PR in a platform repo its a public thing."

// d951Home is D951's setting: a desk-started session on cleanup asks Emil where its API goes and
// stops. reader stands in for Haiku.
func d951Home(t *testing.T, reader func(string) string) (id, bin string) {
	t.Helper()
	id, bin = deskStarted(t)
	ask := "asks:\nPR #2's API needs a bounded context; none fits. 1) open a platform PR 2) put it in infrastructure Recommend: 1, it is the declared context\n"
	if out, code := cardIn("where: PR #2 is open\n"+ask, "card", "cleanup"); code != 0 {
		t.Fatalf("card: %d %s", code, out)
	}
	bgHook(t, map[string]any{"hook_event_name": "Stop", "session_id": id, "last_assistant_message": "Asked about the bounded context."})
	old := answerReader
	t.Cleanup(func() { answerReader = old })
	answerReader = func(_ context.Context, _, answer string) (string, error) { return reader(answer), nil }
	return id, bin
}

// asEmil runs what follows as Emil, outside any Claude session and the desk.
func asEmil(t *testing.T) {
	t.Helper()
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("REX_SESSION", "")
	t.Setenv(deskTokenEnv, "")
}

// D951: Emil answered "lets park the track" in his own words; the track was never parked and the
// desk's note four minutes later overrode him. Now the answer parks it in code.
func TestD951EmilsWordsThatMeanParkParkTheTrackAndStopItsSession(t *testing.T) {
	id, bin := d951Home(t, func(a string) string {
		if strings.Contains(a, "park") {
			return "park"
		}
		return "words"
	})
	asEmil(t)
	out, code := do("decide", "D1", "--text", d951Answer)
	if code != 0 || !strings.Contains(out, "read as park: cleanup parked and its session stopped") {
		t.Fatalf("decide: %d %q", code, out)
	}
	if v, _ := getView("cleanup"); v.Track.Mode != "parked" {
		t.Errorf("mode %q, not parked", v.Track.Mode)
	}
	eventually(t, "the session to stop", func() bool { return !streamRuns(id) })
	if delivered(t, bin) != "" || len(notes(t, id)) != 0 {
		t.Errorf("the answer went to the agent as words: %+v", notes(t, id))
	}
	q := questionNow(t, 1)
	if q.Control != "park" || q.Open() || q.DeliveredAt.IsZero() {
		t.Errorf("answer not recorded as read park: %+v", q)
	}
	if a := apiQuestionOf(q, nil); a.Answer["read_as"] != "park" {
		t.Errorf("the API does not show the reading: %+v", a.Answer)
	}

	// The desk's note that followed D951 is refused, naming the park.
	asDeskInClaude(t, bin)
	out, code = seenDo("send", "cleanup", "Desk: go on with PR #2")
	if code == 0 || !strings.Contains(out, "refused: cleanup is parked: Emil's answer to D1 read as park") {
		t.Errorf("send to a parked track: %d %q", code, out)
	}
	if len(notes(t, id)) != 0 {
		t.Errorf("a note reached the parked track: %+v", notes(t, id))
	}
	// So is the desk's answer, and a check's wake.
	if out, code := seenDo("desk", "answer", "cleanup", "1", "yes"); code == 0 || !strings.Contains(out, "cleanup is parked") {
		t.Errorf("desk answer to a parked track: %d %q", code, out)
	}
	if got := wakeCheck("cleanup", id, "[check] CI is green", &strings.Builder{}); got != "could not wake its session" {
		t.Errorf("a check woke a parked track: %q", got)
	}
}

// Only Emil unparks, himself or through the desk: a track's agent is refused, the desk and Emil go through.
func TestOnlyEmilUnparksATrack(t *testing.T) {
	_, bin := d951Home(t, func(string) string { return "park" })
	park := func() {
		t.Helper()
		asEmil(t)
		if out, code := do("mode", "cleanup", "parked"); code != 0 {
			t.Fatalf("park: %d %q", code, out)
		}
	}
	asEmil(t)
	if out, code := do("decide", "D1", "--text", "park it"); code != 0 {
		t.Fatalf("decide: %d %q", code, out)
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "track-agent")
	t.Setenv("REX_SESSION", "track-pane")
	if out, code := do("mode", "cleanup", "background"); code == 0 || !strings.Contains(out, "refused: cleanup is parked") {
		t.Errorf("a track's agent unparked: %d %q", code, out)
	}
	asDeskInClaude(t, bin)
	if out, code := do("mode", "cleanup", "background"); code != 0 {
		t.Errorf("the desk could not unpark: %d %q", code, out)
	}
	park()
	if out, code := do("mode", "cleanup", "background"); code != 0 {
		t.Errorf("Emil could not unpark: %d %q", code, out)
	}
}

// An option the ask marks as a control action parks the track without asking Haiku.
func TestAMarkedOptionParksTheTrack(t *testing.T) {
	id, _ := d951Home(t, func(string) string { t.Error("the reader was asked about an option"); return "words" })
	if out, code := do("decision", "add", "cleanup", "--question", "Go on?", "--option", "[park] Park the track|a side experiment",
		"--option", "Go on|", "--recommend", "2", "--force"); code != 0 {
		t.Fatalf("decision add: %d %q", code, out)
	}
	asEmil(t)
	if out, code := do("decide", "D2", "1"); code != 0 || !strings.Contains(out, "read as park") {
		t.Fatalf("decide: %d %q", code, out)
	}
	if v, _ := getView("cleanup"); v.Track.Mode != "parked" {
		t.Errorf("mode %q", v.Track.Mode)
	}
	eventually(t, "the session to stop", func() bool { return !streamRuns(id) })
}

// Words the reader can't place, or a reader that fails, go to the agent as today, and the
// reading is still shown.
func TestAnUnsureReadingDeliversTheWords(t *testing.T) {
	for name, reader := range map[string]func(context.Context, string, string) (string, error){
		"unsure": func(context.Context, string, string) (string, error) { return "maybe", nil },
		"failed": func(context.Context, string, string) (string, error) { return "", errors.New("no claude") },
	} {
		t.Run(name, func(t *testing.T) {
			id, bin := d951Home(t, nil)
			answerReader = reader
			asEmil(t)
			if out, code := do("decide", "D1", "--text", "use the infrastructure context"); code != 0 {
				t.Fatalf("decide: %d %q", code, out)
			}
			if v, _ := getView("cleanup"); v.Track.Mode == "parked" {
				t.Error("parked on an unsure reading")
			}
			if n := delivered(t, bin); !strings.Contains(n, "use the infrastructure context") || len(notes(t, id)) != 1 {
				t.Errorf("not delivered: %q", n)
			}
			if q := questionNow(t, 1); q.Control != "unsure" || apiQuestionOf(q, nil).Answer["read_as"] != "unsure" {
				t.Errorf("reading %q", q.Control)
			}
		})
	}
}
