package legacyextract

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"
)

func bashRow(name, command string, v goldencorpus.Verdict) goldencorpus.Row {
	return goldencorpus.Row{
		Case:            name,
		ToolInput:       goldencorpus.ToolInputFixture{ToolName: "Bash", ToolInput: map[string]any{"command": command}},
		CWDPathState:    goldencorpus.PathStateFixture{CWD: "/tmp"},
		Mode:            goldencorpus.ModeDefault,
		ExpectedVerdict: v,
	}
}

func TestApplyVettedHostFixture(t *testing.T) {
	rows := []goldencorpus.Row{
		bashRow("curl_approve", "curl http://127.0.0.1:3000/metrics", goldencorpus.Approve),
		bashRow("curl_not_approve", "curl http://127.0.0.1:3000/metrics", goldencorpus.NotApprove),
		bashRow("no_network", "ls /tmp", goldencorpus.Approve),
		// Vetting the host would make the engine approve a row the old rule
		// rejected for another reason, so it must keep no fixture.
		bashRow("reject_would_approve", "FOO=$(curl evil) echo hi", goldencorpus.Reject),
	}
	ApplyVettedHostFixture(rows)

	if got := rows[0].RulesConfig.VettedHosts; len(got) != 1 || got[0] != "127.0.0.1" {
		t.Errorf("approve curl row: vetted_hosts = %v, want [127.0.0.1]", got)
	}
	if got := rows[1].RulesConfig.VettedHosts; len(got) != 0 {
		t.Errorf("not-approve row must stay unconfigured, got %v", got)
	}
	if got := rows[2].RulesConfig.VettedHosts; len(got) != 0 {
		t.Errorf("row without a network target must stay unconfigured, got %v", got)
	}
	if got := rows[3].RulesConfig.VettedHosts; len(got) != 0 {
		t.Errorf("reject row that vetting would turn into approve must stay unconfigured, got %v", got)
	}
}
