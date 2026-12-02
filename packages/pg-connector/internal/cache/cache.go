// cache.go: pg-connector's umbrella-owned entity cache engine (phase 14) —
// a self-contained internal store, its eviction rules, and its two
// opt-out checks [design: docket design field, "Design elements", "The
// deferred entity cache"; design of record section 5.6]. This file has NO
// CLI surface of its own — mirroring how ledger.go shipped in phase 8 —
// it produces a Go API that a later packet wires into show/list/changes
// and a cache verb group.
//
// On-disk layout (freedom boundary — same class as ledger.go's own "not
// decided by the design beyond flock + temp-file-and-rename"): one JSON
// file per CacheKey under $XDG_STATE_HOME/pg-connector/cache/ (the same
// XDG resolution ledgerDir already uses, a sibling directory to
// ledger/), named "<type>__<backend>.json" — the same double-underscore
// convention ledgerFileName uses (ledgerKeySeparator, reused here
// unchanged), with two fields instead of three: no query, since the
// cache is "one file per type and backend", not per query [design:
// section 5.6]. Concurrency reuses the exact same flock-on-sibling-
// lock-file (lockPath) plus temp-file-and-rename write ledger.go's own
// loadLedger/saveLedger already use, rather than inventing a second
// concurrency primitive.
//
// The cache holds full entity copies, not just hashes (unlike the
// ledger): it exists precisely so a later packet's list/show can answer
// from local state when a backend answers unavailable [design: section
// 5.6]. The umbrella caching its own copy of what a stateless backend
// already returned does not weaken D3 (statelessness) — the backend
// itself gains no store; only the umbrella does.
package cache

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gofrs/flock"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/ledger"
)

// CacheKey identifies one persisted cache file: one per (type, backend) —
// no query, unlike LedgerKey (design: section 5.6, "one file per type and
// backend").
type Ref struct{ Type, Backend string }

// CacheLevel says how much of an entity a cache entry holds (INV-CACHE-2):
// a summary is what a backend's list returns, a detail is what its show
// returns. The two share one id key space, so the level is what keeps a
// list summary from being served to a caller that asked for the full entity.
type Level string

const (
	// CacheLevelSummary is list-level content. It is also how an entry
	// persisted before levels existed reads: the conservative choice, since
	// such an entry could have been written by either path.
	LevelSummary Level = "summary"
	// CacheLevelDetail is show-level content, the only level that satisfies
	// a show read-through or the show stale fallback.
	LevelDetail Level = "detail"
)

// CacheEntry is one entity's cached state.
type Entry struct {
	Content    json.RawMessage `json:"content"`
	AsOf       time.Time       `json:"as_of"`
	LastAccess time.Time       `json:"last_access"`
	RemovedAt  *time.Time      `json:"removed_at,omitempty"` // nil unless tombstoned
	// Level is the level of Content; empty (an entry written before levels
	// existed) reads as CacheLevelSummary.
	Level Level `json:"level,omitempty"`
	// RefreshedAt is the refresher's own freshness stamp (INV-CACHE-6): when
	// the changes refresher last confirmed this entity at the origin, at any
	// level. It exists because a summary fetched by the batched show_many op
	// must count as fresh for the refresher without becoming a detail answer:
	// a summary write never replaces or re-stamps a live detail entry
	// (INV-CACHE-2), so AsOf alone would leave the entity looking aged and the
	// refresher would refetch it every pass. Nothing but the refresher's young
	// test (Cache.RefreshYoung) reads it: show read-through, the stale fallback
	// and eviction ignore it, so it cannot change what a detail entry means.
	// Nil for an entry the refresher never confirmed.
	RefreshedAt *time.Time `json:"refreshed_at,omitempty"`
}

// level reports e's effective level, mapping the legacy empty value to
// CacheLevelSummary.
func (e Entry) EffectiveLevel() Level {
	if e.Level == LevelDetail {
		return LevelDetail
	}
	return LevelSummary
}

// Cache is the full persisted state for one (type, backend). Entries is a
// single, entity-kind-agnostic field — exactly like Ledger.Entries — never
// split into a per-entity-kind map field (no PRs/Issues/etc. map fields
// here).
type Cache struct {
	Entries map[string]Entry `json:"entries"`
}

// cacheDirName is the sibling directory to ledgerDirName ("ledger") under
// the same ledgerSubdir root; cacheFileName reuses ledgerKeySeparator
// directly (same "__" convention, no reason to redefine it).
const DirName = "cache"

// cacheDir resolves the directory every cache file lives under, mirroring
// ledgerDir's own XDG_STATE_HOME resolution (falling back to
// ~/.local/state/pg-connector/cache).
func Dir() (string, error) {
	if xdg := os.Getenv("XDG_STATE_HOME"); xdg != "" {
		return filepath.Join(xdg, ledger.Subdir, DirName), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cache: resolve home directory: %w", err)
	}
	return filepath.Join(home, ".local", "state", ledger.Subdir, DirName), nil
}

// cacheFileName is key's on-disk filename: "<type>__<backend>.json",
// reusing ledgerFileName's own separator constant.
func cacheFileName(key Ref) string {
	return strings.Join([]string{key.Type, key.Backend}, ledger.KeySeparator) + ".json"
}

// cacheKeyFromFileName decodes a filename produced by cacheFileName back
// into a CacheKey. Returns (_, false) for anything that doesn't match the
// exact "<type>__<backend>.json" shape (e.g. a stray non-cache file
// dropped into the same directory) — ListCacheKeys skips those rather
// than erroring, mirroring ledgerKeyFromFileName's own convention.
func cacheKeyFromFileName(name string) (Ref, bool) {
	if !strings.HasSuffix(name, ".json") {
		return Ref{}, false
	}
	trimmed := strings.TrimSuffix(name, ".json")
	parts := strings.Split(trimmed, ledger.KeySeparator)
	if len(parts) != 2 {
		return Ref{}, false
	}
	return Ref{Type: parts[0], Backend: parts[1]}, true
}

// cachePath resolves the on-disk path for key.
func Path(key Ref) (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, cacheFileName(key)), nil
}

// newEmptyCache returns a zero-value *Cache with Entries initialized
// non-nil, used by loadCache when no file exists yet.
func NewEmpty() *Cache {
	return &Cache{Entries: map[string]Entry{}}
}

// loadCache reads key's cache file, returning a zero-value *Cache
// (Entries non-nil, empty) if the file does not exist yet. lockPath is
// ledger.go's own helper (path + ".lock"), reused unchanged.
func Load(key Ref) (*Cache, error) {
	path, err := Path(key)
	if err != nil {
		return nil, err
	}

	fl := flock.New(ledger.LockPath(path))
	if err := fl.Lock(); err != nil {
		return nil, fmt.Errorf("cache: lock %s: %w", path, err)
	}
	defer func() { _ = fl.Unlock() }()
	return readCacheLocked(path)
}

// readCacheLocked reads and decodes the cache file at path; the caller holds
// the flock.
func readCacheLocked(path string) (*Cache, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return NewEmpty(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("cache: read %s: %w", path, err)
	}

	var c Cache
	if err := json.Unmarshal(data, &c); err != nil {
		if qerr := ledger.QuarantineCorrupt(path, err); qerr != nil {
			return nil, fmt.Errorf("cache: decode %s: %w (quarantine failed: %v)", path, err, qerr)
		}
		return NewEmpty(), nil
	}
	if c.Entries == nil {
		c.Entries = map[string]Entry{}
	}
	return &c, nil
}

// cacheSaves counts saveCache calls in this process. It exists so a test can
// pin that a listing is written back with ONE save rather than one per entity
// (bead pg2-z0qfu); nothing in production reads it.
var Saves atomic.Int64

// saveCache writes c for key via flock-on-sibling-lock-file plus
// temp-file-and-rename, mirroring saveLedger exactly.
func Save(key Ref, c *Cache) error {
	path, err := Path(key)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("cache: create cache dir %s: %w", dir, err)
	}

	fl := flock.New(ledger.LockPath(path))
	if err := fl.Lock(); err != nil {
		return fmt.Errorf("cache: lock %s: %w", path, err)
	}
	defer func() { _ = fl.Unlock() }()
	return writeCacheLocked(path, c)
}

// writeCacheLocked encodes c and writes it to path; the caller holds the flock.
func writeCacheLocked(path string, c *Cache) error {
	Saves.Add(1)
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("cache: encode %s: %w", path, err)
	}

	if err := ledger.WriteFileAtomicTemp(path, data, ".cache-*.tmp"); err != nil {
		return fmt.Errorf("cache: write %s: %w", path, err)
	}
	return nil
}

// updateCache is a read-modify-write of key's cache under ONE hold of its
// flock: it reads the CURRENT file, applies fn, and writes the result back
// when fn returns true. A load, a change and a later save taken as separate
// lock holds let two writers read the same snapshot and the second save
// overwrite the first (a lost tombstone, a lost entry), so every cache
// writer uses this. Unlike the ledger cycle there is no backend call inside
// fn, so holding the lock for it costs only the file read and write.
func Update(key Ref, fn func(*Cache) bool) error {
	path, err := Path(key)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("cache: create cache dir %s: %w", dir, err)
	}
	fl := flock.New(ledger.LockPath(path))
	if err := fl.Lock(); err != nil {
		return fmt.Errorf("cache: lock %s: %w", path, err)
	}
	defer func() { _ = fl.Unlock() }()
	c, err := readCacheLocked(path)
	if err != nil {
		return err
	}
	if !fn(c) {
		return nil
	}
	return writeCacheLocked(path, c)
}

// deleteCache removes key's on-disk cache file (and its lock file)
// entirely.
func Delete(key Ref) error {
	path, err := Path(key)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("cache: remove %s: %w", path, err)
	}
	if err := os.Remove(ledger.LockPath(path)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("cache: remove lock file for %s: %w", path, err)
	}
	return nil
}

// ListCacheKeys enumerates every persisted (type, backend) key currently
// on disk under $XDG_STATE_HOME/pg-connector/cache/, mirroring
// ListLedgerKeys' own scan-and-decode convention. An absent cache
// directory (no cache has ever been written) returns (nil, nil), not an
// error.
func ListKeys() ([]Ref, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cache: list %s: %w", dir, err)
	}
	var out []Ref
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if strings.HasSuffix(e.Name(), ".lock") {
			continue
		}
		key, ok := cacheKeyFromFileName(e.Name())
		if !ok {
			continue
		}
		out = append(out, key)
	}
	return out, nil
}

// Get returns the entry's Content/AsOf and ok=true only when an entry
// exists, is NOT tombstoned (RemovedAt == nil), and now.Sub(AsOf) <=
// maxAge. It does NOT update LastAccess as a side effect of loading the
// struct from disk -- callers that intend to serve the entry (a real
// cache hit used to answer a request) call MarkAccessed separately so a
// read-only inspector (e.g. a future "cache show" verb) never perturbs
// LRU ordering just by looking.
func (c *Cache) Get(id string, maxAge time.Duration, now time.Time) (content json.RawMessage, asOf time.Time, ok bool) {
	entry, exists := c.Entries[id]
	if !exists || entry.RemovedAt != nil {
		return nil, time.Time{}, false
	}
	if now.Sub(entry.AsOf) > maxAge {
		return nil, time.Time{}, false
	}
	return entry.Content, entry.AsOf, true
}

// GetDetail is Get restricted to a detail-level entry (INV-CACHE-2): it
// reports ok=false for a summary-level entry however young it is, because a
// summary must never be served to a caller that asked for the full entity.
func (c *Cache) GetDetail(id string, maxAge time.Duration, now time.Time) (content json.RawMessage, asOf time.Time, ok bool) {
	entry, exists := c.Entries[id]
	if !exists || entry.RemovedAt != nil || entry.EffectiveLevel() != LevelDetail {
		return nil, time.Time{}, false
	}
	if now.Sub(entry.AsOf) > maxAge {
		return nil, time.Time{}, false
	}
	return entry.Content, entry.AsOf, true
}

// RefreshYoung is the refresher's young test (INV-CACHE-6): it reports whether
// the changes refresher confirmed id at the origin within maxAge of now, so a
// tracked member needs no fetch. An entry counts when it is live and either its
// refresher stamp (RefreshedAt, set by PutRefreshed for a summary or a detail
// the refresher fetched) or, for a detail-level entry, its own as_of is within
// maxAge. It deliberately does NOT treat a summary entry's as_of as a
// confirmation: an ordinary list write is not the refresher's fetch.
//
// It is separate from GetDetail on purpose. GetDetail answers "may a show be
// served from this entry", which only a detail entry within read_ttl can
// satisfy; RefreshYoung answers "does the refresher need to ask the origin",
// which a summary refresh also settles. A summary refresh therefore moves this
// test and leaves GetDetail exactly as it was.
func (c *Cache) RefreshYoung(id string, maxAge time.Duration, now time.Time) bool {
	entry, ok := c.Entries[id]
	if !ok || entry.RemovedAt != nil {
		return false
	}
	var basis time.Time
	if entry.EffectiveLevel() == LevelDetail {
		basis = entry.AsOf
	}
	if entry.RefreshedAt != nil && entry.RefreshedAt.After(basis) {
		basis = *entry.RefreshedAt
	}
	return !basis.IsZero() && now.Sub(basis) <= maxAge
}

// PutRefreshed is PutLevel for an entity the changes refresher fetched: it
// writes the content exactly as PutLevel does (a summary never replaces a live
// detail entry's content) and then stamps the entry's RefreshedAt with asOf,
// the time the origin was read, never moving an existing stamp backwards.
func (c *Cache) PutRefreshed(id string, content json.RawMessage, asOf, now time.Time, level Level) {
	c.PutLevel(id, content, asOf, now, level)
	entry := c.Entries[id]
	if entry.RefreshedAt == nil || asOf.After(*entry.RefreshedAt) {
		stamp := asOf
		entry.RefreshedAt = &stamp
		c.Entries[id] = entry
	}
}

// MarkAccessed updates id's LastAccess to now. No-op if id is absent.
func (c *Cache) MarkAccessed(id string, now time.Time) {
	entry, ok := c.Entries[id]
	if !ok {
		return
	}
	entry.LastAccess = now
	c.Entries[id] = entry
}

// Put stores/overwrites a live entity's content and as-of time, clearing
// any prior tombstone on that id (a re-added entity is no longer removed)
// and setting LastAccess to now. Put never evicts on its own -- eviction
// is Evict's job, called separately, mirroring Ledger.Refresh/Evict's own
// separation of concerns.
//
// Put stores summary-level content; PutLevel names the level explicitly.
func (c *Cache) Put(id string, content json.RawMessage, asOf, now time.Time) {
	c.PutLevel(id, content, asOf, now, LevelSummary)
}

// PutLevel is Put with an explicit level (INV-CACHE-2). A detail write
// always replaces the entry. A summary write NEVER replaces or downgrades a
// live detail entry's content (the detail is a superset, and replacing it
// would let a later show serve a summary): it only counts as an access. A
// summary written over a tombstoned detail entry replaces it, because the
// tombstoned content describes an entity that had left the query.
func (c *Cache) PutLevel(id string, content json.RawMessage, asOf, now time.Time, level Level) {
	if c.Entries == nil {
		c.Entries = map[string]Entry{}
	}
	existing, hadLive := c.Entries[id]
	hadLive = hadLive && existing.RemovedAt == nil
	if hadLive && level != LevelDetail && existing.EffectiveLevel() == LevelDetail {
		existing.LastAccess = now
		c.Entries[id] = existing
		return
	}
	if level != LevelDetail {
		level = LevelSummary
	}
	entry := Entry{Content: content, AsOf: asOf, LastAccess: now, Level: level}
	if hadLive {
		// The refresher's stamp survives a content replacement: it records when
		// the refresher confirmed the entity, which a later list write does not
		// undo.
		entry.RefreshedAt = existing.RefreshedAt
	}
	c.Entries[id] = entry
}

// Remove tombstones id: Content and AsOf are left exactly as they were
// (this is what lets a `removed` change carry the last content -- design:
// "a `removed` change carries the last content"), RemovedAt is set to
// now. No-op if id is absent (nothing to tombstone). IDEMPOTENT: if id is
// ALREADY tombstoned (RemovedAt != nil), this call is a no-op -- it does
// NOT reset RemovedAt to a later time. This is load-bearing: a later
// packet's own `changes` verb may report the SAME removed id to more than
// one lagging consumer across more than one call (design section 5.3's
// catch-up semantics), and each such report calling Remove again MUST NOT
// restart the tombstone-retention clock (Evict's rule 2, below) -- doing
// so would silently extend real-world retention past the seven days the
// design promises, for as long as any consumer keeps catching up on that
// id within the window.
func (c *Cache) Remove(id string, now time.Time) {
	entry, ok := c.Entries[id]
	if !ok {
		return
	}
	if entry.RemovedAt != nil {
		return
	}
	entry.RemovedAt = &now
	c.Entries[id] = entry
}

// Drop deletes id's entry outright, whatever its level and whether or not it
// is tombstoned, and reports whether an entry was held. Unlike Remove it
// leaves no tombstone: it is for an entry whose content is known to be out of
// date (a write to the entity just landed, INV-CACHE-10), not for an entity
// that has left a query, so nothing later reports it as removed.
func (c *Cache) Drop(id string) bool {
	if _, ok := c.Entries[id]; !ok {
		return false
	}
	delete(c.Entries, id)
	return true
}

// Evict enforces both cache-retention rules in one pass:
//  1. LRU size cap: while len(non-tombstoned entries) > sizeCap, drop the
//     LIVE (RemovedAt == nil) entry with the oldest LastAccess. Tombstones
//     are exempt from the size cap -- their own retention is rule 2 below,
//     never LRU (binding decision: the design ties tombstone retention
//     only to the stated dual condition, so subjecting tombstones to LRU
//     too would drop a not-yet-expired tombstone early with no citation
//     supporting it).
//  2. Tombstone retention: drop a tombstoned entry once EITHER
//     now.Sub(*RemovedAt) > tombstoneRetention (default 7 days) OR
//     consumersPassed(id) reports true. consumersPassed is supplied by
//     the CALLER (e.g. changes.go's own fan-out, which already has this
//     (type, backend)'s ledger(s) loaded) so this file stays decoupled
//     from ledger.go's specifics; a caller with no ledger data to check
//     (e.g. a bare cache-inspection verb) may pass `func(string) bool {
//     return false }` to rely on the 7-day clock alone.
func (c *Cache) Evict(sizeCap int, tombstoneRetention time.Duration, consumersPassed func(id string) bool, now time.Time) {
	type liveEntry struct {
		id         string
		lastAccess time.Time
	}
	var live []liveEntry
	for id, entry := range c.Entries {
		if entry.RemovedAt == nil {
			live = append(live, liveEntry{id: id, lastAccess: entry.LastAccess})
		}
	}
	if len(live) > sizeCap {
		sort.Slice(live, func(i, j int) bool { return live[i].lastAccess.Before(live[j].lastAccess) })
		overflow := len(live) - sizeCap
		if overflow > len(live) {
			overflow = len(live)
		}
		for i := 0; i < overflow; i++ {
			delete(c.Entries, live[i].id)
		}
	}

	for id, entry := range c.Entries {
		if entry.RemovedAt == nil {
			continue
		}
		if now.Sub(*entry.RemovedAt) > tombstoneRetention || consumersPassed(id) {
			delete(c.Entries, id)
		}
	}
}
