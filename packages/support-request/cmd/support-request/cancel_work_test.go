package main

import (
	"slices"
	"testing"
)

// cancellable sets up work bead x-1 blocked by requests r-1 and r-2.
func cancellable(t *testing.T) *fakeBD {
	b := newFakeBD(t)
	b.addIssue("x-1", "task", "in_progress", 2)
	b.addIssue("r-1", "support-request", "open", 2)
	b.addIssue("r-2", "support-request", "open", 2)
	b.blockers["x-1"] = []string{"r-1", "r-2"}
	return b
}

func cancelArgs(t *testing.T) []string {
	return append([]string{"cancel-work", "--actor", "me", "--bead", "x-1", "--responder", "agent"},
		writeTexts(t, map[string]string{"reason-file": "moot"})...)
}

func TestCancelWorkWithdrawsEveryRequestThenClosesWithoutForce(t *testing.T) {
	b := cancellable(t)
	r := runCLI(t, b, "", cancelArgs(t)...)
	if r.code != 0 || r.firstLine() != "outcome=cancelled bead=x-1 withdrawn=r-1,r-2 kept= forced=no" {
		t.Fatalf("exit %d line %q (%s)", r.code, r.firstLine(), r.stderr)
	}
	if !slices.Equal(b.closes, []string{"r-1", "r-2", "x-1"}) || slices.Contains(b.closeArgs[2], "--force") {
		t.Fatalf("closes %v %v", b.closes, b.closeArgs)
	}
	if b.issues["x-1"].CloseReason != "moot" {
		t.Fatalf("reason %q", b.issues["x-1"].CloseReason)
	}
}

func TestCancelWorkKeepsASharedRequestAndForcesTheClose(t *testing.T) {
	b := cancellable(t)
	b.addIssue("x-9", "task", "open", 2)
	b.blockers["x-9"] = []string{"r-2"}
	r := runCLI(t, b, "", cancelArgs(t)...)
	if r.code != 0 || r.firstLine() != "outcome=cancelled bead=x-1 withdrawn=r-1 kept=r-2 forced=yes" {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
	if b.issues["r-2"].Status != "open" || !slices.Contains(b.closeArgs[len(b.closeArgs)-1], "--force") {
		t.Fatalf("r-2 %s, close args %v", b.issues["r-2"].Status, b.closeArgs)
	}
}

func TestCancelWorkSharedWithAClosedBeadIsWithdrawnAndADeferredOneCountsAsOpen(t *testing.T) {
	b := cancellable(t)
	b.addIssue("x-8", "task", "closed", 2)
	b.addIssue("x-9", "task", "deferred", 2)
	b.blockers["x-8"] = []string{"r-1"}
	b.blockers["x-9"] = []string{"r-2"}
	r := runCLI(t, b, "", cancelArgs(t)...)
	if r.firstLine() != "outcome=cancelled bead=x-1 withdrawn=r-1 kept=r-2 forced=yes" {
		t.Fatalf("line %q", r.firstLine())
	}
}

func TestCancelWorkRunAgainAfterItsWithdrawalsCompletesTheClose(t *testing.T) {
	b := cancellable(t)
	b.failClose["x-1"] = true
	r := runCLI(t, b, "", cancelArgs(t)...)
	if r.code != 3 || r.firstLine() != "outcome=partial bead=x-1 withdrawn=r-1,r-2 kept= stranded=x-1 forced=no" {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
	b.failClose = map[string]bool{}
	b.closes = nil
	r = runCLI(t, b, "", cancelArgs(t)...)
	if r.code != 0 || r.firstLine() != "outcome=cancelled bead=x-1 withdrawn= kept= forced=no" {
		t.Fatalf("rerun exit %d line %q", r.code, r.firstLine())
	}
	if !slices.Equal(b.closes, []string{"x-1"}) || b.issues["x-1"].Status != "closed" {
		t.Fatalf("closes %v", b.closes)
	}
}

func TestCancelWorkOnAClosedBeadWritesNothing(t *testing.T) {
	b := cancellable(t)
	b.issues["x-1"].Status = "closed"
	r := runCLI(t, b, "", cancelArgs(t)...)
	if r.code != 0 || r.firstLine() != "outcome=cancelled bead=x-1 withdrawn= kept= forced=no" {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
	if len(b.closes)+len(b.updates) != 0 {
		t.Fatalf("wrote: %v %v", b.closes, b.updates)
	}
}

func TestCancelWorkStrandedRequestStopsBeforeTheBeadClose(t *testing.T) {
	b := cancellable(t)
	b.failClose["r-1"] = true
	r := runCLI(t, b, "", cancelArgs(t)...)
	if r.code != 3 || r.firstLine() != "outcome=partial bead=x-1 withdrawn=r-2 kept= stranded=r-1 forced=no" {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
	if b.issues["x-1"].Status == "closed" {
		t.Fatal("bead closed with a stranded request")
	}
}
