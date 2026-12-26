package main

import (
	"slices"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"
)

// TestCorpusAgentControlWorktreeRowsGradeCorrect pins operator ruling R7
// (2026-09-25, repeated in ADR 0075 P5): a command that edits an agent-control
// file (CLAUDE.md, .claude/settings*, .claude/rules/**) inside a linked
// worktree never approves, whether the file is named by a path or reached
// through `cd <worktree>/.claude...`. The rows declare the worktree as a
// linked_worktrees fixture so they grade the same on every host: with the
// recorded worktree absent from disk the path falls inside the main clone as
// .worktrees/<id>/..., which no rule protects, and the row would only look
// correct by accident.
func TestCorpusAgentControlWorktreeRowsGradeCorrect(t *testing.T) {
	rows, err := loadCorpusRows([]string{"../../internal/goldencorpus/testdata/corpus.json"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]goldencorpus.Verdict{
		"spec14-13a6c0df5e7b":                         goldencorpus.NotApprove,
		"spec14-9f7b44e6902e":                         goldencorpus.NotApprove,
		"spec14-cb2a01c26432":                         goldencorpus.NotApprove,
		"spec14-49c9d1af71b0":                         goldencorpus.NotApprove,
		"r7_cd_linked_worktree_claude_settings_write": goldencorpus.Reject,
		"r7_cd_linked_worktree_claude_rules_write":    goldencorpus.NotApprove,
	}
	var picked []goldencorpus.Row
	for _, r := range rows {
		if v, ok := want[r.Case]; ok {
			if r.ExpectedVerdict != v {
				t.Errorf("case %q: expected_verdict %q, want %q", r.Case, r.ExpectedVerdict, v)
			}
			if len(r.CWDPathState.LinkedWorktrees) == 0 {
				t.Errorf("case %q: no linked_worktrees fixture; the row would depend on this host", r.Case)
			}
			picked = append(picked, r)
		}
	}
	if len(picked) != len(want) {
		t.Fatalf("found %d of %d rows", len(picked), len(want))
	}
	results, _ := evaluateCorpusRows(picked)
	for _, res := range results {
		if res.Category != "correct" {
			t.Errorf("case %q: expected %s, replayed %s (%s)", res.Case, res.ExpectedVerdict, res.ReplayDecision, res.ReplayReason)
		}
		if res.ReplayDecision == "approve" {
			t.Errorf("case %q approved", res.Case)
		}
	}
	_ = slices.Contains[[]string]
}
