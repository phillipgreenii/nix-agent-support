package main

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// `open --json` and `pr show --json` read the stored waiting_on_since; the
// "me" variant is present only while the decision is "me".
func TestOpenJSONCarriesWaitingOnSince(t *testing.T) {
	st, openFresh := openTestStore(t)
	withOpenSeams(t, openTestConfig("o/r"), openFresh)
	for n := 1; n <= 3; n++ {
		seedOpenPR(t, st, "o/r", n, "pr", "https://example.test/pull/x", "alice", "team", panelTeamAwaitingMe, 0, []string{"review-requested"}, false, false)
	}
	for id, tc := range map[string]struct{ approvals, since string }{
		"1": {`{"waiting_on":"me"}`, "2026-12-01T10:00:00Z"},
		"2": {`{"waiting_on":"others"}`, "2026-12-01T11:00:00Z"},
		"3": {`{"waiting_on":"me"}`, ""},
	} {
		if err := st.UpsertInterpretation(context.Background(), store.Interpretation{
			Repo: "o/r", EntityType: entityTypePR, EntityID: id, Ownership: "team", Approvals: tc.approvals,
			MatchReasons: `["review-requested"]`, Panel: panelTeamAwaitingMe, AsOf: "2026-09-16T00:00:00Z", WaitingOnSince: tc.since,
		}); err != nil {
			t.Fatal(err)
		}
	}
	out, _, err := runOpenCmd(t, openFlags{all: true, jsonOutput: true})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]map[string]any{}
	for _, r := range jsonRows(t, out) {
		byID[string(rune('0'+int(r["number"].(float64))))] = r
	}
	if r := byID["1"]; r["waiting_on_since"] != "2026-12-01T10:00:00Z" || r["waiting_on_me_since"] != "2026-12-01T10:00:00Z" {
		t.Errorf("row 1 = %v, want both since fields", r)
	}
	if r := byID["2"]; r["waiting_on_since"] != "2026-12-01T11:00:00Z" || r["waiting_on_me_since"] != nil {
		t.Errorf("row 2 = %v, want since only", r)
	}
	if r := byID["3"]; r["waiting_on_since"] != nil || r["waiting_on_me_since"] != nil {
		t.Errorf("row 3 = %v, want neither", r)
	}
}

func TestTypedShowJSONCarriesWaitingOnSince(t *testing.T) {
	f := newViewFixture(t)
	if err := f.seed.UpsertInterpretation(context.Background(), store.Interpretation{
		Repo: "o/r", EntityType: "pr", EntityID: "o/r#5", Ownership: "mine", Category: "feature",
		Urgency: `{"level":"medium"}`, Dispositions: `[]`, Approvals: `{"waiting_on":"me"}`, MatchReasons: `[]`,
		AsOf: "2026-09-29T14:03:10Z", WaitingOnSince: "2026-12-01T10:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	out, _, err := runTypedShowCmd(t, "pr", "5", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Decorations map[string]any `json:"decorations"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatal(err)
	}
	d := v.Decorations
	if d["waiting_on_since"] != "2026-12-01T10:00:00Z" || d["waiting_on_me_since"] != "2026-12-01T10:00:00Z" {
		t.Errorf("decorations = %v, want both since fields", d)
	}
}
