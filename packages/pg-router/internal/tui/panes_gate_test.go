package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-router/internal/tui/render"
)

var (
	cpuHold   = GateHold{Clause: "cpu == LOW", Resource: "cpu", Level: "HIGH", Kind: "level"}
	netHold   = GateHold{Clause: "net >= UP", Resource: "net", Kind: "stale"}
	diskPass  = GateHold{Clause: "disk >= OK", Resource: "disk", Level: "OK", Passing: true}
	monoTheme = render.NewTheme(false)
)

func TestListenerRowHealth(t *testing.T) {
	base := Listener{Role: "r", Enabled: true}
	for _, tc := range []struct {
		name  string
		l     Listener
		holds []GateHold
		want  string
	}{
		{"not gated reads as before", base, nil, "ok"},
		{"only passing holds read as before", base, []GateHold{diskPass}, "ok"},
		{"gated ranks above ok", base, []GateHold{cpuHold}, "gated: cpu=HIGH"},
		{"several holds", base, []GateHold{cpuHold, netHold}, "gated: cpu=HIGH +1"},
		{"gated ranks above cooling", Listener{Enabled: true, Backoff: &Backoff{NextEligible: time.Now().Add(time.Minute)}}, []GateHold{cpuHold}, "gated: cpu=HIGH"},
		{"processing suffix kept", Listener{Enabled: true, InFlight: true}, []GateHold{cpuHold}, "gated: cpu=HIGH [processing]"},
		{"busy suffix kept", Listener{Enabled: true, Busy: true}, []GateHold{cpuHold}, "gated: cpu=HIGH [busy]"},
		{"disabled keeps its text and carries the tag", Listener{Enabled: false}, []GateHold{cpuHold}, "disabled [gated]"},
		{"excluded keeps its text and carries the tag", Listener{Enabled: true, Excluded: true}, []GateHold{cpuHold}, "excluded [gated]"},
		{"unavailable keeps its text and carries the tag", Listener{Enabled: true, SelfReportState: "unavailable"}, []GateHold{cpuHold}, "unavailable [gated]"},
		{"disabled and not gated has no tag", Listener{Enabled: false}, []GateHold{diskPass}, "disabled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := listenerRowHealth(tc.l, tc.holds, monoTheme); got != tc.want {
				t.Fatalf("listenerRowHealth = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSourceRowHealth(t *testing.T) {
	now := time.Now()
	fresh := Source{Name: "s", Enabled: true, LastTick: now.Add(-time.Second), ExpectedIntervalMs: 60000}
	failing := fresh
	failing.Failure = &Failure{Count: 3}
	for _, tc := range []struct {
		name  string
		s     Source
		holds []GateHold
		want  string
	}{
		{"not gated reads as before", fresh, nil, "ok"},
		{"gated ranks above ok", fresh, []GateHold{cpuHold}, "gated: cpu=HIGH"},
		{"gated ranks above failing", failing, []GateHold{cpuHold}, "gated: cpu=HIGH"},
		{"processing suffix kept", Source{Enabled: true, InFlight: true, LastTick: now, ExpectedIntervalMs: 60000}, []GateHold{cpuHold}, "gated: cpu=HIGH [processing]"},
		{"disabled keeps its text and carries the tag", Source{Enabled: false}, []GateHold{cpuHold}, "disabled [gated]"},
		{"excluded keeps its text and carries the tag", Source{Enabled: true, Excluded: true}, []GateHold{cpuHold}, "excluded [gated]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := sourceRowHealth(tc.s, now, tc.holds, monoTheme); got != tc.want {
				t.Fatalf("sourceRowHealth = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGateColumnText(t *testing.T) {
	if got := gateColumnText(nil); got != "" {
		t.Fatalf("no holds = %q, want empty", got)
	}
	if got := gateColumnText([]GateHold{diskPass}); got != "" {
		t.Fatalf("passing only = %q, want empty", got)
	}
	if got := gateColumnText([]GateHold{cpuHold, diskPass, netHold}); got != "cpu == LOW; net >= UP" {
		t.Fatalf("gateColumnText = %q, want the failing clauses joined", got)
	}
}

func gatedListeners() ([]Listener, gateIndex) {
	ls := []Listener{{Role: "worker", Enabled: true, Binds: []string{"t.a"}}, {Role: "free", Enabled: true, Binds: []string{"t.b"}}}
	idx := gateIndex{roles: map[string][]GateHold{"worker": {cpuHold, diskPass}}, sources: map[string][]GateHold{}}
	return ls, idx
}

func TestRenderListenersPaneGated_MarksOnlyTheGatedRow(t *testing.T) {
	ls, idx := gatedListeners()
	out := renderListenersPaneGated(ls, render.TierWide, 160, monoTheme, "none", "Listeners", nil, 0, idx, -1)
	lines := strings.Split(out, "\n")
	var worker, free string
	for _, l := range lines {
		switch {
		case strings.Contains(l, "worker"):
			worker = l
		case strings.Contains(l, "free"):
			free = l
		}
	}
	if !strings.Contains(worker, "gated: cpu=HIGH") {
		t.Fatalf("worker row lacks the gated marker:\n%s", out)
	}
	if strings.Contains(free, "gated") {
		t.Fatalf("free row must not be marked gated: %q", free)
	}
	if !strings.Contains(out, "GATE") || !strings.Contains(worker, "cpu == LOW") {
		t.Fatalf("wide tier lacks a GATE column naming the failing clause:\n%s", out)
	}
}

// With nothing gated the pane is byte-identical to the ungated renderer, so no
// blank GATE column ever appears.
func TestRenderListenersPaneGated_NothingGatedChangesNothing(t *testing.T) {
	ls, _ := gatedListeners()
	for _, tier := range []int{render.TierWide, render.TierNarrow, render.TierTiny} {
		want := renderListenersPane(ls, tier, 160, monoTheme, "none", "Listeners", nil, 0)
		got := renderListenersPaneGated(ls, tier, 160, monoTheme, "none", "Listeners", nil, 0, gateIndex{}, -1)
		if got != want {
			t.Fatalf("tier %d: gated renderer with no gates differs:\n%s\n---\n%s", tier, got, want)
		}
	}
}

// A narrow tier keeps the marker in the health column and adds no GATE column.
func TestRenderListenersPaneGated_NarrowTierMarkerOnly(t *testing.T) {
	ls, idx := gatedListeners()
	out := renderListenersPaneGated(ls, render.TierNarrow, 100, monoTheme, "none", "Listeners", nil, 0, idx, -1)
	if !strings.Contains(out, "gated: cpu=HIGH") || strings.Contains(out, "GATE") {
		t.Fatalf("narrow tier want marker and no GATE column:\n%s", out)
	}
}

func TestRenderSourcesPaneGated(t *testing.T) {
	now := time.Now()
	srcs := []Source{
		{Name: "feed", Enabled: true, LastTick: now, ExpectedIntervalMs: 60000},
		{Name: "plain", Enabled: true, LastTick: now, ExpectedIntervalMs: 60000},
	}
	idx := gateIndex{roles: map[string][]GateHold{}, sources: map[string][]GateHold{"feed": {cpuHold}}}
	out := renderSourcesPaneGated(srcs, now, 160, monoTheme, "none", "Sources", 0, idx, -1)
	var feed, plain string
	for _, l := range strings.Split(out, "\n") {
		switch {
		case strings.Contains(l, "feed"):
			feed = l
		case strings.Contains(l, "plain"):
			plain = l
		}
	}
	if !strings.Contains(feed, "gated: cpu=HIGH") || !strings.Contains(feed, "cpu == LOW") {
		t.Fatalf("feed row lacks the marker or the GATE clause:\n%s", out)
	}
	if strings.Contains(plain, "gated") {
		t.Fatalf("plain row must not be gated: %q", plain)
	}
	want := renderSourcesPane(srcs, now, 160, monoTheme, "none", "Sources", 0)
	if got := renderSourcesPaneGated(srcs, now, 160, monoTheme, "none", "Sources", 0, gateIndex{}, -1); got != want {
		t.Fatalf("sources pane with no gates differs from the ungated renderer")
	}
}
