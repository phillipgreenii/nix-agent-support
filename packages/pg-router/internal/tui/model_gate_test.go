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

// Each tab marks the gated participants it lists in their own rows: the role on
// the Listeners tab, the source on the Sources tab, and the Overview summarises
// the resource that holds them.
func TestRenderMain_ShowsGatedMarkers(t *testing.T) {
	m := gatedModel(t, render.NewTheme(false))
	m.focusedPane = paneListeners
	if out := m.renderMain(); strings.Count(out, "gated: cpu=HIGH") != 1 || !strings.Contains(out, "worker") {
		t.Fatalf("Listeners tab: want the marker once, on the worker row:\n%s", out)
	}
	m.focusedPane = paneSources
	if out := m.renderMain(); strings.Count(out, "gated: cpu=HIGH") != 1 || !strings.Contains(out, "feed") {
		t.Fatalf("Sources tab: want the marker once, on the feed row:\n%s", out)
	}
	m.focusedPane = paneOverview
	if out := m.renderMain(); !strings.Contains(out, "roles: ghost, worker; sources: feed") {
		t.Fatalf("Overview: the Gates block should name what cpu holds:\n%s", out)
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

// Queues and Activity say dispatch is halted only when EVERY dispatching role is
// held by a gate; one gated role among others leaves them showing.
func TestRenderMain_QueuesSuppressedOnlyWhenEveryRoleIsHeld(t *testing.T) {
	m := gatedModel(t, render.NewTheme(false))
	m.height = 60
	m.reply.Queues = []Queue{{Type: "t.a", Depth: 2}}
	m.focusedPane = paneOverview

	if out := m.renderMain(); strings.Contains(out, "suppressed") || !strings.Contains(out, "t.a") {
		t.Fatalf("one of two roles is gated: Queues must still show:\n%s", out)
	}

	// Hold the second role too: now nothing dispatches.
	m.reply.PausedRoles = append(m.reply.PausedRoles, PausedRole{Role: "free", Failing: []FailingClause{{Clause: "cpu == LOW", Resource: "cpu", Level: "HIGH", Kind: "level"}}})
	if out := m.renderMain(); !strings.Contains(out, "suppressed") {
		t.Fatalf("every role is gated: Queues should say dispatch is halted:\n%s", out)
	}
}

func TestAllRolesHeld(t *testing.T) {
	held := func(roles ...string) []PausedRole {
		var out []PausedRole
		for _, r := range roles {
			out = append(out, PausedRole{Role: r})
		}
		return out
	}
	on := func(roles ...string) []Listener {
		var out []Listener
		for _, r := range roles {
			out = append(out, Listener{Role: r, Enabled: true})
		}
		return out
	}
	for _, tc := range []struct {
		name string
		r    StatusReply
		want bool
	}{
		{"no listeners", StatusReply{PausedRoles: held("x")}, false},
		{"none held", StatusReply{Listeners: on("a", "b")}, false},
		{"one of two held", StatusReply{Listeners: on("a", "b"), PausedRoles: held("a")}, false},
		{"all held", StatusReply{Listeners: on("a", "b"), PausedRoles: held("a", "b")}, true},
		{"a disabled role does not count", StatusReply{Listeners: []Listener{{Role: "a", Enabled: true}, {Role: "off"}}, PausedRoles: held("a")}, true},
		{"an excluded role does not count", StatusReply{Listeners: []Listener{{Role: "a", Enabled: true}, {Role: "ex", Enabled: true, Excluded: true}}, PausedRoles: held("a")}, true},
		{"only disabled roles", StatusReply{Listeners: []Listener{{Role: "off"}}, PausedRoles: held("off")}, false},
	} {
		if got := allRolesHeld(tc.r); got != tc.want {
			t.Errorf("%s: allRolesHeld = %v, want %v", tc.name, got, tc.want)
		}
	}
}
