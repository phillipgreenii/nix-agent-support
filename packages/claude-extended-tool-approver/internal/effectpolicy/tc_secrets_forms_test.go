package effectpolicy

import (
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// tcSecretsForms grades the homelab bin/tc-secrets CLI: help text and auth
// status approve; reading secret values and every write, sync or credential
// cache form stays unapproved.
var tcSecretsForms = []struct {
	command string
	want    evalcontract.Decision
}{
	{"tc-secrets --help", evalcontract.Approve},
	{"bin/tc-secrets --help", evalcontract.Approve},
	{"tc-secrets get --help", evalcontract.Approve},
	{"tc-secrets put --help", evalcontract.Approve},
	{"tc-secrets auth status", evalcontract.Approve},
	{"tc-secrets auth --help", evalcontract.Approve},
	// The root persistent flags --role and --non-interactive only pick the
	// credential cache and forbid the prompt; auth status stays read-only.
	{"tc-secrets --role tcdeploy --non-interactive auth status", evalcontract.Approve},
	{"tc-secrets auth status --role tcdeploy --non-interactive", evalcontract.Approve},
	{"bin/tc-secrets --non-interactive --role tcmetadata auth status", evalcontract.Approve},
	{"TC_SECRETS_NONINTERACTIVE=1 tc-secrets auth status", evalcontract.Approve},
	// Decision: the flags do not unlock value reads, writes or the cache.
	{"tc-secrets --role tcdeploy --non-interactive get s3 --field access_key", evalcontract.Abstain},
	{"tc-secrets --non-interactive get secret/app/x", evalcontract.Abstain},
	{"TC_SECRETS_NONINTERACTIVE=1 tc-secrets get secret/app/x --field k", evalcontract.Abstain},
	{"tc-secrets --role tcdeploy --non-interactive auth get-token", evalcontract.Abstain},
	{"tc-secrets --role tcdeploy --non-interactive", evalcontract.Abstain},
	// Decision: an absolute argv0 is an untrusted executable identity (ADR
	// 0129 Decision 3, operator ruled 2026-11-17); the earlier approve came
	// from a stale binary and is not a regression to fix.
	{"/home/tcadmin/workspace/homelab/bin/tc-secrets --help", evalcontract.Abstain},
	// Secret values, writes, sync and credential cache forms.
	{"tc-secrets get secret/data/app/x", evalcontract.Abstain},
	{"tc-secrets get secret/app/x --field password --format raw", evalcontract.Abstain},
	{"bin/tc-secrets get secret/app/x --field password --format raw", evalcontract.Abstain},
	{"tc-secrets put secret/app/x --field k=v", evalcontract.Abstain},
	{"tc-secrets put secret/app/x --field:hidden k=v --mode both", evalcontract.Abstain},
	{"tc-secrets sync --help", evalcontract.Abstain},
	{"tc-secrets bootstrap --help", evalcontract.Abstain},
	{"tc-secrets get secret/app/x --help", evalcontract.Abstain},
	{"tc-secrets sync", evalcontract.Abstain},
	{"tc-secrets sync --dry-run", evalcontract.Abstain},
	{"tc-secrets auth get-token", evalcontract.Abstain},
	{"tc-secrets auth login", evalcontract.Abstain},
	{"tc-secrets auth clear", evalcontract.Abstain},
	{"tc-secrets bootstrap cache-approle", evalcontract.Abstain},
	{"tc-secrets bootstrap verify", evalcontract.Abstain},
	{"tc-secrets", evalcontract.Abstain},
}

func TestTcSecretsForms(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	for _, f := range tcSecretsForms {
		cmd := strings.ReplaceAll(f.command, "<ROOT>", root)
		resp := Evaluate(evalcontract.Request{Command: cmd, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != f.want {
			t.Errorf("%s\n  decision = %s, want %s\n  reason: %s", f.command, resp.Decision, f.want, resp.Reason)
		}
	}
}
