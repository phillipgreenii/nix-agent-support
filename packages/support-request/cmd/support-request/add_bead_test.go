package main

import (
	"slices"
	"strings"
	"testing"
)

// joinable sets up open request r-1 (priority 2) blocking x-1, and bead x-2.
func joinable(t *testing.T, beadPriority int) *fakeBD {
	b := amendable(t)
	b.issues["r-1"].Description = "## Ask\n\nask\n\n## Context\n\nctx\n\n## Reference\n\nBlocks x-1; this request stands alone.\n"
	b.addIssue("x-2", "task", "in_progress", beadPriority)
	return b
}

func TestAddBeadAddsEdgeReferenceAndContextAndRaisesPriorityOnlyWhenLower(t *testing.T) {
	for _, tc := range []struct{ bead, want int }{{0, 0}, {2, 2}, {3, 2}} {
		b := joinable(t, tc.bead)
		args := append([]string{"add-bead", "--actor", "me", "--request", "r-1", "--bead", "x-2"},
			writeTexts(t, map[string]string{"context-file": "also needed here"})...)
		r := runCLI(t, b, "", args...)
		if r.code != 0 || r.firstLine() != "outcome=added request=r-1 bead=x-2 priority="+string(rune('0'+tc.want)) {
			t.Fatalf("bead p%d: exit %d line %q (%s)", tc.bead, r.code, r.firstLine(), r.stderr)
		}
		i := b.issues["r-1"]
		if i.Priority != tc.want || !slices.Contains(b.blockers["x-2"], "r-1") {
			t.Fatalf("priority %d edge %v", i.Priority, b.blockers)
		}
		if !strings.Contains(i.Description, "Blocks x-1; this request stands alone.\nBlocks x-2; this request stands alone.\n\n## Added 2026-12-16 by filer: added-context\n\nalso needed here") {
			t.Fatalf("body %q", i.Description)
		}
		if tc.bead >= 2 && strings.Contains(strings.Join(b.updates, "|"), "--priority") {
			t.Fatalf("priority written for bead p%d: %v", tc.bead, b.updates)
		}
	}
}

func TestAddBeadRerunSkipsTheEdgeAndAddsNothingTwice(t *testing.T) {
	b := joinable(t, 2)
	args := append([]string{"add-bead", "--actor", "me", "--request", "r-1", "--bead", "x-2"},
		writeTexts(t, map[string]string{"context-file": "more"})...)
	if r := runCLI(t, b, "", args...); r.code != 0 {
		t.Fatalf("first: %d %s", r.code, r.stderr)
	}
	first := b.issues["r-1"].Description
	b.calls, b.updates = nil, nil
	if r := runCLI(t, b, "", args...); r.code != 0 {
		t.Fatalf("rerun: %d %s", r.code, r.stderr)
	}
	for _, c := range b.calls {
		if len(c.Args) > 1 && c.Args[0] == "dep" && c.Args[1] == "add" {
			t.Fatalf("dep add ran again: %v", c.Args)
		}
	}
	if b.issues["r-1"].Description != first || len(b.updates) != 0 || len(b.blockers["x-2"]) != 1 {
		t.Fatalf("rerun changed things: %q %v", b.issues["r-1"].Description, b.updates)
	}
}

func TestAddBeadOnAClosedRequestIsRefused(t *testing.T) {
	b := joinable(t, 2)
	b.issues["r-1"].Status = "closed"
	r := runCLI(t, b, "", "add-bead", "--actor", "me", "--request", "r-1", "--bead", "x-2")
	if r.code != 5 || r.firstLine() != "outcome=refused reason=already-closed" || len(b.blockers["x-2"]) != 0 {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
}

func TestAddBeadFailedEdgeRollsBackTheStop(t *testing.T) {
	b := joinable(t, 2)
	b.addIssue("s-1", "support-request", "open", 2)
	b.addIssue("s-2", "support-request", "open", 2)
	b.blockers["x-2"] = []string{"s-2"}
	b.failDepAdd = true
	r := runCLI(t, b, "", "add-bead", "--actor", "me", "--request", "r-1", "--bead", "x-2",
		"--stop-filed", "s-1", "--stop-linked", "s-2")
	want := "outcome=failed stage=edge withdrawn=s-1 unlinked=s-2 kept= stranded="
	if r.code != 3 || r.firstLine() != want {
		t.Fatalf("exit %d line %q, want %q", r.code, r.firstLine(), want)
	}
	if b.issues["s-1"].Status != "closed" || len(b.blockers["x-2"]) != 0 {
		t.Fatalf("stop not rolled back: %v", b.blockers)
	}
}

func TestAddBeadFailedUpdateRollsBackStopAndTheNewEdge(t *testing.T) {
	b := joinable(t, 0)
	b.failUpdate = true
	r := runCLI(t, b, "", "add-bead", "--actor", "me", "--request", "r-1", "--bead", "x-2")
	if r.code != 3 || !strings.HasPrefix(r.firstLine(), "outcome=failed stage=update withdrawn= unlinked=r-1") {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
	if len(b.blockers["x-2"]) != 0 {
		t.Fatalf("edge kept: %v", b.blockers)
	}
}
