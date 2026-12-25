package legacyextract

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/claudecodeadapter"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/effectpolicy"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

// unvettedHostReason captures the host of the first network target the effect
// engine abstained on with "host is not vetted", e.g.
//
//	net:outbound host {ssh} [arg 0]: network-access (host is not vetted)
//	net:inbound api.github.com GET [arg 1]: network-access (host is not vetted)
var unvettedHostReason = regexp.MustCompile(`net:(?:outbound|inbound) (\S+) (?:\{\w+\}|[A-Z]+) \[arg \d+\]: network-access \(host is not vetted\)`)

// maxVettedHostPasses bounds the per-row fixpoint (one new host per pass).
const maxVettedHostPasses = 8

// vettedHostFixtureNote is appended to a row's notes when the fixture is set.
const vettedHostFixtureNote = "rules_config.vetted_hosts names the host(s) this command targets: the legacy ssh rule allowed any host for an allowed user and the legacy curl rule's own test configuration allowlisted the target, so the old test ran with the host vetted; without the fixture the new engine abstains on 'host is not vetted' and the row would grade on the unconfigured host instead of on its policy content. No default host is embedded in the engine."

// ApplyVettedHostFixture gives every legacy row whose old verdict was a
// positive one (approve or reject) the vetted-host fixture its old test ran
// with. The host is read from the new engine's own "host is not vetted"
// abstain on the row's command (the row's own target), and the evaluation is
// repeated until no further unvetted host is reported, so a row targeting
// several hosts vets each one.
//
// A not-approve row is left untouched: its old verdict may itself have been
// the legacy rule declining an unlisted host, so vetting it could turn a
// correct not-approve into an approve. A reject row keeps no fixture when
// vetting would make the engine approve it: the host was then not its only
// blocker.
func ApplyVettedHostFixture(rows []goldencorpus.Row) {
	reg := cmddesc.DefaultRegistry()
	policies := effectpolicy.DefaultPolicies()
	graphPolicies := effectpolicy.DefaultGraphPolicies()
	for i := range rows {
		row := &rows[i]
		if row.ExpectedVerdict == goldencorpus.NotApprove || row.ToolInput.ToolName != "Bash" {
			continue
		}
		cmd, _ := row.ToolInput.ToolInput["command"].(string)
		if !strings.Contains(cmd, "ssh") && !strings.Contains(cmd, "curl") {
			continue
		}
		var hosts []string
		for pass := 0; pass < maxVettedHostPasses; pass++ {
			resp, ok := newEngineResponse(*row, hosts, reg, policies, graphPolicies)
			if !ok {
				break
			}
			m := unvettedHostReason.FindStringSubmatch(resp.Reason)
			if m == nil || contains(hosts, m[1]) {
				break
			}
			hosts = append(hosts, m[1])
		}
		if len(hosts) == 0 {
			continue
		}
		sort.Strings(hosts)
		if row.ExpectedVerdict != goldencorpus.Approve {
			if resp, ok := newEngineResponse(*row, hosts, reg, policies, graphPolicies); ok && resp.Decision == evalcontract.Approve {
				continue
			}
		}
		row.RulesConfig.VettedHosts = hosts
		row.Notes += " " + vettedHostFixtureNote
	}
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// newEngineResponse evaluates the row with the given vetted hosts; ok is
// false when the row cannot be evaluated.
func newEngineResponse(row goldencorpus.Row, hosts []string, reg cmddesc.Registry, policies []effectpolicy.Policy, graphPolicies []effectpolicy.GraphPolicy) (evalcontract.Response, bool) {
	raw, err := json.Marshal(row.ToolInput.ToolInput)
	if err != nil {
		return evalcontract.Response{}, false
	}
	tree, err := row.CWDPathState.MaterializeTree()
	if err != nil {
		return evalcontract.Response{}, false
	}
	defer tree.Cleanup()
	defer tree.Scope()()
	raw = []byte(tree.Expand(string(raw)))
	input := &hookio.HookInput{ToolName: row.ToolInput.ToolName, ToolInput: raw, CWD: tree.CWD, PermissionMode: string(row.Mode)}
	cfg := claudecodeadapter.RequestConfig{ProjectRoot: tree.ProjectRoot, VettedHosts: hosts, SSHAllowedUsers: row.RulesConfig.SSHAllowedUsers, SSHPasswordFlagPatterns: row.RulesConfig.SSHPasswordFlagPatterns}
	resp, err := claudecodeadapter.Evaluate(input, cfg, reg, policies, graphPolicies)
	if err != nil {
		return evalcontract.Response{}, false
	}
	return resp, true
}
