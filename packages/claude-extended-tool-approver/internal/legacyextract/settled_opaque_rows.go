package legacyextract

import "github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"

// settledOpaqueRows are legacy approvals of commands whose effect the engine
// cannot see from the command line, so approving them would loosen policy:
// `yq -s` / `--split-exp` write result files whose names come from an
// expression evaluated at run time, and `sh <script>` runs a script whose
// content (and so its effects) is opaque. They are re-graded to not-approve.
var settledOpaqueRows = map[string]string{
	"legacy_yq_s_write_project_file": settledYqSplitNote,
	"legacy_internal_engine_engine_integration_test_TestIntegration_YqWriteFlagsNeverApproveThroughSubstitution_row1": settledYqSplitNote,
	"legacy_internal_rules_buildtools_buildtools_test_TestBuildtools_ApprovedScriptDirs_Approve_row7":                 settledShellFileNote,
	"legacy_internal_rules_buildtools_buildtools_test_TestBuildtools_SilverBullet_NamedScripts_Approve_row8":          settledShellFileNote,
}

const settledYqSplitNote = "Legacy verdict approve is re-graded to not-approve: `yq --help` documents -s/--split-exp as \"print each result (or doc) into a file named (exp)\" and \"The necessary directories will be created\", so the command writes files (and creates directories) at paths that are the result of an expression evaluated at run time. The engine cannot name those paths, so it must not approve and abstains; the row grades not-approve and must never approve. Guarded by the yq split forms in internal/effectpolicy/help_only_forms_test.go."

const settledShellFileNote = "Legacy verdict approve is re-graded to not-approve: the legacy rule approved `sh <script>` because the script lives in an operator-declared directory the row does not carry. The engine cannot read the script's content, and no local help makes running an arbitrary script safe, so the engine must not approve it without a declared trusted-checkout rule; the row grades not-approve and must never approve."

// applySettledOpaqueRows re-grades the rows of settledOpaqueRows to not-approve.
func applySettledOpaqueRows(rows []goldencorpus.Row) {
	for i := range rows {
		if note, ok := settledOpaqueRows[rows[i].Case]; ok {
			rows[i].ExpectedVerdict = goldencorpus.NotApprove
			rows[i].Notes += " " + note
		}
	}
}
