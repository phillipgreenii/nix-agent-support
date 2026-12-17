package tui

import (
	"testing"
	"time"

	"github.com/phillipgreenii/pg-router/api/status"
)

var gateSince = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// replyWithGates builds a reply with: role "worker" gated by two clauses (one
// level, one stale) and passing a third; role "ok-role" passing its one clause;
// role "ghost" paused with no registry entry; source "feed" gated by one clause.
func replyWithGates() StatusReply {
	return StatusReply{
		Registry: []status.Registration{
			{ID: "worker", Kind: "handler", Requires: []status.RequiresClause{
				{Clause: "cpu == LOW", Resource: "cpu", Allowed: []string{"LOW"}, Verdict: "fail", Level: "HIGH", Kind: "level"},
				{Clause: "net >= UP", Resource: "net", Allowed: []string{"UP"}, Verdict: "fail", Kind: "stale"},
				{Clause: "disk >= OK", Resource: "disk", Allowed: []string{"OK"}, Verdict: "pass", Level: "OK"},
			}},
			{ID: "ok-role", Kind: "handler", Requires: []status.RequiresClause{
				{Clause: "disk >= OK", Resource: "disk", Allowed: []string{"OK"}, Verdict: "pass", Level: "OK"},
			}},
			{ID: "no-requires", Kind: "handler"},
		},
		PausedRoles: []status.PausedRole{
			{Role: "worker", Failing: []status.FailingClause{
				{
					Clause: "cpu == LOW", Resource: "cpu", Level: "HIGH", Kind: "level", Source: "sensor", Owner: "host-sensor", Since: gateSince,
					Reading: &status.LevelReading{Value: 9.5, Unit: "load"},
				},
				{Clause: "net >= UP", Resource: "net", Kind: "stale"},
			}},
			{Role: "ghost", Failing: []status.FailingClause{
				{Clause: "cpu == LOW", Resource: "cpu", Level: "HIGH", Kind: "level", Owner: "host-sensor", Since: gateSince},
			}},
		},
		Sources: []status.Source{
			{Name: "feed", GatedBy: []status.FailingClause{
				{Clause: "cpu == LOW", Resource: "cpu", Level: "HIGH", Kind: "level", Owner: "host-sensor", Since: gateSince},
			}},
			{Name: "plain"},
		},
	}
}

func TestBuildGateIndex_RoleHoldsJoinRegistryAndPausedRoles(t *testing.T) {
	idx := buildGateIndex(replyWithGates())

	holds := idx.roleHolds("worker")
	if len(holds) != 3 {
		t.Fatalf("worker holds = %d, want all 3 clauses (2 failing, 1 passing): %+v", len(holds), holds)
	}
	cpu := holds[0]
	if cpu.Passing || cpu.Clause != "cpu == LOW" || cpu.Level != "HIGH" || cpu.Owner != "host-sensor" || cpu.Source != "sensor" ||
		!cpu.Since.Equal(gateSince) || cpu.Reading == nil || cpu.Reading.Unit != "load" || len(cpu.Allowed) != 1 {
		t.Fatalf("failing clause not enriched from pausedRoles: %+v", cpu)
	}
	if !holds[2].Passing || holds[2].Level != "OK" {
		t.Fatalf("passing clause = %+v, want passing at OK", holds[2])
	}
	if got := len(failingHolds(holds)); got != 2 {
		t.Fatalf("failingHolds = %d, want 2", got)
	}

	if got := idx.roleHolds("ok-role"); len(got) != 1 || !got[0].Passing || len(failingHolds(got)) != 0 {
		t.Fatalf("ok-role holds = %+v, want one passing clause and no failing", got)
	}
	if got := idx.roleHolds("no-requires"); len(got) != 0 {
		t.Fatalf("no-requires holds = %+v, want none", got)
	}
	if got := idx.roleHolds("unknown-role"); got != nil {
		t.Fatalf("unknown role holds = %+v, want nil", got)
	}
}

// A role paused with no registry entry (for example a disabled one) still
// shows its failing clauses, taken from pausedRoles alone.
func TestBuildGateIndex_PausedRoleWithoutRegistryEntry(t *testing.T) {
	idx := buildGateIndex(replyWithGates())
	got := idx.roleHolds("ghost")
	if len(got) != 1 || got[0].Passing || got[0].Resource != "cpu" || got[0].Owner != "host-sensor" {
		t.Fatalf("ghost holds = %+v, want its one failing clause from pausedRoles", got)
	}
}

func TestBuildGateIndex_SourceHoldsComeFromGatedBy(t *testing.T) {
	idx := buildGateIndex(replyWithGates())
	got := idx.sourceHolds("feed")
	if len(got) != 1 || got[0].Passing || got[0].Resource != "cpu" || got[0].Level != "HIGH" || got[0].Owner != "host-sensor" {
		t.Fatalf("feed holds = %+v", got)
	}
	if got := idx.sourceHolds("plain"); len(got) != 0 {
		t.Fatalf("plain holds = %+v, want none", got)
	}
	// A role and a source may share a name; the two maps never collide.
	r := replyWithGates()
	r.Sources = append(r.Sources, status.Source{Name: "worker"})
	if got := buildGateIndex(r).sourceHolds("worker"); len(got) != 0 {
		t.Fatalf("source 'worker' picked up the role's holds: %+v", got)
	}
}

func TestBuildGateIndex_NothingGated(t *testing.T) {
	idx := buildGateIndex(StatusReply{})
	if got := idx.roleHolds("x"); got != nil {
		t.Fatalf("empty reply holds = %+v", got)
	}
	if n := idx.gatedRoleCount() + idx.gatedSourceCount(); n != 0 {
		t.Fatalf("gated count = %d, want 0", n)
	}
}

func TestGateIndex_CountsAndBlockingResources(t *testing.T) {
	idx := buildGateIndex(replyWithGates())
	if got := idx.gatedRoleCount(); got != 2 { // worker and ghost
		t.Fatalf("gatedRoleCount = %d, want 2", got)
	}
	if got := idx.gatedSourceCount(); got != 1 {
		t.Fatalf("gatedSourceCount = %d, want 1", got)
	}
	rows := idx.blockingResources()
	// cpu holds worker, ghost and source feed; net (stale) holds worker.
	if len(rows) != 2 || rows[0].Resource != "cpu" || rows[1].Resource != "net" {
		t.Fatalf("blockingResources = %+v, want cpu then net", rows)
	}
	cpu := rows[0]
	if cpu.Level != "HIGH" || cpu.Owner != "host-sensor" || !cpu.Since.Equal(gateSince) {
		t.Fatalf("cpu row = %+v", cpu)
	}
	if len(cpu.Roles) != 2 || cpu.Roles[0] != "ghost" || cpu.Roles[1] != "worker" || len(cpu.Sources) != 1 || cpu.Sources[0] != "feed" {
		t.Fatalf("cpu held = roles %v sources %v, want ghost+worker and feed", cpu.Roles, cpu.Sources)
	}
	if rows[1].Kind != "stale" || len(rows[1].Roles) != 1 {
		t.Fatalf("net row = %+v", rows[1])
	}
}

func TestGateMarker(t *testing.T) {
	level := GateHold{Resource: "cpu", Level: "HIGH", Kind: "level"}
	stale := GateHold{Resource: "net", Kind: "stale"}
	unknown := GateHold{Resource: "gpu", Kind: "unknown"}
	pass := GateHold{Resource: "disk", Level: "OK", Passing: true}
	for _, tc := range []struct {
		name  string
		holds []GateHold
		want  string
	}{
		{"no holds", nil, ""},
		{"only passing", []GateHold{pass}, ""},
		{"level", []GateHold{level}, "gated: cpu=HIGH"},
		{"stale", []GateHold{stale}, "gated: net stale"},
		{"unknown", []GateHold{unknown}, "gated: gpu unknown"},
		{"first failing in clause order, plus the rest", []GateHold{pass, level, stale, unknown}, "gated: cpu=HIGH +2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := gateMarker(tc.holds); got != tc.want {
				t.Fatalf("gateMarker = %q, want %q", got, tc.want)
			}
		})
	}
}

// formatHeld reads as seconds, minutes, hours or days, whichever is the
// largest whole unit, so a gate held for weeks does not read as thousands of
// minutes.
func TestFormatHeld(t *testing.T) {
	for _, tc := range []struct {
		d    time.Duration
		want string
	}{
		{-time.Second, "0s"},
		{42 * time.Second, "42s"},
		{14 * time.Minute, "14m"},
		{59*time.Minute + 59*time.Second, "59m"},
		{3 * time.Hour, "3h"},
		{47 * time.Hour, "47h"},
		{48 * time.Hour, "2d"},
		{15*24*time.Hour + 5*time.Hour, "15d"},
	} {
		if got := formatHeld(tc.d); got != tc.want {
			t.Errorf("formatHeld(%v) = %q, want %q", tc.d, got, tc.want)
		}
	}
}
