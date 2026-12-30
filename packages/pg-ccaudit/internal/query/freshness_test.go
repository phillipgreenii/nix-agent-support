package query

import (
	"database/sql"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-ccaudit/internal/store"
)

// recorderFixture builds a recorder-fed index: placeholder files rows (all
// counters zero), three of which hold events and one that holds none.
func recorderFixture(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "t.db"), false)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, p := range []string{"f_1/g1", "f_2/g1", "f_3/g1", "f_4/g1"} {
		if _, err := db.ExecContext(t.Context(), `INSERT INTO files (path, project_dir, size, mtime, resume_offset, complete, lines_ok, lines_bad, ingested_at)
			VALUES (?, '', 0, 0, 0, 0, 0, 0, 1)`, p); err != nil {
			t.Fatalf("insert file: %v", err)
		}
	}
	for i, ts := range []string{"2026-11-20T10:00:00Z", "2026-11-21T11:30:00Z", "2026-11-22T12:00:00Z"} {
		if _, err := db.ExecContext(t.Context(), `INSERT INTO events (path, seq, session_id, ts, type) VALUES (?, 0, 'S1', ?, 'user')`,
			[]string{"f_1/g1", "f_2/g1", "f_3/g1"}[i], ts); err != nil {
			t.Fatalf("insert event: %v", err)
		}
	}
	return db
}

func TestRecorderFeedFreshnessWithoutPlaceholderFields(t *testing.T) {
	db := recorderFixture(t)
	s := Measure(t.Context(), db, "")
	if !s.RecorderFeed {
		t.Fatal("placeholder-only files table not detected as the recorder feed")
	}
	if s.NewestEventTS != "2026-11-22T12:00:00Z" || s.OldestEventTS != "2026-11-20T10:00:00Z" {
		t.Errorf("event ts range = %q..%q", s.OldestEventTS, s.NewestEventTS)
	}
	if s.FilesNoEvents != 1 {
		t.Errorf("files with no event = %d, want 1", s.FilesNoEvents)
	}
	note := s.Note()
	if strings.Contains(note, "cannot be judged") {
		t.Errorf("note still says freshness cannot be judged: %q", note)
	}
	for _, want := range []string{"newest event ts 2026-11-22T12:00:00Z", "1 file(s) with no indexed event"} {
		if !strings.Contains(note, want) {
			t.Errorf("note omits %q: %q", want, note)
		}
	}

	// The recorder is 90 minutes ahead of the index.
	s.SetRecorderNewest(time.Date(2026, 11, 22, 13, 30, 0, 0, time.UTC), nil)
	if got := s.Lag(); got != 90*time.Minute {
		t.Errorf("lag = %s, want 1h30m", got)
	}
	if note := s.Note(); !strings.Contains(note, "lag 1h30m0s") || !strings.Contains(note, "2026-11-22T13:30:00Z") {
		t.Errorf("note omits recorder newest and lag: %q", note)
	}

	s.SetRecorderNewest(time.Time{}, errors.New("recorder offline"))
	if note := s.Note(); !strings.Contains(note, "recorder newest record unknown") {
		t.Errorf("note omits the recorder failure: %q", note)
	}
}

func TestMeasureFastReportsUpperBoundEvents(t *testing.T) {
	db := recorderFixture(t)
	s := MeasureFast(t.Context(), db)
	if !s.EventsApprox || s.Events != 3 {
		t.Errorf("events = %d approx=%t, want 3 true", s.Events, s.EventsApprox)
	}
	if !s.FilesNoEventsOmitted || !strings.Contains(s.Note(), "files with no indexed event omitted") {
		t.Errorf("fast note does not say the no-event count is omitted: %q", s.Note())
	}
	if s.NewestEventTS == "" || !strings.Contains(s.Note(), "(upper bound)") {
		t.Errorf("fast note lacks freshness or the upper-bound marker: %q", s.Note())
	}
}

// The fast path must not scan the large events table. This asserts the query
// plans rather than timing anything.
func TestFastSQLDoesNotScanEvents(t *testing.T) {
	db := recorderFixture(t)
	scan := regexp.MustCompile(`^SCAN (events|e)\b`)
	for _, q := range FastSQL {
		if strings.Contains(q, "FROM files") || strings.Contains(q, "EXISTS") {
			t.Errorf("fast statement cost grows with files: %q", q)
		}
		rows, err := db.QueryContext(t.Context(), `EXPLAIN QUERY PLAN `+q)
		if err != nil {
			t.Fatalf("explain %q: %v", q, err)
		}
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatalf("scan plan: %v", err)
			}
			if scan.MatchString(detail) {
				t.Errorf("%q scans events: %s", q, detail)
			}
		}
		_ = rows.Close()
	}
}

// The lines subscription loads first, so an index can hold events up to the
// present and no tool call at all. Status must name what is missing, not pass the
// index off as fresh.
func TestRecorderFeedNamesUnfinishedLoads(t *testing.T) {
	db := recorderFixture(t)
	setCursor := func(name string) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), `INSERT INTO feed_cursors (name, cursor) VALUES (?, '1:10')`, name); err != nil {
			t.Fatalf("insert cursor: %v", err)
		}
	}
	setCursor("lines")
	setCursor("tools.snapshot") // under way: a position, no cursor yet
	s := Measure(t.Context(), db, "")
	if got := strings.Join(s.Loading, ","); got != "tools,errors,text" {
		t.Errorf("loading = %q, want tools,errors,text", got)
	}
	if note := s.Note(); !strings.Contains(note, "LOAD INCOMPLETE") || !strings.Contains(note, "tools, errors, text") {
		t.Errorf("note does not name the unfinished loads: %q", note)
	}
	if !s.Stale() {
		t.Error("a half-loaded index is reported as not stale")
	}
	for _, name := range []string{"tools", "errors", "text"} {
		setCursor(name)
	}
	// An expired cursor stays in place while its reload runs.
	if got := strings.Join(Measure(t.Context(), db, "").Loading, ","); got != "tools" {
		t.Errorf("loading = %q during a reload, want tools", got)
	}
	if _, err := db.ExecContext(t.Context(), `DELETE FROM feed_cursors WHERE name = 'tools.snapshot'`); err != nil {
		t.Fatal(err)
	}
	s = MeasureFast(t.Context(), db)
	if len(s.Loading) != 0 || s.Stale() || strings.Contains(s.Note(), "INCOMPLETE") {
		t.Errorf("a finished load is still reported as loading: %v %q", s.Loading, s.Note())
	}
}
