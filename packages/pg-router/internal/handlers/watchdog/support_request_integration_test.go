//go:build integration

package watchdog

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
	"github.com/phillipgreenii/pg-router/internal/handlers/dtest"
)

// Real-bd tests of case 1, the budget stop at its threshold, in the handler's
// opt-in integration suite: the stop files ONE support-request that blocks the
// work bead and only then releases the claim. The fake-bd unit tests of
// terminal_filing_test.go model the calls; these run the real Watchdog.terminal
// against a REAL `bd` in a throwaway embedded store that registers the
// support-request type.

const srActor = "sr-worker-actor"

// srRec records every call's argv in order, then runs the real bd.
type srRec struct {
	inner beads.Runner
	mu    sync.Mutex
	calls []string
}

func (b *srRec) Run(ctx context.Context, args ...string) (string, error) {
	b.mu.Lock()
	b.calls = append(b.calls, strings.Join(args, " "))
	b.mu.Unlock()
	return b.inner.Run(ctx, args...)
}

func (b *srRec) idx(sub string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.IndexFunc(b.calls, func(c string) bool { return strings.Contains(c, sub) })
}

// srClaimed creates a work bead with a description that must never be copied,
// claims it as the worker and adds the labels.
func srClaimed(ctx context.Context, t *testing.T, r *beads.CLIRunner, labels ...string) string {
	t.Helper()
	out, err := r.Run(ctx, "create", "--title", "budget hard stop subject", "--priority", "2",
		"--description", "SECRET-DESCRIPTION-OF-THE-WORK-BEAD", "--silent")
	if err != nil {
		t.Fatalf("create: %v\n%s", err, out)
	}
	id := strings.TrimSpace(out)
	if out, err := r.Run(ctx, "update", id, "--claim"); err != nil {
		t.Fatalf("claim %s: %v\n%s", id, err, out)
	}
	for _, l := range labels {
		if out, err := r.Run(ctx, "update", id, "--add-label", l); err != nil {
			t.Fatalf("label %s: %v\n%s", l, err, out)
		}
	}
	return id
}

func srComments(ctx context.Context, t *testing.T, r beads.Runner, id string) []string {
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

func srFilingWD(bd beads.Runner, role string, threshold int) *Watchdog {
	wd := newEscWD(&stopBD{}, role, threshold)
	wd.BD = bd
	wd.FileRequests = true
	wd.RequestLabels = []string{"example-repo"}
	wd.RepoRoot = "/nonexistent-repo-root"
	return wd
}

// Case 1: the stop below the threshold keeps its comments and files nothing; the
// stop at the threshold files ONE request on the escalated rung that blocks the
// work bead, releases the claim only after the read-back, and writes NONE of the
// comments on the work bead. The budget-stop label is still added by each stop.
func TestTerminal_RealBD_ThresholdFilesSupportRequest(t *testing.T) {
	ctx, r := dtest.NewRealBDWithRequestType(t, srActor)
	id := srClaimed(ctx, t, r)
	rec := &srRec{inner: r}

	// First stop (below the threshold of 2).
	wd := srFilingWD(rec, "worker", 2)
	wd.terminal(ctx, "s0", id, stopBE("worker"))
	first, err := beads.ShowObj(ctx, r, id)
	if err != nil {
		t.Fatal(err)
	}
	if first.Status != "open" || first.Assignee != "" || first.HasOpenBlocker() || !first.HasLabel("budget-stop:s0") {
		t.Fatalf("the first stop only counts and releases: status=%q assignee=%q labels=%v deps=%+v", first.Status, first.Assignee, first.Labels, first.Dependencies)
	}
	earlier := srComments(ctx, t, r, id)
	if len(earlier) == 0 {
		t.Fatalf("the stop below the threshold keeps its comments")
	}
	// A re-dispatch claims the bead again.
	if out, err := r.Run(ctx, "update", id, "--claim"); err != nil {
		t.Fatalf("re-claim: %v\n%s", err, out)
	}

	// Second stop, at the threshold, with an event log.
	wd = srFilingWD(rec, "worker", 2)
	recs := withLog(t, wd)
	wd.terminal(ctx, "s1", id, stopBE("worker"))

	h, err := beads.StopRequests(ctx, r, id, beads.CauseBudgetStop)
	if err != nil || h.Open == nil {
		t.Fatalf("the threshold stop must file an open budget-stop request: %+v %v", h, err)
	}
	req, err := beads.ShowObj(ctx, r, h.Open.ID)
	if err != nil {
		t.Fatal(err)
	}
	labels := slices.Clone(req.Labels)
	slices.Sort(labels)
	if req.Type != beads.RequestType || req.MetaString(beads.MetaKind) != "fault" ||
		req.MetaString(beads.MetaStopSession) != "s1" || !slices.Equal(labels, []string{"escalated", "example-repo"}) {
		t.Errorf("request type=%q labels=%v metadata=%v", req.Type, req.Labels, req.Metadata)
	}
	if strings.Contains(req.Description, "SECRET-DESCRIPTION") {
		t.Errorf("the body copied the work bead's description")
	}

	w, err := beads.ShowObj(ctx, r, id)
	if err != nil {
		t.Fatal(err)
	}
	if w.Status != "open" || w.Assignee != "" || !w.HasOpenBlocker() {
		t.Errorf("released and blocked expected: status=%q assignee=%q deps=%+v", w.Status, w.Assignee, w.Dependencies)
	}
	for _, l := range []string{"escalated", "human", "attention"} {
		if w.HasLabel(l) {
			t.Errorf("the work bead must not carry %q: %v", l, w.Labels)
		}
	}
	if !w.HasLabel("budget-stop:s0") || !w.HasLabel("budget-stop:s1") {
		t.Errorf("each stop still adds its budget-stop label: %v", w.Labels)
	}
	if after := srComments(ctx, t, r, id); len(after) != len(earlier) {
		t.Errorf("the filing stop writes none of its comments on the bead: before %q after %q", earlier, after)
	}
	// The release (the second one) follows the create and the read-back.
	create := rec.idx("create ")
	readBack := rec.idx("show " + req.ID)
	if create < 0 || readBack < create {
		t.Fatalf("create=%d readback=%d\n%v", create, readBack, rec.calls)
	}
	lastRelease := -1
	for i, c := range rec.calls {
		if strings.Contains(c, "update "+id+" --status=open --assignee=") {
			lastRelease = i
		}
	}
	if lastRelease < readBack {
		t.Errorf("the release must follow the read-back: readback=%d release=%d\n%v", readBack, lastRelease, rec.calls)
	}
	rs := recs()
	if f := recOf(rs, "budget_escalation"); f == nil || f["support_request"] != req.ID || f["rung"] != "escalated" {
		t.Errorf("budget_escalation = %v", f)
	}
	if f := recOf(rs, beads.EventFiled); f == nil || f["cause"] != "budget-stop" || f["support_request"] != req.ID {
		t.Errorf("support_request_filed = %v", f)
	}
}

// A triage role's stop on a work bead that already carries escalated (and
// needs-split-review): today's write, nothing filed, one labeled-work-bead record.
func TestTerminal_RealBD_TriageStopOnLabeledWorkBead(t *testing.T) {
	ctx, r := dtest.NewRealBDWithRequestType(t, srActor)
	id := srClaimed(ctx, t, r, "escalated", "needs-split-review")
	wd := srFilingWD(r, "split-triage", 1)
	recs := withLog(t, wd)
	wd.terminal(ctx, "s", id, stopBE("split-triage"))

	w, err := beads.ShowObj(ctx, r, id)
	if err != nil {
		t.Fatal(err)
	}
	if !w.HasLabel("human") || !w.HasLabel("attention") || w.HasLabel("escalated") || w.HasLabel("needs-split-review") {
		t.Errorf("today's hand-to-human write expected: %v", w.Labels)
	}
	if w.Status != "open" || w.Assignee != "" || w.HasOpenBlocker() {
		t.Errorf("claim released as today, nothing blocking: status=%q assignee=%q deps=%+v", w.Status, w.Assignee, w.Dependencies)
	}
	all, err := beads.List(ctx, r, "--all", "--limit", "0")
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range all {
		if i.Type == beads.RequestType {
			t.Errorf("a labeled work bead gets no request; found %s", i.ID)
		}
	}
	if f := recOf(recs(), "support_request_skipped"); f == nil || f["reason"] != "labeled-work-bead" || f["cause"] != "budget-stop" {
		t.Errorf("skipped record = %v", f)
	}
	texts := strings.Join(srComments(ctx, t, r, id), "\n")
	for _, want := range []string{"interrupted — budget", "budget stop 1 of 1"} {
		if !strings.Contains(texts, want) {
			t.Errorf("today's comment %q is written; comments:\n%s", want, texts)
		}
	}
}
