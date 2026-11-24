// Package hydrate is pg-desk's hydration application service: the targeted
// entity refresh, the Jira issue hydration of `run issue`, and backend
// resolution live here behind one Deps struct, so the cobra code only parses
// flags and renders. It is the first internal/app use case; later verbs follow
// the same Deps pattern, one use case at a time.
package hydrate

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/changes"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/gather"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/pipeline"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

const (
	entityTypeIssue = "issue"

	// RefreshChangeKind is the gather.ChangeKind a targeted refresh passes to
	// RunEntityChange. It MUST NOT be ChangeRemoved (a genuinely not-found
	// entity must fail loudly) and SHOULD NOT be ChangeSweep (a sweep skips
	// re-fetching an unchanged PR head, defeating an explicit refresh).
	RefreshChangeKind = gather.ChangeChanged

	// RefreshOrigin labels the change_log row an operator-invoked refresh appends.
	RefreshOrigin = "pg-desk"
)

// Connector is the connector port of the hydration service: the hydrator a
// read goes through and the issue-backend probe (a backend-pinned daemon read).
type Connector interface {
	// Hydrator builds the entity-change hydrator for one config and store.
	Hydrator(cfg *config.Config, st *store.Store) changes.Hydrator
	// ProbeOwning asks each owning instance in order whether it holds the issue.
	ProbeOwning(ctx context.Context, cfg *config.Config, st *store.Store, id string) (instance string, held bool, err error)
}

// Injector is the router injector port: the hook that lets the caller emit
// router events after a hydration. It is optional (nil means none).
type Injector interface {
	Inject(ctx context.Context, entityType, entityID string) error
}

// Deps is everything the use cases need from the outside world.
type Deps struct {
	Config    *config.Config
	Store     *store.Store
	Connector Connector
	Clock     func() time.Time
	Injector  Injector
}

// Service is the hydration service over Deps.
type Service struct{ d Deps }

// New returns a Service. A nil Connector uses the production gatherer-backed one
// built over a pipeline.
func New(d Deps) *Service {
	if d.Connector == nil {
		d.Connector = GatherConnector{}
	}
	if d.Clock == nil {
		d.Clock = time.Now
	}
	return &Service{d: d}
}

// GatherConnector is the production Connector: a pipeline hydrator and the
// gather package's issue probe over the connector client.
type GatherConnector struct {
	// Options are passed to pipeline.New.
	Options []pipeline.Option
}

// Hydrator implements Connector.
func (c GatherConnector) Hydrator(cfg *config.Config, st *store.Store) changes.Hydrator {
	return pipeline.New(cfg, st, c.Options...)
}

// ProbeOwning implements Connector.
func (GatherConnector) ProbeOwning(ctx context.Context, cfg *config.Config, st *store.Store, id string) (string, bool, error) {
	return changes.ProbeOwning(ctx, gather.NewGatherer(cfg, st), cfg, id)
}

// Refresh hydrates one entity through RunEntityChange with RefreshChangeKind and
// records the outcome through changes.RecordHydration. For an issue it first
// resolves the backend (the entity's backend column, else the configured
// watched queries, else the single owning instance for an id matching
// ticket_patterns) and pins the read to it. An ambiguous id fails with
// changes.ErrAmbiguousBackend before any read. watch asks the backend to watch
// the entity and marks it watched in the SAME write; with no resolved backend
// the owning instances are probed for the id. A failed or degraded read writes
// nothing.
func (s *Service) Refresh(ctx context.Context, entityType, entityID string, watch bool) (pipeline.EntityChangeResult, error) {
	cfg, st := s.d.Config, s.d.Store
	if cfg == nil {
		return pipeline.EntityChangeResult{}, errors.New("refresh: no config")
	}
	opts := pipeline.EntityChangeOptions{
		Origin:             RefreshOrigin,
		ThreadActiveWindow: cfg.ThreadActiveWindow(),
	}
	if entityType == entityTypeIssue {
		instance, owning, err := changes.ResolveIssueBackend(ctx, cfg, st, entityID)
		if err != nil {
			return pipeline.EntityChangeResult{}, err
		}
		if instance == "" && watch {
			var held bool
			instance, held, err = s.d.Connector.ProbeOwning(ctx, cfg, st, entityID)
			if err != nil {
				res := pipeline.EntityChangeResult{}
				changes.RecordHydration(ctx, st, entityType, entityID, res, err)
				return res, err
			}
			owning = held
		}
		opts.Backend = instance
		// An owning backend is asked to watch the entity; a backend that keeps no
		// store (beads) has nothing to ask, so the hydration write alone marks it
		// watched (WatchLocal) and appends its one added row.
		opts.Watch = watch && owning
		opts.WatchLocal = watch && !owning
		// A refresh of an unchanged issue writes nothing.
		opts.SkipUnchangedWrite = true
	}
	res, err := s.d.Connector.Hydrator(cfg, st).RunEntityChange(ctx, entityType, entityID, RefreshChangeKind, opts)
	changes.RecordHydration(ctx, st, entityType, entityID, res, err)
	return res, err
}

// HydrateIssue stores ticketKey as an issue entity so attention rules can read
// the issue itself, not only the PRs that mention it. It is config-driven: it
// does nothing unless watch.issue.queries names at least one query. A `removed`
// change re-reads an issue the store already holds and is a no-op for one it
// does not.
//
// When the configuration has an owning backend, no entity keeps a NULL backend
// column: the id's backend is the stored column, else a non-owning watch set
// that holds it, else the first owning instance whose backend-pinned read holds
// it, else the non-owning agent tracker backend.
func (s *Service) HydrateIssue(ctx context.Context, h changes.Hydrator, ticketKey string, change gather.ChangeKind) error {
	cfg, st := s.d.Config, s.d.Store
	if len(cfg.WatchQueries(entityTypeIssue)) == 0 {
		return nil
	}
	repo := cfg.PrimaryRepo()
	row, known, err := st.GetEntity(ctx, repo, entityTypeIssue, ticketKey)
	if err != nil {
		return fmt.Errorf("check entity known: %w", err)
	}
	if change == gather.ChangeRemoved && !known {
		return nil
	}
	owning := cfg.OwningInstances(entityTypeIssue)
	if len(owning) == 0 {
		return snapshot(ctx, h, ticketKey, change, pipeline.EntityChangeOptions{
			Origin: RefreshOrigin, SnapshotOnly: true, KeepActive: true,
		})
	}
	if err := st.RequireNewSchema(ctx); err != nil {
		return err
	}

	backend := ""
	if known {
		backend = row.Backend
	}
	if backend == "" {
		backend, err = s.ResolveBackend(ctx, ticketKey)
		if err != nil {
			return err
		}
	}
	if !slices.Contains(owning, backend) {
		if err := snapshot(ctx, h, ticketKey, change, pipeline.EntityChangeOptions{
			Origin: RefreshOrigin, SnapshotOnly: true, KeepActive: true,
		}); err != nil {
			return err
		}
		if backend == "" || (known && row.Backend == backend) {
			return nil
		}
		if err := st.SetEntityColumns(ctx, repo, entityTypeIssue, ticketKey, &backend, nil); err != nil {
			return fmt.Errorf("write backend %s: %w", backend, err)
		}
		return nil
	}
	return snapshot(ctx, h, ticketKey, change, pipeline.EntityChangeOptions{
		Origin: RefreshOrigin, Backend: backend, SnapshotOnly: true,
	})
}

// snapshot is the one snapshot hydration of an issue. A degraded read is an
// error (nothing written, the next event retries).
func snapshot(ctx context.Context, h changes.Hydrator, ticketKey string, change gather.ChangeKind, opts pipeline.EntityChangeOptions) error {
	res, err := h.RunEntityChange(ctx, entityTypeIssue, ticketKey, change, opts)
	if err != nil {
		return err
	}
	if res.Degraded != "" {
		from := ""
		if opts.Backend != "" {
			from = " from " + opts.Backend
		}
		return fmt.Errorf("issue %s read%s was degraded (%s): nothing written, retry", ticketKey, from, res.Degraded)
	}
	return nil
}

// ResolveBackend names the backend of a ticket key whose entity has no backend
// column yet. A non-owning watched query whose persisted watch set holds the id
// names its instance without any call; otherwise the owning instances are
// probed in order with a backend-pinned read, the first that holds the id wins,
// and an id none holds belongs to the non-owning agent tracker backend ("" when
// none is configured). An unavailable daemon fails the probe with an error and
// nothing is written.
func (s *Service) ResolveBackend(ctx context.Context, ticketKey string) (string, error) {
	cfg, st := s.d.Config, s.d.Store
	inst, owning, err := changes.ResolveIssueBackend(ctx, cfg, st, ticketKey)
	if err != nil {
		return "", err
	}
	if inst != "" && !owning {
		return inst, nil
	}
	held, ok, err := s.d.Connector.ProbeOwning(ctx, cfg, st, ticketKey)
	if err != nil {
		return "", err
	}
	if ok {
		return held, nil
	}
	return cfg.AgentTrackerBackend, nil
}
