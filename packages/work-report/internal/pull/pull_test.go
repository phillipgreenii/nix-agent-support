package pull_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/work-report/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/work-report/internal/pgconn/fake"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/work-report/internal/pull"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/work-report/internal/rangespec"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/work-report/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/work-report/internal/telemetry"

	_ "modernc.org/sqlite"
)

var (
	t0  = time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
	t1  = time.Date(2026, 3, 3, 0, 0, 0, 0, time.UTC)
	now = time.Date(2026, 3, 3, 8, 0, 0, 0, time.UTC)
	rng = rangespec.Range{Since: t0, Before: t1}
)

// conn is the pg-connector runner handed to the code under test: the
// in-process fake of the latest conn.Use, the real exec runner otherwise.
var conn = &fake.Switch{}

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type env struct {
	deps     pull.Deps
	stateDir string
	st       *store.Store
}

func newEnv(t *testing.T, cfg config.Config) *env {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	state := filepath.Join(dir, "state")
	return &env{
		deps:     pull.Deps{Cfg: cfg, Store: st, Conn: conn, Log: telemetry.New(state)},
		stateDir: state,
		st:       st,
	}
}

func listRoute(stdout string, exit int) fake.Route {
	return fake.Route{Match: []string{"activity", "list"}, Stdout: stdout, Exit: exit}
}

func run(t *testing.T, e *env, o pull.Opts) pull.Result {
	t.Helper()
	if o.Now.IsZero() {
		o.Now = now
	}
	if o.Range == (rangespec.Range{}) {
		o.Range = rng
	}
	res, err := pull.Run(context.Background(), e.deps, o)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func rowsBySource(res pull.Result) map[string]pull.OutcomeRow {
	m := map[string]pull.OutcomeRow{}
	for _, r := range res.Rows {
		m[r.Source] = r
	}
	return m
}

func queryAll(t *testing.T, st *store.Store) []store.Entry {
	t.Helper()
	es, err := st.Query(context.Background(), store.Filter{OpenStart: true})
	if err != nil {
		t.Fatal(err)
	}
	return es
}

func TestMixedOutcomes(t *testing.T) {
	cfg := config.Config{Sources: map[string]config.SourceCfg{
		"backend-ok": {Enable: true, Labels: []string{"team:example"}},
	}}
	e := newEnv(t, cfg)
	conn.Use(t, listRoute(fixture(t, "mixed.json"), 2))

	res := run(t, e, pull.Opts{})
	rows := rowsBySource(res)

	ok := rows["backend-ok"]
	if ok.Status != pull.StatusSucceeded || ok.Count != 2 || ok.Rejected != 1 || ok.Unchanged != 0 {
		t.Errorf("backend-ok = %+v; want succeeded, 2 stored, 1 rejected", ok)
	}
	deg := rows["backend-degraded"]
	if deg.Status != pull.StatusDegraded || deg.Reason != "upstream timed out" || deg.Count != 1 {
		t.Errorf("backend-degraded = %+v; want degraded with the source's reason and its item stored", deg)
	}
	tr := rows["backend-trunc"]
	if tr.Status != pull.StatusDegraded || tr.Reason != "truncated: re-pull a narrower range" || !tr.Truncated || tr.Count != 1 {
		t.Errorf("backend-trunc = %+v; want degraded/truncated with its item stored", tr)
	}
	na := rows["backend-na"]
	if na.Status != pull.StatusDisabled || na.Reason != "not applicable: no credential" || na.Count != 0 {
		t.Errorf("backend-na = %+v; want disabled, not applicable", na)
	}
	if res.CouldNotRun {
		t.Error("CouldNotRun must be false when pg-connector answered")
	}
	// the fake exits 2; the code comes from the rows (2 degraded of 3 attempted).
	if got := res.ExitCode(); got != 2 {
		t.Errorf("ExitCode = %d; want 2", got)
	}

	entries := queryAll(t, e.st)
	if len(entries) != 4 {
		t.Fatalf("stored %d entries; want 4 (the invalid item is rejected, the rest stored)", len(entries))
	}
	byID := map[string]store.Entry{}
	for _, en := range entries {
		byID[en.ID] = en
	}
	one, found := byID["backend-ok:item-1"]
	if !found {
		t.Fatalf("missing backend-ok:item-1 in %v", entries)
	}
	if one.ExternalID != "example/repo#1" || one.SourceID != "backend-ok" || one.Type != "pr.merged" ||
		one.Summary != "Merged example change one" || one.URL != "https://example.test/pr/1" {
		t.Errorf("mapped entry = %+v", one)
	}
	if want := time.Date(2026, 3, 2, 15, 30, 0, 0, time.UTC); !one.OccurredAt.Equal(want) || one.OccurredAt.Location() != time.UTC {
		t.Errorf("occurred_at = %v; want %v in UTC", one.OccurredAt, want)
	}
	wantLabels := []string{"branch:main", "kind:pr.merged", "repo:example/repo", "team:example"}
	if !reflect.DeepEqual(one.Labels, wantLabels) {
		t.Errorf("labels = %v; want %v", one.Labels, wantLabels)
	}
	var fields map[string]any
	if err := json.Unmarshal(one.Fields, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["title"] != "one" || fields["entity_type"] != "pr" || fields["approximate"] != false ||
		fields["as_of"] != "2026-03-02T20:00:00Z" || fields["stale"] != false {
		t.Errorf("fields = %v", fields)
	}
	two := byID["backend-ok:item-2"]
	var f2 map[string]any
	_ = json.Unmarshal(two.Fields, &f2)
	if f2["approximate"] != true {
		t.Errorf("approximate must be carried into fields: %v", f2)
	}
	if _, bad := byID["backend-ok:item-bad"]; bad {
		t.Error("the schema-invalid item must not be stored")
	}

	// one pull row per source persisted, one log line per source written.
	st, err := e.st.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Sources) != 4 {
		t.Errorf("status lists %d sources; want 4 (one pull row each)", len(st.Sources))
	}
	logBytes, err := os.ReadFile(filepath.Join(e.stateDir, "log", "pull.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(strings.Split(strings.TrimSpace(string(logBytes)), "\n")); n != 4 {
		t.Errorf("pull.jsonl has %d lines; want 4", n)
	}
}

func TestSecondPullAppendsNothingEvenWithNewerAsOfAndStale(t *testing.T) {
	e := newEnv(t, config.Config{})
	rec := conn.Use(t, listRoute(fixture(t, "mixed.json"), 0))
	first := run(t, e, pull.Opts{})
	before := len(queryAll(t, e.st))

	// the same items re-observed with a later as_of, flipped stale, a different
	// offset spelling of the same instant and reordered labels.
	conn.Use(t, listRoute(fixture(t, "mixed_reobserved.json"), 0))
	second := run(t, e, pull.Opts{Now: now.Add(time.Hour)})

	if after := len(queryAll(t, e.st)); after != before {
		t.Errorf("store grew from %d to %d on a re-observation", before, after)
	}
	for _, name := range []string{"backend-ok", "backend-degraded", "backend-trunc"} {
		r := rowsBySource(second)[name]
		f := rowsBySource(first)[name]
		if r.Count != 0 || r.Unchanged != f.Count {
			t.Errorf("%s second pull = %+v; want count 0 and %d unchanged", name, r, f.Count)
		}
	}
	if r := rowsBySource(second)["backend-ok"]; r.Rejected != 0 {
		t.Errorf("the second fixture has no invalid item, rejected = %d", r.Rejected)
	}
	_ = rec
}

func TestChangedContentIsAppendedAsNewVersion(t *testing.T) {
	e := newEnv(t, config.Config{})
	conn.Use(t, listRoute(fixture(t, "mixed.json"), 0))
	run(t, e, pull.Opts{})
	before := len(queryAll(t, e.st))

	changed := strings.Replace(fixture(t, "mixed.json"), "Merged example change one", "Merged example change ONE", 1)
	conn.Use(t, listRoute(changed, 0))
	res := run(t, e, pull.Opts{})
	if r := rowsBySource(res)["backend-ok"]; r.Count != 1 || r.Unchanged != 1 {
		t.Errorf("backend-ok = %+v; want 1 superseding entry and 1 unchanged", r)
	}
	if after := len(queryAll(t, e.st)); after != before {
		t.Errorf("latest-wins reads must still show one row per id: %d -> %d", before, after)
	}
}

func TestExitCodesComeFromOwnRowsNotConnectorExit(t *testing.T) {
	doc := func(statuses ...string) string {
		var rows []string
		for i, s := range statuses {
			rows = append(rows, `{"source":"b`+string(rune('0'+i))+`","status":"`+s+`","count":0,"reason":"r"}`)
		}
		return `{"sources":[` + strings.Join(rows, ",") + `],"items":[]}`
	}
	cases := []struct {
		name     string
		stdout   string
		fakeExit int
		want     int
	}{
		{"all succeeded, fake says 3", doc("succeeded", "succeeded"), 3, 0},
		{"one degraded, fake says 0", doc("succeeded", "degraded"), 0, 2},
		{"all degraded, fake says 0", doc("degraded", "degraded"), 0, 3},
		{"disabled is not attempted", doc("succeeded", "disabled"), 3, 0},
		{"only disabled", doc("disabled"), 3, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, config.Config{})
			conn.Use(t, listRoute(c.stdout, c.fakeExit))
			if got := run(t, e, pull.Opts{}).ExitCode(); got != c.want {
				t.Errorf("ExitCode = %d; want %d", got, c.want)
			}
		})
	}
}

func TestAbsentConnectorDegradesEverySourceAndWritesOnlyPullRows(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	cfg := config.Config{Sources: map[string]config.SourceCfg{
		"backend-a": {Enable: true},
		"backend-b": {Enable: true},
		"backend-c": {Enable: false},
	}}
	e := newEnv(t, cfg)
	res := run(t, e, pull.Opts{})

	if !res.CouldNotRun {
		t.Error("CouldNotRun must be true")
	}
	rows := rowsBySource(res)
	for _, n := range []string{"backend-a", "backend-b"} {
		if r := rows[n]; r.Status != pull.StatusDegraded || !strings.Contains(r.Reason, "pg-connector could not be run") {
			t.Errorf("%s = %+v; want degraded with the exec reason", n, r)
		}
	}
	if rows["backend-c"].Status != pull.StatusDisabled {
		t.Errorf("a config-disabled source stays disabled: %+v", rows["backend-c"])
	}
	if got := res.ExitCode(); got != 3 {
		t.Errorf("ExitCode = %d; want 3", got)
	}
	if n := len(queryAll(t, e.st)); n != 0 {
		t.Errorf("%d entries written; want only pull rows", n)
	}
	st, _ := e.st.Status(context.Background())
	if len(st.Sources) != 3 {
		t.Errorf("want one pull row per source, status lists %d", len(st.Sources))
	}
}

func TestAbsentConnectorWithNoKnownSourceNamesPGConnector(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	e := newEnv(t, config.Config{})
	res := run(t, e, pull.Opts{})
	if len(res.Rows) != 1 || res.Rows[0].Source != "pg-connector" || res.Rows[0].Status != pull.StatusDegraded || !res.CouldNotRun {
		t.Errorf("res = %+v; want one degraded pg-connector row", res)
	}
	if res.ExitCode() != 3 {
		t.Errorf("ExitCode = %d; want 3", res.ExitCode())
	}
}

func TestAbsentConnectorWithPinnedSources(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	e := newEnv(t, config.Config{})
	res := run(t, e, pull.Opts{Sources: []string{"backend-a", "backend-b"}})
	if len(res.Rows) != 2 || !res.CouldNotRun || res.ExitCode() != 3 {
		t.Errorf("res = %+v exit=%d", res, res.ExitCode())
	}
}

func TestCrashWithNoJSONDegradesEverySource(t *testing.T) {
	for _, stdout := range []string{"", "panic: something went wrong\n", "{not json"} {
		cfg := config.Config{Sources: map[string]config.SourceCfg{"backend-a": {Enable: true}}}
		e := newEnv(t, cfg)
		conn.Use(t, listRoute(stdout, 1))
		res := run(t, e, pull.Opts{})
		if !res.CouldNotRun || res.ExitCode() != 3 {
			t.Errorf("stdout %q: res = %+v", stdout, res)
			continue
		}
		r := res.Rows[0]
		if r.Status != pull.StatusDegraded || !strings.Contains(r.Reason, "exited 1") || !strings.Contains(r.Reason, "simulated failure") {
			t.Errorf("stdout %q: reason %q lacks the exit code and stderr excerpt", stdout, r.Reason)
		}
		if n := len(queryAll(t, e.st)); n != 0 {
			t.Errorf("stdout %q: %d entries written", stdout, n)
		}
	}
}

func TestDisabledSourceStoresNothing(t *testing.T) {
	cfg := config.Config{Sources: map[string]config.SourceCfg{
		"backend-ok": {Enable: false},
	}}
	t.Run("fan-out discards its items", func(t *testing.T) {
		e := newEnv(t, cfg)
		conn.Use(t, listRoute(fixture(t, "mixed.json"), 0))
		res := run(t, e, pull.Opts{})
		r := rowsBySource(res)["backend-ok"]
		if r.Status != pull.StatusDisabled || r.Reason != "disabled by configuration" || r.Count != 0 {
			t.Errorf("backend-ok = %+v", r)
		}
		for _, en := range queryAll(t, e.st) {
			if en.SourceID == "backend-ok" {
				t.Errorf("stored an entry of a disabled source: %+v", en)
			}
		}
		st, _ := e.st.Status(context.Background())
		found := false
		for _, s := range st.Sources {
			if s.Source == "backend-ok" && s.LastStatus == pull.StatusDisabled {
				found = true
			}
		}
		if !found {
			t.Error("a pull row must be persisted for the disabled source")
		}
	})
	t.Run("pinned is never invoked", func(t *testing.T) {
		e := newEnv(t, cfg)
		rec := conn.Use(t, listRoute(fixture(t, "mixed.json"), 0))
		res := run(t, e, pull.Opts{Sources: []string{"backend-ok"}})
		if len(rec.Calls()) != 0 {
			t.Errorf("pg-connector was invoked for a disabled pinned source: %v", rec.Calls())
		}
		if len(res.Rows) != 1 || res.Rows[0].Status != pull.StatusDisabled || res.ExitCode() != 0 {
			t.Errorf("res = %+v", res)
		}
		if n := len(queryAll(t, e.st)); n != 0 {
			t.Errorf("%d entries stored", n)
		}
	})
}

func TestArgvShapes(t *testing.T) {
	since, before := "2026-03-02T00:00:00Z", "2026-03-03T00:00:00Z"
	empty := `{"sources":[],"items":[]}`

	t.Run("fan-out is one call", func(t *testing.T) {
		e := newEnv(t, config.Config{})
		rec := conn.Use(t, listRoute(empty, 0))
		run(t, e, pull.Opts{})
		want := [][]string{{"activity", "list", "--since", since, "--before", before, "--output", "json"}}
		if got := rec.Calls(); !reflect.DeepEqual(got, want) {
			t.Errorf("calls = %q; want %q", got, want)
		}
	})
	t.Run("one --backend call per pinned source", func(t *testing.T) {
		e := newEnv(t, config.Config{})
		rec := conn.Use(t, listRoute(`{"sources":[{"source":"backend-a","status":"succeeded"}],"items":[]}`, 0))
		res := run(t, e, pull.Opts{Sources: []string{"backend-a", "backend-b", "backend-a"}})
		want := [][]string{
			{"activity", "list", "--since", since, "--before", before, "--backend", "backend-a", "--output", "json"},
			{"activity", "list", "--since", since, "--before", before, "--backend", "backend-b", "--output", "json"},
		}
		if got := rec.Calls(); !reflect.DeepEqual(got, want) {
			t.Errorf("calls = %q; want %q", got, want)
		}
		// the fake answers backend-b with no row for it: that is degraded, not silent.
		if r := rowsBySource(res)["backend-b"]; r.Status != pull.StatusDegraded {
			t.Errorf("backend-b = %+v; want degraded", r)
		}
	})
	t.Run("open-ended range omits --since", func(t *testing.T) {
		e := newEnv(t, config.Config{})
		rec := conn.Use(t, listRoute(empty, 0))
		run(t, e, pull.Opts{Range: rangespec.Range{Before: t1, OpenStart: true}})
		want := [][]string{{"activity", "list", "--before", before, "--output", "json"}}
		if got := rec.Calls(); !reflect.DeepEqual(got, want) {
			t.Errorf("calls = %q; want %q", got, want)
		}
	})
	t.Run("--before is an instant with offset", func(t *testing.T) {
		e := newEnv(t, config.Config{})
		rec := conn.Use(t, listRoute(empty, 0))
		cst := time.FixedZone("CST", -6*3600)
		run(t, e, pull.Opts{Range: rangespec.Range{Since: t0.In(cst), Before: t1.In(cst)}})
		c := rec.Calls()[0]
		if c[3] != "2026-03-01T18:00:00-06:00" || c[5] != "2026-03-02T18:00:00-06:00" {
			t.Errorf("argv = %q; want RFC3339 instants with offset", c)
		}
	})
}

func TestBackfillTwiceAppendsNothingSecondTime(t *testing.T) {
	e := newEnv(t, config.Config{})
	conn.Use(t, listRoute(fixture(t, "wide.json"), 0))
	wide := rangespec.Range{Since: time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC), Before: t1}

	first := run(t, e, pull.Opts{Range: wide})
	if r := first.Rows[0]; r.Status != pull.StatusSucceeded || r.Count != 84 || r.Unchanged != 0 {
		t.Errorf("first = %+v; want 84 stored", r)
	}
	second := run(t, e, pull.Opts{Range: wide})
	if r := second.Rows[0]; r.Count != 0 || r.Unchanged != 84 {
		t.Errorf("second = %+v; want nothing appended, 84 unchanged", r)
	}
	if n := len(queryAll(t, e.st)); n != 84 {
		t.Errorf("store holds %d entries; want 84 with no duplicates", n)
	}
}

func TestSchemaInvalidItems(t *testing.T) {
	item := func(mut string) string {
		base := map[string]any{
			"id": "x", "kind": "commit", "entity_type": "commit", "entity_id": "e",
			"occurred_at": "2026-03-02T10:00:00Z", "summary": "s", "fields": map[string]any{},
		}
		var m map[string]any
		_ = json.Unmarshal([]byte(mut), &m)
		for k, v := range m {
			if v == nil {
				delete(base, k)
			} else {
				base[k] = v
			}
		}
		b, _ := json.Marshal(base)
		return string(b)
	}
	cases := map[string]string{
		"missing id":          `{"id":null}`,
		"empty kind":          `{"kind":""}`,
		"missing entity_id":   `{"entity_id":null}`,
		"missing occurred_at": `{"occurred_at":null}`,
		"unparseable time":    `{"occurred_at":"yesterday"}`,
		"missing summary":     `{"summary":null}`,
		"fields missing":      `{"fields":null}`,
		"fields is an array":  `{"fields":[1]}`,
		"fields is a string":  `{"fields":"x"}`,
		"wrong type":          `{"id":7}`,
	}
	for name, mut := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, config.Config{})
			doc := `{"sources":[{"source":"b","status":"succeeded","count":2}],"items":[` +
				`{"source":"b","item":` + item(mut) + `},` +
				`{"source":"b","item":` + item(`{"id":"good"}`) + `}]}`
			conn.Use(t, listRoute(doc, 0))
			res := run(t, e, pull.Opts{})
			r := res.Rows[0]
			if r.Status != pull.StatusSucceeded || r.Rejected != 1 || r.Count != 1 {
				t.Errorf("row = %+v; want succeeded, 1 rejected, 1 stored", r)
			}
		})
	}
	t.Run("an item that is not an object", func(t *testing.T) {
		e := newEnv(t, config.Config{})
		doc := `{"sources":[{"source":"b","status":"succeeded"}],"items":[{"source":"b","item":"nope"},{"source":"b","item":null}]}`
		conn.Use(t, listRoute(doc, 0))
		if r := run(t, e, pull.Opts{}).Rows[0]; r.Rejected != 2 || r.Status != pull.StatusSucceeded {
			t.Errorf("row = %+v", r)
		}
	})
}

// holdWriteLock keeps a write transaction open on path until the test ends.
func holdWriteLock(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?_txlock=immediate&_pragma=journal_mode(WAL)&_pragma=busy_timeout(100)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatalf("take write lock: %v", err)
	}
	if _, err := tx.ExecContext(context.Background(), `CREATE TABLE IF NOT EXISTS lock_holder (x INTEGER)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(); _ = db.Close() })
}

func TestLockedStoreDegradesTheWholePull(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.db")
	st, err := store.Open(path, store.WithBusyTimeout(100*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	holdWriteLock(t, path)

	deps := pull.Deps{Cfg: config.Config{}, Store: st, Conn: conn, Log: telemetry.New(filepath.Join(dir, "state"))}
	conn.Use(t, listRoute(fixture(t, "mixed.json"), 0))
	res, err := pull.Run(context.Background(), deps, pull.Opts{Range: rng, Now: now}) // waits out the (shortened) busy timeout
	if err != nil {
		t.Fatal(err)
	}
	if !res.CouldNotRun {
		t.Error("CouldNotRun must be true on a store lock")
	}
	for _, r := range res.Rows {
		switch r.Status {
		case pull.StatusDisabled:
		case pull.StatusDegraded:
			if !strings.Contains(r.Reason, "store locked") {
				t.Errorf("row %+v: reason must name the lock", r)
			}
		default:
			t.Errorf("row %+v must be degraded by the lock", r)
		}
	}
	if got := res.ExitCode(); got != 3 {
		t.Errorf("ExitCode = %d; want 3", got)
	}
}

func TestUnavailableMirrorsAFailedRun(t *testing.T) {
	cfg := config.Config{Sources: map[string]config.SourceCfg{
		"backend-a": {Enable: true}, "backend-b": {Enable: false},
	}}
	state := t.TempDir()
	d := pull.Deps{Cfg: cfg, Log: telemetry.New(state)}
	res := pull.Unavailable(d, pull.Opts{Range: rng, Now: now}, "store locked: test")
	if !res.CouldNotRun || res.ExitCode() != 3 {
		t.Fatalf("res = %+v", res)
	}
	rows := rowsBySource(res)
	if rows["backend-a"].Status != pull.StatusDegraded || rows["backend-a"].Reason != "store locked: test" ||
		rows["backend-b"].Status != pull.StatusDisabled {
		t.Errorf("rows = %+v", rows)
	}
	if _, err := os.Stat(filepath.Join(state, "log", "pull.jsonl")); err != nil {
		t.Errorf("a log line per source is still written: %v", err)
	}

	res = pull.Unavailable(d, pull.Opts{Range: rng, Now: now, Sources: []string{"backend-a", "backend-b"}}, "r")
	if len(res.Rows) != 2 || res.Rows[1].Status != pull.StatusDisabled {
		t.Errorf("pinned = %+v", res)
	}
}

func TestTelemetryFailureDoesNotFailThePull(t *testing.T) {
	e := newEnv(t, config.Config{})
	// a regular file where the state dir should be makes every log write fail.
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	e.deps.Log = telemetry.New(blocker)
	conn.Use(t, listRoute(fixture(t, "mixed.json"), 0))
	if res := run(t, e, pull.Opts{}); res.ExitCode() != 2 || len(queryAll(t, e.st)) != 4 {
		t.Errorf("pull must proceed despite log failures: %+v", res)
	}
}

// ---- deadline retry (bead pg2-frp7e) ----

// The failure texts below are what a degraded sources[] row carries today:
// the backend's own structured deadline error, and the umbrella's backstop
// when it had to kill a backend that could not even report.
const (
	backendDeadline = `scriptout: unavailable: deadline exceeded after 1m0.02s (limit 1m0s) in op=list_activity args={"since":"2026-03-02T00:00:00Z"}: signal: killed`
	umbrellaKill    = `scriptout: pg-connector-activity-git: op=list_activity elapsed=1m5.001s (umbrella deadline 1m5s exceeded; backend killed) args={"since":"x"}: signal: killed`
	exitStatusOne   = `scriptout: pg-connector-pr-github: op=list_activity elapsed=2.1s: exit status 1 (stderr: boom)`
)

// scriptedConn is a hermetic pgconn.Runner: answers[source] is consumed one
// reply per call that names the source ("" is the single fan-out call), and
// every argv is recorded.
type scriptedConn struct {
	answers map[string][]string
	calls   [][]string
}

func (c *scriptedConn) Run(_ context.Context, args ...string) ([]byte, int, error) {
	c.calls = append(c.calls, append([]string(nil), args...))
	backend := ""
	for i, a := range args {
		if a == "--backend" && i+1 < len(args) {
			backend = args[i+1]
		}
	}
	replies := c.answers[backend]
	if len(replies) == 0 {
		return nil, 0, errors.New("scriptedConn: no reply left for backend " + strconv.Quote(backend))
	}
	c.answers[backend] = replies[1:]
	return []byte(replies[0]), 0, nil
}

// backends lists the --backend of every recorded call ("" for the fan-out).
func (c *scriptedConn) backends() []string {
	var out []string
	for _, a := range c.calls {
		b := ""
		for i, x := range a {
			if x == "--backend" && i+1 < len(a) {
				b = a[i+1]
			}
		}
		out = append(out, b)
	}
	return out
}

func srcRow(source, status, reason string) string {
	b, _ := json.Marshal(map[string]any{"source": source, "status": status, "count": 0, "reason": reason})
	return string(b)
}

func goodItem(source, id string) string {
	b, _ := json.Marshal(map[string]any{"source": source, "item": map[string]any{
		"id": id, "kind": "commit", "entity_type": "commit", "entity_id": "e-" + id,
		"occurred_at": "2026-03-02T10:00:00Z", "summary": "s " + id, "fields": map[string]any{},
	}})
	return string(b)
}

func listDoc(rows []string, items ...string) string {
	return `{"sources":[` + strings.Join(rows, ",") + `],"items":[` + strings.Join(items, ",") + `]}`
}

type sleepRecorder struct{ waits []time.Duration }

func (s *sleepRecorder) sleep(_ context.Context, d time.Duration) error {
	s.waits = append(s.waits, d)
	return nil
}

func retryEnv(t *testing.T, conn *scriptedConn) (*env, *sleepRecorder) {
	t.Helper()
	e := newEnv(t, config.Config{})
	rec := &sleepRecorder{}
	e.deps.Conn = conn
	e.deps.Sleep = rec.sleep
	return e, rec
}

func logLines(t *testing.T, e *env) []map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(e.stateDir, "log", "pull.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

func linesFor(lines []map[string]any, source string) []map[string]any {
	var out []map[string]any
	for _, l := range lines {
		if l["source"] == source {
			out = append(out, l)
		}
	}
	return out
}

func TestDeadlineDegradedSourceRecoversOnRetry(t *testing.T) {
	conn := &scriptedConn{answers: map[string][]string{
		"": {listDoc([]string{
			srcRow("src-ok", "succeeded", ""),
			srcRow("src-slow", "degraded", backendDeadline),
			srcRow("src-broken", "degraded", exitStatusOne),
		}, goodItem("src-ok", "a"))},
		"src-slow": {listDoc([]string{srcRow("src-slow", "succeeded", "")}, goodItem("src-slow", "b"))},
	}}
	e, sl := retryEnv(t, conn)

	res := run(t, e, pull.Opts{})

	if got, want := conn.backends(), []string{"", "src-slow"}; !reflect.DeepEqual(got, want) {
		t.Errorf("invocations = %q; want the fan-out then only the degraded deadline source %q", got, want)
	}
	wantRetry := []string{"activity", "list", "--since", "2026-03-02T00:00:00Z", "--before", "2026-03-03T00:00:00Z", "--backend", "src-slow", "--output", "json"}
	if len(conn.calls) < 2 || !reflect.DeepEqual(conn.calls[1], wantRetry) {
		t.Errorf("calls = %q; want the retry to repeat the range pinned to the source: %q", conn.calls, wantRetry)
	}
	if len(sl.waits) != 1 || sl.waits[0] != pull.DefaultRetryWait {
		t.Errorf("waits = %v; want exactly one wait of the default %v", sl.waits, pull.DefaultRetryWait)
	}

	var order []string
	for _, r := range res.Rows {
		order = append(order, r.Source)
	}
	if want := []string{"src-ok", "src-slow", "src-broken"}; !reflect.DeepEqual(order, want) {
		t.Errorf("row order = %q; want the fan-out's order %q", order, want)
	}
	rows := rowsBySource(res)
	if r := rows["src-slow"]; r.Status != pull.StatusSucceeded || r.Count != 1 || r.Reason != "" {
		t.Errorf("src-slow = %+v; want succeeded with the retry's entry stored", r)
	}
	if r := rows["src-broken"]; r.Status != pull.StatusDegraded || r.Reason != exitStatusOne {
		t.Errorf("src-broken = %+v; want it degraded exactly as before", r)
	}
	if got := res.ExitCode(); got != 2 {
		t.Errorf("ExitCode = %d; want 2 (only src-broken is degraded)", got)
	}
	if n := len(queryAll(t, e.st)); n != 2 {
		t.Errorf("stored %d entries; want 2 (src-ok and the recovered src-slow)", n)
	}

	// a recovered source never emits a degraded row: one pull row, one log line.
	st, err := e.st.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range st.Sources {
		if s.Source == "src-slow" && s.LastStatus != pull.StatusSucceeded {
			t.Errorf("persisted src-slow status = %q; want succeeded", s.LastStatus)
		}
	}
	lines := logLines(t, e)
	if len(lines) != 3 {
		t.Fatalf("pull.jsonl has %d lines; want one per source (3)", len(lines))
	}
	slow := linesFor(lines, "src-slow")
	if len(slow) != 1 || slow[0]["status"] != pull.StatusSucceeded || slow[0]["retried"] != true {
		t.Errorf("src-slow log = %v; want one succeeded line marked retried", slow)
	}
	if ok := linesFor(lines, "src-ok"); len(ok) != 1 || ok[0]["retried"] != nil {
		t.Errorf("src-ok log = %v; a source that was not retried carries no retried field", ok)
	}
}

func TestDeadlineDegradedSourceThatFailsTheRetryEndsDegraded(t *testing.T) {
	conn := &scriptedConn{answers: map[string][]string{
		"": {listDoc([]string{
			srcRow("src-ok", "succeeded", ""),
			srcRow("src-slow", "degraded", backendDeadline),
		}, goodItem("src-ok", "a"))},
		"src-slow": {listDoc([]string{srcRow("src-slow", "degraded", umbrellaKill)})},
	}}
	e, sl := retryEnv(t, conn)

	res := run(t, e, pull.Opts{})

	if got, want := conn.backends(), []string{"", "src-slow"}; !reflect.DeepEqual(got, want) {
		t.Errorf("invocations = %q; want one retry only %q", got, want)
	}
	if len(sl.waits) != 1 {
		t.Errorf("waits = %v; want one", sl.waits)
	}
	r := rowsBySource(res)["src-slow"]
	if r.Status != pull.StatusDegraded || r.Reason != umbrellaKill {
		t.Errorf("src-slow = %+v; want degraded with the retry's own reason", r)
	}
	if res.ExitCode() != 2 || res.CouldNotRun {
		t.Errorf("ExitCode = %d CouldNotRun = %v; want 2/false as for any degraded source", res.ExitCode(), res.CouldNotRun)
	}
	slow := linesFor(logLines(t, e), "src-slow")
	if len(slow) != 1 || slow[0]["status"] != pull.StatusDegraded || slow[0]["retried"] != true {
		t.Errorf("src-slow log = %v; want one degraded line marked retried", slow)
	}
}

func TestNonDeadlineFailuresAreNotRetried(t *testing.T) {
	reasons := map[string]string{
		"exit status 1":                exitStatusOne,
		"the pull's own context":       "context deadline exceeded",
		"upstream message":             "upstream timed out",
		"bare kill":                    "signal: killed",
		"unauthenticated":              "scriptout: unauthenticated: token expired",
		"mentions a deadline loosely":  "the deadline for this report was exceeded",
		"a deadline word, wrong shape": "deadline exceeded after a while",
		"unavailable only in prose":    "calendar unavailable while offline",
		"another taxonomy code":        "scriptout: invalid argument: unavailable is not a valid state",
		"other invalid argument":       "scriptout: invalid argument: unknown backend",
		"mismatch in prose":            "the config hash mismatch was reported by a source",
	}
	for name, reason := range reasons {
		t.Run(name, func(t *testing.T) {
			conn := &scriptedConn{answers: map[string][]string{
				"": {listDoc([]string{srcRow("src-a", "degraded", reason)})},
			}}
			e, sl := retryEnv(t, conn)
			res := run(t, e, pull.Opts{})
			if got := conn.backends(); !reflect.DeepEqual(got, []string{""}) {
				t.Errorf("invocations = %q; a non-deadline failure must not be retried", got)
			}
			if len(sl.waits) != 0 {
				t.Errorf("waits = %v; want none", sl.waits)
			}
			if r := res.Rows[0]; r.Status != pull.StatusDegraded || r.Reason != reason {
				t.Errorf("row = %+v; want it degraded exactly as reported", r)
			}
		})
	}
}

func TestOnlyDegradedDeadlineSourcesAreReinvokedUnderOneWait(t *testing.T) {
	conn := &scriptedConn{answers: map[string][]string{
		"": {listDoc([]string{
			srcRow("src-a", "succeeded", ""),
			srcRow("src-b", "degraded", backendDeadline),
			srcRow("src-c", "disabled", "not applicable"),
			srcRow("src-d", "degraded", umbrellaKill),
			srcRow("src-e", "degraded", exitStatusOne),
		})},
		"src-b": {listDoc([]string{srcRow("src-b", "succeeded", "")})},
		"src-d": {listDoc([]string{srcRow("src-d", "degraded", backendDeadline)})},
	}}
	e, sl := retryEnv(t, conn)

	res := run(t, e, pull.Opts{})

	if got, want := conn.backends(), []string{"", "src-b", "src-d"}; !reflect.DeepEqual(got, want) {
		t.Errorf("invocations = %q; want the fan-out then exactly the two deadline-degraded sources %q", got, want)
	}
	if len(sl.waits) != 1 {
		t.Errorf("waits = %v; want a single wait shared by both retries", sl.waits)
	}
	rows := rowsBySource(res)
	want := map[string]string{
		"src-a": pull.StatusSucceeded, "src-b": pull.StatusSucceeded, "src-c": pull.StatusDisabled,
		"src-d": pull.StatusDegraded, "src-e": pull.StatusDegraded,
	}
	for s, st := range want {
		if rows[s].Status != st {
			t.Errorf("%s = %+v; want %s", s, rows[s], st)
		}
	}
	if len(res.Rows) != 5 {
		t.Errorf("%d rows; want exactly one per source (5)", len(res.Rows))
	}
}

func TestPinnedSourcesRetryOnlyTheDeadlineDegradedOne(t *testing.T) {
	conn := &scriptedConn{answers: map[string][]string{
		"src-a": {listDoc([]string{srcRow("src-a", "succeeded", "")})},
		"src-b": {
			listDoc([]string{srcRow("src-b", "degraded", backendDeadline)}),
			listDoc([]string{srcRow("src-b", "succeeded", "")}),
		},
	}}
	e, sl := retryEnv(t, conn)

	res := run(t, e, pull.Opts{Sources: []string{"src-a", "src-b"}})

	if got, want := conn.backends(), []string{"src-a", "src-b", "src-b"}; !reflect.DeepEqual(got, want) {
		t.Errorf("invocations = %q; want %q", got, want)
	}
	if len(sl.waits) != 1 {
		t.Errorf("waits = %v; want one", sl.waits)
	}
	if len(res.Rows) != 2 || res.Rows[0].Source != "src-a" || res.Rows[1].Source != "src-b" ||
		res.Rows[1].Status != pull.StatusSucceeded || res.ExitCode() != 0 {
		t.Errorf("res = %+v exit=%d", res.Rows, res.ExitCode())
	}
}

func TestRetryThatCannotRunKeepsTheOriginalRow(t *testing.T) {
	for name, reply := range map[string]string{
		"not a document": "{not json",
		"no row for it":  listDoc([]string{srcRow("src-other", "succeeded", "")}),
		"empty":          "",
	} {
		t.Run(name, func(t *testing.T) {
			conn := &scriptedConn{answers: map[string][]string{
				"":         {listDoc([]string{srcRow("src-slow", "degraded", backendDeadline)})},
				"src-slow": {reply},
			}}
			e, _ := retryEnv(t, conn)
			res := run(t, e, pull.Opts{})
			r := res.Rows[0]
			if r.Status != pull.StatusDegraded || r.Reason != backendDeadline {
				t.Errorf("row = %+v; want the original degraded row", r)
			}
			if res.CouldNotRun {
				t.Error("a failed retry must not turn a pull that ran into CouldNotRun")
			}
			if len(res.Rows) != 1 {
				t.Errorf("%d rows; want one", len(res.Rows))
			}
		})
	}
}

func TestCancelledDuringRetryWaitStillRecordsTheDegradedRows(t *testing.T) {
	conn := &scriptedConn{answers: map[string][]string{
		"": {listDoc([]string{
			srcRow("src-ok", "succeeded", ""),
			srcRow("src-slow", "degraded", backendDeadline),
		})},
	}}
	e, _ := retryEnv(t, conn)
	e.deps.Sleep = func(ctx context.Context, _ time.Duration) error { return context.Canceled }

	res, err := pull.Run(context.Background(), e.deps, pull.Opts{Range: rng, Now: now})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v; want context.Canceled", err)
	}
	if len(res.Rows) != 2 || rowsBySource(res)["src-slow"].Status != pull.StatusDegraded {
		t.Errorf("rows = %+v; the first attempt's rows must still be recorded", res.Rows)
	}
	if n := len(logLines(t, e)); n != 2 {
		t.Errorf("pull.jsonl has %d lines; want 2", n)
	}
}

func TestRetryWaitDefaultsAndIsConfigurable(t *testing.T) {
	doc := listDoc([]string{srcRow("src-slow", "degraded", backendDeadline)})
	for name, tc := range map[string]struct {
		set  time.Duration
		want time.Duration
	}{
		"zero means the default": {0, pull.DefaultRetryWait},
		"explicit":               {7 * time.Second, 7 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			conn := &scriptedConn{answers: map[string][]string{"": {doc}, "src-slow": {doc}}}
			e, sl := retryEnv(t, conn)
			e.deps.RetryWait = tc.set
			run(t, e, pull.Opts{})
			if len(sl.waits) != 1 || sl.waits[0] != tc.want {
				t.Errorf("waits = %v; want [%v]", sl.waits, tc.want)
			}
		})
	}
	if pull.DefaultRetryWait != 30*time.Second {
		t.Errorf("DefaultRetryWait = %v; the documented default is 30s", pull.DefaultRetryWait)
	}
}

// daemonDown is the reason the umbrella's fan-out writes (reason = err.Error())
// for the Jira daemon's forwarded list_activity while its daemon is down: the
// wire-taxonomy "unavailable" sentinel followed by the client's message naming
// the socket and the daemon label (pg-connector-issue-jira client).
const daemonDown = `scriptout: unavailable: jira daemon not reachable at /Users/x/.local/state/jira/daemon.sock (launchd label com.example.jira-daemon)`

// realFanOutDoc is the document pg-connector's activity list fan-out prints
// when the Jira daemon is down: the sources[] rows are
// {source,status,count,reason} exactly as cmd/pg-connector SourceResult
// marshals them (no truncated key, a zero count and the unavailable reason on
// the degraded row), beside a healthy source's items.
const realFanOutDoc = `{"sources":[` +
	`{"source":"activity-git","status":"succeeded","count":1},` +
	`{"source":"issue-jira","status":"degraded","count":0,"reason":` + `"` + daemonDown + `"},` +
	`{"source":"ci-github-actions","status":"disabled","count":0,"reason":"not applicable"}` +
	`],"items":[` +
	`{"source":"activity-git","item":{"id":"git-1","kind":"commit","entity_type":"commit","entity_id":"e-git-1","occurred_at":"2026-03-02T10:00:00Z","summary":"s git-1","fields":{}}}` +
	`]}`

func TestUnavailableDegradedSourceRecoversOnRetry(t *testing.T) {
	conn := &scriptedConn{answers: map[string][]string{
		"":           {realFanOutDoc},
		"issue-jira": {listDoc([]string{srcRow("issue-jira", "succeeded", "")}, goodItem("issue-jira", "j"))},
	}}
	e, sl := retryEnv(t, conn)

	res := run(t, e, pull.Opts{})

	if got, want := conn.backends(), []string{"", "issue-jira"}; !reflect.DeepEqual(got, want) {
		t.Errorf("invocations = %q; want the fan-out then only the unavailable source %q", got, want)
	}
	if len(sl.waits) != 1 || sl.waits[0] != pull.DefaultRetryWait {
		t.Errorf("waits = %v; want exactly one wait of the default %v", sl.waits, pull.DefaultRetryWait)
	}
	rows := rowsBySource(res)
	if r := rows["issue-jira"]; r.Status != pull.StatusSucceeded || r.Count != 1 || r.Reason != "" {
		t.Errorf("issue-jira = %+v; want succeeded with the retry's entry stored", r)
	}
	if r := rows["ci-github-actions"]; r.Status != pull.StatusDisabled {
		t.Errorf("ci-github-actions = %+v; a disabled row is never re-run", r)
	}
	if got := res.ExitCode(); got != 0 {
		t.Errorf("ExitCode = %d; want 0 (the recovered source leaves nothing degraded)", got)
	}
	jira := linesFor(logLines(t, e), "issue-jira")
	if len(jira) != 1 || jira[0]["status"] != pull.StatusSucceeded || jira[0]["retried"] != true {
		t.Errorf("issue-jira log = %v; want one succeeded line marked retried", jira)
	}
}

func TestUnavailableDegradedSourceThatFailsTheRetryEndsDegradedAfterOneRetry(t *testing.T) {
	conn := &scriptedConn{answers: map[string][]string{
		"":           {realFanOutDoc},
		"issue-jira": {listDoc([]string{srcRow("issue-jira", "degraded", daemonDown)})},
	}}
	e, sl := retryEnv(t, conn)

	res := run(t, e, pull.Opts{})

	if got, want := conn.backends(), []string{"", "issue-jira"}; !reflect.DeepEqual(got, want) {
		t.Errorf("invocations = %q; want exactly one retry %q", got, want)
	}
	if len(sl.waits) != 1 {
		t.Errorf("waits = %v; want one", sl.waits)
	}
	if r := rowsBySource(res)["issue-jira"]; r.Status != pull.StatusDegraded || r.Reason != daemonDown {
		t.Errorf("issue-jira = %+v; want degraded with the retry's own reason", r)
	}
	if res.ExitCode() != 2 || res.CouldNotRun {
		t.Errorf("ExitCode = %d CouldNotRun = %v; want 2/false", res.ExitCode(), res.CouldNotRun)
	}
}

func commitDoc(truncated bool, enriched bool, summary string) string {
	labels := []string{"repo:r"}
	fields := map[string]any{"sha": "abc"}
	if enriched {
		labels = append(labels, "branch:main")
		fields["insertions"], fields["deletions"] = 3, 1
	} else {
		fields["enriched"] = false
	}
	item, _ := json.Marshal(map[string]any{"source": "git", "item": map[string]any{
		"id": "c1", "kind": "commit", "entity_type": "commit", "entity_id": "abc",
		"occurred_at": "2026-03-02T10:00:00Z", "summary": summary, "labels": labels, "fields": fields,
	}})
	row, _ := json.Marshal(map[string]any{"source": "git", "status": "succeeded", "count": 1, "truncated": truncated})
	return listDoc([]string{string(row)}, string(item))
}

func latestCommit(t *testing.T, e *env) store.Entry {
	t.Helper()
	es := queryAll(t, e.st)
	if len(es) != 1 {
		t.Fatalf("entries = %d; want 1", len(es))
	}
	return es[0]
}

func TestTruncatedPullKeepsEnrichedStoredCopy(t *testing.T) {
	e := newEnv(t, config.Config{})
	conn.Use(t, listRoute(commitDoc(false, true, "s"), 0))
	run(t, e, pull.Opts{})
	conn.Use(t, listRoute(commitDoc(true, false, "s"), 0))
	res := run(t, e, pull.Opts{Now: now.Add(time.Hour)})
	if r := rowsBySource(res)["git"]; r.Count != 0 || r.Unchanged != 1 || r.Status != pull.StatusDegraded {
		t.Errorf("truncated row = %+v; want degraded, 0 stored, 1 unchanged", r)
	}
	if n := len(latestCommit(t, e).Labels); n != 3 {
		t.Errorf("labels = %d; want the enriched copy kept", n)
	}
}

func TestTruncatedPullStillVersionsOtherChanges(t *testing.T) {
	e := newEnv(t, config.Config{})
	conn.Use(t, listRoute(commitDoc(false, true, "s"), 0))
	run(t, e, pull.Opts{})
	conn.Use(t, listRoute(commitDoc(true, false, "changed"), 0))
	res := run(t, e, pull.Opts{Now: now.Add(time.Hour)})
	if r := rowsBySource(res)["git"]; r.Count != 1 {
		t.Errorf("row = %+v; want a new version", r)
	}
	if got := latestCommit(t, e); got.Summary != "changed" {
		t.Errorf("summary = %q; want changed", got.Summary)
	}
}

func TestNonTruncatedPullOverwritesWithEnriched(t *testing.T) {
	e := newEnv(t, config.Config{})
	conn.Use(t, listRoute(commitDoc(true, false, "s"), 0))
	run(t, e, pull.Opts{})
	conn.Use(t, listRoute(commitDoc(false, true, "s"), 0))
	res := run(t, e, pull.Opts{Now: now.Add(time.Hour)})
	if r := rowsBySource(res)["git"]; r.Count != 1 || r.Status != pull.StatusSucceeded {
		t.Errorf("row = %+v; want one new enriched version", r)
	}
	if n := len(latestCommit(t, e).Labels); n != 3 {
		t.Errorf("labels = %d; want enriched", n)
	}
}

func TestNonTruncatedPullStoresUnenrichedOverEnriched(t *testing.T) {
	e := newEnv(t, config.Config{})
	conn.Use(t, listRoute(commitDoc(false, true, "s"), 0))
	run(t, e, pull.Opts{})
	conn.Use(t, listRoute(commitDoc(false, false, "s"), 0))
	res := run(t, e, pull.Opts{Now: now.Add(time.Hour)})
	if r := rowsBySource(res)["git"]; r.Count != 1 {
		t.Errorf("row = %+v; want a new version (non-truncated pull is unchanged behavior)", r)
	}
}

func TestTruncatedFirstSightingStoresUnenriched(t *testing.T) {
	e := newEnv(t, config.Config{})
	conn.Use(t, listRoute(commitDoc(true, false, "s"), 0))
	res := run(t, e, pull.Opts{})
	if r := rowsBySource(res)["git"]; r.Count != 1 {
		t.Errorf("row = %+v; want stored", r)
	}
	if n := len(latestCommit(t, e).Labels); n != 2 {
		t.Errorf("labels = %d; want the unenriched item", n)
	}
}

// capRefusal is the real wording of a governor cap refusal: the Jira-style
// unavailable sentinel followed by the governor's message, as it reached
// pull.jsonl after a daemon restart killed the first attempt mid-call.
const capRefusal = `scriptout: unavailable: rest_search cap reached: 11 of 20 requests per minute spent, this spend 10`

func TestCapRefusedSourceWaitsOutTheWindowBeforeTheRetry(t *testing.T) {
	conn := &scriptedConn{answers: map[string][]string{
		"": {listDoc([]string{
			srcRow("pr-github", "degraded", capRefusal),
			srcRow("src-slow", "degraded", backendDeadline),
		})},
		"pr-github": {listDoc([]string{srcRow("pr-github", "succeeded", "")}, goodItem("pr-github", "p"))},
		"src-slow":  {listDoc([]string{srcRow("src-slow", "succeeded", "")}, goodItem("src-slow", "s"))},
	}}
	e, sl := retryEnv(t, conn)

	res := run(t, e, pull.Opts{})

	if len(sl.waits) != 1 || sl.waits[0] != pull.CapWindowWait {
		t.Errorf("waits = %v; want one wait of the %v governor window", sl.waits, pull.CapWindowWait)
	}
	if pull.CapWindowWait < 60*time.Second {
		t.Errorf("CapWindowWait = %v; the governor window is 60s", pull.CapWindowWait)
	}
	if r := rowsBySource(res)["pr-github"]; r.Status != pull.StatusSucceeded {
		t.Errorf("pr-github = %+v; want succeeded after the retry", r)
	}
}

func TestOtherUnavailableReasonsKeepTheOrdinaryWait(t *testing.T) {
	for name, reason := range map[string]string{
		"daemon down":     daemonDown,
		"deadline":        backendDeadline,
		"cap in prose":    "scriptout: unavailable: daemon said the cap reached nothing",
		"not unavailable": "scriptout: invalid argument: rest_search cap reached: 1 of 2",
	} {
		t.Run(name, func(t *testing.T) {
			conn := &scriptedConn{answers: map[string][]string{
				"":      {listDoc([]string{srcRow("src-x", "degraded", reason)})},
				"src-x": {listDoc([]string{srcRow("src-x", "succeeded", "")}, goodItem("src-x", "x"))},
			}}
			e, sl := retryEnv(t, conn)
			run(t, e, pull.Opts{})
			if name == "not unavailable" {
				if len(sl.waits) != 0 {
					t.Errorf("waits = %v; want none", sl.waits)
				}
				return
			}
			if len(sl.waits) != 1 || sl.waits[0] != pull.DefaultRetryWait {
				t.Errorf("waits = %v; want the ordinary %v", sl.waits, pull.DefaultRetryWait)
			}
		})
	}
}

func TestSecondaryRateLimitWaitsAtLeastTheWindowOrTheCarriedRetryAfter(t *testing.T) {
	for name, tc := range map[string]struct {
		reason string
		want   time.Duration
	}{
		"status not visible": {`scriptout: unavailable: github: secondary rate limit (HTTP status not visible): retry after 1m0s`, pull.CapWindowWait},
		"403":                {`scriptout: unavailable: github: secondary rate limit (HTTP 403): retry after 1m0s`, pull.CapWindowWait},
		"429 shorter":        {`scriptout: unavailable: github: secondary rate limit (HTTP 429): retry after 5s`, pull.CapWindowWait},
		"429 longer":         {`scriptout: unavailable: github: secondary rate limit (HTTP 429): retry after 90s`, 90 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			conn := &scriptedConn{answers: map[string][]string{
				"":          {listDoc([]string{srcRow("pr-github", "degraded", tc.reason)})},
				"pr-github": {listDoc([]string{srcRow("pr-github", "succeeded", "")}, goodItem("pr-github", "p"))},
			}}
			e, sl := retryEnv(t, conn)
			res := run(t, e, pull.Opts{})
			if len(sl.waits) != 1 || sl.waits[0] != tc.want {
				t.Errorf("waits = %v; want one wait of %v", sl.waits, tc.want)
			}
			if r := rowsBySource(res)["pr-github"]; r.Status != pull.StatusSucceeded {
				t.Errorf("pr-github = %+v; want succeeded after the retry", r)
			}
		})
	}
}

func TestSecondaryRateLimitProseWithoutSentinelKeepsTheOrdinaryWait(t *testing.T) {
	for name, reason := range map[string]string{
		"prose unavailable": "scriptout: unavailable: the secondary rate limit was mentioned",
		"no sentinel":       "github: secondary rate limit (HTTP 403): retry after 1m0s",
		"primary limit":     "scriptout: unavailable: github: primary rate limit exhausted, resets at 2026-12-02T16:00:00Z",
	} {
		t.Run(name, func(t *testing.T) {
			conn := &scriptedConn{answers: map[string][]string{
				"":      {listDoc([]string{srcRow("src-x", "degraded", reason)})},
				"src-x": {listDoc([]string{srcRow("src-x", "succeeded", "")}, goodItem("src-x", "x"))},
			}}
			e, sl := retryEnv(t, conn)
			run(t, e, pull.Opts{})
			if name == "no sentinel" {
				if len(sl.waits) != 0 {
					t.Errorf("waits = %v; want none", sl.waits)
				}
				return
			}
			if len(sl.waits) != 1 || sl.waits[0] != pull.DefaultRetryWait {
				t.Errorf("waits = %v; want the ordinary %v", sl.waits, pull.DefaultRetryWait)
			}
		})
	}
}

const configMismatch = `scriptout: invalid argument: pg-connector-pr-github: scriptout: invalid argument: config hash mismatch: the request's backends block was rendered from config /nix/store/a-pg-connector-github-config.json (hash 517de5c9) but the daemon runs config /nix/store/b-pg-connector-github-config.json (hash f77567c1)`

func TestConfigHashMismatchWaitsOutTheDaemonRestartAndRecovers(t *testing.T) {
	conn := &scriptedConn{answers: map[string][]string{
		"":          {listDoc([]string{srcRow("pr-github", "degraded", configMismatch)})},
		"pr-github": {listDoc([]string{srcRow("pr-github", "succeeded", "")}, goodItem("pr-github", "p"))},
	}}
	e, sl := retryEnv(t, conn)

	res := run(t, e, pull.Opts{})

	if got, want := conn.backends(), []string{"", "pr-github"}; !reflect.DeepEqual(got, want) {
		t.Errorf("invocations = %q; want the fan-out then one pinned retry", got)
	}
	if len(sl.waits) != 1 || sl.waits[0] < 120*time.Second || sl.waits[0] != pull.ConfigRestartWait {
		t.Errorf("waits = %v; want one wait of at least 120s (%v)", sl.waits, pull.ConfigRestartWait)
	}
	if r := rowsBySource(res)["pr-github"]; r.Status != pull.StatusSucceeded || r.Count != 1 {
		t.Errorf("pr-github = %+v; want succeeded after the retry", r)
	}
	lines := linesFor(logLines(t, e), "pr-github")
	if len(lines) != 1 || lines[0]["retried"] != true {
		t.Errorf("pr-github log = %v; want one line marked retried", lines)
	}
}

func TestConfigHashMismatchThatPersistsEndsDegradedAfterOneRetry(t *testing.T) {
	conn := &scriptedConn{answers: map[string][]string{
		"":          {listDoc([]string{srcRow("pr-github", "degraded", configMismatch)})},
		"pr-github": {listDoc([]string{srcRow("pr-github", "degraded", configMismatch)})},
	}}
	e, sl := retryEnv(t, conn)

	res := run(t, e, pull.Opts{})

	if got, want := conn.backends(), []string{"", "pr-github"}; !reflect.DeepEqual(got, want) {
		t.Errorf("invocations = %q; want exactly one retry", got)
	}
	if len(sl.waits) != 1 {
		t.Errorf("waits = %v; want one", sl.waits)
	}
	if r := rowsBySource(res)["pr-github"]; r.Status != pull.StatusDegraded || r.Reason != configMismatch {
		t.Errorf("pr-github = %+v; want degraded with the mismatch reason", r)
	}
	if res.ExitCode() == 0 {
		t.Errorf("ExitCode = 0; a persistent mismatch must stay visible")
	}
}

func TestConfigMismatchWaitIsNotShortenedByMixedReasons(t *testing.T) {
	conn := &scriptedConn{answers: map[string][]string{
		"": {listDoc([]string{
			srcRow("pr-github", "degraded", configMismatch),
			srcRow("src-x", "degraded", capRefusal),
		})},
		"pr-github": {listDoc([]string{srcRow("pr-github", "succeeded", "")})},
		"src-x":     {listDoc([]string{srcRow("src-x", "succeeded", "")})},
	}}
	e, sl := retryEnv(t, conn)
	run(t, e, pull.Opts{})
	if len(sl.waits) != 1 || sl.waits[0] != pull.ConfigRestartWait {
		t.Errorf("waits = %v; want one wait of %v", sl.waits, pull.ConfigRestartWait)
	}
}

// stepClock returns a Clock that yields one scripted Stamp per reading, then
// repeats the last, so a test controls how far the wall clock outruns the
// monotonic clock (a host sleep).
func stepClock(stamps ...pull.Stamp) func() pull.Stamp {
	i := 0
	return func() pull.Stamp {
		s := stamps[min(i, len(stamps)-1)]
		i++
		return s
	}
}

func stampAt(wall, mono time.Duration) pull.Stamp {
	return pull.Stamp{Wall: t0.Add(wall), Mono: mono}
}

func TestAttemptThatStraddledAHostSleepIsMarked(t *testing.T) {
	for name, tc := range map[string]struct {
		wall time.Duration
		want bool
	}{
		"15 minutes of wall time against 34 s monotonic": {15 * time.Minute, true},
		"just over the slack":                            {34*time.Second + pull.SleepSlack + time.Second, true},
		"wall and monotonic agree":                       {34 * time.Second, false},
		"within the slack":                               {34*time.Second + pull.SleepSlack, false},
	} {
		t.Run(name, func(t *testing.T) {
			conn := &scriptedConn{answers: map[string][]string{
				"": {listDoc([]string{srcRow("src-x", "degraded", exitStatusOne)})},
			}}
			e, _ := retryEnv(t, conn)
			// readings: unit start mark, then the end of the attempt
			e.deps.Clock = stepClock(stampAt(0, 0), stampAt(tc.wall, 34*time.Second))
			res := run(t, e, pull.Opts{})
			got := rowsBySource(res)["src-x"]
			if got.Status != pull.StatusDegraded || got.SleepStraddled != tc.want {
				t.Errorf("row = %+v; want degraded with SleepStraddled=%v", got, tc.want)
			}
		})
	}
}

func TestStraddledRetryAfterAStraddledFirstAttemptStaysMarked(t *testing.T) {
	conn := &scriptedConn{answers: map[string][]string{
		"":          {listDoc([]string{srcRow("pr-github", "degraded", capRefusal)})},
		"pr-github": {listDoc([]string{srcRow("pr-github", "degraded", capRefusal)})},
	}}
	e, sl := retryEnv(t, conn)
	// first attempt slept 15 min; the retry attempt itself did not
	e.deps.Clock = stepClock(
		stampAt(0, 0), stampAt(15*time.Minute, 34*time.Second), // unit mark, end of attempt 1
		stampAt(15*time.Minute, 34*time.Second), stampAt(15*time.Minute+60*time.Second, 94*time.Second), // wait
		stampAt(15*time.Minute+60*time.Second, 94*time.Second), stampAt(15*time.Minute+61*time.Second, 95*time.Second), // retry
	)
	res := run(t, e, pull.Opts{})
	if len(sl.waits) != 1 {
		t.Fatalf("waits = %v; want the one retry wait", sl.waits)
	}
	got := rowsBySource(res)["pr-github"]
	if got.Status != pull.StatusDegraded || !got.SleepStraddled {
		t.Errorf("row = %+v; want degraded and SleepStraddled", got)
	}
}

func TestStraddledRowIsStillRecordedAndLogged(t *testing.T) {
	conn := &scriptedConn{answers: map[string][]string{
		"": {listDoc([]string{srcRow("src-x", "degraded", exitStatusOne)})},
	}}
	e, _ := retryEnv(t, conn)
	e.deps.Clock = stepClock(stampAt(0, 0), stampAt(time.Hour, time.Second))
	res := run(t, e, pull.Opts{})
	if res.ExitCode() != 3 {
		t.Errorf("exit code = %d; a straddled degraded row still counts as degraded (3)", res.ExitCode())
	}
	if lines := linesFor(logLines(t, e), "src-x"); len(lines) != 1 || lines[0]["status"] != "degraded" {
		t.Errorf("log lines = %v; want one degraded line", lines)
	}
}
