package tui

import (
	"strings"
	"testing"
)

// TestLayoutZones_PinnedNeverDrops is this packet's own red-first test
// [design: Task 4.6 Step 1]: a zone list whose PINNED zones' own combined
// height exceeds the terminal height still renders both pinned zones in
// full, dropping every non-pinned, non-fill zone.
func TestLayoutZones_PinnedNeverDrops(t *testing.T) {
	zones := []zoneSpec{
		{name: "top", content: "TOP-A\nTOP-B\nTOP-C\nTOP-D", pinned: true},
		{name: "attention", content: "ATTN", dropOrder: 1},
		{name: "poll-error", content: "POLLERR", dropOrder: 2},
		{name: "activity", content: "ACTIVITY", dropOrder: 3},
		{name: "listeners", fill: true, renderFill: func(h int) string { return "FILL" }},
		{name: "footer", content: "FOOTER-A\nFOOTER-B\nFOOTER-C", pinned: true},
	}
	// Pinned zones alone total 4+3 = 7 lines; height is only 6.
	got := layoutZones(zones, 40, 6)

	for _, want := range []string{"TOP-A", "TOP-B", "TOP-C", "TOP-D", "FOOTER-A", "FOOTER-B", "FOOTER-C"} {
		if !strings.Contains(got, want) {
			t.Errorf("layoutZones dropped pinned content %q; got:\n%s", want, got)
		}
	}
	for _, dropped := range []string{"ATTN", "POLLERR", "ACTIVITY"} {
		if strings.Contains(got, dropped) {
			t.Errorf("layoutZones kept non-pinned, non-fill zone %q it should have dropped; got:\n%s", dropped, got)
		}
	}
}

// TestHighestPriorityDroppable_NeverReturnsPinnedOrFill is the drop
// search's own acceptance bar: it never returns a pinned OR fill zone's
// index, even when every non-pinned/non-fill zone has already been
// removed.
func TestHighestPriorityDroppable_NeverReturnsPinnedOrFill(t *testing.T) {
	zones := []zoneSpec{
		{name: "top", pinned: true},
		{name: "fill", fill: true},
		{name: "footer", pinned: true},
	}
	if idx := highestPriorityDroppable(zones); idx != -1 {
		t.Fatalf("highestPriorityDroppable = %d, want -1 (only pinned/fill zones present)", idx)
	}

	mixed := []zoneSpec{
		{name: "top", pinned: true},
		{name: "attention", dropOrder: 1},
		{name: "activity", dropOrder: 3},
		{name: "fill", fill: true},
		{name: "footer", pinned: true},
	}
	idx := highestPriorityDroppable(mixed)
	if idx < 0 || mixed[idx].pinned || mixed[idx].fill {
		t.Fatalf("highestPriorityDroppable returned index %d (%+v), want the smallest-dropOrder non-pinned/non-fill zone", idx, mixed[idx])
	}
	if mixed[idx].name != "attention" {
		t.Errorf("highestPriorityDroppable = %q, want %q (smallest dropOrder)", mixed[idx].name, "attention")
	}
}

// TestLayoutZones_BelowFloorOnlyPinnedRender pins the design's own literal
// floor: below terminal height 4, only the two pinned zones render --
// even the fill zone is dropped [design: Task 4.6 Interfaces].
func TestLayoutZones_BelowFloorOnlyPinnedRender(t *testing.T) {
	zones := []zoneSpec{
		{name: "top", content: "TOP", pinned: true},
		{name: "activity", content: "ACTIVITY", dropOrder: 3},
		{name: "fill", fill: true, renderFill: func(h int) string { return "FILL-CONTENT" }},
		{name: "footer", content: "FOOTER", pinned: true},
	}
	for _, h := range []int{1, 2, 3} {
		got := layoutZones(zones, 40, h)
		if !strings.Contains(got, "TOP") {
			t.Errorf("height=%d: pinned zone TOP missing; got %q", h, got)
		}
		if strings.Contains(got, "FILL-CONTENT") {
			t.Errorf("height=%d: fill zone rendered below the pinnedFloorHeight; got %q", h, got)
		}
		if strings.Contains(got, "ACTIVITY") {
			t.Errorf("height=%d: non-pinned zone rendered below the pinnedFloorHeight; got %q", h, got)
		}
	}
}

// TestLayoutZones_NormalCaseExactHeight is the ordinary (non-pathological)
// case: with enough height for everything, layoutZones returns exactly
// `height` lines and drops nothing.
func TestLayoutZones_NormalCaseExactHeight(t *testing.T) {
	zones := []zoneSpec{
		{name: "top", content: "TOP", pinned: true},
		{name: "attention", content: "ATTN", dropOrder: 1},
		{name: "fill", fill: true, renderFill: func(h int) string {
			lines := make([]string, h)
			for i := range lines {
				lines[i] = "ROW"
			}
			return strings.Join(lines, "\n")
		}},
		{name: "footer", content: "FOOTER", pinned: true},
	}
	got := layoutZones(zones, 40, 10)
	gotLines := strings.Split(got, "\n")
	if len(gotLines) != 10 {
		t.Fatalf("layoutZones returned %d lines, want exactly 10; got:\n%s", len(gotLines), got)
	}
	for _, want := range []string{"TOP", "ATTN", "FOOTER"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing zone %q; got:\n%s", want, got)
		}
	}
}

// TestLayoutZones_DropsLowestPriorityFirst exercises the drop order itself
// under moderate height pressure: with just enough height pressure to
// force ONE drop, the smallest-dropOrder zone (attention) goes, not a
// higher-priority one (activity).
func TestLayoutZones_DropsLowestPriorityFirst(t *testing.T) {
	zones := []zoneSpec{
		{name: "top", content: "TOP", pinned: true},
		{name: "attention", content: "ATTN", dropOrder: 1},
		{name: "activity", content: "ACTIVITY", dropOrder: 3},
		{name: "fill", fill: true, renderFill: func(h int) string { return "FILL" }},
		{name: "footer", content: "FOOTER", pinned: true},
	}
	// top(1) + attn(1) + activity(1) + footer(1) = 4 lines used; height=4
	// leaves 0 for fill -- forces exactly one drop (attention, the
	// smallest dropOrder) so fill gets >=1 row.
	got := layoutZones(zones, 40, 4)
	if strings.Contains(got, "ATTN") {
		t.Errorf("expected the lowest-priority zone (attention) to drop first; got:\n%s", got)
	}
	if !strings.Contains(got, "ACTIVITY") {
		t.Errorf("expected activity (higher priority than attention) to survive; got:\n%s", got)
	}
}

// TestLayoutZones_ExactFitNoStrayBlankLine is bead pg2-x9w25's regression
// guard for the off-by-one this bead found in concatZones: a terminal sized
// to EXACTLY fit the pinned zones (bodyHeight lands on precisely 0, not
// negative -- the fill zone gets no rows but the pinned zones alone
// consume the full requested height) must render exactly `height` lines,
// not height+1. Before the fix, concatZones appended an empty string for
// the un-rendered fill zone, and strings.Join still inserted a "\n"
// separator around that empty part -- one stray blank line, making the
// output taller than m.height even though every zone's own math looked
// correct. That is exactly the kind of "frame one line taller than
// budgeted" overflow that, without tea.WithAltScreen(), manifests as the
// top of the frame scrolling off.
func TestLayoutZones_ExactFitNoStrayBlankLine(t *testing.T) {
	zones := []zoneSpec{
		{name: "top", content: "T1\nT2\nT3", pinned: true},
		{name: "fill", fill: true, renderFill: func(int) string { return "FILL" }},
		{name: "footer", content: "F1", pinned: true},
	}
	// Pinned zones alone total 3+1 = 4 lines; height is also 4, so
	// bodyHeight computes to exactly 0 (not negative) -- the fill zone
	// renders nothing, but that must not add a row of its own.
	got := layoutZones(zones, 40, 4)
	gotLines := strings.Split(got, "\n")
	if len(gotLines) != 4 {
		t.Fatalf("layoutZones returned %d lines, want exactly 4 (no stray blank line for the empty fill zone); got:\n%q", len(gotLines), got)
	}
	if strings.Contains(got, "FILL") {
		t.Errorf("fill zone should not have rendered content when bodyHeight == 0; got:\n%q", got)
	}
	for _, want := range []string{"T1", "T2", "T3", "F1"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing pinned content %q; got:\n%q", want, got)
		}
	}
}

// TestLayoutZones_HeadlessModeConcatenatesWithNoDropping (height == 0) is
// the test/headless escape hatch: every zone renders in source order, with
// no dropping or padding.
func TestLayoutZones_HeadlessModeConcatenatesWithNoDropping(t *testing.T) {
	zones := []zoneSpec{
		{name: "top", content: "TOP", pinned: true},
		{name: "attention", content: "ATTN", dropOrder: 1},
		{name: "footer", content: "FOOTER", pinned: true},
	}
	got := layoutZones(zones, 40, 0)
	for _, want := range []string{"TOP", "ATTN", "FOOTER"} {
		if !strings.Contains(got, want) {
			t.Errorf("headless mode dropped %q; got %q", want, got)
		}
	}
}

// box returns an n-line block: a top border, n-2 body lines named prefix1..,
// and a bottom border, so a clamp can be told from a drop by its borders.
func box(prefix string, n int) string {
	lines := []string{"┌" + prefix}
	for i := 1; i <= n-2; i++ {
		lines = append(lines, prefix+strings.Repeat("x", i))
	}
	lines = append(lines, "└"+prefix)
	return strings.Join(lines, "\n")
}

func fillOf(n int) func(h int) string {
	return func(h int) string {
		if h <= 0 || h > n {
			h = n
		}
		return box("FILL", h)
	}
}

func clampable(name string, n, dropOrder int) zoneSpec {
	return zoneSpec{
		name: name, content: box(name, n), dropOrder: dropOrder, minLines: 4,
		renderClamped: func(maxLines int) string { return clampBlock(box(name, n), maxLines) },
	}
}

// When the fill zone would get less than its floor, clampable zones shrink first
// (smallest dropOrder first) instead of the fill zone collapsing to the rest.
func TestLayoutZones_ClampsUnfocusedBeforeStarvingTheFill(t *testing.T) {
	zones := []zoneSpec{
		{name: "top", content: "TOP", pinned: true},
		clampable("ACT", 12, 1),
		{name: "fill", fill: true, renderFill: fillOf(14)},
		{name: "footer", content: "FOOT", pinned: true},
	}
	// Height 20: pinned 2 + ACT 12 leaves the fill 6 lines of its 14 (floor is 8).
	got := layoutZones(zones, 60, 20)
	lines := strings.Split(got, "\n")
	if len(lines) != 20 {
		t.Fatalf("got %d lines, want exactly the height 20:\n%s", len(lines), got)
	}
	fill := 0
	for _, l := range lines {
		if strings.Contains(l, "FILL") {
			fill++
		}
	}
	if fill < fillFloorLines {
		t.Fatalf("fill got %d lines, want at least its floor %d:\n%s", fill, fillFloorLines, got)
	}
	if !strings.Contains(got, "ACT") || !strings.Contains(got, "more") {
		t.Fatalf("the unfocused zone should be clamped (still visible, with a more-line), not dropped:\n%s", got)
	}
}

// A clamp never goes below the zone's own minimum; past that the zone drops.
func TestLayoutZones_ClampStopsAtMinThenDrops(t *testing.T) {
	zones := []zoneSpec{
		{name: "top", content: "TOP", pinned: true},
		clampable("ACT", 12, 1),
		{name: "fill", fill: true, renderFill: fillOf(14)},
		{name: "footer", content: "FOOT", pinned: true},
	}
	got := layoutZones(zones, 60, 8) // 2 pinned + 6: the fill floor cannot be met even with ACT at 4
	if n := len(strings.Split(got, "\n")); n != 8 {
		t.Fatalf("got %d lines, want 8:\n%s", n, got)
	}
	if !strings.Contains(got, "FILL") {
		t.Fatalf("the fill zone must survive:\n%s", got)
	}
}

// With room for everything nothing is clamped.
func TestLayoutZones_NoClampWhenEverythingFits(t *testing.T) {
	zones := []zoneSpec{
		{name: "top", content: "TOP", pinned: true},
		clampable("ACT", 6, 1),
		{name: "fill", fill: true, renderFill: fillOf(10)},
		{name: "footer", content: "FOOT", pinned: true},
	}
	got := layoutZones(zones, 60, 40)
	if strings.Contains(got, "more") {
		t.Fatalf("nothing should be clamped with room to spare:\n%s", got)
	}
}

// The regression the operator reported: the focused fill zone must never be
// shorter than an unfocused zone that holds no more rows than it does.
func TestLayoutZones_FocusedNeverSmallerThanUnfocused(t *testing.T) {
	for height := 8; height <= 40; height++ {
		zones := []zoneSpec{
			{name: "top", content: "TOP", pinned: true},
			clampable("ACT", 12, 1),
			{name: "fill", fill: true, renderFill: fillOf(12)},
			{name: "footer", content: "FOOT", pinned: true},
		}
		got := layoutZones(zones, 60, height)
		var fill, act int
		for _, l := range strings.Split(got, "\n") {
			switch {
			case strings.Contains(l, "FILL"):
				fill++
			case strings.Contains(l, "ACT"):
				act++
			}
		}
		if act > fill && fill < 12 {
			t.Fatalf("height %d: unfocused ACT shows %d lines but the focused fill only %d:\n%s", height, act, fill, got)
		}
	}
}

func TestClampBlock(t *testing.T) {
	b := box("B", 10)
	if got := clampBlock(b, 10); got != b {
		t.Fatalf("a block that fits is unchanged, got:\n%s", got)
	}
	got := clampBlock(b, 5)
	lines := strings.Split(got, "\n")
	if len(lines) != 5 || !strings.HasPrefix(lines[0], "┌") || !strings.HasPrefix(lines[4], "└") || !strings.Contains(lines[3], "more") {
		t.Fatalf("clamp to 5 should keep both borders and say how much is hidden:\n%s", got)
	}
	if got := clampBlock(b, 0); got != b {
		t.Fatalf("maxLines 0 is unbounded, got:\n%s", got)
	}
}
