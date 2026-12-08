package tracks

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/emilthaudal/prism/internal/store"
)

// Answers that change control. An answer that means park, stop, close or don't open a PR parks
// the track and stops its session in code instead of reaching the agent as words (D951). An option
// says so with a marker ("[park] Park the track"); Emil's own words are read by Haiku.

const (
	readWords  = "words"
	readUnsure = "unsure"
)

var (
	// answerReadWait bounds one reading of Emil's words; past it the answer goes as words.
	answerReadWait = 15 * time.Second
	// answerReader is Haiku's reading of Emil's words as the answer to question; tests replace it.
	answerReader = haikuReadAnswer
)

const readPrompt = `You read Emil's answer to a question a coding agent asked him about its track (a unit of work: a branch, a PR). Decide whether the answer tells the track to stop working, in one of these ways:

- park: put the track aside or on hold, pause it, come back later
- stop: stop working on it now
- close: the track is done or dropped, close it
- no-pr: do not open the pull request (or do not open it yet)

Answer words when the answer is anything else: a pick, an instruction to go on, a question back, or a change to make. Answer unsure when you cannot tell.

Reply with exactly one word: park, stop, close, no-pr, words or unsure.`

// haikuReadAnswer asks Haiku how to read one answer, with no tools, settings, hooks or saved
// session, as the desk's sorter does.
func haikuReadAnswer(ctx context.Context, question, answer string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, answerReadWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, "claude", "-p", "--model", "haiku", "--tools", "", "--strict-mcp-config",
		"--setting-sources", "", "--settings", `{"disableAllHooks":true}`, "--no-session-persistence",
		"--output-format", "text", "--system-prompt", readPrompt, "--", "Question: "+question+"\nEmil's answer: "+answer)
	cmd.Dir = os.TempDir()
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return slices.Contains(headlessEnvDrop, k)
	})
	out, err := cmd.Output()
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	return strings.ToLower(strings.Trim(strings.TrimSpace(lines[len(lines)-1]), ".")), err
}

func isControl(read string) bool { return slices.Contains(store.ControlKinds, read) }

// answerReading is how an answer to q is read: a marked option's control kind, or for Emil's own
// words on a track, the reader's verdict, unsure when it fails or says anything else. "" when
// nothing was read.
func answerReading(q store.Question, option int, words, by string) string {
	if option > 0 {
		return store.OptionControl(q.Options[option-1].Label)
	}
	if by != "emil" || q.Track == "" || strings.TrimSpace(words) == "" {
		return ""
	}
	read, err := answerReader(context.Background(), cleanText(q.Question), cleanText(words))
	if err != nil || !isControl(read) && read != readWords {
		return readUnsure
	}
	return read
}

// parkForAnswer parks track, as tracks mode NAME parked does, and stops its session, for Emil's
// answer to question id read as kind. It says what it did.
func parkForAnswer(track string, id int64, kind string) (string, error) {
	if err := setModeChecked(track, "parked", ""); err != nil {
		return "", fmt.Errorf("could not park %s: %w", track, err)
	}
	stopped, err := stopTrackSession(track, fmt.Sprintf("parked by Emil (%s read as %s)", decisionLabel(id), kind))
	switch {
	case err != nil:
		return track + " parked, but its session could not be stopped: " + err.Error(), nil
	case stopped:
		return track + " parked and its session stopped", nil
	}
	return track + " parked", nil
}

// stopTrackSession stops the session the desk runs for track and drops the rows from the desk it
// has not taken in, which would otherwise reach it once Emil unparks. A session Emil runs himself is his to stop.
func stopTrackSession(track, why string) (bool, error) {
	s, ok := bgSession(track)
	if !ok || s.Host == "stopped" || s.Owner != "desk" {
		return false, nil
	}
	if _, err := withBareStoreErr(func(st *store.Store) (int, error) { return st.DropPending(s.ID, "park") }); err != nil {
		return false, err
	}
	if isStream(s.ID) {
		if streams == nil {
			return true, serveCall("/v1/sessions/"+s.ID+"/stop", map[string]string{}, nil)
		}
		streams.closeProc(s.ID)
		return true, withBareStore(func(st *store.Store) error { _, err := st.InterruptSession(s.ID, why); return err })
	}
	ctx, cancel := context.WithTimeout(context.Background(), stopWait)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "claude", "stop", shortID(s.ID)).CombinedOutput(); err != nil {
		return false, fmt.Errorf("claude stop %s: %s", shortID(s.ID), oneLine(string(out)+" "+err.Error()))
	}
	return true, nil
}

func withBareStoreErr[T any](fn func(*store.Store) (T, error)) (v T, err error) {
	err = withBareStore(func(st *store.Store) (err error) { v, err = fn(st); return err })
	return v, err
}

// parkedRefusal is why nothing may be sent to track, "" when it is not parked. It names the
// answer that parked it, when one did.
func parkedRefusal(track string) string {
	if !storeOn() {
		return ""
	}
	v, err := getView(track)
	if err != nil || v.Track.Mode != "parked" {
		return ""
	}
	why := track + " is parked"
	var q store.Question
	var ok bool
	if withBareStore(func(st *store.Store) (err error) { q, ok, err = st.ParkingAnswer(v.Track.ID); return err }) == nil && ok {
		why += fmt.Sprintf(": Emil's answer to %s read as %s (%s)", decisionLabel(q.ID), q.Control, quoteAsk(oneLine(q.Answer())))
	}
	return why + ". Only Emil unparks it"
}

// parkedSessionRefusal is parkedRefusal for the track of session id.
func parkedSessionRefusal(id string) string {
	if !storeOn() {
		return ""
	}
	track, err := withBareStoreErr(func(st *store.Store) (string, error) { return st.ParkedSession(id) })
	if err != nil || track == "" {
		return ""
	}
	return parkedRefusal(track)
}

// errParkedFor turns the store's refusal of a send to a parked track into one that names the park.
func errParkedFor(track string, err error) error {
	if errors.Is(err, store.ErrParked) {
		if why := parkedRefusal(track); why != "" {
			return errors.New(why)
		}
	}
	return err
}
