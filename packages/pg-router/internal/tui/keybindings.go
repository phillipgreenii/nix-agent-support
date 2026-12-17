// Package tui implements pg-router's operator-facing terminal UI. This file
// (Task 4.8) carries the keybinding table: every key the design names
// (P, g, l, ?, tab/shift+tab, enter, [/], esc, q), plus the "R"
// sub-binding documented alongside g ("R = resume-all inside the
// modal") [design: Task 4.8 Files]. Mirrors pa-monitor's own keybindings.go (packages/pa-monitor/internal/
// tui/keybindings.go) shape exactly: a Binding table drives both Update's
// keypress dispatch (model.go) and the [?] help modal (help.go's
// bindingsToHelpRows) from one source of truth.
package tui

import (
	tea "github.com/charmbracelet/bubbletea"
)

// Binding registers one keybinding with its display description and
// handler. All TUI keypress dispatch flows through Bindings (model.go's
// Update) -- adding a new key means appending here, and the [?] help
// modal picks it up automatically.
type Binding struct {
	Keys        []string             // bubbletea key strings; e.g. ["q", "ctrl+c"]
	Description string               // shown in the [?] modal
	Handle      func(*Model) tea.Cmd // returns a tea.Cmd if any (nil otherwise)
}

// Bindings is the canonical, ordered keybinding list. Order matters: first
// match wins in dispatch, and rows render in this order in the help modal.
//
// tab/shift+tab delegate to Model.stepFocus (below), which cycles
// Model.focusedPane through the three zone-ladder panes -- pg2-ctqpj's fix:
// Task 4.6 had delivered only the RENDERING side of pane focus, leaving
// these two keys dead (no screen ever showed anything but the Listeners
// pane focused, and Enter could therefore only ever drill into Listeners).
// enter/[/] delegate to drilldown.go's Model.enterDrillDown/stepSibling
// (Task 4.7).
var Bindings = []Binding{
	{Keys: []string{"P"}, Description: "Pause or resume the whole pool (waits for confirmation)", Handle: (*Model).handleToggleOperatorGate},
	{Keys: []string{"g"}, Description: "Gates modal", Handle: handleOpenGatesModal},
	{Keys: []string{"l"}, Description: "Legend", Handle: handleOpenLegend},
	{Keys: []string{"!"}, Description: "Problems (aggregated diagnostics)", Handle: handleOpenProblems},
	{Keys: []string{"?"}, Description: "Help", Handle: handleOpenHelp},
	{Keys: []string{"c"}, Description: "Compact the queue log: shows a dry run first, then asks to confirm", Handle: handleOpenLogCompact},
	{Keys: []string{"y"}, Description: "Confirm the compaction (inside the Compact modal)", Handle: handleConfirmLogCompact},
	{Keys: []string{"a"}, Description: "Activity history (full ring window, not just the pane's 8)", Handle: handleOpenActivityHistory},
	{Keys: []string{"1"}, Description: "Overview tab (gates, queues, activity)", Handle: handleJumpOverview},
	{Keys: []string{"2"}, Description: "Listeners tab", Handle: handleJumpListeners},
	{Keys: []string{"3"}, Description: "Sources tab", Handle: handleJumpSources},
	{Keys: []string{"tab"}, Description: "Next tab", Handle: handleFocusNext},
	{Keys: []string{"shift+tab"}, Description: "Previous tab", Handle: handleFocusPrev},
	{Keys: []string{"down", "j"}, Description: "Select the next row (Listeners and Sources tabs)", Handle: handleCursorDown},
	{Keys: []string{"up", "k"}, Description: "Select the previous row (Listeners and Sources tabs)", Handle: handleCursorUp},
	{Keys: []string{"enter"}, Description: "Drill into the selected listener/source row, or the first queue on Overview", Handle: handleEnterDrillDown},
	{Keys: []string{"["}, Description: "Previous sibling row (drill-down)", Handle: handlePrevSibling},
	{Keys: []string{"]"}, Description: "Next sibling row (drill-down)", Handle: handleNextSibling},
	{Keys: []string{"esc"}, Description: "Close modal / back one level (never quits at root)", Handle: handleEsc},
	{Keys: []string{"q", "ctrl+c"}, Description: "Quit, even inside a modal", Handle: handleQuit},
	{Keys: []string{"R"}, Description: "Resume all (inside the Gates modal)", Handle: handleResumeAllGates},
}

// --- Handlers (one per Binding, except the gate-toggle ones in gates.go) ---

// openModal opens kind as a full-screen takeover, remembering the screen
// that was active beforehand (unless a modal is ALREADY open, in which
// case that earlier-remembered screen is still the right one to restore --
// e.g. pressing l while the help modal is open must still restore
// whatever was showing before ? was pressed, not the help modal itself).
func (m *Model) openModal(kind ModalKind) {
	if m.activeModal == ModalNone {
		m.preModalScreen = m.screen
	}
	m.activeModal = kind
	m.modalScrollOffset = 0
	m.screen = screenModal
}

func handleOpenGatesModal(m *Model) tea.Cmd {
	m.openModal(ModalGates)
	return nil
}

func handleOpenLegend(m *Model) tea.Cmd {
	m.openModal(ModalLegend)
	return nil
}

func handleOpenHelp(m *Model) tea.Cmd {
	m.openModal(ModalHelp)
	return nil
}

// handleOpenProblems implements the "!" key (bead pg2-5l2he): opens the
// aggregated problems/diagnostics modal (problems.go's renderProblemsModal).
// "!" is chosen to mirror attentionLine's own "! " marker (liveness.go) --
// the same glyph the banner already uses to flag that something needs
// attention now names the key that shows the full detail behind it. Additive
// only, per openModal's own shared contract: it does not touch the banner,
// the Gates modal, the Legend modal, or drilldown.
func handleOpenProblems(m *Model) tea.Cmd {
	m.openModal(ModalProblems)
	return nil
}

// handleFocusNext / handleFocusPrev implement tab/shift+tab: they step to the
// next or previous TAB (Overview, Listeners, Sources, wrapping), which is the
// focused pane (tabs.go). Like the jump keys and the row cursor they fire only
// on screenMain, the one screen they can affect, matching enterDrillDown and
// stepSibling's own guards for their screens.
func handleFocusNext(m *Model) tea.Cmd { return m.stepFocus(1) }
func handleFocusPrev(m *Model) tea.Cmd { return m.stepFocus(-1) }

func handleJumpOverview(m *Model) tea.Cmd  { return m.jumpTab(tabOverview) }
func handleJumpListeners(m *Model) tea.Cmd { return m.jumpTab(tabListeners) }
func handleJumpSources(m *Model) tea.Cmd   { return m.jumpTab(tabSources) }

// stepFocus moves to the next (delta +1) or previous (delta -1) tab, wrapping at
// either end: the tabs are a ring, unlike stepSibling's row stepping, which
// clamps (ux-12, drilldown.go).
func (m *Model) stepFocus(delta int) tea.Cmd {
	if m.screen != screenMain {
		return nil
	}
	m.focusedPane = paneOfTab(tabOf(m.focusedPane) + delta)
	return nil
}

// jumpTab shows the given tab; a no-op outside screenMain.
func (m *Model) jumpTab(tab int) tea.Cmd {
	if m.screen != screenMain {
		return nil
	}
	m.focusedPane = paneOfTab(tab)
	return nil
}

func handleCursorDown(m *Model) tea.Cmd { return m.moveCursor(1) }
func handleCursorUp(m *Model) tea.Cmd   { return m.moveCursor(-1) }

// moveCursor moves the selected row of the table the current tab shows (Listeners
// or Sources), clamping at both ends; a no-op on Overview, which has no row
// cursor, and outside screenMain.
func (m *Model) moveCursor(delta int) tea.Cmd {
	if m.screen != screenMain {
		return nil
	}
	switch tabOf(m.focusedPane) {
	case tabListeners:
		m.listenerCursor = clampCursor(m.listenerCursor+delta, len(m.reply.Listeners))
	case tabSources:
		m.sourceCursor = clampCursor(m.sourceCursor+delta, len(m.reply.Sources))
	}
	return nil
}

// clampCursor keeps a row index inside a table of n rows (0 when it is empty).
func clampCursor(i, n int) int {
	if n <= 0 {
		return 0
	}
	return max(0, min(i, n-1))
}

// handleEnterDrillDown implements the design's enter row: delegates to
// Model.enterDrillDown (drilldown.go, Task 4.7), which itself no-ops
// outside screenMain or on a non-focusable row (comp-6).
func handleEnterDrillDown(m *Model) tea.Cmd { return m.enterDrillDown() }

// handlePrevSibling / handleNextSibling implement the design's "[" / "]"
// row: delegate to Model.stepSibling (drilldown.go, Task 4.7), which
// itself no-ops outside screenDrillDown.
func handlePrevSibling(m *Model) tea.Cmd { return m.stepSibling(-1) }
func handleNextSibling(m *Model) tea.Cmd { return m.stepSibling(1) }

// handleEsc closes an open modal (restoring the screen that was active
// before it opened) or, with no modal open, exits drill-down back to
// screenMain (Task 4.7's own row in the design's screen transition table:
// "drill-down ... Exited by: esc"). With neither a modal nor drill-down
// open, esc is a no-op -- it must never quit at root [design: Task 4.8
// Files; Task 4.7].
func handleEsc(m *Model) tea.Cmd {
	if m.activeModal != ModalNone {
		m.activeModal = ModalNone
		m.modalScrollOffset = 0
		m.screen = m.preModalScreen
		return nil
	}
	if m.screen == screenDrillDown {
		m.screen = screenMain
		return nil
	}
	return nil
}

// handleQuit implements the design's q row: quits unconditionally, even
// inside a modal -- Bindings dispatch (model.go's Update) reaches this
// Binding regardless of m.screen/m.activeModal, so no special-casing is
// needed here to satisfy that.
func handleQuit(m *Model) tea.Cmd {
	return tea.Quit
}
