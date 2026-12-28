//go:build integration

package executor

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
	"github.com/phillipgreenii/pg-router/internal/handlers/ccpool"
	"github.com/phillipgreenii/pg-router/internal/handlers/config"
	"github.com/phillipgreenii/pg-router/internal/handlers/dtest"
	"github.com/phillipgreenii/pg-router/internal/handlers/gitenv"
	"github.com/phillipgreenii/pg-router/internal/handlers/item"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
	"github.com/phillipgreenii/x/cmdrun"
)

// Real-bd tests of the executor's code-written stops (cases 2 to 6): with the
// failure action support-request each stop files one request that blocks the
// work bead and releases the claim only after the edge reads back. The fake bd
// of stopfiling_test.go models the calls; these run the same stop methods
// against a REAL `bd` in a throwaway embedded store with the support-request
// type registered, and a real git checkout for the work evidence. In the opt-in
// integration suite, not the unit gate.

const (
	srWorkerActor  = "pgii-pool__worker"
	srHandlerActor = "pgii-pool__drain"
	srSession      = "pg-router-drain-sr"
)

// srRecordingBD records every call's argv in order, then runs the real bd.
type srRecordingBD struct {
	inner beads.Runner
	mu    sync.Mutex
	calls []string
}

func (b *srRecordingBD) Run(ctx context.Context, args ...string) (string, error) {
	b.mu.Lock()
	b.calls = append(b.calls, strings.Join(args, " "))
	b.mu.Unlock()
	return b.inner.Run(ctx, args...)
}

func (b *srRecordingBD) idx(sub string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.IndexFunc(b.calls, func(c string) bool { return strings.Contains(c, sub) })
}

func srGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	call := gitenv.Call(dir, args...)
	call.Env = append(call.Env, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test")
	if res := cmdrun.Exec(context.Background(), call); !res.OK() {
		t.Fatalf("git %v: %v: %v\n%s%s", args, res.StartErr, gitenv.ResultErr(res), res.Stdout, res.Stderr)
	}
}

// srDrainRepo creates a private git repository with the bead's drain worktree
// (branch drain/<id>) holding two commits, and returns the repo root and the
// worktree path.
func srDrainRepo(t *testing.T, id string) (repo, wt string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo = filepath.Join(root, "repo")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	srGit(t, repo, "init", "-q", "-b", "main")
	srGit(t, repo, "commit", "-q", "--allow-empty", "-m", "base")
	wt = filepath.Join(repo, ".worktrees", id)
	srGit(t, repo, "worktree", "add", "-q", "-b", "drain/"+id, wt)
	srGit(t, wt, "commit", "-q", "--allow-empty", "-m", "first commit subject")
	srGit(t, wt, "commit", "-q", "--allow-empty", "-m", "second commit subject")
	return repo, wt
}

// srBead creates a work bead (a description that must never be copied) and
// returns its id; claimBy, when set, claims it under that actor.
func srBead(ctx context.Context, t *testing.T, r *beads.CLIRunner, claimBy string, labels ...string) string {
	t.Helper()
	out, err := r.Run(ctx, "create", "--title", "work bead", "--priority", "2",
		"--description", "SECRET-DESCRIPTION-OF-THE-WORK-BEAD", "--silent")
	if err != nil {
		t.Fatalf("create: %v\n%s", err, out)
	}
	id := strings.TrimSpace(out)
	if claimBy != "" {
		who := &beads.CLIRunner{Dir: r.Dir, Env: r.Env, Actor: claimBy}
		if out, err := who.Run(ctx, "update", id, "--claim"); err != nil {
			t.Fatalf("claim: %v\n%s", err, out)
		}
	}
	for _, l := range labels {
		if out, err := r.Run(ctx, "update", id, "--add-label", l); err != nil {
			t.Fatalf("label %s: %v\n%s", l, err, out)
		}
	}
	return id
}

// srRole is a drain role whose failure action is support-request.
func srRole(cfg config.Config) roles.Role {
	role := drainLikeRole("drain", cfg)
	role.CCPool.Actor = srHandlerActor
	role.CCPool.OnFailure = roles.SupportRequest
	role.CCPool.RequestLabels = []string{"example-label"}
	return role
}

func srShow(ctx context.Context, t *testing.T, r beads.Runner, id string) beads.Issue {
	t.Helper()
	iss, err := beads.ShowObj(ctx, r, id)
	if err != nil {
		t.Fatalf("show %s: %v", id, err)
	}
	return iss
}

// srRequestOf returns the one open support-request of the cause among the
// bead's blockers.
func srRequestOf(ctx context.Context, t *testing.T, r beads.Runner, bead string, cause beads.StopCause) beads.Issue {
	t.Helper()
	h, err := beads.StopRequests(ctx, r, bead, cause)
	if err != nil {
		t.Fatalf("list blockers of %s: %v", bead, err)
	}
	if h.Open == nil {
		t.Fatalf("%s has no open %s request among its blockers", bead, cause)
	}
	return srShow(ctx, t, r, h.Open.ID)
}

func srNoStopLabels(t *testing.T, iss beads.Issue) {
	t.Helper()
	for _, l := range []string{"escalated", "human", "attention"} {
		if iss.HasLabel(l) {
			t.Errorf("the work bead must not carry %q; labels=%v", l, iss.Labels)
		}
	}
}

func srReadyHas(ctx context.Context, t *testing.T, r beads.Runner, id string) bool {
	t.Helper()
	got, err := beads.Ready(ctx, r)
	if err != nil {
		t.Fatalf("ready: %v", err)
	}
	return slices.ContainsFunc(got, func(i beads.Issue) bool { return i.ID == id })
}

// srStopRig is a ccpoolRun over a real bd for the stop methods called directly.
func srStopRig(t *testing.T, bd beads.Runner, repo string) (*ccpoolRun, DispatchContext, *dtest.FakeCC) {
	t.Helper()
	cfg := fastCfg()
	cfg.RepoRoot = repo
	role := srRole(cfg)
	clk := &dtest.ManualClock{T: time.Unix(0, 0)}
	cc := &dtest.FakeCC{}
	r := &ccpoolRun{deps: Deps{CC: cc, BD: bd, Cfg: cfg, Now: clk.Now, Tick: clk.TickAdvancing(), ExternalID: srSession}}
	return r, DispatchContext{Role: role}, cc
}

// Case 2: a death files a session-died request carrying the work evidence read
// from a real checkout, releases the claim after the read-back,
// and writes no park note and no label on the bead.
func TestPark_RealBD_DeathFilesSupportRequest(t *testing.T) {
	ctx, handler := dtest.NewRealBDWithRequestType(t, srHandlerActor)
	id := srBead(ctx, t, handler, srHandlerActor)
	repo, wt := srDrainRepo(t, id)

	cfg := fastCfg()
	cfg.RepoRoot = repo
	role := srRole(cfg)
	name := "pg-router-worker-" + id
	dead := ccpool.Session{ExternalID: name, Live: false, State: ccpool.StateErrored, CloseReason: "handler"}
	cc := &dtest.FakeCC{ListSeq: [][]ccpool.Session{{dead}, {dead}, {dead}}}
	rec := &srRecordingBD{inner: handler}
	clk := &dtest.ManualClock{T: time.Unix(0, 0)}
	e := &ccpoolRun{deps: Deps{CC: cc, BD: rec, Cfg: cfg, Now: clk.Now, Tick: clk.TickAdvancing()}}

	werr := e.waitDone(ctx, nil, DispatchContext{Role: role, Item: item.Item{ID: id}}, name)
	if !errors.Is(werr, ErrSessionDied) {
		t.Fatalf("want ErrSessionDied, got %v", werr)
	}

	w := srShow(ctx, t, handler, id)
	if w.Status != "open" || w.Assignee != "" {
		t.Errorf("the claim must be released: status=%q assignee=%q", w.Status, w.Assignee)
	}
	srNoStopLabels(t, w)
	if !w.HasOpenBlocker() {
		t.Errorf("the work bead must be blocked by the request: %+v", w.Dependencies)
	}
	if texts := commentTextsOf(ctx, t, handler, id); len(texts) != 0 {
		t.Errorf("the filing stop writes no park note on the work bead; comments=%q", texts)
	}
	req := srRequestOf(ctx, t, handler, id, beads.CauseSessionDied)
	if req.Type != beads.RequestType || req.MetaString(beads.MetaKind) != "fault" ||
		req.MetaString(beads.MetaFiledBy) != beads.FiledByHandler || req.MetaString(beads.MetaStopSession) != name {
		t.Errorf("request type/metadata = %q %v", req.Type, req.Metadata)
	}
	labels := slices.Clone(req.Labels)
	slices.Sort(labels)
	if !slices.Equal(labels, []string{"escalated", "example-label"}) {
		t.Errorf("request labels = %v", labels)
	}
	// The real checkout is in the body: path, branch, the commits ahead and
	// their subjects, so a responder needs no checkout.
	for _, want := range []string{wt, "branch drain/", "2 commit(s) ahead of main", "first commit subject", "second commit subject", "close reason: handler", "failure signature: session-errored"} {
		if !strings.Contains(req.Description, want) {
			t.Errorf("the request body must contain %q:\n%s", want, req.Description)
		}
	}
	if strings.Contains(req.Description, "SECRET-DESCRIPTION") {
		t.Errorf("the body copied the work bead's description")
	}
	// Order: create, then both read-backs, then the guarded release.
	create, readBack, release := rec.idx("create "), rec.idx("show "+req.ID), rec.idx("--status=open --assignee=")
	if create < 0 || readBack < create || release < readBack {
		t.Errorf("the release must follow the create and the read-back: create=%d readback=%d release=%d\n%v", create, readBack, release, rec.calls)
	}
	if srReadyHas(ctx, t, handler, id) {
		t.Errorf("the released work bead is blocked and must stay out of bd ready")
	}
}

// Case 4: the second consecutive stall closes the session, files a
// needs-input-stall request and then releases the role's own claim, with no park
// note and no label on the work bead.
func TestPark_RealBD_SecondStallFilesSupportRequest(t *testing.T) {
	ctx, r := dtest.NewRealBDWithRequestType(t, relActor)
	id := srBead(ctx, t, r, relActor, drainStallLabel)
	repo, wt := srDrainRepo(t, id)

	role := releaseRole(config.Default())
	role.CCPool.OnFailure = roles.SupportRequest
	role.CCPool.RequestLabels = []string{"example-label"}
	rig := newStallRig(t, role, func(c *config.Config) {
		c.RepoRoot = repo
		// A coarse injected poll keeps the 17 simulated minutes to ~20 real bd reads.
		c.PollInterval = time.Minute
	})
	rig.e.deps.BD = r
	rig.d.Item.ID = id
	in := stallT0.Add(time.Minute)
	rig.lastWrite = in.Add(-5 * time.Second)
	rig.cc.script = needsInputBetween(in, time.Time{})

	werr := rig.run(stallT0.Add(3 * time.Hour))
	if !errors.Is(werr, ErrNeedsInputStalled) {
		t.Fatalf("want ErrNeedsInputStalled, got %v", werr)
	}
	ns := mustStalled(t, werr)
	req := srRequestOf(ctx, t, r, id, beads.CauseNeedsInputStall)
	if !ns.escalated || ns.request != req.ID {
		t.Errorf("the stalled result must carry the request: %+v want %s", ns, req.ID)
	}
	w := srShow(ctx, t, r, id)
	if w.Status != "open" || w.Assignee != "" || !w.HasOpenBlocker() {
		t.Errorf("released and blocked expected: status=%q assignee=%q deps=%+v", w.Status, w.Assignee, w.Dependencies)
	}
	srNoStopLabels(t, w)
	if texts := commentTextsOf(ctx, t, r, id); len(texts) != 0 {
		t.Errorf("no park note on the filing stop; comments=%q", texts)
	}
	if req.MetaString(beads.MetaStopCause) != "needs-input-stall" || req.Type != beads.RequestType {
		t.Errorf("request = %q %v", req.Type, req.Metadata)
	}
	for _, want := range []string{wt, "2 commit(s) ahead of main", "first commit subject"} {
		if !strings.Contains(req.Description, want) {
			t.Errorf("the request body must contain %q:\n%s", want, req.Description)
		}
	}
	if _, ok := rig.cc.firstCall("close"); !ok {
		t.Errorf("the stalled session must be closed; calls=%v", rig.cc.callNames())
	}
}

// commentTextsOf reads the bead's comments back through the real bd.
func commentTextsOf(ctx context.Context, t *testing.T, r beads.Runner, id string) []string {
	t.Helper()
	out, err := r.Run(ctx, "comments", id, "--json")
	if err != nil {
		t.Fatalf("bd comments: %v\n%s", err, out)
	}
	var env struct {
		Data []struct {
			Text string `json:"text"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("decode comments: %v\n%s", err, out)
	}
	var texts []string
	for _, c := range env.Data {
		texts = append(texts, c.Text)
	}
	return texts
}

// Case 3: the wait bound passed with the session possibly alive: the request is
// filed and the claim is KEPT, so the bead is in_progress and blocked.
func TestStop_RealBD_WaitBoundKeepsClaim(t *testing.T) {
	ctx, r := dtest.NewRealBDWithRequestType(t, srHandlerActor)
	id := srBead(ctx, t, r, srHandlerActor)
	g, d, _ := srStopRig(t, r, "/nonexistent-repo")
	d.Item.ID = id

	err := g.fail(ctx, d, "not complete within 1s")
	if err == nil || !strings.HasPrefix(err.Error(), id+": not complete within 1s") {
		t.Errorf("the failure text is unchanged: %v", err)
	}
	req := srRequestOf(ctx, t, r, id, beads.CauseSessionTimeout)
	w := srShow(ctx, t, r, id)
	if w.Status != "in_progress" || w.Assignee != srHandlerActor {
		t.Errorf("a wait bound keeps the claim: status=%q assignee=%q", w.Status, w.Assignee)
	}
	if !w.HasOpenBlocker() {
		t.Errorf("the claimed bead must be blocked by %s: %+v", req.ID, w.Dependencies)
	}
	srNoStopLabels(t, w)
	if req.MetaString(beads.MetaStopCause) != "session-timeout" {
		t.Errorf("request metadata = %v", req.Metadata)
	}
}

// Case 5: the first unclaimed end writes a counter label only; the second files a
// request for the still open, unassigned bead and releases nothing.
func TestStop_RealBD_SecondUnclaimedEnd(t *testing.T) {
	ctx, r := dtest.NewRealBDWithRequestType(t, srHandlerActor)
	id := srBead(ctx, t, r, "")
	g, d, _ := srStopRig(t, r, "/nonexistent-repo")
	d.Item.ID = id

	err := g.unclaimedEndResult(ctx, d, srSession)
	var ue *unclaimedEnd
	if !errors.As(err, &ue) || ue.escalated || ue.request != "" {
		t.Fatalf("the first end only counts: %v", err)
	}
	if w := srShow(ctx, t, r, id); !w.HasLabel(unclaimedEndLabel) || w.HasOpenBlocker() {
		t.Fatalf("the first end writes the counter label alone: labels=%v deps=%+v", w.Labels, w.Dependencies)
	}

	err = g.unclaimedEndResult(ctx, d, srSession)
	if !errors.As(err, &ue) || !ue.escalated || ue.request == "" {
		t.Fatalf("the second end must file: %v", err)
	}
	req := srRequestOf(ctx, t, r, id, beads.CauseUnclaimedEnd)
	if req.ID != ue.request {
		t.Errorf("the result names %s, the blocker is %s", ue.request, req.ID)
	}
	w := srShow(ctx, t, r, id)
	if w.Status != "open" || w.Assignee != "" || !w.HasOpenBlocker() {
		t.Errorf("an unclaimed end holds no claim: status=%q assignee=%q deps=%+v", w.Status, w.Assignee, w.Dependencies)
	}
	srNoStopLabels(t, w)
	if srReadyHas(ctx, t, r, id) {
		t.Errorf("the blocked bead must stay out of bd ready")
	}
}

// Case 6, second close: the request and its edge exist, and were read back,
// BEFORE the claim is released; the strike label stays and no stop label is
// written on the work bead.
func TestStop_RealBD_SecondEvictionEdgeBeforeRelease(t *testing.T) {
	ctx, handler := dtest.NewRealBDWithRequestType(t, srHandlerActor)
	id := srBead(ctx, t, handler, srWorkerActor, "pool-evicted")
	rec := &srRecordingBD{inner: handler}
	g, d, _ := srStopRig(t, rec, "/nonexistent-repo")
	d.Item.ID = id

	err := g.evictedFiling(ctx, d, srSession, "cap_eviction")
	var ec *externallyClosed
	if !errors.As(err, &ec) || !ec.escalated || ec.releaseErr != nil {
		t.Fatalf("the second close escalates with a release that landed: %+v", ec)
	}
	req := srRequestOf(ctx, t, handler, id, beads.CausePoolEviction)
	if ec.request != req.ID {
		t.Errorf("the result names %s, the blocker is %s", ec.request, req.ID)
	}
	create, readBack, release := rec.idx("create "), rec.idx("show "+req.ID), rec.idx("--status=open --assignee=")
	if create < 0 || readBack < create || release < readBack {
		t.Errorf("no release before the verified edge: create=%d readback=%d release=%d\n%v", create, readBack, release, rec.calls)
	}
	w := srShow(ctx, t, handler, id)
	if w.Status != "open" || w.Assignee != "" || !w.HasOpenBlocker() {
		t.Errorf("released and blocked expected: status=%q assignee=%q deps=%+v", w.Status, w.Assignee, w.Dependencies)
	}
	if !w.HasLabel("pool-evicted") {
		t.Errorf("the strike label stays: %v", w.Labels)
	}
	srNoStopLabels(t, w)
	if texts := commentTextsOf(ctx, t, handler, id); len(texts) != 0 {
		t.Errorf("the second close writes no retry comment; comments=%q", texts)
	}
}

// A close-or-handback drain session that lost the claim race to a live peer
// goes idle: the peer's claim, the bead's status and its blockers stay as they
// were and no support-request is filed. The winner's actor derives from its own
// Claude session id, so it is neither the role's actor nor this session's.
func TestStop_RealBD_LostClaimRaceWritesNothing(t *testing.T) {
	const (
		winnerActor = "adc44e1d-0000-4000-8000-000000000000-drain"
		loserSID    = "b8eaadb6-1111-4111-8111-111111111111"
	)
	ctx, handler := dtest.NewRealBDWithRequestType(t, srHandlerActor)
	id := srBead(ctx, t, handler, winnerActor)

	cfg := fastCfg()
	role := srRole(cfg)
	role.CCPool.Completion = roles.CloseOrHandback
	name := "pg-router-worker-" + id
	idle := ccpool.Session{ExternalID: name, Live: true, State: ccpool.StateIdle, ClaudeSessionID: loserSID}
	cc := &dtest.FakeCC{ListSeq: [][]ccpool.Session{{idle}, {idle}, {idle}}}
	rec := &srRecordingBD{inner: handler}
	clk := &dtest.ManualClock{T: time.Unix(0, 0)}
	e := &ccpoolRun{deps: Deps{CC: cc, BD: rec, Cfg: cfg, Now: clk.Now, Tick: clk.TickAdvancing()}}

	werr := e.waitDone(ctx, nil, DispatchContext{Role: role, Item: item.Item{ID: id}}, name)
	if !errors.Is(werr, ErrPeerHeld) {
		t.Fatalf("want ErrPeerHeld, got %v", werr)
	}
	w := srShow(ctx, t, handler, id)
	if w.Status != "in_progress" || w.Assignee != winnerActor {
		t.Errorf("the winner's claim must be untouched: status=%q assignee=%q", w.Status, w.Assignee)
	}
	if w.HasOpenBlocker() {
		t.Errorf("no support-request may block the winner's bead: %+v", w.Dependencies)
	}
	srNoStopLabels(t, w)
	if i := rec.idx("update "); i >= 0 {
		t.Errorf("the loser wrote to the bead: %v", rec.calls)
	}
	if i := rec.idx("create "); i >= 0 {
		t.Errorf("the loser filed something: %v", rec.calls)
	}
}
