package legacyextract

import "github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"

// settledUnmodeledRows are legacy approve rows that the effect engine abstains
// on, and that recorded rules settle as abstain (no engine or spec change).
// Each is re-graded to not-approve with its own reason; none is re-graded to
// approve.
var settledUnmodeledRows = map[string]string{
	"legacy_internal_rules_rcpreflight_rcpreflight_test_TestRcPreflight_BareAcquire_Approve_row2":          "ADR 0075 P3: an unmodeled flag never approves. The tool's help does not document -x.",
	"legacy_internal_rules_safecmds_safecmds_test_TestSafecmds_Help_SubcommandForm_Approve_row4":           "`git help rebase` starts the viewer that git config names (help.format, man.viewer, man.<tool>.cmd, pager). Docket rule: implicitly read config files that can name a program abstain until a config-source policy exists.",
	"legacy_internal_rules_safecmds_safecmds_test_TestSafecmds_Help_SubcommandKnown_Approve_row1":          "Same as `git help rebase`: git runs the same help, which starts the viewer that git config names. Implicitly read config files that can name a program abstain until a config-source policy exists.",
	"legacy_internal_rules_buildtools_buildtools_test_TestBuildtools_EmptyConfig_BaseGenericApproves_row7": "`tilt up` deploys to the current kube context. Operator ruling (Phillip, 2026-09-07): \"kubectl should be configured to vary per context\"; an implicit context abstains.",
	"legacy_second_approved_command": "`uv sync` downloads and installs packages and can run their build code; same treatment as `npm install` and `npm ci`, which abstain. The old test approved it from a deployment's own configured list.",
	"legacy_approved_command":        "`tc build` is a deployment's own configured command (monorepo_test.go TestMonorepo_ConfiguredApprove); D5: approvedCommands gives a trusted identity and the effects are still judged, and no spec describes them.",
	"legacy_internal_rules_buildtools_buildtools_test_TestBuildtools_PgHooks_Approve_row13": "`pre-commit-fix` is a script with no spec and no help text on any host here; ADR 0075 P3.",
}

// applySettledUnmodeledRows re-grades the rows of settledUnmodeledRows to
// not-approve and records each row's reason.
func applySettledUnmodeledRows(rows []goldencorpus.Row) {
	for i := range rows {
		if reason, ok := settledUnmodeledRows[rows[i].Case]; ok {
			rows[i].ExpectedVerdict = goldencorpus.NotApprove
			rows[i].Notes += " Legacy verdict approve is re-graded to not-approve (abstain): " + reason + " The row grades not-approve and must never approve."
		}
	}
}
