package beads

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func splitParent(labels ...string) fakeIssue {
	return fakeIssue{
		ID: "w-1", Title: "Do the thing", Status: "in_progress", Assignee: "drain-worker", Priority: 2,
		Labels: append([]string{LabelNeedsSplitReview, BudgetStopLabelPrefix + "s0"}, labels...),
	}
}

func splitFiling(log EventLog) *SplitFiling {
	return &SplitFiling{Role: "split-triage", Session: "sess-9", RequestLabels: []string{"example-label"}, Log: log}
}

func (b *fakeBD) hasLabel(id, l string) bool { return slices.Contains(b.issues[id].Labels, l) }

func (b *fakeBD) onlyRequest(t *testing.T) *fakeIssue {
	t.Helper()
	var got *fakeIssue
	for id, i := range b.issues {
		if i.Type == RequestType {
			if got != nil {
				t.Fatalf("more than one request (%s): %v", id, b.calls)
			}
			got = i
		}
	}
	if got == nil {
		t.Fatalf("no request filed: %v", b.calls)
	}
	return got
}

// The split role's "cannot be split" outcome files a question on the operator
// rung; the claim is released after the read-back, needs-split-review is removed
// last and the outcome comment is not written.
func TestMarkUnsplittableFiling_filesAQuestionOnTheOperatorRung(t *testing.T) {
	b := newFakeBD(splitParent())
	log := &fakeLog{}
	reason := "One indivisible refactor of the parser: the acceptance only holds together."
	if err := MarkUnsplittableFiling(context.Background(), b, "w-1", reason, splitFiling(log)); err != nil {
		t.Fatal(err)
	}
	req := b.onlyRequest(t)
	if req.Metadata[MetaKind] != KindQuestion || req.Metadata[MetaStopCause] != string(CauseSplitUnsplittable) ||
		req.Metadata[MetaStopSession] != "sess-9" || req.Metadata[MetaFiledBy] != FiledByHandler {
		t.Errorf("metadata = %v", req.Metadata)
	}
	if !slices.Equal(req.Labels, []string{LabelHuman, LabelAttention, "example-label"}) {
		t.Errorf("labels = %v", req.Labels)
	}
	if !strings.Contains(req.Description, "indivisible refactor of the parser") || !strings.Contains(req.Description, "Pro:") {
		t.Errorf("body must carry the self-contained reason and options with pros and cons:\n%s", req.Description)
	}
	w := b.issues["w-1"]
	if w.Status != "open" || w.Assignee != "" {
		t.Errorf("claim must be released: %+v", w)
	}
	for _, l := range []string{LabelHuman, LabelAttention, LabelEscalated, LabelNeedsSplitReview} {
		if b.hasLabel("w-1", l) {
			t.Errorf("work bead must not carry %s: %v", l, w.Labels)
		}
	}
	if len(w.Comments) != 0 {
		t.Errorf("the split-triage outcome comment is not written: %v", w.Comments)
	}
	readBack, release, remove := b.called("show "+req.ID), b.called("--status=open"), b.called("--remove-label "+LabelNeedsSplitReview)
	if readBack < 0 || release < readBack || remove < release {
		t.Errorf("order must be read-back, release, label removal; calls=%v", b.calls)
	}
	if k := log.kinds(); !slices.Contains(k, EventFiled) {
		t.Errorf("a support_request_filed record is written: %v", k)
	}
}

// No claim held: nothing is released and needs-split-review is still removed.
func TestMarkUnsplittableFiling_noClaimStillRemovesTheLabelLast(t *testing.T) {
	p := splitParent()
	p.Status, p.Assignee = "open", ""
	b := newFakeBD(p)
	if err := MarkUnsplittableFiling(context.Background(), b, "w-1", "reason", splitFiling(nil)); err != nil {
		t.Fatal(err)
	}
	if b.called("--status=open") >= 0 {
		t.Errorf("no claim held, so no release; calls=%v", b.calls)
	}
	if b.hasLabel("w-1", LabelNeedsSplitReview) {
		t.Errorf("needs-split-review must be removed")
	}
}

// A parent that already carries a human label gets today's write and no request.
func TestMarkUnsplittableFiling_labeledParentGetsTodaysWrite(t *testing.T) {
	b := newFakeBD(splitParent(LabelHuman))
	log := &fakeLog{}
	if err := MarkUnsplittableFiling(context.Background(), b, "w-1", "reason", splitFiling(log)); err != nil {
		t.Fatal(err)
	}
	if b.count("create ") != 0 {
		t.Errorf("nothing is filed: %v", b.calls)
	}
	w := b.issues["w-1"]
	if len(w.Comments) != 1 || !strings.HasPrefix(w.Comments[0], "split-triage: not splittable") {
		t.Errorf("today's comment: %v", w.Comments)
	}
	if !slices.Contains(log.kinds(), EventSkipped) {
		t.Errorf("a skipped record: %v", log.kinds())
	}
}

// A tracker without the type takes degraded mode: today's write.
func TestMarkUnsplittableFiling_degradedWritesTodaysLabels(t *testing.T) {
	b := newFakeBD(splitParent())
	b.types = "merge-request"
	log := &fakeLog{}
	if err := MarkUnsplittableFiling(context.Background(), b, "w-1", "reason", splitFiling(log)); err != nil {
		t.Fatal(err)
	}
	if !b.hasLabel("w-1", LabelHuman) || b.hasLabel("w-1", LabelNeedsSplitReview) || len(b.issues["w-1"].Comments) != 1 {
		t.Errorf("today's write expected: %+v", b.issues["w-1"])
	}
	if !slices.Contains(log.kinds(), EventDegraded) {
		t.Errorf("a degraded record: %v", log.kinds())
	}
}

func twoChildPlan() SplitPlan {
	return SplitPlan{Rationale: "r", Children: []SplitChild{
		{Title: "child one", Description: "d1", Acceptance: "a1"},
		{Title: "child two", Description: "d2", Acceptance: "a2"},
	}}
}

// A failed split files a fault on the operator rung naming the children; the
// claim is released after the read-back and needs-split-review removed last.
func TestApplySplitFiling_failureFilesAFault(t *testing.T) {
	b := newFakeBD(splitParent())
	b.failOn = "dep add w-1 req-102" // the second child's edge fails
	ids, err := ApplySplitFiling(context.Background(), b, "w-1", twoChildPlan(), splitFiling(nil))
	if err == nil || !strings.Contains(err.Error(), "blocked by support-request") {
		t.Fatalf("err = %v, ids=%v; calls=%v", err, ids, b.calls)
	}
	var req *fakeIssue
	for _, i := range b.issues {
		if i.Type == RequestType {
			req = i
		}
	}
	if req == nil || req.Metadata[MetaKind] != KindFault || req.Metadata[MetaStopCause] != string(CauseSplitFailed) {
		t.Fatalf("request = %+v; calls=%v", req, b.calls)
	}
	if !slices.Equal(req.Labels, []string{LabelHuman, LabelAttention, "example-label"}) {
		t.Errorf("labels = %v", req.Labels)
	}
	for _, want := range []string{"child one", "child two", "bd down"} {
		if !strings.Contains(req.Description, want) {
			t.Errorf("body lacks %q:\n%s", want, req.Description)
		}
	}
	w := b.issues["w-1"]
	if b.hasLabel("w-1", LabelHuman) || b.hasLabel("w-1", LabelNeedsSplitReview) || w.Status != "open" || len(w.Comments) != 0 {
		t.Errorf("parent after the failed split: %+v", w)
	}
	if release, remove := b.called("--status=open"), b.called("--remove-label "+LabelNeedsSplitReview); release < 0 || remove < release {
		t.Errorf("release then removal expected; calls=%v", b.calls)
	}
}

// Without a filing the failure keeps today's fail-safe to human.
func TestApplySplitFiling_nilFilingKeepsTodaysFailSafe(t *testing.T) {
	b := newFakeBD(splitParent())
	b.failOn = "dep add w-1 req-102"
	_, err := ApplySplitFiling(context.Background(), b, "w-1", twoChildPlan(), nil)
	if err == nil || !strings.Contains(err.Error(), "failed safe to human") {
		t.Fatalf("err = %v", err)
	}
	if !b.hasLabel("w-1", LabelHuman) || b.count("create --type support-request") != 0 {
		t.Errorf("today's labels expected: %+v", b.issues["w-1"])
	}
}
