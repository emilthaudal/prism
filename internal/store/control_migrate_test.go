package store

import (
	"path/filepath"
	"testing"
)

func TestAVersion17DatabaseGainsTheAnswerReadingAndKeepsItsAnswers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tracks.db")
	s := openAt(t, path, testClock())
	mustTrack(t, s, "a")
	q, err := s.AddQuestion(QuestionSpec{Track: "a", From: "desk", Question: "Go on?", Options: []QOption{{Label: "yes"}}, Recommended: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Decide(q.ID, 0, "park it", "emil"); err != nil {
		t.Fatal(err)
	}
	for _, x := range []string{`ALTER TABLE questions DROP COLUMN control`, `PRAGMA user_version = 17`} {
		if _, err := s.db.Exec(x); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	s = openAt(t, path, testClock())
	eq(t, "user_version", userVersion(t, s), schemaVersion)
	got, err := s.GetQuestion(q.ID)
	if err != nil || got.AnswerText != "park it" || got.Control != "" {
		t.Fatalf("the answer after the upgrade: %+v, %v", got, err)
	}
}
