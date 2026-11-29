package effectpolicy

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/knownenv"
)

// TestKnownEnvPathResolution pins the operator's dynamic-path rulings
// (Phillip, 2026-11-26): only known variables of an injected snapshot are
// substituted; command substitution is never evaluated; an undetermined path
// on a write or delete abstains (never approves, never rejects).
func TestKnownEnvPathResolution(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	snapshot := map[string]string{
		"TMPDIR":    root, // known by default; inside the project zone
		"DIR":       root, // present but NOT on the default allowlist
		"EMPTYD":    "",
		"HOME":      "/home/example-user",
		"REPO_ROOT": root,
	}
	eval := func(cmd string, names []string) evalcontract.Decision {
		t.Helper()
		req := evalcontract.Request{
			Command: cmd, CWD: root, ProjectRoot: root,
			KnownEnv: knownenv.Filter(snapshot, knownenv.Names(names)),
		}
		return Evaluate(req, reg, DefaultPolicies(), DefaultGraphPolicies()).Decision
	}
	cases := []struct {
		name  string
		cmd   string
		names []string
		want  evalcontract.Decision
	}{
		{"known var, read in zone", `cat $TMPDIR/README.md`, nil, evalcontract.Approve},
		{"known var braces quoted", `cat "${TMPDIR}/README.md"`, nil, evalcontract.Approve},
		{"known var, cd then read", `cd $TMPDIR && cat README.md`, nil, evalcontract.Approve},
		{"unknown name abstains", `cat $DIR/README.md`, nil, evalcontract.Abstain},
		{"config extends allowlist", `cat $DIR/README.md`, append(append([]string{}, knownenv.DefaultNames...), "DIR"), evalcontract.Approve},
		{"config replaces default", `cat $TMPDIR/README.md`, []string{"DIR"}, evalcontract.Abstain},
		{"unset var abstains", `cat $NOPE/README.md`, nil, evalcontract.Abstain},
		{"empty value never collapses a path", `cat $EMPTYD/README.md`, []string{"EMPTYD"}, evalcontract.Abstain},
		{"command substitution never evaluated", `cat $(echo ` + root + `)/README.md`, nil, evalcontract.Abstain},
		{"default-value form not resolved", `cat ${TMPDIR:-/x}/README.md`, nil, evalcontract.Abstain},
		{"dotdot suffix escaping to a secret is not approved", `cat $TMPDIR/../../../../../../root/.ssh/id_rsa`, nil, evalcontract.Reject},
		{"write via unresolved var abstains", `rm -f $NOPE/x`, nil, evalcontract.Abstain},
		{"delete via unresolved var abstains", `rm -rf $DIR/out`, nil, evalcontract.Abstain},
		{"write via unresolved redirect abstains", `echo hi > $NOPE/x`, nil, evalcontract.Abstain},
		{"in-command literal assignment resolves", `WT=` + root + `; cat $WT/README.md`, nil, evalcontract.Approve},
		{"in-command assignment from substitution does not", `WT=$(pwd); cat $WT/README.md`, nil, evalcontract.Abstain},
		{"secret path through known var still rejects", `cat $TMPDIR/.env`, nil, evalcontract.Reject},
		{"a leaf with any single quote resolves nothing", `cat 'a b' $TMPDIR/README.md`, nil, evalcontract.Abstain},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := eval(tc.cmd, tc.names); got != tc.want {
				t.Errorf("%q: got %v, want %v", tc.cmd, got, tc.want)
			}
		})
	}
}

// TestKnownEnvNilSnapshotResolvesNothing: with no snapshot the engine behaves
// as before (the resolver never reads the process environment itself).
func TestKnownEnvNilSnapshotResolvesNothing(t *testing.T) {
	root, _ := fixture(t)
	t.Setenv("TMPDIR", root)
	req := evalcontract.Request{Command: `cat $TMPDIR/README.md`, CWD: root, ProjectRoot: root}
	got := Evaluate(req, cmddesc.DefaultRegistry(), DefaultPolicies(), DefaultGraphPolicies()).Decision
	if got != evalcontract.Abstain {
		t.Fatalf("got %v, want Abstain", got)
	}
}
