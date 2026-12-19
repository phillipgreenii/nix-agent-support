package effectpolicy

import (
	"os"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

func evalBlocked(t *testing.T, cmd string, blocked, approved []string) evalcontract.Decision {
	t.Helper()
	root := t.TempDir()
	return Evaluate(evalcontract.Request{
		Command: cmd, CWD: root, ProjectRoot: root,
		BlockedCommands: blocked, ApprovedCommands: approved,
	}, cmddesc.DefaultRegistry(), DefaultPolicies(), DefaultGraphPolicies()).Decision
}

// A blocked command rejects in any segment of a compound, including behind an
// approved or unknown first segment (operator ruling D5).
func TestBlockedCommands_RejectInAnySegment(t *testing.T) {
	blocked, approved := []string{"my-self-apply"}, []string{"mytool"}
	for _, cmd := range []string{
		"my-self-apply",
		"git status && my-self-apply",
		"echo hi ; my-self-apply",
		"echo hi | my-self-apply",
		"mytool && my-self-apply",
		"mytool ; my-self-apply",
		"mytool | my-self-apply",
		"/opt/bin/my-self-apply",
	} {
		if got := evalBlocked(t, cmd, blocked, approved); got != evalcontract.Reject {
			t.Errorf("%q: got %v, want Reject", cmd, got)
		}
	}
}

// An approved command is a trusted identity whose effects are still judged: it
// never approves by name, and a blocked command still wins next to it.
func TestApprovedCommands_StillJudgedByEffects(t *testing.T) {
	if got := evalBlocked(t, "mytool --frobnicate", nil, []string{"mytool"}); got == evalcontract.Approve {
		t.Errorf("approved mytool alone approved by name; effects must still be judged")
	}
	if got := evalBlocked(t, "mytool && rm -rf /", nil, []string{"mytool"}); got == evalcontract.Approve {
		t.Errorf("approved identity must not approve a compound with a bad effect")
	}
	ctx := PolicyContext{ApprovedCommands: []string{"mytool"}}
	if !ctx.ApprovedCommand("/x/mytool") || ctx.ApprovedCommand("other") {
		t.Errorf("ApprovedCommand should match basename only")
	}
}

// With neither list configured behaviour is unchanged.
func TestBlockedCommands_NoListsUnchanged(t *testing.T) {
	for _, cmd := range []string{"my-self-apply", "git status && my-self-apply", "mytool | my-self-apply"} {
		if got := evalBlocked(t, cmd, nil, nil); got == evalcontract.Reject {
			t.Errorf("%q rejected with no lists configured", cmd)
		}
	}
	if got := evalBlocked(t, "git status", nil, nil); got != evalcontract.Approve {
		t.Errorf("git status: got %v, want Approve", got)
	}
}

// An approved program with no spec is a trusted identity whose arguments are
// judged by the generic path, network and secret policies (operator ruling D5).
func TestApprovedCommands_ArgumentsJudged(t *testing.T) {
	approved := []string{"mytool"}
	cases := []struct {
		name string
		cmd  string
		want evalcontract.Decision
	}{
		{"no arguments", "mytool", evalcontract.Approve},
		{"help is inert", "mytool --help", evalcontract.Approve},
		{"in-project path operand", "mytool ./notes.txt", evalcontract.Approve},
		{"secret path operand", "mytool ~/.ssh/id_rsa", evalcontract.Reject},
		{"outbound unvetted host is not approved", "mytool https://unvetted.example.invalid/x", evalcontract.Abstain},
		{"unknown flag is underivable", "mytool --frobnicate", evalcontract.Abstain},
		{"runtime expansion is underivable", `mytool "$X"`, evalcontract.Abstain},
		{"unlisted program unchanged", "othertool ./notes.txt", evalcontract.Abstain},
	}
	for _, c := range cases {
		if got := evalBlocked(t, c.cmd, nil, approved); got != c.want {
			t.Errorf("%s: %q: got %v, want %v", c.name, c.cmd, got, c.want)
		}
	}
}

// blockedCommands wins over approvedCommands for the same program.
func TestApprovedCommands_BlockedWins(t *testing.T) {
	both := []string{"mytool"}
	if got := evalBlocked(t, "mytool", both, both); got != evalcontract.Reject {
		t.Errorf("program on both lists: got %v, want Reject", got)
	}
}

// An absolute path whose basename is approved but which is not the binary the
// trusted PATH resolves is not a trusted identity (P4).
func TestApprovedCommands_ShadowedBinaryNotTrusted(t *testing.T) {
	dir := t.TempDir()
	exe := dir + "/mytool"
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := evalBlocked(t, exe, nil, []string{"mytool"}); got == evalcontract.Approve {
		t.Errorf("shadowing binary of an approved basename approved; want not approved, got %v", got)
	}
}
