package query

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/sources"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/wire"
)

// The snapshot page of a subscriber that filters on source and item and projects
// many fields must walk the record id range and stop at its limit. The test
// database is unanalyzed (the live store is analyzed daily), and the planner then
// prefers records_source_type for the
// source test, which reads every record of the source and sorts them by id
// before the limit applies: the first page costs the whole table and outruns the
// query deadline on a large store. Once sqlite_stat1 exists on a skewed store
// the planner already avoids that index without the unary plus, so a plan test
// over an analyzed store cannot fail for this regression and is not kept.
func TestSelectPlanWalksTheIDRangeForASourceAndItemFilter(t *testing.T) {
	st, err := openPrepared(t, t.TempDir(), store.Options{ExtensionTables: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srcs := sources.All()
	e := &Engine{
		DB:           st.Read(),
		Catalog:      sources.Catalog(srcs),
		Storage:      sources.Storage(srcs),
		TypedStorage: func() bool { return true },
		SessionRef:   func() bool { return true },
	}
	var f Filter
	if werr := Decode([]byte(`{"all":[{"field":"source","eq":"claude-transcript"},{"field":"item","eq":-1}]}`), &f); werr != nil {
		t.Fatal(werr)
	}
	sel := Selection{
		Where: &f,
		Project: []string{
			"type", "session", "time", "uuid", "parent_uuid", "is_sidechain", "cwd",
			"git_branch", "permission_mode", "duration_ms", "user_type", "source_tool_assistant_uuid",
			"prompt_id", "entrypoint",
		},
		UpToID:     1 << 40,
		CurGenOnly: true,
		Limit:      1000,
	}
	q, args, _, _, werr := e.selectQuery(sel)
	if werr != nil {
		t.Fatal(werr)
	}
	p := plan(t, st, q, args)
	lines := strings.Split(p, "\n")
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "SEARCH r USING INTEGER PRIMARY KEY (rowid>? AND rowid<?)") {
		t.Errorf("records is not walked by id range first:\n%s", p)
	}
	for _, l := range lines {
		if strings.Contains(l, "USE TEMP B-TREE FOR ORDER BY") {
			t.Errorf("the page is sorted, so every matching row is read before the limit applies:\n%s", p)
		}
		if strings.Contains(l, "INDEX records_") {
			t.Errorf("a records index serves the page (%q):\n%s", l, p)
		}
	}
	if _, werr := e.Select(st.Read(), sel); werr != nil {
		t.Fatal(werr)
	}
}

// skewedStore is the shared read-only store of the two source-threshold tests:
// 1000 records of which 8 are 'other' (ids 125, 250, ...) and the rest
// 'claude-transcript', plus 150 'big' records (ids 5001..5150, three types).
// The rare-source test reads up to id 1000 only, so the 'big' rows do not
// reach it.
func skewedStore(t *testing.T) *store.Store {
	t.Helper()
	return sharedStore(t, "skewed", store.Options{ExtensionTables: true}, func(tx *sql.Tx) error {
		for _, q := range []string{
			`INSERT INTO files(id,source,mode,first_seen_ns,cur_gen) VALUES(1,'claude-transcript','append',1,0)`,
			`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<1000)
			 INSERT INTO records(id,file_id,gen,off,item,len,source,type,parser_version,time_ns,session_ref)
			 SELECT i,1,0,i,-1,1,CASE WHEN i%125=0 THEN 'other' ELSE 'claude-transcript' END,CASE WHEN i%2=0 THEN 'user' ELSE 'assistant' END,1,i,i%400+1 FROM n`,
			`WITH RECURSIVE n(i) AS (SELECT 5001 UNION ALL SELECT i+1 FROM n WHERE i<5150)
			 INSERT INTO records(id,file_id,gen,off,item,len,source,type,parser_version,time_ns,session_ref)
			 SELECT i,1,0,i,-1,1,'big',CASE i%3 WHEN 0 THEN 'a' WHEN 1 THEN 'b' ELSE 'c' END,1,i,i%400+1 FROM n`,
		} {
			if _, err := tx.ExecContext(context.Background(), q); err != nil {
				return err
			}
		}
		return nil
	})
}

// An empty-cursor feed filtered on a source that is rare in the id range (the
// session registry) must read it through records_source_type instead of walking
// every retained record, and must answer exactly what the walk answers.
func TestSelectRareSourceUsesTheSourceIndexAndMatchesTheWalk(t *testing.T) {
	st := skewedStore(t) // 8 'other' records (ids 125, 250, ...) among 1000
	srcs := sources.All()
	e := &Engine{
		DB:           st.Read(),
		Catalog:      sources.Catalog(srcs),
		Storage:      sources.Storage(srcs),
		TypedStorage: func() bool { return true },
		SessionRef:   func() bool { return true },
	}
	var f Filter
	if werr := Decode([]byte(`{"field":"source","eq":"other"}`), &f); werr != nil {
		t.Fatal(werr)
	}
	sel := Selection{Where: &f, UpToID: 1000, Limit: 5}

	e.WalkMax = 100
	log := &queryLog{Querier: st.Read()}
	got, werr := e.Select(log, sel)
	if werr != nil {
		t.Fatal(werr)
	}
	if len(log.rows) != 2 { // one per type of the source
		t.Errorf("the rare source is not read type by type through its index: %q", log.rows)
	}
	want, werr := e.selectRows(st.Read(), sel) // the id walk
	if werr != nil {
		t.Fatal(werr)
	}
	if len(got) != 6 || len(want) != 6 { // limit+1 rows
		t.Fatalf("rows: index %d, walk %d, want 6 each", len(got), len(want))
	}
	for i := range got {
		if got[i].ID != want[i].ID || got[i].ID != int64(125*(i+1)) {
			t.Errorf("row %d: index id %d, walk id %d, want %d", i, got[i].ID, want[i].ID, 125*(i+1))
		}
	}
}

// A pinned source with more records than Engine.WalkMax (the session registry
// holds tens of thousands) must not walk the id range or sort its rows: the
// empty-cursor feed page and the snapshot page of limit 1 read each type through
// records_source_type in id order, and answer exactly what the id walk answers.
func TestSelectSourceAboveThresholdReadsByTypeAndMatchesTheWalk(t *testing.T) {
	st := skewedStore(t) // 150 'big' records, above a threshold of 100
	srcs := sources.All()
	e := &Engine{
		DB:           st.Read(),
		Catalog:      sources.Catalog(srcs),
		Storage:      sources.Storage(srcs),
		TypedStorage: func() bool { return true },
		SessionRef:   func() bool { return true },
	}
	var f Filter
	if werr := Decode([]byte(`{"field":"source","eq":"big"}`), &f); werr != nil {
		t.Fatal(werr)
	}
	e.WalkMax = 100

	for _, tc := range []struct {
		name  string
		sel   Selection
		after int64
	}{
		{"feed empty cursor", Selection{Where: &f, UpToID: 1 << 40, Limit: 5}, 0},
		{"snapshot limit 1", Selection{Where: &f, UpToID: 1 << 40, Limit: 1, CurGenOnly: true}, 0},
		{"snapshot next page", Selection{Where: &f, AfterID: 5030, UpToID: 1 << 40, Limit: 7, CurGenOnly: true}, 0},
	} {
		sel := tc.sel
		got, werr := e.Select(st.Read(), sel)
		if werr != nil {
			t.Fatal(werr)
		}
		want, werr := e.selectRows(st.Read(), sel) // the id walk
		if werr != nil {
			t.Fatal(werr)
		}
		if len(got) != limitOf(sel.Limit)+1 || len(got) != len(want) {
			t.Fatalf("%s: rows by type %d, walk %d, want %d", tc.name, len(got), len(want), limitOf(sel.Limit)+1)
		}
		for i := range got {
			if got[i].ID != want[i].ID {
				t.Errorf("%s: row %d: by type id %d, walk id %d", tc.name, i, got[i].ID, want[i].ID)
			}
		}
	}

	typ := "b"
	sel := Selection{Where: &f, UpToID: 1 << 40, Limit: 1, CurGenOnly: true, typePin: &typ, srcPin: "big"}
	q, args, _, _, werr := e.selectQuery(sel)
	if werr != nil {
		t.Fatal(werr)
	}
	p := plan(t, st, q, args)
	if !strings.Contains(p, "INDEX records_source_type") || strings.Contains(p, "USE TEMP B-TREE FOR ORDER BY") {
		t.Errorf("a type's page is not read in id order through its index:\n%s", p)
	}
}

// A feed poll whose id range holds no more than Engine.WalkMax ids must walk that
// range directly: neither the source-index probe nor the per-type reads may run,
// because both traverse every index entry of the source to apply the id bounds.
// The walk answers what the source-index path answers.
func TestSelectNarrowRangeWalksTheIDRangeAndMatchesTheIndexPath(t *testing.T) {
	st := skewedStore(t)
	srcs := sources.All()
	e := &Engine{
		DB:           st.Read(),
		Catalog:      sources.Catalog(srcs),
		Storage:      sources.Storage(srcs),
		TypedStorage: func() bool { return true },
		SessionRef:   func() bool { return true },
	}
	var f Filter
	if werr := Decode([]byte(`{"field":"source","eq":"big"}`), &f); werr != nil {
		t.Fatal(werr)
	}
	e.WalkMax = 100
	sel := Selection{Where: &f, AfterID: 5100, UpToID: 5150, Limit: 5}
	if !e.narrowRange(sel) {
		t.Fatal("a range of 50 ids is not narrow under a threshold of 100")
	}
	if e.narrowRange(Selection{AfterID: 0, UpToID: 1 << 40}) {
		t.Fatal("a range of 1<<40 ids is narrow")
	}
	q, args, _, _, werr := e.selectQuery(sel)
	if werr != nil {
		t.Fatal(werr)
	}
	p := plan(t, st, q, args)
	if !strings.HasPrefix(p, "SEARCH r USING INTEGER PRIMARY KEY (rowid>? AND rowid<?)") || strings.Contains(p, "INDEX records_") {
		t.Errorf("the narrow range is not walked by id:\n%s", p)
	}
	got, werr := e.Select(st.Read(), sel)
	if werr != nil {
		t.Fatal(werr)
	}
	want, werr := e.selectByType(st.Read(), sel, "big", []string{"a", "b", "c"})
	if werr != nil {
		t.Fatal(werr)
	}
	if len(got) != 6 || len(want) != 6 {
		t.Fatalf("rows: walk %d, index %d, want 6 each", len(got), len(want))
	}
	for i := range got {
		if got[i].ID != want[i].ID {
			t.Errorf("row %d: walk id %d, index id %d", i, got[i].ID, want[i].ID)
		}
	}
}

// queryLog records the statements a Select issues: every one with its arguments,
// and the row reads (not the probes) through records_source_type.
type queryLog struct {
	store.Querier
	sql  []string
	args [][]any
	rows []string
}

func (l *queryLog) Query(q string, args ...any) (*sql.Rows, error) {
	l.sql, l.args = append(l.sql, q), append(l.args, args)
	if strings.Contains(q, "INDEXED BY records_source_type") {
		l.rows = append(l.rows, q)
	}
	return l.Querier.Query(q, args...)
}

func (l *queryLog) QueryRow(q string, args ...any) *sql.Row {
	l.sql, l.args = append(l.sql, q), append(l.args, args)
	return l.Querier.QueryRow(q, args...)
}

// A filter that tests a field besides source and type must not read a
// source type by type: 'tool_use' has no record with item -1, so its read visits
// every remaining tool_use record and returns nothing, and one such snapshot page
// outran the query deadline on every retry. A filter on the source and the type alone
// reads only the types it names.
func TestSelectWithAnotherTestWalksTheIDs(t *testing.T) {
	st := sharedStore(t, "residual", store.Options{ExtensionTables: true}, func(tx *sql.Tx) error {
		for _, q := range []string{
			`INSERT INTO files(id,source,mode,first_seen_ns,cur_gen) VALUES(1,'claude-transcript','append',1,0)`,
			// 2000 records: one in ten is 'sparse', the rest claude-transcript. In both
			// the even ids are tool_use at item 0 and the odd ones user
			// lines, bar ten 'rare' ones.
			`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<2000)
			 INSERT INTO records(id,file_id,gen,off,item,len,source,type,parser_version,time_ns,session_ref)
			 SELECT i,1,0,i,CASE WHEN i%2=0 THEN 0 ELSE -1 END,1,CASE WHEN i%10 IN (3,4) AND i%20<10 THEN 'sparse' ELSE 'claude-transcript' END,CASE WHEN i%200=1 THEN 'rare' WHEN i%2=0 THEN 'tool_use' ELSE 'user' END,1,i,1 FROM n`,
		} {
			if _, err := tx.ExecContext(context.Background(), q); err != nil {
				return err
			}
		}
		return nil
	})
	srcs := sources.All()
	e := &Engine{
		DB:           st.Read(),
		Catalog:      sources.Catalog(srcs),
		Storage:      sources.Storage(srcs),
		TypedStorage: func() bool { return true },
		SessionRef:   func() bool { return true },
	}
	e.WalkMax = 50
	for _, tc := range []struct {
		name, filter string
		byType       int // per-type statements; 0 is the id walk
	}{
		{"dense source, item test", `{"all":[{"field":"source","eq":"claude-transcript"},{"field":"item","eq":-1}]}`, 0},
		{"sparse source, item test", `{"all":[{"field":"source","eq":"sparse"},{"field":"item","eq":-1}]}`, 0},
		{"dense source, no other test", `{"field":"source","eq":"claude-transcript"}`, 3},
		{"dense source, type test", `{"all":[{"field":"source","eq":"claude-transcript"},{"field":"type","in":["tool_use"]}]}`, 1},
		{"dense source, rare type and item test", `{"all":[{"field":"source","eq":"claude-transcript"},{"field":"type","eq":"rare"},{"field":"item","eq":-1}]}`, 0},
		{"dense source, common type and item test", `{"all":[{"field":"source","eq":"claude-transcript"},{"field":"type","eq":"tool_use"},{"field":"item","eq":-1}]}`, 0},
		{"dense source, exists beside eq", `{"all":[{"field":"source","eq":"claude-transcript"},{"field":"type","exists":true,"eq":"rare"}]}`, 0},
		{"type ruled out by not", `{"all":[{"field":"source","eq":"claude-transcript"},{"not":{"field":"type","eq":"user"}}]}`, 0},
		{"dense source, type without records", `{"all":[{"field":"source","eq":"claude-transcript"},{"field":"type","in":["nope"]}]}`, 0},
	} {
		var f Filter
		if werr := Decode([]byte(tc.filter), &f); werr != nil {
			t.Fatal(werr)
		}
		sel := Selection{Where: &f, AfterID: 100, UpToID: 1 << 40, Limit: 5, CurGenOnly: true}
		log := &queryLog{Querier: st.Read()}
		got, werr := e.Select(log, sel)
		if werr != nil {
			t.Fatal(werr)
		}
		// A probe counts too: one that bounds the id without the type reads the
		// source's whole index before the page is even planned.
		for i, q := range log.sql {
			for _, l := range strings.Split(plan(t, st, q, log.args[i]), "\n") {
				if strings.HasPrefix(l, "SCAN r") || strings.Contains(l, "records_source_type (source=?)") {
					t.Errorf("%s: a statement reads the whole table or source (%q):\n%s", tc.name, l, q)
				}
			}
		}
		if n := len(log.rows); n != tc.byType {
			t.Errorf("%s: %d per-type reads, want %d", tc.name, n, tc.byType)
		}
		want, werr := e.selectRows(st.Read(), sel) // the id walk
		if werr != nil {
			t.Fatal(werr)
		}
		if len(got) != len(want) {
			t.Fatalf("%s: %d rows, the walk has %d", tc.name, len(got), len(want))
		}
		for i := range got {
			if got[i].ID != want[i].ID {
				t.Errorf("%s: row %d: id %d, the walk has %d", tc.name, i, got[i].ID, want[i].ID)
			}
		}
	}

	// A type with no records answers no rows, but a bad field is still an error.
	var f Filter
	if werr := Decode([]byte(`{"all":[{"field":"source","eq":"claude-transcript"},{"field":"type","eq":"nope"}]}`), &f); werr != nil {
		t.Fatal(werr)
	}
	if _, werr := e.Select(st.Read(), Selection{Where: &f, Project: []string{"bogus"}, UpToID: 1 << 40, Limit: 5}); werr == nil {
		t.Error("an unknown projected field is not an error when no type matches")
	}
}

// ScanTo must cap exactly the pages Select walks by id for a pinned source. The
// store has 40 types of one source, more than one page reads type by type: naming a
// rare one must still use the index, and a page that has to walk must be capped.
func TestScanToCapsEveryWalkOfAPinnedSource(t *testing.T) {
	st := sharedStore(t, "manytypes", store.Options{ExtensionTables: true}, func(tx *sql.Tx) error {
		for _, q := range []string{
			`INSERT INTO files(id,source,mode,first_seen_ns,cur_gen) VALUES(1,'claude-transcript','append',1,0)`,
			`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<4000)
			 INSERT INTO records(id,file_id,gen,off,item,len,source,type,parser_version,time_ns,session_ref)
			 SELECT i,1,0,i,-1,1,'claude-transcript',CASE WHEN i>3960 THEN 't'||(i-3960) ELSE 'user' END,1,i,1 FROM n`,
		} {
			if _, err := tx.ExecContext(context.Background(), q); err != nil {
				return err
			}
		}
		return nil
	})
	srcs := sources.All()
	e := &Engine{DB: st.Read(), Catalog: sources.Catalog(srcs), Storage: sources.Storage(srcs), TypedStorage: func() bool { return true }, SessionRef: func() bool { return true }, WalkMax: 100}
	const src = `{"field":"source","eq":"claude-transcript"}`
	for _, tc := range []struct {
		name, filter string
		byType       int
		to           int64
	}{
		{"one rare type of many", `{"all":[` + src + `,{"field":"type","eq":"t7"}]}`, 1, 4000},
		{"every type, too many to read each", src, 0, 110},
		{"another test", `{"all":[` + src + `,{"field":"item","eq":-1}]}`, 0, 110},
		{"not", `{"all":[` + src + `,{"not":{"field":"type","eq":"user"}}]}`, 0, 110},
		{"a session", `{"all":[` + src + `,{"field":"session","eq":"x"},{"field":"item","eq":-1}]}`, 0, 4000},
		{"no source", `{"field":"item","eq":-1}`, 0, 4000},
	} {
		var f Filter
		if werr := Decode([]byte(tc.filter), &f); werr != nil {
			t.Fatal(werr)
		}
		to := e.ScanTo(st.Read(), &f, 10, 4000)
		if to != tc.to {
			t.Errorf("%s: the page ends at %d, want %d", tc.name, to, tc.to)
		}
		log := &queryLog{Querier: st.Read()}
		if _, werr := e.Select(log, Selection{Where: &f, AfterID: 10, UpToID: 4000, Limit: 5}); werr != nil {
			t.Fatal(werr)
		}
		if len(log.rows) != tc.byType {
			t.Errorf("%s: %d per-type reads, want %d", tc.name, len(log.rows), tc.byType)
		}
	}
	var f Filter
	if werr := Decode([]byte(`{"all":[`+src+`,{"field":"item","eq":-1}]}`), &f); werr != nil {
		t.Fatal(werr)
	}
	if got := e.ScanTo(st.Read(), &f, 3950, 4000); got != 4000 {
		t.Errorf("the last page ends at %d, want 4000", got)
	}
	if got := e.ScanTo(st.Read(), &f, 1<<63-1, 4000); got != 4000 {
		t.Errorf("a position past the end gives %d, want 4000", got)
	}
}

// A deadline that ends a read part-way must be an error, never a short page: the
// caller would take the page for the last one and lose the rest.
func TestSelectCutByADeadlineIsAnErrorNotAShortPage(t *testing.T) {
	st := skewedStore(t)
	srcs := sources.All()
	e := &Engine{DB: st.Read(), Catalog: sources.Catalog(srcs), Storage: sources.Storage(srcs), TypedStorage: func() bool { return true }, SessionRef: func() bool { return true }}
	var f Filter
	if werr := Decode([]byte(`{"all":[{"field":"source","eq":"claude-transcript"},{"field":"item","eq":-1}]}`), &f); werr != nil {
		t.Fatal(werr)
	}
	sel := Selection{Where: &f, UpToID: 1000, Limit: 900}
	for i := range 40 { // the cancel lands at a different row each time
		ctx, cancel := context.WithCancel(context.Background())
		tx, err := st.Read().BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		time.AfterFunc(time.Duration(i)*50*time.Microsecond, cancel)
		got, werr := e.Select(store.BindCtx(ctx, tx), sel)
		if werr == nil && len(got) != 901 {
			t.Errorf("a cancelled read answered %d rows and no error", len(got))
		}
		if werr != nil && werr.Name == wire.ErrInternal {
			t.Errorf("a cancelled read is reported as internal: %v", werr)
		}
		cancel()
		_ = tx.Rollback()
	}
}
