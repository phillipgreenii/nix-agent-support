package query

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// InteractiveRole is the role reported for a session with no router_sessions
// row: a session no pg-router role started.
const InteractiveRole = "interactive"

// roleExpr is the router role of the session in the alias rs (a LEFT JOIN of
// router_sessions); a session with no row, or an empty role, is interactive.
const roleExpr = `COALESCE(NULLIF(rs.role, ''), '` + InteractiveRole + `')`

// roleAwareQueries names the queries that accept --role and --group-by-role.
var roleAwareQueries = map[string]bool{
	"denied-tool-calls":     true,
	"hook-refusals-in-body": true,
	"retry-chains":          true,
	"failed-reads-by-root":  true,
}

// withRole marks q role-aware when it is one of roleAwareQueries. Queries that
// still carry session_id in their result are wrapped by roleWrap at run time;
// failed-reads-by-root aggregates session_id away, so it gets a RoleSQL variant
// derived from its own statement here.
func withRole(q Query) Query {
	if !roleAwareQueries[q.Name] {
		return q
	}
	q.RoleAware = true
	if q.Name != "failed-reads-by-root" {
		return q
	}
	q.RoleSQL = replaceOnce(q.SQL, []string{
		"MIN(ro.raw_path)                                                    AS sample_path\n",
		"MIN(ro.raw_path)                                                    AS sample_path,\n" +
			"         CASE WHEN :by_role = 1 THEN " + roleExpr + " ELSE COALESCE(NULLIF(:role, ''), '(all)') END AS role\n",
		"JOIN events e ON e.path = ro.path AND e.seq = ro.seq\n",
		"JOIN events e ON e.path = ro.path AND e.seq = ro.seq\n  LEFT JOIN router_sessions rs ON rs.session_id = e.session_id\n",
		"  GROUP BY ro.root\n",
		"  AND (:role = '' OR " + roleExpr + " = :role)\n  GROUP BY ro.root, CASE WHEN :by_role = 1 THEN " + roleExpr + " END\n",
		"sample_path                                                           AS sample_path\nFROM agg",
		"sample_path                                                           AS sample_path,\n       role                                                                  AS role\nFROM agg",
		"calls DESC, root",
		"calls DESC, root, role",
	})
	return q
}

// replaceOnce applies old/new pairs, each of which MUST match exactly once: the
// derived statement is built from the original at init, so a drifted original
// fails loudly instead of silently dropping the role filter.
func replaceOnce(s string, pairs []string) string {
	for i := 0; i < len(pairs); i += 2 {
		if n := strings.Count(s, pairs[i]); n != 1 {
			panic(fmt.Sprintf("query: role variant: %q matches %d times, want 1", pairs[i], n))
		}
		s = strings.Replace(s, pairs[i], pairs[i+1], 1)
	}
	return s
}

// requireRouterSessions fails with a pointer to ingest when the database
// predates the router_sessions table (a read-only open never creates it).
func requireRouterSessions(ctx context.Context, db *sql.DB) error {
	var n int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='router_sessions'`).Scan(&n); err != nil {
		return fmt.Errorf("check router_sessions: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("--role / --group-by-role need the router_sessions table; run `pg-ccaudit ingest` once to create it")
	}
	return nil
}

// roleWrap turns a statement whose result has a session_id column into one that
// also filters on :role and appends a trailing role column; with :by_role = 1
// the rows are ordered by role first.
func roleWrap(stmt string) string {
	return `SELECT q.*, ` + roleExpr + ` AS role
FROM (` + stmt + `) q
LEFT JOIN router_sessions rs ON rs.session_id = q.session_id
WHERE (:role = '' OR ` + roleExpr + ` = :role)
ORDER BY CASE WHEN :by_role = 1 THEN ` + roleExpr + ` END`
}
