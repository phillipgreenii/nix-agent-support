// Package httpapi implements pg-desk serve's HTTP surface: the
// GET /api/v1/dashboard triage payload and the GET /metrics real Prometheus
// metrics catalog (design doc section 8; see the sibling internal/metrics
// package). Both are served behind the SAME 503-until-first-interpretation
// gate (this docket's packet 7 Binding decisions: "503 for every route
// until the interpretation table has ≥1 row").
//
// Ported skeleton: the serve-time freshness-stamping pattern of the retired PR tool's
// the retired PR tool's internal/httpapi/dashboard.go, and the five-panel/root-field
// payload shape plus the match-reason decomposition of
// the retired PR tool's internal/snapshot (snapshot.go's Snapshot/MineRow/TeamRow,
// builder.go's match-reason constants and hasMatchReason/hasWatchLabelReason
// helpers) — cited per declaration below.
//
// Row shape (see Row's doc comment): Phase 9 has no discrete display columns
// for arbitrary presentation facts (title, url, build_state, ...) anywhere in
// pg-desk's store — those field names are chosen by gather (entity.facts) and
// interpret (interpretation.enrichment/urgency/dispositions/approvals), this
// docket's packets 4 and 5, neither of which is a dependency of packet 7. This
// package therefore never invents that business logic itself: it flattens
// whatever those blobs already contain onto one JSON object per row, so
// whichever field names those packets choose reach the payload verbatim.
package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/metric"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/attention"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/freshness"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/interpret"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// nowUTC is the serve-time clock. Overridable in tests, mirroring the retired PR tool's
// the retired PR tool's internal/httpapi/dashboard.go.
var nowUTC = func() time.Time { return time.Now().UTC() }

// defaultHeartbeatPeriod is the fallback cadence when Config.HeartbeatPeriod
// is empty or unparseable, mirroring the retired PR tool's freshness.DefaultSyncIntervalSeconds
// (the retired PR tool's internal/freshness/freshness.go's 60-second default) — the
// same default cadence, so a config-less pg-desk and a config-less retired PR tool would fail
// closed to the same bound.
const defaultHeartbeatPeriod = 60 * time.Second

// boundIntervals is how many heartbeat periods a last_heartbeat MAY age
// before serve flags the payload stale, per the Binding decisions section
// ("stale: true ... older than TWO heartbeat_periods") — mirrors the retired PR tool's
// freshness.BoundIntervals.
const boundIntervals = 2

// Panel name constants — the five panels of the 2026-09-25
// awaiting-owner/team/me taxonomy (operator ruling; superseded the earlier
// act-now/blocked split). Cross-checked against the Grafana dashboard
// JSON's root_selector values in phillipgreenii-nix-support-apps
// (darwin/modules/observability/dashboards/pg-desk.json) and against
// docs/behavior/pg-desk/interpret.md's "Panel placement" section — every
// byte here MUST match both, or the Infinity datasource panel finds
// nothing.
const (
	PanelTeamAwaitingOwner = "team_awaiting_owner"
	PanelTeamAwaitingTeam  = "team_awaiting_team"
	PanelTeamAwaitingMe    = "team_awaiting_me"
	PanelMineAwaitingMe    = "mine_awaiting_me"
	PanelMineAwaitingTeam  = "mine_awaiting_team"

	PanelOtherAwaitingOwner = "other_awaiting_owner"
	PanelOtherAwaitingTeam  = "other_awaiting_team"
	PanelOtherAwaitingMe    = "other_awaiting_me"
)

// Match-reason vocabulary, ported verbatim from the retired PR tool's
// the retired PR tool's internal/snapshot/builder.go. The design doc's section 7.4
// ("Match reasons") recomputes the same membership signals server-side
// (team-authored, review-requested, watch-label); this package re-derives the
// three discrete Grafana columns (match_team_authored, match_review_requested,
// match_has_watch_label) from whatever match_reasons list interpret (this
// docket's packet 5, not yet landed) writes, exactly as the retired PR tool's own
// snapshot.Build already does at build time — a presentation-layer
// projection, not new interpretation business logic.
const (
	matchReasonTeamAuthored    = "team-authored"
	matchReasonReviewRequested = "review-requested"
	matchReasonLabelPrefix     = "label:"
)

// Row is one entry in a panel array or the hidden array.
//
// It is a flat JSON object assembled by merging, in order, the decoded
// contents of interpretation.enrichment, .urgency, .dispositions, and
// .approvals (a later blob's keys win on collision), then overlaying the
// interpretation row's own typed columns (repo, entity_type, entity_id,
// ownership, category, gate_state, as_of) and the three fields this phase
// adds (degraded, sync_error, ready_to_promote) — always sourced from those
// typed columns, never shadowed by same-named blob content. match_reasons is
// decoded separately (it is a JSON array, not an object) into the raw list
// plus the three derived booleans described above; both are present only
// when interpretation.match_reasons is non-empty, matching the retired PR tool's own
// MineRow (no match fields) versus TeamRow (match fields present) split.
//
// See this file's package doc comment for why the display facts (title,
// url, build_state, ...) are passed through opaquely rather than typed.
type Row map[string]any

func buildRow(interp store.Interpretation) Row {
	row := Row{}
	mergeJSONObject(row, interp.Enrichment)
	mergeJSONObject(row, interp.Urgency)
	mergeJSONObject(row, interp.Dispositions)
	mergeJSONObject(row, interp.Approvals)

	if reasons := decodeStringArray(interp.MatchReasons); reasons != nil {
		row["match_reasons"] = reasons
		row["match_team_authored"] = hasMatchReason(reasons, matchReasonTeamAuthored)
		row["match_review_requested"] = hasMatchReason(reasons, matchReasonReviewRequested)
		row["match_has_watch_label"] = hasWatchLabelReason(reasons)
	}

	row["repo"] = interp.Repo
	row["entity_type"] = interp.EntityType
	row["entity_id"] = interp.EntityID
	setIfNonEmpty(row, "ownership", interp.Ownership)
	setIfNonEmpty(row, "category", interp.Category)
	setIfNonEmpty(row, "gate_state", interp.GateState)
	setIfNonEmpty(row, "as_of", interp.AsOf)
	setIfNonEmpty(row, "waiting_on_since", interp.WaitingOnSince)
	row["ready_to_promote"] = interp.ReadyToPromote
	row["degraded"] = interp.Degraded

	return row
}

func setIfNonEmpty(row Row, key, value string) {
	if value != "" {
		row[key] = value
	}
}

// mergeJSONObject decodes blob (a JSON object) and copies its keys onto dst.
// An empty or malformed blob is skipped rather than failing the whole
// request: a bad display-fact blob must never take down the operator's
// triage board.
func mergeJSONObject(dst Row, blob string) {
	if blob == "" {
		return
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(blob), &decoded); err != nil {
		return
	}
	for k, v := range decoded {
		dst[k] = v
	}
}

// decodeStringArray decodes blob (a JSON array of strings) or returns nil
// for an empty or malformed blob.
func decodeStringArray(blob string) []string {
	if blob == "" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(blob), &out); err != nil {
		return nil
	}
	return out
}

// hasMatchReason and hasWatchLabelReason are ported verbatim from the retired PR tool's
// the retired PR tool's internal/snapshot/ordering.go (hasMatchReason) and
// builder.go's inline watch-label scan.
func hasMatchReason(reasons []string, want string) bool {
	for _, r := range reasons {
		if r == want {
			return true
		}
	}
	return false
}

func hasWatchLabelReason(reasons []string) bool {
	for _, r := range reasons {
		if strings.HasPrefix(r, matchReasonLabelPrefix) {
			return true
		}
	}
	return false
}

// Payload is the GET /api/v1/dashboard response body: the five named panel
// arrays, the hidden array, and root freshness/counter fields — see
// docs/behavior/pg-desk/interpret.md's "Panel placement" section and
// serve.md for the canonical description. Every array field is always
// non-nil (serializes as "[]", never "null").
type Payload struct {
	GeneratedAt         time.Time `json:"generated_at"`
	AgeSeconds          int       `json:"age_seconds"`
	Stale               bool      `json:"stale"`
	StaleAfterSeconds   int       `json:"stale_after_seconds"`
	SyncIntervalSeconds int       `json:"sync_interval_seconds"`
	// DroppedCount is always 0 in Phase 9: nothing in this packet's Consumes
	// scope (store reads only) computes a drop count — that is gather/
	// interpret's own concern, a later packet. Deliberately no `omitempty`,
	// matching the retired PR tool's own field (it must serialize as the numeral 0, never
	// vanish from the payload).
	DroppedCount int `json:"dropped_count"`

	TeamAwaitingOwner []Row `json:"team_awaiting_owner"`
	TeamAwaitingTeam  []Row `json:"team_awaiting_team"`
	TeamAwaitingMe    []Row `json:"team_awaiting_me"`
	MineAwaitingMe    []Row `json:"mine_awaiting_me"`
	MineAwaitingTeam  []Row `json:"mine_awaiting_team"`

	// The other_* panels hold PRs whose author is not in the configured team.
	OtherAwaitingOwner []Row `json:"other_awaiting_owner"`
	OtherAwaitingTeam  []Row `json:"other_awaiting_team"`
	OtherAwaitingMe    []Row `json:"other_awaiting_me"`

	// Hidden carries every row excluded from the five panels above because
	// its PR-level annotation is hidden (annotation.hidden), per the Binding
	// decisions section and design doc section 7.4's "Hidden and WIP are NOT
	// interpreted": serve joins annotation at read time, and a hidden row
	// leaves the panels entirely rather than being flagged in place — fixing
	// the live the retired PR tool defect where hidden rows stayed in the panel arrays.
	Hidden []Row `json:"hidden"`

	// Sources is the per-source data age (docs/behavior/pg-desk/freshness.md):
	// one row per connector backend with the time of its last SUCCESSFUL
	// origin fetch, never a per-row as_of. It is additive and always non-nil.
	// It is distinct from the pipeline-liveness fields above (generated_at,
	// age_seconds, stale), which describe meta.last_heartbeat and keep their
	// meaning and polarity (INV-FRESH-5).
	Sources []freshness.Row `json:"sources"`

	LastRunAt   string `json:"last_run_at,omitempty"`
	LastSweepAt string `json:"last_sweep_at,omitempty"`

	// Attention is the attention evaluator's groups (docs/behavior/pg-desk/
	// attention.md, "The dashboard payload"): exactly Result.Groups of the
	// attention.Evaluate call the pg-desk-attention plugin makes, in the
	// evaluator's canonical order. It is [] when nothing needs the operator
	// and null ONLY when the evaluation failed, in which case AttentionError
	// says why: a failed evaluation MUST NOT read as "all clear"
	// (INV-ATTNEVAL-6), and it MUST NOT take the five panels down with it.
	Attention      []attention.Group `json:"attention"`
	AttentionError string            `json:"attention_error,omitempty"`
}

// BuildPayload assembles the dashboard payload from the store, as of now.
// Callers MUST have already confirmed store.HasAnyInterpretation (the
// 503 gate); BuildPayload itself does not re-check it.
func BuildPayload(ctx context.Context, st *store.Store, cfg *config.Config, now time.Time) (*Payload, error) {
	return buildPayload(ctx, st, cfg, now, true)
}

// buildPayload is BuildPayload with the attention evaluation optional. The
// /metrics snapshot passes withAttention=false: the gauges read only the
// freshness fields, the dropped count and the source ages, and the evaluator
// (an extra store walk per call) was the largest single cost of a scrape
// (bead pg2-jj0ym).
func buildPayload(ctx context.Context, st *store.Store, cfg *config.Config, now time.Time, withAttention bool) (*Payload, error) {
	interps, err := st.ListInterpretations(ctx)
	if err != nil {
		return nil, fmt.Errorf("httpapi: build payload: %w", err)
	}

	p := &Payload{
		TeamAwaitingOwner: []Row{},
		TeamAwaitingTeam:  []Row{},
		TeamAwaitingMe:    []Row{},
		MineAwaitingMe:    []Row{},
		MineAwaitingTeam:  []Row{},

		OtherAwaitingOwner: []Row{},
		OtherAwaitingTeam:  []Row{},
		OtherAwaitingMe:    []Row{},
		Hidden:             []Row{},
		Sources:            []freshness.Row{},
	}

	panels := map[string]*[]Row{
		PanelTeamAwaitingOwner: &p.TeamAwaitingOwner,
		PanelTeamAwaitingTeam:  &p.TeamAwaitingTeam,
		PanelTeamAwaitingMe:    &p.TeamAwaitingMe,
		PanelMineAwaitingMe:    &p.MineAwaitingMe,
		PanelMineAwaitingTeam:  &p.MineAwaitingTeam,

		PanelOtherAwaitingOwner: &p.OtherAwaitingOwner,
		PanelOtherAwaitingTeam:  &p.OtherAwaitingTeam,
		PanelOtherAwaitingMe:    &p.OtherAwaitingMe,
	}

	// One batched read of every hidden/wip annotation, instead of two
	// annotation reads per interpretation row.
	hiddenWIP, herr := st.ListHiddenWIP(ctx)
	if herr != nil {
		hiddenWIP = nil // fail open toward visible, as a per-row error did
	}

	for _, interp := range interps {
		row := buildRow(interp)

		hw := hiddenWIP[store.HiddenWIPKey{Repo: interp.Repo, EntityType: interp.EntityType, EntityID: interp.EntityID}]
		hidden := hw.Hidden && hw.Err == nil
		// An annotation-read error is treated as "not hidden" (fail open
		// toward visible, not silently dropped): a store read glitch must
		// never disappear a row from the operator's triage board.

		switch {
		case hidden:
			p.Hidden = append(p.Hidden, row)
		default:
			if dest, ok := panels[interp.Panel]; ok {
				*dest = append(*dest, row)
			}
			// An interp.Panel value matching none of the five known panels
			// is dropped here: guaranteeing a valid value is interpret's job
			// (packet 5), not serve's.
		}
	}

	heartbeatPeriod := parseHeartbeatPeriod(cfg)
	syncIntervalSeconds := int(heartbeatPeriod.Seconds())
	staleAfterSeconds := syncIntervalSeconds * boundIntervals

	lastHeartbeat, _, err := st.GetMeta(ctx, store.MetaKeyLastHeartbeat)
	if err != nil {
		return nil, fmt.Errorf("httpapi: build payload: read meta.last_heartbeat: %w", err)
	}
	generatedAt := parseAsOf(lastHeartbeat)

	p.GeneratedAt = generatedAt
	p.SyncIntervalSeconds = syncIntervalSeconds
	p.StaleAfterSeconds = staleAfterSeconds
	p.AgeSeconds = ageSeconds(generatedAt, now)
	p.Stale = isStale(generatedAt, now, staleAfterSeconds)

	if lastRun, found, gerr := st.GetMeta(ctx, store.MetaKeyLastRun); gerr != nil {
		return nil, fmt.Errorf("httpapi: build payload: read meta.last_run: %w", gerr)
	} else if found {
		p.LastRunAt = lastRun
	}
	if lastSweep, found, gerr := st.GetMeta(ctx, store.MetaKeyLastSweep); gerr != nil {
		return nil, fmt.Errorf("httpapi: build payload: read meta.last_sweep: %w", gerr)
	} else if found {
		p.LastSweepAt = lastSweep
	}

	sources, err := freshness.Sources(ctx, st, cfg, now)
	if err != nil {
		return nil, fmt.Errorf("httpapi: build payload: %w", err)
	}
	p.Sources = sources

	if withAttention {
		p.Attention, p.AttentionError = evaluateAttention(ctx, st, cfg, now)
	}

	return p, nil
}

// evaluateAttention runs the shared evaluator over the same store the panels
// were read from, as of now, and returns its groups. It makes the SAME
// attention.Evaluate call, on the same inputs (the first configured
// repository, the default store-backed PR-stack source), as the pg-desk-attention plugin, so the
// two surfaces cannot disagree (INV-ATTNEVAL-2). A failure returns nil groups
// and the reason; it never returns an empty list for a failed evaluation.
func evaluateAttention(ctx context.Context, st *store.Store, cfg *config.Config, now time.Time) ([]attention.Group, string) {
	if cfg == nil || len(cfg.Repos) == 0 {
		return nil, "no repository configured"
	}
	res, err := attention.Evaluate(ctx, attention.Inputs{
		Store:  st,
		Repo:   cfg.PrimaryRepo(),
		Config: cfg,
		Clock:  interpret.FixedClock(now),
	})
	if err != nil {
		return nil, err.Error()
	}
	if res.Groups == nil {
		return []attention.Group{}, ""
	}
	return res.Groups, ""
}

// parseHeartbeatPeriod parses cfg.HeartbeatPeriod as a Go duration, falling
// back to defaultHeartbeatPeriod when cfg is nil, the field is empty, or it
// fails to parse as a positive duration — Binding decisions: "heartbeat_period
// is a config key ... never a hardcoded duration" governs the STALE BOUND
// computation; this fallback only covers the degenerate case of a config
// that omits the key entirely, mirroring the retired PR tool's own default-cadence pattern.
func parseHeartbeatPeriod(cfg *config.Config) time.Duration {
	if cfg == nil || cfg.HeartbeatPeriod == "" {
		return defaultHeartbeatPeriod
	}
	d, err := time.ParseDuration(cfg.HeartbeatPeriod)
	if err != nil || d <= 0 {
		return defaultHeartbeatPeriod
	}
	return d
}

// parseAsOf, ageSeconds, and isStale mirror the retired PR tool's
// the retired PR tool's internal/freshness/freshness.go (ParseAsOf/AgeSeconds/
// IsStale) exactly: a zero/unparseable as-of is stale by definition (fail
// closed), a future as-of (clock skew) is fresh, and "exactly at the bound"
// is not yet past it.
func parseAsOf(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

func ageSeconds(asOf, now time.Time) int {
	if asOf.IsZero() {
		return 0
	}
	d := now.Sub(asOf)
	if d < 0 {
		return 0
	}
	return int(d.Seconds())
}

func isStale(asOf, now time.Time, boundSeconds int) bool {
	if asOf.IsZero() {
		return true
	}
	return now.Sub(asOf) > time.Duration(boundSeconds)*time.Second
}

// PollIntervalFunc returns the router's poll interval for an entity type;
// ok is false when it is unknown. pg-desk does not own the interval, so the
// process that runs serve supplies it (see WithPollInterval).
type PollIntervalFunc func(entityType string) (interval time.Duration, ok bool)

type options struct {
	pollInterval PollIntervalFunc
	snapshotCtx  context.Context
	// readStore, when set, is the read-only pool every handler reads through.
	readStore *store.Store
	// snapshotEvery overrides snapshotInterval when positive.
	snapshotEvery time.Duration
	// withProvider receives the catalog's meter provider before the catalog
	// registers its own instruments.
	withProvider func(metric.MeterProvider)
}

// Option customises NewHandler.
type Option func(*options)

// WithPollInterval supplies the router poll interval used to evaluate the
// sweep sizing bound behind the pg_desk_sweep_bound_violated metric. It is
// called on every scrape, so a changed router config is picked up without a
// restart. Without it the metric reports no verdict (no series).
func WithPollInterval(fn PollIntervalFunc) Option {
	return func(o *options) { o.pollInterval = fn }
}

// WithMetricsSnapshot makes /metrics serve a cached snapshot of the whole
// catalog, rebuilt in the background every snapshotInterval until ctx ends,
// instead of collecting on every scrape. Scrape latency then no longer depends
// on host load; a snapshot that is too old shows in
// pg_desk_metrics_snapshot_age_seconds. Without it every scrape collects live.
func WithMetricsSnapshot(ctx context.Context) Option {
	return func(o *options) { o.snapshotCtx = ctx }
}

// WithMeterProvider hands fn the meter provider behind /metrics, so the caller
// can register instruments of its own on it (serve registers the shared
// daemon signals). fn runs once, while the handler is built.
func WithMeterProvider(fn func(metric.MeterProvider)) Option {
	return func(o *options) { o.withProvider = fn }
}

// WithMetricsSnapshotInterval sets how often the background snapshot is
// rebuilt (default snapshotInterval, 30 s). Only meaningful with
// WithMetricsSnapshot; a non-positive value keeps the default.
func WithMetricsSnapshotInterval(d time.Duration) Option {
	return func(o *options) { o.snapshotEvery = d }
}

// WithReadStore makes the handler read through rd, a read-only pool on the same
// database (store.OpenReadPool), instead of through the writer handle: the
// /metrics snapshot build, the dashboard and the ready gate then use their own
// connections and no longer queue behind the writer's single one. rd MUST
// reject writes; nothing on these paths writes.
func WithReadStore(rd *store.Store) Option {
	return func(o *options) { o.readStore = rd }
}

// NewHandler returns the pg-desk serve HTTP handler: GET /api/v1/dashboard
// and GET /metrics, both gated behind the same 503-until-first-interpretation
// check. It returns an error only if constructing the OTel metrics catalog
// (newMetricsHandler, in metrics_handler.go) fails — in practice this
// cannot happen with a fresh registry and a fixed, valid instrument set,
// but the constructor is fallible so we propagate rather than panic.
func NewHandler(ctx context.Context, st *store.Store, cfg *config.Config, opts ...Option) (http.Handler, error) {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	if o.readStore != nil {
		st = o.readStore
	}
	metricsHandler, err := newMetricsHandler(ctx, st, cfg, o.pollInterval, o.snapshotCtx, o.snapshotEvery, func(ro *registryOptions) { ro.withProvider = o.withProvider })
	if err != nil {
		return nil, fmt.Errorf("httpapi: new handler: %w", err)
	}
	mux := http.NewServeMux()
	mux.Handle("/api/v1/dashboard", dashboardHandler(ctx, st, cfg))
	mux.Handle("/metrics", metricsHandler)
	return readyGate(ctx, st, mux), nil
}

// readyGate implements the Binding decisions section's "503 for every route
// until the interpretation table has ≥1 row" — it wraps every route this
// package registers, including /metrics.
//
// Once the table has been seen non-empty the answer is remembered for the life
// of the handler (a store does not go back to having no interpretation), so a
// /metrics scrape after that point performs no database query at all.
func readyGate(ctx context.Context, st *store.Store, next http.Handler) http.Handler {
	var sawReady atomic.Bool
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !sawReady.Load() {
			ready, err := st.HasAnyInterpretation(ctx)
			if err != nil {
				http.Error(w, `{"error":"store read failed"}`, http.StatusInternalServerError)
				return
			}
			if !ready {
				http.Error(w, `{"error":"no interpretation yet"}`, http.StatusServiceUnavailable)
				return
			}
			sawReady.Store(true)
		}
		next.ServeHTTP(w, r)
	})
}

func dashboardHandler(ctx context.Context, st *store.Store, cfg *config.Config) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The build follows the request (a client that gave up) and the
		// server (shutdown): it stops at its next store read when either ends.
		buildCtx, cancel := context.WithCancel(r.Context())
		defer cancel()
		stop := context.AfterFunc(ctx, cancel)
		defer stop()
		if ctx.Err() != nil {
			// AfterFunc runs cancel on its own goroutine; cancel here so an
			// already-ended server context stops the build deterministically.
			cancel()
		}
		payload, err := BuildPayload(buildCtx, st, cfg, nowUTC()) //nolint:contextcheck // buildCtx derives from the request context and the server context
		if err != nil {
			http.Error(w, `{"error":"store read failed"}`, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(payload)
	})
}
