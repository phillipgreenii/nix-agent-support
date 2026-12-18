package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The matter entity's store side (schema version 2 only).
//
// A matter is an entity row of type matter that pg-desk itself owns: nothing
// gathers or hydrates it, and only the matter verbs and import write it. A
// matter write is ONE transaction (MatterTx) that allocates the id on create,
// writes the row, replaces the matter's derived:matter xref rows so they equal
// its links, and appends its change record; it runs under the one group lock
// (MatterLock) because id allocation and the cycle and related checks read
// other matters. This package knows nothing of the facts document beyond its
// bytes: the model (validation, link rules) lives with the caller, which hands
// the rows in as XrefLink stubs.

// EntityTypeMatter is the entity type of a matter.
const EntityTypeMatter = "matter"

// The matter meta keys: the last id issued (absent means 0) and the time of
// the last complete export.
const (
	MetaKeyMatterLastID       = "matter.last_id"
	MetaKeyMatterLastExportAt = "matter.last_export_at"
)

// MatterMaxID is the highest id a matter may take: 2^53-1, the largest
// integer every JSON reader reads exactly. Write refuses to allocate past it
// and refuses an explicit id above it, so the counter can never wrap to a
// negative id; import refuses an id or counter above it (INV-MATTER-1).
const MatterMaxID int64 = 1<<53 - 1

// ErrMatterIDsExhausted is the refusal of an allocation when the counter has
// reached MatterMaxID.
var ErrMatterIDsExhausted = errors.New("no matter id is left: the counter is at its maximum")

const (
	// matterOrigin is the change-record origin of every matter write.
	matterOrigin = "pg-desk"
	// matterXrefOrigin is the origin of a matter's derived rows.
	matterXrefOrigin = xrefDerivedPrefix + EntityTypeMatter
	// MatterXrefOrigin is matterXrefOrigin for a caller that compares a
	// matter's derived rows (doctor's link-row gate).
	MatterXrefOrigin = matterXrefOrigin
)

// MatterLock takes the one matter group lock, keyed (repo, matter, *), in the
// store's own directory, so every process and store handle on the store shares
// it. A timeout <= 0 means LockDefaultTimeout; a wait that times out returns an
// error wrapping ErrLockTimeout. The caller MUST call unlock exactly once.
func MatterLock(st *Store, repo string, timeout time.Duration) (unlock func(), err error) {
	return NewLocker(LockerOptions{LockDir: filepath.Dir(st.Path()), Timeout: timeout}).Lock(repo, EntityTypeMatter, "*")
}

// MatterTxn is one matter write transaction, handed to MatterTx's fn. It is
// valid only inside fn and uses only its own transaction (the pool holds one
// connection, so a pool call from fn would deadlock).
type MatterTxn struct {
	s        *Store
	ctx      context.Context
	tx       *sql.Tx
	repo     string
	feedCols string
}

// MatterTx runs fn inside one write transaction on repo's matters: it commits
// when fn returns nil and rolls back otherwise, so every Write, ReplaceRows
// and counter change of fn commits or rolls back together. The caller holds
// MatterLock around it. The transaction takes the store's write lock when it
// begins (waiting at most the busy timeout for another writer), so a writer
// that does not take MatterLock cannot invalidate what fn has read.
func (s *Store) MatterTx(ctx context.Context, repo string, fn func(t *MatterTxn) error) error {
	if err := s.RequireNewSchema(ctx); err != nil {
		return err
	}
	// Read through the pool BEFORE the transaction holds the one connection.
	feedCols, err := s.issueFeedSelect(ctx)
	if err != nil {
		return err
	}
	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return matterBusyOr(err, "begin")
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	// Take the store's write lock BEFORE the first read, which makes this
	// transaction behave as BEGIN IMMEDIATE. MatterLock serializes matter
	// writers only; every other writer (serve, run, sweep, annotations,
	// heartbeat) can commit at any time. A deferred transaction that reads and
	// then writes after such a commit fails at once with SQLITE_BUSY_SNAPSHOT
	// (517), which busy_timeout does not wait out. A write statement as the
	// first statement instead waits its turn under busy_timeout, because the
	// transaction holds no snapshot yet, and from then on no other writer can
	// commit until this one ends. Nothing changes: the value is set to itself,
	// and a missing key matches no row (the statement still takes the lock).
	// The handle's driver has one begin mode per connection, so a literal
	// BEGIN IMMEDIATE would need a second connection; this keeps the one
	// writer connection and every *sql.Tx helper (as annotation_kv.go does).
	if _, err := tx.ExecContext(ctx, `UPDATE meta SET value = value WHERE key = ?`, MetaKeyMatterLastID); err != nil {
		return matterBusyOr(err, "take the write lock")
	}
	if err := fn(&MatterTxn{s: s, ctx: ctx, tx: tx, repo: repo, feedCols: feedCols}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: matter transaction: commit: %w", err)
	}
	return nil
}

// ErrBusy marks a matter transaction that could not start because another
// writer (serve, a sweep) held the store's write lock past busy_timeout:
// nothing was written and a retry is safe.
var ErrBusy = errors.New("store: the store is busy")

// matterBusyOr wraps err of step: a SQLite busy or locked error is ErrBusy.
func matterBusyOr(err error, step string) error {
	msg := err.Error()
	if strings.Contains(msg, "database is locked") || strings.Contains(msg, "SQLITE_BUSY") {
		return fmt.Errorf("%w: matter transaction: %s: %v", ErrBusy, step, err)
	}
	return fmt.Errorf("store: matter transaction: %s: %w", step, err)
}

// MatterWrite is one matter row write.
type MatterWrite struct {
	// ID is the matter id; 0 allocates the next one from the counter. An
	// explicit ID above the counter raises the counter to it.
	ID int64
	// Facts is the facts document, stored as given; content_hash is its
	// sha256.
	Facts json.RawMessage
	// ExpectedVersion is the version the caller read (0 for an absent row);
	// a mismatch is ErrVersionConflict.
	ExpectedVersion int64
	// ImportVersion, when > 0, is the version written instead of
	// ExpectedVersion+1. It is meant for an id with no stored row (with
	// ExpectedVersion 0): import inserts only absent ids, an identical stored
	// matter goes through ReplaceRows, and a differing one is a conflict the
	// caller refuses before writing.
	ImportVersion int64
	// FirstSeenAt is the first_seen_at an insert stamps; empty means At. An
	// update never rewrites it.
	FirstSeenAt string
	// Kind is the change record's kind and is required: every Write changes
	// the facts, bumps the version and appends one record. A write that would
	// change nothing does not call Write (the no-op paths use ReplaceRows), so
	// an empty Kind is refused and nothing is written.
	Kind string
	// Active is the active column: true while open.
	Active bool
	// Links are the matter's rows as stubs ({ToType, ToID, Relation}); Write
	// stamps the rest.
	Links []XrefLink
	// At is the write's time: as_of, the record's at and the rows' times.
	At string
}

// Write writes one matter row and returns its id and new version: it
// allocates the id when w.ID is 0, writes the row (repo, as_of = At,
// content_hash = sha256 of the facts, active, first_seen_at = FirstSeenAt or
// At on insert, stale 0, the hydration and feed columns NULL), replaces the
// matter's derived:matter rows with w.Links stamped from the matter, and
// appends one record of w.Kind (origin pg-desk) at the new version. An empty
// Kind is refused before anything is written.
func (t *MatterTxn) Write(w MatterWrite) (id, version int64, err error) {
	if w.ID < 0 {
		return 0, 0, fmt.Errorf("store: write matter: id %d is not positive", w.ID)
	}
	if w.ID > MatterMaxID {
		return 0, 0, fmt.Errorf("store: write matter: id %d is above the highest matter id %d", w.ID, MatterMaxID)
	}
	if w.At == "" {
		return 0, 0, fmt.Errorf("store: write matter %d: no time", w.ID)
	}
	if w.Kind == "" {
		return 0, 0, fmt.Errorf("store: write matter %d: no change kind (a write that changes nothing uses ReplaceRows)", w.ID)
	}
	if !json.Valid(w.Facts) {
		return 0, 0, fmt.Errorf("store: write matter %d: facts are not valid JSON", w.ID)
	}
	id = w.ID
	if id == 0 {
		last, err := t.Counter()
		if err != nil {
			return 0, 0, err
		}
		// last+1 would pass the bound (or wrap at the int64 maximum): refuse
		// before anything is written.
		if last >= MatterMaxID || last < 0 {
			return 0, 0, fmt.Errorf("store: write matter: %w (%d)", ErrMatterIDsExhausted, last)
		}
		id = last + 1
	}
	sum := sha256.Sum256(w.Facts)
	e := Entity{
		Repo: t.repo, EntityType: EntityTypeMatter, EntityID: strconv.FormatInt(id, 10),
		Facts: string(w.Facts), AsOf: w.At, ContentHash: hex.EncodeToString(sum[:]),
	}
	version, err = t.s.writeEntityTx(t.ctx, t.tx, entityWrite{
		e: e, expectedVersion: w.ExpectedVersion, state: &entityState{active: w.Active},
		kinds: []string{w.Kind}, origin: matterOrigin, at: w.At,
		explicitVersion: w.ImportVersion, firstSeenAt: w.FirstSeenAt,
	})
	if err != nil {
		return 0, 0, err
	}
	// The counter advances only once the row is written, in this transaction.
	if err := t.RaiseCounter(id); err != nil {
		return 0, 0, err
	}
	if err := t.replaceRows(e.EntityID, w.Links, w.At); err != nil {
		return 0, 0, err
	}
	return id, version, nil
}

// ReplaceRows makes links (stubs, stamped as Write stamps them) the matter's
// derived:matter rows, and writes nothing else: no version, no record. It
// returns ErrNoEntity (wrapped) when the matter does not exist.
func (t *MatterTxn) ReplaceRows(id int64, links []XrefLink, at string) error {
	if _, found, err := t.Get(id); err != nil {
		return err
	} else if !found {
		return fmt.Errorf("store: replace matter %d rows: %w", id, ErrNoEntity)
	}
	return t.replaceRows(strconv.FormatInt(id, 10), links, at)
}

func (t *MatterTxn) replaceRows(entityID string, links []XrefLink, at string) error {
	stamped := make([]XrefLink, 0, len(links))
	for _, l := range links {
		l.Repo, l.FromType, l.FromID, l.Origin = t.repo, EntityTypeMatter, entityID, matterXrefOrigin
		l.FirstSeen, l.LastConfirmed = at, at
		stamped = append(stamped, l)
	}
	return t.s.ReplaceDerivedXrefsTx(t.ctx, t.tx, t.repo, EntityTypeMatter, entityID, stamped)
}

// Get returns matter id of the transaction's repo, or found=false.
func (t *MatterTxn) Get(id int64) (Entity, bool, error) {
	var e Entity
	err := scanEntity(t.tx.QueryRowContext(
		t.ctx,
		entitySelect(t.feedCols)+` WHERE repo = ? AND entity_type = ? AND entity_id = ?`,
		t.repo, EntityTypeMatter, strconv.FormatInt(id, 10),
	), &e)
	if errors.Is(err, sql.ErrNoRows) {
		return Entity{}, false, nil
	}
	if err != nil {
		return Entity{}, false, fmt.Errorf("store: get matter %d: %w", id, err)
	}
	return e, true, nil
}

// List returns every matter of the transaction's repo in numeric id order.
func (t *MatterTxn) List() ([]Entity, error) {
	rows, err := t.tx.QueryContext(t.ctx, matterListQuery(t.feedCols), t.repo, EntityTypeMatter)
	if err != nil {
		return nil, fmt.Errorf("store: list matters: %w", err)
	}
	return scanEntities(rows, "list matters")
}

// ListMatters is List for a read-only caller: every matter of repo, in numeric
// id order, read without a transaction.
func (s *Store) ListMatters(ctx context.Context, repo string) ([]Entity, error) {
	if err := s.RequireNewSchema(ctx); err != nil {
		return nil, err
	}
	feedCols, err := s.issueFeedSelect(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.sql.QueryContext(ctx, matterListQuery(feedCols), repo, EntityTypeMatter)
	if err != nil {
		return nil, fmt.Errorf("store: list matters: %w", err)
	}
	return scanEntities(rows, "list matters")
}

// ListAllMatters returns every matter the store holds, in every repository,
// in numeric id order (the id counter is store-wide). It is the read of
// `status` and `doctor`, which report on the store, not on one repository.
func (s *Store) ListAllMatters(ctx context.Context) ([]Entity, error) {
	if err := s.RequireNewSchema(ctx); err != nil {
		return nil, err
	}
	feedCols, err := s.issueFeedSelect(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.sql.QueryContext(ctx, entitySelect(feedCols)+` WHERE entity_type = ? ORDER BY CAST(entity_id AS INTEGER), entity_id, repo`, EntityTypeMatter)
	if err != nil {
		return nil, fmt.Errorf("store: list matters: %w", err)
	}
	return scanEntities(rows, "list matters")
}

// LastMatterChangeAt returns the time of the newest matter change record
// carrying kind (the last import, for kind matter_imported), or found=false
// when there is none. Matter records are never pruned, so the answer does not
// age out.
func (s *Store) LastMatterChangeAt(ctx context.Context, kind string) (at string, found bool, err error) {
	if err := s.RequireNewSchema(ctx); err != nil {
		return "", false, err
	}
	err = s.sql.QueryRowContext(
		ctx,
		`SELECT c.at FROM change_log c, json_each(c.kinds) j
		 WHERE c.entity_type = ? AND j.value = ? ORDER BY c.seq DESC LIMIT 1`,
		EntityTypeMatter, kind,
	).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("store: last %s record: %w", kind, err)
	}
	return at, true, nil
}

func matterListQuery(feedCols string) string {
	return entitySelect(feedCols) + ` WHERE repo = ? AND entity_type = ? ORDER BY CAST(entity_id AS INTEGER), entity_id`
}

// LinksTo returns every xref row arriving at (repo, toType, toID), any origin,
// read inside the transaction: the children of a matter (parent rows), the
// matters that include an item, and an issue's source link to a matter.
func (t *MatterTxn) LinksTo(repo, toType, toID string) ([]XrefLink, error) {
	rows, err := t.tx.QueryContext(t.ctx, xrefLinksQuery(`WHERE repo = ? AND to_type = ? AND to_id = ?`), repo, toType, toID)
	if err != nil {
		return nil, fmt.Errorf("store: list xref links: %w", err)
	}
	return scanXrefLinks(rows)
}

// Counter returns the last matter id issued (0 when none was).
func (t *MatterTxn) Counter() (int64, error) {
	var v string
	err := t.tx.QueryRowContext(t.ctx, `SELECT value FROM meta WHERE key = ?`, MetaKeyMatterLastID).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("store: read %s: %w", MetaKeyMatterLastID, err)
	}
	return parseMatterCounter(v)
}

// RaiseCounter sets the counter to atLeast when it is lower, in one
// statement; it never lowers it.
func (t *MatterTxn) RaiseCounter(atLeast int64) error {
	if _, err := t.tx.ExecContext(
		t.ctx,
		`INSERT INTO meta (key, value) VALUES (?, ?)
		 ON CONFLICT (key) DO UPDATE SET value =
		   CAST(MAX(CAST(meta.value AS INTEGER), CAST(excluded.value AS INTEGER)) AS TEXT)`,
		MetaKeyMatterLastID, strconv.FormatInt(atLeast, 10),
	); err != nil {
		return fmt.Errorf("store: raise %s: %w", MetaKeyMatterLastID, err)
	}
	return nil
}

// MatterCounter is Counter for a read-only caller.
func (s *Store) MatterCounter(ctx context.Context) (int64, error) {
	v, found, err := s.GetMeta(ctx, MetaKeyMatterLastID)
	if err != nil || !found {
		return 0, err
	}
	return parseMatterCounter(v)
}

func parseMatterCounter(v string) (int64, error) {
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("store: %s holds %q, not a count", MetaKeyMatterLastID, v)
	}
	return n, nil
}

// SetMatterExportedAt records at as the time of the last complete export.
func (s *Store) SetMatterExportedAt(ctx context.Context, at string) error {
	return s.SetMeta(ctx, MetaKeyMatterLastExportAt, at)
}

// MatterExportedAt returns the time of the last complete export, or
// found=false when none was recorded.
func (s *Store) MatterExportedAt(ctx context.Context) (at string, found bool, err error) {
	return s.GetMeta(ctx, MetaKeyMatterLastExportAt)
}
