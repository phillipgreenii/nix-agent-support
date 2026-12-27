package effectpolicy

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/sweptroots"
)

// yathPrefetchForms inventories yath test, home-manager build, nix-prefetch-url
// and nix-prefetch-git, with the negative controls that MUST NOT approve. The
// prefetch rows run with "vetted.example" as the only vetted host: the network
// policy decides by host, so any other host abstains.
var yathPrefetchForms = []pluginForm{
	{"yath", "yath test t", evalcontract.Approve, ""},
	{"yath", "yath test t/a.t t/b.t", evalcontract.Approve, ""},
	{"yath", "yath test --max-open-jobs 4 t", evalcontract.Approve, ""},
	{"yath", "yath test", evalcontract.Approve, ""},
	{"yath", "yath test -I/tmp/evil t", evalcontract.Abstain, "-I adds a directory of code to @INC"},
	{"yath", "yath test -I /tmp/evil t", evalcontract.Abstain, "-I adds a directory of code to @INC"},
	{"yath", "yath test --plugin Evil t", evalcontract.Abstain, "a plugin is code yath loads"},
	{"yath", "yath test -pEvil t", evalcontract.Abstain, "a plugin is code yath loads"},
	{"yath", "yath test --finder Evil t", evalcontract.Abstain, "a finder subclass is code yath loads"},
	{"yath", "yath test -D t", evalcontract.Abstain, "dev-lib adds code directories to @INC"},
	{"yath", "yath test --persist-file /tmp/p t", evalcontract.Abstain, "names a file yath writes"},
	{"yath", "yath -I/tmp/evil test t", evalcontract.Abstain, "a flag before the verb is not modeled"},
	{"yath", "yath t", evalcontract.Abstain, "the default-command form is not modeled"},
	{"yath", "yath start", evalcontract.Abstain, "starts a persistent runner"},
	{"yath", "yath run t", evalcontract.Abstain, "runs tests in a persistent runner"},

	{"home-manager", "home-manager build --flake .", evalcontract.Approve, ""},
	{"home-manager", "home-manager build --flake .#user --show-trace", evalcontract.Approve, ""},
	{"home-manager", "home-manager build --flake . --no-out-link", evalcontract.Approve, ""},
	{"home-manager", "home-manager build --flake . -n", evalcontract.Approve, ""},
	{"home-manager", "home-manager help", evalcontract.Approve, ""},
	{"home-manager", "home-manager switch --flake .", evalcontract.Abstain, "switch activates the configuration"},
	{"home-manager", "home-manager switch", evalcontract.Abstain, "switch activates the configuration"},
	{"home-manager", "home-manager build", evalcontract.Abstain, "no --flake: builds whatever ~/.config/home-manager names"},
	{"home-manager", "home-manager build --flake /tmp/other#user", evalcontract.Abstain, "a flake outside the project is code from outside the trust boundary"},
	{"home-manager", "home-manager build --flake . --impure", evalcontract.Abstain, "--impure is unmodeled"},
	{"home-manager", "home-manager build --flake . switch", evalcontract.Abstain, "an extra word after build is unmodeled"},
	{"home-manager", "home-manager --flake . build", evalcontract.Abstain, "options before the verb are not modeled"},
	{"home-manager", "home-manager expire-generations -1day", evalcontract.Abstain, "deletes generations"},
	{"home-manager", "home-manager remove-generations 1", evalcontract.Abstain, "deletes generations"},
	{"home-manager", "home-manager edit", evalcontract.Abstain, "opens an editor"},
	{"home-manager", "home-manager init", evalcontract.Abstain, "writes a configuration"},
	{"home-manager", "home-manager uninstall", evalcontract.Abstain, "removes home-manager"},

	{"nix-prefetch", "nix-prefetch-url https://vetted.example/foo.tar.gz", evalcontract.Approve, ""},
	{"nix-prefetch", "nix-prefetch-url --unpack --print-path --type sha256 https://vetted.example/foo.tar.gz", evalcontract.Approve, ""},
	{"nix-prefetch", "nix-prefetch-git https://vetted.example/owner/repo", evalcontract.Approve, ""},
	{"nix-prefetch", "nix-prefetch-git --quiet --rev refs/heads/main https://vetted.example/owner/repo", evalcontract.Approve, ""},
	{"nix-prefetch", "nix-prefetch-git https://vetted.example/owner/repo refs/heads/main", evalcontract.Approve, ""},
	{"nix-prefetch", "nix-prefetch-url https://example.com/foo.tar.gz", evalcontract.Abstain, "example.com is not a vetted host"},
	{"nix-prefetch", "nix-prefetch-git https://github.com/owner/repo", evalcontract.Abstain, "github.com is not a vetted host"},
	{"nix-prefetch", "nix-prefetch-url https://vetted.example.evil.test/x", evalcontract.Abstain, "a host that merely starts with a vetted name"},
	{"nix-prefetch", "nix-prefetch-url https://vetted.example@evil.test/x", evalcontract.Abstain, "the vetted name is only userinfo"},
	{"nix-prefetch", "nix-prefetch-url file:///etc/shadow", evalcontract.Abstain, "file:// would copy a local file into the world-readable store"},
	{"nix-prefetch", "nix-prefetch-url /etc/shadow", evalcontract.Abstain, "a bare path is not a URL"},
	{"nix-prefetch", "nix-prefetch-url mirror://gnu/hello.tar.gz", evalcontract.Abstain, "mirror:// is not a plain URL"},
	{"nix-prefetch", "nix-prefetch-url $URL", evalcontract.Abstain, "a runtime expansion has no known host"},
	{"nix-prefetch", "nix-prefetch-url", evalcontract.Abstain, "no URL"},
	{"nix-prefetch", "nix-prefetch-url --name x https://vetted.example/x", evalcontract.Abstain, "--name is unmodeled"},
	{"nix-prefetch", "nix-prefetch-url https://vetted.example/x https://evil.test/y z", evalcontract.Abstain, "too many operands"},
	{"nix-prefetch", "nix-prefetch-git 'ext::sh -c evil' ", evalcontract.Abstain, "git's ext:: transport runs a command"},
	{"nix-prefetch", "nix-prefetch-git /srv/repo", evalcontract.Abstain, "a local path is not a URL"},
	{"nix-prefetch", "nix-prefetch-git git@vetted.example:owner/repo", evalcontract.Abstain, "an scp-style address is not modeled"},
	{"nix-prefetch", "nix-prefetch-git --fetch-submodules https://vetted.example/owner/repo", evalcontract.Abstain, "submodules fetch from hosts the repository names"},
	{"nix-prefetch", "nix-prefetch-git --fetch-lfs https://vetted.example/owner/repo", evalcontract.Abstain, "LFS contacts another server"},
	{"nix-prefetch", "nix-prefetch-git --out /tmp/x https://vetted.example/owner/repo", evalcontract.Abstain, "--out is unmodeled"},
	{"nix-prefetch", "nix-prefetch-git --builder https://vetted.example/owner/repo", evalcontract.Abstain, "--builder is unmodeled"},
}

// TestYathPrefetchForms runs every inventoried form through the full effect engine.
func TestYathPrefetchForms(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	for _, f := range yathPrefetchForms {
		resp := Evaluate(evalcontract.Request{Command: f.command, CWD: root, ProjectRoot: root, VettedHosts: []string{"vetted.example"}}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != f.want {
			t.Errorf("%s\n  decision = %s, want %s (%s)\n  reason: %s", f.command, resp.Decision, f.want, f.note, resp.Reason)
		}
		if f.want != evalcontract.Approve && f.note == "" {
			t.Errorf("%s: a non-Approve inventory row must record why it is a deliberate exception", f.command)
		}
	}
}

// TestYathAndHomeManagerOutsideCheckoutAbstain: both run checkout code, so a
// working directory with no git, go or pn marker abstains.
func TestYathAndHomeManagerOutsideCheckoutAbstain(t *testing.T) {
	_, _ = fixture(t)
	dir := t.TempDir()
	reg := cmddesc.DefaultRegistry()
	for _, c := range []string{"yath test", "home-manager build --flake . --no-out-link"} {
		resp := Evaluate(evalcontract.Request{Command: c, CWD: dir, ProjectRoot: dir}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision == evalcontract.Approve {
			t.Errorf("%s approved outside a trusted checkout: %s", c, resp.Reason)
		}
	}
}

// TestHomeManagerBuildGcRootPlacement: with swept roots active, the plain
// build leaves a ./result GC root outside any swept unit and is rejected
// (ADR 0133), while --no-out-link and -n leave no link and approve.
func TestHomeManagerBuildGcRootPlacement(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	swept := []sweptroots.Root{{Path: t.TempDir(), Marker: ".m", Depth: 3, Exempt: []string{"shared"}}}
	for cmd, want := range map[string]evalcontract.Decision{
		"home-manager build --flake .":                   evalcontract.Reject,
		"home-manager build --flake . --no-out-link":     evalcontract.Approve,
		"home-manager build --flake .#user -n":           evalcontract.Approve,
		"home-manager build --flake .#user --show-trace": evalcontract.Reject,
	} {
		resp := Evaluate(evalcontract.Request{Command: cmd, CWD: root, ProjectRoot: root, SweptRoots: swept}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != want {
			t.Errorf("%s: decision = %s, want %s (reason: %s)", cmd, resp.Decision, want, resp.Reason)
		}
	}
}
