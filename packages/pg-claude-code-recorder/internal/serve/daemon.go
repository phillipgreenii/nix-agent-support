// Package serve composes the recorder: the store, the copier, the watcher with
// its checkpoint, the socket listener and the metrics exporter, and implements
// the status and coverage operations over them.
package serve

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	xlifecycle "github.com/phillipgreenii/x/lifecycle"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/clock"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/copier"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/exporter"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/faults"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/feed"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/lifecycle"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/obs"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/parser"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/proc"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/query"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/scope"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/server"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/sources"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/watcher"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/wire"
)

// Options configures a Daemon.
type Options struct {
	Config  config.Config
	Logger  *slog.Logger // nil discards
	Clock   clock.Clock  // nil is the real clock
	Version string
	// NoEvents leaves the watcher sweep-only (tests drive it with Wake/Rescan).
	NoEvents bool
	// Metrics, when non-empty, overrides Config.MetricsAddr.
	MetricsAddr string
	// Rebuild forces index.db to be rebuilt from the journal (serve --rebuild,
	// the rebuild command); it is also the way past a newer schema_version.
	Rebuild bool
	// BulkRebuild (with Rebuild) runs the offline rebuild command in bulk mode
	// (store.Options.BulkRebuild): the caller MUST call Store().FinishRebuild
	// after a successful ParseAll. serve --rebuild does not use it.
	BulkRebuild bool
	// Procs is the process table (the ProcessTable seam; the real one when nil).
	Procs proc.System
	// StoreDriver is the database/sql driver name of the store (tests register a
	// counting wrapper); empty means the SQLite driver.
	StoreDriver string
	// SrcFS is the copier's source-side file system seam (tests count opens);
	// the real file system when nil.
	SrcFS copier.SrcFS
	// Clone is the copier's clone seam (tests fake clone mode on a volume
	// without reflinks); the system clone when nil.
	Clone copier.ClonePolicy
	// Group, when set, is the process's lifecycle run group (signals plus the
	// shutdown deadline watchdog, armed before Open): every goLoop is also
	// registered with it so an overrun names the loops still running, and each
	// shutdown step is reported to it as the phase.
	Group *xlifecycle.Group
}

// Daemon is the composed recorder.
type Daemon struct {
	opt   Options
	cfg   config.Config
	obs   *obs.Obs
	st    *store.Store
	cp    *copier.Copier
	scope *scope.Scope
	// walkedIdent is the last sweep's walked files (set and read inside one sweep
	// pass, under the watcher's lock).
	walkedIdent []watcher.FileInfo
	w           *watcher.Watcher
	ckpt        *fileCheckpoint
	prs         *parser.Parser
	// lag is the maintained parse-lag state, fed by the store's OnOffsets hook and
	// seeded once at start; the gauge and status refreshes read it.
	lag *parser.Lag
	// unknown is the maintained unknown-kinds set (sources with files but no
	// parser), fed by the store's OnFileState hook and seeded once at start.
	unknown *parser.Unknown
	qe      *query.Engine
	fe      *feed.Engine
	srv     *server.Server
	exp     *exporter.Server
	// scrape is the refresh the exporter runs on each scrape; Start swaps the
	// start-only one for scrapeRefresh.
	scrape *atomic.Pointer[func()]
	eng    *lifecycle.Engine
	tr     *lifecycle.Tracker
	// loop, dirty, ops and doc are the role views of the settle stage; New wires
	// them all to the one Settler.
	loop  LoopDriver
	dirty DirtySink
	ops   OpsPort
	doc   DoctorPort
	clock clock.Clock

	// loops tracks the passes now running (loop_in_flight_seconds). tickerFn and
	// timerFn, when set (tests), replace the real tickers and timers behind
	// ticker and timer.
	loops    loopTracker
	tickerFn func(loop string, every time.Duration) (<-chan time.Time, func())
	timerFn  func(loop string, wait time.Duration) (<-chan time.Time, func())
	// loopDone, when set (tests), is called after each pass of a loop has been
	// recorded.
	loopDone func(loop string)

	startedAt time.Time
	su        *startupTimer
	// tickPhases returns the phase breakdown of the settle tick that just ran.
	tickPhases func() settle.TickPhases
	// lastTick is the last completed settle tick (nil before the first), for status.
	lastTickMu sync.Mutex
	lastTick   *lastTickInfo
	// tickStartNS is when the running settle tick began (clock UnixNano), 0 when
	// none runs; the in-flight gauge and the stuck-tick log read it.
	tickStartNS atomic.Int64

	// seen is the last observation of each path (sweep_files_total).
	seen sweepSeen
	// liveSizes replaces the store read in countSweepFiles when set (tests).
	liveSizes func() (map[store.FileIdentity]int64, error)
	// seenDB persists the caught-up observations (the seen table).
	seenDB *seenStore
	// forcePending asks the next sweep to empty the skip caches first; the
	// forced-sweep state below is guarded by forceMu.
	forcePending atomic.Bool
	// verifyFirst marks the first sweep after a start with an empty seen table
	// as a full verification (it ingests everything).
	verifyFirst atomic.Bool
	// The running sweep's figures (sweep_done): walked and missing are set by
	// onSweep, skipped and ingested count the sweep's events.
	sweepActive, sweepVerify                               atomic.Bool
	sweepWalked, sweepSkipped, sweepIngested, sweepMissing atomic.Int64
	forceMu                                                sync.Mutex
	forceRunning                                           bool
	forceDone                                              int64
	forceErr                                               string
	// sweepPace caps the files the sweep and the catch-up ingest per second.
	sweepPace *pacer

	// firstParse is closed once the start-up parse finished; the event settle
	// loop makes its first pass after it.
	firstParse     chan struct{}
	firstParseOnce sync.Once

	backfillDone atomic.Bool
	filesTotal   atomic.Int64
	filesCopied  atomic.Int64
	backfillAt   atomic.Int64 // unix ns the first sweep began

	// lastCkptWarn is touched only by the WAL checkpoint loop.
	lastCkptWarn time.Time
	// lastTruncate is when the last TRUNCATE attempt ran (loop-only).
	lastTruncate time.Time
	// checkpoint and truncate are test seams over the store's passive and
	// TRUNCATE checkpoints; nil selects the store's.
	checkpoint func() (int, int, error)
	truncate   func(time.Duration) (bool, error)
	usedMu     sync.Mutex
	usedBytes  int64
	usedAt     time.Time // when usedBytes was last computed
	// ctx is the daemon root context, made in Open; Close cancels it. stop is a
	// read-only alias of ctx.Done() (nil, which never fires, on a literal built
	// without Open). gor tracks every goLoop goroutine.
	ctx    context.Context
	cancel context.CancelCauseFunc
	// cancelWatch ends the context StartCtx gave the watcher (derived from the
	// caller's context, so the daemon root is not read inside a function that has
	// one); the shutdown cancels it with the root.
	cancelWatch atomic.Pointer[context.CancelCauseFunc]
	stop        <-chan struct{}
	gor         goroutines
	// closeOnce makes Close idempotent; closeErr is its result.
	closeOnce sync.Once
	closeErr  error
	// phase is the shutdown step in progress (a string), read lock-free by the
	// run group's phase provider.
	phase atomic.Value

	// statusMu guards statusSnap, the cached figures opStatus serves.
	statusMu   sync.Mutex
	statusSnap *statusSnap
	// crashed and suspected are the 7-day counts of status (nil until the first
	// count); see refreshCrashCounts.
	crashed, suspected *int
	statusLoopOn       atomic.Bool
	statusReady        chan struct{} // closed once the loop has stored its first snapshot
	statusFirst        sync.Once
	// statusRefreshMu guards the refresh bookkeeping below.
	statusRefreshMu sync.Mutex

	// statFunc is the Lstat of the status and coverage passes (os.Lstat; tests
	// inject a counting one).
	statFunc func(string) (os.FileInfo, error)
	// touched is when each file's offsets last changed (fed by the store's
	// OnOffsets hook); the status loop Lstats the ones inside status.fresh.
	touchedMu sync.Mutex
	touched   map[int64]int64
	// covTouched is every file whose offsets changed since the incremental
	// coverage pass last took it (guarded by touchedMu).
	covTouched map[int64]struct{}
	// covDirty and covFull are the file ids the file tracker reported, and
	// whether a whole reread happened, since the incremental coverage pass last
	// took them (guarded by rowsMu).
	covDirty map[int64]struct{}
	covFull  bool
	// covMu guards covc, the incremental coverage state (see covcache.go).
	covMu sync.Mutex
	covc  covCache
	// rows is the status loop's cached copy of the file rows and current paths,
	// kept current from the store file tracker (see statusRows).
	rowsMu    sync.Mutex
	rowsOK    bool
	rowsFiles fileView
	rowsPaths map[int64][]string
	// rowsTrk tells statusRows which file rows changed (nil until first use);
	// rowsBuilt is when the file rows were last read whole; afterTake is a test
	// hook run between the tracker Take and the read transaction.
	rowsTrk   *store.FileTracker
	rowsBuilt time.Time
	afterTake func()
	// pathsOK, pathsSeq and pathsEpoch say the cached rowsPaths are still the
	// current paths: valid for the store's path counter and rollback epoch.
	pathsOK    bool
	pathsSeq   uint64
	pathsEpoch uint64
	// stages is the cached conv_stage table, valid for the store's stage
	// counter stagesSeq and rollback epoch stagesEpoch (guarded by stagesMu).
	stagesMu    sync.Mutex
	stagesOK    bool
	stagesSeq   uint64
	stagesEpoch uint64
	stages      []store.StageRow
	// statExceptions is how many files the last status pass Lstat'ed;
	// lastFullStatNS is when the last coverage run or watcher sweep finished.
	statExceptions atomic.Int64
	lastFullStatNS atomic.Int64
}

// Open builds the daemon: it opens the store, probes the copy method, recovers
// the copies and builds the watcher. Nothing listens until Start.
func Open(opt Options) (*Daemon, error) {
	cfg := opt.Config
	// FSEvents and inotify report real paths, so a Claude directory reached
	// through a symlink (or /tmp on darwin) would never match the scope.
	cfg.ClaudeDir = realPath(cfg.ClaudeDir)
	if cfg.ControlStateDir != "" {
		cfg.ControlStateDir = realPath(cfg.ControlStateDir)
	}
	if opt.Clock == nil {
		opt.Clock = clock.Real{}
	}
	o := obs.New(opt.Logger)
	o.DisableCapture()
	su := newStartupTimer(o, opt.Clock)
	// The metrics listener opens before the long start phases (the journal read,
	// the database open and replay, the recoveries), which took 9 to 17 minutes on
	// a store of the live size: a scrape then answers up while the start runs, and
	// startup_elapsed_seconds tells a slow start from a hung one.
	scrape := new(atomic.Pointer[func()])
	first := su.refresh
	scrape.Store(&first)
	exp := startEarlyExporter(opt, cfg, o, su, scrape)
	d, err := openRest(opt, cfg, o, su, exp, scrape)
	if err != nil && exp != nil {
		exp.Close(context.Background())
	}
	return d, err
}

// startEarlyExporter binds the metrics listener at the start of Open. A failure
// is logged and leaves the bind to Start, as before.
func startEarlyExporter(opt Options, cfg config.Config, o *obs.Obs, su *startupTimer, scrape *atomic.Pointer[func()]) *exporter.Server {
	addr := opt.MetricsAddr
	if addr == "" {
		addr = cfg.MetricsAddr
	}
	if addr == "" {
		return nil
	}
	endPhase := su.begin("metrics_listen", false)
	defer endPhase()
	exp, err := exporter.Start(context.Background(), addr, o.Reg, func() {
		if f := scrape.Load(); f != nil {
			(*f)()
		}
	})
	if err != nil {
		o.Log.Warn("metrics_exporter_failed", "err", err.Error())
		return nil
	}
	o.Event("metrics_listening", "addr", exp.Addr())
	return exp
}

// openRest is Open after the early listener: it opens the store, probes the copy
// method, recovers the copies and builds the watcher.
func openRest(opt Options, cfg config.Config, o *obs.Obs, su *startupTimer, exp *exporter.Server, scrape *atomic.Pointer[func()]) (*Daemon, error) {
	endPhase := su.begin("state_dir", false)
	if err := os.MkdirAll(cfg.StateDir, 0o700); err != nil {
		return nil, fmt.Errorf("state directory: %w", err)
	}
	endPhase()
	if cfg.MemoryLimitMiB > 0 {
		debug.SetMemoryLimit(int64(cfg.MemoryLimitMiB) << 20)
	}
	st, err := store.Open(cfg.StateDir, store.Options{V3Layout: true, Phase: su.storeHook, Obs: o, Rebuild: opt.Rebuild, BulkRebuild: opt.BulkRebuild, DriverName: opt.StoreDriver, ReadTimeout: cfg.QueryTimeout, ReadCacheKiB: cfg.ReadCacheMiB << 10, ReadMmapBytes: readMmapBytes(cfg.ReadMmapMiB), ReadMaxOpenConns: readMaxOpenConns(cfg.MaxConnections)})
	if err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}
	d := &Daemon{opt: opt, cfg: cfg, obs: o, st: st, clock: opt.Clock, startedAt: opt.Clock.Now(), su: su, exp: exp, scrape: scrape, sweepPace: newPacer(opt.Clock, cfg.MaxFilesPerSecond), firstParse: make(chan struct{}), statusReady: make(chan struct{}), statFunc: os.Lstat}
	d.ctx, d.cancel = context.WithCancelCause(context.Background())
	d.stop = d.ctx.Done()
	d.seenDB = newSeenStore(st, opt.Clock, func(err error) { o.Log.Warn("seen_write_failed", "err", err.Error()) })
	d.loadSeen()
	d.scope = scope.New(cfg.ClaudeDir, cfg.EndsDir())
	d.cp, err = copier.New(copier.Config{Store: st, Scope: d.scope, Clock: opt.Clock, Obs: o, SrcFS: opt.SrcFS, Clone: opt.Clone})
	if err != nil {
		_ = st.Close()
		return nil, err
	}
	endPhase = su.begin("copier_recover", true)
	err = d.cp.Recover()
	endPhase()
	if err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("recover copies: %w", err)
	}
	srcs := sources.All()
	d.prs = parser.New(parser.Config{Store: st, Sources: srcs, ClaudeDir: cfg.ClaudeDir, EndsDir: cfg.EndsDir(), Obs: o, Clock: opt.Clock, MaxLineBytes: cfg.ParseMaxLineBytes, FeedRetention: cfg.FeedRetention})
	if d.lag, err = d.prs.StartLag(); err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("seed parse-lag state: %w", err)
	}
	if d.unknown, err = d.prs.StartUnknown(); err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("seed unknown-kinds set: %w", err)
	}
	st.OnOffsets(d.noteTouched)
	d.qe = &query.Engine{DB: st.Read(), Catalog: sources.Catalog(srcs), ClaudeDir: cfg.ClaudeDir, Res: d.prs, SessionRef: st.SessionRefReady, Storage: sources.Storage(srcs), TypedStorage: st.HasExt, Behind: func() bool { return !d.backfillDone.Load() }}
	d.fe = &feed.Engine{
		Q: d.qe, Store: st, Clock: opt.Clock, Obs: o, Retention: cfg.FeedRetention, WaitMax: cfg.WaitMax,
		MaxWaiters: cfg.WaitMaxWaiter, Behind: d.qe.Behind,
	}
	d.qe.FilterFields = d.noteFilterFields
	st.OnWrite(d.fe.Notify)
	if opt.Procs == nil {
		opt.Procs = proc.NewReal()
	}
	d.opt.Procs = opt.Procs
	d.eng = &lifecycle.Engine{St: st, ControlDir: cfg.ControlStateDir, Now: opt.Clock.Now, Ctx: d.ctx}
	d.tr = lifecycle.NewTracker(lifecycle.TrackerConfig{
		Store: st, Sys: opt.Procs, Obs: o, Clock: opt.Clock, Ctx: d.ctx, Engine: d.eng, Sync: func() { _ = d.prs.Drain() },
		ClaudeDir: cfg.ClaudeDir, ControlDir: cfg.ControlStateDir, GraceEnable: cfg.GraceEnable, GraceWindow: cfg.GraceWindow, EndsSweepEvery: cfg.EndsSweepEvery, FifoSweepEvery: cfg.FifoSweepEvery,
		OnChange: func() { d.dirty.LiveChanged() },
	})
	sett := settle.New(settle.Config{
		Store: st, Copier: d.cp, Parser: d.prs, Live: d.eng.LiveSessions, Clock: opt.Clock, Obs: o,
		ClaudeDir: cfg.ClaudeDir, After: cfg.SettleAfter, Recheck: cfg.HeldRecheck,
		MinFreeBytes: cfg.MinFreeBytes, MaxLineBytes: cfg.ParseMaxLineBytes, Free: settle.FreeFunc(FreeBytes),
		RemoveEnable: cfg.RemoveEnable, RemoveAfter: cfg.RemoveAfter, MaxPerRun: cfg.RemoveMaxPerRun, MaxPerHour: cfg.RemoveMaxPerHour,
		DueShare: cfg.RemoveDueShare, DueEvery: cfg.RemoveDueEvery, Mode: cfg.SettleMode, Reconcile: cfg.SettleReconcile, MinWake: cfg.SettleMinWake,
		DoctorInterval: cfg.DoctorInterval, DoctorBytesPerSlice: cfg.DoctorBytesPerSlice, DoctorSliceEvery: cfg.DoctorSliceEvery, DoctorWeekday: cfg.DoctorWeekday,
		Ctx: d.ctx, Timer: func(step func() error) error { return d.runLoop(obs.LoopRemovalPass, step) },
	})
	d.loop, d.dirty, d.ops, d.doc = sett, sett, sett, sett
	d.tickPhases = d.doc.LastPhases
	endPhase = su.begin("doctor_gauges", false)
	d.loadDoctorGauges()
	endPhase()
	endPhase = su.begin("settle_recover", true)
	err = sett.Recover()
	endPhase()
	if err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("recover settle: %w", err)
	}
	if err := d.checkDoctorProjection(); err != nil {
		_ = st.Close()
		return nil, err
	}
	d.ckpt = newFileCheckpoint(cfg.StateDir)
	endPhase = su.begin("watcher_new", false)
	d.w, err = watcher.New(watcher.Config{
		Roots:         cfg.Roots(),
		Filter:        d.filter,
		DirFilter:     d.scope.DescendDir,
		SweepDirs:     d.scope.SweepDirs(),
		SweepFiles:    d.scope.SweepFiles(),
		Sink:          d.sink,
		HintSink:      d.hintSink,
		OnSweep:       d.onSweep,
		OnSweepWalked: d.onSweepWalked,
		SweepTimer:    d.timeSweep,
		Checkpoint:    d.ckpt,
		SweepInterval: cfg.SweepInterval,
		Now:           opt.Clock.Now,
		Logger:        o.Log,
		DisableEvents: opt.NoEvents,
	})
	endPhase()
	if err != nil {
		_ = st.Close()
		return nil, err
	}
	return d, nil
}

// Obs returns the daemon's registry and logger.
func (d *Daemon) Obs() *obs.Obs { return d.obs }

// Tracker returns the Process tracker (tests drive its periodic work).
func (d *Daemon) Tracker() *lifecycle.Tracker { return d.tr }

// Parser returns the parse stage (tests drain it).
func (d *Daemon) Parser() *parser.Parser { return d.prs }

// Store returns the open store (tests and later phases).
func (d *Daemon) Store() *store.Store { return d.st }

// Watcher returns the watcher (the Wake/Rescan seams).
func (d *Daemon) Watcher() *watcher.Watcher { return d.w }

// MetricsAddr returns the exporter's bound address, "" when it is off.
func (d *Daemon) MetricsAddr() string {
	if d.exp == nil {
		return ""
	}
	return d.exp.Addr()
}

// filter is the watcher's injected path filter: the scope matcher plus the
// configured block-list additions (base-name globs).
func (d *Daemon) filter(p string) bool {
	if !d.scope.Match(p).Ingest {
		return false
	}
	base := filepath.Base(p)
	for _, pat := range d.cfg.BlockList {
		if ok, _ := path.Match(pat, base); ok {
			return false
		}
	}
	return true
}

// ingest copies one path. It is the per-event path (copier_ingest), so it takes
// the light route: one histogram observation, no run count, last-timestamp or
// in-flight write.
func (d *Daemon) ingest(p string) copier.Result {
	res, _ := d.ingestErr(p)
	return res
}

// ingestErr is ingest that also reports the copier's error.
func (d *Daemon) ingestErr(p string) (copier.Result, error) {
	start := d.clock.Now()
	res, err := d.cp.Ingest(p)
	out := d.afterIngest(d.rootCtx(), p, res, err)
	end := d.clock.Now()
	d.obs.Reg.ObserveL(obs.MLoopDuration, ingestLabels, end.Sub(start).Seconds())
	d.loops.noteIngest(end.Sub(start), end, err != nil)
	return out, err
}

// afterIngest logs a failed ingest and tells the parser and the lifecycle
// tracker about a copied path.
func (d *Daemon) afterIngest(ctx context.Context, p string, res copier.Result, err error) copier.Result {
	result := obs.ResultError
	if err != nil {
		d.obs.Log.Warn("ingest_failed", "path", p, "err", err.Error())
		d.noteNoSpace(obs.OpCopy, err)
	} else {
		result = obs.IngestResultLabel(res.Action)
	}
	d.obs.Reg.Add(obs.MIngestResults, map[string]string{"result": result}, 1)
	if res.File != 0 {
		d.prs.Notify(res.File)
		d.dirty.Dirty(res.File, d.cp.RecordedOffset(res.File))
	}
	switch src, _ := d.scope.Classify(p); src {
	case scope.SrcRegistry:
		d.tr.ObserveCtx(ctx, p)
	case scope.SrcControlEnd:
		d.tr.ObserveEnd(p)
	}
	return res
}

// hintSink is the sink of a filesystem hint. Its wait for the copier lock ends
// with ctx (the watcher's, which ends at shutdown), so a hint queued behind a
// settle removal does not pin the watcher loop past the shutdown deadline. An
// ingest abandoned that way is dropped unlogged: the watcher does not
// checkpoint it and the next start's replay or sweep covers it.
func (d *Daemon) hintSink(ctx context.Context, e watcher.Event) {
	d.noteSeen(e) //nolint:contextcheck // the seen-file bookkeeping takes no context and must finish a started write
	start := d.clock.Now()
	res, err := d.cp.IngestContext(ctx, e.Path)
	if err != nil && ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return
	}
	out := d.afterIngest(d.rootCtx(), e.Path, res, err) //nolint:contextcheck // same root context the non-hint ingest path uses
	end := d.clock.Now()
	d.obs.Reg.ObserveL(obs.MLoopDuration, ingestLabels, end.Sub(start).Seconds())
	d.loops.noteIngest(end.Sub(start), end, err != nil)
	d.noteCaughtUp(e, out, err) //nolint:contextcheck // same context-free bookkeeping as the sink
}

func (d *Daemon) sink(e watcher.Event) {
	d.noteSeen(e)
	if e.Sweep {
		if d.skipUnchanged(e) {
			return
		}
		if !d.sweepPace.wait(d.rootCtx()) { // the sweep's ingests only; a live file's hint is never paced
			return
		}
	}
	if e.Sweep {
		d.sweepIngested.Add(1)
		d.obs.Reg.Add(obs.MSweepFiles, map[string]string{"outcome": obs.SweepIngested}, 1)
	}
	res, err := d.ingestErr(e.Path)
	d.noteCaughtUp(e, res, err)
}

// onSweep runs (serialized with other sweeps, but without the watcher's event
// lock) before the sweep's events. It records
// deletions (a missing path with no file of the same identity elsewhere), and
// on the first sweep copies newest first with a throttle, so the most recent
// Conversations are safe first and the laptop stays usable.
// onSweepWalked records the identity of every file the sweep walked, before
// the scope filter. A file renamed to a name the allowlist rejects but that
// stays in a walked directory (projects/p/X.jsonl to projects/p/.orphaned-X.jsonl)
// is the same file: its old path is closed, not tombstoned as deleted.
func (d *Daemon) onSweepWalked(files []watcher.FileInfo) { d.walkedIdent = files }

// walkIdentities turns the watcher's view of a sweep into the copier's: the set
// of identities seen and each path's identity. A zero Birth (no birth time
// reported) maps to 0, as the copier stores it.
func walkIdentities(files []watcher.FileInfo) (map[copier.Identity]bool, map[string]copier.Identity) {
	found := make(map[copier.Identity]bool, len(files))
	walked := make(map[string]copier.Identity, len(files))
	for _, f := range files {
		var birth int64
		if !f.Birth.IsZero() {
			birth = f.Birth.UnixNano()
		}
		id := copier.Identity{Dev: f.Dev, Ino: f.Ino, Birth: birth}
		found[id] = true
		walked[f.Path] = id
	}
	return found, walked
}

func (d *Daemon) onSweep(files []watcher.FileInfo) {
	d.lastFullStatNS.Store(d.clock.Now().UnixNano())
	found, walked := walkIdentities(append(append([]watcher.FileInfo(nil), d.walkedIdent...), files...))
	verify := d.verifyFirst.Swap(false)
	if d.forcePending.CompareAndSwap(true, false) {
		d.clearSkipCache()
		verify = true
	}
	d.beginSweepStats(len(files), verify)
	d.countSweepFiles(files)
	d.seenDB.prune(files)
	d.setSeenGauge()
	if !d.backfillDone.Load() {
		d.backfill(d.rootCtx(), files)
	}
	if d.rootCtx().Err() != nil {
		return // closing: the next sweep does the rest
	}
	st, err := d.cp.SweepMissingWalk(found, walked)
	if err != nil {
		d.obs.Log.Warn("sweep_missing_failed", "err", err.Error())
	}
	d.sweepMissing.Store(int64(st.Tombstoned))
	d.obs.Reg.Add(obs.MSweepLstatFallbacks, nil, float64(st.LstatFallbacks))
	d.notifyDeletedSnapshots()
}

// notifyDeletedSnapshots asks the parser to look at snapshot files that a sweep
// found deleted, so their deletion records are written.
func (d *Daemon) notifyDeletedSnapshots() {
	files, err := d.st.DeletedSnapshotFiles()
	if err != nil {
		return
	}
	for _, f := range files {
		if d.prs.HasSource(f.Source) {
			d.prs.Notify(f.ID)
		}
	}
}

// backfillBatch is the number of files the first backfill copies per group
// commit. The per-file work (clone, fsync, rename) is unchanged; only the
// journal commit and directory sync are shared.
const backfillBatch = 64

func (d *Daemon) backfill(ctx context.Context, files []watcher.FileInfo) {
	d.backfillAt.Store(d.clock.Now().UnixNano())
	d.filesTotal.Store(int64(len(files)))
	d.obs.Reg.Set(obs.MBackfillFiles, nil, float64(len(files)))
	sorted := append([]watcher.FileInfo(nil), files...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].ModTime.After(sorted[j].ModTime) })
	d.obs.Event("backfill_start", "files", fmt.Sprint(len(files)))
	skipped := false
	// Files are copied in batches that share one journal commit and one directory
	// sync (copier.IngestBatch); the newest-first order and the low-space check
	// are unchanged. A batch is durable as a unit: a crash inside one leaves the
	// files of that batch uncommitted and the next backfill copies them again.
	batch := backfillBatch
	if r := d.cfg.MaxFilesPerSecond; r > 0 {
		// A paced catch-up uses batches of a tenth of a second's files, so the
		// burst after a wait stays small against the cap.
		batch = min(backfillBatch, max(1, r/10))
	}
	for start := 0; start < len(sorted); start += batch {
		if ctx.Err() != nil {
			return
		}
		var paths []string
		for _, f := range sorted[start:min(start+batch, len(sorted))] {
			if _, ok := d.caughtMatches(f.Path, f); ok {
				continue // persisted as caught up and unchanged since: nothing to copy
			}
			if d.doc.LowSpace() {
				// Low-space mode stops backfilling Conversations not yet copied.
				if fl, _ := d.st.FilesByCurrentPath(f.Path); len(fl) == 0 {
					skipped = true
					continue
				}
			}
			paths = append(paths, f.Path)
		}
		for range paths {
			if !d.sweepPace.wait(ctx) { // catch-up shares the sweep's cap
				return
			}
		}
		if !d.afterBatch(ctx, d.cp.IngestBatch(paths)) { //nolint:contextcheck // the copier copies a batch to completion; ctx already bounded the pacing wait above
			return
		}
	}
	if skipped {
		return
	}
	d.backfillDone.Store(true)
	d.tr.StartupDone()
	d.obs.Reg.Set(obs.MCaughtUp, nil, 1)
	d.obs.Event("backfill_done", "files", fmt.Sprint(len(files)))
}

// afterBatch runs the per-file follow-up of one ingested batch. The batch is
// already durable as a unit, and IngestBatch is not interruptible; this stops
// between its files once ctx is done (the next sweep catches the rest up) and
// reports false when it did. The copy throttle is a cancellable wait.
func (d *Daemon) afterBatch(ctx context.Context, results []copier.BatchResult) bool {
	for _, br := range results {
		if ctx.Err() != nil {
			return false
		}
		res := d.afterIngest(ctx, br.Path, br.Result, br.Err)
		d.filesCopied.Add(1)
		d.obs.Reg.Set(obs.MCopiedFiles, nil, float64(d.filesCopied.Load()))
		if res.Bytes > 0 && d.cfg.CopyThrottle > 0 && !clock.SleepCtx(ctx, d.clock, d.cfg.CopyThrottle) {
			return false
		}
	}
	return true
}

// registerOps registers every operation on d.srv (the audit of which operations
// read through the request context is cancel_ops_test.go).
func (d *Daemon) registerOps() {
	d.srv.Register("status", server.KindQuery, d.opStatus)
	d.srv.Register("coverage", server.KindQuery, d.opCoverage)
	d.srv.Register("query", server.KindQuery, d.opQuery)
	d.srv.Register("files.inventory", server.KindQuery, d.opFilesInventory)
	d.srv.Register("search", server.KindQuery, d.opSearch)
	d.srv.Register("feed", server.KindFeed, d.fe.Feed)
	d.srv.Register("snapshot", server.KindQuery, d.fe.Snapshot)
	d.srv.Register("raw", server.KindQuery, d.fe.Raw)
	d.srv.Register("conversation.show", server.KindQuery, d.opConversationShow)
	d.srv.Register("conversation.list", server.KindQuery, d.opConversationList)
	d.srv.Register("process.show", server.KindQuery, d.opProcessShow)
	d.srv.Register("process.list", server.KindQuery, d.opProcessList)
	d.srv.Register("sessions.facts", server.KindQuery, d.opSessionsFacts)
	d.srv.Register("held", server.KindQuery, d.opHeld)
	d.srv.Register("where", server.KindQuery, d.opWhere)
	d.srv.Register("remove", server.KindQuery, d.opRemove)
	d.srv.Register("extract", server.KindQuery, d.opExtract)
	d.srv.Register("doctor", server.KindQuery, d.opDoctor)
	d.srv.Register("sweep", server.KindQuery, d.opSweep)
}

// Start opens the listener and the exporter and starts the watcher.
func (d *Daemon) Start() error { return d.StartCtx(context.Background()) }

// StartCtx is Start for a caller that has a context. The watcher and the
// failed-start cleanup run under a context derived from ctx that Close also
// cancels, so a stop request and Close both end the watcher.
func (d *Daemon) StartCtx(ctx context.Context) error {
	wctx, cancelWatch := context.WithCancelCause(ctx)
	d.cancelWatch.Store(&cancelWatch)
	d.srv = server.New(d.obs, d.cfg.Clients, d.hello)
	d.srv.SetQueryTimeout(d.cfg.QueryTimeout)
	d.registerOps()
	endPhase := d.su.begin("listener_bind", false)
	if err := d.srv.Listen(ctx, d.cfg.Socket); err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	endPhase()
	addr := d.opt.MetricsAddr
	if addr == "" {
		addr = d.cfg.MetricsAddr
	}
	if d.exp != nil && d.scrape != nil {
		full := func() { d.su.refresh(); d.scrapeRefresh() }
		d.scrape.Store(&full)
	} else if addr != "" {
		endPhase = d.su.begin("metrics_listen", false)
		exp, err := exporter.Start(ctx, addr, d.obs.Reg, d.scrapeRefresh)
		if err != nil {
			d.obs.Log.Warn("metrics_exporter_failed", "err", err.Error())
		} else {
			d.exp = exp
			d.obs.Event("metrics_listening", "addr", exp.Addr())
		}
		endPhase()
	}
	endPhase = d.su.begin("watcher_start", true)
	if err := d.w.StartContext(wctx); err != nil {
		d.srv.Close(wctx)
		cancelWatch(nil)
		return fmt.Errorf("start watcher: %w", err)
	}
	endPhase()
	endPhase = d.su.begin("tracker_startup", true)
	d.tr.Startup()
	endPhase()
	d.startLagRebuild()
	d.goLoop("lag_reconcile", d.lagReconcileLoop)
	d.goLoop("file_facts", d.fileFactsLoop)
	d.goLoop("ask_facts", d.askFactsLoop)
	d.goLoop("blob_prune", d.blobPruneLoop)
	d.statusLoopOn.Store(true)
	d.goLoop("status", d.statusLoop)
	d.goLoop("wal_checkpoint", d.walCheckpointLoop)
	d.goLoop("settle", d.settleLoop)
	d.goLoop("doctor", d.doctorLoop)
	d.goLoop("stats", d.statsLoop)
	d.goLoop("refresh_gauges", d.refreshLoop)
	d.goLoop("parse", d.parseLoop)
	d.goLoop("tracker", d.trackLoop)
	d.obs.Event("serving", "socket", d.cfg.Socket, "claude_dir", d.cfg.ClaudeDir, "state_dir", d.cfg.StateDir,
		"version", d.opt.Version)
	d.su.complete()
	return nil
}

// parseLoop catches up every copy on start (and re-parses what an older parser
// version stored), then parses each file as the copier reports new bytes.
func (d *Daemon) parseLoop() {
	if err := d.prs.ParseAllUntil(d.stop); err != nil && !errors.Is(err, parser.ErrParseStopped) {
		d.obs.Log.Warn("parse_all_failed", "err", err.Error())
		d.noteNoSpace(obs.OpParseIndex, err)
	}
	d.firstParseOnce.Do(func() { close(d.firstParse) })
	for {
		select {
		case <-d.stop:
			return
		case <-d.prs.Wake():
			// Group commit: let the wake-ups of a burst settle, then parse every
			// dirty file in one transaction.
			if !d.prs.Coalesce(d.stop) {
				return
			}
			d.drainParsed()
		}
	}
}

// drainParsed is one parser_drain pass: it parses every dirty file.
func (d *Daemon) drainParsed() {
	if err := d.runLoop(obs.LoopParserDrain, func() error { return d.prs.DrainUntil(d.stop) }); err != nil && !errors.Is(err, parser.ErrParseStopped) {
		d.obs.Log.Warn("parse_failed", "err", err.Error())
		d.noteNoSpace(obs.OpParseIndex, err)
	}
}

// settleLoop runs the settle pass: every settle.tick (default 5 m) in scan mode,
// or the event loop in event mode.
func (d *Daemon) settleLoop() {
	if d.loop.EventMode() {
		d.settleLoopEvent()
		return
	}
	tick, stopTicker := d.ticker(obs.LoopSettleTick, d.settleTickEvery())
	defer stopTicker()
	for {
		select {
		case <-d.stop:
			return
		case <-tick:
			d.runTick(tickKindScan, d.loop.Tick)
		}
	}
}

// settleTickEvery is the scan-mode tick interval: settle.tick, or its default
// when the daemon was built without one.
func (d *Daemon) settleTickEvery() time.Duration {
	if d.cfg.SettleTick > 0 {
		return d.cfg.SettleTick
	}
	return config.DefaultSettleTick
}

// Seam names of the event loop's timers (tests drive each apart).
const (
	settleReconcileSeam = "settle_reconcile"
	settlePollSeam      = "settle_poll"
	settleDueSeam       = "settle_due"
	settleCoalesceSeam  = "settle_coalesce"
)

// settleLoopEvent is the event-driven settle loop. After the first parse it runs
// the reconciliation (Tick), then sleeps until the earliest of: the dirty set
// signalling, the head of the due-time queue, the poll timer (the
// live-process fallback, every settle.min_wake) and the reconcile timer. A wake
// never starts sooner than settle.min_wake after the previous one, so a burst of
// writes coalesces into one pass.
func (d *Daemon) settleLoopEvent() {
	select {
	case <-d.stop:
		return
	case <-d.firstParse:
	}
	minWake := d.loop.MinWake()
	reconcile, stopReconcile := d.ticker(settleReconcileSeam, d.loop.ReconcileEvery())
	defer stopReconcile()
	poll, stopPoll := d.ticker(settlePollSeam, minWake)
	defer stopPoll()
	last := d.clock.Now()
	d.runTick(tickKindReconcile, d.loop.Tick) // the start-up reconciliation
	wake := func() {
		d.runTick(tickKindWake, func() (settle.TickStats, error) { return d.loop.Wake(d.clock.Now()) })
		last = d.clock.Now()
	}
	// holdOff waits out what is left of the min-wake interval; false when stopped.
	holdOff := func() bool {
		wait := minWake - d.clock.Now().Sub(last)
		if wait <= 0 {
			return true
		}
		c, stop := d.timer(settleCoalesceSeam, wait)
		defer stop()
		select {
		case <-d.stop:
			return false
		case <-c:
			return true
		}
	}
	for {
		var dueC <-chan time.Time
		stopDue := func() {}
		if at, ok := d.loop.NextDue(); ok {
			wait := at.Sub(d.clock.Now())
			if wait < 0 {
				wait = 0
			}
			dueC, stopDue = d.timer(settleDueSeam, wait)
		}
		select {
		case <-d.stop:
			stopDue()
			return
		case <-reconcile:
			d.runTick(tickKindReconcile, d.loop.Tick)
			last = d.clock.Now()
		case <-poll:
			if holdOff() {
				wake()
			}
		case <-d.loop.DirtyWake():
			if holdOff() {
				wake()
			}
		case <-dueC:
			if holdOff() {
				wake()
			}
		}
		stopDue()
	}
}

// The kinds of settle pass, the value of label kind on
// settle_tick_by_kind_duration_seconds and the kind field of settle_tick_slow.
const (
	tickKindScan      = "scan"
	tickKindReconcile = "reconcile"
	tickKindWake      = "wake"
)

// settleTickSlow is the duration above which a settle tick logs a warning (the
// tick interval).
const settleTickSlow = time.Minute

// runTick runs one settle pass through step and is the only place that records
// the tick's timing and outcome: the duration histogram, the run counter, the
// work counters, the last-duration and last-timestamp gauges, and one
// settle_tick event (duration_ms in milliseconds; the metrics are in seconds).
func (d *Daemon) runTick(kind string, step func() (settle.TickStats, error)) {
	start := d.clock.Now()
	d.tickStartNS.Store(start.UnixNano())
	watchdog := time.AfterFunc(settleTickSlow, d.logStuckTick)
	var stats settle.TickStats
	var err error
	_ = d.runLoop(obs.LoopSettleTick, func() error {
		stats, err = step()
		return err
	})
	watchdog.Stop()
	d.tickStartNS.Store(0)
	d.setTickInFlight()
	end := d.clock.Now()
	dur := end.Sub(start)
	d.lastTickMu.Lock()
	d.lastTick = &lastTickInfo{dur: dur, examined: stats.Examined, end: end}
	d.lastTickMu.Unlock()
	outcome := obs.OutcomeOK
	if err != nil {
		outcome = obs.OutcomeError
		d.obs.Log.Warn("settle_pass_failed", "err", err.Error())
	}
	reg := d.obs.Reg
	reg.Observe(obs.MSettleTickDuration, dur.Seconds())
	reg.ObserveL(obs.MSettleTickKindDuration, map[string]string{"kind": kind}, dur.Seconds())
	reg.Add(obs.MSettleTickExamined, nil, float64(stats.Examined))
	reg.Add(obs.MSettleTickTransitions, nil, float64(stats.Transitions))
	reg.Set(obs.MSettleTickLastDuration, nil, dur.Seconds())
	reg.Set(obs.MSettleTickLastTimestamp, nil, float64(end.UnixNano())/1e9)
	d.obs.Event(obs.EvSettleTick,
		"outcome", outcome,
		"duration_ms", strconv.FormatInt(dur.Milliseconds(), 10),
		"examined", strconv.Itoa(stats.Examined),
		"unchanged", strconv.Itoa(stats.Unchanged),
		"settled_now", strconv.Itoa(stats.SettledNow),
		"transitions", strconv.Itoa(stats.Transitions))
	if dur > settleTickSlow {
		attrs := []any{"kind", kind, "duration_ms", dur.Milliseconds(), "examined", stats.Examined}
		if d.tickPhases != nil {
			p := d.tickPhases()
			attrs = append(attrs,
				"reads_ms", p.Reads.Milliseconds(), "prefilter_ms", p.Prefilter.Milliseconds(),
				"evaluate_ms", p.Evaluate.Milliseconds(), "removal_ms", p.Removal.Milliseconds(),
				"refresh_ms", p.Refresh.Milliseconds(),
				"lock_wait_ms", p.LockWait.Milliseconds(), "dirty_ms", p.Dirty.Milliseconds())
		}
		d.obs.Log.Warn(obs.EvSettleTickSlow, attrs...)
	}
}

// tickInFlightAge is how long the running settle tick has been going (it
// includes its wait for the run lock), 0 when none is.
func (d *Daemon) tickInFlightAge() time.Duration {
	ns := d.tickStartNS.Load()
	if ns == 0 {
		return 0
	}
	return d.clock.Now().Sub(time.Unix(0, ns))
}

// setTickInFlight sets settle_tick_in_flight_seconds: the age of the running
// tick, so a tick that never finishes is visible while it is stuck (the
// last-timestamp gauge only moves when a tick ends).
func (d *Daemon) setTickInFlight() {
	d.obs.Reg.Set(obs.MSettleTickInFlight, nil, d.tickInFlightAge().Seconds())
}

// logStuckTick is the watchdog timer's callback: a tick still running after
// settleTickSlow is logged while it is stuck, not only when it ends.
func (d *Daemon) logStuckTick() {
	if age := d.tickInFlightAge(); age > 0 {
		d.obs.Log.Warn(obs.EvSettleTickStuck, "in_flight_ms", age.Milliseconds())
	}
}

// trackLoop refreshes last-seen-alive and does the control state directory's
// periodic work.
func (d *Daemon) trackLoop() {
	every := d.cfg.LivenessInterval
	if every <= 0 {
		every = 5 * time.Second
	}
	tick, stopTicker := d.ticker(obs.LoopTrackerTick, every)
	defer stopTicker()
	for {
		select {
		case <-d.stop:
			return
		case <-tick:
			_ = d.runLoop(obs.LoopTrackerTick, func() error { d.tr.Tick(); return nil })
			_ = d.runLoop(obs.LoopTrackerPoll, func() error { d.tr.Poll(); return nil })
		}
	}
}

func (d *Daemon) refreshLoop() {
	tick, stopTicker := d.ticker(obs.LoopRefreshGauges, 5*time.Second)
	defer stopTicker()
	for {
		select {
		case <-d.stop:
			// Crash/block point for the integration suite: an armed block makes this
			// loop ignore stop (compiled to a no-op outside -tags faults).
			faults.At("shutdown.block")
			return
		case <-tick:
			d.refreshGauges()
		}
	}
}

// scrapeRefresh is what a /metrics scrape runs before rendering: only the
// process-local figures (CPU, Go runtime, WAL file size). It MUST NOT query the
// store or walk the state directory: those wait on the SQLite connection the
// settle tick holds and made a scrape take 14 s or hang. The heavier gauges
// come from refreshGauges, which the refresh loop runs every 5 seconds.
func (d *Daemon) scrapeRefresh() {
	d.setTickInFlight()
	d.refreshLoopsInFlight()
	collectRuntimeMetrics(d.obs.Reg, filepath.Join(d.cfg.StateDir, store.DBName+"-wal"))
	if d.st != nil {
		collectPoolMetrics(d.obs.Reg, d.st.PoolStats())
	}
}

// refreshGauges sets the heartbeat (the watcher's last successful sweep) and the
// state directory's used bytes. Used bytes walk the directory, so they
// are recomputed at most once a minute.
func (d *Daemon) refreshGauges() {
	d.setTickInFlight()
	d.refreshLoopsInFlight()
	start := d.clock.Now()
	_ = d.runLoop(obs.LoopRefreshGauges, func() error { d.refreshGaugesPass(); return nil })
	d.obs.Reg.Observe(obs.MRefreshGaugesDuration, d.clock.Now().Sub(start).Seconds())
}

// setMaintainedLagGauges sets the four parse gauges from the maintained state:
// no whole-table read.
func (d *Daemon) setMaintainedLagGauges() {
	b, secs, prog := d.lag.Gauges(d.clock.Now())
	d.prs.SetLagGauges(b, secs, prog, d.unknown.Count())
}

// startLagRebuild is the one whole-table rebuild at start: it sets the gauges
// from the rebuilt figures, which the first reconcile then compares against.
func (d *Daemon) startLagRebuild() {
	if r, ok := d.prs.RebuildLag(); ok {
		_, secs, _ := d.lag.Gauges(d.clock.Now()) // the rebuild has no lag seconds
		d.prs.SetLagGauges(r.LagBytes, secs, r.Progress, r.Kinds)
	}
}

// Lag reconcile cadence: the first run 5 minutes after start (bounding a missed
// hook), then hourly.
const (
	lagReconcileFirst = 5 * time.Minute
	lagReconcileEvery = time.Hour
)

// lagReconcileLoop re-runs the whole-table rebuild on the reconcile cadence and
// compares it with the maintained values.
func (d *Daemon) lagReconcileLoop() {
	wait := lagReconcileFirst
	for {
		tick, stop := d.timer("lag_reconcile", wait)
		select {
		case <-d.stop:
			stop()
			return
		case <-tick:
			d.reconcileLag()
		}
		stop()
		wait = lagReconcileEvery
	}
}

// reconcileLag compares the maintained lag figures with a whole-table rebuild:
// bytes and unknown kinds exactly. Lag seconds is not compared: its origin is
// in memory only and a rebuild cannot know it. A difference
// logs WARN lag_drift with both values and counts result=drift, else match.
func (d *Daemon) reconcileLag() {
	r, ok := d.prs.RebuildLag()
	if !ok {
		return
	}
	b, _, _ := d.lag.Gauges(d.clock.Now())
	kinds := d.unknown.Count()
	if b != r.LagBytes || kinds != r.Kinds {
		d.obs.Log.Warn("lag_drift",
			"maintained_lag_bytes", b, "rebuilt_lag_bytes", r.LagBytes,
			"maintained_unknown_kinds", kinds, "rebuilt_unknown_kinds", r.Kinds)
		d.obs.Reg.Add(obs.MLagRebuild, map[string]string{"result": "drift"}, 1)
		return
	}
	d.obs.Reg.Add(obs.MLagRebuild, map[string]string{"result": "match"}, 1)
}

// file_facts maintenance cadence. A database that existed before the table is
// backfilled a few files at a time, each file in its own small transaction, so
// the write lock is never held for more than one file's merge; once it is
// complete, a slice of files is compared with a recompute per tick and a
// difference logs WARN file_facts_drift and is repaired.
const (
	fileFactsStart        = 30 * time.Second
	fileFactsBackfillGap  = 2 * time.Second
	fileFactsBackfillStep = 25
	fileFactsCheckEvery   = 10 * time.Minute
	fileFactsCheckStep    = 500
)

func (d *Daemon) fileFactsLoop() {
	wait := fileFactsStart
	var after int64
	for {
		tick, stop := d.timer("file_facts", wait)
		select {
		case <-d.stop:
			stop()
			return
		case <-tick:
		}
		stop()
		ctx, cancel := context.WithCancel(d.rootCtx())
		wait = d.fileFactsPass(ctx, &after)
		cancel()
	}
}

// fileFactsPass runs one backfill batch or one drift-check slice and returns
// the wait before the next.
func (d *Daemon) fileFactsPass(ctx context.Context, after *int64) time.Duration {
	if !d.st.FileFactsComplete(ctx) {
		done, n, err := d.prs.BackfillFileFacts(ctx, fileFactsBackfillStep)
		if err != nil {
			d.obs.Log.Warn("file_facts_backfill_failed", "err", err.Error())
			return fileFactsCheckEvery
		}
		if done {
			d.obs.Event("file_facts_backfill_done", "files", fmt.Sprint(n))
			return fileFactsCheckEvery
		}
		return fileFactsBackfillGap
	}
	drifts, next, err := d.prs.CheckFileFacts(ctx, *after, fileFactsCheckStep, true)
	if err != nil {
		d.obs.Log.Warn("file_facts_check_failed", "err", err.Error())
		return fileFactsCheckEvery
	}
	*after = next
	for _, dr := range drifts {
		d.obs.Log.Warn("file_facts_drift", "file", dr.File, "stored_ns", dr.Stored, "recomputed_ns", dr.Computed, "missing", dr.Missing)
	}
	return fileFactsCheckEvery
}

const (
	askFactsStart = 45 * time.Second
	askFactsGap   = 2 * time.Second
	askFactsWait  = 10 * time.Minute
)

// askFactsLoop backfills the ask tables of a database that existed before them,
// one bounded write transaction per pass, then idles.
func (d *Daemon) askFactsLoop() {
	wait := askFactsStart
	for {
		tick, stop := d.timer("ask_facts", wait)
		select {
		case <-d.stop:
			stop()
			return
		case <-tick:
		}
		stop()
		if d.st.AskFactsComplete() {
			return
		}
		ctx, cancel := context.WithCancel(d.rootCtx())
		done, err := d.prs.BackfillAskFacts(ctx)
		cancel()
		switch {
		case err != nil:
			d.obs.Log.Warn("ask_facts_backfill_failed", "err", err.Error())
			wait = askFactsWait
		case done:
			d.obs.Event("ask_facts_backfill_done")
			return
		default:
			wait = askFactsGap
		}
	}
}

const (
	blobPruneStart = 90 * time.Second
	blobPruneGap   = 2 * time.Second
	blobPruneWait  = 10 * time.Minute
)

// blobPruneLoop removes the child records stored before an api-request-blob
// line became one opaque row, one bounded write transaction per pass, then
// stops once none are left.
func (d *Daemon) blobPruneLoop() {
	wait := blobPruneStart
	for {
		tick, stop := d.timer("blob_prune", wait)
		select {
		case <-d.stop:
			stop()
			return
		case <-tick:
		}
		stop()
		ctx, cancel := context.WithCancel(d.rootCtx())
		n, err := d.prs.PruneBlobChildren(ctx, parser.BlobPruneSlice)
		cancel()
		switch {
		case err != nil:
			d.obs.Log.Warn("blob_prune_failed", "err", err.Error())
			wait = blobPruneWait
		case n == 0:
			d.obs.Event("blob_prune_done")
			return
		default:
			wait = blobPruneGap
		}
	}
}

// copiesPrivateEvery is how often a new private-size sweep of copies/ starts.
const copiesPrivateEvery = time.Hour

// stateUsedEvery is how often the state-used figure is recomputed. The figure
// sums every generation and snapshot row (Reader.CopyBytes, a whole-table
// scan with a correlated subquery per row), which at the 5 second refresh
// pace was the largest read-side cost of the pass; a size gauge does not need
// 5 second resolution.
const stateUsedEvery = time.Minute

// refreshGaugesPass is the body of one refresh_gauges pass.
func (d *Daemon) refreshGaugesPass() {
	collectRuntimeMetrics(d.obs.Reg, filepath.Join(d.cfg.StateDir, store.DBName+"-wal"))
	if d.st != nil {
		collectPoolMetrics(d.obs.Reg, d.st.PoolStats())
	}
	d.setMaintainedLagGauges()
	// Bounded slice of the slow private-size scan of copies/ (a sweep per hour).
	d.cp.PrivateScanStep(d.clock.Now(), copiesPrivateEvery)
	if t := d.w.LastSweep(); !t.IsZero() {
		d.obs.Reg.Set(obs.MHeartbeat, nil, float64(t.UnixNano())/1e9)
	}
	// Database-derived, no walk (see StateUsedBytes); a failed read keeps the
	// last figure.
	d.usedMu.Lock()
	if now := d.clock.Now(); d.usedAt.IsZero() || now.Sub(d.usedAt) >= stateUsedEvery {
		if u, err := StateUsedBytes(&d.st.Reader, d.cfg.StateDir); err == nil {
			d.usedBytes = u
			d.usedAt = now
		}
	}
	used := d.usedBytes
	d.usedMu.Unlock()
	// The quarantined files sit beside the Claude originals, not in the state
	// directory or the tables StateUsedBytes sums, so they are added on top.
	qb, _ := d.obs.Reg.Gauge(obs.MQuarantineBytes, nil)
	d.obs.Reg.Set(obs.MStateUsedBytes, nil, float64(used)+qb)
}

// Close stops everything and flushes the checkpoint. It is idempotent and safe
// on a daemon that was never started.
func (d *Daemon) Close() error { return d.closeFor(context.Background(), "close") }

// CloseCtx is Close with the shutdown steps run under ctx (values only: the
// shutdown is detached from ctx's cancellation, see shutdown).
func (d *Daemon) CloseCtx(ctx context.Context) error { return d.closeFor(ctx, "close") }

// closeFor is Close with the reason logged in shutdown_started.
func (d *Daemon) closeFor(ctx context.Context, reason string) error {
	d.closeOnce.Do(func() { d.closeErr = d.shutdown(ctx, reason) })
	return d.closeErr
}

func (d *Daemon) shutdown(ctx context.Context, reason string) error {
	// Detached from the caller's cancellation (Run's ctx has ended by now, and the
	// first step cancels the daemon root): the server, exporter and store closes bound
	// their own wait and need a live context to run it.
	ctx = context.WithoutCancel(ctx)
	t0 := d.clock.Now()
	d.obs.Event(obs.EvShutdownStarted, "reason", reason)
	if c, ok := d.opt.Procs.(io.Closer); ok {
		// The kqueue loop stops now; the tracker's own watches are stopped by
		// tr.Close below, and a closed table only refuses new ones.
		defer func() { _ = c.Close() }()
	}
	var errs []error
	step := func(name string, fn func()) {
		start := d.clock.Now()
		d.setPhase(name)
		fn()
		d.obs.Event(obs.EvShutdownPhase, "phase", name, "duration_ms", ms(d.clock.Now().Sub(start)))
	}
	step("cancel", func() {
		d.beginClosing()
		if d.cancel != nil {
			d.cancel(errDaemonClosing)
		}
		if cw := d.cancelWatch.Load(); cw != nil {
			(*cw)(errDaemonClosing)
		}
	})
	step("server_exporter", func() {
		if d.srv != nil {
			d.srv.Close(ctx)
		}
		if d.exp != nil {
			d.exp.Close(ctx)
		}
	})
	step("watcher", func() { errs = append(errs, d.w.Close()) })
	step("loops_wait", d.waitLoops)
	step("seen_flush", d.seenDB.flush)
	step("tracker", d.tr.Close)
	step("checkpoint_flush", func() { errs = append(errs, d.ckpt.Flush()) })
	step("store", func() { errs = append(errs, d.st.CloseCtx(ctx)) })
	d.setPhase("done")
	// A deadline that fired is already exiting the process, and this line is the
	// last the old process would write.
	if d.opt.Group == nil || !d.opt.Group.Fired() {
		d.obs.Event(obs.EvShutdownDone, "total_ms", ms(d.clock.Now().Sub(t0)))
	}
	return errors.Join(errs...)
}

// SetGroup hands the daemon its run group. It MUST be called after Open and
// before Run, while nothing else uses the daemon.
//
// It also installs the late-bound overrun providers: the sweep counters ride on
// the overrun report, and the report names the step in progress.
func (d *Daemon) SetGroup(g *xlifecycle.Group) {
	d.opt.Group = g
	if g == nil {
		return
	}
	g.SetInFlight(d.shutdownAttrs)
	g.SetPhaseReport(func() (string, []slog.Attr) {
		p, _ := d.phase.Load().(string)
		return p, nil
	})
}

// shutdownAttrs is the in-flight provider: how far the copy sweep and the
// backfill had got. They are lock-free reads, safe from the watchdog while a
// stuck goroutine holds locks.
func (d *Daemon) shutdownAttrs() []slog.Attr {
	return []slog.Attr{
		slog.Int64("files_total", d.filesTotal.Load()),
		slog.Int64("files_copied", d.filesCopied.Load()),
		slog.Bool("backfill_done", d.backfillDone.Load()),
	}
}

// setPhase names the shutdown step in progress to the run group, so an overrun
// report says where shutdown hung.
func (d *Daemon) setPhase(name string) {
	d.phase.Store(name)
	if d.opt.Group != nil {
		d.opt.Group.SetPhase(name)
	}
}

// Run starts the daemon and blocks until ctx ends, then closes it.
func (d *Daemon) Run(ctx context.Context) error {
	if ctx.Err() != nil {
		return d.closeFor(ctx, "signal") // stopped before start: nothing to serve
	}
	if err := d.StartCtx(ctx); err != nil {
		_ = d.closeFor(ctx, "start_failed")
		return err
	}
	<-ctx.Done()
	return d.closeFor(ctx, "signal")
}

func (d *Daemon) hello() any {
	return wire.Hello{
		Service: serviceName, Version: d.opt.Version, ProtocolVersion: wire.ProtocolVersion,
		SchemaVersion: d.st.SchemaVersion(d.rootCtx()), Epoch: d.st.Epoch(), Capabilities: d.srv.Operations(),
		CaughtUp: d.backfillDone.Load(), Degraded: !d.backfillDone.Load(),
	}
}

// realPath resolves symlinks in p when it exists, else returns p unchanged.
func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// readMmapBytes converts the configured memory-map ceiling (MiB) to the store
// option: 0 MiB disables mapping, which the store spells as a negative size.
func readMmapBytes(mib int) int64 {
	if mib <= 0 {
		return -1
	}
	return int64(mib) << 20
}

// readMaxOpenConns converts query.max_connections to the store option: 0
// (unbounded in the config) is a negative bound, which the store spells as
// unbounded, since the store's own zero means its default.
func readMaxOpenConns(n int) int {
	if n <= 0 {
		return -1
	}
	return n
}

// lastTickInfo is what status reports of the last completed settle tick.
type lastTickInfo struct {
	dur      time.Duration
	examined int
	end      time.Time
}
