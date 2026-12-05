package settle

import (
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
)

// decideAfterCheck is pure: this table builds no store, copier, clock or parser.
func TestDecideAfterCheckTable(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	since := now.Add(-time.Hour)
	fails := []Failure{{File: 1, Path: "a", Reason: "unparsed"}, {File: 2, Path: "b", Reason: "other"}}
	const j = `[{"file":1}]`
	held := func(reason, detail string) *store.StageRow {
		return &store.StageRow{Stage: StageHeld, Reason: reason, Detail: detail, SinceNS: since.UnixNano()}
	}
	regen := []store.File{{ID: 7}}

	tests := []struct {
		name string
		in   CheckFacts
		want CheckDecision
	}{
		{
			name: "check fails, no row: new hold since now",
			in:   CheckFacts{Fails: fails, FailsJSON: j, Now: now},
			want: CheckDecision{Action: checkHold, CommitHold: true, Since: now, Reason: "unparsed"},
		},
		{
			name: "check fails, row is quiet-stage other: since now",
			in:   CheckFacts{Fails: fails, FailsJSON: j, Now: now, Row: &store.StageRow{Stage: StageSettled, SinceNS: 5}},
			want: CheckDecision{Action: checkHold, CommitHold: true, Since: now, Reason: "unparsed"},
		},
		{
			name: "check fails, held with other reason: keep since, commit",
			in:   CheckFacts{Fails: fails, FailsJSON: j, Now: now, Row: held("other", j)},
			want: CheckDecision{Action: checkHold, CommitHold: true, Since: since, Reason: "unparsed"},
		},
		{
			name: "check fails, held with other detail: keep since, commit",
			in:   CheckFacts{Fails: fails, FailsJSON: j, Now: now, Row: held("unparsed", "[]")},
			want: CheckDecision{Action: checkHold, CommitHold: true, Since: since, Reason: "unparsed"},
		},
		{
			name: "check fails, same reason and detail: no-op hold keeps since",
			in:   CheckFacts{Fails: fails, FailsJSON: j, Now: now, Row: held("unparsed", j)},
			want: CheckDecision{Action: checkHold, CommitHold: false, Since: since, Reason: "unparsed"},
		},
		{
			name: "check fails from a held start: still a hold, no clear",
			in:   CheckFacts{Fails: fails, FailsJSON: j, Now: now, WasHeld: true, Row: held("unparsed", j)},
			want: CheckDecision{Action: checkHold, CommitHold: false, Since: since, Reason: "unparsed"},
		},
		{
			name: "regeneration: new generation, stays quiet",
			in:   CheckFacts{Regen: regen, Now: now, Clone: true},
			want: CheckDecision{Action: checkRegen},
		},
		{
			name: "regeneration from a held start does not clear",
			in:   CheckFacts{Regen: regen, Now: now, Clone: true, WasHeld: true},
			want: CheckDecision{Action: checkRegen},
		},
		{
			name: "failures win over regeneration",
			in:   CheckFacts{Fails: fails, FailsJSON: j, Regen: regen, Now: now},
			want: CheckDecision{Action: checkHold, CommitHold: true, Since: now, Reason: "unparsed"},
		},
		{
			name: "check passes, byte mode",
			in:   CheckFacts{Now: now},
			want: CheckDecision{Action: checkSettleBytes},
		},
		{
			name: "check passes, clone mode",
			in:   CheckFacts{Now: now, Clone: true},
			want: CheckDecision{Action: checkSettleClone},
		},
		{
			name: "held row now passes: clear check_passed, byte mode",
			in:   CheckFacts{Now: now, WasHeld: true},
			want: CheckDecision{Action: checkSettleBytes, ClearFirst: "check_passed"},
		},
		{
			name: "held row now passes: clear check_passed, clone mode",
			in:   CheckFacts{Now: now, WasHeld: true, Clone: true},
			want: CheckDecision{Action: checkSettleClone, ClearFirst: "check_passed"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := decideAfterCheck(tc.in)
			if got.Action != tc.want.Action || got.ClearFirst != tc.want.ClearFirst ||
				got.CommitHold != tc.want.CommitHold || got.Reason != tc.want.Reason ||
				!got.Since.Equal(tc.want.Since) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}
