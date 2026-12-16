package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// The change log and entity-version primitives (schema version 2 only).
//
// change_log is the append-only record of every change to an entity;
// entity.version is the optimistic-concurrency version of the entity row.
// The two move together: WriteEntityWithLog conditions the entity write on
// the version the caller read, bumps it, and appends the log row in ONE
// transaction, so a log record's version always names a snapshot that
// exists and an older snapshot can never overwrite a newer one. The retry
// policy on a lost race (re-read, re-classify, write again) belongs to the
// caller; this layer only reports the conflict and counts it.

// ErrVersionConflict is returned (matchable with errors.Is) by
// WriteEntityWithLog when the entity's stored version is not the one the
// caller read: a newer snapshot exists, or a concurrent first writer won.
var ErrVersionConflict = errors.New("entity version conflict")

// ChangeRecord is one row of change_log. Kinds is the JSON-array column
// decoded; Version names the entity snapshot the change produced.
type ChangeRecord struct {
	Seq        int64
	Repo       string
	EntityType string
	EntityID   string
	Version    int64
	Kinds      []string
	Origin     string
	At         string // RFC3339 UTC

	// The remaining fields are inputs of AppendChangeLogTx only (never read
	// back): the transactional column writes of one append. SetBackend, when
	// non-nil, writes entity.backend BEFORE the delivery gate runs (a pointer
	// to "" writes NULL); SetWatched, when non-nil, writes entity.watched
	// before the append and counts as watched for the gate of this same
	// write; ClearWatchedAfter marks the entity not watched AFTER the append.
	SetBackend        *string
	SetWatched        *bool
	ClearWatchedAfter bool
}

// ConflictCount returns how many entity writes on this Store handle have
// lost an optimistic-version race since it was opened (the observability
// metric's source).
func (s *Store) ConflictCount() int64 { return s.conflicts.Load() }

// WriteEntityWithLog writes e (facts, as_of, stale, content_hash, head_sha)
// conditional on the stored version equalling expectedVersion, and in the
// same transaction sets version = expectedVersion+1 and appends a change_log
// row (kinds, origin, at) for that new version. It returns the new version.
//
// When no row exists and expectedVersion is 0 the entity is inserted with
// version 1; a row that the cutover left at version 0 is updated in place.
// Any mismatch (stale version, nonzero expectedVersion on an absent row, or
// losing a race with another first writer) returns ErrVersionConflict, counts
// it in ConflictCount, and leaves the store untouched. It requires the new
// schema.
func (s *Store) WriteEntityWithLog(ctx context.Context, e Entity, expectedVersion int64, kinds []string, origin, at string) (int64, error) {
	return s.writeEntity(ctx, e, expectedVersion, nil, kinds, origin, at, WriteOptions{})
}

// entityState is the extra pair WriteEntityStateWithLog sets in the same
// statement as the snapshot.
type entityState struct {
	hydratedAt string
	active     bool
	// listFP, when non-nil, is written to list_fp in the same statement;
	// nil leaves list_fp untouched.
	listFP *string
}

// WriteEntityStateWithLog is WriteEntityWithLog that additionally sets
// hydrated_at (hydratedAt, "" meaning NULL) and active in the same
// UPDATE/INSERT, so they commit or roll back together with the snapshot, the
// version bump and the change_log row. Same compare-and-set, same
// ErrVersionConflict and ConflictCount behavior, new schema only. When kinds
// is empty it still updates the row and bumps the version (a re-hydration
// must refresh hydrated_at) but appends NO change_log row.
func (s *Store) WriteEntityStateWithLog(ctx context.Context, e Entity, expectedVersion int64, hydratedAt string, active bool, kinds []string, origin, at string) (int64, error) {
	return s.writeEntity(ctx, e, expectedVersion, &entityState{hydratedAt: hydratedAt, active: active}, kinds, origin, at, WriteOptions{})
}

// WriteEntityStateWithLogFP is WriteEntityStateWithLog that additionally sets
// list_fp (the list fingerprint the caller observed at this hydration) in the
// same UPDATE/INSERT and transaction when listFP is non-nil, so it commits or
// rolls back together with the snapshot, the version bump, hydrated_at,
// active and the change_log row. A nil listFP leaves list_fp untouched. The
// store never computes the fingerprint. Same compare-and-set, same
// ErrVersionConflict and ConflictCount behavior, new schema only.
func (s *Store) WriteEntityStateWithLogFP(ctx context.Context, e Entity, expectedVersion int64, hydratedAt string, active bool, listFP *string, kinds []string, origin, at string) (int64, error) {
	return s.writeEntity(ctx, e, expectedVersion, &entityState{hydratedAt: hydratedAt, active: active, listFP: listFP}, kinds, origin, at, WriteOptions{})
}

// SetBetweenBumpAndAppendHook installs fn as a fault-injection seam run
// inside WriteEntityWithLog's, WriteEntityStateWithLog's and
// WriteEntityStateWithLogFP's transaction after
// the entity write and before the change_log append; a non-nil return aborts
// and rolls back the write. Passing nil clears it. Test use only.
func (s *Store) SetBetweenBumpAndAppendHook(fn func() error) { s.betweenBumpAndAppend = fn }

// writeEntity is the shared compare-and-set write. A nil state leaves
// hydrated_at and active untouched (WriteEntityWithLog); a non-nil state sets
// them and skips the change_log append when kinds is empty. opts carries the
// feed path's transactional column writes: they happen before the append (a
// clear after it), appended or not, and the delivery gate may still withhold
// the row without affecting the write.
func (s *Store) writeEntity(ctx context.Context, e Entity, expectedVersion int64, state *entityState, kinds []string, origin, at string, opts WriteOptions) (int64, error) {
	if err := s.RequireNewSchema(ctx); err != nil {
		return 0, err
	}
	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("store: write entity (%s,%s,%s): begin: %w", e.Repo, e.EntityType, e.EntityID, err)
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit

	newVersion, err := s.writeEntityTx(ctx, tx, entityWrite{
		e: e, expectedVersion: expectedVersion, state: state,
		kinds: kinds, origin: origin, at: at, opts: opts,
	})
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("store: write entity (%s,%s,%s): commit: %w", e.Repo, e.EntityType, e.EntityID, err)
	}
	return newVersion, nil
}

// entityWrite is one compare-and-set write of writeEntityTx. The first group
// is writeEntity's arguments; the second is what only a caller inside its own
// transaction sets (the matter write), and its zero value is writeEntity's
// behavior.
type entityWrite struct {
	e               Entity
	expectedVersion int64
	state           *entityState
	kinds           []string
	origin, at      string
	opts            WriteOptions

	// explicitVersion, when > 0, is the version written instead of
	// expectedVersion+1 (an import keeps the exported version).
	explicitVersion int64
	// firstSeenAt, when non-empty, is the first_seen_at an insert stamps
	// instead of at.
	firstSeenAt string
}

// writeEntityTx is writeEntity's body inside the caller's transaction: it
// begins and commits nothing and uses only tx. The caller has checked the
// schema. It returns the new version.
func (s *Store) writeEntityTx(ctx context.Context, tx *sql.Tx, w entityWrite) (int64, error) {
	e, expectedVersion, state, kinds, origin, at, opts := w.e, w.expectedVersion, w.state, w.kinds, w.origin, w.at, w.opts
	newVersion := expectedVersion + 1
	if w.explicitVersion > 0 {
		newVersion = w.explicitVersion
	}
	firstSeenAt := at
	if w.firstSeenAt != "" {
		firstSeenAt = w.firstSeenAt
	}
	updateSQL := `UPDATE entity SET facts = ?, as_of = ?, stale = ?, content_hash = ?, head_sha = ?, version = ?`
	updateArgs := []any{e.Facts, e.AsOf, e.Stale, e.ContentHash, nullableString(e.HeadSHA), newVersion}
	insertCols := `repo, entity_type, entity_id, facts, as_of, stale, content_hash, head_sha, version`
	insertArgs := []any{e.Repo, e.EntityType, e.EntityID, e.Facts, e.AsOf, e.Stale, e.ContentHash, nullableString(e.HeadSHA), newVersion}
	// first_seen_at is stamped by the INSERT only (the write's own time) and
	// is deliberately absent from updateSQL, so an update never rewrites it.
	insertCols += `, first_seen_at`
	insertArgs = append(insertArgs, nullableString(firstSeenAt))
	if state != nil {
		activeInt := 0
		if state.active {
			activeInt = 1
		}
		updateSQL += `, hydrated_at = ?, active = ?`
		updateArgs = append(updateArgs, nullableString(state.hydratedAt), activeInt)
		insertCols += `, hydrated_at, active`
		insertArgs = append(insertArgs, nullableString(state.hydratedAt), activeInt)
		if state.listFP != nil {
			updateSQL += `, list_fp = ?`
			updateArgs = append(updateArgs, *state.listFP)
			insertCols += `, list_fp`
			insertArgs = append(insertArgs, *state.listFP)
		}
	}
	updateSQL += ` WHERE repo = ? AND entity_type = ? AND entity_id = ? AND version = ?`
	updateArgs = append(updateArgs, e.Repo, e.EntityType, e.EntityID, expectedVersion)

	res, err := tx.ExecContext(ctx, updateSQL, updateArgs...)
	if err != nil {
		return 0, fmt.Errorf("store: write entity (%s,%s,%s): %w", e.Repo, e.EntityType, e.EntityID, err)
	}
	matched, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: write entity (%s,%s,%s): %w", e.Repo, e.EntityType, e.EntityID, err)
	}
	if matched == 0 {
		// Nothing matched: either the row is absent or its version differs.
		// Only a first write (expected 0) may create the row; the insert
		// does nothing if a concurrent first writer got there first.
		if expectedVersion != 0 {
			return 0, s.conflict(e)
		}
		placeholders := strings.TrimSuffix(strings.Repeat("?, ", len(insertArgs)), ", ")
		ins, err := tx.ExecContext(
			ctx,
			`INSERT INTO entity (`+insertCols+`) VALUES (`+placeholders+`)
			 ON CONFLICT (repo, entity_type, entity_id) DO NOTHING`,
			insertArgs...,
		)
		if err != nil {
			return 0, fmt.Errorf("store: write entity (%s,%s,%s): insert: %w", e.Repo, e.EntityType, e.EntityID, err)
		}
		if n, err := ins.RowsAffected(); err != nil {
			return 0, fmt.Errorf("store: write entity (%s,%s,%s): insert: %w", e.Repo, e.EntityType, e.EntityID, err)
		} else if n == 0 {
			return 0, s.conflict(e)
		}
	}

	if s.betweenBumpAndAppend != nil {
		if err := s.betweenBumpAndAppend(); err != nil {
			return 0, fmt.Errorf("store: write entity (%s,%s,%s): %w", e.Repo, e.EntityType, e.EntityID, err)
		}
	}
	if state == nil || len(kinds) > 0 {
		if _, err := s.AppendChangeLogTx(ctx, tx, ChangeRecord{
			Repo: e.Repo, EntityType: e.EntityType, EntityID: e.EntityID,
			Version: newVersion, Kinds: kinds, Origin: origin, At: at,
			SetBackend: opts.Backend, SetWatched: opts.Watched, ClearWatchedAfter: opts.ClearWatchedAfterAppend,
		}); err != nil {
			return 0, err
		}
	} else if !opts.isZero() {
		// No row is appended (an empty-kinds re-hydration), but the column
		// writes still commit with the snapshot: set before, clear after.
		if err := setColumnsTx(ctx, tx, e.Repo, e.EntityType, e.EntityID, opts.Backend, opts.Watched); err != nil {
			return 0, err
		}
		if opts.ClearWatchedAfterAppend {
			if err := clearWatchedTx(ctx, tx, e.Repo, e.EntityType, e.EntityID); err != nil {
				return 0, err
			}
		}
	}
	if afterAppendHook != nil {
		if err := afterAppendHook(); err != nil {
			return 0, fmt.Errorf("store: write entity (%s,%s,%s): %w", e.Repo, e.EntityType, e.EntityID, err)
		}
	}
	if opts.FeedMarker != nil {
		// The marker commits with the entity write and its row (INV-ICD-19).
		if err := writeFeedMarkerTx(ctx, tx, *opts.FeedMarker); err != nil {
			return 0, err
		}
	}
	if opts.InTx != nil {
		if err := opts.InTx(ctx, tx); err != nil {
			return 0, err
		}
	}
	return newVersion, nil
}

// AppendEntityChange appends one change_log record for an entity other than
// the one being written, at that entity's CURRENT version, in one
// transaction. It does NOT bump the version (like SetAnnotation's record) and
// returns ErrNoEntity (matchable with errors.Is) when the entity row does not
// exist. It requires the new schema.
func (s *Store) AppendEntityChange(ctx context.Context, repo, entityType, entityID string, kinds []string, origin, at string) (int64, error) {
	if err := s.RequireNewSchema(ctx); err != nil {
		return 0, err
	}
	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("store: append entity change (%s,%s,%s): %w", repo, entityType, entityID, err)
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	seq, err := s.AppendEntityChangeTx(ctx, tx, repo, entityType, entityID, kinds, origin, at)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("store: append entity change (%s,%s,%s): %w", repo, entityType, entityID, err)
	}
	return seq, nil
}

// AppendEntityChangeTx is AppendEntityChange inside the caller's transaction:
// it begins and commits nothing, and (like every Tx method) uses only tx, never
// the pool, because the pool holds one connection. The caller has checked the
// schema.
func (s *Store) AppendEntityChangeTx(ctx context.Context, tx *sql.Tx, repo, entityType, entityID string, kinds []string, origin, at string) (int64, error) {
	wrap := func(err error) error {
		return fmt.Errorf("store: append entity change (%s,%s,%s): %w", repo, entityType, entityID, err)
	}
	var version int64
	err := tx.QueryRowContext(
		ctx,
		`SELECT version FROM entity WHERE repo = ? AND entity_type = ? AND entity_id = ?`,
		repo, entityType, entityID,
	).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, wrap(ErrNoEntity)
	}
	if err != nil {
		return 0, wrap(err)
	}
	return s.AppendChangeLogTx(ctx, tx, ChangeRecord{
		Repo: repo, EntityType: entityType, EntityID: entityID,
		Version: version, Kinds: kinds, Origin: origin, At: at,
	})
}

// conflict counts a lost race and builds the typed error.
func (s *Store) conflict(e Entity) error {
	s.conflicts.Add(1)
	return fmt.Errorf("store: write entity (%s,%s,%s): %w", e.Repo, e.EntityType, e.EntityID, ErrVersionConflict)
}

// AppendChangeLogTx appends r to change_log inside the caller's transaction
// and returns its seq (r.Seq is ignored). It is the append-only primitive:
// nothing updates or deletes rows here. A nil Kinds is stored as [].
//
// It is also the ONE place the delivery gate (INV-ICD-16) runs: when a gate
// scope is installed (SetGateScope) and the entity is in scope, the append is
// skipped (no row, no sequence consumed, no error, returned seq 0) unless the
// entity is watched in this transaction, where watched means the mark as it
// stood before this call or the mark r.SetWatched sets. r.SetBackend and
// r.SetWatched are written before the gate decision; r.ClearWatchedAfter is
// written after the append, so the closed or removed row of a watched entity
// is always appended.
func (s *Store) AppendChangeLogTx(ctx context.Context, tx *sql.Tx, r ChangeRecord) (int64, error) {
	kinds := r.Kinds
	if kinds == nil {
		kinds = []string{}
	}
	kindsJSON, err := json.Marshal(kinds)
	if err != nil {
		return 0, fmt.Errorf("store: append change_log: encode kinds: %w", err)
	}
	gated, err := s.gateDecision(ctx, tx, r)
	if err != nil {
		return 0, err
	}
	if err := setColumnsTx(ctx, tx, r.Repo, r.EntityType, r.EntityID, r.SetBackend, r.SetWatched); err != nil {
		return 0, err
	}
	var seq int64
	if !gated {
		res, err := tx.ExecContext(
			ctx,
			`INSERT INTO change_log (repo, entity_type, entity_id, version, kinds, origin, at)
			 VALUES (?, ?, ?, ?, ?, ?, ?)`,
			r.Repo, r.EntityType, r.EntityID, r.Version, string(kindsJSON), r.Origin, r.At,
		)
		if err != nil {
			return 0, fmt.Errorf("store: append change_log (%s,%s,%s): %w", r.Repo, r.EntityType, r.EntityID, err)
		}
		seq, err = res.LastInsertId()
		if err != nil {
			return 0, fmt.Errorf("store: append change_log (%s,%s,%s): %w", r.Repo, r.EntityType, r.EntityID, err)
		}
	}
	if r.ClearWatchedAfter {
		if err := clearWatchedTx(ctx, tx, r.Repo, r.EntityType, r.EntityID); err != nil {
			return 0, err
		}
	}
	return seq, nil
}

// gateDecision reports whether the delivery gate withholds r's append. With no
// scope installed, or an entity row that does not exist, nothing is withheld.
// It reads the entity's columns as they stand BEFORE this write's column sets.
func (s *Store) gateDecision(ctx context.Context, tx *sql.Tx, r ChangeRecord) (bool, error) {
	scope := s.gateScope.Load()
	if scope == nil {
		return false, nil
	}
	backend, watched, found, err := gateColumns(ctx, tx, r.Repo, r.EntityType, r.EntityID)
	if err != nil {
		return false, fmt.Errorf("store: append change_log (%s,%s,%s): read gate columns: %w", r.Repo, r.EntityType, r.EntityID, err)
	}
	if !found {
		return false, nil
	}
	if r.SetBackend != nil {
		backend = *r.SetBackend
	}
	if r.SetWatched != nil && *r.SetWatched {
		watched = true
	}
	inScope, err := (*scope)(tx, r.Repo, r.EntityType, r.EntityID, backend)
	if err != nil {
		return false, fmt.Errorf("store: append change_log (%s,%s,%s): gate scope: %w", r.Repo, r.EntityType, r.EntityID, err)
	}
	return inScope && !watched, nil
}

// ListChangesAfter returns change_log records of entityType with seq >
// afterSeq, ascending by seq, at most limit of them (limit <= 0 means no
// limit).
func (s *Store) ListChangesAfter(ctx context.Context, entityType string, afterSeq int64, limit int) ([]ChangeRecord, error) {
	return s.queryChanges(
		ctx,
		`SELECT seq, repo, entity_type, entity_id, version, kinds, origin, at
		 FROM change_log WHERE entity_type = ? AND seq > ? ORDER BY seq ASC LIMIT ?`,
		entityType, afterSeq, limitArg(limit),
	)
}

// ChangeKindCount is the number of change_log records of one (kind, origin)
// pair; a record carrying several kinds counts once under each.
type ChangeKindCount struct {
	Kind   string
	Origin string
	Count  int64
}

// ChangeKindStats is one entity type's change_log summary: its records counted
// by (kind, origin), sorted by (kind, origin), and its highest seq.
type ChangeKindStats struct {
	Counts []ChangeKindCount
	MaxSeq int64
}

// ChangeKindCountsAll aggregates, inside SQLite and in ONE pass over the log,
// the change_log records of every entity type by (kind, origin) and the highest
// seq of each type. It is ListChangesAfter(type, 0, 0) for every type reduced to
// what the change-flow observation needs, without loading a single row. A type
// with no record is absent from the map.
func (s *Store) ChangeKindCountsAll(ctx context.Context) (map[string]ChangeKindStats, error) {
	if err := s.RequireNewSchema(ctx); err != nil {
		return nil, err
	}
	rows, err := s.sql.QueryContext(
		ctx,
		`SELECT c.entity_type, j.value, c.origin, COUNT(*), MAX(c.seq)
		 FROM change_log c, json_each(c.kinds) j
		 GROUP BY c.entity_type, j.value, c.origin
		 ORDER BY c.entity_type, j.value, c.origin`,
	)
	if err != nil {
		return nil, fmt.Errorf("store: count change_log kinds: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]ChangeKindStats{}
	for rows.Next() {
		var typ string
		var k ChangeKindCount
		var top int64
		if err := rows.Scan(&typ, &k.Kind, &k.Origin, &k.Count, &top); err != nil {
			return nil, fmt.Errorf("store: scan change_log kind count: %w", err)
		}
		st := out[typ]
		st.Counts = append(st.Counts, k)
		if top > st.MaxSeq {
			st.MaxSeq = top
		}
		out[typ] = st
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: count change_log kinds: %w", err)
	}
	return out, nil
}

// ListEntityHistory returns one entity's change_log records, newest first,
// at most limit of them (limit <= 0 means no limit).
func (s *Store) ListEntityHistory(ctx context.Context, repo, entityType, entityID string, limit int) ([]ChangeRecord, error) {
	return s.queryChanges(
		ctx,
		`SELECT seq, repo, entity_type, entity_id, version, kinds, origin, at
		 FROM change_log WHERE repo = ? AND entity_type = ? AND entity_id = ? ORDER BY seq DESC LIMIT ?`,
		repo, entityType, entityID, limitArg(limit),
	)
}

// limitArg maps a non-positive limit to SQLite's "no limit" (-1).
func limitArg(limit int) int {
	if limit <= 0 {
		return -1
	}
	return limit
}

func (s *Store) queryChanges(ctx context.Context, query string, args ...any) ([]ChangeRecord, error) {
	if err := s.RequireNewSchema(ctx); err != nil {
		return nil, err
	}
	rows, err := s.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list change_log: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []ChangeRecord
	for rows.Next() {
		var r ChangeRecord
		var kinds string
		if err := rows.Scan(&r.Seq, &r.Repo, &r.EntityType, &r.EntityID, &r.Version, &kinds, &r.Origin, &r.At); err != nil {
			return nil, fmt.Errorf("store: scan change_log row: %w", err)
		}
		if err := json.Unmarshal([]byte(kinds), &r.Kinds); err != nil {
			return nil, fmt.Errorf("store: decode change_log kinds %q: %w", kinds, err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list change_log: %w", err)
	}
	return out, nil
}

// LatestChangeAt returns, per entity of entityType, the newest change_log.at
// (max(at), RFC3339 as written) keyed by entity id. An entity with no
// change_log row is absent from the map: change_log is pruned and a reset or
// backfilled entity may hold none. Nothing is stored for this: it is derived
// on every read, so no column can drift from the log. It requires the new
// schema.
func (s *Store) LatestChangeAt(ctx context.Context, entityType string) (map[string]string, error) {
	if err := s.RequireNewSchema(ctx); err != nil {
		return nil, err
	}
	rows, err := s.sql.QueryContext(
		ctx,
		`SELECT entity_id, MAX(at) FROM change_log WHERE entity_type = ? GROUP BY entity_id`,
		entityType,
	)
	if err != nil {
		return nil, fmt.Errorf("store: latest change_log time: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := map[string]string{}
	for rows.Next() {
		var id, at string
		if err := rows.Scan(&id, &at); err != nil {
			return nil, fmt.Errorf("store: scan latest change_log time: %w", err)
		}
		out[id] = at
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: latest change_log time: %w", err)
	}
	return out, nil
}
