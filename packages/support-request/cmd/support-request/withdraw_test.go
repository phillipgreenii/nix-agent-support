package main

import (
	"slices"
	"testing"
)

// withContext sets up request r-1 with a context request c-1 that blocks it,
// and r-1 blocks nothing open.
func withContext(t *testing.T) *fakeBD {
	b := newFakeBD(t)
	b.addIssue("r-1", "support-request", "open", 2)
	b.addIssue("c-1", "support-request", "open", 2)
	b.blockers["r-1"] = []string{"c-1"}
	return b
}

func TestWithdrawClosesTheContextRequestFirstWithTheResponder(t *testing.T) {
	b := withContext(t)
	args := append([]string{"withdraw", "--actor", "me", "--request", "r-1", "--responder", "triager"},
		writeTexts(t, map[string]string{"reason-file": "no longer needed"})...)
	r := runCLI(t, b, "", args...)
	if r.code != 0 || r.firstLine() != "outcome=withdrawn ids=c-1,r-1" {
		t.Fatalf("exit %d line %q (%s)", r.code, r.firstLine(), r.stderr)
	}
	if !slices.Equal(b.closes, []string{"c-1", "r-1"}) {
		t.Fatalf("close order %v", b.closes)
	}
	for _, id := range []string{"c-1", "r-1"} {
		i := b.issues[id]
		if i.Metadata["resolution"] != "withdrawn" || i.Metadata["responder"] != "triager" || i.CloseReason != "no longer needed" {
			t.Fatalf("%s: %v %q", id, i.Metadata, i.CloseReason)
		}
	}
}

func TestWithdrawWithoutReasonUsesTheWordWithdrawn(t *testing.T) {
	b := withContext(t)
	r := runCLI(t, b, "", "withdraw", "--actor", "me", "--request", "r-1", "--responder", "agent")
	if r.code != 0 || b.issues["r-1"].CloseReason != "withdrawn" {
		t.Fatalf("exit %d reason %q", r.code, b.issues["r-1"].CloseReason)
	}
}

func TestWithdrawRefusesARequestThatBlocksAnOpenBeadButNotAClosedOrDeferredOne(t *testing.T) {
	for status, refused := range map[string]bool{"open": true, "deferred": true, "in_progress": true, "closed": false} {
		b := withContext(t)
		b.addIssue("x-1", "task", status, 2)
		b.blockers["x-1"] = []string{"r-1"}
		r := runCLI(t, b, "", "withdraw", "--actor", "me", "--request", "r-1", "--responder", "agent")
		if refused {
			if r.code != 5 || r.firstLine() != "outcome=refused reason=blocks-open-bead" || len(b.closes) != 0 || len(b.updates) != 0 {
				t.Fatalf("%s: exit %d line %q", status, r.code, r.firstLine())
			}
		} else if r.code != 0 {
			t.Fatalf("%s: exit %d line %q", status, r.code, r.firstLine())
		}
	}
}

func TestWithdrawLeavesAContextRequestThatBlocksAnotherOpenBead(t *testing.T) {
	b := withContext(t)
	b.addIssue("x-9", "task", "open", 2)
	b.blockers["x-9"] = []string{"c-1"}
	r := runCLI(t, b, "", "withdraw", "--actor", "me", "--request", "r-1", "--responder", "agent")
	if r.code != 0 || r.firstLine() != "outcome=withdrawn ids=r-1" || b.issues["c-1"].Status != "open" {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
}

func TestWithdrawStrandedAndPartial(t *testing.T) {
	b := withContext(t)
	b.failClose["r-1"] = true
	r := runCLI(t, b, "", "withdraw", "--actor", "me", "--request", "r-1", "--responder", "agent")
	if r.code != 3 || r.firstLine() != "outcome=partial ids=c-1 stranded=r-1" {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
	b = withContext(t)
	b.failClose["r-1"], b.failClose["c-1"] = true, true
	r = runCLI(t, b, "", "withdraw", "--actor", "me", "--request", "r-1", "--responder", "agent")
	if r.code != 3 || r.firstLine() != "outcome=failed ids= stranded=c-1,r-1" {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
	// A re-run converges: the context request is skipped once closed.
	b.failClose = map[string]bool{}
	r = runCLI(t, b, "", "withdraw", "--actor", "me", "--request", "r-1", "--responder", "agent")
	if r.code != 0 || r.firstLine() != "outcome=withdrawn ids=c-1,r-1" {
		t.Fatalf("rerun exit %d line %q", r.code, r.firstLine())
	}
}

func TestWithdrawOfAClosedRequestIsRefused(t *testing.T) {
	b := withContext(t)
	b.issues["r-1"].Status = "closed"
	r := runCLI(t, b, "", "withdraw", "--actor", "me", "--request", "r-1", "--responder", "agent")
	if r.code != 5 || r.firstLine() != "outcome=refused reason=already-closed" {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
}
