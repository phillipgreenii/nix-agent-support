package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-ccaudit/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/client"
)

type fakeInventory struct {
	pages []*client.InventoryAnswer
	reqs  []client.InventoryRequest
}

func (f *fakeInventory) FilesInventory(_ context.Context, req client.InventoryRequest) (*client.InventoryAnswer, error) {
	f.reqs = append(f.reqs, req)
	a := f.pages[0]
	f.pages = f.pages[1:]
	return a, nil
}

func TestRecorderNewestPagesAndTakesMax(t *testing.T) {
	f := &fakeInventory{pages: []*client.InventoryAnswer{
		{Files: []client.InventoryFile{{File: 1, Last: "2026-11-22T12:00:00Z"}, {File: 2, Last: "2026-11-22T12:05:00Z"}}, More: true},
		{Files: []client.InventoryFile{{File: 3, Last: "2026-11-22T12:01:00Z"}}},
	}}
	got, err := recorderNewest(t.Context(), f, "2026-11-22T12:00:00Z")
	if err != nil {
		t.Fatalf("recorderNewest: %v", err)
	}
	if want := time.Date(2026, 11, 22, 12, 5, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("newest = %s, want %s", got, want)
	}
	if len(f.reqs) != 2 || f.reqs[0].Since != "2026-11-22T12:00:00Z" || f.reqs[1].After != 2 {
		t.Errorf("requests = %+v, want a since-narrowed first page then a page after file 2", f.reqs)
	}
}

func TestStatusFastOnRecorderFeed(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "transcripts.db")
	w, err := store.Open(t.Context(), dbPath, false)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	for i, p := range []string{"f_1/g1", "f_2/g1"} {
		if _, err := w.ExecContext(t.Context(), `INSERT INTO files (path, project_dir, size, mtime, resume_offset, complete, lines_ok, lines_bad, ingested_at)
			VALUES (?, '', 0, 0, 0, 0, 0, 0, 1)`, p); err != nil {
			t.Fatalf("insert file: %v", err)
		}
		if i == 0 {
			if _, err := w.ExecContext(t.Context(), `INSERT INTO events (path, seq, session_id, ts, type) VALUES (?, 0, 'S1', '2026-11-20T10:00:00Z', 'user')`, p); err != nil {
				t.Fatalf("insert event: %v", err)
			}
		}
	}
	_ = w.Close()
	out, _, err := captureRun(t, "status", "--db", dbPath, "--fast")
	if err != nil {
		t.Fatalf("status --fast: %v", err)
	}
	for _, want := range []string{"newest event ts 2026-11-20T10:00:00Z", "files with no indexed event omitted (--fast)", "sessions=omitted (--fast)", "files_without_events=omitted (--fast)"} {
		if !strings.Contains(out, want) {
			t.Errorf("status --fast omits %q:\n%s", want, out)
		}
	}
}
