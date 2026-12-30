package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/phillipgreenii/pg-ccaudit/internal/ingest"
)

func TestStoppedEarlySaysWhatWasSaved(t *testing.T) {
	got := stoppedEarly(ingest.RecorderStats{Entries: 1200, Failed: "tools"}, errors.New("query_timeout"))
	for _, want := range []string{"INCOMPLETE", "query_timeout", `0 "tools" pages (0 entries) saved`} {
		if !strings.Contains(got, want) {
			t.Errorf("message omits %q: %s", want, got)
		}
	}
}
