package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/phillipgreenii/pg-ccaudit/internal/query"
	"github.com/phillipgreenii/pg-ccaudit/internal/store"
)

func cmdStatus(ctx context.Context, args []string, stdout, stderr *os.File) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dbPath := fs.String("db", "", "database path")
	root := fs.String("root", "", "ignored: kept so existing schedules keep working (ccaudit no longer reads Claude files)")
	_ = root
	asJSON := fs.Bool("json", false, "emit machine-readable JSON")
	fast := fs.Bool("fast", false, "recorder-fed index: answer in seconds from index end-reads only (event count is an upper bound; session and files-without-events counts omitted)")
	withRecorder := fs.Bool("recorder", false, "on a recorder-fed index, also ask the recorder for its newest record time and report the lag")
	socket := fs.String("socket", "", "recorder socket for --recorder (default: $PG_CLAUDE_CODE_RECORDER_SOCKET, else the recorder's default path)")
	fs.Usage = func() {
		fmt.Fprintf(stderr, `pg-ccaudit status — report index coverage and staleness

READ-ONLY, like every query-path command: it tells you how far behind the index
is and stops there. Ingestion is the scheduled sweep's job (or an explicit
`+"`pg-ccaudit ingest`"+`), never a side effect of asking.

FLAGS
`)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return errUsage
	}

	resolvedDB, err := resolveDB(*dbPath)
	if err != nil {
		return err
	}
	db, err := store.OpenReadOnly(ctx, resolvedDB)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	var s query.Staleness
	if *fast {
		s = query.MeasureFast(ctx, db)
	} else {
		s = query.Measure(ctx, db, "")
	}
	if *withRecorder {
		addRecorderFreshness(ctx, &s, *socket)
	}
	hasThinking, err := store.HasThinkingTable(ctx, db)
	if err != nil {
		return err
	}

	if *asJSON {
		payload := map[string]any{
			"db":             resolvedDB,
			"files_on_disk":  s.FilesOnDisk,
			"files_indexed":  s.FilesIndexed,
			"files_missing":  s.FilesMissing,
			"files_behind":   s.FilesBehind,
			"open_files":     s.OpenFiles,
			"bytes_behind":   s.BytesBehind,
			"lines_bad":      s.LinesBad,
			"stale":          s.Stale(),
			"thinking_table": hasThinking,
			"recorder_feed":  s.RecorderFeed,
			"events":         s.Events,
			"empty":          s.Empty,
			"measured":       s.Compared || s.RecorderFeed,
		}
		if s.NewestEventTS != "" {
			payload["newest_event_ts"] = s.NewestEventTS
		}
		if s.RecorderFeed {
			payload["events_approx"] = s.EventsApprox
			payload["loading"] = append([]string{}, s.Loading...)
			payload["newest_event_ts"] = s.NewestEventTS
			payload["oldest_event_ts"] = s.OldestEventTS
			if s.FilesNoEventsOmitted {
				payload["files_without_events"] = nil
			} else {
				payload["files_without_events"] = s.FilesNoEvents
			}
			if s.RecorderChecked {
				if s.RecorderErr != nil {
					payload["recorder_error"] = s.RecorderErr.Error()
				} else {
					payload["recorder_lag_seconds"] = int64(s.Lag().Seconds())
					if !s.RecorderNewest.IsZero() {
						payload["recorder_newest"] = s.RecorderNewest.UTC().Format(time.RFC3339)
					}
				}
			}
		}
		if !s.NewestOnDisk.IsZero() {
			payload["newest_on_disk"] = s.NewestOnDisk.UTC().Format(time.RFC3339)
		}
		if !s.NewestIndexed.IsZero() {
			payload["newest_indexed"] = s.NewestIndexed.UTC().Format(time.RFC3339)
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(payload)
	}

	fmt.Fprintf(stdout, "db:   %s\n", resolvedDB)
	fmt.Fprintln(stdout, s.Note())
	fmt.Fprintf(stdout, "thinking table (T-16): %t\n", hasThinking)

	if s.RecorderFeed {
		// The files-table coverage columns are all zero by construction on the
		// recorder feed; printing them would read as an empty but healthy index.
		sessions := "omitted (--fast)"
		if !*fast {
			var n int64
			_ = db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT session_id) FROM events`).Scan(&n)
			sessions = fmt.Sprint(n)
		}
		noEvents := "omitted (--fast)"
		if !s.FilesNoEventsOmitted {
			noEvents = fmt.Sprint(s.FilesNoEvents)
		}
		fmt.Fprintf(stdout, "coverage: not tracked on the recorder feed (files-table counters are placeholders); "+
			"events=%d files=%d sessions=%s newest_event_ts=%s files_without_events=%s\n",
			s.Events, s.FilesIndexed, sessions, s.NewestEventTS, noEvents)
		return nil
	}

	req := query.Request{Query: mustQuery("coverage"), Format: query.FormatTable}
	res, err := query.Run(ctx, db, req)
	if err != nil {
		return err
	}
	return query.Render(stdout, req, res)
}

func mustQuery(name string) query.Query {
	q, err := query.Lookup(name)
	if err != nil {
		panic(err)
	}
	return q
}
