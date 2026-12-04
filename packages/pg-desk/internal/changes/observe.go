package changes

import (
	"context"
	"sort"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// FlowEntityTypes are the entity types the change flow knows (the keys of
// config.WatchConfig). Observe always reports these, plus any other type it
// finds in the store.
var FlowEntityTypes = []string{"issue", "thread"}

// RecordCount is the number of change_log records of one (kind, origin)
// pair. A record carrying several kinds counts once under each.
type RecordCount struct {
	Kind   string
	Origin string
	Count  int64
}

// TypeFlow is one entity type's change-flow observability [design 11].
type TypeFlow struct {
	Type string
	// Records counts the retained change_log records by kind and origin,
	// sorted by (kind, origin).
	Records []RecordCount
	// MaxSeq is the highest change_log seq of this type (0 when none).
	MaxSeq int64
	// Active is ActiveCount and Due is DueBacklog at the observation time.
	Active int
	Due    int
	// Stats are the persisted hydration totals (never-nil Degraded map).
	Stats HydrationStats
	// Repeated is RepeatedDegraded(Stats) restricted to entities that still
	// exist: a stored entity row or a failed-ingest entry. A degraded run of
	// an entity with neither can never be cleared by a successful hydration,
	// so it is not reported. A stored PR the age sweep never selects is dropped
	// once its degraded run is older than the sweep bound.
	Repeated map[string]DegradedEntity
}

// ConsumerFlow is one registered consumer's position: Lag is the type's
// MaxSeq minus the consumer's Cursor (never negative); SeenAt is its liveness
// stamp (empty when it never read).
type ConsumerFlow struct {
	Name   string
	Type   string
	Cursor int64
	Lag    int64
	SeenAt string
}

// Flow is the whole change-flow observation. Migrated is false on a store
// that is not on the new schema (or has none): the change-flow tables do not
// exist there, so Types and Consumers are empty and the caller degrades
// instead of refusing.
type Flow struct {
	Migrated  bool
	Types     []TypeFlow
	Consumers []ConsumerFlow
	// IngestFailed is the number of failed-ingest entries and IngestFlagged
	// the flagged ones among them (permanent failure class, no longer
	// retried), sorted by (instance, entity id, seq).
	IngestFailed  int
	IngestFlagged []store.IngestFailure
}

// Observe reads the change-flow observability from the store at now: the
// single definition /metrics and `status` share. It only reads. maxAge is the
// sweep bound D used for the due backlog of the types that still have an age
// sweep. The issue type's Due is its pending hydrations: the watched entities
// not yet hydrated plus the failed-ingest entries (see DueBacklog).
func Observe(ctx context.Context, st *store.Store, now time.Time, maxAge time.Duration) (Flow, error) {
	version, err := st.SchemaVersion(ctx)
	if err != nil {
		return Flow{}, err
	}
	if version < store.NewSchemaVersion {
		return Flow{}, nil
	}
	entities, err := st.ListEntityFlow(ctx)
	if err != nil {
		return Flow{}, err
	}
	consumers, err := st.ListConsumers(ctx)
	if err != nil {
		return Flow{}, err
	}
	failures, err := st.ListIngestFailures(ctx, "")
	if err != nil {
		return Flow{}, err
	}

	live := map[string]bool{} // entityType + "\x00" + entityID of what can still hydrate
	for _, e := range entities {
		live[e.EntityType+"\x00"+e.EntityID] = true
	}
	pendingIngest := map[string]bool{}
	for _, f := range failures {
		pendingIngest[f.EntityID] = true
	}

	seen := map[string]bool{}
	var types []string
	addType := func(t string) {
		if t != "" && !seen[t] {
			seen[t] = true
			types = append(types, t)
		}
	}
	for _, t := range FlowEntityTypes {
		addType(t)
	}
	var extra []string
	for _, e := range entities {
		if !seen[e.EntityType] {
			extra = append(extra, e.EntityType)
		}
	}
	for _, c := range consumers {
		if !seen[c.Type] {
			extra = append(extra, c.Type)
		}
	}
	sort.Strings(extra)
	for _, t := range extra {
		addType(t)
	}

	var sweepable map[string]bool // read on first need
	flow := Flow{Migrated: true, IngestFailed: len(failures)}
	retryable := 0
	for _, f := range failures {
		if f.Flagged() {
			flow.IngestFlagged = append(flow.IngestFlagged, f)
		} else {
			retryable++
		}
	}
	sort.Slice(flow.IngestFlagged, func(i, j int) bool {
		a, b := flow.IngestFlagged[i], flow.IngestFlagged[j]
		if a.Instance != b.Instance {
			return a.Instance < b.Instance
		}
		if a.EntityID != b.EntityID {
			return a.EntityID < b.EntityID
		}
		return a.Seq < b.Seq
	})
	maxSeq := map[string]int64{}
	kinds, err := st.ChangeKindCountsAll(ctx)
	if err != nil {
		return Flow{}, err
	}
	for _, t := range types {
		ks := kinds[t]
		counts, top := ks.Counts, ks.MaxSeq
		maxSeq[t] = top

		stats, err := ReadHydrationStats(ctx, st, t)
		if err != nil {
			return Flow{}, err
		}
		tf := TypeFlow{
			Type:     t,
			MaxSeq:   top,
			Active:   ActiveCount(entities, t),
			Due:      DueBacklog(entities, t, now, maxAge, retryable),
			Stats:    stats,
			Repeated: RepeatedDegraded(stats),
		}
		for id, e := range tf.Repeated {
			if !live[t+"\x00"+id] && !pendingIngest[id] {
				delete(tf.Repeated, id)
				continue
			}
			// A stored PR the age sweep never selects (no open anchor) is
			// re-read only by a change event; once its degraded run is older
			// than the sweep bound nothing is going to clear it, so it is no
			// longer reported.
			if t == "pr" && !pendingIngest[id] && agedOut(e.Since, now, maxAge) {
				if sweepable == nil {
					if sweepable, err = st.SweepablePRIDs(ctx); err != nil {
						return Flow{}, err
					}
				}
				if !sweepable[id] {
					delete(tf.Repeated, id)
				}
			}
		}
		for _, k := range counts { // already sorted by (kind, origin)
			tf.Records = append(tf.Records, RecordCount{Kind: k.Kind, Origin: k.Origin, Count: k.Count})
		}
		flow.Types = append(flow.Types, tf)
	}
	for _, c := range consumers {
		lag := maxSeq[c.Type] - c.Cursor
		if lag < 0 {
			lag = 0
		}
		flow.Consumers = append(flow.Consumers, ConsumerFlow{
			Name: c.Name, Type: c.Type, Cursor: c.Cursor, Lag: lag, SeenAt: c.SeenAt,
		})
	}
	return flow, nil
}

// SweepInputs are the inputs of the sweep sizing bound [design 8.4] for one
// type, as `status` reports them: the bound itself needs the router's poll
// interval, which pg-desk does not own, so only `doctor --router-config`
// evaluates it.
type SweepInputs struct {
	ActiveCount int
	MaxPerPoll  int
	MaxAge      time.Duration
}

// SweepInputsFor returns the bound's inputs for one observed type.
func SweepInputsFor(cfg *config.Config, tf TypeFlow) SweepInputs {
	return SweepInputs{ActiveCount: tf.Active, MaxPerPoll: cfg.SweepMaxPerPoll(), MaxAge: cfg.SweepMaxAge()}
}

// Sweep tiers accepted by SweepInputsForTier.
const (
	// TierRemote is the re-hydration tier, aged by sweep.max_age.
	TierRemote = "remote"
	// TierLocal is the local reconcile tier, aged by sweep.reconcile_age.
	TierLocal = "local"
)

// SweepInputsForTier returns the sizing bound's inputs for one observed type
// and age-sweep tier. TierRemote is identical to SweepInputsFor (sweep.max_age).
// TierLocal ages by sweep.reconcile_age and takes the local tier's cap, which
// is sweep.max_per_poll (the same key caps each tier separately). An unknown
// tier is treated as TierRemote.
func SweepInputsForTier(cfg *config.Config, tf TypeFlow, tier string) SweepInputs {
	in := SweepInputsFor(cfg, tf)
	if tier == TierLocal {
		in.MaxAge = cfg.ReconcileAge()
	}
	return in
}

// agedOut reports whether a degraded run that began at since (RFC3339) is
// older than maxAge at now. An unparseable time is never aged out.
func agedOut(since string, now time.Time, maxAge time.Duration) bool {
	t, err := time.Parse(time.RFC3339, since)
	return err == nil && now.Sub(t) > maxAge
}
