package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/phillipgreenii/pg-router/internal/textsafe"
	"github.com/phillipgreenii/pg-router/internal/tui/render"
)

// The three tabs, in display order. A tab is not separate state: it is the pane
// that has focus (Model.focusedPane), so the existing focus, drill-down and
// render code keeps one source of truth. Overview's focusable pane is Queues;
// Listeners and Sources each have their own table.
const (
	tabOverview int = iota
	tabListeners
	tabSources
	tabCount
)

// paneOverview is the pane whose focus means the Overview tab is showing.
const paneOverview = paneQueues

// tabPanes lists, per tab in display order, the pane whose focus selects it.
var tabPanes = [tabCount]int{paneOverview, paneListeners, paneSources}

// tabOf returns the tab a focused pane belongs to.
func tabOf(pane int) int {
	for t, p := range tabPanes {
		if p == pane {
			return t
		}
	}
	return tabOverview
}

// paneOfTab returns the pane whose focus selects the tab.
func paneOfTab(tab int) int { return tabPanes[((tab%tabCount)+tabCount)%tabCount] }

// renderTabBar renders the one-line tab bar: each tab numbered for its jump key,
// the active one in brackets, and a "(N gated)" badge on the Listeners and
// Sources tabs while that many of their rows are held by a level requirement.
func renderTabBar(gates gateIndex, focusedPane int, theme render.Theme) string {
	active := tabOf(focusedPane)
	labels := [tabCount]string{"Overview", "Listeners", "Sources"}
	counts := [tabCount]int{0, gates.gatedRoleCount(), gates.gatedSourceCount()}
	parts := make([]string, 0, tabCount)
	for t := 0; t < tabCount; t++ {
		label := fmt.Sprintf("%d %s", t+1, labels[t])
		if counts[t] > 0 {
			label += " " + theme.Paused.Render(fmt.Sprintf("(%d gated)", counts[t]))
		}
		if t == active {
			label = "[" + label + "]"
		} else {
			label = " " + label + " "
		}
		parts = append(parts, label)
	}
	return " " + strings.Join(parts, "  ")
}

// renderGatesBlock renders the Overview's Gates summary: one row per resource
// that currently holds a role or a source, with its level, who set it, how long
// it has held and what it holds. The empty state says nothing is held.
func renderGatesBlock(gates gateIndex, width int, theme render.Theme) string {
	rows := make([][]string, 0)
	for _, r := range gates.blockingResources() {
		level := r.Level
		switch r.Kind {
		case "stale", "unknown":
			level = r.Kind
		}
		setBy := "-"
		if r.Owner != "" {
			setBy = r.Owner
			if r.Source != "" {
				setBy += " via " + r.Source
			}
		}
		heldFor := "-"
		if !r.Since.IsZero() {
			heldFor = formatHeld(time.Since(r.Since))
		}
		var holds []string
		if len(r.Roles) > 0 {
			holds = append(holds, "roles: "+strings.Join(r.Roles, ", "))
		}
		if len(r.Sources) > 0 {
			holds = append(holds, "sources: "+strings.Join(r.Sources, ", "))
		}
		rows = append(rows, []string{
			textsafe.Sanitize(r.Resource),
			theme.Paused.Render(textsafe.Sanitize(level)),
			textsafe.Sanitize(setBy),
			heldFor,
			textsafe.Sanitize(strings.Join(holds, "; ")),
		})
	}
	return renderPaneBox("Gates", []string{"RESOURCE", "LEVEL", "SET BY", "HELD FOR", "HOLDS"},
		[]int{10, 8, 20, 8, 24}, rows, "No gates holding anything", width, 0)
}

// cursorFor is the row cursor a table renders with: the selected row clamped to
// the table (so a poll that shrank it still shows a real row selected), or -1 for
// an empty table, which draws no cursor gutter.
func (m *Model) cursorFor(rows, cursor int) int {
	if rows <= 0 {
		return -1
	}
	return clampCursor(cursor, rows)
}
