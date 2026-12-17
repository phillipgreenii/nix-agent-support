package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-router/internal/tui/render"
)

// gatedModel is a Model showing replyWithGates: role "worker" and source "feed"
// held by the cpu level.
func gatedModel(t *testing.T, theme render.Theme) *Model {
	t.Helper()
	m := NewModel(Options{}, theme)
	m.width, m.height = 160, 60
	m.reply = replyWithGates()
	m.reply.Listeners = []Listener{{Role: "worker", Enabled: true}, {Role: "free", Enabled: true}}
	for i := range m.reply.Sources {
		m.reply.Sources[i].Enabled = true
	}
	return m
}

// The main screen marks the gated role and the gated source in their own rows.
func TestRenderMain_ShowsGatedMarkers(t *testing.T) {
	m := gatedModel(t, render.NewTheme(false))
	out := m.renderMain()
	if got := strings.Count(out, "gated: cpu=HIGH"); got != 2 {
		t.Fatalf("want the marker on the worker row and the feed row (2), got %d:\n%s", got, out)
	}
}

// Gated panes are no longer dimmed: the Listeners and Sources content, which
// holds the gated markers, is identical whether or not a role is gated, because
// the marker itself now carries that signal.
func TestRenderPaneContent_GatedPanesAreNotDimmed(t *testing.T) {
	forceColorProfile(t)
	m := gatedModel(t, render.NewTheme(true)) // colour on: dimming would change the bytes
	now := time.Now()
	for _, p := range []int{paneListeners, paneSources} {
		withFlag := m.renderPaneContent(p, true, now, 0)
		withoutFlag := m.renderPaneContent(p, false, now, 0)
		if withFlag != withoutFlag {
			t.Fatalf("pane %d differs when gated (dimmed?):\n%q\n---\n%q", p, withFlag, withoutFlag)
		}
	}
}
