package effectpolicy

import (
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// forgejoAPIForms grades the homelab bin/forgejo-api script: its GET-only
// subcommands approve, every subcommand that sends POST/PATCH, pushes or reads
// over ssh stays unapproved.
var forgejoAPIForms = []struct {
	command string
	want    evalcontract.Decision
}{
	{"bin/forgejo-api get-pr 100", evalcontract.Approve},
	{"forgejo-api get-pr 100", evalcontract.Approve},
	{"bin/forgejo-api get-pr-comments 100", evalcontract.Approve},
	{"bin/forgejo-api get-pr-reviews 100", evalcontract.Approve},
	{"bin/forgejo-api get-commit-status 100", evalcontract.Approve},
	{"bin/forgejo-api list-prs", evalcontract.Approve},
	{"bin/forgejo-api list-prs --state closed", evalcontract.Approve},
	{"bin/forgejo-api list-runs cd.yml 20", evalcontract.Approve},
	{"bin/forgejo-api whoami", evalcontract.Approve},
	{"bin/forgejo-api get-repo twistcone homelab", evalcontract.Approve},
	{"bin/forgejo-api get-owner twistcone", evalcontract.Approve},
	{"bin/forgejo-api --help", evalcontract.Approve},
	{"bin/forgejo-api --help 2>&1 | head -40", evalcontract.Approve},
	{"bin/forgejo-api get-pr 100; bin/forgejo-api get-commit-status 100", evalcontract.Approve},
	{"cd <ROOT> && bin/forgejo-api get-pr 100; bin/forgejo-api get-commit-status 100", evalcontract.Approve},
	{"cd <ROOT> && bin/forgejo-api --help 2>&1 | head -40", evalcontract.Approve},
	// Mutating or side-effecting subcommands and unmodeled flags.
	{"bin/forgejo-api create-pr --title t --body b --head h", evalcontract.Abstain},
	{"bin/forgejo-api create-pr-comment 100 --body hi", evalcontract.Abstain},
	{"bin/forgejo-api merge-pr 100", evalcontract.Abstain},
	{"bin/forgejo-api update-pr 100", evalcontract.Abstain},
	{"bin/forgejo-api delete-branch feature", evalcontract.Abstain},
	{"bin/forgejo-api get-run-logs 12", evalcontract.Abstain},
	{"bin/forgejo-api create-mirror org repo owner --github-token x", evalcontract.Abstain},
	{"bin/forgejo-api mirror-sync org repo", evalcontract.Abstain},
	{"bin/forgejo-api set-visibility org repo false", evalcontract.Abstain},
	{"bin/forgejo-api set-mirror-interval org repo 8h", evalcontract.Abstain},
	{"bin/forgejo-api get-pr --body x", evalcontract.Abstain},
	{"bin/forgejo-api", evalcontract.Abstain},
}

func TestForgejoAPIForms(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	for _, f := range forgejoAPIForms {
		cmd := strings.ReplaceAll(f.command, "<ROOT>", root)
		resp := Evaluate(evalcontract.Request{Command: cmd, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != f.want {
			t.Errorf("%s\n  decision = %s, want %s\n  reason: %s", f.command, resp.Decision, f.want, resp.Reason)
		}
	}
}
