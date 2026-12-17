// Package tui implements pg-router's operator-facing terminal UI. This file
// (Task 4.7) carries the drill-down full-screen detail view + breadcrumb
// (k9s-describe-style), [ / ] sibling stepping restricted to the same row
// kind, non-focusable activity rows (comp-6), and the Config section
// rendering resolvedConfig's existing legacy-scalar fields [design: Task
// 4.7 Files; Task 4.7 Objective].
//
// pg2-yza6s (phase 1) widens comp-6's queue exclusion: Queues IS one of the
// three tab-cycled panes (model.go's paneQueues), so a dead Enter key on it
// was discoverable/confusing rather than merely undocumented. rowQueue is
// now a focusableRowKind member; only activity rows remain excluded --
// Activity is never one of the three tab-cycled panes at all, so it has no
// path to focus in the first place. Phase 2 (queue current-items / richer
// recent-events, pg2-ugcrb) is out of scope here.
package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/phillipgreenii/pg-router/internal/textsafe"
	"github.com/phillipgreenii/pg-router/internal/tui/render"
)

// focusableRowKind selects which row kind screenDrillDown is currently
// showing. Activity rows are deliberately NOT a member of this enum --
// pressing enter on one is a no-op, never a screen transition (comp-6)
// [design: Task 4.7 Interfaces; Step 1]. rowQueue (pg2-yza6s) widens this:
// queue rows are now focusable too, phase 1 of a two-phase docket (drilling
// in over the existing Type/Depth wire fields only -- see this file's own
// package doc).
type focusableRowKind int

const (
	rowListener focusableRowKind = iota
	rowSource
	rowQueue
	// activity rows are deliberately NOT a member of this enum -- comp-6.
)

// enterDrillDown implements the design's enter row: only rowListener/
// rowSource are focusable (comp-6). It only ever fires from screenMain
// (the design's own screen transition table: drill-down is "Entered
// when: enter on a listener/source row") -- pressed from any other
// screen (no-core/quiescing/modal), or on a pane with nothing to drill
// into (Queues/Registry, or an empty Listeners/Sources slice), it is a
// no-op: no screen transition [design: Task 4.7 Step 1; Task 4.7
// Interfaces].
//
// Task 4.6 delivered only pane-level focus (m.focusedPane), never a
// row-level cursor within a pane -- see Model.drillKind's own doc. Absent
// that, enterDrillDown always targets index 0 of the focused pane's kind.
func (m *Model) enterDrillDown() tea.Cmd {
	if m.screen != screenMain {
		return nil
	}
	switch m.focusedPane {
	case paneListeners:
		if len(m.reply.Listeners) == 0 {
			return nil
		}
		m.drillKind = rowListener
		m.drillIndex = clampCursor(m.listenerCursor, len(m.reply.Listeners))
	case paneSources:
		if len(m.reply.Sources) == 0 {
			return nil
		}
		m.drillKind = rowSource
		m.drillIndex = clampCursor(m.sourceCursor, len(m.reply.Sources))
	case paneQueues:
		// pg2-yza6s: queue rows are now focusable (comp-6 no longer
		// excludes them) -- guarded the same way listener/source are, a
		// no-op only when there are no configured queue types at all.
		if len(m.reply.Queues) == 0 {
			return nil
		}
		m.drillKind = rowQueue
		m.drillIndex = 0
	default:
		return nil
	}
	m.screen = screenDrillDown
	return nil
}

// stepSibling implements the design's [ / ] row inside drill-down: moves
// to the previous (delta -1) or next (delta +1) sibling row of the SAME
// kind -- listener<->listener, source<->source, never crossing kinds
// (ux-12). Stepping past either end clamps; it does not wrap. A no-op
// outside screenDrillDown (there is no sibling row to step to) [design:
// Task 4.7 Step 3; ux-12].
func (m *Model) stepSibling(delta int) tea.Cmd {
	if m.screen != screenDrillDown {
		return nil
	}
	n := m.drillSiblingCount()
	if n == 0 {
		return nil
	}
	next := m.drillIndex + delta
	if next < 0 {
		next = 0
	}
	if next > n-1 {
		next = n - 1
	}
	m.drillIndex = next
	return nil
}

// drillSiblingCount is the length of the slice m.drillKind currently
// selects -- the clamp bound stepSibling steps within.
func (m *Model) drillSiblingCount() int {
	switch m.drillKind {
	case rowListener:
		return len(m.reply.Listeners)
	case rowSource:
		return len(m.reply.Sources)
	case rowQueue:
		return len(m.reply.Queues)
	default:
		return 0
	}
}

// drillListener/drillSource return the row m.drillIndex currently
// selects, clamped defensively against a poll refresh that shrunk the
// underlying slice out from under an open drill-down screen --
// applyPollResult's own contract (model.go) is that only the DATA
// refreshes while a keyboard-driven screen is open; the screen itself (and
// this index) is left exactly where the operator put it. ok is false only
// when the slice is now empty.
func (m *Model) drillListener() (Listener, bool) {
	if len(m.reply.Listeners) == 0 {
		return Listener{}, false
	}
	i := m.drillIndex
	if i >= len(m.reply.Listeners) {
		i = len(m.reply.Listeners) - 1
	}
	return m.reply.Listeners[i], true
}

func (m *Model) drillSource() (Source, bool) {
	if len(m.reply.Sources) == 0 {
		return Source{}, false
	}
	i := m.drillIndex
	if i >= len(m.reply.Sources) {
		i = len(m.reply.Sources) - 1
	}
	return m.reply.Sources[i], true
}

// drillQueue returns the row m.drillIndex currently selects out of
// reply.Queues -- see drillListener/drillSource's shared doc for the
// clamp-against-a-shrunk-slice contract this mirrors. reply.Queues already
// carries one entry per CONFIGURED queue type regardless of current depth
// (core.go's statusQueues), so every queue type -- including one currently
// at depth 0 -- is reachable here with no backend change.
func (m *Model) drillQueue() (Queue, bool) {
	if len(m.reply.Queues) == 0 {
		return Queue{}, false
	}
	i := m.drillIndex
	if i >= len(m.reply.Queues) {
		i = len(m.reply.Queues) - 1
	}
	return m.reply.Queues[i], true
}

// drillBreadcrumb renders the k9s-describe-style breadcrumb naming the
// currently drilled row's kind and identity. The exact text format beyond
// "k9s-describe-style" is left to this packet's own freedom boundary
// [design: Task 4.7].
func (m *Model) drillBreadcrumb() string {
	switch m.drillKind {
	case rowListener:
		if l, ok := m.drillListener(); ok {
			return fmt.Sprintf("pg-router ▸ Listeners ▸ %s", textsafe.Sanitize(l.Role))
		}
	case rowSource:
		if s, ok := m.drillSource(); ok {
			return fmt.Sprintf("pg-router ▸ Sources ▸ %s", textsafe.Sanitize(s.Name))
		}
	case rowQueue:
		if q, ok := m.drillQueue(); ok {
			return fmt.Sprintf("pg-router ▸ Queues ▸ %s", textsafe.Sanitize(q.Type))
		}
	}
	return "pg-router ▸ (nothing selected)"
}

// renderDrillDown composes screenDrillDown's full-screen detail view: the
// breadcrumb, the drilled row's own fields, the Config section
// (resolvedConfig's legacy-scalar fields, Step 4), and a trailing
// keybinding hint naming "[" / "]" sibling-stepping (pg2-az4xe) [design:
// Task 4.7 Files; Task 4.7 Step 4].
//
// Width clipping (pg2-wp7k6): the composed output is run through
// render.Block/render.EffectiveWidth before returning, matching the pattern
// every other tui render/pane file already uses (e.g. banner.go's
// renderHeader) -- the Config section's "perParticipant" line (57 columns)
// otherwise exceeds narrow widths unconditionally.
func (m *Model) renderDrillDown() string {
	var b strings.Builder
	b.WriteString(m.drillBreadcrumb())
	b.WriteString("\n\n")
	b.WriteString(m.drillDetail())
	b.WriteString("\n")
	b.WriteString(renderConfigSection(resolvedConfigView{}))
	b.WriteString("\n")
	b.WriteString(drillDownHint)
	return render.Block(b.String(), render.EffectiveWidth(m.width))
}

// drillDownHint is screenDrillDown's own on-screen affordance for the "[" /
// "]" sibling-stepping keys (keybindings.go's handlePrevSibling/
// handleNextSibling). Before this, the keys worked but nothing on this
// screen said so -- the operator only discovered them via the [?] help
// modal, which already lists them through the Bindings table
// (keybindings.go) -- a discoverability gap fixed here purely cosmetically,
// with no change to stepSibling itself (pg2-az4xe). Mirrors this file's
// sibling render/pane files' own footer-hint convention (e.g. model.go's
// renderFooter left column, render.Modal's built-in "[esc] close   [↑↓]
// scroll" footerHint) -- a plain "[key] description" text line, not a new
// UI pattern.
const drillDownHint = "[ / ] prev/next sibling"

// drillDetail renders the currently drilled row's own fields -- reusing
// panes.go's own health-text functions (listenerHealthText/
// sourceHealthText) so the health grammar shown here always matches the
// pane row it drilled from. m.reply.Activity (the pool-wide ring's own
// wire-decoded window) is threaded into the listener/source cases so each
// can filter to its OWN recent history by Participant (DEC-OBS-2, bead
// pg2-ugcrb; INV-OBS-2) -- rowQueue gets nothing here, unchanged: a queue
// is not a participant activity.Entry.Participant ever names.
func (m *Model) drillDetail() string {
	switch m.drillKind {
	case rowListener:
		l, ok := m.drillListener()
		if !ok {
			return "(no listeners configured)\n"
		}
		return renderListenerDetailGated(l, m.theme, m.reply.Activity, buildGateIndex(m.reply).roleHolds(l.Role), time.Now())
	case rowSource:
		s, ok := m.drillSource()
		if !ok {
			return "(no sources configured)\n"
		}
		return renderSourceDetailGated(s, time.Now(), m.theme, m.reply.Activity, buildGateIndex(m.reply).sourceHolds(s.Name))
	case rowQueue:
		q, ok := m.drillQueue()
		if !ok {
			return "(no queues configured)\n"
		}
		return renderQueueDetail(q)
	default:
		return ""
	}
}

// renderListenerDetail renders the drilled Listener's own fields for
// screenDrillDown. Widened by pg2-v6y9l to bring the detail view up to
// parity with renderListenersPane's own Wide-tier row, which already showed
// LAST DELIVERED, the DECL busy/unavailable/other breakdown, SELF (dimmed
// when degraded/unavailable), and FAIL -- this view previously showed only
// Role/Binds/Health/Delivered/Declined (the flat total). Every added field
// reuses the EXACT SAME helper the pane row already calls (formatCoarse,
// l.DeclinedBucketed(), selfReportDegraded, theme.Cooling) so the two views
// can never drift out of sync in how they render the same fields -- see
// this function's own doc history in renderListenersPane (panes.go) for the
// pane-side counterpart of each line below.
// activity is m.reply.Activity, the pool-wide ring's own wire-decoded
// window (DEC-OBS-2, bead pg2-ugcrb; INV-OBS-2) -- widened by this bead to
// additionally show whether this role currently has an offer in flight
// (Processing) and its own recent history, filtered from the shared pool-
// wide feed by Participant == l.Role.
func renderListenerDetail(l Listener, theme render.Theme, activity []ActivityEntry) string {
	return listenerDetail(l, theme, activity, nil, time.Time{}, false)
}

// renderListenerDetailGated is renderListenerDetail plus the role's level
// gates: the Health line carries the gated marker, and a Gates section (before
// the recent history) lists every requirement of the role, failing and passing.
func renderListenerDetailGated(l Listener, theme render.Theme, activity []ActivityEntry, holds []GateHold, now time.Time) string {
	return listenerDetail(l, theme, activity, holds, now, true)
}

func listenerDetail(l Listener, theme render.Theme, activity []ActivityEntry, holds []GateHold, now time.Time, gates bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Role:           %s\n", textsafe.Sanitize(l.Role))
	fmt.Fprintf(&b, "Binds:          %s\n", textsafe.Sanitize(strings.Join(l.Binds, ",")))
	// Description (pg2-ec754): an operator-authored free-text note,
	// sanitized like every other operator-supplied string this file
	// renders, "-" when empty per configString's own absent-value
	// convention.
	fmt.Fprintf(&b, "Description: %s\n", configString(l.Description))
	fmt.Fprintf(&b, "Health:         %s\n", listenerRowHealth(l, holds, theme))
	lastDelivered := "-"
	if l.LastDeliveredAtMs > 0 {
		lastDelivered = formatCoarse(time.Since(time.UnixMilli(l.LastDeliveredAtMs))) + " ago"
	}
	fmt.Fprintf(&b, "Last Delivered: %s\n", lastDelivered)
	fmt.Fprintf(&b, "Delivered:      %d\n", l.Delivered)
	fmt.Fprintf(&b, "Declined:       %d\n", l.Declined)
	busy, unavailable, other := l.DeclinedBucketed()
	fmt.Fprintf(&b, "Decl (busy/unavailable/other): %d / %d / %d\n", busy, unavailable, other)
	self := "—"
	if l.SelfReportState != "" {
		self = textsafe.Sanitize(l.SelfReportState)
		if selfReportDegraded(l.SelfReportState) {
			self = theme.Cooling.Render(self)
		}
	}
	fmt.Fprintf(&b, "Self:           %s\n", self)
	if l.UnavailableReason != "" {
		fmt.Fprintf(&b, "Unavailable:    %s\n", textsafe.Sanitize(l.UnavailableReason))
	}
	fmt.Fprintf(&b, "Fail:           %d\n", l.HandlerFailures)
	fmt.Fprintf(&b, "Processing:     %s\n", processingText(l.InFlight, l.InFlightEventType))
	fmt.Fprintf(&b, "Busy:           %s\n", busyText(l.Busy))
	if gates {
		b.WriteString(renderGatesSection(holds, now, false))
	}
	b.WriteString(renderRecentActivity(activity, l.Role))
	return b.String()
}

// renderSourceDetail renders the drilled Source's own fields for
// screenDrillDown. Widened by pg2-v6ojj to bring the detail view up to
// parity with renderSourcesPane's own row (which additionally shows a
// NEXT CHECK IN countdown), and to surface two facts sourceHealthText
// folds into its own short health string without ever rendering as their
// own explicit value: whether the source is Excluded, and -- when
// Failure != nil -- the failure's own NextEligible retry time ("next
// eligible: ", per this bead's own fix design).
// activity is m.reply.Activity (DEC-OBS-2, bead pg2-ugcrb; INV-OBS-2) --
// see renderListenerDetail's identical doc note above; here filtered by
// Participant == s.Name instead of the role name.
func renderSourceDetail(s Source, now time.Time, theme render.Theme, activity []ActivityEntry) string {
	return sourceDetail(s, now, theme, activity, nil, false)
}

// renderSourceDetailGated is renderSourceDetail plus the source's level gates:
// the Health line carries the gated marker and a Gates section lists the failing
// requirements of its closest consumer.
func renderSourceDetailGated(s Source, now time.Time, theme render.Theme, activity []ActivityEntry, holds []GateHold) string {
	return sourceDetail(s, now, theme, activity, holds, true)
}

func sourceDetail(s Source, now time.Time, theme render.Theme, activity []ActivityEntry, holds []GateHold, gates bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%-14s %s\n", "Name:", textsafe.Sanitize(s.Name))
	fmt.Fprintf(&b, "%-14s %s\n", "Type:", textsafe.Sanitize(s.Type))
	fmt.Fprintf(&b, "%-14s %s\n", "Mode:", textsafe.Sanitize(s.Mode))
	// Description (pg2-ec754): an operator-authored free-text note,
	// sanitized like every other operator-supplied string this file
	// renders, "-" when empty per configString's own absent-value
	// convention.
	fmt.Fprintf(&b, "%-14s %s\n", "Description:", configString(s.Description))
	fmt.Fprintf(&b, "%-14s %s\n", "Health:", sourceRowHealth(s, now, holds, theme))
	fmt.Fprintf(&b, "%-14s %t\n", "Excluded:", s.Excluded)
	lastTick := "-"
	if !s.LastTick.IsZero() {
		lastTick = s.LastTick.Format("15:04:05")
	}
	fmt.Fprintf(&b, "%-14s %s\n", "LastTick:", lastTick)
	fmt.Fprintf(&b, "%-14s %s\n", "NEXT CHECK IN:", sourceNextCheckText(s, now))
	if s.Failure != nil {
		fmt.Fprintf(&b, "%-14s %s\n", "next eligible:", s.Failure.NextEligible.Format("15:04:05"))
	}
	fmt.Fprintf(&b, "%-14s %s\n", "Processing:", processingText(s.InFlight, ""))
	fmt.Fprintf(&b, "%-14s %s\n", "Busy:", busyText(s.Busy))
	if gates {
		b.WriteString(renderGatesSection(holds, now, true))
	}
	b.WriteString(renderRecentActivity(activity, s.Name))
	return b.String()
}

// processingText renders DEC-OBS-2's (bead pg2-ugcrb) "processing now"
// drill-down line: "no" when idle, "yes" when in flight, plus the event
// type in parens when the caller has one available (a listener's own
// InFlightEventType) -- a source's InFlight carries no per-fetch event
// type (discover.SourceActivityObserver's own doc: a pass may emit several
// types, so there is no single one to name), so its call site passes "".
func processingText(inFlight bool, eventType string) string {
	if !inFlight {
		return "no"
	}
	if eventType == "" {
		return "yes"
	}
	return "yes (" + textsafe.Sanitize(eventType) + ")"
}

// busyText renders the drill-down "Busy" line (bead pg2-8ij5o): "yes" or "no".
func busyText(busy bool) string {
	if busy {
		return "yes"
	}
	return "no"
}

// recentActivityWindow bounds how many of a participant's own recent
// activity.Entry rows a drill-down detail shows (DEC-OBS-2, bead pg2-ugcrb;
// INV-OBS-2's "recent history" clause) -- a realization choice (this
// packet's own freedom boundary, DEC-OBS-2's own "not decided here" note),
// not restated in behavior docs.
const recentActivityWindow = 8

// recentActivityFor filters activity to the entries naming participant,
// then returns at most the newest recentActivityWindow of them. activity is
// oldest-first (ActivityEntry's own doc, the wire's Read order) and
// filtering preserves relative order, so "the newest window" is simply
// this filtered slice's own tail.
func recentActivityFor(activity []ActivityEntry, participant string) []ActivityEntry {
	var matched []ActivityEntry
	for _, e := range activity {
		if e.Participant == participant {
			matched = append(matched, e)
		}
	}
	if len(matched) > recentActivityWindow {
		matched = matched[len(matched)-recentActivityWindow:]
	}
	return matched
}

// renderRecentActivity renders participant's own recent-history section --
// "(no recent activity)" when there is none, so a quiet participant reports
// that plainly rather than a heading with nothing under it (INV-OBS-2's own
// "reports that plainly" clause). Rendered newest-first (the reverse of the
// wire's own oldest-first order): a detail view is scanned top-down, and
// the most recent entry is what a reader wants first.
func renderRecentActivity(activity []ActivityEntry, participant string) string {
	entries := recentActivityFor(activity, participant)
	var b strings.Builder
	b.WriteString("Recent activity:\n")
	if len(entries) == 0 {
		b.WriteString("  (no recent activity)\n")
		return b.String()
	}
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		fmt.Fprintf(&b, "  %s ago  %s\n", formatCoarse(time.Since(e.StartedAt)), textsafe.Sanitize(e.Outcome))
	}
	return b.String()
}

// renderQueueDetail renders the currently drilled queue row's own fields:
// Type, Depth, and the heartbeat-vs-incremental classification
// (isHeartbeatQueueType, panes.go) already used by renderQueuesPane's own
// depth-bar rendering -- kept identical here so a queue's drill-down detail
// never disagrees with the pane row it drilled from. Current pending
// items / richer recent-events content is phase 2 (pg2-ugcrb), out of
// scope for this file -- Queue (reply.go) carries only Type+Depth today.
func renderQueueDetail(q Queue) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Type:  %s\n", textsafe.Sanitize(q.Type))
	fmt.Fprintf(&b, "Depth: %d\n", q.Depth)
	kind := "incremental"
	if isHeartbeatQueueType(q.Type) {
		kind = "heartbeat (monitored-universe count, not an actionable backlog)"
	}
	fmt.Fprintf(&b, "Kind:  %s\n", kind)
	return b.String()
}

// resolvedConfigView is this file's own rendering-shape mirror of
// core.ResolvedConfig's legacy scalar fields (repoRoot/beadsPrefix/
// pollIntervalMs/activeRoles/activeQueries) -- NOT a wire decode target.
// internal/tui.StatusReply does not decode `resolvedConfig` at all today
// (Flagged for operator, out of scope section 8: closing that gap belongs
// to a later change outside this docket's own fixed structure), so every
// call site here hands renderConfigSection a zero value until it does. A
// future extraction phase's real per-kind perParticipant content slots in
// here without changing this function's shape [design: Task 4.7 Files].
type resolvedConfigView struct {
	RepoRoot       string
	BeadsPrefix    string
	PollIntervalMs int64
	ActiveRoles    int
	ActiveQueries  int
}

// renderConfigSection renders the Config section body: the legacy-scalar
// fields verbatim plus a one-line note that perParticipant is empty until
// a per-kind whitelist producer exists -- this section renders exactly
// what is available today, never inventing per-kind content [design: Task
// 4.7 Step 4].
func renderConfigSection(cfg resolvedConfigView) string {
	var b strings.Builder
	b.WriteString("Config\n")
	fmt.Fprintf(&b, "  repoRoot:       %s\n", configString(cfg.RepoRoot))
	fmt.Fprintf(&b, "  beadsPrefix:    %s\n", configString(cfg.BeadsPrefix))
	fmt.Fprintf(&b, "  pollIntervalMs: %s\n", configInt64(cfg.PollIntervalMs))
	fmt.Fprintf(&b, "  activeRoles:    %d\n", cfg.ActiveRoles)
	fmt.Fprintf(&b, "  activeQueries:  %d\n", cfg.ActiveQueries)
	b.WriteString("  perParticipant: {} (no per-kind whitelist producer yet)\n")
	return b.String()
}

// configString/configInt64 render an as-yet-unpopulated ResolvedConfig
// scalar as "-" rather than an empty/zero literal, matching this package's
// existing "-" convention for an absent value (e.g. renderSourcesPane's
// LAST TICK column).
func configString(s string) string {
	if s == "" {
		return "-"
	}
	return textsafe.Sanitize(s)
}

func configInt64(n int64) string {
	if n == 0 {
		return "-"
	}
	return fmt.Sprintf("%d", n)
}
