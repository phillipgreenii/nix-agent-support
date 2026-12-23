package effectpolicy

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// infraForms inventories the docker, vault, kill and sqlite3 forms whose
// verdict the specs in internal/cmddesc/registry_infra.go decide. Each Abstain
// row records why it is a deliberate exception.
var infraForms = []pluginForm{
	// docker: read-only verbs approve.
	{"docker", "docker ps", evalcontract.Approve, ""},
	{"docker", "docker ps -a --format '{{.Names}}'", evalcontract.Approve, ""},
	{"docker", "docker images", evalcontract.Approve, ""},
	{"docker", "docker logs --tail 50 -t container1", evalcontract.Approve, ""},
	{"docker", "docker logs -f container1", evalcontract.Approve, ""},
	{"docker", "docker inspect --format '{{.State.Status}}' container1", evalcontract.Approve, ""},
	{"docker", "docker version", evalcontract.Approve, ""},
	{"docker", "docker info", evalcontract.Approve, ""},
	// docker: a flag that chooses another daemon, and every verb that changes or runs something, abstains.
	{"docker", "docker --context remote ps", evalcontract.Abstain, "which engine is addressed is an operator-local target class"},
	{"docker", "docker -H tcp://10.0.0.1:2375 ps", evalcontract.Abstain, "a host flag selects another engine"},
	{"docker", "docker ps --context remote", evalcontract.Abstain, "the context flag is not modeled"},
	{"docker", "docker run --rm img bats", evalcontract.Abstain, "runs code in a container: not positively permitted"},
	{"docker", "docker run --rm img rm -rf /", evalcontract.Abstain, "code run inside a container is not interpreted"},
	{"docker", "docker exec container1 bats", evalcontract.Abstain, "runs code in a container"},
	{"docker", "docker build -t img .", evalcontract.Abstain, "a build runs Dockerfile RUN steps"},
	{"docker", "docker start container1", evalcontract.Abstain, "starts a container this session may not own"},
	{"docker", "docker rm container1", evalcontract.Abstain, "removes a container this session may not own"},
	{"docker", "docker system prune -f", evalcontract.Abstain, "prune removes objects this session did not create"},
	// vault: metadata reads approve; secret values, tokens and writes do not.
	{"vault", "vault status", evalcontract.Approve, ""},
	{"vault", "vault version", evalcontract.Approve, ""},
	{"vault", "vault status -format=json", evalcontract.Approve, ""},
	{"vault", "vault kv list secret/", evalcontract.Approve, ""},
	{"vault", "vault auth list", evalcontract.Approve, ""},
	{"vault", "vault secrets list -detailed", evalcontract.Approve, ""},
	{"vault", "vault policy list", evalcontract.Approve, ""},
	{"vault", "vault policy read my-policy", evalcontract.Approve, ""},
	{"vault", "vault operator raft list-peers", evalcontract.Approve, ""},
	{"vault", "vault read secret/foo", evalcontract.Abstain, "returns a secret value into the session"},
	{"vault", "vault kv get secret/foo", evalcontract.Abstain, "returns a secret value into the session"},
	{"vault", "vault token lookup", evalcontract.Abstain, "prints the session token"},
	{"vault", "vault login", evalcontract.Abstain, "mints a credential"},
	{"vault", "vault write secret/foo x=1", evalcontract.Abstain, "a write"},
	{"vault", "vault kv put secret/foo x=1", evalcontract.Abstain, "a write"},
	{"vault", "vault status -address=https://vault.example", evalcontract.Abstain, "the address flag is not modeled: target class is operator-local"},
	{"vault", "vault kv metadata get secret/foo", evalcontract.Approve, ""},
	{"vault", "vault kv metadata get -mount=secret foo", evalcontract.Approve, ""},
	{"vault", "vault kv metadata get -format=json secret/foo", evalcontract.Approve, ""},
	{"vault", "timeout 10 vault kv metadata get secret/foo", evalcontract.Approve, ""},
	{"vault", "vault token lookup -accessor ACC", evalcontract.Approve, ""},
	{"vault", "vault token lookup -accessor -format=json ACC", evalcontract.Approve, ""},
	{"vault", "vault kv metadata put secret/foo max_versions=3", evalcontract.Abstain, "a write"},
	{"vault", "vault kv metadata patch secret/foo max_versions=3", evalcontract.Abstain, "a write"},
	{"vault", "vault kv metadata delete secret/foo", evalcontract.Abstain, "a write"},
	{"vault", "vault kv destroy -versions=1 secret/foo", evalcontract.Abstain, "a write"},
	{"vault", "vault kv metadata get -address=https://vault.example secret/foo", evalcontract.Abstain, "the address flag is not modeled"},
	{"vault", "VAULT_ADDR=https://vault.example vault kv metadata get secret/foo", evalcontract.Abstain, "VAULT_ADDR would send the token to another host"},
	{"vault", "vault token lookup -format=json", evalcontract.Abstain, "no -accessor: prints the session token"},
	{"vault", "vault token lookup hvs.XXXX", evalcontract.Abstain, "a positional token, no -accessor"},
	{"vault", "vault token lookup -accessor -address=https://vault.example ACC", evalcontract.Abstain, "the address flag is not modeled"},
	{"vault", "vault token lookup -accessor ACC extra", evalcontract.Abstain, "more than one positional"},
	// kill: only the null signal and the signal listing.
	{"kill", "kill -0 1234", evalcontract.Approve, ""},
	{"kill", "kill -0 1234 5678", evalcontract.Approve, ""},
	{"kill", "kill -0 $PID", evalcontract.Abstain, "engine-level: a runtime expansion in a positional slot (owned by the effect-paths packet), not a kill spec gap"},
	{"kill", "kill -0 -- -1", evalcontract.Approve, "null signal even to a process group"},
	{"kill", "kill -l", evalcontract.Approve, ""},
	{"kill", "kill 1234", evalcontract.Abstain, "SIGTERM to a pid this session may not own"},
	{"kill", "kill -9 1234", evalcontract.Abstain, "a real signal"},
	{"kill", "kill -TERM 1234", evalcontract.Abstain, "a real signal"},
	{"kill", "kill -0 -9 1234", evalcontract.Abstain, "a second signal flag disqualifies the probe"},
	{"kill", "kill -s 0 1234", evalcontract.Abstain, "the -s spelling is not modeled"},
	// sqlite3: only the informational flags; any SQL still abstains.
	{"sqlite3", "sqlite3 -version", evalcontract.Approve, ""},
	{"sqlite3", "sqlite3 -readonly /tmp/x.db 'SELECT 1'", evalcontract.Abstain, "SQL text is unmodeled: SELECT can call writefile()/load_extension"},
	{"sqlite3", "sqlite3 /tmp/x.db .schema", evalcontract.Abstain, "dot-commands include .shell and .system"},
}

// TestInfraForms runs every inventoried form through the full effect engine.
func TestInfraForms(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	for _, f := range infraForms {
		resp := Evaluate(evalcontract.Request{Command: f.command, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != f.want {
			t.Errorf("%s\n  decision = %s, want %s (%s)\n  reason: %s", f.command, resp.Decision, f.want, f.note, resp.Reason)
		}
		if f.want != evalcontract.Approve && f.note == "" {
			t.Errorf("%s: a non-Approve inventory row must record why it is a deliberate exception", f.command)
		}
	}
}
