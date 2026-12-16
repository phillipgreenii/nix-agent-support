package main

import (
	"strings"
	"testing"
)

// releasable sets up a claimed bead x-1 with one open blocker.
func releasable(t *testing.T) *fakeBD {
	b := newFakeBD(t)
	b.addIssue("x-1", "task", "in_progress", 2).Assignee = "me"
	b.addIssue("r-1", "support-request", "open", 2)
	b.blockers["x-1"] = []string{"r-1"}
	return b
}

func TestReleaseWithAnOpenBlockerIsOneGuardedUpdate(t *testing.T) {
	b := releasable(t)
	r := runCLI(t, b, "", "release", "--actor", "me", "--bead", "x-1")
	if r.code != 0 || r.firstLine() != "outcome=released bead=x-1 blockers=1" {
		t.Fatalf("exit %d line %q (%s)", r.code, r.firstLine(), r.stderr)
	}
	if len(b.updates) != 1 {
		t.Fatalf("%d updates, want exactly 1: %v", len(b.updates), b.updates)
	}
	want := "x-1: --status open --assignee  --if-assignee me --actor me --json"
	if b.updates[0] != want {
		t.Fatalf("update %q, want status, assignee clear and the guard in one call: %q", b.updates[0], want)
	}
	if i := b.issues["x-1"]; i.Status != "open" || i.Assignee != "" {
		t.Fatalf("bead after release %+v", i)
	}
}

func TestReleaseCountsOnlyBlockersThatAreNotClosedAndAnyTypeCounts(t *testing.T) {
	b := releasable(t)
	b.addIssue("c-1", "support-request", "closed", 2)
	b.addIssue("t-1", "task", "in_progress", 2) // a blocker that is not a support-request
	b.blockers["x-1"] = []string{"r-1", "c-1", "t-1"}
	r := runCLI(t, b, "", "release", "--actor", "me", "--bead", "x-1")
	if r.firstLine() != "outcome=released bead=x-1 blockers=2" {
		t.Fatalf("line %q", r.firstLine())
	}
}

func TestReleaseWithoutAnOpenBlockerKeepsAndWritesNothing(t *testing.T) {
	for name, set := range map[string]func(*fakeBD){
		"no blockers":          func(b *fakeBD) { b.blockers["x-1"] = nil },
		"only closed ones":     func(b *fakeBD) { b.issues["r-1"].Status = "closed" },
		"held by someone else": func(b *fakeBD) { b.blockers["x-1"] = nil; b.issues["x-1"].Assignee = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			b := releasable(t)
			set(b)
			r := runCLI(t, b, "", "release", "--actor", "me", "--bead", "x-1")
			if r.code != 0 || r.firstLine() != "outcome=kept reason=no-open-blocker" {
				t.Fatalf("exit %d line %q", r.code, r.firstLine())
			}
			if len(b.updates)+len(b.closes)+len(b.creates) != 0 {
				t.Fatalf("a write was made: %v", b.updates)
			}
		})
	}
}

func TestReleaseOfAnAlreadyReleasedBeadWritesNothing(t *testing.T) {
	b := releasable(t)
	if r := runCLI(t, b, "", "release", "--actor", "me", "--bead", "x-1"); r.code != 0 {
		t.Fatalf("first release exit %d", r.code)
	}
	b.updates = nil
	r := runCLI(t, b, "", "release", "--actor", "me", "--bead", "x-1")
	if r.code != 0 || r.firstLine() != "outcome=released bead=x-1 blockers=1" {
		t.Fatalf("repeat: exit %d line %q", r.code, r.firstLine())
	}
	if len(b.updates) != 0 {
		t.Fatalf("a repeat wrote: %v", b.updates)
	}
}

func TestReleaseMapsTheGuardMismatchToNotClaimant(t *testing.T) {
	b := releasable(t)
	b.issues["x-1"].Assignee = "someone-else"
	r := runCLI(t, b, "", "release", "--actor", "me", "--bead", "x-1")
	if r.code != 5 || r.firstLine() != "outcome=refused reason=not-claimant" {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
	if i := b.issues["x-1"]; i.Assignee != "someone-else" || i.Status != "in_progress" {
		t.Fatalf("bead changed: %+v", i)
	}
}

func TestReleaseFailuresAndOtherLines(t *testing.T) {
	t.Run("update fails", func(t *testing.T) {
		b := releasable(t)
		b.failUpdate = true
		r := runCLI(t, b, "", "release", "--actor", "me", "--bead", "x-1")
		if r.code != 3 || r.firstLine() != "outcome=failed stage=update" {
			t.Fatalf("exit %d line %q", r.code, r.firstLine())
		}
	})
	t.Run("unknown bead", func(t *testing.T) {
		b := releasable(t)
		r := runCLI(t, b, "", "release", "--actor", "me", "--bead", "x-404")
		if r.code != 4 || !strings.HasPrefix(r.firstLine(), "outcome=not-found") {
			t.Fatalf("exit %d line %q", r.code, r.firstLine())
		}
	})
	t.Run("unregistered", func(t *testing.T) {
		b := releasable(t)
		b.registered = false
		r := runCLI(t, b, "", "release", "--actor", "me", "--bead", "x-1")
		if r.code != 6 || !strings.Contains(r.firstLine(), "runbook=docs/runbooks/beads-custom-issue-types.md") || len(b.calls) != 1 {
			t.Fatalf("exit %d line %q calls %d", r.code, r.firstLine(), len(b.calls))
		}
	})
	t.Run("missing flags", func(t *testing.T) {
		for _, args := range [][]string{{"release", "--bead", "x-1"}, {"release", "--actor", "me"}} {
			b := releasable(t)
			r := runCLI(t, b, "", args...)
			if r.code != 2 || len(b.calls) != 0 {
				t.Errorf("%v: exit %d, %d calls", args, r.code, len(b.calls))
			}
		}
	})
	t.Run("both envelopes", func(t *testing.T) {
		b := releasable(t)
		b.envelope = true
		r := runCLI(t, b, "", "release", "--actor", "me", "--bead", "x-1", "--bd-dir", "/t")
		if r.code != 0 || r.firstLine() != "outcome=released bead=x-1 blockers=1" {
			t.Fatalf("exit %d line %q", r.code, r.firstLine())
		}
	})
}
