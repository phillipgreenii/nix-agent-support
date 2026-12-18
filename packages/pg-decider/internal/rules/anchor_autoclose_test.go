package rules

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/phillipgreenii/pg-decider/internal/action"
	"github.com/phillipgreenii/pg-decider/internal/decide"
	"github.com/phillipgreenii/pg-decider/internal/view"
)

// anchorClosePatch loads an anchor fixture, sets the PR state, the decorations'
// close members and (when non-empty) the anchor's recorded marker, and parses
// the patched JSON.
func anchorClosePatch(t *testing.T, fixture, state string, deco map[string]any, marker string) *view.DeskView {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "anchor", fixture+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	snap := m["snapshot"].(map[string]any)
	snap["state"] = state
	snap["merged"] = state == "merged"
	d := m["decorations"].(map[string]any)
	for k, v := range deco {
		d[k] = v
	}
	if marker != "" {
		for _, l := range m["links"].([]any) {
			link := l.(map[string]any)
			if link["id"] == "bd-1" {
				link["metadata"].(map[string]any)[anchorAutoClosedKey] = marker
			}
		}
	}
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	v, err := view.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func anchorClosedEval(v *view.DeskView) decide.Result {
	return anchorRule2("all.closed").Evaluate(anchorInput(v))
}

func anchorRule2(id string) decide.Rule {
	for _, r := range decide.RulesFor(decide.EntityTypePR) {
		if r.ID() == id {
			return r
		}
	}
	panic("rule not registered: " + id)
}

func autoClose(by, event string) map[string]any {
	return map[string]any{
		"close_kind": "auto-timeout", "closed_by": by, "closed_at": "2026-12-01T10:00:00Z", "closed_event_id": event,
	}
}

const closedWithChildren = "closed_merged_open_anchor_two_children"

var closesOnly = []string{"close review-pr bd-2", "close fix-ci bd-3", "close anchor bd-1"}

func TestAnchorAllClosedRecoveryNote(t *testing.T) {
	withNote := append([]string{"comment anchor bd-1", "update anchor bd-1"}, closesOnly...)
	cases := []struct {
		name   string
		view   *view.DeskView
		want   []string
		reason string // the skip reason when no action is wanted
	}{
		{
			"auto-timeout closes as today, then one comment and the marker",
			anchorClosePatch(t, closedWithChildren, "closed", autoClose("example-cleanup", "CE_1"), ""), withNote, "",
		},
		{
			"operator close: no comment, no marker",
			anchorClosePatch(t, closedWithChildren, "closed", map[string]any{"close_kind": "operator", "closed_by": "someone", "closed_event_id": "CE_1"}, ""), closesOnly, "",
		},
		{
			"merged close: no comment",
			anchorClosePatch(t, closedWithChildren, "merged", map[string]any{"close_kind": "merged", "closed_by": "example-cleanup", "closed_event_id": "CE_1"}, ""), closesOnly, "",
		},
		{
			"unknown closer: no comment",
			anchorClosePatch(t, closedWithChildren, "closed", map[string]any{"close_kind": "unknown"}, ""), closesOnly, "",
		},
		{
			"no close kind at all: no comment (a view that predates the member)",
			anchorClosePatch(t, closedWithChildren, "closed", nil, ""), closesOnly, "",
		},
		{
			"auto-timeout without an event id: no comment, nothing to key it on",
			anchorClosePatch(t, closedWithChildren, "closed", map[string]any{"close_kind": "auto-timeout", "closed_by": "example-cleanup"}, ""), closesOnly, "",
		},
		{
			"a close event already recorded on the anchor: closes only",
			anchorClosePatch(t, closedWithChildren, "closed", autoClose("example-cleanup", "CE_1"), "CE_1"), closesOnly, "",
		},
		{
			"a re-close of a reopened PR is a new event: a new comment",
			anchorClosePatch(t, closedWithChildren, "closed", autoClose("example-cleanup", "CE_2"), "CE_1"), withNote, "",
		},
		{
			"all closed already and the comment failed earlier: only the note is retried",
			anchorClosePatch(t, "closed_all_closed_after", "closed", autoClose("example-cleanup", "CE_1"), ""),
			[]string{"comment anchor bd-1", "update anchor bd-1"},
			"",
		},
		{
			"all closed already and the marker is recorded: nothing to do",
			anchorClosePatch(t, "closed_all_closed_after", "closed", autoClose("example-cleanup", "CE_1"), "CE_1"),
			[]string{},
			action.ReasonAlreadyHandled,
		},
		{
			"no anchor: no comment",
			anchorClosePatch(t, "closed_no_anchor", "closed", autoClose("example-cleanup", "CE_1"), ""),
			[]string{},
			action.ReasonNotMatched,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := anchorClosedEval(c.view)
			if got := anchorSummary(res); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("actions = %v, want %v", got, c.want)
			}
			if len(c.want) == 0 {
				if got := anchorSkipReason(res); got != c.reason {
					t.Fatalf("skip reason = %q, want %q", got, c.reason)
				}
			}
		})
	}
}

func TestAnchorAllClosedRecoveryNoteContent(t *testing.T) {
	v := anchorClosePatch(t, closedWithChildren, "closed", autoClose("example-cleanup", "CE_9"), "")
	res := anchorClosedEval(v)
	var comments, markers int
	for _, a := range res.Actions {
		switch a.Op {
		case action.OpComment:
			comments++
			if *a.Target != "bd-1" || a.RequiresPrior {
				t.Errorf("comment must target the anchor and depend on no close: %+v", a)
			}
			body := a.Fields.Body
			lead := "Closed by example-cleanup (timeout cleanup), not an operator decision. Restorable."
			if !strings.HasPrefix(body, lead+"\n") {
				t.Errorf("body does not lead with the one-line note:\n%s", body)
			}
			for _, want := range []string{
				"acme/widgets#42", "feature/retry", "Base branch: main", "2026-12-01T10:00:00Z", "Remote branch: deleted",
				"refs/pull/42/head", "git push origin feature/retry", "gh pr reopen 42 -R acme/widgets",
				"gh pr create --draft", "only once its head branch exists again",
			} {
				if !strings.Contains(body, want) {
					t.Errorf("body lacks %q:\n%s", want, body)
				}
			}
			if strings.Contains(body, "9f3c1e2") {
				t.Errorf("body names a commit by SHA:\n%s", body)
			}
		case action.OpUpdate:
			markers++
			if got := a.Fields.Metadata[anchorAutoClosedKey]; got != "CE_9" || !a.RequiresPrior || *a.Target != "bd-1" {
				t.Errorf("marker update = %+v", a)
			}
		}
		if a.Op != action.OpClose && *a.Target != "bd-1" {
			t.Errorf("only the anchor is commented or marked, got %s on %s", a.Op, *a.Target)
		}
	}
	if comments != 1 || markers != 1 {
		t.Errorf("comments = %d, markers = %d, want 1 and 1", comments, markers)
	}
}

// An unclassifiable close (unknown closer, or auto-timeout with no event id)
// closes as today and logs one warning; a recovered, operator or merged close
// logs none.
func TestAnchorAllClosedWarnsOnAnUnclassifiedClose(t *testing.T) {
	cases := []struct {
		name  string
		state string
		deco  map[string]any
		warns int
	}{
		{"unknown closer", "closed", map[string]any{"close_kind": "unknown"}, 1},
		{"auto-timeout without an event id", "closed", map[string]any{"close_kind": "auto-timeout", "closed_by": "example-cleanup"}, 1},
		{"operator close", "closed", map[string]any{"close_kind": "operator", "closed_by": "someone"}, 0},
		{"auto-timeout with an event id", "closed", autoClose("example-cleanup", "CE_1"), 0},
		{"merged", "merged", map[string]any{"close_kind": "merged"}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got []string
			old := anchorWarn
			anchorWarn = func(f string, a ...any) { got = append(got, fmt.Sprintf(f, a...)) }
			defer func() { anchorWarn = old }()
			anchorClosedEval(anchorClosePatch(t, closedWithChildren, c.state, c.deco, ""))
			if len(got) != c.warns {
				t.Fatalf("warnings = %q, want %d", got, c.warns)
			}
		})
	}
}

// A hidden finished PR still has its anchor closed (all.closed runs for a
// hidden terminal PR), and the recovery note rides with that close; every other
// rule stays silent.
func TestAnchorAllClosedRecoveryNoteForAHiddenPR(t *testing.T) {
	v := anchorClosePatch(t, closedWithChildren, "closed", autoClose("example-cleanup", "CE_1"), "")
	v.Annotations.Hidden.Value = true
	res := decide.Decide(v, decide.EntityTypePR)
	var ops []string
	for _, a := range res.Actions {
		if a.Rule != "all.closed" {
			t.Errorf("a hidden PR produced an action of rule %s", a.Rule)
		}
		ops = append(ops, string(a.Op))
	}
	want := []string{"comment", "update", "close", "close", "close"}
	if !reflect.DeepEqual(ops, want) {
		t.Errorf("ops = %v, want %v", ops, want)
	}
}

// The recovery note leaves every other rule's reading of the closed PR alone:
// the work-creating rules still skip it, now naming how it closed.
func TestAnchorTerminalSkipNamesTheCloseKind(t *testing.T) {
	v := anchorClosePatch(t, closedWithChildren, "closed", autoClose("example-cleanup", "CE_1"), "")
	res := anchorRule2("review.head-advanced").Evaluate(anchorInput(v))
	if res.Skip == nil || res.Skip.Reason != action.ReasonNotMatched || res.Skip.Facts["close_kind"] != "auto-timeout" {
		t.Fatalf("skip = %+v", res.Skip)
	}
	plain := anchorClosePatch(t, closedWithChildren, "closed", nil, "")
	res = anchorRule2("review.head-advanced").Evaluate(anchorInput(plain))
	if _, has := res.Skip.Facts["close_kind"]; has {
		t.Errorf("a view with no close kind must add no fact: %v", res.Skip.Facts)
	}
}
