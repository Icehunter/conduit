package workflow

import (
	"encoding/json"
	"testing"
)

func TestJournalReplayConcurrentOccurrences(t *testing.T) {
	first, err := OpenJournal(t.TempDir(), "first")
	if err != nil {
		t.Fatal(err)
	}
	first.Record("same", 2, "last", json.RawMessage("42"))
	first.Record("same", 0, "first", json.RawMessage("21"))
	first.Final(nil, "")
	next, err := OpenJournal(t.TempDir(), "next")
	if err != nil {
		t.Fatal(err)
	}
	defer next.Final(nil, "")
	if err := next.LoadPrior(first.Path, "first"); err != nil {
		t.Fatal(err)
	}
	for occ, want := range []string{"21", "", "42"} {
		got, ok := next.Replay("same", occ)
		if ok != (want != "") || string(got) != want {
			t.Errorf("occurrence %d = %s (%t), want %s", occ, got, ok, want)
		}
	}
}
