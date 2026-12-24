package legacyextract

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/effectpolicy"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"
)

func justRow(name, fn, command string, v goldencorpus.Verdict) goldencorpus.Row {
	r := bashRow(name, command, v)
	r.CWDPathState.CWD = "/repo"
	r.Notes = "Auto-extracted from internal/rules/buildtools/buildtools_test.go:" + fn + " (legacy RuleChain-era table test)."
	return r
}

// TestApplyJustVerbFixture runs the real engine over fixtured rows: a declared
// verb approves, and the negative controls (a verb the justfile defines but
// nobody declared, a row from a test that ran with no declaration) stay
// non-approve.
func TestApplyJustVerbFixture(t *testing.T) {
	rows := []goldencorpus.Row{
		justRow("declared", "TestBuildtools_JustVerbScoped_ApprovedRecipes", "just check", goldencorpus.Approve),
		justRow("declared_cd", "TestBuildtools_NonSensitiveVerb_NoDirsStillUniversal", "cd /repo/infrastructure/machines/monorepod && just check", goldencorpus.Approve),
		justRow("flag_path", "TestBuildtools_JustVerbScoped_ValueFlagResolvesVerb", "just -f /repo/justfile lint-rules", goldencorpus.Approve),
		justRow("deploy", "TestBuildtools_JustVerbScoped_MutatingRecipesAbstain", "just deploy kinfra", goldencorpus.NotApprove),
		justRow("terraform", "TestBuildtools_JustVerbScoped_MutatingRecipesAbstain", "just terraform apply", goldencorpus.NotApprove),
		justRow("other_config", "TestBuildtools_EmptyConfig_JustAbstains", "just check", goldencorpus.NotApprove),
		justRow("unmodeled_flag", "TestBuildtools_JustVerbScoped_AllowedFlagsStillApprove", "just --timestamp check", goldencorpus.Approve),
	}
	rows[6].Case = "legacy_internal_rules_buildtools_buildtools_test_TestBuildtools_JustVerbScoped_AllowedFlagsStillApprove_row11"
	ApplyJustVerbFixture(rows)

	if len(rows[5].RulesConfig.BuildToolVerbs) != 0 || len(rows[5].CWDPathState.GitFiles) != 0 {
		t.Errorf("a row from a test with no declaration must stay unfixtured: %+v", rows[5])
	}
	if rows[6].ExpectedVerdict != goldencorpus.NotApprove {
		t.Errorf("the --timestamp row must be re-graded to not-approve, got %s", rows[6].ExpectedVerdict)
	}
	reg, policies, graph := cmddesc.DefaultRegistry(), effectpolicy.DefaultPolicies(), effectpolicy.DefaultGraphPolicies()
	for _, row := range rows {
		if got := compareRow(row, reg, policies, graph); got.kind != rowAgreed {
			t.Errorf("%s (%s): engine disagrees with the fixtured row's verdict %s: %+v", row.Case, row.ToolInput.ToolInput["command"], row.ExpectedVerdict, got.disagreement)
		}
	}
}
