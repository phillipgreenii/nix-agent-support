package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

const focusFullFacts = `{"issue_show":{"state":"open","status_category":"new","labels":["a","b"],"metadata":{"source_id":"7","n":3},` +
	`"assignee":"me","parent":"p-1","issue_type":"task","deps":[{"id":"x","type":"blocks"}],"due_date":"2026-11-01","priority":"2",` +
	`"created_at":"2026-10-01T00:00:00Z","title":"T","comments":[{"body":"big comment"}],"description":"long text"},` +
	`"pr_show":{"state":"open","merged":true,"review_requests":["r1"],"title":"PT","body":"long body"},` +
	`"thread_show":{"last_reply_at":"2026-11-01T00:00:00Z","messages":["m"]},"issue_deps":{"ids":["x"]}}`

func TestListEntitiesForFocusCarriesOnlyTheFocusMembers(t *testing.T) {
	s := OpenForTest(t)
	for id, facts := range map[string]string{"1": focusFullFacts, "2": "", "3": "not json", "4": `{"pr_show":{"state":"closed"}}`} {
		if err := s.UpsertEntity(Entity{Repo: "o/r", EntityType: "issue", EntityID: id, Facts: facts, AsOf: "2026-11-01T00:00:00Z", ContentHash: "h" + id}); err != nil {
			t.Fatalf("upsert facts %q: %v", facts, err)
		}
	}
	full, err := s.ListEntities(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	pruned, err := s.ListEntitiesForFocus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(full) != 4 || len(pruned) != 4 {
		t.Fatalf("%d full rows, %d pruned rows", len(full), len(pruned))
	}
	for i := range full {
		f, p := full[i], pruned[i]
		if f.EntityID != p.EntityID {
			t.Fatalf("row order differs: %s vs %s", f.EntityID, p.EntityID)
		}
		f.Facts, p.Facts = "", ""
		if f.EntityID != "" && !equalEntity(f, p) {
			t.Fatalf("row %s: non-facts fields differ:\n%+v\n%+v", f.EntityID, f, p)
		}
	}
	// Row 1: the members are carried verbatim and nothing else.
	var got map[string]map[string]json.RawMessage
	if err := json.Unmarshal([]byte(pruned[0].Facts), &got); err != nil {
		t.Fatalf("pruned facts do not decode: %v: %s", err, pruned[0].Facts)
	}
	for _, k := range []string{"comments", "description"} {
		if _, ok := got["issue_show"][k]; ok {
			t.Errorf("issue_show.%s must not be carried", k)
		}
	}
	if _, ok := got["pr_show"]["body"]; ok {
		t.Error("pr_show.body must not be carried")
	}
	want := map[string]string{
		"issue_show":  `{"state":"open","status_category":"new","labels":["a","b"],"metadata":{"source_id":"7","n":3},"assignee":"me","parent":"p-1","issue_type":"task","deps":[{"id":"x","type":"blocks"}],"due_date":"2026-11-01","priority":"2","created_at":"2026-10-01T00:00:00Z","title":"T","status_changed_at":null,"operator_updated_at":null}`,
		"pr_show":     `{"state":"open","merged":true,"review_requests":["r1"],"title":"PT","draft":null,"branch":null,"base":null}`,
		"issue_deps":  `{"ids":["x"]}`,
		"thread_show": `{"last_reply_at":"2026-11-01T00:00:00Z"}`,
	}
	for section, w := range want {
		raw, _ := json.Marshal(got[section])
		var a, b any
		_ = json.Unmarshal(raw, &a)
		_ = json.Unmarshal([]byte(w), &b)
		ja, _ := json.Marshal(a)
		jb, _ := json.Marshal(b)
		if string(ja) != string(jb) {
			t.Errorf("%s = %s, want %s", section, ja, jb)
		}
	}
	// Empty and non-JSON facts yield an empty document, and writing them did not fail.
	if pruned[1].Facts != "" || pruned[2].Facts != "" {
		t.Errorf("empty/invalid facts pruned to %q and %q, want empty", pruned[1].Facts, pruned[2].Facts)
	}
}

func equalEntity(a, b Entity) bool {
	aw, bw := a.Watched, b.Watched
	a.Watched, b.Watched = nil, nil
	if (aw == nil) != (bw == nil) || (aw != nil && *aw != *bw) {
		return false
	}
	return a == b
}

func TestListEntitiesForFocusIsServedFromTheCoveringIndexAndReadsNoFacts(t *testing.T) {
	base := OpenForTest(t)
	base.SeedLiveSizeForTest(t, 200, 37000, 10)
	st, cnt := base.WithCounterForTest(t)
	rows, err := st.sql.QueryContext(context.Background(), `EXPLAIN QUERY PLAN SELECT repo, entity_type, entity_id, focus_facts, as_of, stale, content_hash, head_sha, version, hydrated_at, active, list_fp, first_seen_at, backend, watched, read_attempt_at, read_ok_at FROM entity INDEXED BY entity_focus ORDER BY repo, entity_type, entity_id`)
	if err != nil {
		t.Fatal(err)
	}
	var plan string
	for rows.Next() {
		var a, b, c int
		var d string
		if err := rows.Scan(&a, &b, &c, &d); err != nil {
			t.Fatal(err)
		}
		plan += d + "\n"
	}
	_ = rows.Close()
	if !strings.Contains(plan, "COVERING INDEX entity_focus") {
		t.Fatalf("plan does not use the covering index:\n%s", plan)
	}
	b0 := cnt.Bytes()
	got, err := st.ListEntitiesForFocus(context.Background())
	if err != nil || len(got) != 200 {
		t.Fatalf("ListEntitiesForFocus = %d rows, %v", len(got), err)
	}
	if read := cnt.Bytes() - b0; read > 1<<20 {
		t.Fatalf("read %d bytes for 200 rows of 37 KB facts (7.4 MB); the facts must not be read", read)
	}
}

// A store written before the column existed gains it, and its index, on the
// next ordinary open, with every existing row's pruned document populated and
// user_version untouched; a read-only open of such a store falls back to the
// full facts.
func TestFocusStorageIsAddedToAnExistingStoreWithoutBackfillOrVersionChange(t *testing.T) {
	path, before := legacyCutoverStore(t)
	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ro.ListEntitiesForFocus(context.Background())
	_ = ro.Close()
	if err != nil || len(got) != 1 || got[0].Facts == "" {
		t.Fatalf("read-only fallback = (%+v, %v), want the one row with its full facts", got, err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if v := userVersion(t, s); v != before {
		t.Fatalf("user_version %d, want %d", v, before)
	}
	if err := s.UpsertEntity(Entity{Repo: "o/r", EntityType: "issue", EntityID: "z", Facts: focusFullFacts, AsOf: "2026-11-01T00:00:00Z", ContentHash: "h"}); err != nil {
		t.Fatal(err)
	}
	got, err = s.ListEntitiesForFocus(context.Background())
	if err != nil || len(got) != 2 {
		t.Fatalf("ListEntitiesForFocus = (%d rows, %v)", len(got), err)
	}
	for _, e := range got {
		if e.EntityID == "z" && !strings.Contains(e.Facts, `"issue_show"`) {
			t.Errorf("row %s has no pruned document: %q", e.EntityID, e.Facts)
		}
	}
	// Idempotent.
	if err := ensureEntityFocusStorage(context.Background(), s); err != nil {
		t.Fatal(err)
	}
}

// Rows that predate the column (focus_facts NULL) are backfilled by the ensure
// step, and a later write of the facts refreshes the document through the
// trigger.
func TestEnsureEntityFocusStorageBackfillsRowsAndTheTriggerKeepsThemCurrent(t *testing.T) {
	s := OpenForTest(t)
	if err := s.UpsertEntity(Entity{Repo: "o/r", EntityType: "pr", EntityID: "1", Facts: `{"pr_show":{"state":"open","title":"A"}}`, AsOf: "2026-11-01T00:00:00Z", ContentHash: "h1"}); err != nil {
		t.Fatal(err)
	}
	s.ExecForTest(t, `UPDATE entity SET focus_facts = NULL`)
	if err := ensureEntityFocusStorage(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListEntitiesForFocus(context.Background())
	if err != nil || len(got) != 1 || !strings.Contains(got[0].Facts, `"title":"A"`) {
		t.Fatalf("after backfill = (%+v, %v)", got, err)
	}
	if err := s.UpsertEntity(Entity{Repo: "o/r", EntityType: "pr", EntityID: "1", Facts: `{"pr_show":{"state":"closed","title":"B"}}`, AsOf: "2026-11-02T00:00:00Z", ContentHash: "h2"}); err != nil {
		t.Fatal(err)
	}
	got, err = s.ListEntitiesForFocus(context.Background())
	if err != nil || len(got) != 1 || !strings.Contains(got[0].Facts, `"title":"B"`) || !strings.Contains(got[0].Facts, `"closed"`) {
		t.Fatalf("after update = (%+v, %v)", got, err)
	}
}

const (
	shapeTestPRFacts    = `{"pr_show":{"state":"open","draft":true,"branch":"feat","base":"main","merged":false,"title":"t","body":"long body"}}`
	shapeTestIssueFacts = `{"issue_show":{"state":"In Progress","status_changed_at":"2026-12-01T00:00:00Z","operator_updated_at":"2026-12-02T00:00:00Z","comments":[{"body":"c"}]},"issue_deps":{"ids":["X-1"]}}`
)

// openShapeTestStore opens a store on a fresh file with one pr and one issue
// entity, and returns it with its path.
func openShapeTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "shape.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, e := range []Entity{
		{Repo: "o/r", EntityType: "pr", EntityID: "1", Facts: shapeTestPRFacts, AsOf: "2026-12-01T00:00:00Z", ContentHash: "hp"},
		{Repo: "o/r", EntityType: "issue", EntityID: "X-2", Facts: shapeTestIssueFacts, AsOf: "2026-12-01T00:00:00Z", ContentHash: "hi"},
	} {
		if err := s.UpsertEntityForTest(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	return s, path
}

// makeOldFocusShape turns s into what a store written by a binary with an
// older, narrower projection looks like: both triggers recreated under their
// names with a document carrying only pr_show.state, every row projected to
// that document, and no entity_focus_shape meta row.
func makeOldFocusShape(t *testing.T, s *Store) {
	t.Helper()
	old := func(f string) string {
		return `json_object('pr_show', json_object('state', ` + f + ` -> '$.pr_show.state'))`
	}
	for _, stmt := range []string{
		`DROP TRIGGER IF EXISTS entity_focus_facts_ins`,
		`DROP TRIGGER IF EXISTS entity_focus_facts_upd`,
		`CREATE TRIGGER entity_focus_facts_ins AFTER INSERT ON entity BEGIN
  UPDATE entity SET focus_facts = ` + old("NEW.facts") + `
  WHERE repo = NEW.repo AND entity_type = NEW.entity_type AND entity_id = NEW.entity_id;
END`,
		`CREATE TRIGGER entity_focus_facts_upd AFTER UPDATE OF facts ON entity BEGIN
  UPDATE entity SET focus_facts = ` + old("NEW.facts") + `
  WHERE repo = NEW.repo AND entity_type = NEW.entity_type AND entity_id = NEW.entity_id;
END`,
		`UPDATE entity SET focus_facts = ` + old("facts"),
		`DELETE FROM meta WHERE key = 'entity_focus_shape'`,
	} {
		s.ExecForTest(t, stmt)
	}
}

func reopenForShapeTest(t *testing.T, s *Store, path string) *Store {
	t.Helper()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// focusDocs returns each entity's projection, keyed by entity id, decoded one
// level deep.
func focusDocs(t *testing.T, s *Store) map[string]map[string]json.RawMessage {
	t.Helper()
	got, err := s.ListEntitiesForFocus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]json.RawMessage{}
	for _, e := range got {
		var doc map[string]json.RawMessage
		if err := json.Unmarshal([]byte(e.Facts), &doc); err != nil {
			t.Fatalf("entity %s: projection does not decode: %v: %q", e.EntityID, err, e.Facts)
		}
		out[e.EntityID] = doc
	}
	return out
}

func focusShapeMeta(t *testing.T, s *Store) string {
	t.Helper()
	v, found, err := s.GetMeta(context.Background(), entityFocusShapeKey)
	if err != nil || !found {
		t.Fatalf("meta %s = (%q, %v, %v)", entityFocusShapeKey, v, found, err)
	}
	return v
}

// assertAttentionKeys checks the projection carries the attention keys of the
// two seeded entities, with the PR's branch equal to branch.
func assertAttentionKeys(t *testing.T, docs map[string]map[string]json.RawMessage, branch string) {
	t.Helper()
	var pr struct {
		Draft  *bool   `json:"draft"`
		Branch *string `json:"branch"`
		Base   *string `json:"base"`
	}
	if err := json.Unmarshal(docs["1"]["pr_show"], &pr); err != nil {
		t.Fatalf("pr_show: %v", err)
	}
	if pr.Draft == nil || !*pr.Draft || pr.Branch == nil || *pr.Branch != branch || pr.Base == nil || *pr.Base != "main" {
		t.Errorf("pr_show = %s, want draft true, branch %q, base main", docs["1"]["pr_show"], branch)
	}
	var issue struct {
		StatusChangedAt   *string `json:"status_changed_at"`
		OperatorUpdatedAt *string `json:"operator_updated_at"`
	}
	if err := json.Unmarshal(docs["X-2"]["issue_show"], &issue); err != nil {
		t.Fatalf("issue_show: %v", err)
	}
	if issue.StatusChangedAt == nil || *issue.StatusChangedAt != "2026-12-01T00:00:00Z" ||
		issue.OperatorUpdatedAt == nil || *issue.OperatorUpdatedAt != "2026-12-02T00:00:00Z" {
		t.Errorf("issue_show = %s, want both timestamps", docs["X-2"]["issue_show"])
	}
	var deps struct {
		IDs []string `json:"ids"`
	}
	if err := json.Unmarshal(docs["X-2"]["issue_deps"], &deps); err != nil || len(deps.IDs) != 1 || deps.IDs[0] != "X-1" {
		t.Errorf("issue_deps = %s (%v), want ids [X-1]", docs["X-2"]["issue_deps"], err)
	}
}

func TestListEntitiesForFocus_CarriesAttentionKeys(t *testing.T) {
	s, _ := openShapeTestStore(t)
	t.Cleanup(func() { _ = s.Close() })
	docs := focusDocs(t, s)
	assertAttentionKeys(t, docs, "feat")
	if strings.Contains(string(docs["1"]["pr_show"]), "body") || strings.Contains(string(docs["X-2"]["issue_show"]), "comments") {
		t.Errorf("projection carries a full-facts-only member: %s %s", docs["1"]["pr_show"], docs["X-2"]["issue_show"])
	}
}

func TestEnsureEntityFocusStorage_ReprojectsOldShape(t *testing.T) {
	s, path := openShapeTestStore(t)
	makeOldFocusShape(t, s)
	s = reopenForShapeTest(t, s, path)
	assertAttentionKeys(t, focusDocs(t, s), "feat")
	if v := focusShapeMeta(t, s); v != "2" {
		t.Fatalf("meta %s = %q, want 2", entityFocusShapeKey, v)
	}
	// The triggers were rebuilt, not left as the old binary created them.
	if err := s.UpsertEntityForTest(context.Background(), Entity{
		Repo: "o/r", EntityType: "pr", EntityID: "1",
		Facts: strings.Replace(shapeTestPRFacts, `"feat"`, `"feat2"`, 1), AsOf: "2026-12-02T00:00:00Z", ContentHash: "hp2",
	}); err != nil {
		t.Fatal(err)
	}
	assertAttentionKeys(t, focusDocs(t, s), "feat2")
}

func TestEnsureEntityFocusStorage_CurrentShapeDoesNotReproject(t *testing.T) {
	s, path := openShapeTestStore(t)
	s.ExecForTest(t, `UPDATE entity SET focus_facts = '{"sentinel":1}' WHERE entity_id = '1'`)
	s = reopenForShapeTest(t, s, path)
	if got := focusDocs(t, s)["1"]; string(got["sentinel"]) != "1" {
		t.Fatalf("row 1 projection = %v, want the sentinel to survive", got)
	}
}

func TestEnsureEntityFocusStorage_NewerShapeIsLeftAlone(t *testing.T) {
	s, path := openShapeTestStore(t)
	s.ExecForTest(t, `UPDATE entity SET focus_facts = '{"sentinel":1}' WHERE entity_id = '1'`)
	if err := s.SetMeta(context.Background(), entityFocusShapeKey, "3"); err != nil {
		t.Fatal(err)
	}
	s = reopenForShapeTest(t, s, path)
	if got := focusDocs(t, s)["1"]; string(got["sentinel"]) != "1" {
		t.Fatalf("row 1 projection = %v, want the sentinel to survive", got)
	}
	if v := focusShapeMeta(t, s); v != "3" {
		t.Fatalf("meta %s = %q, want 3", entityFocusShapeKey, v)
	}
}

// An equal shape would backfill a NULL projection; a newer one must not.
func TestEnsureEntityFocusStorage_NewerShapeDoesNotBackfill(t *testing.T) {
	s, path := openShapeTestStore(t)
	s.ExecForTest(t, `UPDATE entity SET focus_facts = NULL WHERE entity_id = 'X-2'`)
	if err := s.SetMeta(context.Background(), entityFocusShapeKey, "3"); err != nil {
		t.Fatal(err)
	}
	s = reopenForShapeTest(t, s, path)
	var nulls int
	if err := s.sql.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM entity WHERE entity_id = 'X-2' AND focus_facts IS NULL`).Scan(&nulls); err != nil || nulls != 1 {
		t.Fatalf("NULL projections of X-2 = %d (%v), want it left NULL", nulls, err)
	}
}

// Under the write lock the upgrade re-reads the shape and stops when another
// opener already brought the store to the current shape.
func TestUpgradeEntityFocusShape_AlreadyUpgradedLeavesRowsAlone(t *testing.T) {
	s, _ := openShapeTestStore(t)
	t.Cleanup(func() { _ = s.Close() })
	if v := focusShapeMeta(t, s); v != "2" {
		t.Fatalf("meta %s = %q, want 2", entityFocusShapeKey, v)
	}
	s.ExecForTest(t, `UPDATE entity SET focus_facts = '{"sentinel":1}' WHERE entity_id = '1'`)
	if err := upgradeEntityFocusShape(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if got := focusDocs(t, s)["1"]; string(got["sentinel"]) != "1" {
		t.Fatalf("row 1 projection = %v, want the sentinel to survive", got)
	}
}

func TestParseEntityFocusShape(t *testing.T) {
	for _, c := range []struct {
		value string
		found bool
		want  int
	}{
		{"", false, 1},
		{"not-a-number", true, 1},
		{"", true, 1},
		{"1", true, 1},
		{"2", true, 2},
		{"3", true, 3},
	} {
		if got := parseEntityFocusShape(c.value, c.found); got != c.want {
			t.Errorf("parseEntityFocusShape(%q, %v) = %d, want %d", c.value, c.found, got, c.want)
		}
	}
}

// A read-only open never runs the ensure step, so on an old-shape file the
// reader serves the full facts rather than a projection missing keys.
func TestListEntitiesForFocus_ReadOnlyOldShapeFallsBack(t *testing.T) {
	s, path := openShapeTestStore(t)
	makeOldFocusShape(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ro.Close() }()
	full, err := ro.ListEntities(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got, err := ro.ListEntitiesForFocus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(full) || len(got) != 2 {
		t.Fatalf("%d focus rows, %d full rows, want 2", len(got), len(full))
	}
	for i := range full {
		if !equalEntity(full[i], got[i]) {
			t.Errorf("row %s: focus row differs from the full row:\n%+v\n%+v", full[i].EntityID, got[i], full[i])
		}
	}
	assertAttentionKeys(t, focusDocs(t, ro), "feat")
}
