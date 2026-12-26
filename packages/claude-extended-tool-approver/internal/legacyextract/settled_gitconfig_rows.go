package legacyextract

import "github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"

// Settled git config re-grades (P16). Each group names legacy rows (final case
// names) whose old approve is settled by a recorded ruling as abstain: the
// corpus expects not-approve and the row stops counting as a miss. A row is
// never re-graded to approve here.

// gitConfigEditorSettled: see gitConfigEditorNote.
var gitConfigEditorSettled = map[string]bool{
	"legacy_internal_rules_git_git_test_TestGit_ConfigEditFlagClassifiedAsWrite_row0": true,
	"legacy_internal_rules_git_git_test_TestGit_ConfigEditFlagClassifiedAsWrite_row1": true,
	"legacy_internal_rules_git_git_test_TestGit_ConfigEditFlagClassifiedAsWrite_row2": true,
	"legacy_internal_rules_git_git_test_TestGit_ConfigEditFlagClassifiedAsWrite_row3": true,
}

// gitConfigUnlistedSettled: see gitConfigUnlistedNote.
var gitConfigUnlistedSettled = map[string]bool{
	"legacy_internal_rules_git_askpass_test_TestGit_AskPass_ReadsAndNeighboursAreUntouched_row4":           true,
	"legacy_internal_rules_git_askpass_test_TestGit_AskPass_ReadsAndNeighboursAreUntouched_row5":           true,
	"legacy_internal_rules_git_askpass_test_TestGit_AskPass_ReadsAndNeighboursAreUntouched_row6":           true,
	"legacy_internal_rules_git_config_shared_write_test_TestConfigSharedWrite_OtherShapes_Unchanged_row10": true,
	"legacy_internal_rules_git_git_test_TestGit_ConfigOrdinaryWrite_Approve_row11":                         true,
	"legacy_internal_rules_git_git_test_TestGit_ConfigOrdinaryWrite_Approve_row2":                          true,
	"legacy_internal_rules_git_git_test_TestGit_ConfigOrdinaryWrite_Approve_row3":                          true,
	"legacy_internal_rules_git_git_test_TestGit_ConfigOrdinaryWrite_Approve_row4":                          true,
	"legacy_internal_rules_git_git_test_TestGit_ConfigOrdinaryWrite_Approve_row8":                          true,
	"legacy_internal_rules_git_git_test_TestGit_Modifying_Approve_row6":                                    true,
	"legacy_internal_rules_git_transportfamily_test_TestGit_TransportFamily_DoesNotOverreach_row3":         true,
	"legacy_internal_rules_git_transportfamily_test_TestGit_TransportFamily_DoesNotOverreach_row4":         true,
	"legacy_internal_rules_git_transportfamily_test_TestGit_TransportFamily_DoesNotOverreach_row5":         true,
	"legacy_internal_rules_git_transportfamily_test_TestGit_TransportFamily_DoesNotOverreach_row6":         true,
	"legacy_internal_rules_git_transportfamily_test_TestGit_TransportFamily_DoesNotOverreach_row8":         true,
}

// gitConfigScopeSettled: see gitConfigScopeNote.
var gitConfigScopeSettled = map[string]bool{
	"legacy_internal_rules_git_config_shared_write_test_TestConfigSharedWrite_OtherShapes_Unchanged_row5": true,
	"legacy_internal_rules_git_config_shared_write_test_TestConfigSharedWrite_OtherShapes_Unchanged_row6": true,
	"legacy_internal_rules_git_config_shared_write_test_TestConfigSharedWrite_OtherShapes_Unchanged_row7": true,
	"legacy_internal_rules_git_config_shared_write_test_TestConfigSharedWrite_OtherShapes_Unchanged_row8": true,
	"legacy_internal_rules_git_git_test_TestGit_ConfigOrdinaryWrite_Approve_row0":                         true,
}

// gitConfigUnsetSettled: see gitConfigUnsetNote.
var gitConfigUnsetSettled = map[string]bool{
	"legacy_internal_rules_git_config_shared_write_test_TestConfigSharedWrite_OtherShapes_Unchanged_row2": true,
	"legacy_internal_rules_git_config_shared_write_test_TestConfigSharedWrite_OtherShapes_Unchanged_row3": true,
	"legacy_internal_rules_git_config_shared_write_test_TestConfigSharedWrite_OtherShapes_Unchanged_row4": true,
	"legacy_internal_rules_git_git_test_TestGit_ConfigOrdinaryWrite_Approve_row9":                         true,
}

// gitConfigGlobalReadSettled: see gitConfigGlobalReadNote.
var gitConfigGlobalReadSettled = map[string]bool{
	"legacy_internal_rules_git_git_test_TestGit_ConfigRead_Approve_row5":  true,
	"legacy_internal_rules_git_git_test_TestGit_ConfigRead_Approve_row10": true,
	"legacy_internal_rules_git_git_test_TestGit_ConfigRead_Approve_row13": true,
}

const gitConfigEditorNote = "Legacy verdict approve is re-graded to not-approve: `git config -e`/`--edit` opens an editor on a config file (git config -h: \"-e, --edit open an editor\"), and the editor is a program git runs (core.editor, GIT_EDITOR, VISUAL), so it is not an inert write. The engine leaves -e/--edit unmodeled and abstains; the row grades not-approve (P16 item: \"-e/--edit stays unmodeled (opens an editor)\")."

const gitConfigUnlistedNote = "Legacy verdict approve is re-graded to not-approve: the key is not in the P16 inert-metadata table, so it abstains. Operator ruling R10 (Phillip, 2026-09-26): \"git config via the CLI is modeled by the git spec with per-key classification (some keys approve, others reject or abstain)\"; plan v16 P16: \"unlisted key => ABSTAIN\". push.default, branch.<n>.remote, branch.<n>.merge, remote.<n>.fetch, remote.<n>.prune and remote.<n>.tagOpt change what or where a plain push or fetch goes; uploadpack.allowFilter changes what a server serves; alias.<n> without ! can hide a forbidden verb; x.y, core.gitProxyish, core.askPassword, askpass.core and user.askPass are not keys the table knows, and a near-miss of a sink key name must not approve on the strength of its spelling."

const gitConfigScopeNote = "Legacy verdict approve is re-graded to not-approve: user.name and user.email are not inert metadata (a repo-local write replaces the commit identity of every worktree, incident 2026-10-07), and plan v16 P16 says \"--global/--system scope turns APPROVE into ABSTAIN\"; a --file write of the identity keys is judged as a path write and the key stays unlisted, so it abstains."

const gitConfigUnsetNote = "Legacy verdict approve is re-graded to not-approve: an --unset of user.name or user.email removes the commit identity from the shared config of every worktree, and the identity keys are not inert metadata, so the unset abstains (the old rule exempted it only from its own repo-local refusal, configLocalSharedWrite in internal/rules/git/git.go)."

const gitConfigGlobalReadNote = "Legacy verdict approve is re-graded to not-approve: a --global read consults ~/.gitconfig and ~/.config/git/config (git help config, FILES), which the engine models as a path read so the path policy decides; the home config file is in no declared readable zone, so the policy abstains. Operator decision (2026-08-10): \"reads MUST approve, writes MUST reject.\" covers .git/ reads, not the home directory."

// settledGitConfigRows maps a case to the note that quotes its ruling.
var settledGitConfigRows = func() map[string]string {
	out := map[string]string{}
	for _, g := range []struct {
		set  map[string]bool
		note string
	}{
		{gitConfigEditorSettled, gitConfigEditorNote},
		{gitConfigUnlistedSettled, gitConfigUnlistedNote},
		{gitConfigScopeSettled, gitConfigScopeNote},
		{gitConfigUnsetSettled, gitConfigUnsetNote},
		{gitConfigGlobalReadSettled, gitConfigGlobalReadNote},
	} {
		for c := range g.set {
			out[c] = g.note
		}
	}
	return out
}()

// applySettledGitConfigRows re-grades the rows of settledGitConfigRows to not-approve.
func applySettledGitConfigRows(rows []goldencorpus.Row) {
	for i := range rows {
		if note, ok := settledGitConfigRows[rows[i].Case]; ok {
			rows[i].ExpectedVerdict = goldencorpus.NotApprove
			rows[i].Notes += " " + note
		}
	}
}
