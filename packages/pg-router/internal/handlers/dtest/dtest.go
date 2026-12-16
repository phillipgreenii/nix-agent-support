// Package dtest provides shared test fakes for this module's internal packages.
// It is a normal (non-_test.go) file so it can be imported by multiple test packages.
//
// Duplicated from packages/pg-router/internal/dtest (still needed there by
// its own orchestrator/run tests, though those callers' own use of
// dtest.FakeCC/ScriptBD is now among the expected-broken casualties of this
// move — Task 5.4's job, not this one's): its own ccpool/beads/usage
// dependencies moved here wholesale, so a copy re-pointed at this module's
// own copies is the natural mirror, not a fresh design (docket pg2-oju6w
// Task 5.2/5.3, folded per the operator's 2026-09-11 decision; docs/adr/0065's
// Addendum).
package dtest

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
	"github.com/phillipgreenii/pg-router/internal/handlers/ccpool"
	"github.com/phillipgreenii/pg-router/internal/handlers/usage"
	"github.com/phillipgreenii/x/gitclient"
)

// Ensure the fakes satisfy their interfaces at compile time.
var (
	_ ccpool.Runner             = (*FakeCC)(nil)
	_ beads.Runner              = (*ScriptBD)(nil)
	_ gitclient.WorktreeManager = (*NoopWorktreeManager)(nil)
	_ gitclient.BranchManager   = (*NoopWorktreeManager)(nil)
)

// TestStamp is the fixed per-attempt stamp injected in tests so external_ids are
// deterministic.
const TestStamp = "20260616T010203"

// ErrSend is a sentinel error for faking send failures.
var ErrSend = errors.New("send failed")

// RampReader is a fake usage.Reader that serves a fixed sequence of Snapshots
// (last entry repeats once exhausted). Used to inject a usage ramp into tests.
// Mutex-guarded so it is safe for concurrent use (watchdog goroutine).
type RampReader struct {
	mu  sync.Mutex
	Seq []usage.Snapshot
	i   int
}

func (r *RampReader) Read(_ context.Context, _ string) (usage.Snapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.Seq[min(r.i, len(r.Seq)-1)]
	r.i++
	return s, nil
}

// FakeCC records calls and serves scripted List results.
// mu guards ListIdx so List is safe for concurrent goroutines (workerWaitWithWatchdog).
type FakeCC struct {
	mu          sync.Mutex
	Ensured     []string
	EnsureNames []string
	EnsuredCwd  string            // the cwd of the last Ensure call (the per-bead worktree)
	EnsuredMeta map[string]string // the meta of the last Ensure call
	EnsuredEnv  map[string]string // the env of the last Ensure call (BEADS_ACTOR et al.)
	Sent        []string
	SentText    []string // the nudge text of each Send, parallel to Sent
	Closed      []string
	ClosedPurge []bool
	Cancelled   []string // every Cancel call (the Escape burst), in order; guarded by mu
	SendErr     error
	EnsureErr   error
	CloseErr    error              // when set, every Close call is recorded and then returns it
	ListSeq     [][]ccpool.Session // one entry consumed per List call (last repeats)
	ListIdx     int
	ListErr     error // when set, every List call returns (nil, ListErr) instead of consuming ListSeq
	// ListErrFrom delays ListErr: the first ListErrFrom List calls still consume
	// ListSeq, and only later ones fail (0, the default, fails every call). It
	// lets a test read the pool once at the start of a dispatch and then fail.
	ListErrFrom int
	listCalls   int // List plus ListLight calls that reached the sequence
	plainCalls  int // List calls
	lightCalls  int // ListLight calls
	// LightErr, when set, makes every ListLight call fail with it before the
	// sequence is touched.
	LightErr error
	// Cap/CapErr script Capacity(). Leaving BOTH unset (the zero Capacity{}
	// and a nil CapErr) defaults to MaxSessions:1, Free:1 — "unset means
	// free" — so the many pre-existing tests that never set Cap still
	// dispatch through the admission gate (packet 6) unchanged. A test that
	// wants the gate to decline MUST set Cap explicitly (e.g. Free: 0) or
	// set CapErr.
	Cap    ccpool.Capacity
	CapErr error
	// MetaSets records every SetMeta call in order (the supervision-lease
	// refreshes, INV-CCH-18); SetMetaErr, when set, makes every call fail after
	// recording it. Guarded by mu: the lease ticker runs concurrently with the
	// dispatch.
	MetaSets   []MetaSet
	SetMetaErr error
	// metas is the per-session metadata the fake answers GetMeta from: seeded by
	// Ensure's meta and updated by every SetMeta. GetMetaErr, when set, makes
	// every GetMeta call fail.
	metas      map[string]map[string]string
	GetMetaErr error
}

// GetMeta answers a session-metadata read from what Ensure and SetMeta wrote
// (ccpool.MetaReader).
func (f *FakeCC) GetMeta(_ context.Context, externalID string) (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.GetMetaErr != nil {
		return nil, f.GetMetaErr
	}
	out := map[string]string{}
	for k, v := range f.metas[externalID] {
		out[k] = v
	}
	return out, nil
}

// MetaOf returns a copy of the metadata the fake holds for a session (empty
// when it holds none).
func (f *FakeCC) MetaOf(externalID string) map[string]string {
	m, _ := f.GetMeta(context.Background(), externalID)
	return m
}

func (f *FakeCC) putMetaLocked(externalID, key, value string) {
	if f.metas == nil {
		f.metas = map[string]map[string]string{}
	}
	if f.metas[externalID] == nil {
		f.metas[externalID] = map[string]string{}
	}
	f.metas[externalID][key] = value
}

// MetaSet is one recorded FakeCC.SetMeta call.
type MetaSet struct{ ExternalID, Key, Value string }

// SetMetaCalls returns a copy of the recorded SetMeta calls (safe to read while
// a lease ticker is still running).
func (f *FakeCC) SetMetaCalls() []MetaSet {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]MetaSet(nil), f.MetaSets...)
}

func (f *FakeCC) SetMeta(_ context.Context, externalID, key, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.MetaSets = append(f.MetaSets, MetaSet{externalID, key, value})
	if f.SetMetaErr == nil {
		f.putMetaLocked(externalID, key, value)
	}
	return f.SetMetaErr
}

func (f *FakeCC) Ensure(_ context.Context, externalID, name, cwd string, env, meta map[string]string) error {
	f.mu.Lock()
	for k, v := range meta {
		f.putMetaLocked(externalID, k, v)
	}
	f.mu.Unlock()
	f.Ensured = append(f.Ensured, externalID)
	f.EnsureNames = append(f.EnsureNames, name)
	f.EnsuredCwd = cwd
	f.EnsuredMeta = meta
	f.EnsuredEnv = env
	return f.EnsureErr
}

func (f *FakeCC) Send(_ context.Context, externalID, text string, _ ccpool.SendMode) error {
	f.Sent = append(f.Sent, externalID)
	f.SentText = append(f.SentText, text)
	return f.SendErr
}

func (f *FakeCC) Cancel(_ context.Context, externalID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Cancelled = append(f.Cancelled, externalID)
	return nil
}

func (f *FakeCC) Close(_ context.Context, externalID string, purge bool) error {
	f.Closed = append(f.Closed, externalID)
	f.ClosedPurge = append(f.ClosedPurge, purge)
	return f.CloseErr
}

// Capacity serves the scripted Cap/CapErr, defaulting an entirely-unset
// script (zero Capacity{}, nil CapErr) to MaxSessions:1, Free:1 so a test
// that never mentions Cap still passes the admission gate (Cap field's own
// doc comment).
func (f *FakeCC) Capacity(_ context.Context) (ccpool.Capacity, error) {
	if f.Cap == (ccpool.Capacity{}) && f.CapErr == nil {
		return ccpool.Capacity{MaxSessions: 1, Free: 1}, nil
	}
	return f.Cap, f.CapErr
}

func (f *FakeCC) List(_ context.Context) ([]ccpool.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.plainCalls++
	return f.nextListLocked()
}

// ListLight is the facet-free list the wait poll uses. It consumes ListSeq like
// List (so a scripted sequence serves either), counts separately, and returns
// LightErr without consuming anything while that is set (a ccpool that rejects
// --no-facets).
func (f *FakeCC) ListLight(_ context.Context) ([]ccpool.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lightCalls++
	if f.LightErr != nil {
		return nil, f.LightErr
	}
	return f.nextListLocked()
}

// PlainListCalls is how many times List ran; LightListCalls how many times
// ListLight ran.
func (f *FakeCC) PlainListCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.plainCalls
}

func (f *FakeCC) LightListCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lightCalls
}

func (f *FakeCC) nextListLocked() ([]ccpool.Session, error) {
	f.listCalls++
	if f.ListErr != nil && f.listCalls > f.ListErrFrom {
		return nil, f.ListErr
	}
	if len(f.ListSeq) == 0 {
		return nil, nil
	}
	i := f.ListIdx
	if i >= len(f.ListSeq) {
		i = len(f.ListSeq) - 1
	}
	f.ListIdx++
	return f.ListSeq[i], nil
}

// ScriptBD serves a status sequence per bead id and records update + comment calls.
// mu guards shared state so Run is safe for concurrent goroutines
// (workerWaitWithWatchdog runs waitDone + watchdog in parallel; both call BD.Run).
type ScriptBD struct {
	mu          sync.Mutex
	StatusSeq   map[string][]string
	Idx         map[string]int
	Updates     []string
	Comments    []string          // joined `comment <id> <text>` calls (so tests can prove no comment to an unrelated bead)
	Ready       map[string]string // keyed by "feedback"/"worker"
	ReadyErr    error             // if set, every `bd ready` returns this error
	Show        map[string]string
	ShowErrOnce map[string]error // returns error once per id, then clears
	// UpdateErr, when set, is returned by every `update` after it is recorded
	// (for example an error whose ExitCode is bd's stale-guard exit 13).
	UpdateErr error
	// Metadata is a per-id metadata object wired into the synthesized show; absent => none.
	Metadata map[string]map[string]any
	Labels   map[string][]string // keyed by bead id; wired into the synthesized "show" JSON's "labels" key below so beads.HasLabel can read a seeded label without a full Show[id] JSON literal.
	// AssigneeSeq is the per-id assignee sequence, indexed like StatusSeq (it holds
	// its last value); absent => the synthesized show carries no assignee.
	AssigneeSeq map[string][]string
	// DeferUntil is a per-id defer_until RFC3339 string wired into the synthesized
	// show; absent => none.
	DeferUntil map[string]string
	// BlockerStatus gives a per-id `blocks` dependency on a bead of that status
	// (e.g. "open"), rendered in `bd show --json`'s dependency shape; absent =>
	// no dependencies.
	BlockerStatus map[string]string
}

func (s *ScriptBD) Run(_ context.Context, args ...string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch args[0] {
	case "ready":
		if s.ReadyErr != nil {
			return "", s.ReadyErr
		}
		if Contains(args, "worker-ready") {
			return s.Ready["worker"], nil
		}
		return s.Ready["feedback"], nil
	case "show":
		id := args[1]
		if v, ok := s.Show[id]; ok {
			return v, nil
		}
		// one-shot error injection for status reads
		if s.ShowErrOnce != nil {
			if err, ok := s.ShowErrOnce[id]; ok {
				delete(s.ShowErrOnce, id)
				return "", err
			}
		}
		// status sequence
		if s.Idx == nil {
			s.Idx = map[string]int{}
		}
		seq := s.StatusSeq[id]
		if len(seq) == 0 {
			// Nothing scripted for this bead: an unreadable bead (bd error), as in
			// production, rather than an index panic.
			return "", errors.New("dtest: no status scripted for " + id)
		}
		i := s.Idx[id]
		if i >= len(seq) {
			i = len(seq) - 1
		}
		s.Idx[id]++
		labels, _ := json.Marshal(s.Labels[id]) // nil Labels[id] marshals to "null", decoding to an empty/nil slice — same as omitted
		extra := ""
		if md, ok := s.Metadata[id]; ok {
			mdJSON, _ := json.Marshal(md)
			extra += `,"metadata":` + string(mdJSON)
		}
		if as := s.AssigneeSeq[id]; len(as) > 0 {
			extra += `,"assignee":"` + as[min(i, len(as)-1)] + `"`
		}
		if du, ok := s.DeferUntil[id]; ok {
			extra += `,"defer_until":"` + du + `"`
		}
		if bs, ok := s.BlockerStatus[id]; ok {
			extra += `,"dependencies":[{"id":"` + id + `-blocker","status":"` + bs + `","dependency_type":"blocks"}]`
		}
		return `{"id":"` + id + `","status":"` + seq[i] + `","labels":` + string(labels) + extra + `}`, nil
	case "update":
		s.Updates = append(s.Updates, join(args))
		if s.UpdateErr != nil {
			return "", s.UpdateErr
		}
	case "comment":
		s.Comments = append(s.Comments, join(args))
	}
	return "", nil
}

// NoopGit is a recording watchdog.GitRunner that performs no real git
// commands — so tests exercise the watchdog's hard-stop reset/clean seam
// (Deps.Git / Orchestrator.git) without touching any real repo. It has no
// bearing on per-bead worktree CREATION any more (pg2-mj9n0 moved that onto
// x/gitclient's WorktreeManager via GitOpener/NoopGitOpener below); this
// fake's rev-parse/AddOnly plumbing exists only for whatever future watchdog
// (pg2-ljyaj) or other GitRunner test still shells a probe through it.
type NoopGit struct {
	mu      sync.Mutex
	Calls   [][]string
	AddOnly bool // when true, rev-parse fails
}

func (g *NoopGit) Run(_ context.Context, dir string, args ...string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.Calls = append(g.Calls, append([]string{dir}, args...))
	if g.AddOnly && len(args) > 0 && args[0] == "rev-parse" {
		return errors.New("not a git worktree")
	}
	return nil
}

// NoopWorktreeManager is a recording gitclient.WorktreeManager AND
// gitclient.BranchManager that performs no real git commands — the
// CreateWorktree/RemoveWorktree/PruneWorktrees/DeleteBranch half of
// NoopGitOpener's fake. It satisfies both roles (like the real
// *gitclient.Client does) so executor.cleanupWorktree's own
// wm.(gitclient.BranchManager) type assertion succeeds against this fake too
// (bead pg2-ci75j), letting tests exercise the branch-delete path for real.
type NoopWorktreeManager struct {
	mu    sync.Mutex
	Calls [][]string
}

func (m *NoopWorktreeManager) CreateWorktree(_ context.Context, path, branch string, opts gitclient.CreateWorktreeOptions) (*gitclient.Handle, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Calls = append(m.Calls, []string{"add", path, branch, strconv.FormatBool(opts.ResetBranch)})
	return nil, nil
}

func (m *NoopWorktreeManager) RemoveWorktree(_ context.Context, path string, force bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Calls = append(m.Calls, []string{"remove", path, strconv.FormatBool(force)})
	return nil
}

func (m *NoopWorktreeManager) PruneWorktrees(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Calls = append(m.Calls, []string{"prune"})
	return nil
}

func (m *NoopWorktreeManager) DeleteBranch(_ context.Context, branch string, force bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Calls = append(m.Calls, []string{"branch-delete", branch, strconv.FormatBool(force)})
	return nil
}

// NoopGitOpener is a worktree.Opener (see internal/executor.Deps.GitOpener)
// that never touches a real repo. Open succeeds — returning a shared
// NoopWorktreeManager — for any dir NOT listed in MissingAt; dirs in
// MissingAt fail with gitclient.ErrNotARepository, which is how
// worktree.Ensure decides a worktree doesn't exist yet and must be created.
// The default (MissingAt nil) makes every probe succeed, so Ensure always
// takes the reuse path without shelling out to real git — mirroring
// pre-migration NoopGit's default behavior for the worktree-creation seam.
type NoopGitOpener struct {
	mu        sync.Mutex
	Calls     []string
	MissingAt map[string]bool
	WTM       NoopWorktreeManager
}

func (o *NoopGitOpener) Open(_ context.Context, dir string) (gitclient.WorktreeManager, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.Calls = append(o.Calls, dir)
	if o.MissingAt[dir] {
		return nil, gitclient.ErrNotARepository
	}
	return &o.WTM, nil
}

// Contains reports whether a is in the slice x.
func Contains(a []string, x string) bool {
	for _, v := range a {
		if v == x {
			return true
		}
	}
	return false
}

// join is unexported; used only inside ScriptBD.Run.
func join(a []string) string {
	out := ""
	for i, x := range a {
		if i > 0 {
			out += " "
		}
		out += x
	}
	return out
}

// HasUpdate reports whether bd.Updates contains an entry equal to sub.
func HasUpdate(bd *ScriptBD, sub string) bool {
	for _, u := range bd.Updates {
		if u == sub {
			return true
		}
	}
	return false
}

// ManualClock advances only when the test ticks it, so waitDone polling is
// deterministic and instant.
// mu guards T so it is safe for concurrent use when workerWaitWithWatchdog runs
// waitDone (which advances via tick) and the watchdog (which reads via Now)
// in parallel goroutines.
type ManualClock struct {
	mu sync.Mutex
	T  time.Time
}

func (c *ManualClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.T
}

// TickAdvancing returns a tick func that advances the clock by d each poll, so a
// finite-deadline loop terminates without real sleeping.
func (c *ManualClock) TickAdvancing() func(context.Context, time.Duration) error {
	return func(ctx context.Context, d time.Duration) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c.mu.Lock()
		c.T = c.T.Add(d)
		c.mu.Unlock()
		return nil
	}
}
