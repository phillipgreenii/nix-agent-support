package discover

import (
	"context"
	"sync"
	"time"

	"github.com/phillipgreenii/pg-router/internal/core"
	"github.com/phillipgreenii/pg-router/internal/eventqueue"
	"github.com/phillipgreenii/pg-router/internal/query"
)

// OwnPassConfig configures NewOwnPass. Sources is the whole configured query
// set (the pass picks the sources query.Source.OwnPass reports out of it);
// PollInterval is the fallback period for a source whose own period is unset.
type OwnPassConfig struct {
	Env              query.Env
	Sources          query.SourceSet
	Declared         core.Bindings
	FailureObserver  SourceFailureObserver
	ActivityObserver SourceActivityObserver
	PollInterval     time.Duration
	// OnReport, when set, is called after each poll with that poll's report (the
	// daemon logs source failures from it). It runs on the poll's goroutine.
	OnReport func(ProduceReport)
	// Now is the clock seam (nil means time.Now).
	Now func() time.Time
}

// OwnPass is the concurrent pass of its own that polls the latency-critical
// sources (INV-LVL-7): each poll runs on its own goroutine through the same
// produce path as an ordinary source (level requirements, log soft-halt,
// dedupe, retries), a source whose previous poll is still running is not
// started again, and nothing here waits on another source. Safe for concurrent
// use.
type OwnPass struct {
	cfg      OwnPassConfig
	mu       sync.Mutex
	inflight map[string]bool
	lastTick map[string]time.Time
	failure  map[string]FailureInfo
	wg       sync.WaitGroup
}

// NewOwnPass returns a pass over the own-pass sources of cfg.Sources.
func NewOwnPass(cfg OwnPassConfig) *OwnPass {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &OwnPass{cfg: cfg, inflight: map[string]bool{}, lastTick: map[string]time.Time{}, failure: map[string]FailureInfo{}}
}

// Sources returns the sources this pass polls, in configuration order.
func (p *OwnPass) Sources() query.SourceSet { return p.cfg.Sources.OwnPass() }

// Tick starts every source whose period has elapsed and whose previous poll is
// not still running, and returns at once with the names it started. When
// onlyLoadExempt is set (the host-load gate skipped this tick) only a source
// also marked LoadBackoffExempt is started.
func (p *OwnPass) Tick(ctx context.Context, q *eventqueue.Queue, onlyLoadExempt bool) []string {
	now := p.cfg.Now()
	var started []string
	for _, s := range p.Sources() {
		if onlyLoadExempt && !s.LoadBackoffExempt {
			continue
		}
		p.mu.Lock()
		due := cadenceDue(now, s.Name, s.Query.Trigger(), Cadence{LastTick: p.lastTick, PollInterval: p.cfg.PollInterval})
		if p.inflight[s.Name] || !due {
			p.mu.Unlock()
			continue
		}
		p.inflight[s.Name] = true
		p.wg.Add(1)
		p.mu.Unlock()
		started = append(started, s.Name)
		go func(s query.Source) {
			defer p.wg.Done()
			p.poll(ctx, q, s)
		}(s)
	}
	return started
}

// Wait blocks until every poll started so far has finished.
func (p *OwnPass) Wait() { p.wg.Wait() }

// LastTick returns when each source of this pass last fired.
func (p *OwnPass) LastTick() map[string]time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make(map[string]time.Time, len(p.lastTick))
	for k, v := range p.lastTick {
		out[k] = v
	}
	return out
}

// Failure returns the failure-backoff state of each source whose latest poll
// gave up (absent for a source whose latest poll succeeded).
func (p *OwnPass) Failure() map[string]FailureInfo {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make(map[string]FailureInfo, len(p.failure))
	for k, v := range p.failure {
		out[k] = v
	}
	return out
}

// poll runs one source through produce with a single-source set, so it takes
// exactly the path an ordinary source takes.
func (p *OwnPass) poll(ctx context.Context, q *eventqueue.Queue, s query.Source) {
	defer func() {
		p.mu.Lock()
		delete(p.inflight, s.Name)
		p.mu.Unlock()
	}()
	rpt, _ := produce(ctx, p.cfg.Env, query.SourceSet{s}, q, p.cfg.Declared, Cadence{}, realSleep, p.cfg.Now, p.cfg.FailureObserver, p.cfg.ActivityObserver)
	p.mu.Lock()
	for name, t := range rpt.LastTick {
		p.lastTick[name] = t
	}
	if fi, ok := rpt.Failure[s.Name]; ok {
		p.failure[s.Name] = fi
	} else if len(rpt.LastTick) > 0 {
		delete(p.failure, s.Name)
	}
	p.mu.Unlock()
	if p.cfg.OnReport != nil {
		p.cfg.OnReport(rpt)
	}
}
