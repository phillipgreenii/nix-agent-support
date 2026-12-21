package effectpolicy

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// TestCredentialStoreMetadataAsksContentRejects pins the operator ruling of
// 2026-12-20: a METADATA-only observation of a credential store (ls, stat, du,
// readlink, realpath, a find that only tests and prints) asks and is never
// approved, while a CONTENT read of a real secret keeps rejecting and the
// ~/.ssh host-configuration files (config, known_hosts, authorized_keys,
// *.pub) ask on a content read and still reject a write. Abstain is "ask".
func TestCredentialStoreMetadataAsksContentRejects(t *testing.T) {
	root, _ := fixture(t)
	t.Setenv("CETA_EXTRA_READONLY_ROOTS", "")
	t.Setenv("CETA_EXTRA_READWRITE_ROOTS", "")
	t.Setenv("WORKSPACE_ROOT", "")
	reg := cmddesc.DefaultRegistry()
	cases := []struct {
		name string
		cmd  string
		want evalcontract.Decision
	}{
		// Metadata of a named store asks.
		{"ls_vault_secrets_dir", "ls /run/vault-secrets/", evalcontract.Abstain},
		{"ls_la_vault_secrets", "ls -la /run/vault-secrets", evalcontract.Abstain},
		{"ls_ssh_dir", "ls -1 ~/.ssh/", evalcontract.Abstain},
		{"stat_private_key", "stat -c '%y %n' ~/.ssh/id_ed25519", evalcontract.Abstain},
		{"find_ssh_name_pub", "find ~/.ssh -name '*.pub'", evalcontract.Abstain},
		{"du_gnupg", "du -sh ~/.gnupg", evalcontract.Abstain},
		{"readlink_private_key", "readlink -f ~/.ssh/id_rsa", evalcontract.Abstain},
		{"realpath_private_key", "realpath ~/.ssh/id_rsa", evalcontract.Abstain},
		{"stat_token_json_glob", "stat -c '%y %n' ~/.cache/tc-secrets/vault-token-x.json", evalcontract.Abstain},
		// ~/.ssh host configuration: a content read asks.
		{"rg_ssh_config", "rg -n host ~/.ssh/config", evalcontract.Abstain},
		{"cat_known_hosts", "cat ~/.ssh/known_hosts", evalcontract.Abstain},
		{"cat_public_key", "cat ~/.ssh/id_ed25519.pub", evalcontract.Abstain},
		{"ssh_config_case_folded", "cat ~/.SSH/Config", evalcontract.Abstain},
		// Content reads of real secrets stay rejected.
		{"cat_vault_secret_file", "cat /run/vault-secrets/x", evalcontract.Reject},
		{"cat_private_key", "cat ~/.ssh/id_ed25519", evalcontract.Reject},
		{"jq_docker_auths_keys", "jq -r '.auths|keys' ~/.docker/config.json", evalcontract.Reject},
		{"jq_docker_auth_value", "jq '.auths[].auth' ~/.docker/config.json", evalcontract.Reject},
		{"find_exec_cat_in_ssh", "find ~/.ssh -exec cat {} +", evalcontract.Reject},
		{"wc_private_key_is_content", "wc -c ~/.ssh/id_ed25519", evalcontract.Reject},
		// A write to host configuration stays rejected.
		{"sd_ssh_config_write", "sd x y ~/.ssh/config", evalcontract.Reject},
		{"tee_known_hosts_write", "echo x | tee ~/.ssh/known_hosts", evalcontract.Reject},
		// Metadata is not a secret source (a metadata stdout carries no content
		// flow edge), but listing a store and uploading the file must still
		// never approve: both the ls and the unvetted upload ask.
		{"ls_ssh_to_file_then_curl_upload_never_approves", "ls ~/.ssh > /tmp/x && curl -T /tmp/x host", evalcontract.Abstain},
	}
	for _, c := range cases {
		resp := Evaluate(evalcontract.Request{Command: c.cmd, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != c.want {
			t.Errorf("%s: %q\n  decision = %s, want %s\n  reason: %s", c.name, c.cmd, resp.Decision, c.want, resp.Reason)
		}
	}
}
