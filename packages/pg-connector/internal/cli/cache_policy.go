// cache_policy.go: the entity cache as a READ POLICY for pr and issue show —
// detail-level read-through within read_ttl, a per-entity single-flight lock,
// and the served_from / age_seconds provenance fields (INV-CACHE-2..5,
// INV-CACHE-8) and the invalidate-on-write rule (INV-CACHE-10, dispatchWrite).
// cache_dispatch.go keeps the unavailable fallback and the
// live-success write; changes_refresher.go carries the changes-side half
// (INV-CACHE-6, INV-CACHE-7).
//
// The umbrella owns this policy so a backend stays stateless (INV-STATE-1)
// and Jira adopts it by configuration alone: nothing here names a backend.
package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/dispatch"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/registry"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/cache"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/ledger"

	"github.com/gofrs/flock"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// Registry state: keys for the two TTLs this policy adds.
//   - cacheStateReadTTLKey: how old a detail entry may be and still answer a
//     show without calling the backend. Default defaultCacheReadTTL; "0" or
//     "off" disables the read-through.
//   - cacheStateRefreshAfterKey: turns the changes refresher on and sets the
//     age past which a tracked entity is re-fetched. No default: the refresher
//     stays opt-in. A backend with the batched show_many op (pr on GitHub)
//     is refreshed at about 1 GraphQL point per 74 members; one without it
//     (issue) spends one show per new or aged member, so the 120s default the
//     spec recommends is a follow-up decision, not made here (bead pg2-12yur).
const (
	cacheStateReadTTLKey      = "cache_read_ttl"
	cacheStateRefreshAfterKey = "cache_refresh_after"
	defaultCacheReadTTL       = 120 * time.Second
)

// servedFrom values (INV-CACHE-5).
const (
	servedFromOrigin = "origin"
	servedFromCache  = "cache"
)

// singleFlightWait bounds how long a reader waits for another reader's origin
// fetch of the same entity before giving up on the lock and fetching itself
// (INV-CACHE-4: a lock failure fails open).
const singleFlightWait = 30 * time.Second

// parseCacheDuration reads a state: duration value: "off" or any zero
// duration means disabled (0, true); otherwise "<N>d" or a Go duration.
// ok=false for an unparsable or negative value.
func parseCacheDuration(v string) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if strings.EqualFold(v, "off") {
		return 0, true
	}
	d, ok := ledger.ParseDayDuration(v)
	if !ok {
		parsed, err := time.ParseDuration(v)
		if err != nil {
			return 0, false
		}
		d = parsed
	}
	if d < 0 {
		return 0, false
	}
	return d, true
}

// resolveCacheReadTTL is read_ttl: the state: value when it parses, else
// defaultCacheReadTTL. A returned 0 means the read-through is disabled.
func resolveCacheReadTTL(reg *registry.Registry) time.Duration {
	v, ok := reg.StateValue(cacheStateReadTTLKey)
	if !ok {
		return defaultCacheReadTTL
	}
	if d, ok := parseCacheDuration(v); ok {
		return d
	}
	return defaultCacheReadTTL
}

// resolveCacheRefreshAfter is refresh_after: the state: value when it parses
// to a positive duration, else 0 (the refresher is off).
func resolveCacheRefreshAfter(reg *registry.Registry) time.Duration {
	v, ok := reg.StateValue(cacheStateRefreshAfterKey)
	if !ok {
		return 0
	}
	if d, ok := parseCacheDuration(v); ok {
		return d
	}
	return 0
}

// queryMembers returns the live (non-tombstoned) member ids of one query's
// ledger index (INV-CACHE-3). ok is false when the ledger cannot be read or
// holds no live member, which a caller treats as "nothing to scope to".
func queryMembers(reg *registry.Registry, entityType, backend, query string) (map[string]bool, bool) {
	if err := ensureLedgerDirExists(); err != nil {
		return nil, false
	}
	l, err := ledger.LoadAdopting(ledger.Ref{Type: entityType, Backend: backend, Query: query}, reg.PreviousNames(backend))
	if err != nil {
		return nil, false
	}
	members := make(map[string]bool, len(l.Entries))
	for id, entry := range l.Entries {
		if entry.RemovedAtVersion == nil {
			members[id] = true
		}
	}
	return members, len(members) > 0
}

// ageSeconds is whole seconds from asOf to now, never negative.
func ageSeconds(asOf, now time.Time) int64 {
	d := now.Sub(asOf)
	if d < 0 {
		return 0
	}
	return int64(d / time.Second)
}

// annotateServed returns raw with the two additive provenance fields
// (INV-CACHE-5) set, using the same decode/set/re-marshal technique as
// markStale. A body that is not a JSON object is returned unchanged: the
// annotation is advisory and must never turn a read into a failure.
func annotateServed(raw json.RawMessage, servedFrom string, age int64) json.RawMessage {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return raw
	}
	fields["served_from"] = json.RawMessage(fmt.Sprintf("%q", servedFrom))
	fields["age_seconds"] = json.RawMessage(fmt.Sprintf("%d", age))
	data, err := json.Marshal(fields)
	if err != nil {
		return raw
	}
	return data
}

// candidateShowBackends is the ordered backend list a show for entityType
// would try (the pinned one alone when pinned is set). It returns nil on a
// resolution error, so dispatchShowWithCache reports that error itself.
func candidateShowBackends(reg *registry.Registry, entityType, pinned string) []string {
	backends, err := dispatch.ResolveBackends(reg, entityType)
	if err != nil {
		return nil
	}
	if pinned == "" {
		return backends
	}
	b, err := dispatch.PinBackend(entityType, backends, pinned)
	if err != nil {
		return nil
	}
	return []string{b}
}

// showCacheHit is one read-through hit.
type showCacheHit struct {
	backend string
	content json.RawMessage
	asOf    time.Time
}

// lookupShowCache finds the first backend whose detail entry for id is within
// ttl and no older than notBefore (zero means no lower bound), and whose type
// and backend are not opted out of caching. A hit counts as an access.
func lookupShowCache(ctx context.Context, reg *registry.Registry, entityType string, backends []string, id string, ttl time.Duration, notBefore time.Time) (showCacheHit, bool) {
	if err := ensureCacheDirExists(); err != nil {
		return showCacheHit{}, false
	}
	now := time.Now()
	for _, b := range backends {
		key := cache.Ref{Type: entityType, Backend: b}
		c, err := cache.Load(key)
		if err != nil {
			continue
		}
		content, asOf, ok := c.GetDetail(id, ttl, now)
		if !ok || asOf.Before(notBefore) {
			continue
		}
		if enabled, err := cacheEnabled(ctx, reg, entityType, b); err != nil || !enabled {
			continue
		}
		// Best-effort LRU bump on the CURRENT file (updateCache), so it cannot
		// overwrite a tombstone written since c was read; the hit is served
		// regardless.
		_ = cache.Update(key, func(cur *cache.Cache) bool { cur.MarkAccessed(id, now); return true })
		return showCacheHit{backend: b, content: content, asOf: asOf}, true
	}
	return showCacheHit{}, false
}

// acquireShowFlight takes the per-entity single-flight lock (INV-CACHE-4) and
// returns its release func and whether it had to WAIT for another holder. It
// fails open: any problem creating or taking the lock within singleFlightWait
// yields a no-op release (waited false) and the caller proceeds unlocked, so
// a lock fault can never turn a read into a failure.
func acquireShowFlight(ctx context.Context, entityType, id string) (release func(), waited bool) {
	noop := func() {}
	dir, err := cache.Dir()
	if err != nil {
		return noop, false
	}
	flightDir := filepath.Join(dir, "flight")
	if err := os.MkdirAll(flightDir, 0o755); err != nil {
		return noop, false
	}
	sum := sha256.Sum256([]byte(id))
	fl := flock.New(filepath.Join(flightDir, entityType+ledger.KeySeparator+hex.EncodeToString(sum[:12])+".lock"))
	if locked, err := fl.TryLock(); err == nil && locked {
		return func() { _ = fl.Unlock() }, false
	}
	lctx, cancel := context.WithTimeout(ctx, singleFlightWait)
	defer cancel()
	locked, err := fl.TryLockContext(lctx, 20*time.Millisecond)
	if err != nil || !locked {
		return noop, false
	}
	return func() { _ = fl.Unlock() }, true
}

// servedCacheResponse builds the synthesized response for a read-through hit.
func servedCacheResponse(hit showCacheHit, now time.Time) *scriptout.Response {
	return &scriptout.Response{
		ProtocolVersion: scriptout.ProtocolVersion,
		Result:          annotateServed(hit.content, servedFromCache, ageSeconds(hit.asOf, now)),
	}
}

// dispatchShow is the pr/issue show entry point: the read-through policy
// (INV-CACHE-4) wrapped around dispatchShowWithCache. Within read_ttl a
// detail entry answers with no backend call (unless fresh); otherwise one
// reader at a time per entity fetches from the origin, re-checking the cache
// once it holds the lock so readers that waited serve what the lock holder
// just wrote. A live success is written to the cache at detail level, and
// every answer carries served_from and age_seconds (INV-CACHE-5). A cache
// problem of any kind degrades to today's behavior, never to a failure.
func dispatchShow(ctx context.Context, reg *registry.Registry, entityType, id, pinned string, fresh bool) (*scriptout.Response, error) {
	return dispatchShowWatch(ctx, reg, entityType, id, pinned, fresh, false)
}

// dispatchShowWatch is dispatchShow with --watch. A show that carries the option
// MUST reach the backend (INTF-WIRE-WATCH-1): the umbrella never answers it from
// its own cache alone, so the read-through lookups (the first one, and the
// re-check of a reader that waited for the single-flight lock) are skipped. The
// live answer is still written to the cache like any other.
func dispatchShowWatch(ctx context.Context, reg *registry.Registry, entityType, id, pinned string, fresh, watch bool) (*scriptout.Response, error) {
	candidates := candidateShowBackends(reg, entityType, pinned)
	ttl := resolveCacheReadTTL(reg)
	// A backend that declares cache_opt_out keeps its own cache (INV-CACHE-9):
	// the umbrella neither reads nor writes an entry for it, so it takes no
	// part in the read-through or the single-flight lock below.
	optedOut := map[string]bool{}
	declaresOptOut := func(b string) bool {
		v, ok := optedOut[b]
		if !ok {
			v = backendDeclaresCacheOptOut(ctx, reg, b)
			optedOut[b] = v
		}
		return v
	}
	var backends []string
	for _, b := range candidates {
		if !declaresOptOut(b) {
			backends = append(backends, b)
		}
	}
	readThrough := ttl > 0 && len(backends) > 0 && !typeOptedOut(reg, entityType)
	start := time.Now()

	if readThrough && !fresh && !watch {
		if hit, ok := lookupShowCache(ctx, reg, entityType, backends, id, ttl, time.Time{}); ok {
			return servedCacheResponse(hit, time.Now()), nil
		}
	}

	if readThrough {
		release, waited := acquireShowFlight(ctx, entityType, id)
		defer release()
		// A reader that had to wait for the lock re-checks: the holder has
		// probably just written what this reader came for. A --fresh reader
		// accepts only an entry fetched after it started (as_of has one-second
		// resolution, so compare against the start truncated to the second).
		// A reader that took the lock at once has nothing to re-check.
		if waited && !watch {
			notBefore := time.Time{}
			if fresh {
				notBefore = start.Truncate(time.Second)
			}
			if hit, ok := lookupShowCache(ctx, reg, entityType, backends, id, ttl, notBefore); ok {
				return servedCacheResponse(hit, time.Now()), nil
			}
		}
	}

	resp, backend, fromCache, err := dispatchShowWithCacheOpts(ctx, reg, entityType, id, pinned, fresh, watch)
	if err != nil || resp == nil {
		return resp, err
	}
	if declaresOptOut(backend) {
		// The backend's own answer, annotations included, reaches the caller
		// unchanged; nothing is cached for it (INV-CACHE-9).
		return resp, nil
	}
	if fromCache {
		// The unavailable stale fallback: a cache answer, honestly aged.
		out := *resp
		out.Result = annotateServed(resp.Result, servedFromCache, entityAgeSeconds(resp.Result, time.Now()))
		return &out, nil
	}
	putLiveEntityLevel(ctx, reg, entityType, backend, resp.Result, cache.LevelDetail)
	out := *resp
	out.Result = annotateServed(resp.Result, servedFromOrigin, 0)
	return &out, nil
}

// invalidateEntity drops id's cached entity, at whatever level it is held, from
// every backend cache a write to it could have reached: the pinned backend, or
// every backend registered for entityType (INV-CACHE-10). It takes the same
// per-entity single-flight lock a show holds while it fetches, so a reader
// that fetched the entity before the write landed has finished storing it
// before the drop runs, and cannot re-seat the pre-write entity afterwards.
// Best-effort and fail-open like every other cache operation: a cache problem
// never turns a completed write into a failure, and a file is saved only when
// an entry was actually dropped. It does not consult the cache opt-outs,
// because an opted-out pair holds no entry to drop. The ledger is untouched
// (see INV-CACHE-10: a write changes no membership fact the ledger records).
func invalidateEntity(ctx context.Context, reg *registry.Registry, entityType, id, pinned string) {
	if id == "" {
		return
	}
	backends := candidateShowBackends(reg, entityType, pinned)
	if len(backends) == 0 {
		return
	}
	if err := ensureCacheDirExists(); err != nil {
		return
	}
	// The write already completed, so the drop runs even if the request was cancelled.
	release, _ := acquireShowFlight(context.WithoutCancel(ctx), entityType, id)
	defer release()
	for _, b := range backends {
		key := cache.Ref{Type: entityType, Backend: b}
		_ = cache.Update(key, func(c *cache.Cache) bool { return c.Drop(id) })
	}
}

// dispatchWrite is the pr/issue write entry point: DispatchTargeted for an
// id-keyed write op, then, only when the backend answered success, the
// invalidation of that entity's cached copy (INV-CACHE-10). A write that
// failed in any way leaves the cache alone, because nothing is known to have
// changed. The caller gets DispatchTargeted's answer unchanged.
func dispatchWrite(ctx context.Context, reg *registry.Registry, entityType, op, id string, args any, pinned string) (*scriptout.Response, error) {
	resp, err := dispatch.DispatchTargeted(ctx, reg, entityType, op, args, pinned)
	if err == nil {
		invalidateEntity(ctx, reg, entityType, id, pinned)
	}
	return resp, err
}

// entityAgeSeconds is the age of a raw entity from its own as_of; 0 when the
// as_of is absent or unparsable.
func entityAgeSeconds(raw json.RawMessage, now time.Time) int64 {
	var meta liveEntityMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return 0
	}
	asOf, err := time.Parse(time.RFC3339, meta.AsOf)
	if err != nil {
		return 0
	}
	return ageSeconds(asOf, now)
}

// cacheWrite is one entity to write to a cache file.
type cacheWrite struct {
	id      string
	content json.RawMessage
	asOf    time.Time
	// level, when set, overrides the level the batch is written at (the
	// refresher writes detail and summary entities in one batch).
	level cache.Level
	// refreshed stamps the entry with the refresher's freshness stamp
	// (Cache.PutRefreshed, INV-CACHE-6).
	refreshed bool
}

// putEntitiesCacheLevel writes a batch of entities to (entityType,
// backend)'s cache at level with one load and one save, gated by cacheEnabled
// exactly like putEntityCacheLevel and, like it, best-effort: nothing here
// may turn a completed read into a reported failure.
func putEntitiesCacheLevel(ctx context.Context, reg *registry.Registry, entityType, backend string, writes []cacheWrite, level cache.Level) {
	if len(writes) == 0 {
		return
	}
	enabled, err := cacheEnabled(ctx, reg, entityType, backend)
	if err != nil || !enabled {
		return
	}
	if err := ensureCacheDirExists(); err != nil {
		return
	}
	key := cache.Ref{Type: entityType, Backend: backend}
	now := time.Now()
	sort.SliceStable(writes, func(i, j int) bool { return writes[i].id < writes[j].id })
	sizeCap := resolveCacheSizeCap(reg)
	_ = cache.Update(key, func(c *cache.Cache) bool {
		for _, w := range writes {
			lv := level
			if w.level != "" {
				lv = w.level
			}
			if w.refreshed {
				c.PutRefreshed(w.id, w.content, w.asOf, now, lv)
			} else {
				c.PutLevel(w.id, w.content, w.asOf, now, lv)
			}
		}
		c.Evict(sizeCap, cacheTombstoneRetention, noConsumersTracked, now)
		return true
	})
}

// cacheWriteFor builds a cacheWrite from a raw entity, reporting ok=false for
// one with no id or no parsable as_of (the same skip rule as putLiveEntity).
func cacheWriteFor(content json.RawMessage) (cacheWrite, bool) {
	var meta liveEntityMeta
	if err := scriptout.Decode(content, &meta); err != nil || meta.ID == "" {
		return cacheWrite{}, false
	}
	asOf, err := time.Parse(time.RFC3339, meta.AsOf)
	if err != nil {
		return cacheWrite{}, false
	}
	return cacheWrite{id: meta.ID, content: content, asOf: asOf}, true
}

// putLiveEntities writes every live-listed entity in raws to (entityType,
// backend)'s cache at summary level with ONE load, evict and save (bead
// pg2-z0qfu). It is the batch form of calling putLiveEntity once per entity,
// which re-read and re-wrote the whole cache file for each entity and made a
// poll's CPU grow with listed-entities x cache-size. An entity with no id or
// no parsable as_of is skipped, exactly as putLiveEntity skips it.
func putLiveEntities(ctx context.Context, reg *registry.Registry, entityType, backend string, raws []json.RawMessage) {
	if backend == "" {
		return
	}
	writes := make([]cacheWrite, 0, len(raws))
	for _, raw := range raws {
		if w, ok := cacheWriteFor(raw); ok {
			writes = append(writes, w)
		}
	}
	putEntitiesCacheLevel(ctx, reg, entityType, backend, writes, cache.LevelSummary)
}
