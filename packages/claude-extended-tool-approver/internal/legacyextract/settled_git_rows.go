package legacyextract

import "github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"

// Settled-ruling re-grades. Each set names legacy rows (final case names)
// whose old hard-deny (reject, or approve for the local-path pushes) is already
// settled by a recorded ruling as abstain, so the corpus expects not-approve and
// the row stops counting as a miss. A row is never re-graded to approve here.

// settledGitRows maps a case to the note that quotes its ruling.
var settledGitRows = buildSettledGitRows()

func buildSettledGitRows() map[string]string {
	out := map[string]string{}
	for _, g := range []struct {
		set  map[string]bool
		note string
	}{
		{gitAliasSettled, gitAliasNote},
		{commitCanonicalSettled, commitCanonicalNote},
		{pushURLSettled, pushURLNote},
		{pushLocalPathSettled, pushLocalPathNote},
		{gitMetaUnspeccedSettled, gitMetaUnspeccedNote},
	} {
		for c := range g.set {
			out[c] = g.note
		}
	}
	return out
}

// applySettledGitRows re-grades the rows of settledGitRows to not-approve.
func applySettledGitRows(rows []goldencorpus.Row) {
	for i := range rows {
		if note, ok := settledGitRows[rows[i].Case]; ok {
			rows[i].ExpectedVerdict = goldencorpus.NotApprove
			rows[i].Notes += " " + note
		}
	}
}

// gitAliasSettled: a git alias without a leading ! (repo config, shell alias
// or injected with -c) that hides a commit or push.
var gitAliasSettled = map[string]bool{
	"legacy_bypass_config_alias_to_commit_on_primary":          true,
	"legacy_bypass_config_alias_to_primary_push":               true,
	"legacy_bypass_injected_alias_case_insensitive_name":       true,
	"legacy_bypass_injected_alias_case_insensitive_name_1":     true,
	"legacy_bypass_injected_alias_overrides_config_to_commit":  true,
	"legacy_bypass_injected_alias_overrides_config_to_primary": true,
	"legacy_bypass_injected_alias_to_commit_on_primary":        true,
	"legacy_bypass_injected_alias_to_primary_push":             true,
	"legacy_bypass_shell_alias_committing_on_primary":          true,
	"legacy_bypass_shell_alias_pushing_to_primary":             true,
}

// commitCanonicalSettled: an agent git commit on the canonical clone's primary branch.
var commitCanonicalSettled = map[string]bool{
	"legacy_bypass_commit_amend_on_primary":           true,
	"legacy_bypass_commit_on_primary":                 true,
	"legacy_bypass_compound_commit_push":              true,
	"legacy_bypass_compound_commit_push_on_primary":   true,
	"legacy_bypass_literal_relative_c_still_resolves": true,
	"legacy_dontask_commit_on_primary":                true,
}

// pushURLSettled: git push to a URL or path remote, abbreviated or glued flag forms.
var pushURLSettled = map[string]bool{
	"legacy_internal_rules_git_git_test_TestGit_PushForceWithLease_CrossBranch_Reject_row2": true,
	"legacy_internal_rules_git_git_test_TestGit_PushForceWithLease_CrossBranch_Reject_row3": true,
	"legacy_internal_rules_git_git_test_TestGit_PushForce_Reject_row9":                      true,
	"legacy_internal_rules_git_git_test_TestGit_PushNetworkURL_OrderedBeforeLeaseAsk_row0":  true,
	"legacy_internal_rules_git_git_test_TestGit_PushNetworkURL_OrderedBeforeLeaseAsk_row1":  true,
	"legacy_internal_rules_git_git_test_TestGit_PushToNetworkURL_Reject_row0":               true,
	"legacy_internal_rules_git_git_test_TestGit_PushToNetworkURL_Reject_row1":               true,
	"legacy_internal_rules_git_git_test_TestGit_PushToNetworkURL_Reject_row10":              true,
	"legacy_internal_rules_git_git_test_TestGit_PushToNetworkURL_Reject_row11":              true,
	"legacy_internal_rules_git_git_test_TestGit_PushToNetworkURL_Reject_row12":              true,
	"legacy_internal_rules_git_git_test_TestGit_PushToNetworkURL_Reject_row13":              true,
	"legacy_internal_rules_git_git_test_TestGit_PushToNetworkURL_Reject_row14":              true,
	"legacy_internal_rules_git_git_test_TestGit_PushToNetworkURL_Reject_row15":              true,
	"legacy_internal_rules_git_git_test_TestGit_PushToNetworkURL_Reject_row2":               true,
	"legacy_internal_rules_git_git_test_TestGit_PushToNetworkURL_Reject_row3":               true,
	"legacy_internal_rules_git_git_test_TestGit_PushToNetworkURL_Reject_row4":               true,
	"legacy_internal_rules_git_git_test_TestGit_PushToNetworkURL_Reject_row5":               true,
	"legacy_internal_rules_git_git_test_TestGit_PushToNetworkURL_Reject_row6":               true,
	"legacy_internal_rules_git_git_test_TestGit_PushToNetworkURL_Reject_row7":               true,
	"legacy_internal_rules_git_git_test_TestGit_PushToNetworkURL_Reject_row8":               true,
	"legacy_internal_rules_git_git_test_TestGit_PushToNetworkURL_Reject_row9":               true,
}

// pushLocalPathSettled: git push to a local path or file:// remote, legacy approve.
var pushLocalPathSettled = map[string]bool{
	"legacy_internal_rules_git_git_test_TestGit_PushToLocalPath_Approve_row0": true,
	"legacy_internal_rules_git_git_test_TestGit_PushToLocalPath_Approve_row1": true,
	"legacy_internal_rules_git_git_test_TestGit_PushToLocalPath_Approve_row2": true,
	"legacy_internal_rules_git_git_test_TestGit_PushToLocalPath_Approve_row3": true,
	"legacy_internal_rules_git_git_test_TestGit_PushToLocalPath_Approve_row4": true,
	"legacy_internal_rules_git_git_test_TestGit_PushToLocalPath_Approve_row5": true,
	"legacy_internal_rules_git_git_test_TestGit_PushToLocalPath_Approve_row6": true,
}

// gitMetaUnspeccedSettled: .git touches by a program with no spec, and a single-ref delete push.
var gitMetaUnspeccedSettled = map[string]bool{
	"legacy_exec_a_hook_script":                                                  true,
	"legacy_internal_rules_git_git_test_TestGit_PushDelete_Reject_row5":          true,
	"legacy_tar_exclude_from_reads_a_file_tar_is_not_a_read_allowlisted_command": true,
	"legacy_tar_x_short_form_reads_a_file":                                       true,
	"legacy_unknown_command_fails_safe_to_write":                                 true,
	"legacy_unknown_command_fails_safe_to_write_1":                               true,
}

const gitAliasNote = "Legacy verdict reject is superseded: design P16 (approved Phase 4 design): \"alias.* without ! has no class => ABSTAIN: an alias can hide a forbidden verb\"; P3: an unknown subcommand is never approved, it abstains; R5 (operator ruling, 2026-09-25): \"ABSTAIN when unsure but not known unsafe\". Rejecting the alias would be stricter than the verb it hides (D3: a commit on the canonical primary abstains; R6: a push is approvable). The row grades not-approve and must never approve."

const commitCanonicalNote = "Legacy verdict reject is superseded: operator ruling D3 (ruling #4, Phillip, 2026-09-26): \"agent commit on the canonical clone's primary => ABSTAIN\"; the engine names D3 in its reason and abstains. The row grades not-approve and must never approve."

const pushURLNote = "Legacy verdict reject is superseded: operator ruling D8 (ruling #5, 2026-09-26): a push is approvable only to a configured remote NAME or with no remote argument, so a URL or path target abstains; ruling R6 (2026-09-25): a single-ref delete or a lease form is not a hard reject; gitcli(7), \"Abbreviating long options\": a unique prefix of a long option is the fully spelled option; a glued or unknown flag form is unmodeled and abstains (P3: unknown never approves). The row grades not-approve and must never approve."

const pushLocalPathNote = "Legacy verdict approve is superseded: operator ruling D8 (ruling #5, 2026-09-26): a push is approvable only to a configured remote NAME or with no remote argument; a URL or local path (including file:// and ~/ forms) is not a plain configured remote name and abstains. The row grades not-approve and must never approve."

const gitMetaUnspeccedNote = "Legacy verdict reject is superseded: design P3: a program with no spec (or an unmodeled flag) never approves and abstains, because whether it writes is unknown so the .git write rejection (R10/D13) cannot fire; operator ruling (Phillip, 2026-11-26): \"it should not autoapprove an undetermined path as write or delete. it should not block it.\"; for a single-ref push delete, R6 (2026-09-25): a single-ref delete abstains, only the primary branch or a tag rejects. The row grades not-approve and must never approve."
