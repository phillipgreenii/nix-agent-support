package prchange

import (
	"context"
	"strings"
	"testing"
)

// staleCounters is a counters line whose review refresh was abandoned as
// skipped-stale; cleanCounters is a run with nothing abandoned.
const (
	staleCounters = `{"contract":"pg-decider.run-counters/v1","type":"pr","id":"acme/api#7","rules":{"review.head-advanced":{"planned":1,"applied":0,"deduped":0,"failed":0,"skipped":1,"skipped_stale":1}},"escalations":0}`
	cleanCounters = `{"contract":"pg-decider.run-counters/v1","type":"pr","id":"acme/api#7","rules":{"anchor.lazy":{"planned":1,"applied":1,"deduped":0,"failed":0,"skipped":0}},"escalations":0}`
)

const (
	onePlan   = `{"actions":[{"rule":"review.head-advanced","kind":"review-pr","op":"update"}],"skipped":[]}`
	emptyPlan = `{"actions":[],"skipped":[]}`
)

func countCalls(s *script, prefix string) int {
	n := 0
	for _, c := range s.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

// laneDoc is the document of the last lane-record call.
func laneDoc(s *script) string {
	for i := len(s.calls) - 1; i >= 0; i-- {
		if strings.HasPrefix(s.calls[i], "pg-desk pr lane-record") {
			return s.inputs[i]
		}
	}
	return ""
}

func TestSkippedStaleRedecidesOnceAndRecordsTheSecondPass(t *testing.T) {
	s := (&script{}).
		on("pg-desk pr refresh", ok("refreshed\n")).
		on("pg-desk pr show", ok(hydratedView(2, false, ""))).
		onSeq("pg-decider apply", exit(0, onePlan, staleCounters+"\n"), exit(0, emptyPlan, cleanCounters+"\n")).
		on("pg-decider plan", ok(emptyPlan))
	o, _, errb := opts(t, ModeApply, s)
	if got := Run(context.Background(), o); got != ExitOK {
		t.Fatalf("exit %d: %s", got, errb)
	}
	if n := countCalls(s, "pg-decider apply"); n != 2 {
		t.Fatalf("the decider applied %d times, want 2: %v", n, s.calls)
	}
	// The view is read after the refresh and again before the second pass; the
	// PR is not refreshed a second time (the abandon path already repaired it).
	if n := countCalls(s, "pg-desk pr show"); n != 2 {
		t.Fatalf("the view was read %d times, want 2", n)
	}
	if n := countCalls(s, "pg-desk pr refresh"); n != 1 {
		t.Fatalf("the PR was refreshed %d times, want 1", n)
	}
	if !strings.Contains(laneDoc(s), `"residual":0`) {
		t.Fatalf("the lane row does not record residual 0: %s", laneDoc(s))
	}
	if !strings.Contains(laneDoc(s), `"outcome":"skipped"`) {
		t.Fatalf("the lane decisions lost the first pass's abandoned write: %s", laneDoc(s))
	}
}

func TestSecondSkippedStaleDoesNotLoop(t *testing.T) {
	s := (&script{}).
		on("pg-desk pr refresh", ok("refreshed\n")).
		on("pg-desk pr show", ok(hydratedView(2, false, ""))).
		on("pg-decider apply", exit(0, onePlan, staleCounters+"\n")).
		on("pg-decider plan", ok(onePlan))
	o, _, errb := opts(t, ModeApply, s)
	if got := Run(context.Background(), o); got != ExitOK {
		t.Fatalf("exit %d: %s", got, errb)
	}
	if n := countCalls(s, "pg-decider apply"); n != 2 {
		t.Fatalf("the decider applied %d times, want exactly 2: %v", n, s.calls)
	}
	if !strings.Contains(laneDoc(s), `"residual":1`) {
		t.Fatalf("the lane row does not record the residual: %s", laneDoc(s))
	}
}

func TestNoSkippedStaleMakesNoSecondPass(t *testing.T) {
	s := (&script{}).
		on("pg-desk pr refresh", ok("refreshed\n")).
		on("pg-desk pr show", ok(hydratedView(2, false, ""))).
		on("pg-decider apply", exit(0, onePlan, cleanCounters+"\n")).
		on("pg-decider plan", ok(emptyPlan))
	o, _, errb := opts(t, ModeApply, s)
	if got := Run(context.Background(), o); got != ExitOK {
		t.Fatalf("exit %d: %s", got, errb)
	}
	if n := countCalls(s, "pg-decider apply"); n != 1 {
		t.Fatalf("the decider applied %d times, want 1", n)
	}
	if n := countCalls(s, "pg-desk pr show"); n != 1 {
		t.Fatalf("the view was read %d times, want 1", n)
	}
}

func TestPlanModeNeverRedecides(t *testing.T) {
	s := (&script{}).
		on("pg-desk pr refresh", ok("refreshed\n")).
		on("pg-desk pr show", ok(hydratedView(2, false, ""))).
		on("pg-decider plan", ok(onePlan))
	o, _, errb := opts(t, ModePlan, s)
	if got := Run(context.Background(), o); got != ExitOK {
		t.Fatalf("exit %d: %s", got, errb)
	}
	if n := countCalls(s, "pg-decider"); n != 2 {
		t.Fatalf("plan mode made %d decider calls, want its 2 reads", n)
	}
}
