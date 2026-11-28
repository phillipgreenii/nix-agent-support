package effectpolicy

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// buildtoolsForms inventories the nix and build-tool forms whose verdict the
// specs in internal/cmddesc/registry_buildtools.go decide. Each Reject and
// Abstain row records why it is a deliberate exception.
var buildtoolsForms = []pluginForm{
	// nix-store: read-only operations approve, mutating or building ones do not.
	{"nix", "nix-store --query --references /nix/store/abc123-hello", evalcontract.Approve, ""},
	{"nix", "nix-store -q --outputs /nix/store/abc123-hello.drv", evalcontract.Approve, ""},
	{"nix", "nix-store --read-log /nix/store/abc123-hello.drv", evalcontract.Approve, ""},
	{"nix", "nix-store --dump-db", evalcontract.Approve, ""},
	{"nix", "nix-store --realise /nix/store/abc123-hello.drv", evalcontract.Abstain, "realising builds: absent from the schema"},
	{"nix", "nix-store --gc", evalcontract.Abstain, "garbage collection deletes store paths: absent from the schema"},
	{"nix", "nix-store --verify", evalcontract.Abstain, "the manual says inconsistencies are automatically repaired: not modeled as read-only"},
	// nix-env: query reads, the four profile operations are rejected.
	{"nix", "nix-env -q", evalcontract.Approve, ""},
	{"nix", "nix-env --install hello", evalcontract.Reject, "rewrites the user profile"},
	{"nix", "nix-env -u", evalcontract.Reject, "rewrites the user profile"},
	{"nix", "nix-env -e hello", evalcontract.Reject, "rewrites the user profile"},
	{"nix", "nix-env --set hello", evalcontract.Reject, "rewrites the user profile"},
	{"nix", "nix-env -f release.nix --install hello", evalcontract.Abstain, "an unmodeled flag stops interpretation before the effect is emitted; never approved (the old rule rejected it)"},
	{"nix", "nix-env --switch-profile foo", evalcontract.Abstain, "switch-profile is absent from the schema"},
	// nixos-rebuild / darwin-rebuild activating verbs.
	{"nix", "nixos-rebuild switch", evalcontract.Reject, "activates the running system"},
	{"nix", "nixos-rebuild boot", evalcontract.Reject, "changes the boot configuration"},
	{"nix", "nixos-rebuild --override-input a b switch", evalcontract.Reject, "a value-taking global flag does not hide the verb"},
	{"nix", "darwin-rebuild --option build x switch", evalcontract.Reject, "a value-taking global flag does not hide the verb"},
	{"nix", "darwin-rebuild switch --flake .", evalcontract.Reject, "activates the running system"},
	{"nix", "nixos-rebuild build --flake .", evalcontract.Abstain, "the build-only verbs of nixos-rebuild are not modeled"},
	// nix-instantiate: only --parse is a read.
	{"nix", "nix-instantiate --parse flake.nix", evalcontract.Approve, ""},
	{"nix", "nix-instantiate --eval -E 'builtins.readFile /etc/passwd'", evalcontract.Abstain, "evaluating Nix code can read any file"},
	{"nix", "nix-instantiate default.nix", evalcontract.Abstain, "instantiation evaluates Nix code"},
	// statix, cue.
	{"nix", "statix check", evalcontract.Approve, ""},
	{"nix", "statix check ./flake.nix", evalcontract.Approve, ""},
	{"nix", "statix explain W20", evalcontract.Approve, ""},
	{"nix", "statix fix", evalcontract.Abstain, "fix rewrites files"},
	{"nix", "cue vet ./schemas/", evalcontract.Approve, ""},
	{"nix", "cue -E -i -s vet ./x", evalcontract.Approve, ""},
	{"nix", "cue vet -c ./x", evalcontract.Approve, ""},
	{"nix", "cue cmd deploy", evalcontract.Abstain, "cue cmd runs external commands: absent from the schema"},
	// nix read-only inspection verbs.
	{"nix", "nix --version", evalcontract.Approve, ""},
	{"nix", "nix config show", evalcontract.Approve, ""},
	{"nix", "nix show-config", evalcontract.Approve, ""},
	{"nix", "nix log /nix/store/abc123-hello.drv", evalcontract.Approve, ""},
	{"nix", "nix path-info --json --recursive /nix/store/abc123-hello", evalcontract.Approve, ""},
	{"nix", "nix derivation show /nix/store/abc123-hello.drv", evalcontract.Approve, ""},
	{"nix", "nix why-depends --precise /nix/store/abc123-a /nix/store/abc123-b", evalcontract.Approve, ""},
	{"nix", "nix store info", evalcontract.Approve, ""},
	{"nix", "nix doctor", evalcontract.Approve, ""},
	{"nix", "nix derivation show /nix/store/../../etc/passwd", evalcontract.Abstain, "only one path component under /nix/store is accepted"},
	{"nix", "nix log .#checks.x86_64-linux.t", evalcontract.Abstain, "a flake installable evaluates checkout code: only store paths are modeled"},
	{"nix", "nix store gc", evalcontract.Abstain, "gc deletes store paths: absent from the schema"},
	{"nix", "nix eval --impure --expr 1", evalcontract.Abstain, "impure evaluation can read the environment and any file"},
}

// TestBuildtoolsForms runs every inventoried form through the full effect
// engine in a git-workspace fixture.
func TestBuildtoolsForms(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	for _, f := range buildtoolsForms {
		resp := Evaluate(evalcontract.Request{Command: f.command, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != f.want {
			t.Errorf("%s\n  decision = %s, want %s (%s)\n  reason: %s", f.command, resp.Decision, f.want, f.note, resp.Reason)
		}
		if f.want != evalcontract.Approve && f.note == "" {
			t.Errorf("%s: a non-Approve inventory row must record why it is a deliberate exception", f.command)
		}
	}
}
