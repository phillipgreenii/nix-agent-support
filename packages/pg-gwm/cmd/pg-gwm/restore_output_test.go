package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/phillipgreenii/pg-gwm/internal/manager"
)

func TestRecordShowsRestoredAndUnrestoredSavedWork(t *testing.T) {
	two, zero := 2, 0
	rec := manager.Record{
		WorktreePath: "/w",
		Restored:     &manager.Restored{Branch: "pg-gwm/dirty-reaped-A", Removed: []string{"pg-gwm/dirty-reaped-A"}},
		PreservedUnrestored: []manager.PreservedContext{{
			Branch: "pg-gwm/dirty-reaped-B", Name: "potato", At: "2026-11-14T10:00:00Z", Commits: 1,
			Ahead: &two, Behind: &zero, Files: []string{"a.txt", "b.txt"},
		}},
	}
	var b bytes.Buffer
	writeRecordText(&b, rec)
	for _, want := range []string{"restored: saved work from pg-gwm/dirty-reaped-A", "pg-gwm/dirty-reaped-B", "potato", "2 ahead and 0 behind", "a.txt, b.txt"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("text lacks %q:\n%s", want, b.String())
		}
	}
	j, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"restored":{"branch":"pg-gwm/dirty-reaped-A"`, `"preserved_unrestored":[{"branch":"pg-gwm/dirty-reaped-B"`, `"ahead":2`, `"files":["a.txt","b.txt"]`} {
		if !strings.Contains(string(j), want) {
			t.Errorf("json lacks %q:\n%s", want, j)
		}
	}
	var plain bytes.Buffer
	writeRecordText(&plain, manager.Record{WorktreePath: "/w"})
	if strings.Contains(plain.String(), "restored") || strings.Contains(plain.String(), "saved:") {
		t.Errorf("a plain lease mentions saved work:\n%s", plain.String())
	}
}
