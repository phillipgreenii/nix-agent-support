package legacyextract

import (
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"
)

// sshConfiguredSource is the notes marker of a row extracted from the legacy
// ssh rule's configured table test.
const sshConfiguredSource = "internal/rules/ssh/ssh_test.go:TestSSH_Configured"

// legacySSHAllowedUsers and legacySSHPasswordFlagPatterns are the
// configrules.SshConfig values TestSSH_Configured runs with (ssh_test.go lines
// 40-48: AllowedUsers, PasswordFlagPatterns). The extracted rows otherwise
// carry an empty rules_config, with which the legacy rule itself abstains
// (TestSSH_EmptyConfigAbstains), so the policy rows lost the config their
// expected verdict depended on.
var (
	legacySSHAllowedUsers         = []string{"deploy"}
	legacySSHPasswordFlagPatterns = []string{"passwordauthentication=yes", "preferredauthentications=password", "pubkeyauthentication=no"}
)

const (
	sshPolicyFixtureNote = "rules_config.ssh_allowed_users and ssh_password_flag_patterns restore the configuration the legacy test ran with (internal/rules/ssh/ssh_test.go TestSSH_Configured: AllowedUsers [deploy], PasswordFlagPatterns passwordauthentication=yes, preferredauthentications=password, pubkeyauthentication=no); the extractor had dropped it, and the legacy rule abstains without it."

	sshEmptyConfigControlCase = "legacy_disallowed_user_empty_config_control"
	sshEmptyConfigControlSrc  = "legacy_disallowed_user_rejected"
)

// ApplySSHPolicyFixture gives every row extracted from TestSSH_Configured the
// ssh user and password-option policy that test ran with, and appends a
// synthetic control: the disallowed-user row with the EMPTY config, which the
// legacy rule (and the engine) have no opinion on, so it grades not-approve.
// It MUST run before ApplyVettedHostFixture so the vetted-host pass sees the
// policy findings.
func ApplySSHPolicyFixture(rows []goldencorpus.Row) []goldencorpus.Row {
	var control *goldencorpus.Row
	for i := range rows {
		if !strings.Contains(rows[i].Notes, sshConfiguredSource) {
			continue
		}
		if rows[i].Case == sshEmptyConfigControlSrc {
			c := rows[i]
			c.Case = sshEmptyConfigControlCase
			c.ExpectedVerdict = goldencorpus.NotApprove
			c.Notes = "Synthetic control (no legacy row) beside " + sshEmptyConfigControlSrc + ": the same command with NO ssh policy configured. The legacy rule abstains on an empty config (TestSSH_EmptyConfigAbstains), and so does the engine's ssh policy, so the row grades not-approve and the policy is shown to apply only when configured."
			control = &c
		}
		rows[i].RulesConfig.SSHAllowedUsers = legacySSHAllowedUsers
		rows[i].RulesConfig.SSHPasswordFlagPatterns = legacySSHPasswordFlagPatterns
		rows[i].Notes += " " + sshPolicyFixtureNote
	}
	if control != nil {
		rows = append(rows, *control)
	}
	return rows
}
