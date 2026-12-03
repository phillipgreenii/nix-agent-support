package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	otelprometheus "go.opentelemetry.io/otel/exporters/prometheus"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/changes"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/focus"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/freshness"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/lanestate"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/metrics"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// newMetricsHandler replaces the earlier `pg_desk_up 1` stub (design D5)
// with a real catalog (design section 8): pg_desk_liveness,
// pg_desk_dashboard_age_seconds, pg_desk_dashboard_stale, pg_desk_dropped,
// and pg_desk_source_age_seconds, served as directly-scraped Prometheus
// exposition text — the same OTel-metrics-API + prometheus.Exporter
// approach pg-router's own catalog uses (no OTLP push involved for
// metrics), on serve's EXISTING /metrics route (no new port).
//
// Each call builds its own private prometheus.Registry — never the
// process-global prometheus.DefaultRegisterer: NewHandler is constructed
// fresh per test (and once per real serve invocation), and a shared
// global registry would make repeated construction within one test binary
// collide with "duplicate metrics collector registration attempted".
func newMetricsHandler(ctx context.Context, st *store.Store, cfg *config.Config, pollInterval PollIntervalFunc, snapshotCtx context.Context, every time.Duration, opts ...registryOption) (http.Handler, error) {
	registry, err := newMetricsRegistry(ctx, st, cfg, pollInterval, opts...)
	if err != nil {
		return nil, err
	}
	var gatherer prometheus.Gatherer = registry
	if snapshotCtx != nil {
		if every <= 0 {
			every = snapshotInterval
		}
		sg := newSnapshotGatherer(registry, every, snapshotFirstWait)
		sg.Start(snapshotCtx)
		gatherer = sg
	}
	return scrapeHandler(gatherer, scrapeTimeout), nil
}

// newMetricsRegistry builds the live catalog: every collect of the returned
// registry reads the store. The scrape handler never collects it directly when
// a snapshot is configured; the snapshotter does, off the request path.
func newMetricsRegistry(ctx context.Context, st *store.Store, cfg *config.Config, pollInterval PollIntervalFunc, opts ...registryOption) (*prometheus.Registry, error) {
	var ro registryOptions
	for _, o := range opts {
		o(&ro)
	}
	registry := prometheus.NewRegistry()
	// WithoutScopeInfo: without it every catalog member would carry extra
	// otel_scope_name/otel_scope_version labels and the exporter would add
	// a standalone otel_scope_info series — noise the design's own PromQL
	// examples (bare names like pg_desk_liveness, no scope-label filter)
	// don't expect.
	exporter, err := otelprometheus.New(
		otelprometheus.WithRegisterer(registry),
		otelprometheus.WithoutScopeInfo(),
	)
	if err != nil {
		return nil, fmt.Errorf("httpapi: new prometheus exporter: %w", err)
	}
	// The per-collector wall-time histogram is a plain prometheus collector
	// shared by every registry, so it is registered beside the OTel catalog.
	if err := registry.Register(collectorDuration); err != nil {
		return nil, fmt.Errorf("httpapi: register collector duration: %w", err)
	}
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(exporter))
	if ro.withProvider != nil {
		ro.withProvider(mp)
	}

	// snapshotFn re-derives the same three freshness/counter fields
	// BuildPayload computes for the JSON payload, read from the
	// store on each background snapshot build (a scrape serves the last
	// snapshot) — so the Prometheus gauges and
	// the /api/v1/dashboard payload can never disagree about what "now"
	// means (design section 8).
	snapshotFn := func() (metrics.Snapshot, error) {
		payload, err := buildPayload(ctx, st, cfg, nowUTC(), false)
		if err != nil {
			return metrics.Snapshot{}, err
		}
		return metrics.Snapshot{
			AgeSeconds:   payload.AgeSeconds,
			Stale:        payload.Stale,
			DroppedCount: payload.DroppedCount,
			SourceAges:   sourceAges(payload.Sources),
			SourcesStale: sourcesStale(payload.Sources),
		}, nil
	}

	if err := metrics.New(mp, newBounded("dashboard", snapshotFn)); err != nil {
		return nil, fmt.Errorf("httpapi: new metrics emitter: %w", err)
	}

	// The change-flow families (design: observability) are computed on each
	// background snapshot build from the store and the persisted hydration totals. On a
	// store that is not on the new schema Observe returns a zero Flow, so
	// serve keeps working there and simply omits these series.
	flowFn := func() (changes.Flow, error) {
		return changes.Observe(ctx, st, nowUTC(), cfg.SweepMaxAge())
	}
	// The sizing bound is evaluated per (type, tier) with the SAME function
	// `doctor` uses (changes.EvaluateSweepBound). The poll interval is not
	// owned by pg-desk: without a supplier, or when it does not know the
	// type, there is no verdict and the metric emits no series.
	sweepBound := func(tf changes.TypeFlow, tier string) changes.BoundVerdict {
		var poll time.Duration
		known := false
		if pollInterval != nil {
			poll, known = pollInterval(tf.Type)
		}
		return changes.EvaluateSweepBound(changes.SweepInputsForTier(cfg, tf, tier), poll, known)
	}
	if err := metrics.RegisterChangeFlow(mp, newBounded("changeflow", flowFn), metrics.WithSweepBound(sweepBound),
		metrics.WithIngestFailed(newBounded("ingest_failed", metrics.IngestFailedFromStore(ctx, st, cfg.OwningInstances(changes.EntityTypeIssue),
			func() time.Time { return nowUTC() }))),
		metrics.WithIngestAttemptsMax(newBounded("ingest_attempts_max", func() (int64, error) { return st.MaxIngestAttempts(ctx) })),
		metrics.WithWatchedSourceObserved(newBounded("watched_source", metrics.WatchedSourceObservedForConfig(ctx, st, cfg,
			func() time.Time { return nowUTC() }))),
		metrics.WithUnflaggedMembers(newBounded("unflagged", metrics.UnflaggedMembersForConfig(ctx, st, cfg))),
		metrics.WithWatchedEntities(newBounded("watched_entities", metrics.WatchedEntitiesFromStore(ctx, st))),
		metrics.WithOldestOrphanReadAge(newBounded("orphan_age", metrics.OldestOrphanReadAgeFromStore(ctx, st, cfg,
			func() time.Time { return nowUTC() })))); err != nil {
		return nil, fmt.Errorf("httpapi: register change-flow metrics: %w", err)
	}

	// The focus families (daily-focus store-first design, observability) are
	// computed from the stored rows by the SAME function the alert rules and
	// the doctor block read (focus.ComputeHealth). That function loads and
	// ranks the whole store, so it is NOT run on the scrape path (bead
	// pg2-yer0k: 3-30 s per scrape on a ~1000-entity store, past Prometheus's
	// 10 s scrape_timeout): metrics.CachedFocus serves the last result and
	// refreshes it in one background computation once focusHealthTTL old. A
	// store that is not migrated for the focus tables yields a zero Health, so
	// serve keeps working there and simply omits these series.
	focusFn := metrics.CachedFocus(func() (focus.Health, error) {
		return focus.ComputeHealth(ctx, st, cfg, nowUTC())
	}, focusHealthTTL)
	if err := metrics.RegisterFocus(mp, newBounded("focus", focusFn)); err != nil {
		return nil, fmt.Errorf("httpapi: register focus metrics: %w", err)
	}

	// The PR lane families (PR lane refactor, P0b): the configured lane mode
	// and the never-hydrated set, both read on each background snapshot build. The set needs the
	// schema-2 columns, so a store that is not migrated has NO series for it
	// (not 0), and a failed read has none either.
	unhydratedFn := func() (metrics.PRUnhydratedSnapshot, bool, error) {
		v, err := st.SchemaVersion(ctx)
		if err != nil {
			return metrics.PRUnhydratedSnapshot{}, false, err
		}
		if v < store.NewSchemaVersion {
			return metrics.PRUnhydratedSnapshot{}, false, nil
		}
		u, err := st.CountPRUnhydrated(ctx, nowUTC())
		if err != nil {
			return metrics.PRUnhydratedSnapshot{}, false, err
		}
		return metrics.PRUnhydratedSnapshot{Count: u.Count, OldestAgeSeconds: u.OldestAgeSeconds}, true, nil
	}
	if err := metrics.RegisterPRLane(mp, cfg.PRLaneMode, newBounded3("pr_unhydrated", unhydratedFn)); err != nil {
		return nil, fmt.Errorf("httpapi: register pr lane metrics: %w", err)
	}

	// The persisted PR lane families (P3b1a): the composed command writes the
	// lane state through `pg-desk pr lane-record`, and serve aggregates it here
	// on each background snapshot build, zero-filled. Like the never-hydrated set it needs a
	// schema-2 store; an older one or a failed read has no series for it.
	laneStateFn := func() (lanestate.Snapshot, bool, error) {
		v, err := st.SchemaVersion(ctx)
		if err != nil {
			return lanestate.Snapshot{}, false, err
		}
		if v < store.NewSchemaVersion {
			return lanestate.Snapshot{}, false, nil
		}
		snap, err := lanestate.Read(ctx, st, nowUTC())
		if err != nil {
			return lanestate.Snapshot{}, false, err
		}
		return snap, true, nil
	}
	if err := metrics.RegisterPRLaneState(mp, newBounded3("pr_lane_state", laneStateFn)); err != nil {
		return nil, fmt.Errorf("httpapi: register pr lane state metrics: %w", err)
	}

	// The open-anchor families (P8a): derived on each background snapshot build from the store's
	// links and PR rows, not the sync ledger P9 deletes. Same rule as the
	// never-hydrated set: a store that is not migrated, or a failed read, has
	// NO series for them (never 0).
	anchorsFn := func() (metrics.PRAnchorsSnapshot, bool, error) {
		v, err := st.SchemaVersion(ctx)
		if err != nil {
			return metrics.PRAnchorsSnapshot{}, false, err
		}
		if v < store.NewSchemaVersion {
			return metrics.PRAnchorsSnapshot{}, false, nil
		}
		a, err := st.CountPRAnchors(ctx, nowUTC())
		if err != nil {
			return metrics.PRAnchorsSnapshot{}, false, err
		}
		sweep, sweepFound, err := st.LastPRSweepRun(ctx)
		if err != nil {
			// An unreadable sweep record drops only its own series.
			sweepFound = false
		}
		return metrics.PRAnchorsSnapshot{
			SweepLastFailed: sweep.Failed, SweepLastKnown: sweepFound,
			Open: a.Open, OpenHidden: a.OpenHidden, OpenHiddenFinished: a.OpenHiddenFinished, Stale: a.Stale,
			StaleOldestAgeSeconds:     a.StaleOldestAgeSeconds,
			OldestHydrationAgeSeconds: a.OldestHydrationAgeSeconds,
		}, true, nil
	}
	if err := metrics.RegisterPRAnchors(mp, newBounded3("pr_anchors", anchorsFn)); err != nil {
		return nil, fmt.Errorf("httpapi: register pr anchor metrics: %w", err)
	}

	return registry, nil
}

// sourceAges projects the payload's sources[] to the gauge's input: a
// source with no recorded success (null age) is omitted, so it exports no
// series rather than a misleading 0.
func sourceAges(rows []freshness.Row) []metrics.SourceAge {
	var out []metrics.SourceAge
	for _, r := range rows {
		if r.AgeSeconds != nil {
			out = append(out, metrics.SourceAge{Source: r.Source, Seconds: *r.AgeSeconds})
		}
	}
	return out
}

// sourcesStale counts the report's stale rows, including a never-succeeded
// source (which sourceAges omits).
func sourcesStale(rows []freshness.Row) int {
	n := 0
	for _, r := range rows {
		if r.Stale {
			n++
		}
	}
	return n
}

// focusHealthTTL is how old the cached focus health may get before a scrape
// starts a background refresh (it is served stale meanwhile, so the focus
// gauges lag by at most one scrape interval plus one computation). A variable
// only so a test can shorten it.
var focusHealthTTL = 15 * time.Second

// scrapeTimeout is how long one /metrics scrape may take before it is
// answered 503. Prometheus's default scrape timeout is 10s; this is
// deliberately looser so a slow-but-finishing collection still lands, while a
// wedged one cannot hold a connection forever.
const scrapeTimeout = 30 * time.Second

// scrapeHandler serves reg as Prometheus exposition text, hardened against
// the pile-up bead pg2-jj0ym observed (a scrape not answering within 40s,
// abandoned scrapes not cancelling) — bead pg2-n6d8y item 3.
//
// A collection cannot be cancelled once started: the OTel exporter collects
// with a background context, so the request context never reaches the store
// reads behind the snapshot. What the handler can bound is the work a client
// causes by scraping:
//   - CoalesceGather: every scrape arriving while a collection is in flight
//     joins it and shares its result, so abandoned scrapes cost nothing extra
//     and at most ONE collection runs at a time;
//   - Timeout: a scrape not finished within timeout is answered 503 instead of
//     holding its connection open.
func scrapeHandler(reg prometheus.Gatherer, timeout time.Duration) http.Handler {
	return promhttp.HandlerFor(reg, promhttp.HandlerOpts{
		CoalesceGather: true,
		Timeout:        timeout,
	})
}

// registryOptions are test seams of newMetricsRegistry.
type registryOptions struct {
	withProvider func(metric.MeterProvider)
}

type registryOption func(*registryOptions)
