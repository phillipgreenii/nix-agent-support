package tui

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/phillipgreenii/pg-router/internal/textsafe"
	"github.com/phillipgreenii/pg-router/internal/tui/render"
)

// GateHold is one level requirement that applies to a role or a source: a
// failing one holds the participant back (it is gated), a passing one is listed
// on the detail page so the operator sees the whole requirement.
type GateHold struct {
	Clause   string
	Resource string
	// Level is the level in force when known (a failing clause of kind unknown
	// has none).
	Level string
	// Kind is level, unknown or stale for a failing clause; empty for a passing one.
	Kind    string
	Source  string
	Owner   string
	Since   time.Time
	Allowed []string
	Reading *LevelReading
	Passing bool
}

// gateIndex is the one place the reply's gate data is joined, so rows, tab
// badges, detail pages and the Overview summary cannot disagree. Roles and
// sources are separate maps because a role and a source may share a name.
type gateIndex struct {
	roles   map[string][]GateHold
	sources map[string][]GateHold
}

// buildGateIndex joins, per role, the registration's requires clauses (every
// clause, passing and failing, but no owner or start time) with pausedRoles
// (failing clauses only, with level source, owner, start and reading). A paused
// role with no matching registry clause (a disabled role, an implicit clause)
// keeps its failing clauses from pausedRoles alone. A source's holds are its
// gatedBy clauses.
func buildGateIndex(r StatusReply) gateIndex {
	idx := gateIndex{roles: map[string][]GateHold{}, sources: map[string][]GateHold{}}

	paused := map[string][]FailingClause{}
	for _, p := range r.PausedRoles {
		paused[p.Role] = p.Failing
	}
	usedPaused := map[string]map[int]bool{}
	markUsed := func(role string, i int) {
		if usedPaused[role] == nil {
			usedPaused[role] = map[int]bool{}
		}
		usedPaused[role][i] = true
	}

	for _, reg := range r.Registry {
		if len(reg.Requires) == 0 {
			continue
		}
		holds := make([]GateHold, 0, len(reg.Requires))
		for _, c := range reg.Requires {
			h := GateHold{
				Clause:   c.Clause,
				Resource: c.Resource,
				Level:    c.Level,
				Kind:     c.Kind,
				Allowed:  slices.Clone(c.Allowed),
				Passing:  c.Verdict != "fail",
			}
			if h.Passing {
				h.Kind = ""
			} else if i := matchFailing(paused[reg.ID], c.Clause, c.Resource, usedPaused[reg.ID]); i >= 0 {
				markUsed(reg.ID, i)
				enrichFromFailing(&h, paused[reg.ID][i])
			}
			holds = append(holds, h)
		}
		idx.roles[reg.ID] = holds
	}

	for role, failing := range paused {
		for i, f := range failing {
			if usedPaused[role][i] {
				continue
			}
			idx.roles[role] = append(idx.roles[role], holdFromFailing(f))
		}
	}

	for _, s := range r.Sources {
		if len(s.GatedBy) == 0 {
			continue
		}
		holds := make([]GateHold, 0, len(s.GatedBy))
		for _, f := range s.GatedBy {
			holds = append(holds, holdFromFailing(f))
		}
		idx.sources[s.Name] = holds
	}
	return idx
}

// matchFailing finds the first unused failing clause with the same text and
// resource, or -1.
func matchFailing(failing []FailingClause, clause, resource string, used map[int]bool) int {
	for i, f := range failing {
		if !used[i] && f.Clause == clause && f.Resource == resource {
			return i
		}
	}
	return -1
}

func enrichFromFailing(h *GateHold, f FailingClause) {
	if f.Level != "" {
		h.Level = f.Level
	}
	if f.Kind != "" {
		h.Kind = f.Kind
	}
	h.Source = f.Source
	h.Owner = f.Owner
	h.Since = f.Since
	h.Reading = f.Reading
	if len(f.Allowed) > 0 {
		h.Allowed = slices.Clone(f.Allowed)
	}
}

func holdFromFailing(f FailingClause) GateHold {
	h := GateHold{Clause: f.Clause, Resource: f.Resource}
	enrichFromFailing(&h, f)
	return h
}

// roleHolds returns every requirement of the named role in clause order (nil for
// a role with none); sourceHolds returns the failing clauses holding the named
// source (nil when it is not gated).
func (g gateIndex) roleHolds(name string) []GateHold   { return g.roles[name] }
func (g gateIndex) sourceHolds(name string) []GateHold { return g.sources[name] }

// failingHolds is the subset of holds that hold the participant back.
func failingHolds(holds []GateHold) []GateHold {
	var out []GateHold
	for _, h := range holds {
		if !h.Passing {
			out = append(out, h)
		}
	}
	return out
}

// gatedRoleCount and gatedSourceCount count the participants with at least one
// failing hold: the number every tab badge shows.
func (g gateIndex) gatedRoleCount() int { return gatedCount(g.roles) }

func (g gateIndex) gatedSourceCount() int {
	return gatedCount(g.sources)
}

func gatedCount(m map[string][]GateHold) int {
	n := 0
	for _, holds := range m {
		if len(failingHolds(holds)) > 0 {
			n++
		}
	}
	return n
}

// GateResourceRow is one resource currently holding something: its level, who
// set it and since when, and the roles and sources it holds.
type GateResourceRow struct {
	Resource string
	Level    string
	Kind     string
	Source   string
	Owner    string
	Since    time.Time
	Roles    []string
	Sources  []string
}

// blockingResources lists, in resource-name order, each resource with at least
// one failing hold, with the sorted names of the roles and sources it holds.
// Level, owner and start come from the first hold seen in name order.
func (g gateIndex) blockingResources() []GateResourceRow {
	rows := map[string]*GateResourceRow{}
	add := func(m map[string][]GateHold, isRole bool) {
		names := make([]string, 0, len(m))
		for n := range m {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, name := range names {
			seen := map[string]bool{}
			for _, h := range failingHolds(m[name]) {
				row, ok := rows[h.Resource]
				if !ok {
					row = &GateResourceRow{Resource: h.Resource, Level: h.Level, Kind: h.Kind, Source: h.Source, Owner: h.Owner, Since: h.Since}
					rows[h.Resource] = row
				}
				if seen[h.Resource] {
					continue
				}
				seen[h.Resource] = true
				if isRole {
					row.Roles = append(row.Roles, name)
				} else {
					row.Sources = append(row.Sources, name)
				}
			}
		}
	}
	add(g.roles, true)
	add(g.sources, false)
	out := make([]GateResourceRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Resource < out[j].Resource })
	return out
}

// gateMarker renders the row marker for a participant's holds: the first failing
// hold in clause order (not severity), and "+N" when more fail. Empty when no
// hold fails, so a participant with only passing requirements shows no marker.
func gateMarker(holds []GateHold) string {
	failing := failingHolds(holds)
	if len(failing) == 0 {
		return ""
	}
	s := "gated: " + holdText(failing[0])
	if n := len(failing) - 1; n > 0 {
		s += fmt.Sprintf(" +%d", n)
	}
	return s
}

// holdText names one failing hold: resource=level, or resource unknown / stale.
func holdText(h GateHold) string {
	switch h.Kind {
	case "unknown", "stale":
		return h.Resource + " " + h.Kind
	default:
		if h.Level == "" {
			return h.Resource
		}
		return h.Resource + "=" + h.Level
	}
}

// gateColumnText names the failing clauses of a participant's holds for the GATE
// column ("cpu == LOW; net >= UP"); empty when none fails.
func gateColumnText(holds []GateHold) string {
	var parts []string
	for _, h := range failingHolds(holds) {
		parts = append(parts, h.Clause)
	}
	return strings.Join(parts, "; ")
}

// gatedTag is appended to a participant whose own state (disabled, excluded,
// unavailable) outranks the gated marker, so a gate is never hidden by it.
const gatedTag = " [gated]"

// listenerRowHealth is listenerHealthText with the level gates folded in. The
// ranking is disabled > excluded > unavailable > gated > cooling > ok: a gated
// role replaces the cooling or ok text with the marker (keeping the processing
// and busy suffixes), and a disabled, excluded or unavailable role keeps its
// own text and gains the trailing [gated] tag. Not gated reads as before.
func listenerRowHealth(l Listener, holds []GateHold, theme render.Theme) string {
	if len(failingHolds(holds)) == 0 {
		return listenerHealthText(l, theme)
	}
	if !l.Enabled || l.Excluded || l.SelfReportState == "unavailable" {
		return listenerHealthText(l, theme) + theme.Paused.Render(gatedTag)
	}
	return theme.Paused.Render(gateMarker(holds)) + processingSuffix(l.InFlight) + busySuffix(l.Busy, l.InFlight)
}

// sourceRowHealth is sourceHealthText with the level gates folded in: a gated
// source replaces its failing, idle, stale or ok text with the marker (keeping
// the processing and busy suffixes); a disabled or excluded one keeps its own
// text and gains the trailing [gated] tag.
func sourceRowHealth(s Source, now time.Time, holds []GateHold, theme render.Theme) string {
	if len(failingHolds(holds)) == 0 {
		return sourceHealthText(s, now, theme)
	}
	if !s.Enabled || s.Excluded {
		return sourceHealthText(s, now, theme) + theme.Paused.Render(gatedTag)
	}
	return theme.Paused.Render(gateMarker(holds)) + processingSuffix(s.InFlight) + busySuffix(s.Busy, s.InFlight)
}

// renderGatesSection renders the detail page's Gates block: a summary line, then
// one line per requirement in clause order, failing ones first-class ("FAIL")
// and passing ones listed too ("pass") so the operator sees what the participant
// needs and where it stands. A failing line names the level in force (or that it
// is stale or unknown), what would pass, who set the level and since when, and
// the reading behind it. For a source, the summary adds that the whole set of its
// enabled consumers is held, which is why the source is not polled.
func renderGatesSection(holds []GateHold, now time.Time, isSource bool) string {
	var b strings.Builder
	if len(holds) == 0 {
		b.WriteString(gatesLabel(isSource) + "none\n")
		return b.String()
	}
	failing := failingHolds(holds)
	fmt.Fprintf(&b, "%s%d of %d requirements hold it", gatesLabel(isSource), len(failing), len(holds))
	if isSource && len(failing) > 0 {
		b.WriteString(" (all enabled consumers of this source are held)")
	}
	b.WriteString("\n")
	for _, h := range holds {
		tag := "pass"
		if !h.Passing {
			tag = "FAIL"
		}
		fmt.Fprintf(&b, "  %s  %s", tag, textsafe.Sanitize(h.Clause))
		var parts []string
		switch {
		case h.Kind == "stale":
			parts = append(parts, "stale")
		case h.Kind == "unknown":
			parts = append(parts, "level unknown")
		case h.Level != "":
			parts = append(parts, "level "+textsafe.Sanitize(h.Level))
		}
		if len(h.Allowed) > 0 {
			parts = append(parts, "allowed "+textsafe.Sanitize(strings.Join(h.Allowed, ",")))
		}
		if !h.Passing && h.Owner != "" {
			by := "set by " + textsafe.Sanitize(h.Owner)
			if h.Source != "" {
				by += " via " + textsafe.Sanitize(h.Source)
			}
			parts = append(parts, by)
		}
		if !h.Passing && !h.Since.IsZero() && !now.IsZero() {
			parts = append(parts, "held "+formatHeld(now.Sub(h.Since)))
		}
		if h.Reading != nil {
			parts = append(parts, fmt.Sprintf("reading %g %s", h.Reading.Value, textsafe.Sanitize(h.Reading.Unit)))
		}
		if len(parts) > 0 {
			b.WriteString("  (" + strings.Join(parts, ", ") + ")")
		}
		b.WriteString("\n")
	}
	return b.String()
}

// formatHeld renders how long a gate has held in its largest whole unit: seconds
// under a minute, minutes under an hour, hours under two days, then days.
func formatHeld(d time.Duration) string {
	switch {
	case d < time.Minute:
		return formatSeconds(d)
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	default:
		return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
	}
}

// allRolesHeld reports whether every role that could dispatch (enabled and not
// excluded) is held by a level requirement, so nothing is being dispatched at
// all. One held role among others is NOT this: the rest still work, and the
// Queues and Activity panes say dispatch is halted only when it holds. False when
// no role could dispatch.
func allRolesHeld(r StatusReply) bool {
	paused := make(map[string]bool, len(r.PausedRoles))
	for _, p := range r.PausedRoles {
		paused[p.Role] = true
	}
	dispatching := 0
	for _, l := range r.Listeners {
		if !l.Enabled || l.Excluded {
			continue
		}
		dispatching++
		if !paused[l.Role] {
			return false
		}
	}
	return dispatching > 0
}

// gatesLabel is the "Gates:" label padded to the page's value column: the
// listener page pads its labels to 16 columns, the source page to 15.
func gatesLabel(isSource bool) string {
	if isSource {
		return fmt.Sprintf("%-15s", "Gates:")
	}
	return fmt.Sprintf("%-16s", "Gates:")
}
