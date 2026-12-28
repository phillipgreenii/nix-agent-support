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
	// Build-only verbs of nixos-rebuild: the local flake is built, nothing is activated.
	{"nix", "nixos-rebuild build --flake .", evalcontract.Approve, ""},
	{"nix", "nixos-rebuild dry-build --flake .#host", evalcontract.Approve, ""},
	{"nix", "nixos-rebuild build", evalcontract.Abstain, "no --flake: a bare build evaluates whatever /etc/nixos or NIX_PATH points at"},
	{"nix", "nixos-rebuild build --flake github:owner/repo#host", evalcontract.Abstain, "a non-local flake is code from outside the project"},
	{"nix", "nixos-rebuild build --flake . --target-host root@x", evalcontract.Abstain, "--target-host copies and activates on another machine: unmodeled flag"},
	{"nix", "nixos-rebuild build --flake . --impure", evalcontract.Abstain, "impure evaluation is unmodeled"},
	{"nix", "nixos-rebuild build --flake . switch", evalcontract.Abstain, "a later action word would be the one nixos-rebuild runs"},
	{"nix", "nixos-rebuild dry-activate --flake .", evalcontract.Abstain, "dry-activate runs the activation script's dry mode: absent from the schema"},
	// nix print-dev-env, nix hash, and help-only forms.
	{"nix", "nix print-dev-env", evalcontract.Approve, ""},
	{"nix", "nix print-dev-env .#default", evalcontract.Approve, ""},
	{"nix", "nix print-dev-env --impure", evalcontract.Abstain, "impure evaluation is unmodeled"},
	{"nix", "nix print-dev-env nixpkgs#hello", evalcontract.Abstain, "a registry flake reference fetches code from outside the project"},
	{"nix", "nix print-dev-env --expr 'builtins.currentSystem'", evalcontract.Abstain, "--expr evaluates arbitrary text"},
	{"nix", "nix hash path /nix/store/abc123-hello", evalcontract.Approve, ""},
	{"nix", "nix hash file --sri /nix/store/abc123-hello", evalcontract.Approve, ""},
	{"nix", "nix hash path ~/.ssh/id_rsa", evalcontract.Reject, "the operand is read, so a secret path is judged like cat"},
	{"nix", "nix hash convert --to sri sha256:abc", evalcontract.Abstain, "convert takes a hash string: not modeled"},
	{"nix", "nix flake --help", evalcontract.Approve, ""},
	{"nix", "nix flake --help --impure", evalcontract.Abstain, "a help request mixed with another flag is not help-only"},
	{"nix", "kubectl --help", evalcontract.Approve, ""},
	{"nix", "kubectl help apply", evalcontract.Approve, ""},
	{"nix", "kubectl --help get pods", evalcontract.Abstain, "--help followed by a verb is not help-only; the cluster context is unknown"},
	{"nix", "go help build", evalcontract.Approve, ""},
	{"nix", "npm help install", evalcontract.Approve, ""},
	{"nix", "npm help --viewer /tmp/x install", evalcontract.Abstain, "--viewer names a program npm runs: unmodeled flag"},
	{"nix", "bd help", evalcontract.Approve, ""},
	// bash -n / sh -n only parse the script.
	{"nix", "bash -n ./script.sh", evalcontract.Approve, ""},
	{"nix", "sh -n ./script.sh", evalcontract.Approve, ""},
	{"nix", "bash -n ~/.ssh/id_rsa", evalcontract.Reject, "the parser quotes lines of the file, so a secret path is judged like cat"},
	{"nix", "bash -n -c 'rm -rf ./x'", evalcontract.Abstain, "-c still carries a program that is interpreted; the rm is judged on its own"},
	{"nix", "bash ./script.sh -n", evalcontract.Abstain, "an option after the script belongs to the script, which runs it: shell-file has no interpreter"},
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
	// Operator ruling 2026-12-28 (Phillip, verbatim "3 b"): approve nix store gc, delete <path> and repair <path>.
	{"nix", "nix store gc", evalcontract.Approve, ""},
	{"nix", "nix store gc --dry-run", evalcontract.Approve, ""},
	{"nix", "nix store gc --max 1G", evalcontract.Approve, ""},
	{"nix", "nix store delete /nix/store/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-x", evalcontract.Approve, ""},
	{"nix", "nix store delete --skip-alive /nix/store/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-x", evalcontract.Approve, ""},
	{"nix", "nix store repair /nix/store/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-x", evalcontract.Approve, ""},
	{"nix", "nix store delete --ignore-liveness /nix/store/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-x", evalcontract.Abstain, "--ignore-liveness stays unapproved: it deletes a path the garbage collector still reaches"},
	{"nix", "nix store delete", evalcontract.Abstain, "delete needs a store path operand"},
	{"nix", "nix store delete nixpkgs#hello", evalcontract.Abstain, "only a single /nix/store path is accepted, not a flake installable"},
	{"nix", "nix store delete /nix/store/../../etc/passwd", evalcontract.Abstain, "only one path component under /nix/store is accepted"},
	{"nix", "nix store repair --impure /nix/store/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-x", evalcontract.Abstain, "--impure is unmodeled"},
	{"nix", "nix store gc --stdin", evalcontract.Abstain, "unmodeled flag"},
	{"nix", "nix store copy-sigs", evalcontract.Abstain, "other nix store verbs stay unmodeled"},
	{"nix", "nix store add-file ./x", evalcontract.Abstain, "other nix store verbs stay unmodeled"},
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
