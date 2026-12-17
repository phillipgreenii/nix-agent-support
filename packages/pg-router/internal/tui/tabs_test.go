package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/phillipgreenii/pg-router/internal/tui/render"
)

func press(m *Model, key string) {
	switch key {
	case "tab":
		_, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	case "shift+tab":
		_, _ = m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	case "up":
		_, _ = m.Update(tea.KeyMsg{Type: tea.KeyUp})
	case "down":
		_, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	case "enter":
		_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	case "esc":
		_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	default:
		_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
	}
}

func tabsModel(t *testing.T) *Model {
	t.Helper()
	m := gatedModel(t, render.NewTheme(false))
	m.screen = screenMain
	return m
}

func TestNewModel_StartsOnTheOverviewTab(t *testing.T) {
	m := newTestModel(nil)
	if got := tabOf(m.focusedPane); got != tabOverview {
		t.Fatalf("a new model shows tab %d, want Overview (%d)", got, tabOverview)
	}
}

func TestNumberKeysJumpToTabs(t *testing.T) {
	m := tabsModel(t)
	for _, tc := range []struct {
		key  string
		want int
	}{{"2", tabListeners}, {"3", tabSources}, {"1", tabOverview}} {
		press(m, tc.key)
		if got := tabOf(m.focusedPane); got != tc.want {
			t.Fatalf("key %q: tab = %d, want %d", tc.key, got, tc.want)
		}
	}
}

func TestTabKeysCycleTabsAndWrap(t *testing.T) {
	m := tabsModel(t)
	for _, want := range []int{tabListeners, tabSources, tabOverview} {
		press(m, "tab")
		if got := tabOf(m.focusedPane); got != want {
			t.Fatalf("tab: got %d, want %d", got, want)
		}
	}
	for _, want := range []int{tabSources, tabListeners, tabOverview} {
		press(m, "shift+tab")
		if got := tabOf(m.focusedPane); got != want {
			t.Fatalf("shift+tab: got %d, want %d", got, want)
		}
	}
}

// Tab keys only act on the main screen: inside a drill-down they change nothing.
func TestTabKeysAreInertOutsideTheMainScreen(t *testing.T) {
	m := tabsModel(t)
	press(m, "2")
	press(m, "enter")
	if m.screen != screenDrillDown {
		t.Fatalf("enter on the Listeners tab did not drill down (screen %v)", m.screen)
	}
	before := m.focusedPane
	press(m, "3")
	press(m, "tab")
	if m.focusedPane != before {
		t.Fatalf("a tab key moved focus inside a drill-down")
	}
}

func TestTabBar_NamesTabsMarksTheActiveOneAndCountsGated(t *testing.T) {
	m := tabsModel(t)
	bar := renderTabBar(buildGateIndex(m.reply), m.focusedPane, m.theme)
	for _, want := range []string{"1 Overview", "2 Listeners (2 gated)", "3 Sources (1 gated)"} {
		if !strings.Contains(bar, want) {
			t.Fatalf("tab bar lacks %q:\n%s", want, bar)
		}
	}
	if !strings.Contains(bar, "[1 Overview]") {
		t.Fatalf("the active tab must be bracketed:\n%s", bar)
	}
	press(m, "3")
	bar = renderTabBar(buildGateIndex(m.reply), m.focusedPane, m.theme)
	if !strings.Contains(bar, "[3 Sources (1 gated)]") || strings.Contains(bar, "[1 Overview]") {
		t.Fatalf("the bracket must follow the active tab:\n%s", bar)
	}
	if bar := renderTabBar(gateIndex{}, paneQueues, m.theme); strings.Contains(bar, "gated") {
		t.Fatalf("no badge when nothing is gated:\n%s", bar)
	}
}

func TestRenderMain_EachTabShowsOnlyItsOwnContent(t *testing.T) {
	m := tabsModel(t)
	m.height = 80
	m.reply.Queues = []Queue{{Type: "t.a", Depth: 2}}

	overview := m.renderMain()
	for _, want := range []string{"Gates", "Queues", "Activity", "cpu"} {
		if !strings.Contains(overview, want) {
			t.Fatalf("Overview lacks %q:\n%s", want, overview)
		}
	}
	for _, not := range []string{"ROLE", "SINCE LAST TICK"} {
		if strings.Contains(overview, not) {
			t.Fatalf("Overview must not hold the %q table:\n%s", not, overview)
		}
	}

	press(m, "2")
	listeners := m.renderMain()
	if !strings.Contains(listeners, "ROLE") || !strings.Contains(listeners, "gated: cpu=HIGH") {
		t.Fatalf("Listeners tab lacks the table or the marker:\n%s", listeners)
	}
	for _, not := range []string{"Queues", "Activity", "SINCE LAST TICK"} {
		if strings.Contains(listeners, not) {
			t.Fatalf("Listeners tab must not hold %q:\n%s", not, listeners)
		}
	}

	press(m, "3")
	sources := m.renderMain()
	if !strings.Contains(sources, "SOURCE ") || !strings.Contains(sources, "feed") {
		t.Fatalf("Sources tab lacks its table:\n%s", sources)
	}
	for _, not := range []string{"Queues", "Activity", "ROLE"} {
		if strings.Contains(sources, not) {
			t.Fatalf("Sources tab must not hold %q:\n%s", not, sources)
		}
	}
}

// The Listeners table fills the body, never a collapsed remainder.
func TestRenderMain_SingleTableTabFillsTheBody(t *testing.T) {
	m := tabsModel(t)
	m.height = 30
	m.reply.Listeners = nil
	for i := 0; i < 20; i++ {
		m.reply.Listeners = append(m.reply.Listeners, Listener{Role: "role" + string(rune('a'+i)), Enabled: true})
	}
	press(m, "2")
	out := m.renderMain()
	if got := strings.Count(out, "role"); got < 15 {
		t.Fatalf("only %d of 20 rows shown in a 30-line screen:\n%s", got, out)
	}
}

func TestRowCursor_MovesWithinTheTableAndClamps(t *testing.T) {
	m := tabsModel(t)
	m.reply.Listeners = []Listener{{Role: "a", Enabled: true}, {Role: "b", Enabled: true}, {Role: "c", Enabled: true}}
	press(m, "2")
	if m.listenerCursor != 0 {
		t.Fatalf("cursor starts at %d, want 0", m.listenerCursor)
	}
	press(m, "down")
	press(m, "j")
	press(m, "down") // clamps at the last row
	if m.listenerCursor != 2 {
		t.Fatalf("cursor = %d, want 2 (clamped)", m.listenerCursor)
	}
	press(m, "up")
	press(m, "k")
	press(m, "k") // clamps at the first row
	if m.listenerCursor != 0 {
		t.Fatalf("cursor = %d, want 0 (clamped)", m.listenerCursor)
	}
	// The Sources tab has its own cursor.
	press(m, "3")
	press(m, "down")
	if m.sourceCursor != 1 || m.listenerCursor != 0 {
		t.Fatalf("source cursor %d listener cursor %d, want 1 and 0", m.sourceCursor, m.listenerCursor)
	}
	// Overview has no row cursor: the keys do nothing there.
	press(m, "1")
	press(m, "down")
	if m.listenerCursor != 0 || m.sourceCursor != 1 {
		t.Fatalf("a cursor key on Overview moved a table cursor")
	}
}

func TestRowCursor_IsDrawnOnTheSelectedRow(t *testing.T) {
	m := tabsModel(t)
	m.reply.Listeners = []Listener{{Role: "alpha", Enabled: true}, {Role: "beta", Enabled: true}}
	press(m, "2")
	press(m, "down")
	var alpha, beta string
	for _, l := range strings.Split(m.renderMain(), "\n") {
		switch {
		case strings.Contains(l, "alpha"):
			alpha = l
		case strings.Contains(l, "beta"):
			beta = l
		}
	}
	if !strings.Contains(beta, "▸") || strings.Contains(alpha, "▸") {
		t.Fatalf("cursor should be on beta only:\nalpha: %q\nbeta: %q", alpha, beta)
	}
}

func TestEnter_OpensTheRowUnderTheCursorAndEscKeepsTheTab(t *testing.T) {
	m := tabsModel(t)
	m.reply.Listeners = []Listener{{Role: "alpha", Enabled: true}, {Role: "beta", Enabled: true}}
	press(m, "2")
	press(m, "down")
	press(m, "enter")
	if m.screen != screenDrillDown || m.drillKind != rowListener || m.drillIndex != 1 {
		t.Fatalf("screen %v kind %v index %d, want a listener drill-down on row 1", m.screen, m.drillKind, m.drillIndex)
	}
	if !strings.Contains(m.renderDrillDown(), "beta") {
		t.Fatalf("drill-down does not show the row under the cursor:\n%s", m.renderDrillDown())
	}
	press(m, "esc")
	if m.screen != screenMain || tabOf(m.focusedPane) != tabListeners {
		t.Fatalf("esc returned to screen %v tab %d, want the Listeners tab", m.screen, tabOf(m.focusedPane))
	}
	// [ and ] still step siblings inside a drill-down.
	press(m, "enter")
	press(m, "[")
	if m.drillIndex != 0 {
		t.Fatalf("[ did not step to the previous sibling (index %d)", m.drillIndex)
	}
}

// A poll that shrinks the table leaves the cursor on a real row.
func TestRowCursor_ClampsWhenTheTableShrinks(t *testing.T) {
	m := tabsModel(t)
	m.reply.Listeners = []Listener{{Role: "a", Enabled: true}, {Role: "b", Enabled: true}, {Role: "c", Enabled: true}}
	press(m, "2")
	press(m, "down")
	press(m, "down")
	m.reply.Listeners = m.reply.Listeners[:1]
	press(m, "enter")
	if m.drillIndex != 0 {
		t.Fatalf("drillIndex = %d, want the cursor clamped to the last row (0)", m.drillIndex)
	}
}

func TestGatesBlock_ListsEachBlockingResource(t *testing.T) {
	out := renderGatesBlock(buildGateIndex(replyWithGates()), 160, monoTheme)
	for _, want := range []string{"Gates", "RESOURCE", "cpu", "HIGH", "host-sensor", "ghost", "worker", "feed", "net", "stale"} {
		if !strings.Contains(out, want) {
			t.Fatalf("Gates block lacks %q:\n%s", want, out)
		}
	}
	if empty := renderGatesBlock(gateIndex{}, 160, monoTheme); !strings.Contains(empty, "No gates holding anything") {
		t.Fatalf("empty Gates block wrong:\n%s", empty)
	}
}
