// Package serve assembles the pg-connector-github daemon from the parts the
// sibling packages built: the process shell (state directory, lock, socket,
// drain), the request router and its gate, the store, the budget governor, the
// scheduler, the summary group and the query runner, the group refresh engine
// with its six group fetchers, the viewer identity, the posted-review sidecar,
// the logs and the telemetry, and the Phase 2 and Phase 3a ops.
//
// # Startup order
//
//  1. The rendered config is already read (the binary loaded it).
//  2. The state directory is created (0700), the single-instance lock is taken,
//     a stale socket is removed and the socket is opened (proc.Start), so a
//     supervisor's health check connects at once.
//  3. The router's gate is closed: every op answers unavailable with a
//     "migrating:" message, and the socket server starts accepting.
//  4. The store is opened and migrated. A schema NEWER than this binary refuses
//     to start (a log line, exit 3, the file untouched); a corrupt store or a
//     failed migration is moved aside with a timestamp, logged, and the daemon
//     starts empty (the governor's caps are what limit the refill). While a
//     migration runs the gate's message carries its progress.
//  5. The event log, the telemetry and the governor come up; the governor's
//     pause changes and every spend go to the structured log, the event log and
//     the telemetry.
//  6. The viewer is resolved (a failure is not fatal: the daemon is then
//     unauthenticated or retrying, and says so in auth_status).
//  7. The change engine is built (it detects inside the store transactions, so
//     it comes before the services it is installed on) and is installed at
//     construction on the summary persister's Hook, the summary service's
//     OnGone and the group engine's OnGroupStoring and OnGone; the group
//     engine gets it as its origin hints. The posted-review sidecar is opened
//     from the daemon's own environment (a failure is logged and the write
//     path answers unavailable; startup goes on), the metered gh runner and
//     Provider are built, the group engine is built and the six group
//     fetchers (detail, conversation, files, commits, pending, runs) are
//     registered with it, the revalidation handler is installed on the
//     summary service's OnSummaryRefreshed hook, the telemetry observers (the
//     group engine's and the change engine's) are installed, and the three
//     identity flushes are registered (the @me query flush, the pending-group
//     flush and the sidecar-view flush). The query runner is built with the
//     change engine and a confirming entity read, so the membership rows
//     (entered_query, left_query) are written.
//  8. The change feed is built over the runner (a store that was moved aside
//     in step 4 is recorded for it here, so the first poll of every cursor key
//     answers cursor_expired) and the settle lifecycle over the engine and the
//     group engine. A failure of either aborts startup.
//  9. The ops are registered: pr list, auth_status, status (with the changes
//     section), show, files, commits, review_pending, review_submit, review_publish, reply, search,
//     list_activity, changes, changes_ack, refresh and explain (with the
//     pending settle row and the last changes); ci auth_status, status,
//     list_runs, get_logs, rerun_failed, changes, changes_ack, refresh and
//     explain. Every other op stays unknown_op.
//  10. The scheduler's queue is rebuilt from the stored due times, the summary
//     service's first and the group engine's after it (nothing is fetched by
//     the rebuild itself: the governor admits every spend, so a start after a
//     long outage catches up at the governor's rate); then the settle
//     lifecycle recovers the pending change rows the last run left (it
//     re-queues the groups each awaits, or appends the row at once when its
//     deadline has passed); then the scheduler, the settle loop and the sweep
//     (expiry and the change feed's retention) start.
//  11. The gate opens.
//
// A SIGTERM (ctx ending) drains: the listener closes, in-flight requests finish,
// then the registered hooks run in order (the engine's in-flight writes finish,
// the scheduler and the background loops stop, every pending settle row is
// appended so no detected change is lost, the telemetry flushes, and the
// store's WAL checkpoint and close come last) and the lock is released.
//
// # What is not here
//
// The umbrella's forwarding of changes, the ci changes verb and the
// owns_changes handling belong to a later phase; the daemon's own ops are
// complete. The revalidation hook is composed with chain; the change engine is
// not on it (it detects inside the store transaction).
package serve

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/metric"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/changes"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/changeview"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/ciprovider"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/conversation"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/detail"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/entity"
	chgfeed "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/feed"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/github"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/groups"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/groupsvc"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/identity"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/logs"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/metered"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/ops/auth"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/ops/changesop"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/ops/ciops"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/ops/diag"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/ops/inspect"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/ops/list"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/ops/passthrough"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/ops/prread"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/ops/review"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/ops/status"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/pending"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/prfacts"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/query"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/ratefeed"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/revalidate"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/runs"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/sidecar"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/sidecar/legacyimport"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/summary"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-github/internal/telemetry"
	kernel "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/connectord/daemon"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/connectord/governor"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/connectord/proc"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/connectord/router"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/connectord/scheduler"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/connectord/socket"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/connectord/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
	"github.com/phillipgreenii/x/exitcode"
)

// Exit codes of Run, the shared x/exitcode values. 1 stays reserved for
// unexpected errors and 2 for usage.
const (
	// ExitOK is a clean drain.
	ExitOK = 0
	// ExitRefused is a serve that refused to start or failed while draining:
	// the lock is held, the socket path is too long, the state directory is
	// unusable, the store is newer than this binary, a drain hook failed. It is
	// exitcode.Unavailable: the daemon is not serving, and starting it after
	// fixing the cause (or waiting for the lock holder) may succeed.
	ExitRefused = exitcode.Unavailable
)

// Instances are the instance names the daemon serves.
var Instances = []string{"pr", "ci"}

// Options configure Run.
type Options struct {
	// Config is the loaded config (REQUIRED).
	Config *config.Config
	// Version is the stamped build version, also the build id the socket frames
	// carry.
	Version string
	// Stderr receives the reason a serve refused to start; nil discards it.
	Stderr io.Writer
	// Hooks are the timing seams of a test build; the zero value is production.
	Hooks Hooks

	// PeerUID and OwnUID override the process shell's peer-credential call and
	// the daemon's own uid, and OnReady is called with the router once the gate
	// has opened. They are seams for an in-process test (a peer with another
	// uid cannot be made by a test that is not root; the registered op table is
	// read from the router); the binary leaves them nil.
	PeerUID func(net.Conn) (uint32, error)
	OwnUID  func() uint32
	// OnPhase is told each drain step as it begins (the run group's overrun
	// report names it); nil ignores it.
	OnPhase func(name string)
	OnReady func(rt *router.Router)

	// MeterProvider is where the daemon's instruments go; nil means the global
	// provider telemetry.Setup installed. It is a seam for an in-process test
	// that reads the metrics (the revalidation counter) from a manual reader; the
	// binary leaves it nil.
	MeterProvider metric.MeterProvider
}

// Run runs the daemon until ctx ends and returns the process exit code. The
// start protocol and the shutdown lifecycle are the kernel's
// (pkg/connectord/daemon); this package supplies the Spec.
func Run(ctx context.Context, o Options) int {
	return kernel.Serve(ctx, NewSpec(o))
}

// NewSpec is the daemon kernel's description of the GitHub daemon: the lock and
// socket configuration and Assemble, which builds the daemon, its drain hooks
// (in the order they must run) and its startup. The caller may set the Spec's
// Args and WrapContext before handing it to daemon.Run.
func NewSpec(o Options) kernel.Spec {
	cfg := o.Config
	lockPath := filepath.Join(cfg.StateDir, config.LockFileName)
	log := logs.NewStructuredLog(cfg.StateDir, o.Version)
	return kernel.Spec{
		Name:   "pg-connector-github",
		Stderr: o.Stderr,
		Proc: proc.Config{
			StateDir:   cfg.StateDir,
			SocketPath: cfg.SocketPath,
			LockPath:   lockPath,
			Logger:     log,
			PeerUID:    o.PeerUID,
			OwnUID:     o.OwnUID,
			OnPhase:    o.OnPhase,
		},
		Assemble: func() kernel.Assembly { return assemble(o, log, lockPath) },
	}
}

// assemble builds the daemon once the lock is held.
func assemble(o Options, log *logs.StructuredLog, lockPath string) kernel.Assembly {
	cfg := o.Config
	log.LockAcquired(lockPath)

	d := &daemon{o: o, cfg: cfg, log: log, ev: logs.NewEventLog(cfg.StateDir, o.Version)}
	d.rt = router.New(router.Options{
		Instances:   Instances,
		CheckConfig: func(block json.RawMessage) error { return config.CheckBlock(cfg, block) },
	})
	d.rt.SetMigrating(true, "the daemon is starting")
	d.rt.Use(d.ev.Middleware())

	return kernel.Assembly{
		Handler: socket.Handler(d.rt, socket.ServerConfig{Build: o.Version, Logger: log}),
		Drain: []kernel.Hook{
			{Name: "writes", Run: d.drainWrites},
			{Name: "background", Run: d.stopBackground},
			{Name: "changes", Run: d.flushChanges},
			{Name: "telemetry", Run: d.stopTelemetry},
			{Name: "store", Run: d.closeStore},
		},
		Start: d.start,
	}
}

// errCancelled marks a startup cut short by the shutdown signal.
var errCancelled = fmt.Errorf("startup cancelled")

// daemon is the assembled daemon's state: what the drain hooks release.
type daemon struct {
	o   Options
	cfg *config.Config
	log *logs.StructuredLog
	ev  *logs.EventLog
	rt  *router.Router

	started time.Time

	// mu guards what startup sets and a drain hook (another goroutine) reads.
	mu          sync.Mutex
	st          *store.Store
	telShutdown func(context.Context) error
	bgCancel    context.CancelFunc
	draining    bool
	bg          sync.WaitGroup

	// opened is what store.Open reported (its Outcome says whether the feed must
	// record a moved-aside store); set once by openStore, before anything else
	// reads it.
	opened store.Result

	gov    atomic.Pointer[governor.Governor]
	sched  atomic.Pointer[scheduler.Scheduler]
	engine atomic.Pointer[groupsvc.Service]
	// summaries is the summary service, which the tracked gauges read; nil until
	// startup built it (the gauges report nothing before).
	summaries atomic.Pointer[summary.Service]
	// feed and settle are the change engine's parts the telemetry gauges, the
	// sweep and the drain reach; nil until startup built them (a hook that finds
	// nil does nothing).
	chgFeed atomic.Pointer[chgfeed.Feed]
	settle  atomic.Pointer[changes.Lifecycle]
}

// start runs startup steps 4 to 11 (see the package comment).
func (d *daemon) start(ctx context.Context) error {
	cfg := d.cfg
	hooks := d.o.Hooks

	// The background loops outlive startup: they stop on bgCancel, not when the
	// start context ends.
	bgCtx, bgCancel := context.WithCancel(context.WithoutCancel(ctx))
	d.mu.Lock()
	d.bgCancel = bgCancel
	d.mu.Unlock()

	if err := d.openStore(ctx); err != nil {
		return err
	}
	st := d.store()
	if ctx.Err() != nil {
		return errCancelled
	}

	// Logs and telemetry.
	shutdown, err := telemetry.Setup(ctx, telemetry.Config{Endpoint: cfg.OTelEndpoint, ServiceVersion: d.o.Version})
	if err != nil {
		d.log.Log("telemetry_setup_failed", "error", err.Error())
		shutdown = func(context.Context) error { return nil }
	}
	d.mu.Lock()
	d.telShutdown = shutdown
	d.mu.Unlock()
	tel, err := telemetry.New(telemetry.Options{
		MeterProvider: d.o.MeterProvider,
		StorePath:     filepath.Join(cfg.StateDir, config.StoreFileName),
		Governor: func() governor.State {
			if g := d.gov.Load(); g != nil {
				return g.State()
			}
			return governor.State{}
		},
		Scheduler: func() scheduler.State {
			if s := d.sched.Load(); s != nil {
				return s.State()
			}
			return scheduler.State{}
		},
		KnownOp: func(instance, op string) bool { return slices.Contains(d.rt.Ops(instance), op) },

		// The change engine's polled gauges. The feed is built after the telemetry
		// (it needs the query runner), so its positions are late-bound: until it
		// exists they report nothing.
		Pending:      st.CountPending,
		Watched:      func(ctx context.Context) (int, error) { return st.CountWatched(ctx, changes.Spec().EntityKind) },
		Tracked:      d.trackedCounts,
		TrackedLimit: cfg.TrackedSetLimit,
		Queries:      func(ctx context.Context) ([]store.QueryRow, error) { return st.ListQueries(ctx, true) },
		Started:      time.Now(),
		Consumers:    d.consumerPositions,
		ConfiguredQueries: func() []string {
			names := make([]string, 0, len(cfg.PR.Queries))
			for name := range cfg.PR.Queries {
				names = append(names, name)
			}
			slices.Sort(names)
			return names
		},
	})
	if err != nil {
		d.log.Log("telemetry_init_failed", "error", err.Error())
		tel = nil
	}
	if tel != nil {
		d.rt.Use(tel.Middleware())
		// The gauge callbacks read no store: this loop polls the store-backed
		// sources and they serve its last good result.
		d.background(bgCtx, "telemetry_poll", tel.Run)
	}
	onSpend := func(ev governor.SpendEvent) {
		d.ev.OnSpend(ev)
		if tel != nil {
			tel.RecordSpend(bgCtx, ev)
		}
	}
	onBatch := func(ids []string, role scheduler.Role) {
		if tel != nil {
			tel.RecordBatchSent(bgCtx, ids, role)
		}
	}

	// The governor: its caps are what limit the refill after a move-aside and
	// the catch-up after a long outage.
	gov, err := governor.NewWithContext(ctx, ratefeed.GovernorConfig(cfg.Settings), governor.Options{
		Store:         st,
		Logger:        d.log,
		OnPauseChange: d.log.OnPauseChange,
		OnSpend:       onSpend,
	})
	if err != nil {
		return fmt.Errorf("budget governor: %w", err)
	}
	d.gov.Store(gov)
	d.background(bgCtx, "governor_tick", func(ctx context.Context) {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				gov.Tick()
			}
		}
	})

	sched := scheduler.New(scheduler.Options{
		Gate:         gov,
		Workers:      cfg.Workers,
		FillHorizon:  cfg.FillHorizon.Std(),
		RetryDelay:   hooks.RetryDelay,
		PollInterval: hooks.PollInterval,
	})
	d.sched.Store(sched)

	// The origin: gh through the token-protected gateway, with the headers, the
	// rate-limit classification and the bounded retry (origin.go).
	cli := identity.NewGH(cfg.Host, cfg.GH)
	gh := newOrigin(cli, gov, nil, github.DefaultRetryPolicy())
	feed := ratefeed.New(gov, gh, nil)

	ent := entity.NewIdentity(st, nil)
	tracker := identity.New(identity.Options{
		Host: cfg.Host, GH: gh, Log: d.log, Governor: gov, Feed: feed,
		Interval: hooks.ViewerInterval, RetryInterval: hooks.ViewerInterval,
	})

	// The change engine detects inside the store transactions of the summary
	// persister and the group engine, so it is built first and installed at
	// construction on every transactional seam (the persister's Hook, the
	// summary service's OnGone, the group engine's OnGroupStoring and OnGone).
	// A construction failure aborts startup like any other component.
	chg, err := changes.New(changes.Config{
		SettleTimeout: cfg.SettleTimeout.Std(),
		BodyCap:       int(cfg.ChangeBodyCap),
	})
	if err != nil {
		return fmt.Errorf("change engine: %w", err)
	}
	chg.SetObserver(telemetry.NewChangeObserver(tel))

	// The summary service is built before the group engine (the engine needs
	// it), and its OnSummaryRefreshed hook is fixed at construction, so the hook
	// is a late-bound closure: the handler is installed below, once the engine
	// and the revalidation handler exist.
	var onRefreshed atomic.Pointer[func(*summary.Summary, summary.Stored)]
	svc, err := summary.NewService(summary.ServiceConfig{
		Store: st,
		Persister: &summary.Persister{
			Store: st, Identity: ent, TTL: cfg.SummaryTTL.Std(), TerminalTTL: cfg.TerminalTTL.Std(),
			Hook: chg.DetectSummary,
		},
		OnGone:      chg.DetectGone,
		Fetcher:     &summary.Fetcher{GH: gh, Governor: gov, Feed: feed, BatchSize: cfg.BatchSize},
		Identity:    ent,
		Scheduler:   sched,
		Expiry:      cfg.Expiry.Std(),
		BatchSize:   cfg.BatchSize,
		OnBatchSent: onBatch,
		OnSummaryRefreshed: func(prev *summary.Summary, next summary.Stored) {
			if h := onRefreshed.Load(); h != nil {
				(*h)(prev, next)
			}
		},
	})
	if err != nil {
		return fmt.Errorf("summary service: %w", err)
	}
	d.summaries.Store(svc)
	runner, err := query.New(query.Config{
		Settings: cfg, Store: st, Identity: ent, Tracker: svc, GH: gh,
		Governor: gov, Feed: feed, Scheduler: sched, Auth: tracker,
		// The membership rows (entered_query, left_query) and the entity read
		// that confirms a departure.
		Changes: chg, Confirm: query.NewConfirmer(svc, st),
		Log: d.log.Log,
	})
	if err != nil {
		return fmt.Errorf("query runner: %w", err)
	}

	// The posted-review sidecar, a table of the daemon's own store. The legacy
	// records of the old backend are imported once, here at start and before the
	// write ops register, from the daemon's own environment. An import failure
	// is logged loudly and the daemon runs on: no marker is written, so the next
	// start retries.
	pstore, serr := sidecar.Open(st)
	if serr != nil {
		d.log.Log("sidecar_unavailable", "error", serr.Error())
		pstore = nil
	}
	if pstore != nil {
		d.importLegacySidecar(ctx, st)
	}
	view := &pending.SidecarView{}
	if pstore != nil {
		view.Store = pstore
	}

	// The metered runner and the Provider over it: every origin call of the
	// groups and of the pass-through and write ops is admitted, limited and
	// booked by the governor. The runner's Feed runs over the RAW gh gateway,
	// never over the runner itself (and never over the origin, whose --include
	// handling the Feed does on its own).
	meteredFeed := ratefeed.New(gov, cli, nil)
	mr := &metered.Runner{Inner: cli, Governor: gov, Feed: meteredFeed}
	prov := metered.NewProvider(mr)

	// The group engine and the six fetchers.
	rules := groups.NewRules(cfg.Settings)
	engine, err := groupsvc.New(groupsvc.Config{
		Store: st, Scheduler: sched, Summary: svc, Rules: rules, Aliases: ent,
		Resolver: &entity.Resolver{Identity: ent, GH: gh, Governor: gov, Feed: feed, BatchSize: cfg.BatchSize},
		Identity: tracker, Governor: gov, Expiry: cfg.Expiry.Std(),
		OnGroupStoring: chg.DetectGroup, OnGone: chg.DetectGone,
	})
	if err != nil {
		return fmt.Errorf("group engine: %w", err)
	}
	engine.SetOriginHints(chg)
	d.engine.Store(engine)
	// The detail fetcher retries and falls back per PR by itself, so its gh is
	// the origin WITHOUT the retrying runner: a batch 502 would otherwise be
	// retried first and the per-PR retries would multiply.
	runsFetcher := &runs.Fetcher{Feed: meteredFeed, Store: st, Rules: *rules, Settings: cfg.Settings}
	engine.Register(&detail.Fetcher{GH: newOriginOnly(cli, gov, nil), Governor: gov, Feed: feed, BatchSize: cfg.BatchSize})
	engine.Register(&conversation.Fetcher{Reader: prov})
	engine.Register(&prfacts.FilesFetcher{Provider: prov})
	engine.Register(&prfacts.CommitsFetcher{Provider: prov})
	engine.Register(&pending.Fetcher{Reader: prov})
	engine.Register(runsFetcher)

	// Revalidation and the telemetry observer (the same observer value serves
	// the engine's staleness events and the handler's revalidation counter).
	var observer revalidate.Observer
	if tel != nil {
		o := telemetry.NewGroupObserver(tel)
		engine.SetObserver(o)
		observer = o
	}
	reval := revalidate.New(revalidate.Config{
		Store: st, Engine: engine, KeepAlive: svc.InKeepAlive, Rules: rules, Observer: observer,
		OnError: func(err error) { d.log.Log("revalidation_failed", "error", err.Error()) },
	})
	hook := chain(reval.OnSummaryRefreshed)
	onRefreshed.Store(&hook)

	// The change feed over the query runner's stored membership, and the settle
	// lifecycle that ends the pending rows (its queue is the group engine). A
	// failure of either aborts startup. A store that was moved aside has lost the
	// change log and every cursor, so the feed is told, and the first poll of
	// every key answers cursor_expired.
	chgFeed, err := chgfeed.New(chgfeed.Config{
		Store: st, Queries: chgfeed.NewQueries(runner, st, ent),
		Retention: cfg.ChangeLogRetention.Std(), ConsumerStaleAfter: cfg.ConsumerStaleAfter.Std(),
		Observer: telemetry.NewFeedObserver(tel),
	})
	if err != nil {
		return fmt.Errorf("change feed: %w", err)
	}
	d.chgFeed.Store(chgFeed)
	if d.opened.Outcome == store.OutcomeMovedAside {
		if err := chgFeed.NoteMovedAside(ctx, time.Now()); err != nil {
			return fmt.Errorf("record the moved-aside store for the change feed: %w", err)
		}
	}
	settle := &changes.Lifecycle{
		Engine: chg, Store: st, Queue: engine, Interval: time.Second, Log: d.log.Log,
	}
	d.settle.Store(settle)

	// A viewer switch flushes every stored result that depends on the viewer
	// and re-queues the configured queries at once; the pending groups and the
	// sidecar view are identity-scoped too.
	flushMe := identity.FlushMeQueries(st, func(key string) []string {
		name, _, _ := cutQueryKey(key)
		expr, _ := runner.Expr(name)
		return expr
	})
	tracker.RegisterFlush("viewer_queries", func(ctx context.Context) error {
		if err := flushMe(ctx); err != nil {
			return err
		}
		return runner.Schedule(ctx)
	})
	pending.RegisterFlushes(tracker, st, view, nil)

	// The viewer. A failure is not fatal: the tracker keeps the error, marks an
	// authentication failure, and the loop below retries.
	vctx, cancelV := context.WithTimeout(ctx, viewerStartBudget)
	if err := tracker.Refresh(vctx); err != nil {
		d.log.Log("viewer_refresh_failed", "error", err.Error())
	}
	cancelV()
	if ctx.Err() != nil {
		return errCancelled
	}
	d.background(bgCtx, "viewer", func(ctx context.Context) { d.viewerLoop(ctx, tracker) })

	// The ops.
	cvCfg := changeview.Config{Store: st, Settle: settle, Positions: chgFeed, Refs: ent}
	changeStatus, err := changeview.NewStatusSource(cvCfg)
	if err != nil {
		return fmt.Errorf("status change source: %w", err)
	}
	changeExplain, err := changeview.NewReader(cvCfg)
	if err != nil {
		return fmt.Errorf("explain change reader: %w", err)
	}
	static := status.StaticFromConfig(cfg, d.o.Version)
	d.started = time.Now()
	auth.Register(d.rt, tracker)
	if err := status.Register(d.rt, status.Config{
		Static: static, Budgets: gov, Scheduler: sched, Queries: st, Identity: tracker, Started: d.started,
		Changes: changeStatus,
	}); err != nil {
		return err
	}
	if err := list.Register(d.rt, list.Config{
		Queries: runner, Summaries: svc, Store: st, Identity: ent, Auth: tracker, Expiry: cfg.Expiry.Std(),
	}); err != nil {
		return err
	}
	for op, h := range prread.Handlers(prread.Deps{Engine: engine, Sidecar: view, Watcher: prread.NewWatcher(chg, st, ent), Store: st}) {
		d.rt.Register("pr", op, h)
	}
	d.rt.Register("pr", review.PublishOpName, review.PublishHandler(review.PublishDeps{Engine: engine, Provider: prov}))
	d.rt.Register("pr", review.ReplyOpName, review.ReplyHandler(review.ReplyDeps{Engine: engine, Provider: prov}))
	d.rt.Register("pr", review.OpName, review.Handler(review.Deps{
		Engine: engine, Provider: prov, Store: pstore,
	}))
	for op, h := range passthrough.Handlers(passthrough.Deps{GH: prov}) {
		d.rt.Register("pr", op, h)
	}
	for op, h := range ciops.Handlers(ciops.Deps{
		Engine: engine, Feed: meteredFeed, Logs: ciprovider.NewWithDeps(mr, nil), Runs: runsFetcher,
	}) {
		d.rt.Register("ci", op, h)
	}
	for instance, ops := range changesop.Handlers(changesop.Deps{Feed: chgFeed, Store: st, Aliases: ent}) {
		for op, h := range ops {
			d.rt.Register(instance, op, h)
		}
	}
	if err := inspect.Register(d.rt, inspect.Config{Store: st, Tracker: svc}); err != nil {
		return err
	}
	// refresh and the extended explain (which replaces the Phase 2 explain
	// registration: the router refuses a duplicate).
	dd := diag.Deps{
		Engine: engine, Summaries: svc, Queries: runner, Config: cfg, Store: st, Aliases: ent,
		Queue: sched, Rules: rules, Jobs: st,
		Changes: changeExplain,
	}
	for _, handlers := range []map[string]map[string]scriptout.OpHandler{diag.RefreshHandlers(dd), diag.ExplainHandlers(dd)} {
		for instance, ops := range handlers {
			for op, h := range ops {
				d.rt.Register(instance, op, h)
			}
		}
	}

	// The scheduler's queue, from the stored due times.
	if _, err := svc.Rebuild(ctx); err != nil {
		return fmt.Errorf("rebuild the scheduler queue: %w", err)
	}
	if _, err := engine.Rebuild(ctx); err != nil {
		return fmt.Errorf("rebuild the group tasks: %w", err)
	}
	if err := runner.Schedule(ctx); err != nil {
		return fmt.Errorf("schedule the configured queries: %w", err)
	}
	// Pending settle rows the last run left: re-queue the groups each awaits, or
	// end it at once when its deadline passed. After the queue rebuilds (the
	// re-queued tasks must merge with the stored ones) and before the scheduler
	// starts (nothing can complete a row concurrently).
	queued, completed, err := settle.Recover(ctx)
	if err != nil {
		return fmt.Errorf("recover the pending change rows: %w", err)
	}
	if queued+completed > 0 {
		d.log.Log("pending_changes_recovered", "queued", queued, "completed", completed)
	}
	d.background(bgCtx, "scheduler", func(ctx context.Context) { sched.Run(ctx) })
	d.background(bgCtx, "settle", func(ctx context.Context) { settle.Run(ctx) })
	d.background(bgCtx, "sweep", func(ctx context.Context) { d.sweepLoop(ctx, svc, runner, st, tel, chgFeed) })

	if ctx.Err() != nil {
		return errCancelled
	}
	d.rt.SetMigrating(false, "")
	d.log.DaemonStarted(cfg.StateDir, cfg.SocketPath, cfg.Hash)
	if d.o.OnReady != nil {
		d.o.OnReady(d.rt)
	}
	return nil
}

// viewerStartBudget bounds the viewer call made during startup: a gh that hangs
// must not hold the gate closed for long.
const viewerStartBudget = 20 * time.Second

// defaultSweepInterval is how often expiry runs.
const defaultSweepInterval = 10 * time.Minute

// cutQueryKey splits a stored query key "name" or "name?args" into its parts.
func cutQueryKey(key string) (name, args string, adhoc bool) {
	for i := 0; i < len(key); i++ {
		if key[i] == '?' {
			return key[:i], key[i+1:], true
		}
	}
	return key, "", false
}

// openStore opens the store with the gate showing the migration's progress, and
// logs what Open did. A newer schema is a refusal.
// importLegacySidecar brings the old backend's posted-review files into the
// store, once (guarded by a store_meta marker). It reads the legacy home from the
// daemon's own environment. A failure is logged loudly and does not stop the
// daemon; no marker is written, so the next start retries.
func (d *daemon) importLegacySidecar(ctx context.Context, st *store.Store) {
	home := legacyimport.HomeFromEnv(os.Getenv)
	res, err := legacyimport.Import(ctx, st, home)
	if err != nil {
		d.log.Log("sidecar_import_failed", "error", err.Error(), "legacy_home", home,
			"note", "the legacy posted-review records were NOT imported; the next start retries")
		fmt.Fprintf(os.Stderr, "pg-connector-github: ERROR: legacy posted-review import failed (the daemon continues, the next start retries): %v\n", err)
		return
	}
	if !res.AlreadyDone {
		d.log.Log("sidecar_imported", "legacy_home", home, "imported", res.Imported, "existing", res.Existing, "skipped", res.Skipped)
	}
}

func (d *daemon) openStore(ctx context.Context) error {
	path := filepath.Join(d.cfg.StateDir, config.StoreFileName)
	prog := store.NewProgress()
	opts := store.Options{Expiry: d.cfg.Expiry.Std(), Progress: prog}
	if delay := d.o.Hooks.MigrationDelay; delay > 0 {
		ladder := store.BuiltinMigrations()
		first := ladder[0].Apply
		ladder[0].Apply = func(tx *sql.Tx, report func(string)) error {
			time.Sleep(delay)
			return first(tx, report)
		}
		opts.Migrations = ladder
	}

	stop := make(chan struct{})
	watching := make(chan struct{})
	go func() {
		defer close(watching)
		t := time.NewTicker(25 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				if s := prog.Snapshot(); s.Migrating {
					d.rt.SetMigrating(true, s.Text)
				}
			}
		}
	}()

	began := time.Now()
	st, res, err := store.OpenCtx(ctx, path, opts)
	close(stop)
	<-watching
	d.log.StoreOpened(path, res, err, time.Since(began))
	if err != nil {
		return fmt.Errorf("open the store: %w", err)
	}
	d.mu.Lock()
	d.st = st
	d.opened = res
	d.mu.Unlock()
	return nil
}

// store is the open store (nil before startup opened it).
func (d *daemon) store() *store.Store {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.st
}

// background runs fn until the daemon drains.
func (d *daemon) background(ctx context.Context, name string, fn func(ctx context.Context)) {
	d.mu.Lock()
	if d.draining { // the drain already began; nothing new starts
		d.mu.Unlock()
		return
	}
	d.bg.Add(1)
	d.mu.Unlock()
	go func() {
		defer d.bg.Done()
		defer func() {
			if r := recover(); r != nil {
				d.log.Log("background_panicked", "loop", name, "panic", fmt.Sprint(r))
			}
		}()
		fn(ctx)
	}()
}

// viewerLoop re-resolves the viewer every interval (sooner after a failure).
func (d *daemon) viewerLoop(ctx context.Context, t *identity.Tracker) {
	interval := d.o.Hooks.ViewerInterval
	if interval <= 0 {
		interval = identity.DefaultInterval
	}
	retry := d.o.Hooks.ViewerInterval
	if retry <= 0 {
		retry = identity.DefaultRetryInterval
	}
	wait := interval
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = interval
		if err := t.Refresh(ctx); err != nil {
			wait = retry
			d.log.Log("viewer_refresh_failed", "error", err.Error())
		}
	}
}

// sweepLoop applies expiry and retention on a timer: the summary service's
// sweep, the job table's horizon prune, the configured queries' expiry and the
// change feed's retention (the change log and the stale consumer keys), and
// reports what the first two evicted to the store.evictions metric (tel may be
// nil).
func (d *daemon) sweepLoop(ctx context.Context, svc *summary.Service, runner *query.Runner, st *store.Store, tel *telemetry.Telemetry, cf *chgfeed.Feed) {
	interval := d.o.Hooks.SweepInterval
	if interval <= 0 {
		interval = defaultSweepInterval
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
		evicted := 0
		if n, err := svc.Sweep(ctx); err != nil {
			d.log.Log("expiry_sweep_failed", "error", err.Error())
		} else {
			evicted += n
		}
		if n, err := runs.PruneJobs(ctx, st, time.Now(), d.cfg.Expiry.Std()); err != nil {
			d.log.Log("job_prune_failed", "error", err.Error())
		} else {
			evicted += int(n)
		}
		if tel != nil {
			tel.RecordEvictions(ctx, evicted)
		}
		if _, err := runner.Expire(ctx, d.cfg.Expiry.Std()); err != nil {
			d.log.Log("query_expiry_failed", "error", err.Error())
		}
		if _, _, err := cf.Prune(ctx); err != nil {
			d.log.Log("change_retention_failed", "error", err.Error())
		}
	}
}

// chain returns the function that calls each given summary hook in order. It
// mutates nothing and holds no state. Only the after-commit handlers ride it
// (today the revalidation handler): the change engine detects inside the store
// transaction instead, through the persister's Hook.
func chain(fns ...func(*summary.Summary, summary.Stored)) func(*summary.Summary, summary.Stored) {
	return func(prev *summary.Summary, next summary.Stored) {
		for _, fn := range fns {
			fn(prev, next)
		}
	}
}

// drainWrites waits for the in-flight writes of the group engine to finish
// (within the drain deadline), before the background stops and before the WAL
// checkpoint and the lock release.
func (d *daemon) drainWrites(ctx context.Context) error {
	if e := d.engine.Load(); e != nil {
		return e.DrainWrites(ctx)
	}
	return nil
}

// stopBackground ends the scheduler and the loops, after the in-flight requests
// finished (the drain runs hooks only then).
func (d *daemon) stopBackground(context.Context) error {
	d.mu.Lock()
	cancel := d.bgCancel
	d.draining = true
	d.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	d.bg.Wait()
	return nil
}

// flushChanges appends every pending settle row, so a SIGTERM loses no detected
// change. It runs after stopBackground: the scheduler has stopped and waited for
// its running batches (Scheduler.Run calls Wait when its context ends, and the
// loops are in the same wait group), so no refresh is in flight and no detection
// can appear after it. A daemon whose startup never built the lifecycle has
// nothing to flush.
func (d *daemon) flushChanges(ctx context.Context) error {
	l := d.settle.Load()
	if l == nil {
		return nil
	}
	n, err := l.FlushAll(ctx)
	if n > 0 {
		d.log.Log("pending_changes_flushed", "rows", n)
	}
	return err
}

// consumerPositions is the telemetry's source of consumer positions: the feed's,
// or none until the feed exists.
func (d *daemon) consumerPositions(ctx context.Context) ([]chgfeed.Position, error) {
	f := d.chgFeed.Load()
	if f == nil {
		return nil, nil
	}
	return f.Positions(ctx)
}

// stopTelemetry flushes the exporters.
func (d *daemon) stopTelemetry(ctx context.Context) error {
	d.mu.Lock()
	shutdown := d.telShutdown
	d.mu.Unlock()
	if shutdown == nil {
		return nil
	}
	return shutdown(ctx)
}

// closeStore is the last hook: the WAL checkpoint, then the close.
func (d *daemon) closeStore(ctx context.Context) error {
	st := d.store()
	if st == nil {
		return nil
	}
	cerr := st.Checkpoint(ctx)
	if err := st.Close(); err != nil && cerr == nil {
		cerr = err
	}
	return cerr
}

// trackedCounts is the telemetry's source of the tracked-entity class counts:
// the summary service's, late-bound because the telemetry is built before the
// service. Until the service exists it reports an error, so the gauge reports
// nothing rather than a zero.
func (d *daemon) trackedCounts(ctx context.Context) (telemetry.TrackedCounts, error) {
	svc := d.summaries.Load()
	if svc == nil {
		return telemetry.TrackedCounts{}, errors.New("summary service not built yet")
	}
	c, err := svc.Classes(ctx)
	if err != nil {
		return telemetry.TrackedCounts{}, err
	}
	return telemetry.TrackedCounts{Members: c.Members, OtherOpen: c.OtherOpen, ClosedGrace: c.ClosedGrace}, nil
}
