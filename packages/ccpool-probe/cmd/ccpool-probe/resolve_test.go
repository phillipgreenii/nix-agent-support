package main

import (
	"testing"
	"time"
)

func zombieRows(n int) []ccpoolSessionRow {
	var rows []ccpoolSessionRow
	for i := 0; i < n; i++ {
		rows = append(rows, ccpoolSessionRow{ExternalID: string(rune('a' + i)), State: "working", Live: false})
	}
	return rows
}

// The count falls from above baseline back to it: the open zombie-count bead
// gets one "Resolved" comment and the resolved marker, once.
func TestRunProbeResolvesZombieBeadWhenCountReturnsToBaseline(t *testing.T) {
	opts := baseOpts(t)
	bead := connectorIssue{ID: "zr-zombie", Metadata: map[string]string{
		metaFingerprint: "zombie-count:+100%", metaState: "+100%", metaRuleUID: "zombie-count",
	}}

	// Run 1: baseline of 2. Run 2: grows to 4 (finding, bead already exists).
	for _, n := range []int{2, 4} {
		cmd, _ := testCmd()
		spy := &spyDeps{allPoolRows: zombieRows(n), listEscalatedResult: []connectorIssue{bead}}
		if err := runProbe(cmd, opts, spy.toRunDeps(time.Now())); err != nil {
			t.Fatalf("run with %d zombies: %v", n, err)
		}
		if len(spy.commented) != 0 {
			t.Fatalf("run with %d zombies: unexpected comments %v", n, spy.commented)
		}
	}

	// Run 3: count back to 1 (at or below the persisted baseline of 4).
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	cmd, _ := testCmd()
	spy := &spyDeps{allPoolRows: zombieRows(1), listEscalatedResult: []connectorIssue{bead}}
	if err := runProbe(cmd, opts, spy.toRunDeps(now)); err != nil {
		t.Fatalf("run 3: %v", err)
	}
	if len(spy.commented) != 1 || spy.commented[0].id != "zr-zombie" {
		t.Fatalf("want one resolved comment on zr-zombie, got %v", spy.commented)
	}
	if len(spy.updated) != 1 || spy.updated[0].metadata[metaResolvedAt] != "2026-12-22T10:00:00Z" {
		t.Fatalf("want resolved_at written once, got %v", spy.updated)
	}

	// Run 4: the bead now carries the marker, so nothing is written again.
	resolved := bead
	resolved.Metadata = map[string]string{
		metaFingerprint: "zombie-count:+100%", metaState: "+100%", metaRuleUID: "zombie-count",
		metaResolvedAt: "2026-12-22T10:00:00Z",
	}
	cmd, _ = testCmd()
	spy = &spyDeps{allPoolRows: zombieRows(1), listEscalatedResult: []connectorIssue{resolved}}
	if err := runProbe(cmd, opts, spy.toRunDeps(now.Add(time.Hour))); err != nil {
		t.Fatalf("run 4: %v", err)
	}
	if len(spy.commented) != 0 || len(spy.updated) != 0 {
		t.Fatalf("resolved bead was written again: comments=%v updates=%v", spy.commented, spy.updated)
	}
}

// A count still above baseline does not resolve the bead.
func TestRunProbeDoesNotResolveZombieBeadWhileGrowing(t *testing.T) {
	opts := baseOpts(t)
	bead := connectorIssue{ID: "zr-zombie", Metadata: map[string]string{
		metaFingerprint: "zombie-count:+100%", metaState: "+100%", metaRuleUID: "zombie-count",
	}}
	for _, n := range []int{1, 2} {
		cmd, _ := testCmd()
		spy := &spyDeps{allPoolRows: zombieRows(n), listEscalatedResult: []connectorIssue{bead}}
		if err := runProbe(cmd, opts, spy.toRunDeps(time.Now())); err != nil {
			t.Fatal(err)
		}
		if len(spy.commented) != 0 || len(spy.updated) != 0 {
			t.Fatalf("run with %d zombies wrote: comments=%v updates=%v", n, spy.commented, spy.updated)
		}
	}
}

// An open zombie-count bead lacking the rule uid gets it stamped, even on a
// run with no finding and no resolution.
func TestRunProbeStampsRuleUIDOnExistingZombieBead(t *testing.T) {
	opts := baseOpts(t)
	bead := connectorIssue{ID: "zr-old", Metadata: map[string]string{
		metaFingerprint: "zombie-count:+100%", metaState: "+100%",
	}}
	cmd, _ := testCmd()
	// First run has no baseline, so it never resolves: only the stamp is due.
	spy := &spyDeps{allPoolRows: zombieRows(2), listEscalatedResult: []connectorIssue{bead}}
	if err := runProbe(cmd, opts, spy.toRunDeps(time.Now())); err != nil {
		t.Fatal(err)
	}
	if len(spy.updated) != 1 || spy.updated[0].id != "zr-old" ||
		spy.updated[0].metadata[metaRuleUID] != "zombie-count" {
		t.Fatalf("want rule uid stamped on zr-old, got %v", spy.updated)
	}
	if _, resolved := spy.updated[0].metadata[metaResolvedAt]; resolved || len(spy.commented) != 0 {
		t.Fatalf("no-baseline run must not resolve: %v %v", spy.updated, spy.commented)
	}
}
