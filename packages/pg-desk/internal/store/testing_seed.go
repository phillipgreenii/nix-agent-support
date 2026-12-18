package store

import (
	"context"
	"fmt"
	"path/filepath"
)

// Test-only seeding helpers. Production code writes an interpretation only
// through WriteInterpretation, which needs an entity row and a schema-2 store;
// a test that needs a row in place without running a hydration seeds it with
// these. They are named ForTest and fail the test when the store is not on
// schema 2, so a test cannot silently seed a store the production path would
// refuse.

// seedT is the part of *testing.T the helpers use.
type seedT interface {
	Helper()
	Fatalf(string, ...any)
}

// SeedEntityForTest writes (or replaces) the entity row e on a schema-2 store
// without touching version, hydrated_at or active.
func (s *Store) SeedEntityForTest(t seedT, e Entity) {
	t.Helper()
	if err := s.RequireNewSchema(context.Background()); err != nil {
		t.Fatalf("SeedEntityForTest: %v", err)
	}
	if err := s.UpsertEntityForTest(context.Background(), e); err != nil {
		t.Fatalf("SeedEntityForTest: %v", err)
	}
}

// UpsertEntityForTest is SeedEntityForTest for a caller that wants the error
// back: it inserts or replaces the entity row keyed by
// (Repo, EntityType, EntityID) without touching version, hydrated_at or
// active. A first insert stamps first_seen_at with e.AsOf and the
// update branch never rewrites it.
func (s *Store) UpsertEntityForTest(ctx context.Context, e Entity) error {
	_, err := s.sql.ExecContext(
		ctx,
		`INSERT INTO entity (repo, entity_type, entity_id, facts, as_of, stale, content_hash, head_sha, first_seen_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (repo, entity_type, entity_id) DO UPDATE SET
		   facts = excluded.facts,
		   as_of = excluded.as_of,
		   stale = excluded.stale,
		   content_hash = excluded.content_hash,
		   head_sha = excluded.head_sha`,
		e.Repo, e.EntityType, e.EntityID, e.Facts, e.AsOf, e.Stale, e.ContentHash, nullableString(e.HeadSHA), nullableString(e.AsOf),
	)
	if err != nil {
		return fmt.Errorf("store: seed entity (%s,%s,%s): %w", e.Repo, e.EntityType, e.EntityID, err)
	}
	return nil
}

// SetEntityBackendForTest sets the backend column of an existing entity row,
// which UpsertEntityForTest does not write and the store has no public setter
// for. It is for tests that read a stored backend back.
func (s *Store) SetEntityBackendForTest(ctx context.Context, repo, entityType, entityID, backend string) error {
	if _, err := s.sql.ExecContext(
		ctx,
		`UPDATE entity SET backend = ? WHERE repo = ? AND entity_type = ? AND entity_id = ?`,
		backend, repo, entityType, entityID,
	); err != nil {
		return fmt.Errorf("store: set backend (%s,%s,%s): %w", repo, entityType, entityID, err)
	}
	return nil
}

// SeedInterpretationForTest writes (or replaces) the interpretation row i on a
// schema-2 store with the handle's stamp, without looking at the entity.
func (s *Store) SeedInterpretationForTest(t seedT, i Interpretation) {
	t.Helper()
	if err := s.RequireNewSchema(context.Background()); err != nil {
		t.Fatalf("SeedInterpretationForTest: %v", err)
	}
	if err := s.UpsertInterpretation(context.Background(), i); err != nil {
		t.Fatalf("SeedInterpretationForTest: %v", err)
	}
}

// SeedEntityAndInterpretationForTest seeds both rows; the entity's
// content_hash is what a WriteInterpretation must expect.
func (s *Store) SeedEntityAndInterpretationForTest(t seedT, e Entity, i Interpretation) {
	t.Helper()
	s.SeedEntityForTest(t, e)
	s.SeedInterpretationForTest(t, i)
}

// OpenRetiredSchemaForTest opens, with OpenRaw, an in-temp-dir store that
// reports the retired schema version 1 and holds only meta and a version-1
// interpretation table (no stamp column, so a test can seed a row and watch a
// reader degrade). It is
// for the tests that prove a command refuses a store that has not been brought
// to schema 2 (RequireNewSchema, ErrOldSchema); Open itself refuses such a
// store, so only a raw handle can reach it.
func OpenRetiredSchemaForTest(t testT) *Store {
	s, err := OpenRaw(filepath.Join(t.TempDir(), "retired.db"))
	if err != nil {
		t.Fatalf("OpenRetiredSchemaForTest: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	for _, stmt := range []string{
		`CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`CREATE TABLE interpretation (
    repo             TEXT NOT NULL,
    entity_type      TEXT NOT NULL,
    entity_id        TEXT NOT NULL,
    ownership        TEXT,
    enrichment       TEXT,
    urgency          TEXT,
    category         TEXT,
    dispositions     TEXT,
    approvals        TEXT,
    gate_state       TEXT,
    match_reasons    TEXT,
    panel            TEXT,
    ready_to_promote INTEGER NOT NULL DEFAULT 0,
    degraded         INTEGER NOT NULL DEFAULT 0,
    as_of            TEXT NOT NULL,
    PRIMARY KEY (repo, entity_type, entity_id)
)`,
		`INSERT INTO meta (key, value) VALUES ('schema_version', '1')`,
		`PRAGMA user_version = 1`,
	} {
		if _, err := s.sql.ExecContext(context.Background(), stmt); err != nil {
			t.Fatalf("OpenRetiredSchemaForTest: %v", err)
		}
	}
	return s
}

// SeedLiveSizeForTest fills a schema-2 store with a fixture the size of a live
// store, in pure SQL so it takes well under a second: entities rows of about
// factsBytes of facts each (the first quarter pull-request rows, the rest
// issue rows, a third of the issues watched), changeRows change_log rows
// spread over the pr and issue types, and one interpretation-free hidden
// annotation per hundredth entity. It exists so a test can prove a read path
// moves no facts bytes.
func (s *Store) SeedLiveSizeForTest(t seedT, entities, factsBytes, changeRows int) {
	t.Helper()
	if err := s.RequireNewSchema(context.Background()); err != nil {
		t.Fatalf("SeedLiveSizeForTest: %v", err)
	}
	s.ExecForTest(t, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < ?)
		INSERT INTO entity (repo, entity_type, entity_id, facts, as_of, stale, content_hash, version, hydrated_at, active, first_seen_at, backend, watched)
		SELECT 'o/r', CASE WHEN i % 4 = 0 THEN 'pr' ELSE 'issue' END, 'id-' || i,
		       replace(hex(zeroblob(?)), '00', 'ab'), '2026-11-01T00:00:00Z', 0, 'h', 1,
		       CASE WHEN i % 5 = 0 THEN NULL ELSE '2026-11-01T00:00:00Z' END,
		       CASE WHEN i % 7 = 0 THEN 0 ELSE 1 END, '2026-11-01T00:00:00Z',
		       CASE WHEN i % 4 = 0 THEN NULL ELSE 'beads-a' END,
		       CASE WHEN i % 3 = 0 THEN 1 ELSE NULL END
		FROM n`, entities, factsBytes/2)
	s.ExecForTest(t, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < ?)
		INSERT INTO change_log (repo, entity_type, entity_id, version, kinds, origin, at)
		SELECT 'o/r', CASE WHEN i % 2 = 0 THEN 'pr' ELSE 'issue' END, 'id-' || (i % ?), 1,
		       CASE WHEN i % 3 = 0 THEN '["created","labels"]' ELSE '["reconcile"]' END,
		       CASE WHEN i % 5 = 0 THEN 'sweep' ELSE 'poll' END, '2026-11-01T00:00:00Z'
		FROM n`, changeRows, entities)
	s.ExecForTest(t, `WITH RECURSIVE n(i) AS (SELECT 100 UNION ALL SELECT i+100 FROM n WHERE i+100 <= ?)
		INSERT INTO annotation (repo, entity_type, entity_id, key, value, origin, set_by, set_at)
		SELECT 'o/r', CASE WHEN i % 4 = 0 THEN 'pr' ELSE 'issue' END, 'id-' || i, 'hidden', '{"value":true,"reason":"r"}', 'cli', 'me', '2026-11-01T00:00:00Z'
		FROM n`, entities)
}

// SeedMatterForTest writes one matter through MatterTx, the only production
// write path, and returns its id: an id of 0 allocates the next one, facts are
// stored as given (a caller outside this package builds them with the matter
// model), the record kind is matter_created and links are the matter's row
// stubs ({ToType, ToID, Relation}). at is the write's time.
func (s *Store) SeedMatterForTest(t seedT, repo string, id int64, facts []byte, active bool, at string, links ...XrefLink) int64 {
	t.Helper()
	var got int64
	if err := s.MatterTx(context.Background(), repo, func(tx *MatterTxn) error {
		var err error
		got, _, err = tx.Write(MatterWrite{ID: id, Facts: facts, Kind: "matter_created", Active: active, Links: links, At: at})
		return err
	}); err != nil {
		t.Fatalf("SeedMatterForTest: %v", err)
	}
	return got
}
