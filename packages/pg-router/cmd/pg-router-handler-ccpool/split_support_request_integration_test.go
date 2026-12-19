//go:build integration

package main

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
	"github.com/phillipgreenii/pg-router/internal/handlers/dtest"
	"github.com/phillipgreenii/pg-router/internal/handlers/executor"
)

// Real-bd tests of case 7, the split triager's two stops, in the handler's
// opt-in integration suite: `split unsplittable` and the fail-safe of `split
// apply` each file ONE support-request on the operator rung that blocks the
// parent, release the claim after the read-back and remove needs-split-review
// LAST (the completion signal). The unit tests drive a fake bd; these run the
// real verbs against a REAL `bd` in a throwaway embedded store that registers
// the support-request type.

// srSplitRunner forwards every call to the real runner, remembers the argv of
// each, and fails the n-th child create (a create with --type=task) when
// failChildCreate is n > 0.
type srSplitRunner struct {
	inner           beads.Runner
	calls           [][]string
	failChildCreate int
	childCreates    int
}

func (r *srSplitRunner) Run(ctx context.Context, args ...string) (string, error) {
	r.calls = append(r.calls, slices.Clone(args))
	if args[0] == "create" && slices.Contains(args, "--type=task") {
		r.childCreates++
		if r.failChildCreate > 0 && r.childCreates == r.failChildCreate {
			return "", errors.New("injected bd failure on the child create")
		}
	}
	return r.inner.Run(ctx, args...)
}

func (r *srSplitRunner) lastWrite(t *testing.T) string {
	t.Helper()
	for i := len(r.calls) - 1; i >= 0; i-- {
		a := r.calls[i]
		if a[0] == "show" || (a[0] == "dep" && len(a) > 1 && a[1] == "list") || a[0] == "config" {
			continue
		}
		return strings.Join(a, " ")
	}
	t.Fatal("no write call recorded")
	return ""
}

func srSplitEnv(t *testing.T) {
	t.Helper()
	t.Setenv(executor.EnvFileRequests, "1")
	t.Setenv("PG_ROUTER_ROLE", "split-triage")
	t.Setenv(executor.EnvSession, "split-sess-1")
	t.Setenv(executor.EnvRequestLabels, "example-label")
	t.Setenv(executor.EnvStateDir, "")
}

func srSplitParent(ctx context.Context, t *testing.T, r *beads.CLIRunner) string {
	t.Helper()
	out, err := r.Run(ctx, "create", "--title", "needs a split", "--priority", "2",
		"--description", "SECRET-DESCRIPTION-OF-THE-WORK-BEAD",
		"-l", "needs-split-review", "-l", "budget-stop:old-session", "-l", "area-x", "--silent")
	if err != nil {
		t.Fatalf("create parent: %v\n%s", err, out)
	}
	id := strings.TrimSpace(out)
	if out, err := r.Run(ctx, "update", id, "--claim"); err != nil {
		t.Fatalf("claim: %v\n%s", err, out)
	}
	return id
}

func srAssertBlockedAndReleased(ctx context.Context, t *testing.T, r beads.Runner, parent string, cause beads.StopCause) beads.Issue {
	t.Helper()
	p, err := beads.ShowObj(ctx, r, parent)
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != "open" || p.Assignee != "" || !p.HasOpenBlocker() {
		t.Errorf("released and blocked expected: status=%q assignee=%q deps=%+v", p.Status, p.Assignee, p.Dependencies)
	}
	for _, l := range []string{"human", "escalated", "attention", beads.LabelNeedsSplitReview} {
		if p.HasLabel(l) {
			t.Errorf("the parent must not carry %q: %v", l, p.Labels)
		}
	}
	h, err := beads.StopRequests(ctx, r, parent, cause)
	if err != nil || h.Open == nil {
		t.Fatalf("want an open %s request among %s's blockers: %+v %v", cause, parent, h, err)
	}
	req, err := beads.ShowObj(ctx, r, h.Open.ID)
	if err != nil {
		t.Fatal(err)
	}
	labels := slices.Clone(req.Labels)
	slices.Sort(labels)
	if req.Type != beads.RequestType || !slices.Equal(labels, []string{"attention", "example-label", "human"}) {
		t.Errorf("request type=%q labels=%v: want the operator rung and the role's label", req.Type, req.Labels)
	}
	if req.MetaString(beads.MetaStopSession) != "split-sess-1" || req.MetaString(beads.MetaFiledBy) != beads.FiledByHandler {
		t.Errorf("request metadata = %v", req.Metadata)
	}
	if strings.Contains(req.Description, "SECRET-DESCRIPTION") {
		t.Errorf("the body copied the work bead's description")
	}
	return req
}

func TestSplit_RealBD_UnsplittableFilesSupportRequest(t *testing.T) {
	srSplitEnv(t)
	ctx, real := dtest.NewRealBDWithRequestType(t, "split-actor")
	parent := srSplitParent(ctx, t, real)
	rec := &srSplitRunner{inner: real}

	var out, errb bytes.Buffer
	if rc := runSplitWith([]string{"unsplittable", parent}, strings.NewReader("one indivisible change"), &out, &errb, rec); rc != 0 {
		t.Fatalf("split unsplittable rc=%d stderr=%s", rc, errb.String())
	}
	req := srAssertBlockedAndReleased(ctx, t, real, parent, beads.CauseSplitUnsplittable)
	if req.MetaString(beads.MetaKind) != "question" || req.MetaString(beads.MetaStopCause) != "split-unsplittable" {
		t.Errorf("request metadata = %v", req.Metadata)
	}
	for _, want := range []string{"## Ask", "## Options", "one indivisible change"} {
		if !strings.Contains(req.Description, want) {
			t.Errorf("the question body must contain %q:\n%s", want, req.Description)
		}
	}
	if want := "update " + parent + " --remove-label needs-split-review"; rec.lastWrite(t) != want {
		t.Errorf("needs-split-review must be removed last; last write = %q, want %q", rec.lastWrite(t), want)
	}
	// No outcome comment on the parent: the request carries the reason.
	if c, err := real.Run(ctx, "comments", parent); err != nil || strings.Contains(strings.Join(strings.Fields(c), " "), "not splittable") {
		t.Errorf("the filing stop writes no split-triage outcome comment: %v\n%s", err, c)
	}
}

func TestSplit_RealBD_FailSafeFilesSupportRequest(t *testing.T) {
	srSplitEnv(t)
	ctx, real := dtest.NewRealBDWithRequestType(t, "split-actor")
	parent := srSplitParent(ctx, t, real)
	rec := &srSplitRunner{inner: real, failChildCreate: 2}

	plan := `{"rationale":"two independent parts","children":[` +
		`{"title":"part one","description":"do the first thing","acceptance":"first thing done"},` +
		`{"title":"part two","description":"do the second thing","acceptance":"second thing done"}]}`
	var out, errb bytes.Buffer
	if rc := runSplitWith([]string{"apply", parent}, strings.NewReader(plan), &out, &errb, rec); rc == 0 {
		t.Fatalf("a split that fails after creating a child must fail; stdout=%s", out.String())
	}
	children := strings.Fields(out.String())
	if len(children) != 1 {
		t.Fatalf("the first child was created before the failure, got %q", out.String())
	}
	req := srAssertBlockedAndReleased(ctx, t, real, parent, beads.CauseSplitFailed)
	if req.MetaString(beads.MetaKind) != "fault" || req.MetaString(beads.MetaStopCause) != "split-failed" {
		t.Errorf("request metadata = %v", req.Metadata)
	}
	for _, want := range []string{children[0], "part one", "injected bd failure"} {
		if !strings.Contains(req.Description, want) {
			t.Errorf("the fault body must contain %q:\n%s", want, req.Description)
		}
	}
	if want := "update " + parent + " --remove-label needs-split-review"; rec.lastWrite(t) != want {
		t.Errorf("needs-split-review must be removed last; last write = %q, want %q", rec.lastWrite(t), want)
	}
}
