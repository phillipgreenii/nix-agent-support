package main

import "testing"

func TestRollbackWithdrawsOpenKeepsClosedAndUnlinks(t *testing.T) {
	b := newFakeBD(t)
	b.addIssue("x-1", "task", "open", 2)
	b.addIssue("r-1", "support-request", "open", 2)
	done := b.addIssue("r-2", "support-request", "closed", 2)
	done.Metadata["resolution"] = "answered"
	b.addIssue("r-3", "support-request", "open", 2)
	b.blockers["x-1"] = []string{"r-1", "r-2", "r-3"}
	r := runCLI(t, b, "", "rollback", "--actor", "me", "--bead", "x-1",
		"--withdraw", "r-1", "--withdraw", "r-2", "--unlink", "r-3")
	if r.code != 0 || r.firstLine() != "outcome=rolled-back withdrawn=r-1 unlinked=r-3 kept=r-2" {
		t.Fatalf("exit %d line %q (%s)", r.code, r.firstLine(), r.stderr)
	}
	if b.issues["r-1"].Metadata["resolution"] != "withdrawn" || b.issues["r-1"].Metadata["responder"] != "agent" {
		t.Fatalf("r-1 %v", b.issues["r-1"].Metadata)
	}
	if done.Metadata["resolution"] != "answered" {
		t.Fatalf("a closed response was rewritten: %v", done.Metadata)
	}
}

func TestRollbackThatCannotUndoEverythingIsPartialExit3(t *testing.T) {
	b := newFakeBD(t)
	b.addIssue("x-1", "task", "open", 2)
	b.addIssue("r-1", "support-request", "open", 2)
	b.addIssue("r-2", "support-request", "open", 2)
	b.failClose["r-1"] = true
	r := runCLI(t, b, "", "rollback", "--actor", "me", "--bead", "x-1", "--withdraw", "r-1", "--withdraw", "r-2")
	if r.code != 3 || r.firstLine() != "outcome=partial withdrawn=r-2 unlinked= kept= stranded=r-1" {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
}

func TestRollbackRequiresActorAndBead(t *testing.T) {
	b := newFakeBD(t)
	for _, args := range [][]string{{"rollback", "--bead", "x-1"}, {"rollback", "--actor", "me"}} {
		if r := runCLI(t, b, "", args...); r.code != 2 || len(b.calls) != 0 {
			t.Fatalf("%v: exit %d, %d calls", args, r.code, len(b.calls))
		}
	}
}
