package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Planner statistics (sqlite_stat1).
//
// The store was run without statistics until the operator ruled otherwise
// (Phillip, 2026-11-10: "2) yes, enable stats"). The cost that made the earlier
// decision say no was the first PRAGMA optimize: ANALYZE holds the database
// write lock for its whole run, and on the live-sized store that is minutes for
// the records table. CollectStats therefore runs the statements PRAGMA optimize
// would run, one index at a time, each under its own short write transaction
// and a lowered analysis_limit, so ingest waits for one index at most and not
// for the whole pass.
const (
	// DefaultAnalysisLimit is the analysis_limit CollectStats runs with: each
	// index is sampled for about that many rows instead of being scanned whole.
	DefaultAnalysisLimit = 1000
	// StatsEvery is how often the daemon's maintenance tick re-collects.
	StatsEvery = 24 * time.Hour
	// MinAnalysisLimit is the smallest sample a retried step falls back to; an
	// index that cannot be analysed within the step budget at that size is
	// skipped for this pass.
	MinAnalysisLimit = 50

	metaStatsAtNS = "stats_collected_at_ns"
	// metaStatsSkipAtNS records the last pass that skipped a target, so the next
	// attempt is StatsEvery later and not at the next hourly check.
	metaStatsSkipAtNS = "stats_skipped_at_ns"
)

// A single ANALYZE holds the write lock until it ends, and on a cold page cache
// even a sampled one can run for many seconds (the first pass on the live store
// took about 7 minutes in total and made ingest fail with SQLITE_BUSY). So each
// statement runs under statsStepTimeout, well under the 5 s busy_timeout of the
// writers: SQLite interrupts it, the transaction rolls back and releases the
// lock, and the step is retried with a quarter of the sample (the pages it
// already read stay cached, so the retry is faster). statsPause between steps
// lets writers that queued behind the lock run before the next step takes it, and
// the same pause separates the retries of one step: SQLite's busy handler polls
// only about every 100 ms, so a retry that takes the lock straight back would
// starve a queued writer for the whole 4 x statsStepTimeout of a target that
// always times out (longer than the busy_timeout).
// These are vars so a test can shorten them.
var (
	statsStepTimeout = 1500 * time.Millisecond
	statsPause       = 250 * time.Millisecond
)

// ErrStatsSkipped means CollectStats finished its pass but skipped indexes it
// could not analyse inside the step budget; the completion time is not stamped,
// so the next check retries (the pages read meanwhile are cached). The skip
// time is stored, so that retry is StatsEvery later and not at every check.
// The returned error wraps it and names the skipped targets.
var ErrStatsSkipped = errors.New("stats collection skipped slow indexes")

// CollectStatsDue reports whether the last collection is older than every (or
// none was recorded).
func (s *Store) CollectStatsDue(ctx context.Context, now time.Time, every time.Duration) bool {
	if skip := s.metaInt(ctx, metaStatsSkipAtNS); skip != 0 && now.Sub(time.Unix(0, skip)) < every {
		return false
	}
	last := s.metaInt(ctx, metaStatsAtNS)
	return last == 0 || now.Sub(time.Unix(0, last)) >= every
}

// CollectStats gathers planner statistics with analysis_limit=limit (0 means
// DefaultAnalysisLimit), one ANALYZE per index of every table PRAGMA optimize
// would analyse, on the checkpoint connection so the writer's pool is never held.
// It stops at ctx and between statements checks it, so a close or shutdown cuts
// the pass short; the next call resumes (statements for tables that already have
// statistics are not listed again). It records the completion time in meta only
// when every statement ran. A busy database ends the pass with the error; the
// caller retries on its next tick.
func (s *Store) CollectStats(ctx context.Context, limit int, now time.Time) (statements int, err error) {
	if limit <= 0 {
		limit = DefaultAnalysisLimit
	}
	c := s.checkpointDB()
	if c == nil {
		return 0, errors.New("store closed")
	}
	return s.collectStats(ctx, c, limit, now, statsPause)
}

// collectStats is CollectStats on a given connection pool; Close calls it
// while it already holds s.mu.
func (s *Store) collectStats(ctx context.Context, c *sql.DB, limit int, now time.Time, pause time.Duration) (statements int, err error) {
	if limit <= 0 {
		limit = DefaultAnalysisLimit
	}
	conn, err := c.Conn(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(ctx, `PRAGMA analysis_limit=`+strconv.Itoa(limit)); err != nil {
		return 0, err
	}
	// Reset the limit even when ctx is cancelled, so the pooled connection is left clean.
	defer func() { _, _ = conn.ExecContext(context.WithoutCancel(ctx), `PRAGMA analysis_limit=0`) }()
	var skipped []string
	targets, err := statsTargets(ctx, conn)
	if err != nil {
		return 0, err
	}
	for _, t := range targets {
		if err := ctx.Err(); err != nil {
			return statements, err
		}
		ok, err := analyzeStep(ctx, conn, t, limit, pause)
		if err != nil {
			return statements, err
		}
		if ok {
			statements++
		} else {
			skipped = append(skipped, t)
		}
		if pause > 0 {
			select {
			case <-ctx.Done():
				return statements, ctx.Err()
			case <-time.After(pause):
			}
		}
	}
	if len(skipped) > 0 {
		if _, err := s.wdb.ExecContext(ctx, `INSERT INTO meta(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
			metaStatsSkipAtNS, strconv.FormatInt(now.UnixNano(), 10)); err != nil {
			return statements, err
		}
		return statements, fmt.Errorf("%w: %s", ErrStatsSkipped, strings.Join(skipped, ", "))
	}
	// Mark done on the writer: the stamp is a normal committed write.
	if _, err := s.wdb.ExecContext(ctx, `INSERT INTO meta(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
		metaStatsAtNS, strconv.FormatInt(now.UnixNano(), 10)); err != nil {
		return statements, err
	}
	return statements, nil
}

// analyzeStep runs one ANALYZE under statsStepTimeout, retrying with a smaller
// sample each time the step is interrupted. It reports false (no error) when
// even MinAnalysisLimit does not fit; an error from ctx or SQLite ends the pass.
func analyzeStep(ctx context.Context, conn *sql.Conn, target string, limit int, pause time.Duration) (bool, error) {
	for {
		if _, err := conn.ExecContext(ctx, `PRAGMA analysis_limit=`+strconv.Itoa(limit)); err != nil {
			return false, err
		}
		sctx, cancel := context.WithTimeout(ctx, statsStepTimeout)
		_, err := conn.ExecContext(sctx, `ANALYZE `+target)
		timedOut := sctx.Err() != nil
		cancel()
		if err == nil {
			return true, nil
		}
		if ctx.Err() != nil || !timedOut {
			return false, err
		}
		if limit <= MinAnalysisLimit {
			return false, nil
		}
		limit = max(limit/4, MinAnalysisLimit)
		// Give writers queued behind the lock a turn before taking it back.
		if pause > 0 {
			select {
			case <-ctx.Done():
				return false, ctx.Err()
			case <-time.After(pause):
			}
		}
	}
}

// statsTargets lists what PRAGMA optimize would analyse (its dry run), each
// table expanded into its indexes so each ANALYZE is a separate short
// transaction. A table optimize lists that has no index is analysed whole.
func statsTargets(ctx context.Context, conn *sql.Conn) ([]string, error) {
	rs, err := conn.QueryContext(ctx, `PRAGMA optimize(-1)`)
	if err != nil {
		return nil, err
	}
	var stmts []string
	for rs.Next() {
		var st string
		if err := rs.Scan(&st); err != nil {
			_ = rs.Close()
			return nil, err
		}
		stmts = append(stmts, st)
	}
	if err := rs.Close(); err != nil {
		return nil, err
	}
	var out []string
	for _, st := range stmts {
		target := strings.TrimSpace(strings.TrimPrefix(st, "ANALYZE"))
		tbl := strings.Trim(target[strings.LastIndex(target, ".")+1:], `"`)
		idx, err := tableIndexes(ctx, conn, tbl)
		if err != nil {
			return nil, err
		}
		if len(idx) == 0 {
			out = append(out, target)
			continue
		}
		for _, i := range idx {
			out = append(out, `"main".`+quoteIdent(i))
		}
	}
	return out, nil
}

func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func tableIndexes(ctx context.Context, conn *sql.Conn, tbl string) ([]string, error) {
	rs, err := conn.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='index' AND tbl_name=? AND sql IS NOT NULL`, tbl)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rs.Close() }()
	var names []string
	for rs.Next() {
		var n string
		if err := rs.Scan(&n); err != nil {
			return nil, err
		}
		names = append(names, n)
	}
	sort.Strings(names)
	return names, rs.Err()
}
