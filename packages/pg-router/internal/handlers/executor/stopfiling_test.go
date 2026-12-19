package executor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-failsig"
	"github.com/phillipgreenii/x/cmdrun"

	"github.com/phillipgreenii/pg-router/api/participant"
	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
	"github.com/phillipgreenii/pg-router/internal/handlers/dtest"
	"github.com/phillipgreenii/pg-router/internal/handlers/item"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
)

// The code-written stops of INV-CCH-46 (cases 2 to 6 of the executor): with the
// failure action support-request each files one request that blocks the work
// bead, and releases the claim only after the blocking edge reads back. The tests
// drive the real stop methods against a stateful fake bd that models the calls
// the filing primitive makes.

type sIssue struct {
	ID          string         `json:"id"`
	Title       string         `json:"title"`
	Status      string         `json:"status"`
	Type        string         `json:"issue_type"`
	Assignee    string         `json:"assignee"`
	Priority    int            `json:"priority"`
	Labels      []string       `json:"labels"`
	Metadata    map[string]any `json:"metadata,omitempty"`
	Description string         `json:"description"`
	Deps        []sDep         `json:"dependencies"`
	comments    []string
}

type sDep struct {
	ID             string `json:"id"`
	Status         string `json:"status"`
	DependencyType string `json:"dependency_type"`
}

// stopBD is a stateful bd: show, create (with its --deps edge), dep list/add,
// update (labels, status, assignee, metadata, claim guard), close, comment and
// config get. calls records every call in order.
type stopBD struct {
	mu     sync.Mutex
	issues map[string]*sIssue
	calls  []string
	next   int
	types  string
	// failCreate makes `create` fail (a failed filing).
	failCreate bool
}

func newStopBD(work sIssue) *stopBD {
	b := &stopBD{issues: map[string]*sIssue{}, types: "merge-request,support-request", next: 100}
	if work.Status == "" {
		work.Status = "open"
	}
	if work.Type == "" {
		work.Type = "task"
	}
	b.issues[work.ID] = &work
	return b
}

func (b *stopBD) idx(sub string) int {
	for i, c := range b.calls {
		if strings.Contains(c, sub) {
			return i
		}
	}
	return -1
}

func (b *stopBD) requests() []*sIssue {
	var out []*sIssue
	for _, i := range b.issues {
		if i.Type == "support-request" {
			out = append(out, i)
		}
	}
	return out
}

func flag(args []string, f string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == f {
			return args[i+1]
		}
	}
	return ""
}

func (b *stopBD) Run(_ context.Context, args ...string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, strings.Join(args, " "))
	wrap := func(v any) string { raw, _ := json.Marshal(map[string]any{"data": v}); return string(raw) }
	switch args[0] {
	case "config":
		return b.types, nil
	case "show":
		i, ok := b.issues[args[1]]
		if !ok {
			return "", &beads.ExitError{Code: 1, Stderr: "not found"}
		}
		c := *i
		c.Deps = nil
		for _, d := range i.Deps {
			d.Status = b.issues[d.ID].Status
			c.Deps = append(c.Deps, d)
		}
		return wrap([]*sIssue{&c}), nil
	case "dep":
		if args[1] == "list" {
			var rows []map[string]any
			for _, d := range b.issues[args[2]].Deps {
				t := b.issues[d.ID]
				rows = append(rows, map[string]any{"id": d.ID, "issue_type": t.Type, "status": t.Status, "dependency_type": d.DependencyType, "metadata": t.Metadata})
			}
			return wrap(rows), nil
		}
		w := b.issues[args[2]]
		w.Deps = append(w.Deps, sDep{ID: args[3], DependencyType: "blocks"})
		return "", nil
	case "create":
		if b.failCreate {
			return "", errors.New("bd down")
		}
		b.next++
		id := fmt.Sprintf("req-%d", b.next)
		var prio int
		_, _ = fmt.Sscan(flag(args, "--priority"), &prio)
		meta := map[string]any{}
		_ = json.Unmarshal([]byte(flag(args, "--metadata")), &meta)
		var labels []string
		if l := flag(args, "--labels"); l != "" {
			labels = strings.Split(l, ",")
		}
		b.issues[id] = &sIssue{
			ID: id, Type: flag(args, "--type"), Title: flag(args, "--title"), Status: "open",
			Description: flag(args, "--description"), Priority: prio, Labels: labels, Metadata: meta,
		}
		if target, ok := strings.CutPrefix(flag(args, "--deps"), "blocks:"); ok {
			b.issues[target].Deps = append(b.issues[target].Deps, sDep{ID: id, DependencyType: "blocks"})
		}
		return id + "\n", nil
	case "update":
		i := b.issues[args[1]]
		if strings.Contains(strings.Join(args, " "), "--if-assignee") {
			if i.Assignee != flag(args, "--if-assignee") || i.Status != flag(args, "--if-status") {
				return "", &beads.ExitError{Code: 13, Stderr: "guard stale"}
			}
		}
		for k := 2; k < len(args); k++ {
			switch a := args[k]; {
			case a == "--add-label":
				i.Labels = append(i.Labels, args[k+1])
			case a == "--remove-label":
				i.Labels = slices.DeleteFunc(i.Labels, func(l string) bool { return l == args[k+1] })
			case strings.HasPrefix(a, "--status="):
				i.Status = strings.TrimPrefix(a, "--status=")
			case a == "--assignee=":
				i.Assignee = ""
			case a == "--set-metadata":
				kv := strings.SplitN(args[k+1], "=", 2)
				if i.Metadata == nil {
					i.Metadata = map[string]any{}
				}
				i.Metadata[kv[0]] = kv[1]
			}
		}
		return "", nil
	case "close":
		b.issues[args[1]].Status = "closed"
		return "", nil
	case "comment":
		i := b.issues[args[1]]
		i.comments = append(i.comments, args[2])
		return "", nil
	}
	return "", fmt.Errorf("stopBD: unscripted call %v", args)
}

// stopRig is one stop test's setup.
type stopRig struct {
	r  *ccpoolRun
	d  DispatchContext
	bd *stopBD
}

const (
	stopBead    = "wk-1"
	stopSession = "pg-router-drain-wk-1"
	stopActor   = "pgii-pool__drain"
)

func newStopRig(t *testing.T, work sIssue, edit func(*roles.Role)) *stopRig {
	t.Helper()
	cfg := fastCfg()
	role := drainLikeRole("drain", cfg)
	role.CCPool.Actor = stopActor
	role.CCPool.OnFailure = roles.SupportRequest
	role.CCPool.RequestLabels = []string{"example-label"}
	if edit != nil {
		edit(&role)
	}
	work.ID = stopBead
	bd := newStopBD(work)
	clk := &dtest.ManualClock{T: time.Unix(0, 0)}
	cc := &dtest.FakeCC{}
	r := &ccpoolRun{deps: Deps{CC: cc, BD: bd, Cfg: cfg, Now: clk.Now, Tick: clk.TickAdvancing(), ExternalID: stopSession}}
	r.deps.ParkGit = parkGit{fail: true}
	r.deps.ParkRun = func(context.Context, cmdrun.Call) cmdrun.Result { return cmdrun.Result{Code: 1} }
	return &stopRig{r: r, d: DispatchContext{Role: role, Item: item.Item{ID: stopBead}}, bd: bd}
}

func claimed() sIssue {
	return sIssue{Status: "in_progress", Assignee: "dead-actor", Priority: 2, Title: "work"}
}

// onlyRequest returns the one support-request the stop filed.
func (g *stopRig) onlyRequest(t *testing.T) *sIssue {
	t.Helper()
	reqs := g.bd.requests()
	if len(reqs) != 1 {
		t.Fatalf("want exactly one support-request, got %d; calls=%v", len(reqs), g.bd.calls)
	}
	return reqs[0]
}

// blocks reports that the work bead has an open blocks edge on req.
func (g *stopRig) blocks(req *sIssue) bool {
	return slices.ContainsFunc(g.bd.issues[stopBead].Deps, func(d sDep) bool { return d.ID == req.ID && d.DependencyType == "blocks" })
}

func (g *stopRig) noStopLabels(t *testing.T) {
	t.Helper()
	for _, l := range g.bd.issues[stopBead].Labels {
		if l == "escalated" || l == "human" || l == "attention" {
			t.Errorf("the work bead must not carry %q; labels=%v", l, g.bd.issues[stopBead].Labels)
		}
	}
}

func (g *stopRig) released() bool {
	i := g.bd.issues[stopBead]
	return i.Status == "open" && i.Assignee == ""
}

func reqRefs(res participant.Report, verb participant.Verb) []participant.Ref {
	for _, a := range res.Actions {
		if a.Verb == verb {
			return a.Refs
		}
	}
	return nil
}

// Case 2: a death files a session-died request on the escalated rung, releases
// the claim after the read-back, writes no park note and no label on the bead.
func TestStopFiling_deathFilesThenReleases(t *testing.T) {
	g := newStopRig(t, claimed(), nil)
	err := g.r.failDead(context.Background(), g.d, stopSession, "session exited before completing")
	req := g.onlyRequest(t)
	if req.Metadata["stop_cause"] != "session-died" || req.Metadata["kind"] != "fault" || req.Metadata["stop_session"] != stopSession {
		t.Errorf("request metadata = %v", req.Metadata)
	}
	if !slices.Equal(req.Labels, []string{"escalated", "example-label"}) {
		t.Errorf("request labels = %v", req.Labels)
	}
	if !g.blocks(req) || !g.released() {
		t.Fatalf("the bead must be blocked by the request and released; bead=%+v", g.bd.issues[stopBead])
	}
	g.noStopLabels(t)
	create, readBack, release := g.bd.idx("create"), g.bd.idx("show "+req.ID), g.bd.idx("--status=open --assignee=")
	if create < 0 || readBack < create || release < readBack {
		t.Errorf("the release must follow the create and the read-back: create=%d readback=%d release=%d %v", create, readBack, release, g.bd.calls)
	}
	if !strings.Contains(g.bd.calls[release], "--if-assignee dead-actor --if-status in_progress") {
		t.Errorf("the release must be guarded by the observed holder: %s", g.bd.calls[release])
	}
	if len(g.bd.issues[stopBead].comments) != 0 {
		t.Errorf("the filing stop must not write the park note; comments=%q", g.bd.issues[stopBead].comments)
	}
	res := g.r.waitFailureResult(g.d.Role.CCPool, stopBead, err)
	if got := verbsOf(res); !slices.Equal(got, []participant.Verb{participant.Escalated, participant.Unclaimed}) {
		t.Fatalf("report verbs = %v", got)
	}
	refs := reqRefs(res, participant.Escalated)
	if len(refs) != 2 || refs[1].Type != "support-request" || refs[1].ID != req.ID {
		t.Errorf("the escalated action must carry the request id as a second reference; refs=%v", refs)
	}
}

// A death on a limit or an outage is exempt: it releases and files nothing.
func TestStopFiling_exemptDeathReleasesFilesNothing(t *testing.T) {
	g := newStopRig(t, claimed(), nil)
	g.r.captured = &failsig.Result{Signature: failsig.APIRateLimit}
	_ = g.r.failDead(context.Background(), g.d, stopSession, "session exited before completing")
	if n := len(g.bd.requests()); n != 0 {
		t.Errorf("an exempt death must file nothing, got %d", n)
	}
	if !g.released() {
		t.Errorf("an exempt death still releases the claim: %+v", g.bd.issues[stopBead])
	}
	g.noStopLabels(t)
}

// A failed release keeps death_release_failed semantics: the bead stays claimed
// and blocked, and the report claims no unclaim verb.
func TestStopFiling_deathReleaseFailsKeepsBlockedAndClaimed(t *testing.T) {
	w := claimed()
	g := newStopRig(t, w, nil)
	// The claim changes hands between the read-back and the release.
	g.r.deps.BD = &staleOnRelease{stopBD: g.bd}
	err := g.r.failDead(context.Background(), g.d, stopSession, "session exited before completing")
	req := g.onlyRequest(t)
	if !g.blocks(req) || g.released() {
		t.Fatalf("the bead must stay claimed and blocked; %+v", g.bd.issues[stopBead])
	}
	var sd *sessionDied
	if !errors.As(err, &sd) || sd.releaseErr == nil {
		t.Fatalf("the release failure must be carried; err=%v", err)
	}
	if res := g.r.waitFailureResult(g.d.Role.CCPool, stopBead, err); len(res.Actions) != 0 {
		t.Errorf("a release that did not land claims no verb; got %v", verbsOf(res))
	}
}

// staleOnRelease refuses a release update as bd's claim guard would.
type staleOnRelease struct{ *stopBD }

func (s *staleOnRelease) Run(ctx context.Context, args ...string) (string, error) {
	if args[0] == "update" && slices.Contains(args, "--status=open") {
		s.mu.Lock()
		s.calls = append(s.calls, strings.Join(args, " "))
		s.mu.Unlock()
		return "", &beads.ExitError{Code: 13, Stderr: "guard stale"}
	}
	return s.stopBD.Run(ctx, args...)
}

// A tracker without the type, or a failed create, keeps today's park note and the
// one-update label and release.
func TestStopFiling_deathDegradedKeepsParkNoteAndLabel(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*stopBD)
	}{
		{"type-unregistered", func(b *stopBD) { b.types = "merge-request" }},
		{"file-failed", func(b *stopBD) { b.failCreate = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newStopRig(t, claimed(), nil)
			tc.setup(g.bd)
			_ = g.r.failDead(context.Background(), g.d, stopSession, "session exited before completing")
			if n := len(g.bd.requests()); n != 0 {
				t.Errorf("no request may be left; got %d", n)
			}
			i := g.bd.issues[stopBead]
			if !slices.Contains(i.Labels, "human") || !g.released() {
				t.Errorf("degraded mode writes human and releases: %+v", i)
			}
			if len(i.comments) != 1 {
				t.Errorf("degraded mode writes the park note: %q", i.comments)
			}
			if g.bd.idx("--add-label human --remove-label escalated --status=open --assignee=") < 0 {
				t.Errorf("human and the release must be ONE update: %v", g.bd.calls)
			}
		})
	}
}

// A dispatched support-request is handed up one rung in one update, never given
// a request of its own.
func TestStopFiling_deathOnRequestHandsUpOneRung(t *testing.T) {
	for _, tc := range []struct {
		name       string
		labels     []string
		wantUpdate string
		wantLabels []string
	}{
		{"plain", nil, "update wk-1 --add-label escalated --status=open --assignee=", []string{"escalated"}},
		{"escalated", []string{"escalated"}, "update wk-1 --add-label human --add-label attention --remove-label escalated", []string{"human", "attention"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := claimed()
			w.Type, w.Labels = "support-request", tc.labels
			g := newStopRig(t, w, nil)
			_ = g.r.failDead(context.Background(), g.d, stopSession, "session exited before completing")
			if n := len(g.bd.requests()); n != 1 {
				t.Errorf("no new bead may be filed against a request; requests=%d", n)
			}
			if g.bd.idx(tc.wantUpdate) < 0 {
				t.Errorf("want one update %q; calls=%v", tc.wantUpdate, g.bd.calls)
			}
			got := slices.Clone(g.bd.issues[stopBead].Labels)
			slices.Sort(got)
			want := slices.Clone(tc.wantLabels)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("labels = %v, want %v", got, want)
			}
			if c := g.bd.issues[stopBead].comments; len(c) != 1 {
				t.Errorf("the stop is recorded as ONE comment; got %q", c)
			}
		})
	}
}

// Case 3: the wait bound passed with the session possibly alive: a request is
// filed and the claim is KEPT.
func TestStopFiling_waitBoundKeepsTheClaim(t *testing.T) {
	g := newStopRig(t, claimed(), nil)
	err := g.r.fail(context.Background(), g.d, "not complete within 1s")
	req := g.onlyRequest(t)
	if req.Metadata["stop_cause"] != "session-timeout" || !g.blocks(req) {
		t.Fatalf("request = %+v", req)
	}
	if g.released() || g.bd.issues[stopBead].Assignee != "dead-actor" {
		t.Errorf("a wait bound keeps the claim: %+v", g.bd.issues[stopBead])
	}
	g.noStopLabels(t)
	if !strings.HasPrefix(err.Error(), stopBead+": not complete within 1s") {
		t.Errorf("the failure text is unchanged: %v", err)
	}
	res := g.r.waitFailureResult(g.d.Role.CCPool, stopBead, err)
	if refs := reqRefs(res, participant.Escalated); len(refs) != 2 || refs[1].ID != req.ID {
		t.Errorf("report refs = %v", refs)
	}
}

// A dispatched support-request that hits the wait bound is handed up with its
// claim kept.
func TestStopFiling_waitBoundOnRequestHandsUpKeepingClaim(t *testing.T) {
	w := claimed()
	w.Type = "support-request"
	g := newStopRig(t, w, nil)
	_ = g.r.fail(context.Background(), g.d, "not complete within 1s")
	i := g.bd.issues[stopBead]
	if !slices.Contains(i.Labels, "escalated") || i.Status != "in_progress" || i.Assignee != "dead-actor" {
		t.Errorf("hand-up adds the label and releases nothing: %+v", i)
	}
}

// Case 5: the first unclaimed end writes a counter label only; the second files a
// request when the bead is still open and unassigned, and releases nothing.
func TestStopFiling_unclaimedEnd(t *testing.T) {
	open := sIssue{Priority: 1, Title: "work"}
	g := newStopRig(t, open, nil)
	err := g.r.unclaimedEndResult(context.Background(), g.d, stopSession)
	if n := len(g.bd.requests()); n != 0 || !slices.Contains(g.bd.issues[stopBead].Labels, unclaimedEndLabel) {
		t.Fatalf("the first end only counts: requests=%d labels=%v", n, g.bd.issues[stopBead].Labels)
	}
	var ue *unclaimedEnd
	if !errors.As(err, &ue) || ue.escalated {
		t.Fatalf("first end must not escalate: %v", err)
	}
	err = g.r.unclaimedEndResult(context.Background(), g.d, stopSession)
	req := g.onlyRequest(t)
	if req.Metadata["stop_cause"] != "unclaimed-end" || !g.blocks(req) {
		t.Fatalf("request = %+v", req)
	}
	g.noStopLabels(t)
	if g.bd.idx("--status=open --assignee=") >= 0 {
		t.Errorf("an unclaimed end holds no claim to release: %v", g.bd.calls)
	}
	if !errors.As(err, &ue) || !ue.escalated || ue.request != req.ID {
		t.Errorf("second end escalates with the request id: %+v", ue)
	}
	if got := verbsOf(g.r.waitFailureResult(g.d.Role.CCPool, stopBead, err)); !slices.Equal(got, []participant.Verb{participant.Escalated}) {
		t.Errorf("report verbs = %v", got)
	}
}

// Case 5 files only if the re-read shows the bead open and unassigned.
func TestStopFiling_unclaimedEndNotOpenUnassignedWritesNothing(t *testing.T) {
	w := sIssue{Status: "in_progress", Assignee: "someone", Labels: []string{unclaimedEndLabel}}
	g := newStopRig(t, w, nil)
	_ = g.r.unclaimedEndResult(context.Background(), g.d, stopSession)
	if n := len(g.bd.requests()); n != 0 {
		t.Errorf("must not file for a claimed bead; got %d", n)
	}
	for _, c := range g.bd.calls {
		if strings.HasPrefix(c, "update") || strings.HasPrefix(c, "create") {
			t.Errorf("nothing may be written: %v", g.bd.calls)
		}
	}
	// A dispatched support-request that is not open and unassigned writes nothing either.
	w.Type = "support-request"
	g2 := newStopRig(t, w, nil)
	_ = g2.r.unclaimedEndResult(context.Background(), g2.d, stopSession)
	for _, c := range g2.bd.calls {
		if strings.HasPrefix(c, "update") || strings.HasPrefix(c, "create") {
			t.Errorf("a dispatched request must be left alone: %v", g2.bd.calls)
		}
	}
}

// An exempt unclaimed end writes nothing, whatever the failure action.
func TestStopFiling_exemptUnclaimedEndWritesNothing(t *testing.T) {
	g := newStopRig(t, sIssue{Labels: []string{unclaimedEndLabel}}, nil)
	g.r.captured = &failsig.Result{Signature: failsig.APIAuth}
	_ = g.r.unclaimedEndResult(context.Background(), g.d, stopSession)
	for _, c := range g.bd.calls {
		if strings.HasPrefix(c, "update") || strings.HasPrefix(c, "create") || strings.HasPrefix(c, "comment") {
			t.Errorf("an exempt end writes nothing: %v", g.bd.calls)
		}
	}
}

// Case 6: the first external close decides the strike BEFORE the release and
// keeps its retry comment.
func TestStopFiling_firstEvictionStrikeBeforeRelease(t *testing.T) {
	g := newStopRig(t, claimed(), nil)
	err := g.r.evictedFiling(context.Background(), g.d, stopSession, "idle_ttl")
	if n := len(g.bd.requests()); n != 0 {
		t.Fatalf("the first close files nothing; got %d", n)
	}
	strike, release := g.bd.idx("--add-label pool-evicted"), g.bd.idx("--status=open --assignee=")
	if strike < 0 || release < strike {
		t.Errorf("the strike label must be written before the release: %v", g.bd.calls)
	}
	if c := g.bd.issues[stopBead].comments; len(c) != 1 || !strings.HasPrefix(c[0], "released: ccpool closed the session (idle_ttl)") {
		t.Errorf("the first close keeps its retry comment; got %q", c)
	}
	var ec *externallyClosed
	if !errors.As(err, &ec) || ec.escalated {
		t.Errorf("first close does not escalate: %v", err)
	}
}

// Case 6, second close: the request is filed, the claim is released after the
// read-back, the retry comment is not written, and the strike label stays.
func TestStopFiling_secondEvictionFilesThenReleases(t *testing.T) {
	w := claimed()
	w.Labels = []string{"pool-evicted"}
	g := newStopRig(t, w, nil)
	err := g.r.evictedFiling(context.Background(), g.d, stopSession, "cap_eviction")
	req := g.onlyRequest(t)
	if req.Metadata["stop_cause"] != "pool-eviction" || !g.blocks(req) || !g.released() {
		t.Fatalf("request=%+v bead=%+v", req, g.bd.issues[stopBead])
	}
	if !slices.Contains(g.bd.issues[stopBead].Labels, "pool-evicted") {
		t.Errorf("the strike label stays whatever the filing outcome: %v", g.bd.issues[stopBead].Labels)
	}
	g.noStopLabels(t)
	if len(g.bd.issues[stopBead].comments) != 0 {
		t.Errorf("the second close writes no retry comment on the filing stop: %q", g.bd.issues[stopBead].comments)
	}
	if create, release := g.bd.idx("create"), g.bd.idx("--status=open --assignee="); release < create {
		t.Errorf("no release before the filing: %v", g.bd.calls)
	}
	var ec *externallyClosed
	if !errors.As(err, &ec) || !ec.escalated || ec.request != req.ID {
		t.Errorf("escalated with the request id: %+v", ec)
	}
}

// Case 6 in degraded mode: human and the release are ONE guarded update, never a
// label after the release, and a stale guard writes neither.
func TestStopFiling_secondEvictionDegradedOneGuardedUpdate(t *testing.T) {
	w := claimed()
	w.Labels = []string{"pool-evicted"}
	g := newStopRig(t, w, nil)
	g.bd.types = "merge-request"
	_ = g.r.evictedFiling(context.Background(), g.d, stopSession, "idle_ttl")
	want := "update wk-1 --add-label human --remove-label escalated --status=open --assignee= --if-assignee dead-actor --if-status in_progress"
	if g.bd.idx(want) < 0 {
		t.Fatalf("want the single guarded update %q; calls=%v", want, g.bd.calls)
	}
	if g.bd.idx("--add-label human") != g.bd.idx("--status=open") {
		t.Errorf("the label and the release must be one update: %v", g.bd.calls)
	}

	// A stale guard (the claim changed hands) writes neither.
	g2 := newStopRig(t, w, nil)
	g2.bd.types = "merge-request"
	g2.bd.issues[stopBead].Assignee = "dead-actor"
	g2.r.deps.BD = &claimMovesBD{stopBD: g2.bd}
	_ = g2.r.evictedFiling(context.Background(), g2.d, stopSession, "idle_ttl")
	if slices.Contains(g2.bd.issues[stopBead].Labels, "human") {
		t.Errorf("a stale guard must not write the label: %+v", g2.bd.issues[stopBead])
	}
}

// claimMovesBD hands the claim to another actor just before a guarded update, as
// a race between the guard's read and the write would.
type claimMovesBD struct{ *stopBD }

func (c *claimMovesBD) Run(ctx context.Context, args ...string) (string, error) {
	if args[0] == "update" && slices.Contains(args, "--if-assignee") {
		c.mu.Lock()
		c.issues[stopBead].Assignee = "someone-else"
		c.mu.Unlock()
	}
	return c.stopBD.Run(ctx, args...)
}

// Case 4: the second consecutive stall closes the session first, files the
// request, then releases the role's own claim, with no park note.
func TestStopFiling_secondStallClosesThenFilesThenReleases(t *testing.T) {
	w := sIssue{Status: "in_progress", Assignee: stopActor, Labels: []string{drainStallLabel}, Priority: 2}
	g := newStopRig(t, w, nil)
	cc := g.r.deps.CC.(*dtest.FakeCC)
	st := &needsInputStall{bound: time.Minute, grace: time.Second}
	stop, err := g.r.stallClear(context.Background(), g.d, stopSession, g.d.Role.CCPool, 5*time.Minute, st,
		func() bool { return true }, func() error { return nil })
	if !stop {
		t.Fatal("the stall bound must end the dispatch")
	}
	if len(cc.Closed) != 1 {
		t.Fatalf("the session must be closed (first): %v", cc.Closed)
	}
	req := g.onlyRequest(t)
	if req.Metadata["stop_cause"] != "needs-input-stall" || !g.blocks(req) || !g.released() {
		t.Fatalf("request=%+v bead=%+v", req, g.bd.issues[stopBead])
	}
	g.noStopLabels(t)
	if len(g.bd.issues[stopBead].comments) != 0 {
		t.Errorf("no park note on the filing stop: %q", g.bd.issues[stopBead].comments)
	}
	var ns *needsInputStalled
	if !errors.As(err, &ns) || !ns.escalated || ns.request != req.ID {
		t.Errorf("stalled result = %+v", ns)
	}
}

// Case 4, first stall: unchanged (release, comment, counter label).
func TestStopFiling_firstStallUnchanged(t *testing.T) {
	g := newStopRig(t, sIssue{Status: "in_progress", Assignee: stopActor, Priority: 2}, nil)
	st := &needsInputStall{bound: time.Minute, grace: time.Second}
	_, _ = g.r.stallClear(context.Background(), g.d, stopSession, g.d.Role.CCPool, 5*time.Minute, st,
		func() bool { return true }, func() error { return nil })
	if n := len(g.bd.requests()); n != 0 {
		t.Errorf("the first stall files nothing; got %d", n)
	}
	i := g.bd.issues[stopBead]
	if !g.released() || !slices.Contains(i.Labels, drainStallLabel) || len(i.comments) != 1 || !strings.HasPrefix(i.comments[0], "released:") {
		t.Errorf("first stall writes the release, the comment and the counter: %+v", i)
	}
}

// A work bead that already carries a stop label gets today's write and no request.
func TestStopFiling_labeledWorkBeadKeepsTodaysWrite(t *testing.T) {
	w := claimed()
	w.Labels = []string{"escalated"}
	g := newStopRig(t, w, nil)
	_ = g.r.failDead(context.Background(), g.d, stopSession, "session exited before completing")
	if n := len(g.bd.requests()); n != 0 {
		t.Errorf("a labeled work bead gets no request; got %d", n)
	}
	if !slices.Contains(g.bd.issues[stopBead].Labels, "human") || !g.released() {
		t.Errorf("today's death write applies: %+v", g.bd.issues[stopBead])
	}
}

// Under any other failure action nothing is filed.
func TestStopFiling_otherActionsFileNothing(t *testing.T) {
	g := newStopRig(t, claimed(), func(r *roles.Role) { r.CCPool.OnFailure = roles.AddHuman })
	_ = g.r.failDead(context.Background(), g.d, stopSession, "session exited before completing")
	_ = g.r.fail(context.Background(), g.d, "not complete within 1s")
	if n := len(g.bd.requests()); n != 0 {
		t.Errorf("add-human files nothing; got %d", n)
	}
}
