package cli

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/registry"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/ledger"
)

// Cache opt-out key names (binding decision -- documented here and in
// docs/behavior/invariants.md):
//   - cacheStateOptOutTypesKey: a state: key (Registry.StateValue) holding
//     a comma-separated list of opted-out type names, mirroring
//     resolveConsumerPruneAfter's existing single-scalar-string
//     convention rather than inventing a new state: value shape.
//   - cacheVocabularyOptOutKey: a capabilities.vocabulary key a backend
//     sets to signal it opts its own (type, backend) pairs out of
//     caching. Presence of the key, with a bool value of true (or any
//     non-bool value at all -- a backend that bothered to set the key
//     is read as opting out), signals opt-out; ABSENCE of the key, or of
//     the whole Vocabulary map, means enabled.
//   - cacheStateMaxAgeKey / cacheStateSizeCapKey: state: keys for
//     resolveCacheMaxAge/resolveCacheSizeCap below.
const (
	cacheStateOptOutTypesKey = "cache_disabled_types"
	cacheStateMaxAgeKey      = "cache_max_age"
	cacheStateSizeCapKey     = "cache_size_cap"
)

// cacheEnabled reports whether caching applies to entityType/backend,
// checking BOTH opt-outs the design names -- "default-on per type with an
// explicit opt-out per type in `state:` and per backend through a
// capabilities flag" (design of record section 5.6).
//
// Per-backend check: this packet's own Contract named dispatch.InvokeOne(ctx, reg,
// backend, "capabilities", nil) decoded via scriptout.Decode/
// CapabilitiesResponse as the mechanism. That combination cannot actually
// work: scriptout.Invoke (which dispatch.InvokeOne wraps) always reports "protocol
// violation: response has neither result nor error" for a capabilities
// call, because the capabilities op's wire response is a bespoke
// top-level shape with no nested "result" key at all -- see
// pkg/scriptout/exec.go's own CapabilitiesResponse/InvokeCapabilities doc
// comments ("the one op whose response Invoke's normal Response envelope
// cannot decode") and serve.go's serveLoop, which writes the handler's
// CapabilitiesResponse directly rather than wrapping it in Response{}.
// Every existing caller of the capabilities op in this module
// (config_validate.go, search.go) already calls
// Registry.InvokeCapabilities(ctx, name) -- which runs the registered
// argv, never the bare binary -- for exactly this reason, so
// this function reuses that same, already-correct helper instead of the
// named-but-nonfunctional dispatch.InvokeOne route. AddCapabilities (capabilities.go)
// builds each backend's CapabilitiesResponse once, at dispatch-table
// construction time, from a value that never reads the per-request config
// context -- so InvokeCapabilities' lack of a config parameter loses
// nothing InvokeOne's config-threading would have provided here.
//
// The error return is never non-nil today: a capabilities-call failure is
// swallowed and reported as (true, nil) -- FAIL OPEN -- rather than
// (true, err), so a caller cannot accidentally defeat fail-open by
// checking err first and treating it as a reason to skip/deny caching.
// The signature stays (bool, error), matching this packet's own Produces
// contract, for a future error path (e.g. a malformed Registry) that does
// not exist yet.
func cacheEnabled(ctx context.Context, reg *registry.Registry, entityType, backend string) (bool, error) {
	if typeOptedOut(reg, entityType) {
		return false, nil
	}

	resp, err := reg.InvokeCapabilities(ctx, backend)
	if err != nil {
		// FAIL OPEN: an inability to ask a backend whether it opts out
		// MUST NOT itself disable fallback for that backend -- the
		// backend is already unavailable for its OWN op in exactly the
		// scenario this whole phase exists to soften, so a second failed
		// call must not compound it.
		return true, nil
	}
	if resp.Vocabulary.CacheOptOut {
		return false, nil
	}
	return true, nil
}

// backendDeclaresCacheOptOut reports whether backend's capabilities declare
// the cache_opt_out vocabulary flag (backendOptedOut's reading). It is the
// per-BACKEND half of cacheEnabled on its own, without the type opt-out: a
// backend that declares it holds its own cache and freshness, so the umbrella
// passes its answer annotations through unchanged and keeps no cache entry or
// tombstone for it (INV-CACHE-9). It fails open like cacheEnabled: a
// capabilities call that fails reads as "not declared", so a daemon outage
// never mistakes the backend for an opt-out.
func backendDeclaresCacheOptOut(ctx context.Context, reg *registry.Registry, backend string) bool {
	resp, err := reg.InvokeCapabilities(ctx, backend)
	if err != nil {
		return false
	}
	return resp.Vocabulary.CacheOptOut
}

// typeOptedOut reports whether entityType is named in the
// cacheStateOptOutTypesKey state: value's comma-separated list.
func typeOptedOut(reg *registry.Registry, entityType string) bool {
	v, ok := reg.StateValue(cacheStateOptOutTypesKey)
	if !ok {
		return false
	}
	for _, t := range strings.Split(v, ",") {
		if strings.TrimSpace(t) == entityType {
			return true
		}
	}
	return false
}

// resolveCacheMaxAge reads the per-cache-entry max-age from state: via
// cacheStateMaxAgeKey, mirroring resolveConsumerPruneAfter's own
// "<N>d, fall back to time.ParseDuration, else default" pattern (reusing
// its exact ledger.ParseDayDuration helper). Default: one hour (design:
// "max-age (default one hour)").
func resolveCacheMaxAge(reg *registry.Registry) time.Duration {
	const def = time.Hour

	v, ok := reg.StateValue(cacheStateMaxAgeKey)
	if !ok {
		return def
	}
	if d, ok := ledger.ParseDayDuration(v); ok {
		return d
	}
	if d, err := time.ParseDuration(v); err == nil {
		return d
	}
	return def
}

// resolveCacheSizeCap reads the per-backend LRU size cap from state: via
// cacheStateSizeCapKey. The design states the MECHANISM (a per-backend
// size cap with LRU eviction) but gives NO numeric default -- unlike
// max-age's stated "default one hour" or this same packet's own
// tombstone-retention default of seven days (Evict's own doc comment,
// above -- both are design-cited numbers), there is no design-cited
// number here. Default chosen here: 500 entries per (type, backend) pair
// -- a round, generously sized cap intended to bound state-directory
// growth without meaningfully limiting ordinary interactive use (an
// operator or query set touching hundreds of entities per backend in one
// session is already an unusual workload); documented here and in
// docs/behavior/invariants.md as a curation default, not a design
// citation, and freely revisable once telemetry shows
// real-world cache sizes. Falls back to this default when the state: key
// is absent, non-numeric, or negative.
func resolveCacheSizeCap(reg *registry.Registry) int {
	const def = 500

	v, ok := reg.StateValue(cacheStateSizeCapKey)
	if !ok {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < 0 {
		return def
	}
	return n
}
