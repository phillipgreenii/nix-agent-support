// Package tui implements pg-router's operator-facing terminal UI. This file
// (Task 4.6) carries the pinned zone ladder: zoneSpec and layoutZones,
// adapted from pa-monitor's own layout.go (packages/pa-monitor/internal/
// tui/layout.go) with one new field pa-monitor's version does not have --
// pinned, a zone that NEVER drops regardless of height pressure [design:
// Task 4.6 Contract; ux-6].
package tui

import (
	"fmt"
	"strings"

	"github.com/phillipgreenii/pg-router/internal/tui/render"
)

// pinnedFloorHeight is the height below which even the fill zone is
// dropped -- only the two pinned zones (top zone + footer) render at all
// [design: Task 4.6 Interfaces; Task 4.1 (zone ladder table)]. Chosen to
// match the design's own literal floor: "below terminal height 4, only the
// two pinned zones render."
const pinnedFloorHeight = 4

// zoneSpec describes one row group in the main screen's zone ladder.
//
// Non-fill zones contribute a fixed pre-rendered string. The fill zone
// (there must be exactly one) is rendered last with whatever rows remain
// after every surviving non-fill, non-pinned zone has claimed its share.
//
// pinned zones NEVER drop, no matter how much the terminal height is
// squeezed -- not even when their own combined line count exceeds the
// requested height. dropOrder is consulted only for non-pinned, non-fill
// zones: when the terminal is too short to fit the desired layout, zones
// with the smallest dropOrder are removed first until the fill zone has at
// least 1 row, until only pinned+fill zones remain, or (below
// pinnedFloorHeight) until only the pinned zones remain [design: Task 4.6
// Interfaces; Task 4.6 Step 2].
type zoneSpec struct {
	name      string
	content   string // for non-fill zones; ignored when fill=true
	fill      bool   // exactly one zone must set this
	pinned    bool   // NEW vs. pa-monitor: never drops, even under extreme height pressure
	dropOrder int    // ignored when pinned or fill

	renderFill func(height int) string

	// minLines and renderClamped make a non-fill, non-pinned zone SHRINKABLE: when
	// the fill (focused) zone would get less than fillFloorLines, layoutZones
	// first re-renders such zones down toward minLines (smallest dropOrder
	// first) before it drops any zone. renderClamped(n) returns the zone's
	// content in exactly n lines (n >= minLines). A zone without renderClamped
	// is never shrunk, only dropped.
	minLines      int
	renderClamped func(maxLines int) string
}

// fillFloorLines is how many lines the focused fill zone is guaranteed (or its
// whole natural height, when smaller) before shrinkable zones stop shrinking.
// It fits a bordered table's two borders, header and five rows.
const fillFloorLines = 8

// clampBlock fits a bordered block into maxLines lines: it keeps the first
// maxLines-2 lines (the top border, header and leading rows), then a "... N more"
// line, then the last line (the bottom border). maxLines <= 0 or a block that
// already fits is returned unchanged; below 3 lines the block is cut.
func clampBlock(s string, maxLines int) string {
	if maxLines <= 0 {
		return s
	}
	lines := strings.Split(s, "\n")
	if len(lines) <= maxLines {
		return s
	}
	if maxLines < 3 {
		return strings.Join(lines[:maxLines], "\n")
	}
	keep := maxLines - 2
	hidden := len(lines) - keep - 1
	out := append([]string{}, lines[:keep]...)
	out = append(out, fmt.Sprintf("… %d more", hidden), lines[len(lines)-1])
	return strings.Join(out, "\n")
}

// fillWant is the fill zone's natural height (rendered unbounded); 0 when there
// is no fill zone.
func fillWant(zones []zoneSpec) int {
	for _, z := range zones {
		if z.fill && z.renderFill != nil {
			return strings.Count(z.renderFill(0), "\n") + 1
		}
	}
	return 0
}

// fillFloor is the line count the fill zone is guaranteed: at least
// fillFloorLines, and at least as many as the tallest shrinkable zone still
// shows, so the focused zone is never shorter than an unfocused one, capped at
// its own natural height want.
func fillFloor(zones []zoneSpec, want int) int {
	tallest := 0
	for _, z := range zones {
		if !z.fill && !z.pinned && z.renderClamped != nil {
			tallest = max(tallest, z.lineCount())
		}
	}
	return min(want, max(fillFloorLines, tallest))
}

// shrinkCandidate returns the index of the surviving shrinkable zone (non-pinned,
// non-fill, with renderClamped, taller than its minLines) with the smallest
// dropOrder, or -1.
func shrinkCandidate(zones []zoneSpec) int {
	idx := -1
	for i, z := range zones {
		if z.fill || z.pinned || z.renderClamped == nil || z.lineCount() <= z.minLines {
			continue
		}
		if idx < 0 || z.dropOrder < zones[idx].dropOrder {
			idx = i
		}
	}
	return idx
}

// lineCount returns the number of "\n"-separated lines a zone contributes.
// Non-fill (including pinned): count "\n" + 1 in content. Fill: not used
// (caller supplies height).
func (z zoneSpec) lineCount() int {
	if z.fill || z.content == "" {
		return 0
	}
	return strings.Count(z.content, "\n") + 1
}

// layoutZones returns a string laid out for a terminal `height` rows tall,
// each line clipped to `width` visible columns via render.Block.
//
// When height == 0 the function returns every zone concatenated in source
// order with no padding/truncation/dropping at all (test/headless mode --
// callers driving a real terminal always pass a positive height).
//
// Otherwise: pinned zones always render in full and are never candidates
// for the drop search. Below pinnedFloorHeight, even the fill zone is
// dropped -- only the pinned zones render. Above that floor, non-pinned,
// non-fill zones are dropped by ascending dropOrder (smallest drops first)
// until the fill zone would get at least 1 row, or until none are left to
// drop.
//
// The returned string normally has exactly `height` lines. The ONE
// exception is the pathological case where the pinned zones' OWN combined
// line count already meets or exceeds `height`: they still render in full
// (never truncated -- that would defeat "pinned"), so the output may then
// be longer than `height` [design: Task 4.6 Validation ("PinnedNeverDrops");
// Task 4.6 Acceptance Criteria].
func layoutZones(zones []zoneSpec, width, height int) string {
	if height == 0 {
		return concatZones(zones, 0, width)
	}

	if height < pinnedFloorHeight {
		out := concatZones(pinnedOnly(zones), 0, width)
		return padOrExtend(out, height)
	}

	survivors := append([]zoneSpec(nil), zones...)
	bodyHeight := computeBodyHeight(survivors, height)
	// Focus priority: shrink shrinkable zones (never the fill) until the fill zone
	// has its floor, before any zone is dropped.
	if want := fillWant(survivors); want > 0 {
		// One line at a time, because the floor itself falls as the tallest
		// shrinkable zone shrinks.
		for bodyHeight < fillFloor(survivors, want) {
			idx := shrinkCandidate(survivors)
			if idx < 0 {
				break
			}
			z := survivors[idx]
			survivors[idx].content = z.renderClamped(z.lineCount() - 1)
			bodyHeight = computeBodyHeight(survivors, height)
		}
		// A shrinkable zone already at its minimum is dropped (smallest dropOrder
		// first) rather than leave the fill below its floor.
		for bodyHeight < fillFloor(survivors, want) {
			idx := -1
			for i, z := range survivors {
				if z.fill || z.pinned || z.renderClamped == nil {
					continue
				}
				if idx < 0 || z.dropOrder < survivors[idx].dropOrder {
					idx = i
				}
			}
			if idx < 0 {
				break
			}
			survivors = append(survivors[:idx], survivors[idx+1:]...)
			bodyHeight = computeBodyHeight(survivors, height)
		}
	}
	for bodyHeight < 1 {
		idx := highestPriorityDroppable(survivors)
		if idx < 0 {
			break // only pinned (+ fill) zones remain
		}
		survivors = append(survivors[:idx], survivors[idx+1:]...)
		bodyHeight = computeBodyHeight(survivors, height)
	}
	if bodyHeight < 0 {
		// The pinned zones alone already consume more than `height` --
		// there is no room left for the fill zone at all.
		bodyHeight = 0
	}

	out := concatZones(survivors, bodyHeight, width)
	return padOrExtend(out, height)
}

// pinnedOnly returns the subset of zones with pinned == true, in source
// order -- used by the pinnedFloorHeight branch, which drops everything
// else including the fill zone.
func pinnedOnly(zones []zoneSpec) []zoneSpec {
	out := make([]zoneSpec, 0, len(zones))
	for _, z := range zones {
		if z.pinned {
			out = append(out, z)
		}
	}
	return out
}

// computeBodyHeight = height - sum(lineCount for pinned and non-fill
// survivors). May go negative.
func computeBodyHeight(zones []zoneSpec, height int) int {
	used := 0
	for _, z := range zones {
		if !z.fill {
			used += z.lineCount()
		}
	}
	return height - used
}

// highestPriorityDroppable returns the index in zones of the surviving
// zone with the smallest dropOrder among those that are neither pinned nor
// fill, or -1 if none remain. This is the drop search Task 4.6's own
// acceptance bar requires never return a pinned zone's index.
func highestPriorityDroppable(zones []zoneSpec) int {
	idx := -1
	for i, z := range zones {
		if z.fill || z.pinned {
			continue
		}
		if idx < 0 || z.dropOrder < zones[idx].dropOrder {
			idx = i
		}
	}
	return idx
}

// concatZones joins surviving zones in source order. The fill zone is
// rendered with bodyHeight (skipped entirely when bodyHeight <= 0). Width
// is forwarded to render.Block as the final per-line clip.
//
// bug fix (pg2-x9w25): when bodyHeight <= 0, the fill zone is OMITTED from
// parts entirely rather than contributing an empty string. Appending ""
// looks like a no-op but is not: strings.Join still inserts a "\n"
// separator on each side of that empty part, injecting one stray blank
// line into the output. That extra line pushed the total rendered height
// one row past the requested `height` in exactly the case layoutZones's own
// doc calls out as already accounted for ("the sum of all pinned zones +
// the fill zone's minimum content can never exceed m.height") -- e.g. a
// terminal sized to *exactly* fit the pinned zones (bodyHeight lands on 0,
// not negative) rendered one line taller than it should have, which is
// indistinguishable, without tea.WithAltScreen(), from the top of the
// frame scrolling off. Proven via zones_test.go's
// TestLayoutZones_ExactFitNoStrayBlankLine, which failed with 5 lines for a
// height=4 request before this fix.
func concatZones(zones []zoneSpec, bodyHeight, width int) string {
	parts := make([]string, 0, len(zones))
	for _, z := range zones {
		switch {
		case z.fill:
			if z.renderFill != nil && bodyHeight > 0 {
				parts = append(parts, z.renderFill(bodyHeight))
			}
		default:
			parts = append(parts, z.content)
		}
	}
	joined := strings.Join(parts, "\n")
	if width > 0 {
		joined = render.Block(joined, width)
	}
	return joined
}

// padOrExtend pads s with blank trailing lines until it has at least
// `height` lines. Unlike pa-monitor's own padOrTruncate precedent, it never
// TRUNCATES: a pinned zone's content must survive verbatim even when the
// pinned zones' combined height exceeds `height` (see layoutZones's doc).
// In the ordinary case (no pinned-overflow), the caller has already sized
// the fill zone so the total comes out to exactly `height` lines, and this
// is a no-op.
func padOrExtend(s string, height int) string {
	if height <= 0 {
		return s
	}
	lines := strings.Split(s, "\n")
	for len(lines) < height {
		lines = append(lines, "")
	}
	return strings.Join(lines, "\n")
}
