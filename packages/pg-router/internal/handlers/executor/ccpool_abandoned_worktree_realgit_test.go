package executor

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/x/jsonllogger/jsonlloggertest"

	"github.com/phillipgreenii/pg-router/internal/handlers/ccpool"
	"github.com/phillipgreenii/pg-router/internal/handlers/dtest"
	"github.com/phillipgreenii/pg-router/internal/handlers/item"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
	"github.com/phillipgreenii/pg-router/internal/handlers/sharedrepo"
	"github.com/phillipgreenii/x/gitclient"
	"github.com/phillipgreenii/x/gitfixture"
)

// Real-git regression guards for the abandoned-worktree reclaim (pg2-w3usi),
// added by pg2-dicwc for its acceptance criterion "a pre-existing, dirty or
// live-session worktree is never removed by the reclaim path".
//
// ccpool_abandoned_worktree_test.go proves the same guards against
// dtest.NoopGitOpener, which records calls and never runs git. A recorder
// cannot show what git itself does with a dirty tree (a non-force
// `git worktree remove` refuses it) or that the pg-router/<bead> branch really
// survives, so here run()'s two early returns -- the ones that call
// reclaimAbandonedWorktree -- are driven against a REAL repository:
//
//   - the repository comes from x/gitfixture (hermetic by construction: a temp
//     root, a fixture HOME and an allowlisted git environment);
//   - the code under test reaches git through the real x/gitclient opener,
//     built with the fixture's own child-environment options;
//   - sessions stay on dtest.FakeCC (ccpool itself is not what is proven);
//   - every verdict reads the real worktree directory and real git state,
//     never a recorded call.
//
// Each scenario runs once per early return, so a call site that stops passing
// the "created here" fact (or that skips the guards) is caught on its own.

const (
	realGitBead   = "bead-1"
	realGitBranch = "pg-router/" + realGitBead
	// realGitExt is the per-attempt ExternalID the orchestrator would stamp.
	realGitExt = "pg-router-worker-" + realGitBead
)

// launchHookCC runs onLaunch inside CC.Ensure -- after the real worktree exists
// and before any session owns it -- then answers like the wrapped FakeCC, so an
// EnsureErr still fails the launch.
type launchHookCC struct {
	*dtest.FakeCC
	onLaunch func(cwd string)
}

func (c launchHookCC) Ensure(ctx context.Context, externalID, name, cwd string, env, meta map[string]string) error {
	err := c.FakeCC.Ensure(ctx, externalID, name, cwd, env, meta)
	if c.onLaunch != nil {
		c.onLaunch(cwd)
	}
	return err
}

// abandonPoint is one of the two early returns of run() that call
// reclaimAbandonedWorktree. cc scripts the session fake so the dispatch gives up
// there; onLaunch runs inside CC.Ensure, with the worktree path, while the
// worktree exists and no session owns it.
type abandonPoint struct {
	name string
	cc   func(onLaunch func(cwd string)) launchHookCC
}

var abandonPoints = []abandonPoint{
	{"session launch fails", func(onLaunch func(string)) launchHookCC {
		return launchHookCC{FakeCC: &dtest.FakeCC{EnsureErr: errors.New("ccpool new: did not reach ready")}, onLaunch: onLaunch}
	}},
	{"nudge not ingested", func(onLaunch func(string)) launchHookCC {
		return launchHookCC{FakeCC: &dtest.FakeCC{SendErr: ccpool.ErrPromptNotIngested}, onLaunch: onLaunch}
	}},
}

// launchSeen is what launchHook observed inside CC.Ensure.
type launchSeen struct {
	called        bool
	cwd           string
	dirExisted    bool
	branchExisted bool
}

type realGitHarness struct {
	t       *testing.T
	repo    *gitfixture.Repo
	gitOpts []gitclient.Option // the fixture's own child-environment options
	scratch string             // the test's own directory for everything built beside the repository
	wtDir   string             // Cfg.WorktreeDir, under scratch
	wt      string             // wtDir/<bead>: where run() puts this bead's worktree
	run     *ccpoolRun
	role    roles.Role

	atLaunch launchSeen
}

// The real-git tests share ONE fixture repository for the whole package (a
// fixture costs about half a second under load; see internal/sharedrepo), reset
// before each test. What a test creates beside the repository (worktrees, the
// path-isolation directory, a second repository's worktrees) lives under its own
// h.scratch directory.
var (
	sharedRealGit  sharedrepo.Shared
	sharedOtherGit sharedrepo.Shared
)

func initialCommit(ctx context.Context, r *gitfixture.Repo) error {
	_, err := r.Commit(ctx, "init", map[string]string{"tracked.txt": "committed\n"})
	return err
}

// sharedRepo returns one of the shared repositories, reset to its post-fixture
// state. A test that commits to the main checkout MUST build its own with
// gittest.New instead.
func sharedRepo(t *testing.T, s *sharedrepo.Shared, suite string) *gitfixture.Repo {
	t.Helper()
	repo, err := s.Get(context.Background(), suite, initialCommit)
	if err != nil {
		t.Fatalf("shared fixture repository: %v", err)
	}
	if err := sharedrepo.Reset(context.Background(), repo); err != nil {
		t.Fatalf("shared fixture repository reset: %v", err)
	}
	return repo
}

// newRealGitHarness takes the shared real repository (one commit, so HEAD
// resolves and the dirty cases have a committed file to modify) and builds a
// ccpoolRun whose git opener is the production shape, gitclient.New anchored at
// the requested directory, over the fixture's hermetic environment, ceilinged at
// the test's own scratch directory.
func newRealGitHarness(t *testing.T) *realGitHarness {
	t.Helper()
	repo := sharedRepo(t, &sharedRealGit, "executor-realgit")
	root := filepath.Dir(repo.Dir) // gitfixture layout: <root>/{repo,home,hooks}
	scratch, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := &realGitHarness{
		t:    t,
		repo: repo,
		gitOpts: []gitclient.Option{
			gitclient.WithHome(filepath.Join(root, "home")),
			gitclient.WithoutInherited("SSH_AUTH_SOCK"),
			gitclient.WithCeiling(scratch),
			gitclient.WithEnv("GIT_CONFIG_NOSYSTEM", "1"),
		},
		scratch: scratch,
		wtDir:   filepath.Join(scratch, "worktrees"),
	}
	h.wt = filepath.Join(h.wtDir, realGitBead)

	cfg := fastCfg()
	cfg.RepoRoot = repo.Dir
	cfg.WorktreeDir = h.wtDir
	bd := &dtest.ScriptBD{Show: map[string]string{realGitBead: `{"id":"` + realGitBead + `","status":"open","labels":[]}`}}
	h.role = workerRole(cfg)
	h.run = &ccpoolRun{deps: newExec(&dtest.FakeCC{}, bd, cfg).deps}
	h.run.deps.ExternalID = realGitExt
	h.run.deps.Git = &dtest.NoopGit{} // the watchdog's reset/clean seam; the early returns never reach it
	h.run.deps.GitOpener = h.open
	return h
}

func (h *realGitHarness) client(ctx context.Context, dir string) (*gitclient.Client, error) {
	return gitclient.New(ctx, dir, h.gitOpts...)
}

// open is a worktree.Opener returning a REAL gitclient. A nil *Client must not
// leak into the interface, so the error path returns an untyped nil.
func (h *realGitHarness) open(ctx context.Context, dir string) (gitclient.WorktreeManager, error) {
	c, err := h.client(ctx, dir)
	if err != nil {
		return nil, err
	}
	return c, nil
}

func (h *realGitHarness) dispatch(cc ccpool.Runner) error {
	h.t.Helper()
	h.run.deps.CC = cc
	_, err := h.run.run(h.t.Context(), DispatchContext{Role: h.role, Item: item.Item{ID: realGitBead}})
	return err
}

// launchHook returns the CC.Ensure hook for abandonPoint.cc. It records whether
// the real worktree and anchor branch exist at the moment the session would be
// launched, then runs act (if any) on the worktree.
func (h *realGitHarness) launchHook(act func(cwd string)) func(cwd string) {
	return func(cwd string) {
		h.atLaunch = launchSeen{called: true, cwd: cwd, dirExisted: h.dirPresent(), branchExisted: h.branchPresent()}
		if act != nil {
			act(cwd)
		}
	}
}

// wantLaunchedIntoRealWorktree fails unless the dispatch really had a worktree
// and its anchor branch in place when it was abandoned. Without it a "kept"
// verdict could pass for a dispatch that never got that far.
func (h *realGitHarness) wantLaunchedIntoRealWorktree() {
	h.t.Helper()
	if l := h.atLaunch; !l.called || l.cwd != h.wt || !l.dirExisted || !l.branchExisted {
		h.t.Fatalf("the dispatch must reach the session launch inside a real worktree at %s on branch %s; saw %+v", h.wt, realGitBranch, l)
	}
}

func (h *realGitHarness) dirPresent() bool {
	_, err := os.Stat(h.wt)
	return err == nil
}

func (h *realGitHarness) branchPresent() bool {
	h.t.Helper()
	ok, err := h.repo.Client.RefExists(h.t.Context(), "refs/heads/"+realGitBranch)
	if err != nil {
		h.t.Fatalf("git rev-parse refs/heads/%s: %v", realGitBranch, err)
	}
	return ok
}

func (h *realGitHarness) branchTip() string {
	h.t.Helper()
	out, err := h.repo.Client.Run(h.t.Context(), "rev-parse", "--verify", "refs/heads/"+realGitBranch)
	if err != nil {
		h.t.Fatalf("git rev-parse %s: %v", realGitBranch, err)
	}
	return strings.TrimSpace(string(out))
}

// registered reports whether git itself still lists the worktree, which a bare
// directory check cannot tell from a leftover directory.
func (h *realGitHarness) registered() bool {
	h.t.Helper()
	out, err := h.repo.Client.Run(h.t.Context(), "worktree", "list", "--porcelain")
	if err != nil {
		h.t.Fatalf("git worktree list: %v", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if line == "worktree "+h.wt {
			return true
		}
	}
	return false
}

func (h *realGitHarness) wantReclaimed() {
	h.t.Helper()
	if h.dirPresent() {
		h.t.Errorf("worktree directory %s must be removed", h.wt)
	}
	if h.registered() {
		h.t.Errorf("git must no longer list the worktree %s", h.wt)
	}
	if h.branchPresent() {
		h.t.Errorf("branch %s must be deleted", realGitBranch)
	}
}

func (h *realGitHarness) wantKept() {
	h.t.Helper()
	if !h.dirPresent() {
		h.t.Errorf("worktree directory %s must be kept", h.wt)
	}
	if !h.registered() {
		h.t.Errorf("git must still list the worktree %s", h.wt)
	}
	if !h.branchPresent() {
		h.t.Errorf("branch %s must be kept", realGitBranch)
	}
}

// captureRealGitLog redirects slog's default logger into the returned buffer
// until the test ends (the technique the other executor tests use).
func captureRealGitLog(t *testing.T) *jsonlloggertest.Buffer {
	t.Helper()
	lg, buf := jsonlloggertest.New(t)
	old := slog.Default()
	slog.SetDefault(lg)
	t.Cleanup(func() { slog.SetDefault(old) })
	return buf
}

func wantLogged(t *testing.T, logs *jsonlloggertest.Buffer, wants ...string) {
	t.Helper()
	out := logs.String()
	for _, w := range wants {
		if !strings.Contains(out, w) {
			t.Errorf("log must contain %q; got:\n%s", w, out)
		}
	}
}
