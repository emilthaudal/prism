package tracks

import (
	"testing"

	"github.com/emilthaudal/prism/internal/store"
)

func question(t *testing.T, id int64) (q store.Question) {
	t.Helper()
	if err := withBareStore(func(st *store.Store) (err error) { q, err = st.GetQuestion(id); return err }); err != nil {
		t.Fatal(err)
	}
	return q
}

func openQuestions(t *testing.T) (qs []store.Question) {
	t.Helper()
	if err := withBareStore(func(st *store.Store) (err error) { qs, err = st.OpenQuestions(); return err }); err != nil {
		t.Fatal(err)
	}
	return qs
}
