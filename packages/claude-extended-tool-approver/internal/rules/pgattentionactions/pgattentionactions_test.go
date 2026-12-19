package pgattentionactions

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

var modes = []string{"default", "acceptEdits", "auto", "dontAsk", "bypassPermissions"}

func bash(cmd, mode string, unattended bool) *hookio.HookInput {
	ti, _ := json.Marshal(map[string]string{"command": cmd})
	return &hookio.HookInput{
		SessionID: "s", CWD: "/tmp", ToolName: "Bash", ToolInput: ti,
		PermissionMode: mode, HookEventName: "PreToolUse", ToolUseID: "t",
		Unattended: unattended,
	}
}

func TestRuleTable(t *testing.T) {
	A, R, N := hookio.Approve, hookio.Reject, hookio.NoOpinion // N stands for NotApplicable
	cases := []struct {
		cmd  string
		want hookio.Decision
	}{
		// Approve: the exact forms.
		{"pg-attention-actions run x", A},
		{"pg-attention-actions run x --client y", A},
		{"pg-attention-actions show x", A},
		{"pg-attention-actions show --json x y", A},
		{"pg-attention-actions list", A},
		{"pg-attention-actions list --json", A},
		// Reject: not an exact form.
		{"pg-attention-actions run x --human", R},
		{"pg-attention-actions run --human x", R},
		{"pg-attention-actions run x --human=yes", R},
		{"pg-attention-actions run x -human", R},
		{"pg-attention-actions run x --Human", R},
		{"pg-attention-actions --human run x", R},
		{"/nix/store/abc/bin/pg-attention-actions run x", R},
		{"/nix/store/abc/bin/pg-attention-actions run x --human", R},
		{"env pg-attention-actions run x --human", R},
		{"env FOO=1 pg-attention-actions run x --human", R},
		{"command pg-attention-actions run x --human", R},
		{"nice pg-attention-actions run x --human", R},
		{"timeout 5 pg-attention-actions run x --human", R},
		{"bgrun n -- pg-attention-actions run x --human", R},
		{"nice pg-attention-actions run x", R},
		{"pg-attention-actions run x > /tmp/o", R},
		{"pg-attention-actions run $VAR", R},
		{`pg-attention-actions run "$(echo x)"`, R},
		{"pg-attention-actions run x y", R},
		{"pg-attention-actions run x --client menubar", R},
		{"pg-attention-actions run x --notify", R},
		{"pg-attention-actions show --json", R},
		{"pg-attention-actions show x y", R},
		{"pg-attention-actions list x", R},
		{"pg-attention-actions run X", R},
		{"pg-attention-actions", R},
		{"pg-attention-actions run x # note", R},
		{"FOO=1 pg-attention-actions run x", R},
		{"env FOO=1 pg-attention-actions run x", R},
		{"export XDG_CONFIG_HOME=/tmp/x && pg-attention-actions run x", R},
		{"pg-attention-actions run x && echo done", R},
		{"pg-attention-actions run x | cat", R},
		{"bash -c 'pg-attention-actions run x --human'", R},
		{"sh -c \"sh -c 'pg-attention-actions run x --human'\"", R},
		{"sh -ec 'pg-attention-actions run x --human'", R},
		{"eval 'pg-attention-actions run x --human'", R},
		{"source pg-attention-actions", R},
		{"bash <<EOF\npg-attention-actions run x --human\nEOF", R},
		{"bash <<< 'pg-attention-actions run x --human'", R},
		{"printf -- '--hu%s' man | xargs pg-attention-actions run x", R},
		{"bash -c '/nix/store/x/bin/pg-attention-actions run x'", R},
		// NotApplicable: the rest of the chain decides.
		{`git commit -m "pg-attention-actions: add --human gate"`, N},
		{"rg -- --human packages/", N},
		{`bd comments add x "pg-attention-actions run y --human"`, N},
		{"claude-extended-tool-approver evaluate 'pg-attention-actions run x --human'", N},
		{"source f", N},
		{"bash -c 'echo hi'", N},
		{"echo pg-attention-actions-extra", N},
		{"xargs echo", N},
	}
	for _, mode := range modes {
		for _, unattended := range []bool{false, true} {
			for _, tc := range cases {
				name := mode + "/" + map[bool]string{false: "attended", true: "unattended"}[unattended] + "/" + tc.cmd
				t.Run(name, func(t *testing.T) {
					res, err := New().Evaluate(bash(tc.cmd, mode, unattended))
					if tc.want == N {
						if err == nil || !isNA(err) {
							t.Fatalf("want NotApplicable, got %v err=%v", res.Decision, err)
						}
						return
					}
					if err != nil {
						t.Fatalf("unexpected error: %v", err)
					}
					if res.Decision != tc.want {
						t.Fatalf("decision = %v (%s), want %v", res.Decision, res.Reason, tc.want)
					}
				})
			}
		}
	}
}

func isNA(err error) bool {
	_, e := hookio.NotApplicable()
	return err.Error() == e.Error()
}

func TestOtherToolNotApplicable(t *testing.T) {
	in := &hookio.HookInput{ToolName: "Monitor", ToolInput: json.RawMessage(`{"command":"pg-attention-actions run x --human"}`)}
	if _, err := New().Evaluate(in); err == nil || !isNA(err) {
		t.Fatalf("want NotApplicable, got err=%v", err)
	}
}

func TestRejectReasonText(t *testing.T) {
	res, _ := New().Evaluate(bash("pg-attention-actions run x --human", "auto", true))
	for _, w := range []string{"approved form alone", "ask the operator to click the offer"} {
		if !strings.Contains(res.Reason, w) {
			t.Errorf("reason %q lacks %q", res.Reason, w)
		}
	}
	res, _ = New().Evaluate(bash("pg-attention-actions run x extra", "auto", true))
	if !strings.Contains(res.Reason, "approved form alone") {
		t.Errorf("reason %q lacks the approved-form text", res.Reason)
	}
}
