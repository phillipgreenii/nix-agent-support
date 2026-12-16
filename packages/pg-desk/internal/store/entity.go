package store

import (
	"context"
	"database/sql"
	"fmt"
)

// Entity is one row of the entity table: the last gathered facts for a
// single (repo, entity_type, entity_id), as JSON, per the design doc's
// section 7.6. Written by the gather stage (a later packet in this
// docket); this packet exposes the writer/reader only.
type Entity struct {
	Repo        string
	EntityType  string
	EntityID    string
	Facts       string // JSON blob of last-gathered facts
	AsOf        string // RFC3339 timestamp
	Stale       bool
	ContentHash string
	HeadSHA     string // set for files/commits only; empty otherwise

	// Version is the optimistic-concurrency version of the row . Populated by
	// reads; SeedEntityForTest ignores it. WriteEntityWithLog takes the version
	// the caller read as its expectedVersion and ignores this field.
	Version int64

	// HydratedAt is when the entity was last hydrated (RFC3339; "" means
	// NULL, never hydrated). New schema only; always "" when read from an
	// old-schema store. Populated by reads; SeedEntityForTest and
	// WriteEntityWithLog ignore it. WriteEntityStateWithLog sets it.
	HydratedAt string

	// Inactive reports that the entity is no longer active (the active
	// column is 0). It is inverted on purpose: the zero value means ACTIVE,
	// so every existing literal keeps meaning "active". New schema only;
	// always false when read from an old-schema store. Populated by reads;
	// SeedEntityForTest and WriteEntityWithLog ignore it, so no existing caller
	// can deactivate an entity by accident. WriteEntityStateWithLog sets it.
	Inactive bool

	// ListFP is the list fingerprint observed at the last successful
	// hydration ("" when the column is NULL, and always "" on an old-schema
	// store). Populated by reads; SeedEntityForTest and WriteEntityWithLog ignore
	// it. WriteEntityStateWithLogFP sets it.
	ListFP string

	// FirstSeenAt is when pg-desk first inserted the row (RFC3339; "" means
	// NULL). New schema only; always "" when read from an old-schema store.
	// It is stamped ONCE, by the insert of the row (the write's own time:
	// the `at` of the WriteEntity* writers, AsOf for SeedEntityForTest), and no
	// update rewrites it; the cutover backfills existing rows from as_of.
	// It is the rank's age fallback (the change log is pruned and cannot
	// supply it). Populated by reads; every writer ignores this field.
	FirstSeenAt string

	// Backend is the registry backend instance that serves the entity ("" =
	// NULL, not known yet). Added by ensureIssueFeedStorage on every ordinary
	// open, so it reads "" on a store opened read-only or raw that lacks the
	// column. Populated by reads; SeedEntityForTest and the WriteEntity* writers
	// ignore it; SetEntityColumns sets it.
	Backend string

	// Watched is the watched mark (nil = NULL, never stated; true = watched;
	// false = stated not watched). Same availability and writer rules as
	// Backend.
	Watched *bool

	// ReadAttemptAt and ReadOKAt are the RFC3339Nano UTC times of the last
	// attempted and the last successful by-id read of the entity as an orphan
	// ("" = NULL, never). Same availability and writer rules as Backend;
	// SetEntityReadTimes sets them.
	ReadAttemptAt string
	ReadOKAt      string
}

// GetEntity returns the entity row for (repo, entityType, entityID), or
// found=false if no such row exists.
func (s *Store) GetEntity(ctx context.Context, repo, entityType, entityID string) (entity Entity, found bool, err error) {
	feedCols, err := s.issueFeedSelect(ctx)
	if err != nil {
		return Entity{}, false, err
	}
	row := s.sql.QueryRowContext(
		ctx,
		entitySelect(feedCols)+` WHERE repo = ? AND entity_type = ? AND entity_id = ?`,
		repo, entityType, entityID,
	)
	if err := scanEntity(row, &entity); err != nil {
		if err == sql.ErrNoRows {
			return Entity{}, false, nil
		}
		return Entity{}, false, fmt.Errorf("store: get entity (%s,%s,%s): %w", repo, entityType, entityID, err)
	}
	return entity, true, nil
}

// entitySelect is the SELECT of every Entity field, for a feedCols from
// issueFeedSelect; the caller appends its WHERE and ORDER BY. scanEntity
// reads one of its rows.
func entitySelect(feedCols string) string {
	return `SELECT repo, entity_type, entity_id, facts, as_of, stale, content_hash, head_sha, version, hydrated_at, active, list_fp, first_seen_at, ` + feedCols + `
		 FROM entity`
}

// scanEntity reads one entitySelect row into e. The error is the scanner's,
// unwrapped, so sql.ErrNoRows stays comparable.
func scanEntity(row interface{ Scan(...any) error }, e *Entity) error {
	var headSHA, hydratedAt, listFP, firstSeenAt, backend, readAttempt, readOK sql.NullString
	var watched sql.NullInt64
	var active int
	if err := row.Scan(&e.Repo, &e.EntityType, &e.EntityID, &e.Facts, &e.AsOf, &e.Stale, &e.ContentHash, &headSHA, &e.Version,
		&hydratedAt, &active, &listFP, &firstSeenAt, &backend, &watched, &readAttempt, &readOK); err != nil {
		return err
	}
	e.HeadSHA = headSHA.String
	e.HydratedAt = hydratedAt.String
	e.Inactive = active == 0
	e.ListFP = listFP.String
	e.FirstSeenAt = firstSeenAt.String
	applyIssueFeedColumns(e, backend, watched, readAttempt, readOK)
	return nil
}

// notMatterRow is the condition every listing of entity rows applies by
// default: a matter row is pg-desk's own record, never gathered or hydrated,
// so no all-entity walk (the change flow, attention, focus, the sweeps, the
// doctor reports) may see it, and a walk added later inherits the skip by
// reading these listings. The matter verbs read matters through MatterTxn and
// ListMatters, and GetEntity still answers for one. CountEntities counts every
// row, matters included.
const notMatterRow = `entity_type <> '` + EntityTypeMatter + `'`

// CountEntities returns the total number of rows in the entity table,
// across every repo/type, matters included. Added for packet 8's `pg-desk status`
// [docs/behavior/pg-desk/operator-commands.md: "entity and interpretation
// counts"] — mirrors HasAnyInterpretation's own plain-COUNT pattern
// (interpretation.go) rather than requiring a caller to page through
// ListInterpretations-style rows just to count them.
func (s *Store) CountEntities(ctx context.Context) (int, error) {
	var n int
	if err := s.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity`).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count entities: %w", err)
	}
	return n, nil
}

// ListEntities returns every entity row but the matters (notMatterRow), ordered by
// (repo, entity_type, entity_id) for a deterministic result — mirrors
// ListInterpretations' own identical ordering rationale (interpretation.go).
// Added for `pg-desk sweep` (bead pg2-gznpe): the bulk-backfill command's
// own "iterate every entity currently in the store" driver reads this list
// rather than requiring a caller to invent its own full-table scan.
func (s *Store) ListEntities(ctx context.Context) ([]Entity, error) {
	feedCols, err := s.issueFeedSelect(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.sql.QueryContext(ctx, entitySelect(feedCols)+` WHERE `+notMatterRow+` ORDER BY repo, entity_type, entity_id`)
	if err != nil {
		return nil, fmt.Errorf("store: list entities: %w", err)
	}
	return scanEntities(rows, "list entities")
}

// scanEntities reads and closes every row of an entitySelect query; op names
// the read in an iteration error.
func scanEntities(rows *sql.Rows, op string) ([]Entity, error) {
	defer func() { _ = rows.Close() }()
	var out []Entity
	for rows.Next() {
		var e Entity
		if err := scanEntity(rows, &e); err != nil {
			return nil, fmt.Errorf("store: scan entity row: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: %s: %w", op, err)
	}
	return out, nil
}

// entityFlowQuery is ListEntityFlow's statement for a feedCols from
// issueFeedSelect.
func entityFlowQuery(feedCols string) string {
	return `SELECT repo, entity_type, entity_id, hydrated_at, active, first_seen_at, ` + feedCols + `
		 FROM entity WHERE ` + notMatterRow + ` ORDER BY entity_type, entity_id, repo`
}

// ListEntityFlow returns, for every entity row but the matters (notMatterRow),
// the entity table's flow columns only: Repo,
// EntityType, EntityID, Inactive, Watched, Backend, HydratedAt, FirstSeenAt,
// ReadAttemptAt and ReadOKAt. Every other field (Facts, AsOf, Stale,
// ContentHash, HeadSHA, Version, ListFP) is left zero.
//
// It is the reader of the change-flow observation, the watched and orphan
// derivations and the metrics snapshot, none of which looks at the facts. The
// facts column is nearly all of the table's bytes (about 100 MB of 103 MB on a
// live store), and a row's later columns sit behind its facts, so even a
// SELECT that skips the column walks every facts overflow chain. This query
// therefore reads the covering index entity_flow (created by
// ensureIssueFeedStorage) and never touches the table rows. On a store opened
// without that index it still answers, from the table. Rows come in index
// order: (entity_type, entity_id, repo).
func (s *Store) ListEntityFlow(ctx context.Context) ([]Entity, error) {
	feedCols, err := s.issueFeedSelect(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.sql.QueryContext(ctx, entityFlowQuery(feedCols))
	if err != nil {
		return nil, fmt.Errorf("store: list entity flow: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Entity
	for rows.Next() {
		var e Entity
		var hydratedAt, firstSeenAt, backend, readAttempt, readOK sql.NullString
		var watched sql.NullInt64
		var active int
		if err := rows.Scan(&e.Repo, &e.EntityType, &e.EntityID, &hydratedAt, &active, &firstSeenAt, &backend, &watched, &readAttempt, &readOK); err != nil {
			return nil, fmt.Errorf("store: scan entity flow row: %w", err)
		}
		e.HydratedAt = hydratedAt.String
		e.Inactive = active == 0
		e.FirstSeenAt = firstSeenAt.String
		applyIssueFeedColumns(&e, backend, watched, readAttempt, readOK)
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list entity flow: %w", err)
	}
	return out, nil
}

// nullableString maps an empty Go string to a SQL NULL, so optional
// TEXT columns (e.g. entity.head_sha) round-trip as NULL rather than "".
func nullableString(v string) any {
	if v == "" {
		return nil
	}
	return v
}
