//go:build contract

package main

import (
	"strings"
	"testing"
)

// TestDatedDeferralShapeReturnsToReady runs the real bd against a throwaway
// embedded database. The server-mode tracker never wakes a bead stored as
// status=deferred when its date passes, so every dated deferral MUST be written
// `--status open --defer <date>`; this proves that shape is hidden from the
// ready list while the date is ahead and listed again once the date has passed,
// with its status still open (no wake step needed), and that the shapes which
// store status=deferred (a bare `--defer <date>`, `bd defer --until`) are the
// ones the docs forbid.
func TestDatedDeferralShapeReturnsToReady(t *testing.T) {
	skipNoBin(t, "bd")
	isolate(t)
	t.Setenv("BEADS_DOLT_AUTO_START", "0")
	t.Setenv("BD_NON_INTERACTIVE", "1")

	ws := t.TempDir()
	bdInit(t, ws, "dw")
	meta := shellOut(t, ws, "cat", ".beads/metadata.json")
	if !strings.Contains(meta, `"dolt_mode": "embedded"`) {
		t.Skipf("throwaway bd database is not embedded; refusing to run: %s", meta)
	}

	future := seedBead(t, ws, "open with a future defer")
	shellOut(t, ws, "bd", "update", future, "--status", "open", "--defer", "2099-01-01")
	past := seedBead(t, ws, "open with a past defer")
	// bd warns about a past date but stores it.
	shellOut(t, ws, "bd", "update", past, "--status", "open", "--defer", "2026-01-01")
	bare := seedBead(t, ws, "bare --defer date")
	shellOut(t, ws, "bd", "update", bare, "--defer", "2099-01-01")

	// Status as stored, read before any ready call (bd ready may wake deferred beads).
	for id, want := range map[string]string{future: "open", past: "open", bare: "deferred"} {
		if got := beadStatus(t, ws, id); got != want {
			t.Errorf("%s status = %q, want %q (the bare form must be the one that stores deferred)", id, got, want)
		}
	}

	ready := readyIDs(t, ws)
	if ready[future] {
		t.Errorf("open bead with a future defer is in bd ready")
	}
	if !ready[past] {
		t.Errorf("open bead whose defer date has passed is not in bd ready")
	}
	if ready[bare] {
		t.Errorf("deferred bead with a future date is in bd ready")
	}
	if got := beadStatus(t, ws, past); got != "open" {
		t.Errorf("past-dated open bead status = %q after bd ready, want open", got)
	}
}

func beadStatus(t *testing.T, ws, id string) string {
	t.Helper()
	out := shellOut(t, ws, "bd", "show", id, "--json")
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, `"status":`) {
			return strings.Trim(strings.TrimPrefix(l, `"status":`), ` ",`)
		}
	}
	t.Fatalf("no status in bd show %s: %s", id, out)
	return ""
}
