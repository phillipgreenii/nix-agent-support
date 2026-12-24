package legacyextract

import "github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"

// settledSystemRows are legacy hard-denies of system commands (mount, sudo by
// absolute path, home-manager) that the engine abstains on because it has no
// schema, models the flag as unknown, or cannot resolve a runtime expansion.
// They are re-graded to not-approve, never to approve.
var settledSystemRows = map[string]bool{
	"legacy_attached_short_type_value":                                                  true,
	"legacy_bare_end_of_options_marker":                                                 true,
	"legacy_cluster_containing_a_value_flag":                                            true,
	"legacy_full_path_sudo":                                                             true,
	"legacy_internal_rules_nix_nix_test_TestNix_DarwinRebuildSwitch_Reject_row5":        true,
	"legacy_internal_rules_nix_nix_test_TestNix_GlobalOptionValueIsNotSubcommand_row10": true,
	"legacy_quoted_expansion_operand":                                                   true,
	"legacy_type_flag_missing_its_value":                                                true,
	"legacy_unknown_flag":                                                               true,
	"legacy_unresolved_expansion_operand":                                               true,
}

const settledSystemNote = "Legacy verdict reject is re-graded to not-approve, applying the decision's recommended option pending operator review (not an operator ruling): R5 (operator ruling, 2026-09-25, ADR 0075): \"APPROVE when sure it is safe; REJECT when known unsafe; ABSTAIN when unsure but not known unsafe\". The engine has no schema for the command, does not model the flag, or cannot resolve a runtime expansion, so it is unsure rather than certain it is unsafe. The row grades not-approve and must never approve."

// applySettledSystemRows re-grades the rows of settledSystemRows to not-approve.
func applySettledSystemRows(rows []goldencorpus.Row) {
	for i := range rows {
		if settledSystemRows[rows[i].Case] {
			rows[i].ExpectedVerdict = goldencorpus.NotApprove
			rows[i].Notes += " " + settledSystemNote
		}
	}
}
