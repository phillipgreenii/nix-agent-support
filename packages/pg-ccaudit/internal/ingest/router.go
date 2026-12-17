package ingest

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// The router-session step joins two logs that pg-router already writes, so a
// Claude session can be tied to the role, dispatch and work item that started it
// without capturing anything from the session itself (transcripts do not carry
// the environment, and session processes are never read):
//
//	pool event log     rows with name (the ccpool session name), uuid (the Claude
//	                   session id) and ts; one file per configured pool.
//	handler event log  dispatch_end rows with session (the same ccpool session
//	                   name), role, item_id, dispatch_id, event_id and outcome.
//
// Each log may have numbered rotations (events.jsonl.1, .2, ...), which are read
// too. The result is upserted into router_sessions keyed by Claude session id.
//
// Incremental: every log file's (size, mtime) is remembered in feed_cursors under
// "router-log:<path>". When no file changed the step reads nothing. When any
// file changed, all of them are re-read and the join is recomputed and upserted
// (idempotent), because the two halves of one session can arrive in different
// files at different times and a rotation renames a file without changing its
// content. A missing log is a warning and a no-op, never an error.

const routerCursorPrefix = "router-log:"

// RouterOptions configures one router-session sweep.
type RouterOptions struct {
	// PoolLogs and HandlerLogs are the base paths of the two logs; each base's
	// numbered rotations (<base>.<N>) are read as well.
	PoolLogs    []string
	HandlerLogs []string
	// Warn receives one line per missing log; nil discards them.
	Warn io.Writer
}

// RouterStats summarises one router-session sweep.
type RouterStats struct {
	Files    int // log files found
	Changed  int // of those, new or changed since the last sweep
	Sessions int // router_sessions rows upserted
	BadLines int
	Warnings int
}

// Summary is the one-line report.
func (s RouterStats) Summary() string {
	return fmt.Sprintf("router sessions: files=%d changed=%d upserted=%d bad_lines=%d warnings=%d",
		s.Files, s.Changed, s.Sessions, s.BadLines, s.Warnings)
}

var rotationSuffix = regexp.MustCompile(`^\.[0-9]+$`)

// expandLog returns base (when it exists) and its numbered rotations.
func expandLog(base string) ([]string, error) {
	var out []string
	if st, err := os.Stat(base); err == nil && st.Mode().IsRegular() {
		out = append(out, base)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	matches, err := filepath.Glob(escapeGlob(base) + ".*")
	if err != nil {
		return nil, err
	}
	sort.Strings(matches)
	for _, m := range matches {
		if rotationSuffix.MatchString(strings.TrimPrefix(m, base)) {
			out = append(out, m)
		}
	}
	return out, nil
}

func escapeGlob(p string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(p)
}

type logFile struct {
	path string
	sig  string
}

func collectLogs(bases []string, kind string, opt RouterOptions, st *RouterStats) ([]logFile, error) {
	var files []logFile
	for _, base := range bases {
		paths, err := expandLog(base)
		if err != nil {
			return nil, fmt.Errorf("router %s log %s: %w", kind, base, err)
		}
		if len(paths) == 0 {
			st.Warnings++
			if opt.Warn != nil {
				fmt.Fprintf(opt.Warn, "pg-ccaudit: router %s log not found: %s (skipping)\n", kind, base)
			}
			continue
		}
		for _, p := range paths {
			fi, err := os.Stat(p)
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) { // rotated away between glob and stat
					continue
				}
				return nil, fmt.Errorf("router %s log %s: %w", kind, p, err)
			}
			files = append(files, logFile{path: p, sig: fmt.Sprintf("%d:%d", fi.Size(), fi.ModTime().UnixNano())})
		}
	}
	return files, nil
}

type poolInfo struct {
	uuids   map[string]bool
	started string
}

type handlerInfo struct {
	role, itemID, dispatchID, eventID, outcome, ended string
}

// RunRouter reads the two router logs and upserts router_sessions.
func RunRouter(ctx context.Context, db *sql.DB, opt RouterOptions) (RouterStats, error) {
	var st RouterStats
	pool, err := collectLogs(opt.PoolLogs, "pool", opt, &st)
	if err != nil {
		return st, err
	}
	handler, err := collectLogs(opt.HandlerLogs, "handler", opt, &st)
	if err != nil {
		return st, err
	}
	all := append(append([]logFile{}, pool...), handler...)
	st.Files = len(all)
	if len(pool) == 0 || len(handler) == 0 {
		return st, nil // one half is missing: nothing to join (already warned)
	}

	for _, f := range all {
		cur, err := loadCursor(ctx, db, routerCursorPrefix+f.path)
		if err != nil {
			return st, err
		}
		if cur != f.sig {
			st.Changed++
		}
	}
	if st.Changed == 0 {
		return st, nil
	}

	pools := map[string]*poolInfo{}
	for _, f := range pool {
		bad, err := readJSONL(f.path, func(m map[string]any) {
			name := str(m, "name")
			if name == "" {
				return
			}
			p := pools[name]
			if p == nil {
				p = &poolInfo{uuids: map[string]bool{}}
				pools[name] = p
			}
			if ts := str(m, "ts"); ts != "" && (p.started == "" || ts < p.started) {
				p.started = ts
			}
			if u := str(m, "uuid"); u != "" {
				p.uuids[u] = true
			}
		})
		if err != nil {
			return st, err
		}
		st.BadLines += bad
	}
	handlers := map[string]handlerInfo{}
	for _, f := range handler {
		bad, err := readJSONL(f.path, func(m map[string]any) {
			if str(m, "kind") != "dispatch_end" {
				return
			}
			session := str(m, "session")
			if session == "" {
				return
			}
			h := handlerInfo{
				role:       str(m, "role"),
				itemID:     str(m, "item_id"),
				dispatchID: str(m, "dispatch_id"),
				eventID:    str(m, "event_id"),
				outcome:    str(m, "outcome"),
				ended:      str(m, "time"),
			}
			if prev, ok := handlers[session]; !ok || h.ended >= prev.ended {
				handlers[session] = h
			}
		})
		if err != nil {
			return st, err
		}
		st.BadLines += bad
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return st, fmt.Errorf("begin router tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO router_sessions (session_id, ccpool_session, role, item_id, dispatch_id, event_id, outcome, started_at, ended_at)
		VALUES (?,?,?,?,?,?,?,?,?)
		ON CONFLICT(session_id) DO UPDATE SET
			ccpool_session=excluded.ccpool_session, role=excluded.role, item_id=excluded.item_id,
			dispatch_id=excluded.dispatch_id, event_id=excluded.event_id, outcome=excluded.outcome,
			started_at=excluded.started_at, ended_at=excluded.ended_at`)
	if err != nil {
		return st, fmt.Errorf("prepare router_sessions upsert: %w", err)
	}
	defer func() { _ = stmt.Close() }()
	names := make([]string, 0, len(pools))
	for n := range pools {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		h, ok := handlers[name]
		if !ok {
			continue
		}
		p := pools[name]
		for u := range p.uuids {
			if _, err := stmt.ExecContext(ctx, u, name, h.role, h.itemID, h.dispatchID, h.eventID, h.outcome, p.started, h.ended); err != nil {
				return st, fmt.Errorf("upsert router session %s: %w", u, err)
			}
			st.Sessions++
		}
	}
	for _, f := range all {
		if _, err := tx.ExecContext(ctx, `INSERT INTO feed_cursors (name, cursor) VALUES (?, ?)
			ON CONFLICT(name) DO UPDATE SET cursor = excluded.cursor`, routerCursorPrefix+f.path, f.sig); err != nil {
			return st, fmt.Errorf("save router log state: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return st, fmt.Errorf("commit router sessions: %w", err)
	}
	return st, nil
}

func str(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

// readJSONL calls fn for each line that decodes as a JSON object and returns how
// many non-blank lines did not. A file that vanishes (rotated away) is skipped.
func readJSONL(path string, fn func(map[string]any)) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
		return 0, fmt.Errorf("open router log %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	r := bufio.NewReaderSize(f, 1<<20)
	bad := 0
	for {
		line, err := r.ReadBytes('\n')
		if len(strings.TrimSpace(string(line))) > 0 {
			var m map[string]any
			if jerr := json.Unmarshal(line, &m); jerr != nil || m == nil {
				bad++
			} else {
				fn(m)
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return bad, nil
			}
			return bad, fmt.Errorf("read router log %s: %w", path, err)
		}
	}
}
