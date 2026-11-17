//go:build integration

package parser_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/parser"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store/countdriver"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/testkit"
)

func TestBulkRebuildMatchesDefaultDurabilityBuild(t *testing.T) {
	// 10 files of 11 records each, with a budget of 30 records (about 3 files),
	// so the bulk build flushes on its budget several times, not just at the end.
	const files = 10
	def := bulkCorpus(t, files)
	def.Parse()
	want := indexDump(t, def)
	if !strings.Contains(want, "fts_word MATCH 'registry' -> ") || strings.Contains(want, "'registry' -> 0\n") {
		t.Fatalf("the fixture does not exercise FTS:\n%s", want)
	}

	bulk := bulkCorpus(t, files)
	// Restart as an offline bulk rebuild, with a budget that spans a few files.
	bulk.StoreOptions = store.Options{Rebuild: true, BulkRebuild: true, BulkRecords: 30}
	bulk.Reopen()
	bulk.Parse()
	if err := bulk.Store.FinishRebuild(); err != nil {
		t.Fatal(err)
	}
	if got := indexDump(t, bulk); got != want {
		t.Fatalf("a bulk rebuild differs from a default build\n--- bulk\n%s\n--- default\n%s", got, want)
	}
	// The finished file opens normally and a second parse has nothing to do.
	bulk.StoreOptions = store.Options{}
	bulk.Reopen()
	seq := bulk.Count(`SELECT CAST(value AS INTEGER) FROM meta WHERE key='parse_seq'`)
	bulk.Parse()
	if got := bulk.Count(`SELECT CAST(value AS INTEGER) FROM meta WHERE key='parse_seq'`); got != seq {
		t.Fatalf("a finished bulk rebuild still had work (%d -> %d)", seq, got)
	}
}

func TestBulkRebuildCommitsFarFewerTimesPerRecord(t *testing.T) {
	// 40 files, 11 records each, with BulkRecords 200 (below): the default build
	// commits once per file (40), the bulk build 3 times (2 budget flushes at
	// about 18 files each, plus the final flush), so 40/3 = 13x fewer against the
	// asserted 10x, a margin of 1.3x. The test needs more than one budget flush
	// (not just the final one), which takes more than 36 files at this budget;
	// fewer files would leave one budget flush and fall under the 10x margin
	// (30 files commit 2 times, and only 3 commits at 10x is no margin at all).
	// Both builds are needed: the test compares them.
	const files = 40
	def := bulkCorpus(t, files)
	def.Parse()
	records := def.Count(`SELECT COUNT(*) FROM records`)
	defCommits := def.Count(`SELECT CAST(value AS INTEGER) FROM meta WHERE key='parse_seq'`)

	bulk := bulkCorpus(t, files)
	bulk.StoreOptions = store.Options{Rebuild: true, BulkRebuild: true, BulkRecords: 200}
	bulk.Reopen()
	bulk.Parse()
	bulkCommits := bulk.Store.BulkCommits()
	if err := bulk.Store.FinishRebuild(); err != nil {
		t.Fatal(err)
	}
	if bulk.Count(`SELECT COUNT(*) FROM records`) != records {
		t.Fatal("record counts differ")
	}
	// 40 files commit 40 times by default; a 200-record budget (about 18
	// files) commits 3 times: 2 budget commits and the final flush.
	if defCommits != files || bulkCommits < 1 || bulkCommits*10 > defCommits {
		t.Fatalf("default build %d commits, bulk rebuild %d commits for %d records", defCommits, bulkCommits, records)
	}
	t.Logf("commits per record: default %.4f, bulk %.4f (%.0fx fewer)",
		float64(defCommits)/float64(records), float64(bulkCommits)/float64(records), float64(defCommits)/float64(bulkCommits))
}

func TestDeferredIndexRebuildHasTheSchemaAndPlansOfAnInlineBuild(t *testing.T) {
	def := bulkCorpus(t, 10)
	def.Parse()
	want := schemaAndPlans(t, def)
	for _, n := range []string{"records_ident", "records_session", "records_time", "records_type", "fields_name_n", "texts_rec"} {
		if !strings.Contains(want, "index "+n+" ") {
			t.Fatalf("the inline build lacks %s:\n%s", n, want)
		}
	}

	bulk := bulkCorpus(t, 10)
	bulk.StoreOptions = store.Options{Rebuild: true, BulkRebuild: true, BulkRecords: 50}
	bulk.Reopen()
	bulk.Parse()
	if n := bulk.Count(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name IN ('records_ident','fields_name_n','texts_rec')`); n != 0 {
		t.Fatalf("%d secondary indexes exist before the rebuild finishes; they must be deferred", n)
	}
	if err := bulk.Store.FinishRebuild(); err != nil {
		t.Fatal(err)
	}
	if got := schemaAndPlans(t, bulk); got != want {
		t.Fatalf("a deferred-index rebuild differs from an inline build\n--- deferred\n%s\n--- inline\n%s", got, want)
	}
}

// TestRolledBackIndexTailIsRebuiltFromTheJournalAndTheCopies models what
// synchronous=NORMAL allows after a power loss: the database file is an OLDER
// image (the last commits, capture side and parse side, are gone) while the
// journal and the copies hold everything. Reopening replays the journal, the
// capture-side state is whole again, and a parse resumes from the older stored
// offsets, ending with the same records as a run that lost nothing.
func TestRolledBackIndexTailIsRebuiltFromTheJournalAndTheCopies(t *testing.T) {
	ref := testkit.New(t)
	twoPhase(ref, nil)
	ref.Parse()
	want := indexDump(t, ref)

	k := testkit.New(t)
	var old []byte
	var seqThen int64
	var parsedThen map[int64]int64
	twoPhase(k, func() {
		if err := k.Store.Barrier(); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(k.Dir, store.DBName))
		if err != nil {
			t.Fatal(err)
		}
		old, seqThen = b, k.Store.LastSeq()
		parsedThen = map[int64]int64{}
		gens, _ := k.Store.AllGenerations()
		for _, g := range gens {
			parsedThen[g.File] = g.ParseOffset
		}
	})
	dir := k.Dir
	_ = k.Store.Close()
	// The power loss: only the older database image survives next to the journal
	// and the copies.
	for _, suf := range []string{"-wal", "-shm"} {
		_ = os.Remove(filepath.Join(dir, store.DBName+suf))
	}
	if err := os.WriteFile(filepath.Join(dir, store.DBName), old, 0o600); err != nil {
		t.Fatal(err)
	}
	k2 := testkit.NewInDir(t, dir, nil)
	if k2.Store.LastSeq() <= seqThen {
		t.Fatalf("replay did not advance last_seq past the old image (%d <= %d)", k2.Store.LastSeq(), seqThen)
	}
	gens, err := k2.Store.AllGenerations()
	if err != nil || len(gens) != 4 {
		t.Fatalf("generations after replay: %d, %v", len(gens), err)
	}
	for _, g := range gens {
		st, err := os.Stat(k2.Store.CopyPath(g.File, g.Gen))
		if err != nil {
			t.Fatal(err)
		}
		if g.CopyOffset != st.Size() {
			t.Fatalf("file %d copy offset %d after replay, copy holds %d bytes", g.File, g.CopyOffset, st.Size())
		}
		if g.ParseOffset != parsedThen[g.File] {
			t.Fatalf("file %d parse offset %d, want the old image's %d (the parse tail is rolled back)", g.File, g.ParseOffset, parsedThen[g.File])
		}
	}
	k2.Parse()
	if got := indexDump(t, k2); got != want {
		t.Fatalf("records after the rolled-back tail differ from a clean run\n--- got\n%s\n--- want\n%s", got, want)
	}
}

// TestFieldNameLookupsStopAfterWarmup shows that, once the first file has
// interned its field names, parsing more files of the same shape sends no
// field_names statement at all, where it used to send one per name per line.
func TestFieldNameLookupsStopAfterWarmup(t *testing.T) {
	c := countdriver.Register("fieldnames-counting")
	k := testkit.New(t)
	k.StoreOptions = store.Options{DriverName: "fieldnames-counting"}
	k.Reopen()
	const files = 20
	for i := 0; i < files; i++ {
		body := strings.ReplaceAll(transcriptFixture, "example-session-1", fmt.Sprintf("example-session-%d", i))
		k.Add("example-proj", fmt.Sprintf("example-session-%d.jsonl", i), body)
	}
	fs := k.Count(`SELECT COUNT(*) FROM generations`)
	if fs != files {
		t.Fatalf("fixture has %d files", fs)
	}
	ids, err := k.Store.AllFiles()
	if err != nil {
		t.Fatal(err)
	}
	// Warm up on the first file.
	if _, err := k.Parser.ParseFile(ids[0].ID); err != nil {
		t.Fatal(err)
	}
	warm := k.Count(`SELECT COUNT(*) FROM records`)
	c.Reset()
	for _, f := range ids[1:] {
		if _, err := k.Parser.ParseFile(f.ID); err != nil {
			t.Fatal(err)
		}
	}
	recs := k.Count(`SELECT COUNT(*) FROM records`) - warm
	if recs < 10*(files-1) {
		t.Fatalf("only %d records parsed", recs)
	}
	lookups := c.Matching("field_names")
	t.Logf("field_names statements: %d over %d records (%.3f per record); all statements %d (%.2f per record)",
		lookups, recs, float64(lookups)/float64(recs), c.Queries(), float64(c.Queries())/float64(recs))
	if lookups != 0 {
		t.Fatalf("%d field_names statements after warmup, want 0", lookups)
	}
}

// TestFieldNameCacheSurvivesRolledBackWrites: a write that fails after
// interning field names is undone (the whole transaction, or in a bulk rebuild
// just its savepoint) and field_names ids are reused, so the cache must not
// keep the undone ids. The result must equal a build that never failed.
func TestFieldNameCacheSurvivesRolledBackWrites(t *testing.T) {
	build := func(t *testing.T, opt store.Options, fail bool) string {
		k := testkit.New(t)
		k.StoreOptions = opt
		k.Reopen()
		tr := k.Add("example-proj", "example-session-1.jsonl", transcriptFixture)
		k.Add("example-proj", "history.jsonl", historyFixture)
		files, err := k.Store.AllFiles()
		if err != nil {
			t.Fatal(err)
		}
		if fail {
			failParseState(t, k, true)
			if _, err := k.Parser.ParseFile(tr); err == nil {
				t.Fatal("the injected failure did not fail the parse")
			}
			if n := k.Count(`SELECT COUNT(*) FROM field_names`); n != 0 {
				t.Fatalf("%d field_names rows survived the rolled-back write", n)
			}
			failParseState(t, k, false)
			// A different shape of file takes the freed ids first.
			for _, f := range files {
				if f.ID != tr {
					if _, err := k.Parser.ParseFile(f.ID); err != nil {
						t.Fatal(err)
					}
				}
			}
			if _, err := k.Parser.ParseFile(tr); err != nil {
				t.Fatal(err)
			}
		} else {
			k.Parse()
		}
		if opt.BulkRebuild {
			if err := k.Store.FinishRebuild(); err != nil {
				t.Fatal(err)
			}
		}
		return fieldsDump(t, k)
	}
	for name, opt := range map[string]store.Options{
		"transaction": {},
		"savepoint":   {Rebuild: true, BulkRebuild: true, BulkRecords: 1000},
	} {
		t.Run(name, func(t *testing.T) {
			want := build(t, opt, false)
			if !strings.Contains(want, "message.usage.input_tokens") || !strings.Contains(want, "project=") {
				t.Fatalf("fixture stores no fields:\n%s", want)
			}
			if got := build(t, opt, true); got != want {
				t.Fatalf("a rolled-back write left a stale field name id\n--- got\n%s\n--- want\n%s", got, want)
			}
		})
	}
}

func TestUnknownKeysCountFirstSeenDistinctTuplesOnly(t *testing.T) {
	k := testkit.New(t)
	l := func(extra string) string {
		return `{"type":"user","uuid":"u","sessionId":"example-session-1","message":{"role":"user","content":"x"},` + extra + "}\n"
	}
	sum := func() (user, other float64) {
		counters, _, _ := k.Obs.Reg.Snapshot()
		for key, v := range counters {
			if !strings.HasPrefix(key, parser.MUnknownKeys+"{") {
				continue
			}
			switch {
			case strings.Contains(key, "type=user}"):
				user += v
			case strings.Contains(key, "type=other}"):
				other += v
			}
		}
		return
	}
	// 500 lines repeating one unknown key: one new distinct tuple.
	f := k.Add("example-proj", "example-session-1.jsonl", strings.Repeat(l(`"futureKey":1`), 500))
	k.Parse()
	if u, _ := sum(); u != 1 {
		t.Fatalf("500 occurrences of one key counted %v, want 1", u)
	}
	// The same key again in a later batch adds nothing, but the stored count grows.
	k.Append(f, strings.Repeat(l(`"futureKey":2`), 50))
	k.Parse()
	if u, _ := sum(); u != 1 {
		t.Fatalf("a repeated key moved the counter to %v", u)
	}
	if n := k.Count(`SELECT count FROM unknown_keys_total WHERE path='futureKey'`); n != 550 {
		t.Fatalf("stored occurrences %d, want 550", n)
	}
	// A new key counts once; a record type outside the known set goes to other.
	k.Append(f, l(`"secondKey":1`)+`{"type":"brand-new-kind","uuid":"z","sessionId":"example-session-1","novel":1}`+"\n")
	k.Parse()
	u, o := sum()
	if u != 2 || o != 1 {
		t.Fatalf("user %v other %v, want 2 and 1", u, o)
	}
}

// On the real clock the six steps partition ParseAll: other is the wall time
// less the five measured steps, and it stays a small share of a fixture rebuild.
func TestStepsPartitionParseAll(t *testing.T) {
	// 4 files x 150 repeats is tied to the two timing ratios below (steps >= 90%
	// of wall, other < 15%): both are shares of a real-clock run, so the run must
	// be long enough for the fixed per-parse overhead (outside the five measured
	// steps) to stay a small share. Kept as is (measured 0.37 s plain, 3.51 s
	// -race): a shorter run raises the unmeasured share and makes the ratios
	// flaky, so no smaller value was justified.
	s, wall, _, _ := rebuildKit(t, 4, 150, nil)
	var sum int64
	for i := range s.StepNS {
		sum += s.StepNS[i]
	}
	if sum > wall.Nanoseconds() || float64(sum) < 0.9*float64(wall) {
		t.Fatalf("steps sum to %v, ParseAll took %v", time.Duration(sum), wall)
	}
	other := float64(s.StepNS[store.StepOther]) / float64(sum)
	if other >= 0.15 {
		t.Fatalf("other is %.1f%% of the parse (steps %v)", 100*other, s.StepNS)
	}
}

// ParseTail has no json.Valid pre-check: an append source's Parse rejects
// invalid JSON itself, and the tail is then left alone (false, nil).
func TestParseTailLeavesInvalidTailAlone(t *testing.T) {
	for _, tc := range []struct{ name, file, tail string }{
		{"transcript torn", "example-session-1.jsonl", `{"type":"user","uuid":"u1","sessionId":"example-session-1","mess`},
		{"transcript trailing junk", "example-session-1.jsonl", `{"type":"user","uuid":"u1","sessionId":"example-session-1"} x`},
		{"transcript wrong type", "example-session-1.jsonl", `{"type":"user","isSidechain":"yes"}`},
		{"transcript not an object", "example-session-1.jsonl", `[1,2`},
		{"history torn", "history.jsonl", `{"display":"hi","timestamp":17`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			k := testkit.New(t)
			id := k.Add("example-proj", tc.file, "")
			k.Append(id, tc.tail)
			ok, err := k.Parser.ParseTail(id, 1)
			if err != nil || ok {
				t.Fatalf("ParseTail = %v, %v; want false, nil", ok, err)
			}
			if n := k.Count(`SELECT COUNT(*) FROM records`); n != 0 {
				t.Fatalf("%d records stored for an invalid tail", n)
			}
		})
	}
}

// twoPhase adds four files and parses them (phase one, then afterOne), then
// grows each file over two rounds with a parse after each (phase two).
func twoPhase(k *testkit.Kit, afterOne func()) {
	ids := make([]int64, 4)
	for f := range ids {
		ids[f] = k.Add("example-proj", fmt.Sprintf("example-session-%d.jsonl", f), crashLine(f, 0, 0))
		k.Parser.Notify(ids[f])
	}
	if err := k.Parser.Drain(); err != nil {
		k.T.Fatal(err)
	}
	if afterOne != nil {
		afterOne()
	}
	for r := 1; r <= 2; r++ {
		for f, id := range ids {
			k.Append(id, crashLine(f, r, 1)+crashLine(f, r, 2))
			k.Parser.Notify(id)
		}
		if err := k.Parser.Drain(); err != nil {
			k.T.Fatal(err)
		}
	}
}

const historyFixture = `{"project=":"fix the example bug","timestamp":1761768000000,"project":"/example/work","sessionId":"example-session-1"}` + "\n" +
	`{"project=":"second prompt","timestamp":1761768001000,"project":"/example/work"}` + "\n"

// fieldsDump lists every stored field as record identity, name and value,
// sorted by name, independent of the ids the names were given.
func fieldsDump(t *testing.T, k *testkit.Kit) string {
	t.Helper()
	rows, err := k.Store.Read().QueryContext(context.Background(), `
SELECT r.file_id, r.gen, r.off, r.item, fn.name, COALESCE(f.s,''), COALESCE(f.n,''), COALESCE(f.f,'')
FROM fields f JOIN records r ON r.id=f.rec_id JOIN field_names fn ON fn.id=f.name_id
ORDER BY r.file_id, r.gen, r.off, r.item, fn.name`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var b strings.Builder
	for rows.Next() {
		var f, g, off, item int64
		var name, s, n, fl string
		if err := rows.Scan(&f, &g, &off, &item, &name, &s, &n, &fl); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "%d %d %d %d %s=%s/%s/%s\n", f, g, off, item, name, s, n, fl)
	}
	return b.String()
}

// failParseState makes the next parse_state upsert abort, so a parse fails
// AFTER its inserts interned new field names.
func failParseState(t *testing.T, k *testkit.Kit, on bool) {
	t.Helper()
	err := k.Store.WithWrite("", func(tx *sql.Tx) error {
		q := `DROP TRIGGER IF EXISTS fail_parse_state`
		if on {
			q = `CREATE TRIGGER fail_parse_state BEFORE INSERT ON parse_state BEGIN SELECT RAISE(ABORT, 'injected'); END`
		}
		_, err := tx.ExecContext(context.Background(), q)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// indexDump is everything a query can see, independent of record ids and
// commit grouping: records, their fields and texts, and an FTS5 hit set.
func indexDump(t *testing.T, k *testkit.Kit) string {
	t.Helper()
	var b strings.Builder
	rows, err := k.Store.Read().QueryContext(context.Background(), `
SELECT r.file_id, r.gen, r.off, r.item, r.type, r.session, r.time_ns,
  COALESCE((SELECT group_concat(fn.name||'='||COALESCE(f.s,'')||'/'||COALESCE(f.n,'')||'/'||COALESCE(f.f,''), ';')
    FROM fields f JOIN field_names fn ON fn.id=f.name_id WHERE f.rec_id=r.id ORDER BY fn.name), ''),
  COALESCE((SELECT group_concat(t.field||':'||t.kind, ';') FROM texts t WHERE t.rec_id=r.id ORDER BY t.id), '')
FROM records r ORDER BY r.file_id, r.gen, r.off, r.item`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var f, g, off, item, tm int64
		var typ, sess, flds, txts string
		if err := rows.Scan(&f, &g, &off, &item, &typ, &sess, &tm, &flds, &txts); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "%d %d %d %d %s %s %d [%s] [%s]\n", f, g, off, item, typ, sess, tm, flds, txts)
	}
	for _, q := range []string{
		`SELECT COUNT(*) FROM fts_word WHERE fts_word MATCH 'registry'`,
		`SELECT COUNT(*) FROM fts_word WHERE fts_word MATCH 'words'`,
		`SELECT COUNT(*) FROM fts_tri WHERE fts_tri MATCH 'done'`,
		`SELECT COUNT(*) FROM bad_lines`,
		`SELECT COUNT(*) FROM unknown_keys`,
		`SELECT COUNT(*) FROM unknown_keys_total`,
		`SELECT COALESCE(SUM(count),0) FROM unknown_keys_total`,
	} {
		fmt.Fprintf(&b, "%s -> %d\n", q, k.Count(q))
	}
	return b.String()
}

// schemaAndPlans is the sorted sqlite_master (type, name, tbl_name, sql) and the
// query plan of one query per secondary index, so two builds compare equal only
// when they have the same objects and the planner picks the same indexes.
func schemaAndPlans(t *testing.T, k *testkit.Kit) string {
	t.Helper()
	db := k.Store.Read()
	var out []string
	rows, err := db.QueryContext(context.Background(), `SELECT type||' '||name||' '||tbl_name||' '||COALESCE(sql,'') FROM sqlite_master`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	_ = rows.Close()
	sort.Strings(out)
	for _, q := range []string{
		`SELECT id FROM records WHERE session='s'`,
		`SELECT id FROM records WHERE time_ns>5`,
		`SELECT id FROM records WHERE type='text'`,
		`SELECT id FROM records WHERE file_id=1 AND gen=1 AND off=0 AND item=0`,
		`SELECT rec_id FROM fields WHERE name_id=1 AND n>3`,
		`SELECT id FROM texts WHERE rec_id=1`,
	} {
		prows, err := db.QueryContext(context.Background(), `EXPLAIN QUERY PLAN `+q)
		if err != nil {
			t.Fatal(err)
		}
		for prows.Next() {
			var id, parent, notused int
			var detail string
			if err := prows.Scan(&id, &parent, &notused, &detail); err != nil {
				t.Fatal(err)
			}
			out = append(out, "plan "+q+" -> "+detail)
		}
		_ = prows.Close()
	}
	return strings.Join(out, "\n")
}
