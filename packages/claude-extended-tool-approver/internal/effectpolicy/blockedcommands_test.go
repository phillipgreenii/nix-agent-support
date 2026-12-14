package effectpolicy

import (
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
	if got := evalBlocked(t, "mytool", nil, []string{"mytool"}); got == evalcontract.Approve {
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
