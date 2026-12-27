package effectpolicy

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// helpOnlyForms inventories the bare `<tool> <verb> --help` forms and bare
// `pg-hooks` that approve (each prints usage text and exits; verified by
// running the tool's own --help on this host), with the negative controls
// that MUST NOT approve: the same verb with any other argument builds,
// installs, applies or reaches a registry.
var helpOnlyForms = []pluginForm{
	{"docker", "docker build --help", evalcontract.Approve, ""},
	{"docker", "docker build .", evalcontract.Abstain, "a real build is not modeled"},
	{"docker", "docker build", evalcontract.Abstain, "a bare build is not the help form"},
	{"docker", "docker build --help .", evalcontract.Abstain, "only the exact bare --help form is help-only"},
	{"docker", "docker build -t x --help", evalcontract.Abstain, "only the exact bare --help form is help-only"},
	{"docker", "docker build -h", evalcontract.Abstain, "-h is not the modeled spelling"},
	{"docker", "docker build --push --help", evalcontract.Abstain, "a push flag next to --help is not a bare help request"},
	{"npm", "npm install --help", evalcontract.Approve, ""},
	{"npm", "npm install", evalcontract.Abstain, "a bare install writes node_modules and contacts a registry"},
	{"npm", "npm install lodash", evalcontract.Abstain, "a package install is not modeled"},
	{"npm", "npm install --help lodash", evalcontract.Abstain, "only the exact bare --help form is help-only"},
	{"npm", "npm install -g --help", evalcontract.Abstain, "only the exact bare --help form is help-only"},
	{"kubectl", "kubectl apply --help", evalcontract.Approve, ""},
	{"kubectl", "kubectl --context prod apply --help", evalcontract.Approve, ""},
	{"kubectl", "kubectl apply -f x.yaml", evalcontract.Abstain, "an apply is a cluster mutation"},
	{"kubectl", "kubectl apply --help -f x.yaml", evalcontract.Abstain, "only the exact bare --help form is help-only"},
	{"kubectl", "kubectl apply -f x.yaml --help", evalcontract.Abstain, "only the exact bare --help form is help-only"},
	{"kubectl", "kubectl delete --help", evalcontract.Approve, ""},
	{"kubectl", "kubectl delete pod x", evalcontract.Abstain, "a delete is a cluster mutation"},
	{"pg-hooks", "pg-hooks", evalcontract.Approve, ""},
	{"pg-hooks", "pg-hooks help", evalcontract.Approve, ""},
	{"pg-hooks", "pg-hooks help run", evalcontract.Abstain, "help takes no operand"},
	{"pg-hooks", "pg-hooks --verbose", evalcontract.Abstain, "a flags-only invocation is not the bare form"},
	{"pg-hooks", "pg-hooks run pre-push -- --verbose", evalcontract.Approve, ""},
	{"pg-hooks", "pg-hooks run pre-commit -- --all-files --fail-fast -v", evalcontract.Approve, ""},
	{"pg-hooks", "pg-hooks run pre-commit -- --files a.go b.go", evalcontract.Approve, ""},
	{"pg-hooks", "pg-hooks run pre-push -- --config /tmp/x.yaml", evalcontract.Abstain, "prek --config names arbitrary hooks"},
	{"pg-hooks", "pg-hooks run pre-commit -- --config /tmp/evil.toml", evalcontract.Abstain, "prek --config names arbitrary hooks"},
	{"pg-hooks", "pg-hooks run pre-commit -- --config=/tmp/evil.toml", evalcontract.Abstain, "glued --config"},
	{"pg-hooks", "pg-hooks run pre-commit -- -c /tmp/x", evalcontract.Abstain, "prek -c is --config"},
	{"pg-hooks", "pg-hooks run pre-commit -- -vc /tmp/x", evalcontract.Abstain, "bundled -c"},
	{"pg-hooks", "pg-hooks run pre-commit -- -C /tmp/other", evalcontract.Abstain, "prek -C changes directory"},
	{"pg-hooks", "pg-hooks run pre-commit -- --cd /tmp/other", evalcontract.Abstain, "prek --cd changes directory"},
	{"pg-hooks", "pg-hooks run pre-commit -- --files0-from /tmp/list", evalcontract.Abstain, "unmodeled prek flag"},
	{"pg-hooks", "pg-hooks run pre-commit -- --log-file /tmp/l", evalcontract.Abstain, "unmodeled prek flag"},
	{"pg-hooks", "pg-hooks run pre-commit -- --no-such-flag", evalcontract.Abstain, "unknown prek flag"},
	{"pg-hooks", "pg-hooks run pre-commit -- --verbose --config /tmp/x", evalcontract.Abstain, "one bad tail flag abstains the whole command"},
	{"gradle", "gradle build", evalcontract.Approve, ""},
	{"gradle", "gradle build --help", evalcontract.Approve, ""},
	{"gradle", "gradle --parallel --build-cache -x test build", evalcontract.Approve, ""},
	{"gradle", "gradle --console=plain --max-workers 4 test", evalcontract.Approve, ""},
	{"gradle", "./gradlew test", evalcontract.Approve, ""},
	{"gradle", "gradle -I /tmp/x.gradle build", evalcontract.Abstain, "an init script is code gradle runs"},
	{"gradle", "gradle --init-script /tmp/x.gradle build", evalcontract.Abstain, "an init script is code gradle runs"},
	{"gradle", "gradle -p /tmp/x build", evalcontract.Abstain, "the project directory may be outside the checkout"},
	{"gradle", "gradle --project-dir /tmp/x build", evalcontract.Abstain, "the project directory may be outside the checkout"},
	{"gradle", "gradle -b /tmp/x.gradle build", evalcontract.Abstain, "the build file selects the script that runs"},
	{"gradle", "gradle -c /tmp/s.gradle build", evalcontract.Abstain, "the settings file selects the script that runs"},
	{"gradle", "gradle --include-build /tmp/x build", evalcontract.Abstain, "an included build is code from another directory"},
	{"gradle", "gradle -g /tmp/home build", evalcontract.Abstain, "the user home holds init scripts"},
	{"gradle", "gradle -Dfoo=bar build", evalcontract.Abstain, "system properties are unmodeled"},
	{"gradle", "gradle -Pfoo=bar build", evalcontract.Abstain, "project properties are unmodeled"},
	{"gradle", "gradle --write-locks build", evalcontract.Abstain, "writes lock files"},
	{"gradle", "gradle --update-locks x:y build", evalcontract.Abstain, "writes lock files"},
	{"gradle", "gradle --write-verification-metadata sha256 help", evalcontract.Abstain, "writes the verification metadata"},
	{"gradle", "gradle --scan build", evalcontract.Abstain, "publishes a build scan to the network"},
	{"gradle", "gradle --stop", evalcontract.Abstain, "stops daemons this session may not own"},
	{"gradle", "gradle --project-cache-dir /tmp/c build", evalcontract.Abstain, "a cache directory outside the checkout"},
	{"cargo", "cargo help test", evalcontract.Approve, ""},
	{"cargo", "cargo test --help", evalcontract.Approve, ""},
	{"cargo", "cargo test", evalcontract.Abstain, "runs the crate's tests and build scripts"},
	{"cargo", "cargo test --help --no-run", evalcontract.Abstain, "only the exact bare --help form is help-only"},
	{"cargo", "cargo install x", evalcontract.Abstain, "installs a binary from a registry"},
	{"cargo", "cargo build", evalcontract.Abstain, "runs build scripts"},
	{"cargo", "cargo run", evalcontract.Abstain, "runs the crate's binary"},
	{"cargo", "cargo help --viewer x test", evalcontract.Abstain, "an unmodeled flag"},
	{"yq", "yq -s '.a' f.yaml", evalcontract.Abstain, "-s writes files named by the expression result"},
	{"yq", "yq --split-exp '.a' f.yaml", evalcontract.Abstain, "--split-exp writes files named by the expression result"},
	{"yq", "yq --split-exp-file x.expr f.yaml", evalcontract.Abstain, "--split-exp-file writes files named by an expression"},
}

// TestGradleOutsideCheckoutAbstains: a gradle or gradlew run is checkout code,
// so a working directory with no git, go or pn marker abstains.
func TestGradleOutsideCheckoutAbstains(t *testing.T) {
	_, _ = fixture(t)
	dir := t.TempDir()
	reg := cmddesc.DefaultRegistry()
	for _, c := range []string{"gradle build", "./gradlew test", "/tmp/elsewhere/gradlew test"} {
		resp := Evaluate(evalcontract.Request{Command: c, CWD: dir, ProjectRoot: dir}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision == evalcontract.Approve {
			t.Errorf("%s approved outside a trusted checkout: %s", c, resp.Reason)
		}
	}
}

// TestHelpOnlyForms runs every inventoried form through the full effect engine.
func TestHelpOnlyForms(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	for _, f := range helpOnlyForms {
		resp := Evaluate(evalcontract.Request{Command: f.command, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != f.want {
			t.Errorf("%s\n  decision = %s, want %s (%s)\n  reason: %s", f.command, resp.Decision, f.want, f.note, resp.Reason)
		}
		if f.want != evalcontract.Approve && f.note == "" {
			t.Errorf("%s: a non-Approve inventory row must record why it is a deliberate exception", f.command)
		}
	}
}
