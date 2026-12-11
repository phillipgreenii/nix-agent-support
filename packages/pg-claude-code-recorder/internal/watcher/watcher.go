// Package watcher reports changed paths under the Claude directory and the
// control ends directory to a sink. It treats every event as a hint: per event
// it filters the path, does one lstat, and reports. It does not copy, parse or
// know about the store; the serve packet joins it to those.
package watcher

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"sync"
	"time"
)

// ErrSweepAborted is what a sweep returns when its context ended before it
// finished: a shutdown, not a failure. The sweep stops at the next file, leaves
// the checkpoint's last-sweep time unchanged where the walk did not finish, and
// the next sweep ingests whatever this one skipped.
var ErrSweepAborted = errors.New("watcher: sweep aborted by shutdown")

const (
	defaultSweepInterval = 15 * time.Minute
	defaultMaxReplayGap  = 10 * time.Minute
)

// Event is one changed path as the watcher saw it after one lstat. Gone is true
// when the path no longer exists; that is a hint only, and a deletion needs a
// full sweep that finds no file with the same identity elsewhere.
type Event struct {
	Path string
	Info FileInfo
	Gone bool
	// Sweep is true for an event a full sweep produced, false for one a
	// filesystem hint produced. A sink MAY skip an unchanged file only for a
	// sweep event: a hint always means something changed.
	Sweep bool
}

// Config configures a Watcher. Sink is required and MUST NOT call back into
// the Watcher. A sink call for a filesystem hint runs under the watcher's lock;
// a sink call for a sweep event runs without it (sweeps are serialized with each
// other), so a sink MUST be safe to call from both at once.
type Config struct {
	// Roots are the watched directories: the Claude directory and
	// <controlStateDir>/ends, in one stream.
	Roots []string
	// Filter decides, before any lstat, whether a path is interesting.
	// nil accepts everything.
	Filter func(path string) bool
	// DirFilter, when set, runs on every subdirectory a sweep is about to read;
	// false prunes the subtree before any directory read. It MUST accept
	// every directory that can hold a path Filter accepts.
	DirFilter func(dir string) bool
	// SweepDirs are the directories a sweep walks and SweepFiles the single
	// files it lstats directly. Both empty means a sweep walks Roots whole.
	// Roots still names what the event stream watches.
	SweepDirs  []string
	SweepFiles []string
	Sink       func(Event)
	// HintSink, when set, receives the events of filesystem hints instead of
	// Sink (sweep events still go to Sink). Its ctx ends when the watcher is
	// closed; a call that returns after ctx is done is taken to have been
	// abandoned, so its hint is not checkpointed and the next start's replay or
	// sweep covers it. A HintSink SHOULD return promptly once ctx is done, so a
	// shutdown does not wait on a call queued behind a lock.
	HintSink func(ctx context.Context, e Event)
	// OnSweep, when set, receives the full filtered file list of every
	// successful sweep (identity for the copier's deletion decision).
	OnSweep func([]FileInfo)
	// OnSweepWalked, when set, receives every regular file the sweep walked
	// BEFORE Filter, just ahead of OnSweep. Only its identities are meant to be
	// used: a file renamed to a name Filter rejects (inside a walked directory)
	// is still the same file, so its old path is closed, not tombstoned.
	OnSweepWalked func([]FileInfo)
	// SweepTimer, when set, runs every sweep pass through it: step is the whole
	// pass (the directory walk, OnSweep and the per-file events), so the caller
	// can time the walk as well as the callback. It returns step's error.
	SweepTimer func(step func() error) error
	// Checkpoint is optional; nil disables persistence (always sweeps at start).
	Checkpoint    Checkpoint
	SweepInterval time.Duration // default 15m
	MaxReplayGap  time.Duration // default 10m
	Now           func() time.Time
	Logger        *slog.Logger
	// Ticker is a test seam for the short check tick: when set, the loop checks
	// whether a sweep is due on each value received from it instead of a real
	// sweepCheckEvery ticker. A sweep starts only when SweepInterval of
	// wall-clock time has passed since the last sweep start.
	Ticker <-chan time.Time
	// DisableEvents leaves the watcher sweep-only (no FSEvents or inotify
	// stream); the serve unit tests drive it with Wake and Rescan.
	DisableEvents bool

	backend backend // test seam; nil selects the platform backend
}

// Watcher is the FSEvents/inotify watcher with its sweeps and test seams.
type Watcher struct {
	cfg Config
	b   backend

	sweepMu   sync.Mutex // serializes whole sweeps (walk, OnSweep and sink calls)
	mu        sync.Mutex // guards lastSweep, state and the hint path's sink calls
	lastSweep time.Time
	// lastSweepStart is the wall-clock start of the latest sweep (monotonic
	// reading stripped), zero if none; the loop compares it with Now to decide
	// when the next periodic sweep is due.
	lastSweepStart time.Time
	state          State

	qmu    sync.Mutex
	queue  []Hint
	notify chan struct{}

	cancel context.CancelFunc
	done   chan struct{}
}

// New validates cfg and builds a Watcher; call Start to begin.
func New(cfg Config) (*Watcher, error) {
	if cfg.Sink == nil {
		return nil, errors.New("watcher: Sink is required")
	}
	if len(cfg.Roots) == 0 {
		return nil, errors.New("watcher: at least one root is required")
	}
	if cfg.SweepInterval <= 0 {
		cfg.SweepInterval = defaultSweepInterval
	}
	if cfg.MaxReplayGap <= 0 {
		cfg.MaxReplayGap = defaultMaxReplayGap
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	b := cfg.backend
	if b == nil && !cfg.DisableEvents {
		b = newBackend()
	}
	return &Watcher{cfg: cfg, b: b, notify: make(chan struct{}, 1)}, nil
}

// Start loads the checkpoint, chooses replay or sweep, starts the event source
// and the loop. A sweep owed at start runs in the loop, after the stream is
// live, so no event is lost between the sweep and the stream.
func (w *Watcher) Start() error { return w.StartContext(context.Background()) }

// StartContext is Start with a parent context: cancelling ctx stops the loop
// and aborts a sweep in flight at its next file (ErrSweepAborted), the same as
// Close does.
func (w *Watcher) StartContext(parent context.Context) error {
	var st State
	if w.cfg.Checkpoint != nil {
		loaded, err := w.cfg.Checkpoint.Load()
		if err != nil {
			w.cfg.Logger.Warn("watcher checkpoint load failed; sweeping", "err", err)
		} else {
			st = loaded
		}
	}
	d := Decision{Reason: "no event source"}
	uuid := ""
	if w.b != nil {
		uuid = w.b.VolumeUUID(w.cfg.Roots[0])
		d = Decide(st, uuid, w.cfg.Now(), w.cfg.MaxReplayGap, w.b.CanReplay())
	}
	if d.Gap {
		w.cfg.Logger.Warn("fsevents_gap", "reason", d.Reason,
			"last_event", st.EventTime, "last_sweep", st.LastSweep)
	}
	w.mu.Lock()
	w.state = st
	w.state.VolumeUUID = uuid
	w.lastSweep = st.LastSweep
	w.lastSweepStart = st.LastSweep.Round(0)
	w.mu.Unlock()

	if w.b != nil {
		if s, ok := w.b.(dirFilterSetter); ok {
			s.SetDirFilter(w.cfg.DirFilter)
		}
		if err := w.b.Start(w.cfg.Roots, d.SinceID, d.Replay, w.hint); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithCancel(parent)
	w.cancel = cancel
	w.done = make(chan struct{})
	go w.loop(ctx, !d.Replay)
	return nil
}

// Close stops the event source and the loop.
func (w *Watcher) Close() error {
	if w.cancel == nil {
		return nil
	}
	w.cancel()
	if w.b != nil {
		w.b.Stop()
	}
	<-w.done
	w.cancel = nil
	return nil
}

// Wake injects an event hint for path (test seam). It runs the same
// filter-lstat-report path as a real event, synchronously.
func (w *Watcher) Wake(path string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.handle(context.Background(), path)
}

// Rescan forces a sweep now (test seam) and returns its error.
func (w *Watcher) Rescan() error { return w.RescanContext(context.Background()) }

// RescanContext is Rescan that stops at the next file once ctx is done and
// then returns ErrSweepAborted.
func (w *Watcher) RescanContext(ctx context.Context) error { return w.sweep(ctx) }

// LastSweep is the time of the last successful sweep (zero if none): the
// heartbeat the serve packet exports as a gauge.
func (w *Watcher) LastSweep() time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.lastSweep
}

// hint is called from the backend's thread and never blocks.
func (w *Watcher) hint(h Hint) {
	w.qmu.Lock()
	w.queue = append(w.queue, h)
	w.qmu.Unlock()
	select {
	case w.notify <- struct{}{}:
	default:
	}
}

func (w *Watcher) loop(ctx context.Context, sweepFirst bool) {
	defer close(w.done)
	tickC := w.cfg.Ticker
	if tickC == nil {
		every := sweepCheckEvery
		if w.cfg.SweepInterval < every {
			every = w.cfg.SweepInterval
		}
		tick := time.NewTicker(every)
		defer tick.Stop()
		tickC = tick.C
	}
	if sweepFirst {
		w.sweepLogged(ctx)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-tickC:
			if w.sweepDue() {
				w.sweepLogged(ctx)
			}
		case <-w.notify:
			w.drain(ctx)
		}
	}
}

// sweepCheckEvery is the period of the check tick. The sweep cadence is
// wall-clock: a ticker's monotonic clock does not advance while the host
// sleeps, so a SweepInterval ticker would stretch "every 15 minutes" across
// sleep and dark wakes. A check tick has the same flaw: it fires only after
// its period of AWAKE time. Overnight the host sleeps and runs dark wakes of
// 2 to 15 seconds about every 15 minutes, so a one-minute tick needed about
// ten such wakes (hours) to fire once, and the wall-clock sweep age reached
// 6000 s. The tick is therefore shorter than the shortest dark wake; the due
// check is a mutex and a clock read, so one tick per second costs nothing.
const sweepCheckEvery = time.Second

// sweepDue reports whether SweepInterval of wall-clock time has passed since
// the last sweep started. Round(0) strips the monotonic reading so the
// subtraction uses the wall clock, which keeps counting through sleep.
func (w *Watcher) sweepDue() bool {
	w.mu.Lock()
	last := w.lastSweepStart
	w.mu.Unlock()
	if last.IsZero() {
		return true
	}
	return w.cfg.Now().Round(0).Sub(last) >= w.cfg.SweepInterval
}

func (w *Watcher) sweepLogged(ctx context.Context) {
	// An abort is a shutdown, not a failure: no warning.
	if err := w.sweep(ctx); err != nil && !errors.Is(err, ErrSweepAborted) {
		w.cfg.Logger.Warn("watcher sweep failed", "err", err)
	}
}

func (w *Watcher) drain(ctx context.Context) {
	w.qmu.Lock()
	hints := w.queue
	w.queue = nil
	w.qmu.Unlock()

	mustScan := false
	var maxID uint64
	w.mu.Lock()
	for _, h := range hints {
		// Stop at the next hint once shutdown began, like a sweep stops at the
		// next file. Neither this hint nor a later one is checkpointed: the
		// next start's replay or sweep covers them.
		if ctx.Err() != nil {
			break
		}
		if h.MustScan {
			mustScan = true
		} else {
			w.handle(ctx, h.Path)
			if ctx.Err() != nil {
				break // the call may have been abandoned: not handled
			}
		}
		if h.EventID > maxID {
			maxID = h.EventID
		}
	}
	if maxID > w.state.EventID {
		w.state.EventID = maxID
		w.state.EventTime = w.cfg.Now()
		w.saveLocked()
	}
	w.mu.Unlock()
	if mustScan {
		w.sweepLogged(ctx)
	}
}

// handle is the per-event path: filter first, then one lstat, then report.
// Callers hold w.mu.
func (w *Watcher) handle(ctx context.Context, path string) {
	sink := func(e Event) {
		if w.cfg.HintSink != nil {
			w.cfg.HintSink(ctx, e)
			return
		}
		w.cfg.Sink(e)
	}
	if w.cfg.Filter != nil && !w.cfg.Filter(path) {
		return
	}
	info, regular, err := lstatInfo(path)
	switch {
	case err == nil && regular:
		sink(Event{Path: path, Info: info})
	case err == nil:
		// A directory or other non-file: nothing to report; new directories
		// are covered by the backend's own scan and by the sweeps.
	case errors.Is(err, fs.ErrNotExist):
		sink(Event{Path: path, Gone: true})
	default:
		w.cfg.Logger.Warn("watcher lstat failed", "path", path, "err", err)
	}
}

// sweep reports every filtered file under the roots with its identity and, on
// success, records the sweep time. A missing root is skipped (the ends
// directory may not exist yet).
func (w *Watcher) sweep(ctx context.Context) error {
	w.sweepMu.Lock()
	defer w.sweepMu.Unlock()
	start := w.cfg.Now().Round(0)
	w.mu.Lock()
	w.lastSweepStart = start
	w.mu.Unlock()
	pass := func() error { return w.sweepPass(ctx) }
	if w.cfg.SweepTimer != nil {
		return w.cfg.SweepTimer(pass)
	}
	return pass()
}

// sweepPass is one sweep: the walk, then the callbacks. The walk and the
// checkpoint state run under w.mu; OnSweepWalked, OnSweep and the sinks run with
// it released, so a hint (Wake, an event) never waits for a slow sink.
func (w *Watcher) sweepPass(ctx context.Context) error {
	files, walked, err := w.walkLocked(ctx)
	if err != nil {
		return err
	}
	if w.cfg.OnSweepWalked != nil {
		w.cfg.OnSweepWalked(walked)
	}
	if ctx.Err() != nil {
		return ErrSweepAborted
	}
	if w.cfg.OnSweep != nil {
		w.cfg.OnSweep(files)
	}
	for _, fi := range files {
		if ctx.Err() != nil {
			return ErrSweepAborted
		}
		w.cfg.Sink(Event{Path: fi.Path, Info: fi, Sweep: true})
	}
	return nil
}

// walkLocked walks the sweep roots and, on success, records the sweep time. It
// takes w.mu itself.
func (w *Watcher) walkLocked(ctx context.Context) (files, walked []FileInfo, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	dirs := w.cfg.SweepDirs
	if len(dirs) == 0 && len(w.cfg.SweepFiles) == 0 {
		dirs = w.cfg.Roots
	}
	for _, root := range dirs {
		if ctx.Err() != nil {
			return nil, nil, ErrSweepAborted
		}
		infos, err := platformSweep(root, w.cfg.DirFilter)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, nil, err
		}
		walked = append(walked, infos...)
		for _, fi := range infos {
			if w.cfg.Filter == nil || w.cfg.Filter(fi.Path) {
				files = append(files, fi)
			}
		}
	}
	for _, p := range w.cfg.SweepFiles {
		if ctx.Err() != nil {
			return nil, nil, ErrSweepAborted
		}
		fi, regular, err := lstatInfo(p)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, nil, err
		}
		if regular {
			walked = append(walked, fi)
		}
		if regular && (w.cfg.Filter == nil || w.cfg.Filter(p)) {
			files = append(files, fi)
		}
	}
	now := w.cfg.Now()
	w.lastSweep = now
	w.state.LastSweep = now
	w.saveLocked()
	return files, walked, nil
}

func (w *Watcher) saveLocked() {
	if w.cfg.Checkpoint == nil {
		return
	}
	if err := w.cfg.Checkpoint.Save(w.state); err != nil {
		w.cfg.Logger.Warn("watcher checkpoint save failed", "err", err)
	}
}
