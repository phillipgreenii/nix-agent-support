package legacyextract

import "github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"

// The legacy rows whose single legacy rule abstained ("this rule has no
// opinion"; the extractor maps NoOpinion to not-approve mechanically) while the
// effect engine approves the command. Each group below is re-graded to approve
// on a recorded source, or (the cat rows) has its fixture repaired so the
// not-approve it always meant is reproduced.

// transparentApproveSuperseded: the legacy rule was transparent and the chain went on to approve.
var transparentApproveSuperseded = map[string]bool{
	"legacy_bypass_non_commit_git":                                        true,
	"legacy_bypass_non_git_bash":                                          true,
	"legacy_bypass_non_git_bash_1":                                        true,
	"legacy_bypass_non_push_git_fetch":                                    true,
	"legacy_bypass_unresolved_cwd_non_push_git_untouched":                 true,
	"legacy_non_ssh_abstains":                                             true,
	"legacy_the_same_reader_quoting_typed_at_the_top_level_is_unaffected": true,
	"legacy_top_level_heredoc_body_naming_a_path":                         true,
	"legacy_internal_rules_pgconnector_pgconnector_test_TestPgConnector_OtherResourcesAndBinaries_Unclaimed_row4": true,
	"legacy_internal_rules_pgconnector_pgconnector_test_TestPgConnector_OtherResourcesAndBinaries_Unclaimed_row6": true,
	"legacy_internal_rules_pgconnector_pgconnector_test_TestPgConnector_OtherResourcesAndBinaries_Unclaimed_row7": true,
}

// trackerTextApproveSuperseded: bd comment and bd update --notes whose free text only mentions git operations.
var trackerTextApproveSuperseded = map[string]bool{
	"legacy_internal_rules_git_git_test_TestGit_PushForce_TextIsNotAnOperation_row2":           true,
	"legacy_internal_rules_git_git_test_TestGit_PushForce_TextIsNotAnOperation_row3":           true,
	"legacy_internal_rules_git_git_test_TestGit_PushURL_TextIsNotADestination_row2":            true,
	"legacy_internal_rules_git_git_test_TestGit_PushURL_TextIsNotADestination_row3":            true,
	"legacy_internal_rules_git_git_test_TestGit_RemoteMutation_TextIsNotAnOperation_row0":      true,
	"legacy_internal_rules_git_git_test_TestGit_RemoteMutation_TextIsNotAnOperation_row1":      true,
	"legacy_internal_rules_git_symbolicref_test_TestGit_SymbolicRef_TextIsNotAnOperation_row1": true,
}

// branchForceDeleteApproveSuperseded: git branch -D spellings.
var branchForceDeleteApproveSuperseded = map[string]bool{
	"legacy_internal_rules_git_flagmatch_test_TestGit_BranchForceDelete_EverySpelling_row0":   true,
	"legacy_internal_rules_git_flagmatch_test_TestGit_BranchForceDelete_EverySpelling_row11":  true,
	"legacy_internal_rules_git_flagmatch_test_TestGit_BranchForceDelete_EverySpelling_row3":   true,
	"legacy_internal_rules_git_flagmatch_test_TestGit_BranchForceDelete_PinnedProbeRows_row0": true,
	"legacy_internal_rules_git_flagmatch_test_TestGit_Pg2fkmg4_PinnedProbeRows_row0":          true,
	"legacy_internal_rules_git_flagmatch_test_TestGit_Pg2fkmg4_PinnedProbeRows_row13":         true,
}

// noColorApproveSuperseded: an inert, well-known environment variable.
var noColorApproveSuperseded = map[string]bool{
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_SafeStaticVars_Abstain_row1": true,
}

// loneAssignmentApproveSuperseded: lone shell assignments set shell variables and run nothing.
var loneAssignmentApproveSuperseded = map[string]bool{
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_LoneAssignment_RuleVisible_Pg2mtnmb_row6": true,
	"legacy_internal_rules_envvars_envvars_test_TestEnvVars_LoneAssignment_RuleVisible_Pg2mtnmb_row7": true,
	"legacy_standalone_benign_assignment_stays_transparent":                                           true,
	"legacy_standalone_benign_assignments_stay_transparent":                                           true,
}

// relativeCatCases: the old whole-chain test ran from /etc with a separate project root.
var relativeCatCases = map[string]bool{
	"legacy_cat_relative_at_non_readable_origin_abstains":   true,
	"legacy_cat_relative_at_non_readable_origin_abstains_1": true,
}

const transparentApproveNote = "Legacy verdict not-approve is superseded: the single legacy rule returned NoOpinion (transparent: \"this rule has no opinion\"), which the extractor maps mechanically to not-approve, and the command is read-only or a plain tracker/git read; ADR 0075 P1 (approve iff every effect of every node is positively permitted) and docket rule R5 (operator ruling, 2026-09-25): \"APPROVE when sure it is safe\". The row grades approve."

const trackerTextApproveNote = "Legacy verdict not-approve is superseded: the old test (TextIsNotAnOperation / TextIsNotADestination) only asserts the git rule has no opinion on free text that mentions git push, remote or symbolic-ref; the command is a bd comment or bd update --notes, and tracker writes are approved per the operator ruling recorded with the bd comment spec; ADR 0075 P1. The row grades approve."

const branchForceDeleteApproveNote = "Legacy verdict not-approve is superseded: operator ruling (Phillip, 2026-10-05, recorded in internal/cmddesc/registry.go): \"git -C <repo> branch -D <branch>: APPROVE for ANY branch (operator chose 'any branch', not drain/*-only)\", which supersedes the earlier abstain the legacy test pinned. The row grades approve."

const noColorApproveNote = "Legacy verdict not-approve is superseded: NO_COLOR is an inert, well-known environment variable (no-color.org) on the known-inert env allowlist; the old rule had no opinion, and ADR 0075 P1 approves ls. The row grades approve."

const loneAssignmentApproveNote = "Legacy verdict not-approve is superseded: a lone shell assignment sets a shell variable, not a program's environment, and nothing runs (ADR 0075 P1); the operator accepted same-command literal assignments as known variables (rulings of 2026-11-26). Names that reach a program's environment (a prefix of a command) keep abstaining under P3. The row grades approve."

const relativeCatFixtureNote = "Fixture repaired from the old test (internal/engine/engine_integration_test.go:TestIntegration_CdCompoundTail, relative-non-redirect-tail-re-roots): the whole-chain test ran from cwd /etc (a non-readable zone) with a separate project root and asserted NoOpinion (\"Origin cwd is /etc (a non-readable zone), so cat ./x Abstains\"). The extracted row had lost that state, so cwd is /etc with a project root elsewhere; cat /etc/x is a zone-unknown read and the engine abstains. The row grades not-approve."

// relativeCatProjectRoot is the separate project root the old whole-chain test used.
const relativeCatProjectRoot = "/Users/testuser/workspace/my-project"

// worktreeRemoveOutsideProjectSuperseded: a relative worktree path that leaves
// the project is judged as the write it is, in an unknown zone.
var worktreeRemoveOutsideProjectSuperseded = map[string]bool{
	"legacy_internal_rules_git_git_test_TestGit_Worktree_Approve_row1": true,
}

const worktreeRemoveOutsideProjectNote = "Legacy verdict approve is superseded: git worktree remove <path> resolves <path> against the -C directory and is judged as a write there, so a read-only target (/nix) is never approved; a relative path that leaves the project (../feature) names a directory in an unknown zone, and docket rule R5 (operator ruling, 2026-09-25): \"ABSTAIN when unsure but not known unsafe\"; the 2026-10-05 approval is for an absolute worktree path (\"git worktree remove <abs path>: APPROVE, no --force\"). The row grades not-approve."

// applyAbstainEngineApproves re-grades the groups above and repairs the two
// relative-cat fixtures.
func applyAbstainEngineApproves(rows []goldencorpus.Row) {
	for i := range rows {
		r := &rows[i]
		var note string
		switch c := r.Case; {
		case transparentApproveSuperseded[c]:
			note = transparentApproveNote
		case trackerTextApproveSuperseded[c]:
			note = trackerTextApproveNote
		case branchForceDeleteApproveSuperseded[c]:
			note = branchForceDeleteApproveNote
		case noColorApproveSuperseded[c]:
			note = noColorApproveNote
		case loneAssignmentApproveSuperseded[c]:
			note = loneAssignmentApproveNote
		case worktreeRemoveOutsideProjectSuperseded[c]:
			r.ExpectedVerdict = goldencorpus.NotApprove
			r.Notes += " " + worktreeRemoveOutsideProjectNote
			continue
		case relativeCatCases[c]:
			r.CWDPathState.CWD = "/etc"
			r.CWDPathState.ProjectRoot = relativeCatProjectRoot
			r.Notes += " " + relativeCatFixtureNote
			continue
		default:
			continue
		}
		r.ExpectedVerdict = goldencorpus.Approve
		r.Notes += " " + note
	}
}
