package tui

import (
	"strings"
	"testing"
	"time"
)

func detailHolds(now time.Time) []GateHold {
	return []GateHold{
		{
			Clause: "cpu == LOW", Resource: "cpu", Level: "HIGH", Kind: "level", Source: "sensor", Owner: "host-sensor",
			Since: now.Add(-14 * time.Minute), Allowed: []string{"LOW"}, Reading: &LevelReading{Value: 9.5, Unit: "load"},
		},
		{Clause: "net >= UP", Resource: "net", Kind: "stale", Allowed: []string{"UP"}},
		{Clause: "disk >= OK", Resource: "disk", Level: "OK", Passing: true, Allowed: []string{"PLENTY", "OK"}},
	}
}

func TestRenderListenerDetailGated_ListsEveryRequirement(t *testing.T) {
	now := time.Now()
	out := renderListenerDetailGated(Listener{Role: "worker", Enabled: true}, monoTheme, nil, detailHolds(now), now)
	for _, want := range []string{
		"gated: cpu=HIGH +1",            // Health line carries the marker
		"Gates:",                        // the section
		"2 of 3 requirements hold it",   // summary
		"FAIL  cpu == LOW",              // failing clause, in clause order
		"level HIGH",                    // level in force
		"allowed LOW",                   // what would pass
		"set by host-sensor via sensor", // owner and level source
		"held 14m",                      // since
		"9.5 load",                      // reading
		"FAIL  net >= UP",               // stale clause
		"stale",                         // its kind
		"pass  disk >= OK",              // passing clause is listed too
		"level OK",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("detail lacks %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "FAIL  cpu == LOW") > strings.Index(out, "FAIL  net >= UP") {
		t.Fatalf("clauses out of order:\n%s", out)
	}
}

// A role with requirements that all pass says so; a role with none says none;
// the existing renderer (no holds known) is unchanged.
func TestRenderListenerDetailGated_PassingNoneAndUnchanged(t *testing.T) {
	now := time.Now()
	l := Listener{Role: "worker", Enabled: true}
	pass := []GateHold{{Clause: "disk >= OK", Resource: "disk", Level: "OK", Passing: true}}
	if out := renderListenerDetailGated(l, monoTheme, nil, pass, now); !strings.Contains(out, "0 of 1 requirements hold it") ||
		strings.Contains(out, "gated") || !strings.Contains(out, "pass  disk >= OK") {
		t.Fatalf("passing-only detail wrong:\n%s", out)
	}
	if out := renderListenerDetailGated(l, monoTheme, nil, nil, now); !strings.Contains(out, "Gates:") || !strings.Contains(out, "none") {
		t.Fatalf("no-requirements detail wrong:\n%s", out)
	}
	plain := renderListenerDetail(l, monoTheme, nil)
	if strings.Contains(plain, "Gates:") {
		t.Fatalf("the plain renderer must stay unchanged (no Gates section):\n%s", plain)
	}
	// Apart from the Gates section, both renderers print the same lines.
	gated := renderListenerDetailGated(l, monoTheme, nil, nil, now)
	var kept []string
	for _, line := range strings.Split(gated, "\n") {
		if !strings.HasPrefix(line, "Gates:") {
			kept = append(kept, line)
		}
	}
	if got := strings.Join(kept, "\n"); got != plain {
		t.Fatalf("gated renderer differs from the plain one beyond the Gates section:\n%s\n---\n%s", got, plain)
	}
}

func TestRenderSourceDetailGated(t *testing.T) {
	now := time.Now()
	s := Source{Name: "feed", Type: "pull", Mode: "pull", Enabled: true, LastTick: now, ExpectedIntervalMs: 60000}
	out := renderSourceDetailGated(s, now, monoTheme, nil, detailHolds(now)[:1])
	for _, want := range []string{"gated: cpu=HIGH", "Gates:", "1 of 1 requirements hold it", "FAIL  cpu == LOW", "held 14m", "all enabled consumers"} {
		if !strings.Contains(out, want) {
			t.Fatalf("source detail lacks %q:\n%s", want, out)
		}
	}
	if out := renderSourceDetailGated(s, now, monoTheme, nil, nil); !strings.Contains(out, "Gates:") || !strings.Contains(out, "none") {
		t.Fatalf("ungated source detail wrong:\n%s", out)
	}
}

// The drill-down screen shows the gates of the row it drilled from.
func TestDrillDown_ShowsGatesOfTheDrilledRow(t *testing.T) {
	m := gatedModel(t, monoTheme)
	m.focusedPane = paneListeners
	m.enterDrillDown()
	if out := m.renderDrillDown(); !strings.Contains(out, "FAIL  cpu == LOW") {
		t.Fatalf("listener drill-down lacks the gate:\n%s", out)
	}
	m.screen = screenMain
	m.focusedPane = paneSources
	m.enterDrillDown()
	if out := m.renderDrillDown(); !strings.Contains(out, "FAIL  cpu == LOW") {
		t.Fatalf("source drill-down lacks the gate:\n%s", out)
	}
}

// The Gates label lines up with the page's other labels: the listener page pads
// labels to 16 columns, the source page to 15.
func TestGatesSection_LabelAlignsWithThePage(t *testing.T) {
	now := time.Now()
	holds := detailHolds(now)[:1]
	listener := renderListenerDetailGated(Listener{Role: "w", Enabled: true}, monoTheme, nil, holds, now)
	source := renderSourceDetailGated(Source{Name: "s", Type: "pull", Mode: "pull", Enabled: true, LastTick: now, ExpectedIntervalMs: 60000}, now, monoTheme, nil, holds)
	col := func(page, label string) int {
		for _, l := range strings.Split(page, "\n") {
			if strings.HasPrefix(l, label) {
				return len(l) - len(strings.TrimLeft(strings.TrimPrefix(l, label), " "))
			}
		}
		return -1
	}
	// The value column starts where the label's padding ends.
	if a, b := col(listener, "Health:"), col(listener, "Gates:"); a < 0 || a != b {
		t.Fatalf("listener page: Health value column %d, Gates value column %d", a, b)
	}
	if a, b := col(source, "Health:"), col(source, "Gates:"); a < 0 || a != b {
		t.Fatalf("source page: Health value column %d, Gates value column %d", a, b)
	}
}
