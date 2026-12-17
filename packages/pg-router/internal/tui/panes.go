// Package tui implements pg-router's operator-facing terminal UI. This file
// (Task 4.6) carries the Listeners/Queues/Sources/Registry/Activity pane
// renderers, the derived two-axis health grammar (pool / participants),
// and the DECL column [design: Task 4.6 Files (panes.go); Task 4.6 Binding
// decisions].
package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/phillipgreenii/pg-router/internal/textsafe"
	"github.com/phillipgreenii/pg-router/internal/tui/render"
)

// --- Derived health: two axes [design: Task 4.6 Binding decisions] ---

// poolHealthText ranks the pool's own health: no-core > paused >
// core-tick-wedged > degraded > ok. hasCore is always true when actually
// called from screenMain (no-core has its own dedicated screen), but the
// parameter is kept explicit so the ranking itself -- the no-core/paused
// checks happening before core-tick-wedged/degraded/ok -- is directly
// testable without routing through a full Model.
func poolHealthText(hasCore, gated, tickWedged, degraded bool, theme render.Theme) string {
	switch {
	case !hasCore:
		return theme.Disabled.Render("no-core")
	case gated:
		return theme.Paused.Render("paused")
	case tickWedged:
		return theme.Failing.Render("core-tick-wedged")
	case degraded:
		return theme.Cooling.Render("degraded")
	default:
		return theme.OK.Render("ok")
	}
}

// staleThreshold is the shared "3 x tick interval, floored at 5s" formula
// [design: Task 4.6 (§7 Staleness)], reused for both the pool's own
// core-tick-wedged check and a source's staleness check -- tickIntervalMs
// is the only cadence figure the wire reply carries; a fast-ticking core
// must not flap into "wedged"/"stale" on ordinary jitter.
func staleThreshold(tickIntervalMs int64) time.Duration {
	t := time.Duration(tickIntervalMs) * time.Millisecond * 3
	if t < 5*time.Second {
		return 5 * time.Second
	}
	return t
}

// poolTickWedged reports whether the pool's own health is
// core-tick-wedged: lastTickAt is older than staleThreshold. A zero
// lastTickAt (no tick observed yet) is never wedged -- that is a
// pre-first-tick fact, not a stall.
func poolTickWedged(lastTickAt time.Time, tickIntervalMs int64, now time.Time) bool {
	if lastTickAt.IsZero() {
		return false
	}
	return now.Sub(lastTickAt) > staleThreshold(tickIntervalMs)
}

// poolDegraded reports whether any self-reporting registrant names itself
// degraded or unavailable (internal/core/registry.go's SelfStatus) --
// the pool axis's own "degraded" rung.
func poolDegraded(registry []Registration) bool {
	for _, r := range registry {
		if r.Self == "degraded" || r.Self == "unavailable" {
			return true
		}
	}
	return false
}

// selfReportDegraded reports whether state (a Listener's own
// SelfReportState) is one of the two states poolDegraded already treats as
// unhealthy at the pool axis -- reused here so a listener's OWN self-report
// gets the identical warning treatment, not a silently plainer rendering.
func selfReportDegraded(state string) bool {
	return state == "degraded" || state == "unavailable"
}

// listenerHealthText ranks a listener's health: disabled > excluded >
// unavailable > cooling > ok. disabled (a config fact) and excluded (a run-scoped
// selector fact) both outrank any runtime observation; disabled outranks
// excluded because it is the more durable fact [design: Task 4.6 Binding
// decisions].
//
// InFlight (DEC-OBS-2, bead pg2-ugcrb; INV-OBS-2's "processing now" signal)
// is ORTHOGONAL to this ranking, not a new rung in it: a listener can be
// "ok" and processing, or "cooling" and processing (a backoff streak is
// about the NEXT offer, not whatever this one is doing right now) -- so it
// is appended as a suffix onto whichever health text the switch above
// already picked, never inserted into the switch itself. Appending is a
// no-op (empty string) when InFlight is false, so every pre-existing call
// site and test -- none of which can set InFlight on a Listener value built
// before this field existed -- renders byte-identically to before.
func listenerHealthText(l Listener, theme render.Theme) string {
	base := ""
	switch {
	case !l.Enabled:
		base = theme.Disabled.Render("disabled")
	case l.Excluded:
		base = theme.Excluded.Render("excluded")
	case l.SelfReportState == "unavailable":
		// Core (or the participant) marked the role unavailable: it stays
		// registered but declines every offer (docket pg2-12gr4.8, ruling 31).
		base = theme.Cooling.Render("unavailable")
	case l.Backoff != nil:
		base = theme.Cooling.Render("cooling " + formatSeconds(time.Until(l.Backoff.NextEligible)))
	default:
		base = theme.OK.Render("ok")
	}
	return base + processingSuffix(l.InFlight) + busySuffix(l.Busy, l.InFlight)
}

// processingSuffix renders DEC-OBS-2's (bead pg2-ugcrb) "processing now"
// marker -- a plain, unthemed literal (not a new render.Theme field) kept
// deliberately terse so it reads at a glance in a fixed-width pane column,
// shared verbatim by listenerHealthText and sourceHealthText so the two
// surfaces can never spell "processing" two different ways.
func processingSuffix(inFlight bool) string {
	if !inFlight {
		return ""
	}
	return " [processing]"
}

// busySuffix renders the core's busy verdict (bead pg2-8ij5o) next to the
// health text. A busy participant that is processing already says so through
// processingSuffix, so this adds " [busy]" only for a busy one that is NOT in
// flight: a role declined busy since its last progress. Like processingSuffix it
// is orthogonal to the health ranking and empty when not busy, so a Listener or
// Source built without the field renders as before.
func busySuffix(busy, inFlight bool) string {
	if !busy || inFlight {
		return ""
	}
	return " [busy]"
}

// sourceHealthText ranks a source's health: disabled > excluded > failing >
// idle > unknown-interval (N/A) > stale > ok. A source that has never
// ticked renders idle regardless of whether its interval is known -- idle
// outranks N/A, since "never started" and "cadence unknown" are different
// facts. Widened (this task) to use the source's OWN ExpectedIntervalMs
// instead of the pool-wide tickIntervalMs.
// InFlight (DEC-OBS-2, bead pg2-ugcrb) is appended the same way
// listenerHealthText's own doc explains -- an orthogonal suffix, not a new
// rung in this ranking, and a no-op when false.
func sourceHealthText(s Source, now time.Time, theme render.Theme) string {
	base := ""
	switch {
	case !s.Enabled:
		base = theme.Disabled.Render("disabled")
	case s.Excluded:
		base = theme.Excluded.Render("excluded")
	case s.Failure != nil && s.Failure.Count > 0:
		base = theme.Failing.Render(fmt.Sprintf("failing ×%d", s.Failure.Count))
	case s.LastTick.IsZero():
		base = theme.Muted.Render("idle")
	case s.ExpectedIntervalMs <= 0:
		base = theme.Muted.Render("N/A")
	case now.Sub(s.LastTick) > staleThreshold(s.ExpectedIntervalMs):
		base = theme.Stale.Render("stale " + formatMinutes(now.Sub(s.LastTick)))
	default:
		base = theme.OK.Render("ok")
	}
	return base + processingSuffix(s.InFlight) + busySuffix(s.Busy, s.InFlight)
}

// formatSeconds/formatMinutes render a non-negative duration coarsely (no
// sub-unit component), matching the design's own grammar examples ("cooling
// 42s", "stale 8m").
func formatSeconds(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	return fmt.Sprintf("%ds", int(d.Seconds()))
}

func formatMinutes(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	return fmt.Sprintf("%dm", int(d.Minutes()))
}

// formatCoarse renders d at second granularity below a minute, minute
// granularity at or above -- the same coarse convention formatSeconds/
// formatMinutes already establish, applied to whichever is appropriate.
func formatCoarse(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return formatSeconds(d)
	}
	return formatMinutes(d)
}

// sourceNextCheckText renders the Sources pane's "NEXT CHECK IN" column: a
// countdown when healthy and the interval is known, "overdue by <duration>"
// when stale, or "-" for every other health state (disabled/excluded/
// failing/idle/unknown-interval), since sourceHealthText's own column
// already explains why there is nothing to count down.
func sourceNextCheckText(s Source, now time.Time) string {
	if !s.Enabled || s.Excluded || s.LastTick.IsZero() || s.ExpectedIntervalMs <= 0 {
		return "-"
	}
	if s.Failure != nil && s.Failure.Count > 0 {
		return "-"
	}
	elapsed := now.Sub(s.LastTick)
	expected := time.Duration(s.ExpectedIntervalMs) * time.Millisecond
	if elapsed > staleThreshold(s.ExpectedIntervalMs) {
		return "overdue by " + formatCoarse(elapsed)
	}
	remaining := expected - elapsed
	if remaining < 0 {
		remaining = 0
	}
	return "~" + formatCoarse(remaining)
}

// --- Pane renderers [design: Task 4.6 Files (panes.go); §4.3 Tier mockups] ---

// unmatchedPartners partitions unmatchedBindings (reply.UnmatchedBindings --
// every bound TYPE this run's queue has never once enqueued, per
// eventqueue.Queue.UnmatchedBindings) against listeners' own Binds lists
// [pg2-7ezqt]: a type bound by exactly ONE listener row is that row's
// "partner", and moves inline onto it via perRow rather than staying only in
// the attention-line banner (liveness.go's attentionLine, which reports the
// complementary set via bannered). A type bound by zero rows (no configured
// role declares it any more -- config drift) or by two-or-more rows (which
// one would own the marker?) has no single partner and stays banner-only.
//
// A duplicate entry within one listener's own Binds is deliberately
// deduplicated (the inner seen set) before counting, so a config quirk that
// lists the same type twice under one role does not inflate that type's row
// count past 1 and wrongly evict it to the banner.
func unmatchedPartners(unmatchedBindings []string, listeners []Listener) (bannered []string, perRow map[int][]string) {
	if len(unmatchedBindings) == 0 {
		return nil, nil
	}
	unmatchedSet := make(map[string]bool, len(unmatchedBindings))
	for _, t := range unmatchedBindings {
		unmatchedSet[t] = true
	}
	counts := make(map[string]int, len(unmatchedBindings))
	rowOf := make(map[string]int, len(unmatchedBindings))
	for i, l := range listeners {
		seen := make(map[string]bool, len(l.Binds))
		for _, b := range l.Binds {
			if !unmatchedSet[b] || seen[b] {
				continue
			}
			seen[b] = true
			counts[b]++
			rowOf[b] = i
		}
	}
	perRow = make(map[int][]string)
	for _, t := range unmatchedBindings {
		if counts[t] == 1 {
			row := rowOf[t]
			perRow[row] = append(perRow[row], t)
		} else {
			bannered = append(bannered, t)
		}
	}
	return bannered, perRow
}

// unmatchedRowMarker renders the inline marker appended to a Listener row
// that owns one or more "partner" unmatched types (unmatchedPartners' own
// perRow) [pg2-7ezqt]. Wording deliberately mirrors attentionLine's own
// reworded phrase ("not seen yet this run", never "matched no configured
// role") -- the fact is the same in both places, so the words describing it
// must match. types is joined the same way attentionLine already joins its
// own names (","), then sanitized: an operator-configured event type is as
// untrusted as any other reply field reaching this render path.
func unmatchedRowMarker(types []string, theme render.Theme) string {
	names := textsafe.Sanitize(strings.Join(types, ","))
	return theme.Cooling.Render("! not seen yet this run: " + names)
}

// renderListenersPane renders the Listeners pane. Column set narrows with
// tier: Wide keeps BINDS; Narrow drops it; Tiny further drops DECL (the
// design's own Tiny mockup shows only ROLE/HEALTH/DLVD). title lets the
// caller append "(focused)" when this pane is the zone ladder's fill zone
// (matching the Tiny mockup's own "Listeners (focused)" heading).
//
// width is the available terminal width (typically
// render.EffectiveWidth(m.width)), threaded through to renderPaneBox so
// its columns can widen past the tier's declared minimums instead of
// always truncating to them [pg2-hlpuv]. width <= 0 is unbounded --
// widths are never capped below their natural content size (see
// paneColumnWidths).
//
// unmatchedBindings is reply.UnmatchedBindings, threaded in so a row whose
// bound type maps to exactly one row (its "partner", unmatchedPartners
// above) can carry the inline marker [pg2-7ezqt] -- an extra trailing cell
// appended only to rows that need it, past the declared headers/widths.
//
// That marker cell is clipped to whatever width remains in the pane's own
// width budget after its declared columns [pg2-clgbb] -- formatPaneRow
// renders any cell index beyond len(widths) unstyled AND unclipped (by
// design, for the ordinary case where no such budget exists to blow), so
// leaving the marker unclipped here let one row's rendered line grow
// arbitrarily wide, uncapped by paneColumnWidths' own budget accounting.
// paneFrame then sized the WHOLE box to that one overflowing line, and the
// outer zone-ladder clip truncated every line of the box -- including its
// right border -- instead of just the marker. Clipping it here, against
// the SAME budget/overhead accounting paneColumnWidths uses for the
// declared columns, keeps the fix local to this one extra cell without
// touching paneColumnWidths/formatPaneRow's shared machinery (also used by
// renderQueuesPane/renderSourcesPane, which have no such trailing cell).
//
// maxLines is the TOTAL rendered line budget (top border + header + data
// rows + bottom border), threaded through to renderPaneBox -- see its own
// doc and paneRowBudget for how rows are dropped (with a "N more" summary
// line replacing them) rather than the whole box overflowing the caller's
// height allotment [design: bead pg2-zxf3d fix; pg2-x9w25 regression].
// maxLines <= 0 is unbounded (every unfocused-pane render, and every
// pre-existing call site): every row renders, matching this function's
// behavior before this bead.
func renderListenersPane(listeners []Listener, tier, width int, theme render.Theme, emptyMsg, title string, unmatchedBindings []string, maxLines int) string {
	return renderListenersPaneGated(listeners, tier, width, theme, emptyMsg, title, unmatchedBindings, maxLines, gateIndex{}, -1)
}

// renderListenersPaneGated is renderListenersPane with each role's level gates
// shown: a gated role's HEALTH reads "gated: ..." (listenerRowHealth) and, at the
// wide tier while any listed role is gated, a GATE column names the failing
// clauses. With no gated role it renders exactly as renderListenersPane.
func renderListenersPaneGated(listeners []Listener, tier, width int, theme render.Theme, emptyMsg, title string, unmatchedBindings []string, maxLines int, gates gateIndex, cursor int) string {
	var headers []string
	var widths []int
	showGate := false
	switch tier {
	case render.TierWide:
		headers, widths = []string{"ROLE", "BINDS", "HEALTH", "LAST DELIVERED", "DLVD", "DECL(busy/unavail/other)", "SELF", "FAIL"}, []int{10, 14, 16, 14, 6, 14, 10, 6}
		for _, l := range listeners {
			if len(failingHolds(gates.roleHolds(l.Role))) > 0 {
				showGate = true
				headers, widths = append(headers, "GATE"), append(widths, 18)
				break
			}
		}
	case render.TierNarrow:
		headers, widths = []string{"ROLE", "HEALTH", "LAST DELIVERED", "DLVD", "DECL(busy/unavail/other)", "FAIL"}, []int{10, 16, 14, 6, 14, 6}
	default:
		headers, widths = []string{"ROLE", "HEALTH", "DLVD"}, []int{10, 14, 6}
	}
	if cursor >= 0 { // a row cursor adds a one-column marker gutter in front
		headers, widths = append([]string{""}, headers...), append([]int{1}, widths...)
	}

	_, perRow := unmatchedPartners(unmatchedBindings, listeners)
	rows := make([][]string, 0, len(listeners))
	markers := make([]string, len(listeners))
	for i, l := range listeners {
		role := textsafe.Sanitize(l.Role)
		holds := gates.roleHolds(l.Role)
		health := listenerRowHealth(l, holds, theme)
		dlvd := fmt.Sprintf("%d", l.Delivered)
		busy, unavailable, other := l.DeclinedBucketed()
		decl := fmt.Sprintf("%d / %d / %d", busy, unavailable, other)
		lastDelivered := "-"
		if l.LastDeliveredAtMs > 0 {
			lastDelivered = formatCoarse(time.Since(time.UnixMilli(l.LastDeliveredAtMs))) + " ago"
		}
		self := "—"
		if l.SelfReportState != "" {
			self = textsafe.Sanitize(l.SelfReportState)
			if selfReportDegraded(l.SelfReportState) {
				self = theme.Cooling.Render(self)
			}
		}
		fail := fmt.Sprintf("%d", l.HandlerFailures)
		var row []string
		switch tier {
		case render.TierWide:
			binds := textsafe.Sanitize(strings.Join(l.Binds, ","))
			row = []string{role, binds, health, lastDelivered, dlvd, decl, self, fail}
			if showGate {
				row = append(row, textsafe.Sanitize(gateColumnText(holds)))
			}
		case render.TierNarrow:
			row = []string{role, health, lastDelivered, dlvd, decl, fail}
		default:
			row = []string{role, health, dlvd}
		}
		if cursor >= 0 {
			row = append([]string{cursorMark(i == cursor)}, row...)
		}
		rows = append(rows, row)
		if types := perRow[i]; len(types) > 0 {
			markers[i] = unmatchedRowMarker(types, theme)
		}
	}

	// Resolve the declared columns' widths exactly as renderPaneBox will
	// (paneColumnWidths only ever looks at cell indices < len(widths), so
	// computing it here -- before any marker cell is appended below --
	// yields output byte-identical to renderPaneBox's own later call on
	// these same (marker-appended) rows).
	resolved := paneColumnWidths(headers, rows, widths, width)
	if width > 0 {
		used := paneBoxOverhead + len(widths) // declared cells' widths, plus one separator per cell including the marker's own leading space
		for _, w := range resolved {
			used += w
		}
		remaining := width - used
		if remaining < 0 {
			remaining = 0
		}
		for i, m := range markers {
			if m == "" {
				continue
			}
			if remaining == 0 {
				markers[i] = ""
			} else {
				markers[i] = render.Line(m, remaining)
			}
		}
	}
	for i, m := range markers {
		if m != "" {
			rows[i] = append(rows[i], m)
		}
	}
	return renderPaneBox(title, headers, widths, rows, emptyMsg, width, maxLines)
}

// heartbeatQueuePrefixes names queue-type prefixes whose depth is a
// reconciliation heartbeat (a monitored-universe count), not an
// incremental/actionable backlog. It is EMPTY: the one such type, the PR
// sweeps' pr.reconcile, was removed with the sweeps (PR lane refactor), and
// every type the deployment binds now carries real work. The mechanism stays
// (the "(heartbeat)" label, the drill-down kind) for a type that is a
// monitored-universe count again. pg-router has no per-type metadata to
// derive this from, so it is a hardcoded set; promote to config if a
// heartbeat-style prefix is ever added. Matched by EXACT string or by prefix
// at a dot boundary, never by a bare character-level prefix (a same-prefix
// sibling such as "<prefix>d" is not a heartbeat).
var heartbeatQueuePrefixes = []string{}

// isHeartbeatQueueType reports whether t equals a heartbeat prefix exactly,
// or starts with one immediately followed by "." -- never a bare
// character-level prefix match, which would also match an unrelated
// same-prefix type name such as "<prefix>d".
func isHeartbeatQueueType(t string) bool {
	for _, prefix := range heartbeatQueuePrefixes {
		if t == prefix || strings.HasPrefix(t, prefix+".") {
			return true
		}
	}
	return false
}

// depthBar renders a coarse, fixed-width bar for depth out of an assumed
// max (this task uses 100 as a generous ceiling -- there is no configured
// per-type max to scale against, and a bar that never fills for a
// reasonable depth is more honest than a false sense of precision). Any
// nonzero depth floors to at least 1 filled cell -- integer scaling against
// the 100 ceiling would otherwise round a small-but-real depth (e.g. 3) down
// to 0 filled cells, rendering identically to an empty queue, which is LESS
// honest than the false-precision this bar avoids, not more.
func depthBar(depth int) string {
	const width = 20
	const assumedMax = 100
	filled := depth * width / assumedMax
	if filled > width {
		filled = width
	}
	if filled < 0 {
		filled = 0
	}
	if filled == 0 && depth > 0 {
		filled = 1
	}
	return strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
}

// renderQueuesPane renders the Queues pane: TYPE/DEPTH, unchanged across
// tiers. width is the available terminal width, see renderListenersPane's
// doc [pg2-hlpuv]. DEPTH renders a coarse depth bar for ordinary
// incremental queue types, or a (heartbeat) label with no bar for a queue
// type in the heartbeat set (none today) -- that depth is a
// monitored-universe count, not an actionable backlog.
//
// maxLines is the same total-rendered-line budget renderListenersPane's own
// doc explains (bead pg2-zxf3d) -- <= 0 unbounded, otherwise threaded
// straight through to renderPaneBox.
func renderQueuesPane(queues []Queue, width int, emptyMsg, title string, maxLines int) string {
	headers := []string{"TYPE", "DEPTH"}
	widths := []int{18, 30}
	rows := make([][]string, 0, len(queues))
	for _, q := range queues {
		depthCell := fmt.Sprintf("%d", q.Depth)
		if isHeartbeatQueueType(q.Type) {
			depthCell += "  (heartbeat)"
		} else {
			depthCell += "  " + depthBar(q.Depth)
		}
		rows = append(rows, []string{textsafe.Sanitize(q.Type), depthCell})
	}
	return renderPaneBox(title, headers, widths, rows, emptyMsg, width, maxLines)
}

// renderSourcesPane renders the Sources pane: SOURCE/STATUS/SINCE LAST
// TICK/NEXT CHECK IN, unchanged across tiers ("Sources", never "QUERY" --
// ux-13). width is the available terminal width, see renderListenersPane's
// doc [pg2-hlpuv]. Widened (this task) to use each source's own
// ExpectedIntervalMs rather than the pool-wide tickIntervalMs -- the
// tickIntervalMs parameter is gone from this signature entirely.
//
// maxLines is the same total-rendered-line budget renderListenersPane's own
// doc explains (bead pg2-zxf3d) -- <= 0 unbounded, otherwise threaded
// straight through to renderPaneBox.
func renderSourcesPane(sources []Source, now time.Time, width int, theme render.Theme, emptyMsg, title string, maxLines int) string {
	return renderSourcesPaneGated(sources, now, width, theme, emptyMsg, title, maxLines, gateIndex{}, -1)
}

// renderSourcesPaneGated is renderSourcesPane with each source's level gates
// shown: a gated source's STATUS reads "gated: ..." (sourceRowHealth) and, while
// any listed source is gated, a GATE column names the failing clauses. With no
// gated source it renders exactly as renderSourcesPane.
func renderSourcesPaneGated(sources []Source, now time.Time, width int, theme render.Theme, emptyMsg, title string, maxLines int, gates gateIndex, cursor int) string {
	headers := []string{"SOURCE", "STATUS", "SINCE LAST TICK", "NEXT CHECK IN"}
	widths := []int{12, 8, 16, 18}
	showGate := false
	for _, s := range sources {
		if len(failingHolds(gates.sourceHolds(s.Name))) > 0 {
			showGate = true
			headers, widths = append(headers, "GATE"), append(widths, 18)
			break
		}
	}
	if cursor >= 0 { // a row cursor adds a one-column marker gutter in front
		headers, widths = append([]string{""}, headers...), append([]int{1}, widths...)
	}
	rows := make([][]string, 0, len(sources))
	for i, s := range sources {
		sinceLastTick := "-"
		if !s.LastTick.IsZero() {
			sinceLastTick = formatCoarse(now.Sub(s.LastTick))
		}
		holds := gates.sourceHolds(s.Name)
		row := []string{
			textsafe.Sanitize(s.Name),
			sourceRowHealth(s, now, holds, theme),
			sinceLastTick,
			sourceNextCheckText(s, now),
		}
		if showGate {
			row = append(row, textsafe.Sanitize(gateColumnText(holds)))
		}
		if cursor >= 0 {
			row = append([]string{cursorMark(i == cursor)}, row...)
		}
		rows = append(rows, row)
	}
	return renderPaneBox(title, headers, widths, rows, emptyMsg, width, maxLines)
}

// cursorMark is the one-cell gutter text of a table row: the pointer on the
// selected row, a space on the others.
func cursorMark(selected bool) string {
	if selected {
		return "▸"
	}
	return " "
}

// outcomeBudgetEscalation is the Activity Ring's own "resource-limit"
// outcome verb (internal/activity/ring.go's ADR-0026 vocabulary; this bead,
// pg2-fm2gw): a component hitting its OWN resource ceiling
// (`packages/pg-router/docs/behavior/glossary.md`'s "resource-limit" — "not a
// defect, and the handler will be able again once the ceiling lifts").
const outcomeBudgetEscalation = "budget_escalation"

// activityDisplayCap is the most recent N Activity entries actually
// rendered (pg2-mnf7t.6) -- a Go constant, not configurable, for phase 1.
const activityDisplayCap = 8

// activityMinDisplay is the minimum number of Activity entries the pane
// keeps showing (dimmed once stale) even after a poll cycle brings no new
// activity (bead pg2-gafbd, operator: "keep at least X items (start with
// 5)") -- named alongside activityDisplayCap per that bead's own fix
// design. Model.activityBuffer (model.go) is the mechanism that actually
// keeps entries around across polls; this constant, together with
// activityBufferCap below, is what guarantees the buffer never shrinks
// below this floor while it has that many entries to offer.
const activityMinDisplay = 5

// activityBufferCap bounds Model.activityBuffer's size (bead pg2-gafbd):
// the buffer never needs to hold more than renderActivityPane could ever
// display, so it is simply activityDisplayCap itself -- which the
// compile-time array-length assertion just below pins at >= activityMinDisplay,
// so that guarantee can never silently regress if either constant changes.
const activityBufferCap = activityDisplayCap

// Compile-time guarantee that activityBufferCap never regresses below
// activityMinDisplay: an array with a negative constant length is a
// compile error, not merely a failing test.
var _ [activityBufferCap - activityMinDisplay]struct{}

// renderActivityPane renders the full-width Activity row: at most
// activityDisplayCap entries, newest-first per the ring's own Read order
// reversed here so the newest entry renders first (matching the mockup's
// own top-to-bottom recency), each with a relative "Xs ago"/"Xm ago"
// timestamp (formatCoarse, Task 1) rather than an absolute HH:MM:SS one --
// relative recency at a glance, and a bounded render regardless of the
// ring's own size [design: Task 6]. ActivityEntry (reply.go, Task 4.4)
// carries only Seq/StartedAt/Type/Outcome -- no role/binding fields exist to
// render the mockup's fuller line, so this renders exactly what the frozen
// wire shape carries. theme styles ONLY the budget_escalation outcome
// distinctly from every other outcome in this same pane -- see
// renderActivityOutcome's own doc for why, and for how that reads distinctly
// from the operator-pause gate's own rendering (banner.go's
// renderPausedBanner).
//
// freshFloor (bead pg2-gafbd) is the lowest Seq considered still "new" --
// Model.updateActivityBuffer's own doc explains how the caller derives it,
// as the lowest Seq the immediately preceding poll itself contributed. Any
// entry with Seq < freshFloor is dimmed via theme.Muted, the SAME style
// dimIfPaused (empty_state.go) already uses for "this content is real but
// not currently live" -- applied per-line here (rather than to the whole
// pane, as dimIfPaused does) since a mix of fresh and stale entries can
// legitimately render side by side in the same pane. freshFloor==0 (the
// zero value) dims nothing -- every real Seq is >= 1 (activity.Ring.Append
// starts at 1), so this is the correct "everything is fresh" default for a
// caller with no prior poll to compare against.
func renderActivityPane(activity []ActivityEntry, dropped bool, emptyMsg string, freshFloor uint64, theme render.Theme) string {
	rows := make([]string, 0, activityDisplayCap+1)
	if dropped {
		rows = append(rows, "(older entries dropped -- ring capacity exceeded)")
	}
	now := time.Now()
	shown := 0
	for i := len(activity) - 1; i >= 0 && shown < activityDisplayCap; i-- {
		a := activity[i]
		ts := "-"
		if !a.StartedAt.IsZero() {
			ts = formatCoarse(now.Sub(a.StartedAt)) + " ago"
		}
		line := fmt.Sprintf("%-10s %-10s", ts, textsafe.Sanitize(a.Type))
		if a.Outcome != "" {
			line += " → " + renderActivityOutcome(a.Outcome, theme)
		}
		if a.Seq < freshFloor {
			line = theme.Muted.Render(line)
		}
		rows = append(rows, line)
		shown++
	}
	return renderPaneBoxPlain("Activity", rows, emptyMsg)
}

// renderActivityOutcome renders one Activity entry's Outcome text (this
// bead, pg2-fm2gw), styled distinctly for outcomeBudgetEscalation so a
// component's OWN resource-limit hit reads visually differently from every
// OTHER outcome in the SAME pane -- and, more to this bead's own acceptance
// criterion, differently from the operator-pause gate's own rendering
// (banner.go's renderPausedBanner: theme.Paused, reverse video, on a pinned
// full-width banner, never an inline pane row). theme.Cooling is the SAME
// style listenerHealthText already uses for a listener's own transient
// backoff/cooldown state above -- the identical "temporarily unable, will
// recover on its own" semantics glossary.md's "resource-limit" entry states
// -- deliberately a DIFFERENT color token than theme.Paused, so the two
// conditions this bead must keep distinct (a component's own transient
// state vs a deliberate operator action) never share a style. Every other
// outcome renders plain (unstyled), unchanged from before this bead.
func renderActivityOutcome(outcome string, theme render.Theme) string {
	text := textsafe.Sanitize(outcome)
	if outcome == outcomeBudgetEscalation {
		return theme.Cooling.Render(text)
	}
	return text
}

// renderPaneBox renders a bordered box with a title, a column header row,
// and one row per data row. Each cell is padded to its column width via
// lipgloss (ANSI/width-aware, so a themed/colored health cell still
// aligns). len(rows) == 0 renders emptyMsg as the sole content line
// instead of the header row.
//
// staticWidths are the tier's own declared MINIMUM widths (what every
// column was unconditionally fixed at before pg2-hlpuv); budget is the
// available terminal width. The actual widths a row renders at are
// resolved by paneColumnWidths, which widens columns past staticWidths
// when budget allows -- renderPaneBox itself no longer chooses widths,
// only gathers the row data and hands the decision off.
//
// maxLines is the TOTAL rendered line budget for the whole box (top
// border + header + data rows + bottom border), <= 0 meaning unbounded
// (bead pg2-zxf3d's fix): when the focused/fill-zone pane's real content
// would exceed it, paneClampLines drops trailing data rows and replaces
// them with a single "N more" summary line so the box's own top/bottom
// border structure survives intact; clampBoxLines is then an unconditional
// backstop for the one case paneClampLines cannot -- maxLines too small
// even to fit both borders (e.g. a near-pinnedFloorHeight terminal
// squeeze) -- see both functions' own docs. Before this bead, every
// renderFill closure for the Listeners/Sources/Queues fill zone ignored
// the height concatZones (zones.go) actually handed it and always
// rendered every row, which could overflow the terminal and scroll the
// pinned top zone off-screen even with tea.WithAltScreen() engaged
// [pg2-x9w25 regression].
func renderPaneBox(title string, headers []string, staticWidths []int, rows [][]string, emptyMsg string, budget, maxLines int) string {
	var lines []string
	if len(rows) == 0 {
		if emptyMsg != "" {
			lines = append(lines, emptyMsg)
		}
	} else {
		widths := paneColumnWidths(headers, rows, staticWidths, budget)
		headerLine := formatPaneRow(headers, widths)
		dataLines := make([]string, len(rows))
		for i, r := range rows {
			dataLines[i] = formatPaneRow(r, widths)
		}
		lines = paneClampLines(headerLine, dataLines, maxLines)
	}
	return clampBoxLines(paneFrame(title, lines), maxLines)
}

// paneClampLines resolves the actual header+data content lines a pane box
// renders under a total-box-line budget maxLines (bead pg2-zxf3d's fix for
// pg2-x9w25's regression: the focused-pane fill zone must never render
// more lines than zones.go's own layout budget allotted it).
//
// maxLines <= 0 means unbounded (every unfocused pane, and every
// pre-existing call site before this bead): the header plus every data
// line renders unchanged.
//
// Otherwise `available` is maxLines minus paneFrame's own two border
// lines (top + bottom), which are ALWAYS present regardless of content --
// this function chooses which header/data lines fit within THAT budget,
// so paneFrame's eventual total output (len(returned)+2) already meets
// maxLines on its own, without depending on a later truncation pass to
// fix up an over-budget result (a first version of this fix did exactly
// that -- truncated the already-built box from the bottom -- which lost
// the bottom border whenever the naive row-count math left no room for
// it, silently rendering a box with no closing line at all).
//
// When header+data already fits `available`, everything renders
// unchanged (the common case: a realistic handler/source count against a
// tall-enough terminal). When it does not fit, the header always renders
// if there is any room at all, and a "N more" summary line replaces
// whatever trailing data rows do not fit. `available <= 0` (an extreme,
// near-pinnedFloorHeight terminal squeeze) means not even the header
// fits: this returns nil, so the box renders as bare top+bottom borders
// with no content line -- still well-formed, unlike losing the bottom
// border to a mid-content truncation.
func paneClampLines(headerLine string, dataLines []string, maxLines int) []string {
	if maxLines <= 0 {
		return append([]string{headerLine}, dataLines...)
	}
	available := maxLines - 2 // top border + bottom border, always present
	if available <= 0 {
		return nil
	}
	if len(dataLines)+1 <= available {
		return append([]string{headerLine}, dataLines...)
	}
	remaining := available - 1 // one line for the header, always shown when it fits at all
	if remaining <= 0 {
		return []string{headerLine}
	}
	shown := remaining - 1 // reserve one line for the "N more" summary
	if shown < 0 {
		shown = 0
	}
	more := len(dataLines) - shown
	lines := append([]string{headerLine}, dataLines[:shown]...)
	if more > 0 {
		lines = append(lines, fmt.Sprintf("… %d more row(s) not shown -- resize taller", more))
	}
	return lines
}

// clampBoxLines is renderPaneBox's unconditional backstop: paneClampLines
// already sizes the header/data/more-line content so the box's own
// top+bottom border structure survives, but that guarantee needs at least
// 2 lines of budget (the two borders themselves); a maxLines below that --
// an extreme, near-pinnedFloorHeight terminal squeeze (zones.go's own fill
// zone can be handed a bodyHeight as low as 1) -- cannot fit even the
// borders. This truncates the fully-built box string to maxLines lines as
// a last resort, so the one invariant that actually matters -- a
// renderFill closure never returns more lines than the height budget
// concatZones (zones.go) handed it -- holds unconditionally, rather than
// relying on paneClampLines alone to get every edge case right.
func clampBoxLines(s string, maxLines int) string {
	if maxLines <= 0 {
		return s
	}
	lines := strings.Split(s, "\n")
	if len(lines) <= maxLines {
		return s
	}
	return strings.Join(lines[:maxLines], "\n")
}

// paneBoxOverhead is how many columns paneFrame's own border/padding add
// to a content line beyond the joined cell widths themselves: "│ " (2)
// on the left, " │" (2) on the right.
const paneBoxOverhead = 4

// paneColumnWidths chooses the actual per-column widths one pane box's
// row(s) render at [pg2-hlpuv]. Before this function existed, every
// caller was frozen at the tier's declared staticWidths regardless of the
// terminal's real size -- a long Role/Source-name/Registry-ID value
// always got ellipsis-truncated by formatPaneRow even when the terminal
// had plenty of free space to show it in full. This consciously
// supersedes that choice (paneFrame's own doc, below, names it as a
// deliberate "Task 4.6" decision) rather than treating it as a bugfix on
// an oversight.
//
// Each column's NATURAL width -- the widest of its header and every cell
// actually being rendered (ANSI/width-aware via lipgloss.Width), floored
// at its staticWidths minimum -- becomes that column's rendered width as
// long as the whole row still fits budget: every column's natural width,
// plus the (n-1) inter-column spaces formatPaneRow's strings.Join adds,
// plus paneBoxOverhead. budget <= 0 (no terminal width known -- every
// direct caller in this package's own tests before real terminal
// geometry exists) is treated as unbounded, so natural widths always
// render uncapped; this is also why callers whose content already fits
// staticWidths render byte-identical output whether or not a budget is
// given -- natural width equals the static width whenever nothing
// overflows it.
//
// When the natural row does NOT fit budget, this function never
// truncates content itself -- it only picks smaller widths. It grows
// each column from its staticWidths floor toward its natural width one
// column at a time (round-robin, so no single column monopolizes
// whatever spare room exists) until budget is exhausted, or falls back
// to staticWidths verbatim when there is no spare room at all (budget
// does not even cover the static minimums) -- exactly matching this
// package's pre-pg2-hlpuv behavior in that case. Any column whose chosen
// width still falls short of its natural width is truncated by
// formatPaneRow when the row is actually rendered, exactly as it always
// was [pg2-8iy1m]: that fix's guard (truncate a cell to its column width
// before lipgloss pads/renders it, so an overflowing value never wraps
// across physical lines and corrupts the box's borders) is unconditional
// in formatPaneRow regardless of how the width it was given got chosen,
// so it is preserved here verbatim for the case where the terminal
// genuinely lacks room.
func paneColumnWidths(headers []string, rows [][]string, staticWidths []int, budget int) []int {
	n := len(staticWidths)
	natural := make([]int, n)
	copy(natural, staticWidths)
	for i := 0; i < n && i < len(headers); i++ {
		if w := lipgloss.Width(headers[i]); w > natural[i] {
			natural[i] = w
		}
	}
	for _, r := range rows {
		for i := 0; i < n && i < len(r); i++ {
			if w := lipgloss.Width(r[i]); w > natural[i] {
				natural[i] = w
			}
		}
	}

	if budget <= 0 {
		return natural
	}

	sumWidths := func(ws []int) int {
		total := 0
		for _, w := range ws {
			total += w
		}
		return total
	}
	available := budget - paneBoxOverhead - (n - 1)
	if sumWidths(natural) <= available {
		return natural
	}
	if available <= sumWidths(staticWidths) {
		return append([]int(nil), staticWidths...)
	}

	widths := append([]int(nil), staticWidths...)
	remaining := available - sumWidths(staticWidths)
	for remaining > 0 {
		grew := false
		for i := 0; i < n && remaining > 0; i++ {
			if widths[i] < natural[i] {
				widths[i]++
				remaining--
				grew = true
			}
		}
		if !grew {
			break
		}
	}
	return widths
}

// renderPaneBoxPlain is renderPaneBox's un-columned sibling for the
// Activity pane, whose rows are already fully-composed strings.
func renderPaneBoxPlain(title string, rows []string, emptyMsg string) string {
	lines := rows
	if len(rows) == 0 && emptyMsg != "" {
		lines = []string{emptyMsg}
	}
	return paneFrame(title, lines)
}

// formatPaneRow lays out cells at their declared column widths, truncating
// (never wrapping) any cell that overflows its column [pg2-8iy1m].
// lipgloss's Style.Width() word-wraps content wider than the width given
// rather than only padding it -- so a Role/Bind-list/Source-name/Registry-ID
// value at or beyond its column's budget (all unbounded, operator-supplied
// strings) split that one cell across multiple physical lines, which both
// broke that row's own box border (the continuation lines carried no
// leading "│ "/trailing " │") and pushed every following row out of column
// alignment with the header. Truncating each cell to its column width first
// (render.Line, ANSI/width-aware, matching modalLeftColumnWidth's and
// legendRows' dynamic-width fixes for the same fixed-width-column shape,
// pg2-y6sy5/pg2-58ecs) guarantees every rendered row stays exactly one
// physical line with columns starting at the same offset, at the cost of an
// ellipsis on the rare overflowing value instead of a corrupted pane.
func formatPaneRow(cells []string, widths []int) string {
	parts := make([]string, len(cells))
	for i, c := range cells {
		w := 0
		if i < len(widths) {
			w = widths[i]
		}
		if w > 0 {
			parts[i] = lipgloss.NewStyle().Width(w).Render(render.Line(c, w))
		} else {
			parts[i] = c
		}
	}
	return strings.Join(parts, " ")
}

// paneFrame wraps content lines in a "┌ Title ─...─┐" / "└─...─┘" box,
// sized to the content's own widest line -- pane boxes are composed
// STACKED (not side-by-side) in this packet's zone-ladder wiring
// [design: Task 4.6 Files]; the terminal-width clip that matters for a
// real terminal is applied once, at the top of the zone ladder
// (zones.go's concatZones -> render.Block), not per-pane here. That
// remains true after pg2-hlpuv: paneFrame itself still never stretches a
// box wider than its own content, and still never re-clips per pane.
// What changed is what counts as "its own content" -- paneColumnWidths
// (above) now lets a row's columns grow toward their natural,
// untruncated size when the terminal has room, so a box arriving here
// can legitimately be much wider than the tier's old fixed minimums.
// Task 4.6 originally treated "content-sized, clip-only, never padded
// up" as covering column width too (deliberately never widening a
// column to use free terminal space); pg2-hlpuv consciously supersedes
// that half of the choice while leaving paneFrame's own box-sizing
// mechanism untouched.
//
// The top border's dash count is `inner - title width` (not `- 1`)
// [pg2-8iy1m]: every content/bottom line totals `inner + 4` columns
// ("│ " + inner + " │", "└" + (inner+2) + "┘"), so the top border -- "┌ " +
// title + " " + dashes + "┐" = title_width + dashes + 4 -- needs
// dashes = inner - title_width to reach that same total. The previous
// "- 1" made the top border exactly one column narrower than every other
// line of the box on every single render, regardless of overflow -- the
// box's own frame didn't align with itself.
func paneFrame(title string, lines []string) string {
	inner := lipgloss.Width(title) + 2
	for _, l := range lines {
		if w := lipgloss.Width(l); w > inner {
			inner = w
		}
	}
	var b strings.Builder
	b.WriteString("┌ " + title + " " + strings.Repeat("─", max(0, inner-lipgloss.Width(title))) + "┐\n")
	for _, l := range lines {
		pad := inner - lipgloss.Width(l)
		if pad < 0 {
			pad = 0
		}
		b.WriteString("│ " + l + strings.Repeat(" ", pad) + " │\n")
	}
	b.WriteString("└" + strings.Repeat("─", inner+2) + "┘")
	return b.String()
}
