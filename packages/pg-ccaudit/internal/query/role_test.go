package query

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/phillipgreenii/pg-ccaudit/internal/store"
)

// buildRoleIndex ingests a fixture corpus, then records router_sessions rows for
// the given session ids (session id -> role) the way ingest would, and returns a
// read-only handle. It builds its own database: the shared ones are read-only
// and must not change.
func buildRoleIndex(t *testing.T, corpus string, roles map[string]string) *sql.DB {
	t.Helper()
	_, ro := buildIndexUncached(t, corpus)
	dbPath := dbPathOf(t, ro)
	w, err := store.Open(t.Context(), dbPath, false)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	for sid, role := range roles {
		if _, err := w.ExecContext(t.Context(), `INSERT INTO router_sessions
			(session_id, ccpool_session, role, item_id, dispatch_id, event_id, outcome, started_at, ended_at)
			VALUES (?, ?, ?, 'item', 'dsp', 'ev', 'completed', '', '')`, sid, "pool-"+sid, role); err != nil {
			t.Fatalf("insert router session: %v", err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := store.OpenReadOnly(t.Context(), dbPath)
	if err != nil {
		t.Fatalf("OpenReadOnly: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func runRole(t *testing.T, db *sql.DB, name, role string, by bool, args ...string) ([]string, [][]string) {
	t.Helper()
	q, err := Lookup(name)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Run(context.Background(), db, Request{Query: q, Args: args, Format: FormatTable, Role: role, GroupByRole: by})
	if err != nil {
		t.Fatalf("%s role=%q by=%v: %v", name, role, by, err)
	}
	cols := res.Columns
	out := make([][]string, 0, len(res.Rows))
	for _, r := range res.Rows {
		cells := make([]string, len(r))
		for i, c := range r {
			cells[i] = cellString(c)
		}
		out = append(out, cells)
	}
	return cols, out
}

func col(t *testing.T, cols []string, name string) int {
	t.Helper()
	for i, c := range cols {
		if c == name {
			return i
		}
	}
	t.Fatalf("no column %q in %v", name, cols)
	return -1
}

// Row-level queries: --role filters, --group-by-role adds a role column and
// orders by it, and neither flag leaves the original columns untouched.
func TestRoleOptionsOnRowLevelQueries(t *testing.T) {
	// denied-tool-calls over the mistakes corpus: S-M (user rejected the Bash jq
	// call) and S-S (permission layer denied a Read).
	db := buildRoleIndex(t, "mistakes", map[string]string{"S-M": "drain"})

	plainCols, plain := runRole(t, db, "denied-tool-calls", "", false)
	if len(plain) != 2 {
		t.Fatalf("denied-tool-calls = %d rows, want 2", len(plain))
	}
	if strings.Contains(strings.Join(plainCols, ","), "role") {
		t.Errorf("without role options the columns must be unchanged, got %v", plainCols)
	}

	cols, drain := runRole(t, db, "denied-tool-calls", "drain", false)
	if len(drain) != 1 || drain[0][col(t, cols, "session_id")] != "S-M" || drain[0][col(t, cols, "role")] != "drain" {
		t.Errorf("--role drain = %v, want only S-M with role drain", drain)
	}
	_, inter := runRole(t, db, "denied-tool-calls", "interactive", false)
	if len(inter) != 1 || inter[0][col(t, cols, "session_id")] != "S-S" || inter[0][col(t, cols, "role")] != "interactive" {
		t.Errorf("--role interactive = %v, want only S-S (no router row) as interactive", inter)
	}
	_, none := runRole(t, db, "denied-tool-calls", "no-such-role", false)
	if len(none) != 0 {
		t.Errorf("--role no-such-role = %v, want no rows", none)
	}
	_, grouped := runRole(t, db, "denied-tool-calls", "", true)
	if len(grouped) != 2 || grouped[0][col(t, cols, "role")] != "drain" || grouped[1][col(t, cols, "role")] != "interactive" {
		t.Errorf("--group-by-role = %v, want drain then interactive", grouped)
	}
	// The role columns do not change the original columns' values.
	for i, c := range plainCols {
		if cols[i] != c {
			t.Errorf("column %d = %q, want %q", i, cols[i], c)
		}
	}
}

func TestRoleOptionsOnRetryChains(t *testing.T) {
	// retry-chains over the main fixture corpus: S-MAIN retries A1 -> A2 and
	// S-SUB retries B1 -> B2.
	db := buildRoleIndex(t, "corpus", map[string]string{"S-MAIN": "drain", "S-SUB": "review"})
	cols, all := runRole(t, db, "retry-chains", "", true)
	sid, role := col(t, cols, "session_id"), col(t, cols, "role")
	if len(all) == 0 {
		t.Fatal("retry-chains returned no rows")
	}
	last := ""
	for _, r := range all {
		want := map[string]string{"S-MAIN": "drain", "S-SUB": "review"}[r[sid]]
		if r[role] != want {
			t.Errorf("session %s has role %q, want %q", r[sid], r[role], want)
		}
		if r[role] < last {
			t.Errorf("rows not ordered by role: %v", all)
		}
		last = r[role]
	}
	_, review := runRole(t, db, "retry-chains", "review", false)
	if len(review) == 0 {
		t.Fatal("--role review returned no rows")
	}
	for _, r := range review {
		if r[sid] != "S-SUB" {
			t.Errorf("--role review kept %v", r)
		}
	}
	_, withN := runRole(t, db, "retry-chains", "drain", false, "2")
	for _, r := range withN {
		if r[sid] != "S-MAIN" {
			t.Errorf("--role drain with n=2 kept %v", r)
		}
	}
}

func TestRoleOptionsOnHookRefusalsInBody(t *testing.T) {
	_, ro := buildIndexUncached(t, "refusals")
	q, _ := Lookup("hook-refusals-in-body")
	base, err := Run(context.Background(), ro, Request{Query: q, Format: FormatTable})
	if err != nil || len(base.Rows) == 0 {
		t.Fatalf("baseline refusals: rows=%v err=%v", base, err)
	}
	sidIdx := -1
	for i, c := range base.Columns {
		if c == "session_id" {
			sidIdx = i
		}
	}
	chosen := cellString(base.Rows[0][sidIdx])
	db := buildRoleIndex(t, "refusals", map[string]string{chosen: "review"})

	cols, got := runRole(t, db, "hook-refusals-in-body", "review", false)
	for _, r := range got {
		if r[col(t, cols, "session_id")] != chosen {
			t.Errorf("--role review kept another session: %v", r)
		}
	}
	_, inter := runRole(t, db, "hook-refusals-in-body", "interactive", false)
	if len(got)+len(inter) != len(base.Rows) {
		t.Errorf("review (%d) + interactive (%d) != all (%d)", len(got), len(inter), len(base.Rows))
	}
	if len(got) == 0 {
		t.Error("the chosen session has refusals, --role review must keep them")
	}
}

func TestRoleOptionsOnFailedReadsByRoot(t *testing.T) {
	// rootcheck: the /nix failure is in the sidechain session; the others are
	// the main session's.
	_, ro := buildIndexUncached(t, "rootcheck")
	var side string
	if err := ro.QueryRowContext(t.Context(), `SELECT session_id FROM events WHERE is_sidechain = 1 LIMIT 1`).Scan(&side); err != nil {
		t.Fatalf("find sidechain session: %v", err)
	}
	db := buildRoleIndex(t, "rootcheck", map[string]string{side: "review"})

	plainCols, plain := runRole(t, db, "failed-reads-by-root", "", false)
	if len(plain) != 4 {
		t.Fatalf("plain = %d rows, want 4", len(plain))
	}
	cols, by := runRole(t, db, "failed-reads-by-root", "", true)
	if len(by) != 4 || len(cols) != len(plainCols)+1 || cols[len(cols)-1] != "role" {
		t.Fatalf("group-by-role cols=%v rows=%v", cols, by)
	}
	for _, r := range by {
		want := "interactive"
		if r[col(t, cols, "root")] == "/nix" {
			want = "review"
		}
		if r[col(t, cols, "role")] != want {
			t.Errorf("root %s role = %s, want %s", r[0], r[col(t, cols, "role")], want)
		}
	}
	_, only := runRole(t, db, "failed-reads-by-root", "review", false)
	if len(only) != 1 || only[0][0] != "/nix" || only[0][len(only[0])-1] != "review" {
		t.Errorf("--role review = %v, want only /nix", only)
	}
	_, inter := runRole(t, db, "failed-reads-by-root", "interactive", false)
	if len(inter) != 3 {
		t.Errorf("--role interactive = %v, want the 3 non-sidechain roots", inter)
	}
	// valid_roots (positional) still works with the role variant.
	_, narrowed := runRole(t, db, "failed-reads-by-root", "review", false, "/Users")
	if len(narrowed) != 1 || narrowed[0][col(t, cols, "known_root")] != "0" {
		t.Errorf("valid_roots=/Users should flip /nix to known_root 0: %v", narrowed)
	}
}

func TestRoleOptionsRejectedOrNeedTable(t *testing.T) {
	db := buildRoleIndex(t, "mistakes", nil)
	q, _ := Lookup("top-signatures")
	if _, err := Run(context.Background(), db, Request{Query: q, Format: FormatTable, Role: "drain"}); err == nil ||
		!strings.Contains(err.Error(), "does not support --role") {
		t.Errorf("a non-role-aware query must reject --role, got %v", err)
	}

	// A database that predates router_sessions says to run ingest.
	_, rodb := buildIndexUncached(t, "mistakes")
	w, err := store.Open(t.Context(), dbPathOf(t, rodb), false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.ExecContext(t.Context(), `DROP TABLE router_sessions`); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	d, _ := Lookup("denied-tool-calls")
	if _, err := Run(context.Background(), rodb, Request{Query: d, Format: FormatTable, Role: "drain"}); err == nil ||
		!strings.Contains(err.Error(), "pg-ccaudit ingest") {
		t.Errorf("missing table must point at ingest, got %v", err)
	}
	// Without role options the query still works on such a database.
	if _, err := Run(context.Background(), rodb, Request{Query: d, Format: FormatTable}); err != nil {
		t.Errorf("plain run on an older database: %v", err)
	}
}

func dbPathOf(t *testing.T, db *sql.DB) string {
	t.Helper()
	var seq int
	var name, file string
	if err := db.QueryRowContext(t.Context(), `SELECT seq, name, file FROM pragma_database_list WHERE name = 'main'`).Scan(&seq, &name, &file); err != nil {
		t.Fatal(err)
	}
	return file
}
