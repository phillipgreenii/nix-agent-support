package main

import (
	"strings"
	"testing"
)

// foldable sets up bead x-1 with a closed answered request r-ans and some
// other metadata that a fold must leave alone.
func foldable(t *testing.T) *fakeBD {
	b := newFakeBD(t)
	b.addIssue("x-1", "task", "open", 2).Metadata["keep"] = "me"
	b.addIssue("r-ans", "support-request", "closed", 2).Metadata["resolution"] = "answered"
	b.blockers["x-1"] = []string{"r-ans"}
	return b
}

func foldArgs(extra ...string) []string {
	return append([]string{"fold", "--actor", "me", "--bead", "x-1", "--request", "r-ans"}, extra...)
}

func TestFoldWritesOnlyItsOwnKey(t *testing.T) {
	b := foldable(t)
	r := runCLI(t, b, "", foldArgs()...)
	if r.code != 0 || r.firstLine() != "outcome=folded bead=x-1 request=r-ans" {
		t.Fatalf("exit %d line %q (%s)", r.code, r.firstLine(), r.stderr)
	}
	want := `x-1: --set-metadata folded_requests=["r-ans"] --actor me --json`
	if len(b.updates) != 1 || b.updates[0] != want {
		t.Fatalf("updates %q, want exactly %q", b.updates, want)
	}
	if b.issues["x-1"].Metadata["keep"] != "me" {
		t.Fatal("another metadata key was lost")
	}
}

func TestFoldRepeatReportsAlreadyAndWritesNothing(t *testing.T) {
	b := foldable(t)
	runCLI(t, b, "", foldArgs()...)
	b.updates = nil
	r := runCLI(t, b, "", foldArgs()...)
	if r.code != 0 || r.firstLine() != "outcome=already" || len(b.updates) != 0 {
		t.Fatalf("exit %d line %q updates %v", r.code, r.firstLine(), b.updates)
	}
}

func TestFoldReadsBothStoredFormsAndKeepsEarlierIds(t *testing.T) {
	for name, stored := range map[string]any{
		"array":  []any{"r-old"},
		"string": `["r-old"]`,
	} {
		t.Run(name, func(t *testing.T) {
			b := foldable(t)
			b.issues["x-1"].Metadata["folded_requests"] = stored
			r := runCLI(t, b, "", foldArgs()...)
			want := `x-1: --set-metadata folded_requests=["r-old","r-ans"] --actor me --json`
			if r.code != 0 || len(b.updates) != 1 || b.updates[0] != want {
				t.Fatalf("exit %d updates %q", r.code, b.updates)
			}
		})
	}
}

func TestFoldRetriesOnceWhenTheReadBackLacksTheId(t *testing.T) {
	b := foldable(t)
	b.clobberFold = 1
	r := runCLI(t, b, "", foldArgs()...)
	if r.code != 0 || r.firstLine() != "outcome=folded bead=x-1 request=r-ans" {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
	if len(b.updates) != 2 {
		t.Fatalf("%d writes, want 2: %q", len(b.updates), b.updates)
	}
	if !strings.Contains(b.updates[1], `["other","r-ans"]`) {
		t.Fatalf("the repeat did not re-read the other writer's value: %q", b.updates[1])
	}
}

func TestFoldReadBackThatStillLacksTheIdIsAMismatch(t *testing.T) {
	b := foldable(t)
	b.clobberFold = 2
	r := runCLI(t, b, "", foldArgs()...)
	if r.code != 4 || r.firstLine() != "outcome=mismatch stage=readback" || len(b.updates) != 2 {
		t.Fatalf("exit %d line %q writes %d", r.code, r.firstLine(), len(b.updates))
	}
}

func TestFoldWriteFailureStops(t *testing.T) {
	b := foldable(t)
	b.failUpdate = true
	r := runCLI(t, b, "", foldArgs()...)
	if r.code != 3 || r.firstLine() != "outcome=failed stage=metadata" || len(b.updates) != 1 {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
}

func TestFoldRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		set    func(*fakeBD)
		reason string
	}{
		"not a request": {func(b *fakeBD) { b.issues["r-ans"].Type = "task" }, "not-a-request"},
		"not a blocker": {func(b *fakeBD) { b.blockers["x-1"] = nil }, "not-a-blocker"},
		"not closed":    {func(b *fakeBD) { b.issues["r-ans"].Status = "open" }, "not-closed"},
		"withdrawn":     {func(b *fakeBD) { b.issues["r-ans"].Metadata["resolution"] = "withdrawn" }, "withdrawn"},
	} {
		t.Run(name, func(t *testing.T) {
			b := foldable(t)
			tc.set(b)
			r := runCLI(t, b, "", foldArgs()...)
			if r.code != 5 || r.firstLine() != "outcome=refused reason="+tc.reason || len(b.updates) != 0 {
				t.Fatalf("exit %d line %q updates %v", r.code, r.firstLine(), b.updates)
			}
		})
	}
}

func TestFoldUsageNotFoundAndUnregistered(t *testing.T) {
	b := foldable(t)
	for name, args := range map[string][]string{
		"no actor":   {"fold", "--bead", "x-1", "--request", "r-ans"},
		"no bead":    {"fold", "--actor", "me", "--request", "r-ans"},
		"no request": {"fold", "--actor", "me", "--bead", "x-1"},
	} {
		if r := runCLI(t, b, "", args...); r.code != 2 || !strings.HasPrefix(r.firstLine(), "outcome=usage") {
			t.Errorf("%s: exit %d line %q", name, r.code, r.firstLine())
		}
	}
	if len(b.calls) != 0 {
		t.Fatal("a usage error made bd calls")
	}
	if r := runCLI(t, b, "", "fold", "--actor", "me", "--bead", "zz-9", "--request", "r-ans"); r.code != 4 || r.firstLine() != "outcome=not-found id=zz-9" {
		t.Errorf("exit %d line %q", r.code, r.firstLine())
	}
	b.registered = false
	if r := runCLI(t, b, "", foldArgs()...); r.code != 6 {
		t.Errorf("unregistered: exit %d", r.code)
	}
}
