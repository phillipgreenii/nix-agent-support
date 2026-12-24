package effectpolicy

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// workflowForms inventories the gh read verbs, pn workspace build --wait and
// the pg-wi-flow write verbs whose verdict the specs in
// internal/cmddesc/registry_workflow.go decide. Each non-Approve row records
// why it is a deliberate exception.
var workflowForms = []pluginForm{
	{"gh", "gh issue view 12 -R o/r --json state,title", evalcontract.Approve, ""},
	{"gh", "gh issue list -R o/r --state open --limit 5", evalcontract.Approve, ""},
	{"gh", "gh release list --repo o/r --limit 5", evalcontract.Approve, ""},
	{"gh", "gh search code 'foo' --repo o/r", evalcontract.Approve, ""},
	{"gh", "gh api repos/o/r/tags --jq '.[0:8][].name'", evalcontract.Approve, ""},
	{"gh", "gh api repos/o/r/contents/x.py?ref=v1 --jq .content", evalcontract.Approve, ""},
	{"gh", "gh api -X POST repos/o/r/issues", evalcontract.Abstain, "a non-GET method is not modeled"},
	{"gh", "gh api repos/o/r/issues -f title=x", evalcontract.Abstain, "a body field turns the request into a POST"},
	{"gh", "gh api graphql -f query='{viewer{login}}'", evalcontract.Approve, ""},
	{"gh", "gh api graphql -f query='mutation { x }'", evalcontract.Abstain, "a GraphQL mutation is a write"},
	{"gh", "gh api repos/o/r --input body.json", evalcontract.Abstain, "a request body file is not modeled"},
	{"gh", "gh issue view 12 --web", evalcontract.Abstain, "the browser flag is not modeled"},
	{"gh", "gh issue create -t x", evalcontract.Abstain, "creates an issue: not modeled"},
	{"pn", "pn workspace build --wait=5m", evalcontract.Approve, ""},
	{"pg-wi-flow", "pg-wi-flow record-verdict tc-1 --concern intent --json /tmp/v.json", evalcontract.Approve, ""},
	{"pg-wi-flow", "pg-wi-flow annotate tc-1 --kind pointer --component loki", evalcontract.Approve, ""},
	{"pg-wi-flow", "pg-wi-flow advance tc-1 --to verify", evalcontract.Approve, ""},
	{"pg-wi-flow", "pg-wi-flow create-child tc-1 --title t --blocked-by tc-2 --blocked-by tc-3", evalcontract.Approve, ""},
	{"pg-wi-flow", "pg-wi-flow close tc-1 --reason done", evalcontract.Approve, ""},
	{"pg-wi-flow", "pg-wi-flow --version", evalcontract.Approve, ""},
	{"pg-wi-flow", "pg-wi-flow merge tc-1 --into tc-2", evalcontract.Abstain, "merge closes other items: not modeled"},
	{"pg-wi-flow", "pg-wi-flow close tc-1 --bogus", evalcontract.Abstain, "an unknown flag is insufficient"},
}

// TestWorkflowForms runs every inventoried form through the full effect engine.
func TestWorkflowForms(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	for _, f := range workflowForms {
		resp := Evaluate(evalcontract.Request{Command: f.command, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != f.want {
			t.Errorf("%s\n  decision = %s, want %s (%s)\n  reason: %s", f.command, resp.Decision, f.want, f.note, resp.Reason)
		}
		if f.want != evalcontract.Approve && f.note == "" {
			t.Errorf("%s: a non-Approve inventory row must record why it is a deliberate exception", f.command)
		}
	}
}
