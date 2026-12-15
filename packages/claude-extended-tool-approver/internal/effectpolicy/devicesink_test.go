package effectpolicy

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/patheval"
)

// A write operand naming a standard device sink is harmless exactly as a
// shell redirect to it is; lookalikes and live expansions are not.
func TestPathAccessPolicy_DeviceSinkWriteOperand(t *testing.T) {
	root, _ := fixture(t)
	ctx := PolicyContext{PathEval: patheval.NewWithCWD(root, root), CWD: root}
	for _, p := range []string{"/dev/null", "/dev/stdout", "/dev/stderr", "/dev/tty", "/dev/fd/3"} {
		for _, acc := range []cmddesc.PathAccess{cmddesc.AccessCreate, cmddesc.AccessModify, cmddesc.AccessTruncate} {
			f, ok := PathAccessPolicy{}.Judge(cmddesc.Effect{Kind: cmddesc.EffectPath, Access: acc, Path: p}, ctx)
			if !ok || f.Verdict != Permitted {
				t.Errorf("%s %v: verdict=%s (%s), want Permitted", p, acc, f.Verdict, f.Reason)
			}
		}
	}
	f, _ := PathAccessPolicy{}.Judge(cmddesc.Effect{Kind: cmddesc.EffectPath, Access: cmddesc.AccessTruncate, Path: "/dev/nullx"}, ctx)
	if f.Verdict == Permitted {
		t.Errorf("/dev/nullx permitted: %s", f.Reason)
	}
	f, _ = PathAccessPolicy{}.Judge(cmddesc.Effect{Kind: cmddesc.EffectPath, Access: cmddesc.AccessTruncate, Path: "/dev/null", Dynamic: true}, ctx)
	if f.Verdict != Unknown {
		t.Errorf("dynamic path verdict=%s, want Unknown", f.Verdict)
	}
}

func TestCurlOutputToDevNull(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	run := func(cmd string, vetted ...string) evalcontract.Response {
		return Evaluate(evalcontract.Request{Command: cmd, CWD: root, ProjectRoot: root, VettedHosts: vetted}, reg, DefaultPolicies(), DefaultGraphPolicies())
	}
	if r := run("curl -s -o /dev/null https://example.com/x", "example.com"); r.Decision != evalcontract.Approve {
		t.Errorf("vetted curl -o /dev/null: %v (%s), want Approve", r.Decision, r.Reason)
	}
	if r := run("curl -s -o /dev/null https://other.invalid/x", "example.com"); r.Decision == evalcontract.Approve {
		t.Errorf("unvetted host approved")
	}
	for _, c := range []string{"curl -s -o /dev/nullx https://example.com/x", `curl -s -o "$X" https://example.com/x`} {
		if r := run(c, "example.com"); r.Decision == evalcontract.Approve {
			t.Errorf("%q approved", c)
		}
	}
}
