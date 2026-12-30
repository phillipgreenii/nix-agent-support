package query

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/phillipgreenii/pg-ccaudit/internal/ingest"
)

// Staleness describes how far the index lags the corpus on disk.
//
// The query path REPORTS this and stops (T-13). It never triggers an ingest,
// bounded or otherwise. That mirrors this machine's standing posture against
// tools that transparently start their own background work: the caller decides,
// and a query that silently kicked off a multi-minute sweep is exactly the
// surprise that posture exists to prevent.
type Staleness struct {
	Root          string
	FilesOnDisk   int
	FilesIndexed  int
	FilesMissing  int
	FilesBehind   int
	OpenFiles     int
	BytesBehind   int64
	NewestOnDisk  time.Time
	NewestIndexed time.Time
	LinesBad      int64
	// RecorderFeed is true when files holds rows but every one is a recorder-feed
	// placeholder (size, mtime, complete, lines and resume offset all zero). The
	// recorder feed never fills those columns, so file-level coverage and the
	// on-disk staleness comparison are meaningless there and are not reported.
	RecorderFeed bool
	// Events is the number of rows in events; it is the coverage figure that is
	// real on the recorder feed.
	Events int64
	// EventsApprox is true when Events is an upper bound (the largest events
	// rowid, an O(log n) read) rather than an exact count; the fast path sets it.
	EventsApprox bool
	// NewestEventTS and OldestEventTS are the extreme ts values over events
	// (indexed reads). They are the recorder-feed freshness figure: they do not
	// depend on the placeholder size/complete columns.
	NewestEventTS string
	OldestEventTS string
	// FilesNoEvents counts files rows that have no indexed event.
	FilesNoEvents int64
	// FilesNoEventsOmitted is true when FilesNoEvents was not computed (the fast
	// path): that count seeks events once per files row and is slow on a cold cache.
	FilesNoEventsOmitted bool
	// RecorderNewest is the newest record time the recorder holds for the
	// transcript source, when the caller asked for it (SetRecorderNewest).
	// RecorderChecked is true once that lookup was attempted; RecorderErr is its
	// failure (recorder offline), in which case RecorderNewest stays zero.
	RecorderNewest  time.Time
	RecorderChecked bool
	RecorderErr     error
	// RootErr records a corpus root that could not be walked. The index is still
	// queryable; only the staleness comparison is unavailable.
	RootErr error
	// Compared is true only when the corpus root was walked and held transcripts,
	// so the index was actually compared with the disk. When false (no root given,
	// or the root holds nothing) "current" would claim a comparison nobody made.
	Compared bool
	// Empty is true when the index holds no files rows and no events.
	Empty bool
	// Loading names the recorder subscriptions whose load has not finished: the
	// first one, or a reload after a reset or an expired cursor (recorder feed only). Their tables are empty or partial while events already
	// reach the present, so a census would report almost no tool calls or errors.
	Loading []string
}

// Unmeasured reports a file-based index whose freshness was never compared with
// the disk and which is not the recorder feed (that one is judged from events).
func (s Staleness) Unmeasured() bool {
	return !s.RecorderFeed && !s.Empty && !s.Compared
}

// Stale reports whether anything on disk is not yet in the index.
func (s Staleness) Stale() bool {
	return s.FilesMissing > 0 || s.FilesBehind > 0 || s.BytesBehind > 0 || s.Empty || s.Unmeasured() || len(s.Loading) > 0
}

// Note is the one-line advisory printed alongside every query result. It goes to
// STDERR so machine-readable stdout stays pure.
func (s Staleness) Note() string {
	if s.RootErr != nil {
		return fmt.Sprintf("staleness: UNKNOWN — corpus root %s unreadable (%v); index holds %d file(s)",
			s.Root, s.RootErr, s.FilesIndexed)
	}
	var sb strings.Builder
	if s.RecorderFeed {
		approx := ""
		if s.EventsApprox {
			approx = " (upper bound)"
		}
		if len(s.Loading) > 0 {
			fmt.Fprintf(&sb, "staleness: LOAD INCOMPLETE — not finished: %s; counts drawn from them are missing or too low, "+
				"so do not run a census until `pg-ccaudit ingest` completes. ", strings.Join(s.Loading, ", "))
		}
		fmt.Fprintf(&sb, "staleness: not tracked on the recorder feed — %d file row(s) are recorder placeholders "+
			"(size, complete and line counts are never recorded); freshness is judged from events: %d event(s) indexed%s",
			s.FilesIndexed, s.Events, approx)
		if s.NewestEventTS != "" {
			fmt.Fprintf(&sb, ", newest event ts %s, oldest %s", s.NewestEventTS, s.OldestEventTS)
		} else {
			sb.WriteString(", no event carries a ts")
		}
		if s.FilesNoEventsOmitted {
			sb.WriteString("; files with no indexed event omitted (--fast)")
		} else {
			fmt.Fprintf(&sb, "; %d file(s) with no indexed event", s.FilesNoEvents)
		}
		switch {
		case s.RecorderErr != nil:
			fmt.Fprintf(&sb, "; recorder newest record unknown (%v)", s.RecorderErr)
		case s.RecorderChecked && s.RecorderNewest.IsZero():
			sb.WriteString("; recorder holds no record newer than the newest indexed event (lag 0s)")
		case s.RecorderChecked:
			fmt.Fprintf(&sb, "; recorder newest record %s, lag %s",
				s.RecorderNewest.UTC().Format(time.RFC3339), s.Lag().Round(time.Second))
		}
		return sb.String()
	}
	switch {
	case s.Empty:
		sb.WriteString("staleness: index EMPTY — no files and no events indexed; run `pg-ccaudit ingest` before trusting any result")
		return sb.String()
	case s.Unmeasured():
		fmt.Fprintf(&sb, "staleness: NOT MEASURED — %d file(s) indexed, %d event(s); no comparison with the transcripts on disk was made",
			s.FilesIndexed, s.Events)
		if s.NewestEventTS != "" {
			fmt.Fprintf(&sb, "; newest event ts %s", s.NewestEventTS)
		} else {
			sb.WriteString("; no event carries a ts")
		}
		if !s.NewestIndexed.IsZero() {
			fmt.Fprintf(&sb, ", newest indexed file %s", s.NewestIndexed.UTC().Format(time.RFC3339))
		}
		if s.LinesBad > 0 {
			fmt.Fprintf(&sb, "; %d malformed line(s) skipped", s.LinesBad)
		}
		sb.WriteString(". Judge freshness from that timestamp; do not treat this index as current.")
		return sb.String()
	case !s.Stale():
		fmt.Fprintf(&sb, "staleness: index current — %d file(s) indexed, %d still open",
			s.FilesIndexed, s.OpenFiles)
	default:
		fmt.Fprintf(&sb,
			"staleness: index BEHIND — %d file(s) on disk, %d indexed (%d never indexed, %d changed since), %d byte(s) unparsed",
			s.FilesOnDisk, s.FilesIndexed, s.FilesMissing, s.FilesBehind, s.BytesBehind)
	}
	if !s.NewestOnDisk.IsZero() {
		fmt.Fprintf(&sb, "; newest transcript %s", s.NewestOnDisk.UTC().Format(time.RFC3339))
		if !s.NewestIndexed.IsZero() {
			fmt.Fprintf(&sb, ", newest indexed %s", s.NewestIndexed.UTC().Format(time.RFC3339))
		} else {
			sb.WriteString(", nothing indexed")
		}
	}
	if s.LinesBad > 0 {
		fmt.Fprintf(&sb, "; %d malformed line(s) skipped", s.LinesBad)
	}
	if s.Stale() {
		sb.WriteString(". Results below EXCLUDE the unindexed remainder. " +
			"This command does NOT ingest — run `pg-ccaudit ingest` (or wait for the scheduled sweep) if that matters.")
	}
	return sb.String()
}

// Lag is how far the newest recorder record is ahead of the newest indexed
// event; zero when the recorder has nothing newer or either side is unknown.
func (s Staleness) Lag() time.Duration {
	if s.RecorderNewest.IsZero() || s.NewestEventTS == "" {
		return 0
	}
	idx, err := time.Parse(time.RFC3339Nano, s.NewestEventTS)
	if err != nil || !s.RecorderNewest.After(idx) {
		return 0
	}
	return s.RecorderNewest.Sub(idx)
}

// SetRecorderNewest records the outcome of asking the recorder for its newest
// transcript record time. newest is zero when the recorder holds nothing newer
// than the newest indexed event.
func (s *Staleness) SetRecorderNewest(newest time.Time, err error) {
	s.RecorderChecked = true
	s.RecorderNewest = newest
	s.RecorderErr = err
}

// FastSQL are the statements the recorder-feed fast path issues over the large
// events table. Every one is an index end-read, so its cost does not grow with
// the number of events or files; a test asserts with EXPLAIN QUERY PLAN that none
// scans events and that none is a per-file probe.
var FastSQL = []string{
	`SELECT MAX(ts) FROM events`,
	`SELECT MIN(ts) FROM events WHERE ts IS NOT NULL`,
	`SELECT COALESCE(MAX(rowid), 0) FROM events`,
}

// FilesNoEventsSQL counts files rows with no indexed event. It does one index
// seek into events per files row, so only the full path runs it.
const FilesNoEventsSQL = `SELECT COUNT(*) FROM files f WHERE NOT EXISTS (SELECT 1 FROM events e WHERE e.path = f.path)`

// MeasureFast is Measure for the recorder feed without any scan of events: the
// event count is the largest rowid (an upper bound). It never walks a corpus
// root.
func MeasureFast(ctx context.Context, db *sql.DB) Staleness {
	return measure(ctx, db, "", true)
}

// Measure compares the index against the corpus on disk. It only READS.
func Measure(ctx context.Context, db *sql.DB, root string) Staleness {
	return measure(ctx, db, root, false)
}

func measure(ctx context.Context, db *sql.DB, root string, fast bool) Staleness {
	s := measureFiles(ctx, db, root, fast)
	s.Empty = s.RootErr == nil && s.FilesIndexed == 0 && s.Events == 0
	if !s.RecorderFeed && s.NewestEventTS == "" {
		var newest, oldest sql.NullString
		_ = db.QueryRowContext(ctx, FastSQL[0]).Scan(&newest)
		_ = db.QueryRowContext(ctx, FastSQL[1]).Scan(&oldest)
		s.NewestEventTS, s.OldestEventTS = newest.String, oldest.String
	}
	if s.RecorderFeed {
		s.Loading = loadingSubscriptions(ctx, db)
	}
	return s
}

// loadingSubscriptions lists the subscriptions with no cursor of their own, or
// with a snapshot position (a reload keeps the old cursor until it is done). A
// failed read lists them all: the load cannot be shown to have finished.
func loadingSubscriptions(ctx context.Context, db *sql.DB) []string {
	var out []string
	for _, name := range ingest.Subscriptions {
		var done, loading int
		err := db.QueryRowContext(ctx, `SELECT COUNT(CASE WHEN name = ?1 THEN 1 END), COUNT(CASE WHEN name = ?2 THEN 1 END)
FROM feed_cursors WHERE name IN (?1, ?2)`, name, ingest.SnapshotName(name)).Scan(&done, &loading)
		if err != nil || done == 0 || loading > 0 {
			out = append(out, name)
		}
	}
	return out
}

func measureFiles(ctx context.Context, db *sql.DB, root string, fast bool) Staleness {
	s := Staleness{Root: root}

	indexed := map[string]struct {
		size  int64
		mtime int64
	}{}
	rows, err := db.QueryContext(ctx, `SELECT path, size, mtime, complete FROM files`)
	if err != nil {
		s.RootErr = fmt.Errorf("read files table: %w", err)
		return s
	}
	func() {
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var p string
			var size, mtime, complete int64
			if err := rows.Scan(&p, &size, &mtime, &complete); err != nil {
				continue
			}
			indexed[p] = struct {
				size  int64
				mtime int64
			}{size, mtime}
			if complete == 0 {
				s.OpenFiles++
			}
			if t := time.Unix(0, mtime); t.After(s.NewestIndexed) {
				s.NewestIndexed = t
			}
		}
	}()
	s.FilesIndexed = len(indexed)

	_ = db.QueryRowContext(ctx, `SELECT COALESCE(SUM(lines_bad), 0) FROM files`).Scan(&s.LinesBad)

	if fast {
		_ = db.QueryRowContext(ctx, FastSQL[2]).Scan(&s.Events)
		s.EventsApprox = true
	} else {
		_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events`).Scan(&s.Events)
	}
	var tracked int64
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM files
WHERE size <> 0 OR complete <> 0 OR lines_ok <> 0 OR lines_bad <> 0 OR resume_offset <> 0`).Scan(&tracked); err == nil &&
		tracked == 0 && s.FilesIndexed > 0 {
		s.RecorderFeed = true
		var newest, oldest sql.NullString
		_ = db.QueryRowContext(ctx, FastSQL[0]).Scan(&newest)
		_ = db.QueryRowContext(ctx, FastSQL[1]).Scan(&oldest)
		s.NewestEventTS, s.OldestEventTS = newest.String, oldest.String
		if fast {
			s.FilesNoEventsOmitted = true
		} else {
			_ = db.QueryRowContext(ctx, FilesNoEventsSQL).Scan(&s.FilesNoEvents)
		}
		return s
	}

	var walkErr error
	if root == "" {
		return s
	}
	walkErr = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		st, err := os.Stat(p)
		if err != nil {
			return nil
		}
		s.FilesOnDisk++
		if t := st.ModTime(); t.After(s.NewestOnDisk) {
			s.NewestOnDisk = t
		}
		prev, ok := indexed[p]
		if !ok {
			s.FilesMissing++
			s.BytesBehind += st.Size()
			return nil
		}
		if st.Size() != prev.size || st.ModTime().UnixNano() != prev.mtime {
			s.FilesBehind++
			if d := st.Size() - prev.size; d > 0 {
				s.BytesBehind += d
			}
		}
		return nil
	})
	if walkErr != nil {
		s.RootErr = walkErr
	}
	s.Compared = s.FilesOnDisk > 0
	return s
}
