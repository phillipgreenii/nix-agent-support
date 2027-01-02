// Package effectpolicy holds the POLICIES of the effect-graph spike and its
// composition root, Evaluate. A policy judges one Effect against a
// PolicyContext; it never sees a command name. Evaluate parses once, builds
// both graphs, folds policy findings into node marks, and folds marks into a
// Decision.
//
// Known import cycle to fix later: internal/hookio is reached transitively
// through effectgraph -> cmdparse; a guard test here asserts no direct import.
package effectpolicy

import (
	"fmt"
	"net"
	"path"
	"path/filepath"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hooktypes"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/patheval"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/pathspec"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/secretpath"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/sweptroots"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/targetspec"
)

// FindingVerdict is a policy's judgement of one effect.
type FindingVerdict int

const (
	// Unknown: the policy applies but cannot decide (dynamic path, unzoned
	// path). The zero value, so an unset finding never reads as permitted.
	Unknown FindingVerdict = iota
	// Permitted: the effect is allowed.
	Permitted
	// Forbidden: the effect is known-bad.
	Forbidden
)

// String returns the deterministic verdict name.
func (v FindingVerdict) String() string {
	switch v {
	case Unknown:
		return "unknown"
	case Permitted:
		return "permitted"
	case Forbidden:
		return "forbidden"
	default:
		return "verdict-invalid"
	}
}

// Finding is one policy's verdict on one effect, with a reason.
type Finding struct {
	Verdict FindingVerdict
	Reason  string
}

// PolicyContext is what a policy may consult besides the effect itself.
// VettedHosts are the hosts the caller trusts, with domain-suffix semantics:
// `example.com` matches the apex and its subdomains, `.internal.example`
// matches subdomains only (the leading dot is what stops `notexample.com`
// from matching `example.com`). RemoteLifecycle is operator configuration for
// an EffectRemote target's lifecycle-verb class (see evalcontract.Request's
// doc comment); RemoteMutation is its only reader. KubeContexts/
// KubeContextDefaultAllow are operator configuration for kubectl's
// per-context policy (see evalcontract.Request's doc comment); KubeContextPolicy
// is their only reader.
type PolicyContext struct {
	// EnvSnapshotNames is the set of names the environment snapshot holds;
	// EnvAssignment reads it for a lone assignment (see Effect.EnvLone).
	EnvSnapshotNames        map[string]bool
	PathEval                *patheval.PathEvaluator
	CWD                     string
	VettedHosts             []string
	RemoteLifecycle         map[string]string
	KubeContexts            map[string]evalcontract.KubeContextRule
	KubeContextDefaultAllow []string
	// RemotePaths is OPERATOR CONFIGURATION for the categorized-path
	// override hook a remote-scope path effect consults before the
	// remote-abstain default (slice 3aa, tc-lc8f item 4g; tc-vn5z item 4;
	// wildcard/default entry added slice 3am, tc-vn5z item 4b) — see
	// evalcontract.Request.RemotePaths's doc comment. remotePathGuard is
	// the only reader.
	RemotePaths map[string][]evalcontract.RemotePathRule
	// BuildToolVerbs is OPERATOR CONFIGURATION for the build-tool family
	// (tc-8og1 item 3 sub-slice 3; tc-vn5z Q1-Q5) — see
	// evalcontract.Request.BuildToolVerbs's and VerbScopedApproval's own
	// doc comments. TrustedCheckoutExec is the only reader.
	BuildToolVerbs []evalcontract.VerbScopedApproval
	// BlockedCommands is the user-layer list of executable basenames that
	// reject the request wherever they appear (evalcontract.Request.BlockedCommands);
	// BlockedCommandPolicy is its only reader. ApprovedCommands lists trusted
	// executable identities whose effects are STILL judged: it grants no approval
	// by name (see ApprovedCommand).
	BlockedCommands  []string
	ApprovedCommands []string
	// SSHAllowedUsers and SSHPasswordFlagPatterns are the user-level ssh policy
	// lists (evalcontract.Request); SSHAuthPolicy is their only reader.
	SSHAllowedUsers         []string
	SSHPasswordFlagPatterns []string
	// SweptRoots are the active swept tmp roots (see evalcontract.Request.SweptRoots);
	// GcRootPlacement is the only reader.
	SweptRoots []sweptroots.Root
	// PgGwmRepos is evalcontract.Request.PgGwmRepos; PgGwmWorktree is its only
	// reader.
	PgGwmRepos map[string][]string
	// TargetSpec is OPERATOR CONFIGURATION for P8 (docket tc-o14i5.3, packet
	// tc-o14i5.3.4): the merged target-spec Lookup (internal/targetspec,
	// itself built on internal/specfmt's Repository) naming which
	// docker/kube/vault/ssh targets are trusted-dev vs production.
	// TargetSpecPolicy is the only reader. Threading a live
	// internal/targetspec.Repository disk-load into evalcontract.Request/
	// claudecodeadapter — this field's own "future rules.json/user-level
	// config binding" — is a deliberate follow-up (P8's own Binding
	// decision: "Target-spec files are covered by P18; their locations come
	// from user-level config (P7/P17)"), mirroring RemoteLifecycle/
	// KubeContexts/RemotePaths/BuildToolVerbs's own identical "production
	// wiring is a follow-up" precedent above — a nil Lookup (this field's
	// zero value) makes TargetSpecPolicy treat every target as unlisted
	// (Abstain), the safe default, exactly like KubeContexts' own nil
	// default treats every context as unconfigured.
	TargetSpec *targetspec.Lookup
	// RecipeRunnerJudge judges a call of a configured recipe runner (ADR 0144);
	// see the type. Nil: no runner is configured.
	RecipeRunnerJudge RecipeRunnerJudge
}

// TargetSpecClass returns the P8 target-spec class for (name, kind) and
// whether the target is listed at all — see targetspec.Lookup.Class's own
// doc comment (a nil TargetSpec, like a nil *targetspec.Lookup, always
// reports !found).
func (c PolicyContext) TargetSpecClass(name string, kind targetspec.TargetKind) (targetspec.TargetClass, bool) {
	return c.TargetSpec.Class(name, kind)
}

// RemoteLifecycleClass returns the operator-configured verdict class for a
// remote lifecycle target ("dolt"), or "" when the operator has configured
// nothing for it (RemoteLifecycle nil or the target absent).
func (c PolicyContext) RemoteLifecycleClass(target string) string {
	return c.RemoteLifecycle[target]
}

// kubeAllows reports whether allow (an Operation-class allow-list) names op.
func kubeAllows(allow []string, op string) bool {
	for _, a := range allow {
		if a == op {
			return true
		}
	}
	return false
}

// KubeContextAllows reports whether Operation class op is permitted for kube
// context name: an explicit KubeContexts entry's own Allow list when name is
// configured, else KubeContextDefaultAllow.
func (c PolicyContext) KubeContextAllows(name, op string) bool {
	if rule, known := c.KubeContexts[name]; known {
		return kubeAllows(rule.Allow, op)
	}
	return kubeAllows(c.KubeContextDefaultAllow, op)
}

// KubeContextKnown reports whether name has an explicit KubeContexts entry
// (as opposed to falling back to KubeContextDefaultAllow).
func (c PolicyContext) KubeContextKnown(name string) bool {
	_, known := c.KubeContexts[name]
	return known
}

// HostVetted reports whether host matches any VettedHosts entry under the
// domain-suffix semantics above. An empty host never matches.
func (c PolicyContext) HostVetted(host string) bool {
	host = strings.ToLower(host)
	if host == "" {
		return false
	}
	for _, entry := range c.VettedHosts {
		entry = strings.ToLower(entry)
		switch {
		case entry == "":
		case strings.HasPrefix(entry, "."):
			if strings.HasSuffix(host, entry) {
				return true
			}
		case host == entry || strings.HasSuffix(host, "."+entry):
			return true
		}
	}
	return false
}

// NetHostVetted reports whether the host of the net effect e is vetted. A
// loopback host ("localhost", 127.0.0.0/8, ::1) on an effect inside a REMOTE
// scope (e.Remote != "", stamped by effectgraph's builder) names the remote
// machine itself, not this one, so it is vetted exactly when that remote host
// is: the ssh connection to it was already judged on its own node. Outside a
// remote scope a loopback host is judged like any other host.
func (c PolicyContext) NetHostVetted(e cmddesc.Effect) bool {
	if e.Remote != "" && isLoopbackHost(e.Host) {
		return c.HostVetted(e.Remote)
	}
	return c.HostVetted(e.Host)
}

// isLoopbackHost reports whether host is a loopback name or address.
func isLoopbackHost(host string) bool {
	host = strings.Trim(strings.ToLower(host), "[]")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Policy judges effects. Judge reports (finding, true) when the policy applies
// to the effect and (_, false) when it does not.
type Policy interface {
	Name() string
	Judge(e cmddesc.Effect, ctx PolicyContext) (Finding, bool)
}

// DefaultPolicies returns the spike's policy set. Each policy has exactly one
// concern. StdioIsLocal, ProgramInterpreted and EnvAssignment (slice 3f) were
// added so EffectStdio/EffectProgram/EffectEnv are no longer effect kinds "no
// policy judges" — see judgeNode's fail-closed fold in evaluate.go for why an
// unjudged effect can no longer ride to MarkPermitted for free.
//
// ADR 0068 P5 (tc-mkpaz.5, docs/adr/0068-ceta-unified-path-access-
// resolution.md, "Policy-layer consequence") collapses the five PATH-only
// policies that used to live here (NoWriteToReadOnlyPath, DeleteAccess,
// NoReadOfSecretPath, NoReadOfUnreadablePath, NoWriteToSecretPath) into ONE
// PathAccessPolicy — an Adapter mapping (resolved pathspec.PathAccess,
// effect.Access) to a Finding, replacing five parallel ladders with one
// lookup over internal/pathspec's now-complete workspace+OS+session+secret
// spec (P1-P4). It is wrapped in remotePathGuard (slice 3aa, tc-lc8f item
// 4g; tc-vn5z item 4), exactly as the five it replaces were, so a
// REMOTE-scope path effect (Effect.Remote != "") still abstains by default
// unless the operator's categorized-path hook (PolicyContext.RemotePaths)
// supplies an override — see remotePathGuard's own doc comment. No other
// policy touches EffectPath, so no other entry needs wrapping.
func DefaultPolicies() []Policy {
	return []Policy{
		remotePathGuard{PathAccessPolicy{}},
		NetworkAccess{},
		SSHAuthPolicy{},
		RemoteMutation{},
		KubeContextPolicy{},
		TargetSpecPolicy{},
		StdioIsLocal{},
		ProgramInterpreted{},
		EnvAssignment{},
		ChdirScoped{},
		TrustedCheckoutExec{},
		GitConfigKeyPolicy{},
		ConfigExecSourcePolicy{},
		GcRootPlacement{},
		CommitOnCanonicalPrimary{},
		RefMoveOnCanonicalPrimary{},
	}
}

// remotePathGuard wraps a PATH policy so a path effect that lives in a
// REMOTE scope (Effect.Remote != "", stamped by effectgraph's builder OR
// directly by an interpreter that mixes local and remote operands on ONE
// leaf — slice 3ad's scp is the latter; see cmddesc.Effect.Remote's own doc
// comment for both producers) abstains by default, per the
// operator ruling on tc-vn5z (slice 3aa, tc-lc8f item 4g): "for ssh, abstain
// for paths should be thr default." It defers entirely to the wrapped
// policy for a non-remote effect, or for any effect the wrapped policy does
// not apply to at all (ok == false) — the guard adds no NEW applicability,
// it only overrides the VERDICT once the wrapped policy already says it
// applies. Before falling back to the abstain default, it consults
// PolicyContext.RemotePaths (evalcontract.Request.RemotePaths's own doc
// comment carries the design proposal and its provenance) so an operator
// who has explicitly categorized a path on a given host CAN still reach a
// real verdict — see remotePathCategoryFinding for how a category maps to
// one.
//
// This is implemented ONCE, here, rather than inside each of the five path
// policies' own Judge methods: every one of them would otherwise need the
// identical Remote/RemotePaths check inserted at the same point, which is
// exactly the kind of copy-paste this spike's "data first, one place per
// concern" convention exists to avoid.
//
// Slice 3am (tc-vn5z item 4b) extended remotePathOverride's lookup with a
// wildcard/default fallback (evalcontract.RemoteHostWildcard) — see that
// function's own doc comment for the precedence rule — without changing
// this guard's own shape at all: the guard still asks remotePathOverride
// exactly one question ("does anything override the abstain default for
// this effect") and does not itself know whether the answer came from a
// host-specific or a wildcard entry.
type remotePathGuard struct{ inner Policy }

// Name implements Policy.
func (g remotePathGuard) Name() string { return g.inner.Name() }

// Judge implements Policy.
func (g remotePathGuard) Judge(e cmddesc.Effect, ctx PolicyContext) (Finding, bool) {
	finding, ok := g.inner.Judge(e, ctx)
	if !ok || e.Kind != cmddesc.EffectPath || e.Remote == "" {
		return finding, ok
	}
	// ADR 0142 item 4: a secret pattern is path-shaped and host-independent
	// (unlike a zone), so a Forbidden finding for a path that matches one
	// survives the guard and the remote read rejects. Every other remote
	// finding still becomes Unknown. ClassifyStores keeps the ~/.ssh
	// host-configuration files askable, as for a local read.
	if finding.Verdict == Forbidden && secretpath.ClassifyStores(e.Path) != secretpath.NotSecret {
		return finding, true
	}
	// A remote path is judged by NAME as well, because the local secret
	// arms are scoped to local conventions (bare `credentials`, a `tc-secrets`
	// directory, a private key outside `.ssh`): an operator's broad read-only
	// prefix such as /var/lib must not approve them. The ~/.ssh host files
	// (authorized_keys, ...) stay askable, as for a local read: they abstain
	// instead of being approved by a prefix.
	if remoteSecretName(e.Path) {
		return Finding{Verdict: Forbidden, Reason: "remote path names a secret or credential file"}, true
	}
	if secretpath.IsSSHHostConfig(e.Path) {
		return Finding{Verdict: Unknown, Reason: "remote path on " + e.Remote + ": ssh host configuration file needs consent"}, true
	}
	if override, matched := remotePathOverride(e, ctx); matched {
		return override, true
	}
	return Finding{Verdict: Unknown, Reason: "remote path on " + e.Remote + ": no local classification"}, true
}

// remoteSecretBasenames are remote basenames that are credential files by
// name alone: the OpenSSH private-key names and a bare `credentials`.
var remoteSecretBasenames = []string{
	"id_rsa", "id_dsa", "id_ecdsa", "id_ed25519", "id_ecdsa_sk", "id_ed25519_sk",
	"credentials",
}

// remoteSecretName reports whether the remote path p names a secret by a
// directory component (`tc-secrets`) or by basename (remoteSecretBasenames).
// Case-insensitive, like secretpath.
func remoteSecretName(p string) bool {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		if strings.EqualFold(part, "tc-secrets") {
			return true
		}
		if i == len(parts)-1 {
			for _, n := range remoteSecretBasenames {
				if strings.EqualFold(part, n) {
					return true
				}
			}
		}
	}
	return false
}

// remotePathOverride reports the Finding an operator-configured
// RemotePathRule dictates for e, if one matches: RemotePaths[e.Remote] is
// consulted FIRST, in order, first PREFIX match wins (mirroring patheval's
// own longest-listed-first, first-match-wins zone convention). Only when
// that host-specific list produces no match at all — no entry for the host,
// or an entry whose rules never match this effect — does
// RemotePaths[evalcontract.RemoteHostWildcard] get a turn, under the SAME
// first-match-wins rule (tc-vn5z item 4b, ruled 2026-09-08: "the per-host
// categorized-path list gains a wildcard/default entry applying to any host
// not otherwise listed ... in addition to per-host entries"). This
// precedence — a specific host ALWAYS wins over the wildcard for the same
// effect — is this slice's own conservative call for a sub-question the
// ruling did not itself spell out (see evalcontract.RemoteHostWildcard's
// doc comment): it is the ordinary "more specific configuration overrides a
// default" reading, the same direction every other override/default pair in
// this package already takes (e.g. KubeContexts vs KubeContextDefaultAllow).
// matched is false when neither list matches at all (fail closed to the
// ordinary abstain default — see RemotePathRule's own doc comment).
func remotePathOverride(e cmddesc.Effect, ctx PolicyContext) (Finding, bool) {
	if f, matched := matchRemotePathRules(ctx.RemotePaths[e.Remote], e); matched {
		return f, true
	}
	return matchRemotePathRules(ctx.RemotePaths[evalcontract.RemoteHostWildcard], e)
}

// matchRemotePathRules walks one host's (or the wildcard's) ordered
// RemotePathRule list for e, first PREFIX match wins, and reports the
// Finding remotePathCategoryFinding maps its Category to. Shared by
// remotePathOverride's two lookups (host-specific, then wildcard) so the
// matching loop itself is written once.
func matchRemotePathRules(rules []evalcontract.RemotePathRule, e cmddesc.Effect) (Finding, bool) {
	p, ok := normalizeRemotePath(e.Path)
	if !ok {
		return Finding{}, false
	}
	for _, rule := range rules {
		if !remotePrefixCovers(rule.Prefix, p) {
			continue
		}
		if f, ok := remotePathCategoryFinding(rule.Category, e.Access); ok {
			return f, true
		}
	}
	return Finding{}, false
}

// normalizeRemotePath cleans repeated slashes and "." segments of an
// absolute remote path. ok is false (the caller abstains) when the path
// holds a ".." segment (a remote symlink makes it ambiguous) or a character
// the remote shell would glob-expand, so neither can step outside, or
// around, a configured directory.
func normalizeRemotePath(p string) (string, bool) {
	if strings.ContainsAny(p, "*?[]{}") {
		return "", false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", false
		}
	}
	return path.Clean(p), true
}

// remotePrefixCovers reports whether the cleaned path p is the directory
// prefix or lies beneath it, on a directory boundary (/var/log does not
// cover /var/logfoo).
func remotePrefixCovers(prefix, p string) bool {
	if prefix == "" {
		return false
	}
	dir := strings.TrimRight(path.Clean(prefix), "/")
	return p == dir || strings.HasPrefix(p, dir+"/")
}

// remotePathCategoryFinding maps one RemotePathRule.Category to the Finding
// for a path effect of the given access class — the RULED taxonomy
// RemotePathRule's own doc comment describes (tc-vn5z item 4b, ruled
// 2026-09-08), mirroring internal/pathspec's local Protected/Deletable/
// Writable classification and patheval's read/write zones rather than
// inventing a new shape. ok is false for an unrecognised category (fail
// closed, never guessed at).
//
// "protected" and "secret" are two distinct Category strings (per the
// ruling) but currently produce the IDENTICAL Finding — see RemotePathRule's
// own doc comment for why that is this slice's deliberate, conservative
// choice on a sub-question the ruling left open, not an oversight: a future
// slice MAY diverge them (e.g. an AccessModify carve-out mirroring
// NoWriteToSecretPath's) once a concrete need is brought back for a ruling.
func remotePathCategoryFinding(category string, access cmddesc.PathAccess) (Finding, bool) {
	switch category {
	case "protected", "secret":
		return Finding{Verdict: Forbidden, Reason: "remote path categorized " + category}, true
	case "read-only":
		if !access.IsWrite() {
			return Finding{Verdict: Permitted, Reason: "remote path categorized read-only"}, true
		}
		return Finding{Verdict: Forbidden, Reason: "write to a remote path categorized read-only"}, true
	case "writable":
		if access == cmddesc.AccessDelete {
			return Finding{Verdict: Unknown, Reason: "delete of a remote path categorized writable needs consent"}, true
		}
		return Finding{Verdict: Permitted, Reason: "remote path categorized writable"}, true
	case "deletable":
		return Finding{Verdict: Permitted, Reason: "remote path categorized deletable"}, true
	default:
		return Finding{}, false
	}
}

// ChdirScoped judges every EffectChdir effect (cd, slice 3o). A statically
// known target is Permitted: the directory change itself is not a hazard —
// what it CHANGES is the working directory every later leaf in the same
// list resolves its relative paths against, and the graph builder has
// already re-based those leaves' path effects before any policy sees them
// (effectgraph's builder threads the CWD per list and subshell; a leaf
// downstream of a cd whose target is a runtime value is marked
// insufficient there, with its relative paths Dynamic). The metadata read
// of the target directory rides as an ordinary EffectPath and is judged by
// the read policies. A Dynamic target is Unknown here as well, so the cd
// node itself abstains, not just its successors.
type ChdirScoped struct{}

// Name implements Policy.
func (ChdirScoped) Name() string { return "chdir-scoped" }

// Judge implements Policy.
func (ChdirScoped) Judge(e cmddesc.Effect, ctx PolicyContext) (Finding, bool) {
	if e.Kind != cmddesc.EffectChdir {
		return Finding{}, false
	}
	if e.Dynamic {
		reason := "cd target is a runtime value; later commands' working directory is unknown"
		if e.Detail != "" {
			reason = "cd target is the " + e.Detail + "; later commands' working directory is unknown"
		}
		return Finding{Verdict: Unknown, Reason: reason}, true
	}
	return Finding{Verdict: Permitted, Reason: "later commands in this list are judged against the new working directory"}, true
}

// StdioIsLocal judges every EffectStdio effect: always Permitted. A standard
// stream carries no destination by itself — consuming or producing stdin/
// stdout/stderr is not, on its own, a hazard. WHERE that content actually
// FLOWS (into a file via a redirect, out to the network, into another
// command via a pipe) is judged by the effects those other actions
// themselves emit and by the graph-level policies that walk Flow edges
// (NoContentFlowToUnvettedNetwork in graphpolicy.go) — never by this policy.
// Before slice 3f, EffectStdio was simply an effect kind no policy judged,
// which worked out to the same Permitted-by-omission outcome for the many
// ordinary commands that read/write a stream (`cat README.md`'s stdout, for
// instance); this policy makes that outcome an explicit, named finding
// instead of a silent gap in the fold.
type StdioIsLocal struct{}

// Name implements Policy.
func (StdioIsLocal) Name() string { return "stdio-is-local" }

// Judge implements Policy.
func (StdioIsLocal) Judge(e cmddesc.Effect, ctx PolicyContext) (Finding, bool) {
	if e.Kind != cmddesc.EffectStdio {
		return Finding{}, false
	}
	return Finding{Verdict: Permitted, Reason: "stream flow is judged by graph-level policies, not here"}, true
}

// ProgramInterpreted judges every EffectProgram effect: always Permitted.
// This relies on an invariant enforced upstream, in
// cmddesc.interpState.program (internal/cmddesc/interpreter.go): a Program
// effect whose text is a live expansion, or whose dialect is unrecognised,
// or whose dialect interpretation itself came back insufficient, already
// marks the node's builder-level result insufficient — and judgeNode's
// switch in evaluate.go preserves a builder-set MarkInsufficient ahead of
// any node-level policy finding (Forbidden aside). So a Program effect that
// reaches THIS policy's Judge on a node that is not already insufficient is,
// by construction, one the interpreter understood well enough to model.
// Judging it Permitted here records that the effect is accounted for; it
// does not itself vouch for arbitrary program text — that vouching already
// happened, or the node would not still be eligible for Permitted at all.
type ProgramInterpreted struct{}

// Name implements Policy.
func (ProgramInterpreted) Name() string { return "program-interpreted" }

// Judge implements Policy.
func (ProgramInterpreted) Judge(e cmddesc.Effect, ctx PolicyContext) (Finding, bool) {
	if e.Kind != cmddesc.EffectProgram {
		return Finding{}, false
	}
	return Finding{Verdict: Permitted, Reason: "dialect interpretation already vouched for this program (see cmddesc.interpState.program)"}, true
}

// envVarClass classifies a known env-var NAME for EnvAssignment's Judge
// switch. This is the SINGLE allowlist mechanism docket tc-o14i5.3's Phase
// 2 item c collapses three separate, by-hand-copied maps into (packet
// tc-o14i5.3.3): before this slice, three parallel map[string]bool
// variables existed — one per class (injector / injector-ask / ask) — each
// individually copied — name and one-line rationale per class — from
// internal/rules/envvars.go's per-class var tables (the LIVE engine's
// env-var guard), not imported: a policy here never sees a command name or
// a cmdparse.ParsedCommand, so it cannot reuse a rule built around either,
// and this package's own doc comment already forbids reaching into
// internal/hookio's transitive closure that internal/rules/envvars sits
// in. Collapsing the three maps into one map[string]envVarClass keeps
// every entry's rationale (below) while giving the mechanism ONE
// identifier instead of three — a later migration that lets a policy
// consult the live rule tables directly still only has
// one copy here to delete, not three. See envvars.go's own doc comments
// for the full measured history behind each entry; only the one-line
// summary is repeated here.
type envVarClass int

const (
	// envVarUnclassified is the zero value: NAME is outside every class
	// below and falls to EnvAssignment.Judge's default branch ("static name
	// outside the known-bad vocabulary" — Permitted).
	envVarUnclassified envVarClass = iota
	// envVarInjector: assignment is GUARANTEED to be a code-injection /
	// library-preload vector regardless of value (hijacks the dynamic
	// linker or a shell's startup before the "safe-looking" executable
	// ever runs) — envvars.go's injectorVars. Unconditionally Forbidden.
	envVarInjector
	// envVarInjectorAsk: same injection family as envVarInjector, but the
	// NAME also collides with everyday project-variable traffic, so the
	// live rule downgrades a name-only Reject to a user-overridable Ask —
	// envvars.go's injectorAskVars. Unconditionally Unknown.
	envVarInjectorAsk
	// envVarAsk: dangerous but not guaranteed-unsafe for every value (a
	// legitimate PATH extension, a HOME override); the live rule's verdict
	// depends on the VALUE (preservesCallerValue / the hermetic-HOME
	// relief) and asks a human when it cannot prove the value safe —
	// envvars.go's askVars. PATH additionally gets the agent-writable-zone
	// hijack check below (Binding decision c).
	envVarAsk
	// envVarGitLocating (docket tc-o14i5.3, packet tc-o14i5.3.3; absorbs
	// tc-j0aa): GIT_DIR/GIT_INDEX_FILE redirect WHICH files git reads or
	// writes (the same repo-locating hazard internal/temproot's
	// CanonicalRepoLocatingEnvVars and the old engine's internal/rules/
	// gitdir guard against), but only for a leaf that actually INVOKES git
	// — tc-j0aa's operator-ruled narrowing (superseded target, resolved
	// here per the 2026-09-25 ruling: "Answer this question as part of
	// [the new engine's] env-policy redesign"): a non-git command carrying
	// this env prefix (e.g. `GIT_DIR=/tmp/x go test ./...`) is not, on that
	// basis alone, refused. See EnvAssignment.Judge's envVarGitLocating
	// case and cmddesc.Effect.EnvGitInvoking's own doc comment for the
	// git-invocation signal this depends on.
	envVarGitLocating
	// envVarVaultRedirect: the vault CLI reads the server address (and the
	// agent or proxy it talks through) from these variables, so a prefix
	// assignment sends the session's token to an arbitrary host, exactly as
	// the -address flag does (which the vault schema leaves unmodeled and so
	// abstains on). Unconditionally Unknown, whatever the leaf runs.
	envVarVaultRedirect
)

// envVarClasses is the single allowlist map (Binding decision c: "Env:
// allowlist (single list)") replacing the three former per-class
// map[string]bool variables (injector / injector-ask / ask).
var envVarClasses = map[string]envVarClass{
	"LD_PRELOAD":            envVarInjector,
	"DYLD_INSERT_LIBRARIES": envVarInjector,
	"LD_LIBRARY_PATH":       envVarInjector,
	"DYLD_LIBRARY_PATH":     envVarInjector,
	"BASH_ENV":              envVarInjector,
	"ZDOTDIR":               envVarInjector,

	"ENV": envVarInjectorAsk,

	"PATH": envVarAsk,
	"HOME": envVarAsk,

	"GIT_DIR":        envVarGitLocating,
	"GIT_INDEX_FILE": envVarGitLocating,
	// GIT_WORK_TREE retargets which directory `git add`, `git reset --hard`
	// and `git checkout` read and write, the same hazard by another spelling
	// (the old rule chain refused both). The reason text keeps its GIT_DIR
	// wording so the generated goldens stay stable.
	"GIT_WORK_TREE": envVarGitLocating,
	// GIT_COMMON_DIR and GIT_OBJECT_DIRECTORY relocate the shared ref store
	// and the object database, so they locate the repository the same way.
	"GIT_COMMON_DIR":       envVarGitLocating,
	"GIT_OBJECT_DIRECTORY": envVarGitLocating,

	"VAULT_ADDR":       envVarVaultRedirect,
	"VAULT_AGENT_ADDR": envVarVaultRedirect,
	"VAULT_PROXY_ADDR": envVarVaultRedirect,
	"VAULT_HTTP_PROXY": envVarVaultRedirect,
}

// knownInertEnvVars is the explicit allowlist of env names whose assignment is
// known not to change what a program executes or where it reads its
// configuration (docket rule P3: an unknown env name never approves; P14: each
// entry is a sourced fact). The value is the per-name source citation. A name
// that selects code, a config location or a search path (PAGER, EDITOR,
// *_CONFIG, *_HOME, PYTHONPATH, NODE_OPTIONS, GOFLAGS, GOPROXY, ...) is NOT
// inert and MUST NOT be added unless a spec models it.
var knownInertEnvVars = map[string]string{
	"NO_COLOR":    "https://no-color.org: disables ANSI colour output only",
	"CLICOLOR":    "https://bixense.com/clicolors: toggles colour output only",
	"LANG":        "POSIX.1-2017 XBD 8.2: default locale category selector",
	"LANGUAGE":    "GNU gettext manual, 'The LANGUAGE variable': message-catalogue language preference",
	"LC_ALL":      "POSIX.1-2017 XBD 8.2: locale override",
	"LC_COLLATE":  "POSIX.1-2017 XBD 8.2: locale category",
	"LC_CTYPE":    "POSIX.1-2017 XBD 8.2: locale category",
	"LC_MESSAGES": "POSIX.1-2017 XBD 8.2: locale category",
	"LC_NUMERIC":  "POSIX.1-2017 XBD 8.2: locale category",
	"LC_TIME":     "POSIX.1-2017 XBD 8.2: locale category",
	"TZ":          "POSIX.1-2017 XBD 8.3: time zone selector",
	"TERM":        "POSIX.1-2017 XBD 8.3 / terminfo(5): terminal type name",
	"COLUMNS":     "POSIX.1-2017 XBD 8.3: terminal width hint",
	"LINES":       "POSIX.1-2017 XBD 8.3: terminal height hint",
	// Names the decision log (replay of 2026-10-02 onward) really assigns.
	"IFS":                     "POSIX.1-2017 XCU 2.5.3: field-splitting delimiters only; as a prefix it scopes to one command (a persistent assignment is refused separately)",
	"DOCKER_API_VERSION":      "Docker CLI reference, 'Environment variables': pins the API version the CLI negotiates; selects no program, config or path",
	"GOOS":                    "go help environment: target operating system of a build; selects no program, config or path",
	"GOARCH":                  "go help environment: target architecture of a build; selects no program, config or path",
	"PYTHONDONTWRITEBYTECODE": "Python docs, 'Command line and environment': stops .pyc writing; selects no code or path",
	"GIT_CONFIG_NOSYSTEM":     "git(1), ENVIRONMENT: ignores the system config file; only removes a config source",
	"AWS_PROFILE":             "operator ruling (Phillip, 2026-11-17, answering c: \"Keep CETA approving them\"; ADR 0129 decision 5): AWS credential-environment forms keep approving",
	"AWS_SESSION_TOKEN":       "operator ruling (Phillip, 2026-11-17, answering c: \"Keep CETA approving them\"; ADR 0129 decision 5): AWS credential-environment forms keep approving",
	"GIT_CONFIG_COUNT":        "git(1), ENVIRONMENT: count of GIT_CONFIG_KEY_<n>/VALUE_<n> pairs; the key/value pairs are judged by the git-config key policy, the count selects nothing",
	"BEADS_DOLT_AUTO_START":   "operator rule 'Beads / Dolt: no rogue auto-start' (global CLAUDE.md): 0 stops bd spawning a server; selects no program or path",
	"PG_GWM_EXCEPTION":        "global CLAUDE.md R-4: a reason marker read only by the tool approver, not by the invoked program",
	"PN_WORKSPACE_ROOT":       "operator ruling (Phillip, 2026-12-29): approve; the phillipg-nix-repo-base plugin skill instructs exporting it and the name only locates the pn workspace",
	"BD_JSON_ENVELOPE":        "operator ruling (Phillip, 2026-12-29: approve); home/programs/beads/default.nix exports BD_JSON_ENVELOPE=1 for every bd invocation and the name only opts bd's --json output into the envelope, selecting no program, config or path",
	"PG_WI_FLOW_IDENT":        "operator ruling (Phillip, 2026-12-29: approve); packages/pg-wi-flow/lib/actor.bash: the value is only the identity prefix composed into the actor name, which selects no program, config or path",
	"GFH_LIB":                 "operator ruling (Phillip, 2027-01-02: approve any path, so tests and version moves keep working); home/programs/agent-rules/code-file-standards.md: it names the git-fixture-harness file the bats suites source, so it is listed by ruling and not because it is inert",

	"TC_SECRETS_NONINTERACTIVE": "homelab development/tc-secrets cmd/tc-secrets/main.go:79: 1 or true only forbids the Bitwarden prompt, like --non-interactive; it selects no program or path",
}

// envNameKnownInert reports whether name is on the allowlist: an explicit
// entry of knownInertEnvVars, or any LC_* locale category variable
// (POSIX.1-2017 XBD 8.2).
func envNameKnownInert(name string) bool {
	if _, ok := knownInertEnvVars[name]; ok {
		return true
	}
	if strings.HasPrefix(name, "LC_") && len(name) > len("LC_") {
		return true
	}
	// GIT_CONFIG_KEY_<n> / GIT_CONFIG_VALUE_<n> (git(1), ENVIRONMENT): the pair
	// is judged by the git-config key policy on its key and value, so the name
	// itself selects nothing.
	for _, prefix := range []string{"GIT_CONFIG_KEY_", "GIT_CONFIG_VALUE_"} {
		if rest, ok := strings.CutPrefix(name, prefix); ok && rest != "" && strings.Trim(rest, "0123456789") == "" {
			return true
		}
	}
	return false
}

// persistentShellBehaviorVars (pg2-dbrsg) are variables whose value changes how
// the SHELL itself parses, resolves or expands the commands after the
// assignment, rather than the environment one program sees. As a PREFIX
// assignment (`IFS== read -r k v`) each is scoped to one command and is
// judged as before; as a PERSISTENT assignment-only statement (EnvPersistent)
// it would silently invalidate the static analysis of every later leaf in the
// expression — CDPATH retargets a later relative `cd` (which the graph
// builder resolves against the literal operand), GLOBIGNORE/IFS change what
// an expansion yields, PWD/OLDPWD feed `cd -`/relative resolution, PS4/
// PROMPT_COMMAND/SHELLOPTS/BASHOPTS/BASH_XTRACEFD wire code or tracing into
// the shell. Such a write is never approved on the name alone.
var persistentShellBehaviorVars = map[string]bool{
	"IFS": true, "CDPATH": true, "GLOBIGNORE": true,
	"PWD": true, "OLDPWD": true,
	"PS4": true, "PROMPT_COMMAND": true,
	"SHELLOPTS": true, "BASHOPTS": true, "BASH_XTRACEFD": true,
	"TMPDIR": true,
}

// EnvAssignment judges every EffectEnv effect. A read (EnvSet == false) is
// always Permitted: reading a variable's current value cannot itself change
// what the command touches. A set is Unknown when the effect records the
// NAME as a runtime expansion (Dynamic) — the policy cannot tell which
// variable is actually affected; investigated for this slice and found to
// be reachable only in theory today (see the EnvAssignment doc trailer
// below), but checked defensively since Effect already carries the field.
// Otherwise a set is classified by its statically known NAME against the
// envVarClasses allowlist above: an injector name is Forbidden; an
// injector-ask name is Unknown unconditionally (envvars.go's
// injectorAskVars split is itself value-independent — see that class's own
// doc — so there is no value relief to port here); a git-locating name
// (GIT_DIR, GIT_INDEX_FILE) is Forbidden only for a git-invoking leaf, else
// Permitted like any unclassified name (tc-j0aa; see envVarGitLocating's
// own doc comment); an ask name (PATH, HOME) tries the hermetic-value
// reliefs below FIRST — PATH additionally never approves a value whose
// added directory resolves into an agent-writable zone, Binding decision c
// — and only falls back to Unknown when none apply; any other static name
// is outside this slice's vocabulary of known-bad names and is Permitted.
//
// # Value modeling (slice 3an, tc-8og1 item 5; tc-ife3 item 5, RULED
// 2026-09-08: "Port the value-relief logic now")
//
// Ported from internal/rules/envvars.go — the LIVE engine's env-var guard —
// by COPY, not import, for the same reason envVarClasses above already is
// (see its own doc comment): a policy here never sees a
// cmdparse.ParsedCommand, so it cannot reuse a rule built around one. Three
// of envvars.go's Approve predicates are ported, each by its CORE shape
// only:
//
//   - envPreservesCallerValue mirrors preservesCallerValue's EXTEND shape
//     (pg2-0q99a): the value keeps the caller's own value ($NAME/${NAME}) as
//     one whole ':'-separated component, and every OTHER component is a
//     literal static absolute path.
//   - envHermeticReplacement mirrors isHermeticEnvReplacement (pg2-d71my):
//     under a leaf's own `env -i`/`env --ignore-environment` (EnvCleared),
//     a REPLACEMENT value is safe when every ':'-component is a literal
//     static absolute path — there is no caller value left to preserve, so
//     this is a different, independent shape from the one above.
//   - envFreshHomeTempDir mirrors isHermeticHomeReplacement's `mktemp -d`
//     idiom ONLY (pg2-d71my), via cmdparse.IsFreshTempDirAssignment — the
//     one self-contained idiom of that predicate's three (see its own doc
//     in incommandvars.go); HOME only, matching the live rule's own scope.
//
// Deliberately NOT ported — each is a LATER, narrower widening layered onto
// the base logic above by a separate operator ruling, and each needs
// leaf-wide context (an earlier leaf's own assignments, or the root
// expression's later leaves) that a single Effect does not carry; porting
// them is a follow-up, not part of this slice:
//
//   - pg2-qhhil's in-command-assigned-$VAR component widening;
//   - pg2-kzqw2's certified-safe-substitution component widening (any value
//     carrying an embedded command/process substitution is conservatively
//     EXCLUDED from all three predicates here — see envPreservesCallerValue
//     and envHermeticReplacement's own doc — rather than partially modeled);
//   - pg2-7sqk8's consumption-scoped relief (mechanisms 1/2) — moot here in
//     any case: that relief exists ONLY to work around envvars.go's
//     first-match-wins CHAIN (an early decisive Approve there short-circuits
//     every later rule for the same LEAF), which this spike's per-effect,
//     fail-closed NODE fold does not share — approving one EffectEnv finding
//     can never suppress another effect's own finding on the same node, so
//     condition 3 of envvars.go's own Approve contract (assignmentIsWholeLeaf)
//     has no analogue to port either;
//   - pg2-sir2l's HOME rm+mkdir/bare-mkdir freshness widening, and its
//     separate tightening of HOME's OWN unclassified fallback from Ask to
//     Reject — that fallback tightening is a different ruling than this
//     one (this slice only ADDS Approve cases; the pre-existing Unknown
//     fallback for everything else is intentionally left unchanged).
//
// A value that fails every ported predicate falls to the SAME Unknown this
// policy already returned before this slice — an accepted, narrower
// spike-stricter divergence (see testdata/agreement.txt), never a safety
// gap: this policy still never silently Approves an ask name on a value it
// could not verify.
//
// Investigated-and-not-built note on Dynamic NAMEs: a NAME effect.Dynamic
// bit is not populated anywhere today (internal/cmddesc/effect.go's Dynamic
// field is shared across Path/Net/Remote/Env but no Env-effect construction
// site sets it — internal/effectgraph/build.go's leaf.EnvVars loop and
// internal/cmddesc/interpreter.go's envAssign both leave it false). That
// was confirmed not to be a live gap rather than left unnoticed: the two
// production paths that ever produce an EffectEnv Set both guarantee a
// static NAME by construction — a leading `NAME=VALUE` or `export
// NAME=VALUE` assignment word is recognised by cmdparse's SHELL GRAMMAR
// (identifier "=" word), which cannot itself contain an expansion, so
// internal/cmdparse's EnvAssignment.Name is never dynamic on that path; the
// other path (export's own KindEnvAssign operand role, for a token the
// grammar-level lift did not recognise as a plain assignment word, e.g. a
// quoted `"$NAME"=x`) already fails the WHOLE NODE closed in
// interpreter.go's envAssign — `st.fail("env assignment ... is a runtime
// expansion")` — before an Effect is even built, verified empirically
// against `export "$NAME"=x` before this slice's changes (Abstain, node
// insufficient, not Approve). So wiring a NAME-dynamic bit through
// build.go/interpreter.go was deliberately NOT done for this slice — it
// would touch files outside internal/effectpolicy for a case that cannot
// currently occur — and the `e.Dynamic` check below is retained purely as a
// forward-compatible guard against a future EffectEnv producer that does
// not share this invariant.
type EnvAssignment struct{}

// Name implements Policy.
func (EnvAssignment) Name() string { return "env-assignment" }

// envIsStaticAbsolutePath mirrors internal/rules/envvars.go's
// isStaticAbsolutePath: a literal ':'-delimited PATH/HOME component is safe
// only if it starts with '/' and contains nothing that could introduce an
// expansion, re-quote the value, or corrupt a downstream reason string. An
// EMPTY component (the CWD hazard: an empty PATH entry means "current
// directory" to the shell) is rejected by the leading-'/' requirement, same
// as envvars.go.
func envIsStaticAbsolutePath(component string) bool {
	if !strings.HasPrefix(component, "/") {
		return false
	}
	for i := 0; i < len(component); i++ {
		switch c := component[i]; {
		case c == '$' || c == '`' || c == '"' || c == '\'' || c == '\\':
			return false
		case c < 0x20 || c == 0x7f:
			return false
		}
	}
	return true
}

// envValueHasSubstitution reports whether value embeds any top-level
// command/process substitution — the conservative gate this port uses in
// place of envvars.go's splitPathValueComponents (pg2-kzqw2's
// substitution-boundary-aware split, deliberately not ported — see
// EnvAssignment's own doc comment). A value with ANY substitution is
// excluded from every predicate below rather than partially modeled: a
// naive strings.Split(value, ":") on a value like `$(date +%H:%M)` could
// otherwise mistake the substitution body's OWN ':' for a component
// boundary. This can only make the port MISS a value production would
// Approve (a false negative, landing on the pre-existing Unknown), never
// approve something it should not.
func envValueHasSubstitution(value string) bool {
	return len(cmdparse.EnumerateSubstitutions(value)) > 0
}

// envPreservesCallerValue mirrors internal/rules/envvars.go's
// preservesCallerValue CORE shape (pg2-0q99a's EXTEND form) only — see
// EnvAssignment's own doc comment for what is deliberately not ported.
func envPreservesCallerValue(name, value string, expansion cmdparse.ExpansionKind) bool {
	if expansion != cmdparse.ExpansionVarRef && expansion != cmdparse.ExpansionUnknown {
		return false
	}
	if envValueHasSubstitution(value) {
		return false
	}
	literal, ok := cmdparse.LiteralAssignmentValueText(value)
	if !ok {
		return false
	}
	selfRef, braceRef := "$"+name, "${"+name+"}"
	preserved := false
	for _, component := range strings.Split(literal, ":") {
		switch {
		case component == selfRef || component == braceRef:
			preserved = true
		case envIsStaticAbsolutePath(component):
			// an ordinary static absolute path component: acceptable.
		default:
			return false
		}
	}
	return preserved
}

// envHermeticReplacement mirrors internal/rules/envvars.go's
// isHermeticEnvReplacement: under a leaf's own `env -i`/
// `env --ignore-environment` (the caller checks EnvCleared before calling
// this), a REPLACEMENT value is safe when every ':'-delimited component
// (or the whole value, for a non-list-shaped value like a bare HOME) is a
// literal static absolute path — there is no caller value left to preserve,
// so this is independent of envPreservesCallerValue's self-reference check.
func envHermeticReplacement(value string) bool {
	if envValueHasSubstitution(value) {
		return false
	}
	literal, ok := cmdparse.LiteralAssignmentValueText(value)
	if !ok || literal == "" {
		return false
	}
	for _, component := range strings.Split(literal, ":") {
		if !envIsStaticAbsolutePath(component) {
			return false
		}
	}
	return true
}

// envFreshHomeTempDir mirrors internal/rules/envvars.go's
// isHermeticHomeReplacement's `mktemp -d` idiom ONLY
// (cmdparse.IsFreshTempDirAssignment) — HOME=$(mktemp -d), a fresh,
// session-unique directory nothing could have pre-staged content in. The
// rm+mkdir/bare-mkdir widening (pg2-sir2l) is deliberately not ported — see
// EnvAssignment's own doc comment.
func envFreshHomeTempDir(value string, expansion cmdparse.ExpansionKind) bool {
	return cmdparse.IsFreshTempDirAssignment(cmdparse.EnvAssignment{Value: value, Expansion: expansion})
}

// Judge implements Policy.
func (EnvAssignment) Judge(e cmddesc.Effect, ctx PolicyContext) (Finding, bool) {
	if e.Kind != cmddesc.EffectEnv {
		return Finding{}, false
	}
	if !e.EnvSet {
		return Finding{Verdict: Permitted, Reason: "env read"}, true
	}
	if e.Dynamic {
		return Finding{Verdict: Unknown, Reason: "env NAME is a runtime expansion"}, true
	}
	if e.EnvPersistent && persistentShellBehaviorVars[e.EnvName] {
		return Finding{Verdict: Unknown, Reason: "persistent assignment of a shell-behaviour variable (" + e.EnvName + ") changes how every later command in the expression is parsed or resolved (pg2-dbrsg)"}, true
	}
	class, known := envVarClasses[e.EnvName]
	if !known && strings.HasPrefix(e.EnvName, "BASH_FUNC_") {
		// Exported shell functions are imported by bash from BASH_FUNC_*
		// variables, so any such name is a code-injection vector (ported from
		// envvars.go's strings.HasPrefix(ev.Name, "BASH_FUNC_") case).
		class, known = envVarInjector, true
	}
	if !known {
		// Map miss: NAME is outside every class above. This is exactly the
		// envVarUnclassified zero value (see its own doc comment) made
		// explicit here rather than relied upon implicitly, so the switch
		// below can dispatch on it like any other class.
		class = envVarUnclassified
	}
	// A variable set on a configured recipe runner's own call is judged by the
	// runner default, whose allowedEnv is the operator's list of variables a
	// call may set (ADR 0144); the injector and vault-redirect classes stay
	// forbidden whatever that list says.
	if e.RunnerJudged && e.RunnerApproved && class != envVarInjector && class != envVarVaultRedirect {
		return Finding{Verdict: Permitted, Reason: "set for a recipe runner call that its allowedEnv lists"}, true
	}
	switch class {
	case envVarInjector:
		return Finding{Verdict: Forbidden, Reason: "injector variable (loader/exec hijack)"}, true
	case envVarVaultRedirect:
		return Finding{Verdict: Unknown, Reason: "vault address/proxy variable (" + e.EnvName + ") redirects where the vault CLI sends the session token, like the unmodeled -address flag"}, true
	case envVarInjectorAsk:
		return Finding{Verdict: Unknown, Reason: "injector-ask variable; live rule's verdict depends on value, which this slice does not model"}, true
	case envVarGitLocating:
		if e.EnvGitInvoking {
			return Finding{Verdict: Forbidden, Reason: "GIT_DIR/GIT_INDEX_FILE/GIT_WORK_TREE redirects git's effective repository, and this leaf invokes git (tc-j0aa: narrowed from every command to git-invoking ones only)"}, true
		}
		if e.EnvPersistent {
			return Finding{Verdict: Forbidden, Reason: "GIT_DIR/GIT_INDEX_FILE assigned as a persistent shell variable redirects the repository of every later git command in the expression (pg2-dbrsg)"}, true
		}
		return Finding{Verdict: Permitted, Reason: "GIT_DIR/GIT_INDEX_FILE only redirects git's own repo resolution; this leaf does not invoke git, so it is outside the known-bad vocabulary here (tc-j0aa)"}, true
	case envVarAsk:
		if e.EnvName == "PATH" {
			if reason, hijack := pathPrependAgentWritable(e.EnvValue, ctx); hijack {
				return Finding{Verdict: Forbidden, Reason: reason}, true
			}
		}
		if envPreservesCallerValue(e.EnvName, e.EnvValue, e.EnvExpansion) {
			return Finding{Verdict: Permitted, Reason: "sensitive env var preserves the caller's value and adds only static absolute paths (ported from envvars.go's preservesCallerValue core shape)"}, true
		}
		if e.EnvCleared && envHermeticReplacement(e.EnvValue) {
			return Finding{Verdict: Permitted, Reason: "sensitive env var is a static replacement under a hermetic env -i invocation (ported from envvars.go's isHermeticEnvReplacement)"}, true
		}
		if (e.EnvName == "HOME" || (e.EnvName == "PATH" && e.EnvScoped)) && envFreshHomeTempDir(e.EnvValue, e.EnvExpansion) {
			return Finding{Verdict: Permitted, Reason: "HOME replacement (or a PATH prefix scoped to one command) is grounded in a mktemp -d fresh temp dir (ported from envvars.go's isHermeticHomeReplacement mktemp -d idiom)"}, true
		}
		if e.EnvResolvedOK && (e.EnvName == "PATH" || e.EnvName == "HOME") {
			if e.EnvName == "PATH" {
				if reason, hijack := resolvedPathAgentWritable(e.EnvResolved, ctx); hijack {
					return Finding{Verdict: Forbidden, Reason: reason}, true
				}
			}
			if envResolvedPreserves(e.EnvResolved) {
				return Finding{Verdict: Permitted, Reason: "PATH/HOME keeps the caller's value and adds only static absolute directories or a fresh mktemp -d directory, resolved from this command's own straight-line assignments"}, true
			}
			if envResolvedFreshReplacement(e.EnvResolved) && (e.EnvName == "HOME" || e.EnvScoped) {
				return Finding{Verdict: Permitted, Reason: "replacement points at a fresh mktemp -d directory created by this command (nothing could be pre-staged in it)"}, true
			}
		}
		return Finding{Verdict: Unknown, Reason: "ask variable; value did not match a modeled hermetic-approval shape"}, true
	default: // envVarUnclassified
		if envNameKnownInert(e.EnvName) {
			return Finding{Verdict: Permitted, Reason: "env name " + e.EnvName + " is on the known-inert allowlist"}, true
		}
		if inertEditorEnvAssignment(e) {
			return Finding{Verdict: Permitted, Reason: "env name " + e.EnvName + " names the editor git runs, and its value is the exact inert literal true or : (the inert-value editor carve-out, operator ruling 2026-08-13)"}, true
		}
		if e.EnvLone && !ctx.EnvSnapshotNames[e.EnvName] {
			return Finding{Verdict: Permitted, Reason: "lone assignment of " + e.EnvName + " sets a shell variable, not an exported one (operator ruling 2026-12-25)"}, true
		}
		return Finding{Verdict: Unknown, Reason: "env name " + e.EnvName + " is not on the known-inert allowlist (P3: unknown env name never approves)"}, true
	}
}

// inertEditorEnvAssignment reports whether e assigns GIT_EDITOR or
// GIT_SEQUENCE_EDITOR the exact literal `true` or `:`. Those are the only two
// editor values the git rule itself allows (operator ruling 2026-08-13: exact
// tokens, never a pattern); any other value, or one with a substitution, is not
// a literal and stays unknown. The editor program is only run by git, which the
// git rule screens separately.
func inertEditorEnvAssignment(e cmddesc.Effect) bool {
	if e.EnvName != "GIT_EDITOR" && e.EnvName != "GIT_SEQUENCE_EDITOR" {
		return false
	}
	if envValueHasSubstitution(e.EnvValue) {
		return false
	}
	literal, ok := cmdparse.LiteralAssignmentValueText(e.EnvValue)
	return ok && (literal == "true" || literal == ":")
}

// pathPrependAgentWritable inspects a PATH assignment's value for a static
// absolute component that resolves into a zone this package's own write
// ladder (judgeWrite below) would treat as writable — Binding decision c
// ("PATH additions into agent-writable zones ⇒ Reject (known hijack
// pattern)"): an agent that can already write into such a directory can
// plant an executable there, and prepending/appending it to PATH lets that
// planted executable shadow the real one for every LATER command in the
// same invocation. A self-reference component ($PATH/${PATH}) is never
// itself a candidate (it names no new directory, just the caller's
// existing search path); a value carrying any substitution is skipped
// entirely — same conservative exclusion envPreservesCallerValue/
// envHermeticReplacement already use (see EnvAssignment's own doc
// comment), since a naive ':'-split could misparse a substitution body's
// own ':'. Checked BEFORE the hermetic-value-relief predicates below so a
// hijack is caught regardless of which shape (preserves-caller-value or
// env -i replacement) the rest of the value would otherwise match.
func pathPrependAgentWritable(value string, ctx PolicyContext) (reason string, hijack bool) {
	if ctx.PathEval == nil {
		return "", false
	}
	if envValueHasSubstitution(value) {
		return "", false
	}
	literal, ok := cmdparse.LiteralAssignmentValueText(value)
	if !ok {
		return "", false
	}
	for _, component := range strings.Split(literal, ":") {
		if component == "$PATH" || component == "${PATH}" {
			continue
		}
		if !envIsStaticAbsolutePath(component) {
			continue
		}
		if agentWritablePath(ctx, component) {
			return "PATH prepend/append into an agent-writable directory (" + component + ") is a known hijack pattern (Binding decision c)", true
		}
	}
	return "", false
}

// agentWritablePath answers the same "would a plain write here be
// approved" question judgeWrite (below) computes for an EffectPath write
// effect, for path — an already-resolved absolute directory, not
// necessarily an existing one. Reusing judgeWrite's own zone-classification
// ladder (pathspec.ResolveAccessWithSecrets' Forbidden override, then
// patheval's own zone verdict) answers the Contract's Consumes obligation —
// "classifies PATH-prepend targets against the zone classification that
// already exists in pathspec/workspace.go" — without re-deriving it. It
// omits judgeWrite's denyWrite/AccessModify-secret-carve-out checks: those
// judge an ACTUAL write attempt to a specific file, which is not what
// classifying a directory as generically agent-writable needs. It also leaves
// out the by-path protection of Claude config (pathspec.WithoutPathProtection):
// a direct write there is refused, but a checkout that creates the directory
// can still fill it, so it stays a hijack target.
func agentWritablePath(ctx PolicyContext, path string) bool {
	if ctx.PathEval == nil || path == "" {
		return false
	}
	if abs := resolvePathAccessAbs(ctx.PathEval, path); abs != "" {
		kinds := pathspec.WithoutPathProtection(pathspec.EffectiveKinds(ctx.PathEval))
		if v := pathspec.ResolveAccessWithSecrets(kinds, abs).Write; v.Result == pathspec.Forbidden {
			return false
		}
	}
	return ctx.PathEval.Evaluate(path).CanWrite()
}

// isVettedConnectionProducer reports whether producer (Effect.NetProducer)
// is one of the two EffectNet producers the tc-hjtb ruling scoped the
// vetted-host outbound Permit to: ssh and scp. Any other value — including
// "" (curl, and any future EffectNet producer) — is NOT one of these, so
// NetworkAccess's Outbound+Vetted branch stays Unknown for it. This is the
// ONE place that vocabulary is enumerated; see Effect.NetProducer's own doc
// comment for why (a third producer added later fails closed until it is
// added here deliberately).
func isVettedConnectionProducer(producer string) bool {
	return producer == "ssh" || producer == "scp"
}

// NetworkAccess judges net effects against the vetted-host list: a dynamic
// host is Unknown; content flowing IN from a vetted host is Permitted; an
// unvetted host is Unknown. Content flowing OUT is Unknown even to a vetted
// host (an upload needs explicit consent in this slice) — EXCEPT an ssh or
// scp connection (Effect.NetProducer, slice 3ao, tc-8og1 item 4a; tc-hjtb
// Q1), which is Permitted once the host is vetted: the operator ruled
// (tc-dpfl, verbatim) "Yes, Permit for vetted hosts" for ssh/scp
// specifically, because ssh/scp's own outbound marking is a defensively
// conservative "this connection COULD carry local content out" (it has no
// confirmed upload the way curl's `-d`/`-T` does — see
// sshInterpreter.sshConnection's and scpInterpreter's own doc comments), so
// the CONNECTION itself is not the thing needing consent; whatever content
// actually flows across it is still judged by the ordinary path/graph
// policies (remotePathGuard, NoContentFlowToUnvettedNetwork below). tc-hjtb
// Q1 was explicit that this does NOT extend to curl or any other EffectNet
// producer — curl's confirmed upload to a vetted host stays Unknown
// (curl_post_vetted, golden_test.go, must never flip to Approve). It never
// returns Forbidden — an unvetted host is not known-bad.
type NetworkAccess struct{}

// Name implements Policy.
func (NetworkAccess) Name() string { return "network-access" }

// Judge implements Policy.
func (NetworkAccess) Judge(e cmddesc.Effect, ctx PolicyContext) (Finding, bool) {
	if e.Kind != cmddesc.EffectNet {
		return Finding{}, false
	}
	if e.Dynamic {
		return Finding{Verdict: Unknown, Reason: "host is a runtime expansion"}, true
	}
	if !ctx.NetHostVetted(e) {
		return Finding{Verdict: Unknown, Reason: "host is not vetted"}, true
	}
	if e.Direction == cmddesc.NetOutbound {
		if isVettedConnectionProducer(e.NetProducer) {
			return Finding{Verdict: Permitted, Reason: "vetted host, " + e.NetProducer + " connection permitted"}, true
		}
		return Finding{Verdict: Unknown, Reason: "upload to a vetted host requires consent"}, true
	}
	return Finding{Verdict: Permitted, Reason: "vetted host"}, true
}

// RemoteMutation judges EffectRemote effects only. A dynamic resource
// (its target is only known at runtime — the default remote a bare `git
// push` would use) is Unknown, since the policy cannot tell what it names.
// The Operation vocabulary (data, not command names):
//
//   - "read": a read of a named remote resource (bd list/show/ready, slice
//     3n) — Permitted. Reading is not a mutation; the resource's content
//     flowing somewhere dangerous is the flow policies' concern.
//
//   - "remote-read": a read of a git remote by NAME (`git ls-remote`, `git
//     remote show|get-url`) — Permitted for a plain configured remote name
//     only; a URL or path is Unknown.
//
//   - "push", "push-lease": an ordinary `git push [--force-with-lease]` —
//     Permitted (ADR 0075 R6) for a configured remote NAME or the default
//     remote; a URL/path remote is Unknown. "push-bulk" (--all, --branches,
//     --tags, --prune, --mirror) is Forbidden, as are "force-push" and
//     "delete-ref" below.
//
//   - "pr-create-draft" / "pr-create": `gh pr create` — Permitted with
//     --draft on the "github" resource, Forbidden without it (operator
//     ruling, Phillip, 2026-07-30, pg2-4yy4r item 2 / pg2-25oru: this
//     workspace lands PRs draft-first; a human marks them ready).
//
//   - "pr-ready-undo": `gh pr ready --undo` — Permitted on the "github"
//     resource: it converts a pull request BACK to a draft, the safe
//     direction of the draft-first landing (operator ruling, Phillip,
//     2026-10-05, pg2-xu7sz). Plain `gh pr ready` (marks it ready) stays
//     "mutate" and Abstains (pg2-psiqh).
//
//   - "pr-edit": `gh pr edit` — Permitted on the "github" resource: a PR
//     METADATA write (the assignee, title or body of a pull request that
//     already exists). It neither creates a PR nor moves any ref, and
//     nothing in `gh pr edit`'s modeled flag set changes the PR's base branch
//     or marks it ready (both stay unmodeled, so they abstain); `gh stack
//     link` carries the same operation for the base fix-ups it makes on the
//     existing PRs of a stack. Operator ruling
//     (Phillip, 2026-10-04 on pg2-cjfpy, "any command which is supposed to
//     work as part of a skill should be autoapproved", applied to the class
//     D forms on pg2-maars 2026-10-05; gate 5 / P15 report
//     testdata/p15/gh-pr-edit.md, pg2-19hdz). Instructed by zr-refactor's
//     rc-publish (`--add-assignee @me`) and the gh-stack skill (title/body).
//
//   - "stack-unstack": `gh stack unstack` without --local — Permitted on the
//     "github" resource: it dissolves the stack GROUPING on GitHub (the
//     extension's own help: GitHub decides which PRs can be unstacked, and
//     PRs queued for merge or with auto-merge enabled are left stacked); the
//     PRs and their branches are not deleted or closed. With --local the
//     effect is retargeted to "read" (nothing remote is touched). Same
//     provenance as "pr-edit" (P15 report testdata/p15/gh-stack-unstack.md).
//
//   - "stack-link": `gh stack link` (without --open) — Permitted on the
//     "github" resource: it creates, or extends, the stack GROUPING of a set
//     of PRs on GitHub (additive only: the extension's own help says existing
//     PRs are never removed from a stack). The same verb also carries a plain
//     atomic push, draft PR creations and "pr-edit" base fix-ups of existing
//     PRs as SEPARATE effects, each judged by its own operation; "stack-link"
//     is only the grouping. The draft default is what lets it approve: upstream
//     cmd/link.go creates new PRs with draft = !open, so only the unmodeled
//     --open flag could make a ready PR (it also marks existing drafts ready),
//     and --open stays unapproved (the `gh pr ready` Abstain ruling, pg2-psiqh).
//     Same provenance as "pr-edit" (P15 report testdata/p15/gh-stack-link.md).
//
//   - "fetch": `git fetch <remote>` — Permitted for a plain configured
//     remote NAME (no scheme, no path separator, not option-shaped): objects
//     flow INTO this clone's own refs/object store and no modeled flag runs a
//     program. A URL or filesystem path source, and the dynamic default
//     remote of a bare `git fetch`, stay Unknown (P3). R6 ruled the PUSH
//     direction only; fetch is the symmetric read, instructed by the
//     beads-lifecycle premise-freshness probes and both landing skills.
//
//   - "tracker-write": an ordinary issue-tracker bookkeeping write (bd
//     create/update/close/comment/defer/undefer/q, `dep add`, `label
//     add|remove`, `comments add`) against the "beads" resource —
//     Permitted. Operator ruling (Phillip, 2026-10-04, recorded on the
//     parent epic pg2-cjfpy, verbatim): "for pb *, any command which is
//     supposed to work as part of a skill should be autoapproved ... check
//     on plugins in any repo of this workspace"; every first-party skill,
//     command and agent instructs exactly these bd forms, and the approval
//     history is unanimous (the old engine's bd rule approved them). The
//     Permitted verdict is scoped to the resources named below ("beads" and
//     "jira") by DATA: a tracker-write aimed at any other resource is not
//     covered by that ruling and fails closed to Unknown. The destructive/bulk bd verbs
//     and the Dolt lifecycle/VCS verbs are deliberately NOT tracker-write
//     (cmddesc.bdSubcommands); they keep "mutate"/"dolt-server". The "jira"
//     resource joined "beads" for `pjira comment|create|transition` (the
//     class D forms of pg2-maars, widened on pg2-19hdz; P15 report
//     testdata/p15/pjira-writes.md): the daily-focus close command drafts a
//     Jira progress comment and gets the operator's explicit approval IN THE
//     CONVERSATION before posting it, so that human gate is the skill's own
//     step, not a tool-permission prompt, and approving the posting command
//     does not remove it.
//
//   - "mutate": a write needing explicit consent — Unknown, never
//     Permitted here ("mutate" is bd's non-bookkeeping write verbs, slice
//     3n).
//     EXCEPTION: a DryRun-marked "push" (TransformDryRun, cmddesc/
//     transform.go) is Permitted — see the DryRun paragraph below.
//
//   - "force-push", "delete-ref": known-bad, unreviewable rewrites of a
//     shared ref — Forbidden. EXCEPTION: DryRun-marked, see below.
//
//   - DryRun (slice 3w; tc-lc8f item 4d, tc-ife3 item 2): operator ruling
//     (Phillip, 2026-09-07, verbatim, recorded on tc-ife3/tc-vn5z): "git
//     push force shiuld be abstain with -n as nothong happens." Normalized:
//     a dry run (`-n`/`--dry-run`, any flag order, with `-f`/`--force`/
//     `--force-with-lease`/`-d`/`--delete` in any order) of what would
//     otherwise be a FORBIDDEN mutation (force-push, delete-ref) is neither
//     production's unconditional Reject (wrong — nothing happens) nor an
//     automatic Approve (also wrong — a dry run of a forbidden mutation is
//     not something to auto-clear) — it is Unknown. A dry run of the
//     ORDINARY "push" operation is unaffected by this ruling and stays
//     Permitted, matching its pre-existing behavior (the effect used to be
//     REMOVED by TransformDryRun before it ever reached this policy; now it
//     survives, marked, and this policy judges it Permitted directly — same
//     net verdict, more explicit representation). This is expressed purely
//     as data: e.Operation (already a small open vocabulary) crossed with
//     e.DryRun (cmddesc.Effect's new field) — nothing here or in
//     TransformDryRun branches on a command name, so any future schema
//     whose Operation lands in the forbidden class gets the same treatment
//     automatically.
//
//   - "assume-role": assuming a cloud role (`assume`, `source assume`, `. assume`).
//     Forbidden unconditionally, with or without --exec, by the operator
//     ruling of 2026-11-17: an agent only reaches production from an
//     environment the operator assumed himself, so the block is on the
//     credential setup, not on using production tools.
//
//   - "privilege-escalation", "host-power-state", "filesystem-mount",
//     "disk-partition-format", "raw-block-copy", "raw-network-client":
//     host-level operations the old dangerous-commands rule blocked outright
//     (running a command as another user, changing the machine's power state,
//     mounting or unmounting a filesystem, partitioning or formatting a block
//     device, copying raw blocks, opening an arbitrary network session).
//     Forbidden unconditionally: a schema states the fact, the verdict is
//     keyed on the operation and names no command.
//
//   - "filesystem-list": the read-only listing form of a mount query (no
//     operand, no option other than -l and -t <type>). Permitted (operator
//     ruling, Phillip, 2026-12-26, delegated). A listing with any other option
//     is "filesystem-list-options", which is outside this vocabulary and fails
//     closed to Unknown.
//
//   - "system-activation", "profile-mutation": building and ACTIVATING a system
//     configuration (nixos-rebuild or darwin-rebuild switch|boot|test|activate)
//     or rewriting the user profile (nix-env --install|--upgrade|--uninstall|
//     --set). Forbidden unconditionally, like the host-level operations above;
//     the verdict is keyed on the operation and names no command.
//
//   - "dolt-server": starting, stopping or killing a Dolt SQL server (bd
//     dolt start/stop/killall, slice 3n). REVISED by slice 3u per an
//     operator ruling (Phillip, 2026-09-07, verbatim, recorded on tc-vn5z):
//     "for bd dolt, the default foe stsrt/stop/killall should be to
//     abstain, but my persoanl confog on this would be yo reject."
//     (typos corrected, meaning unambiguous from context: bd dolt
//     start/stop/killall default to Abstain/Unknown; Reject is the
//     OPERATOR'S PERSONAL CONFIGURATION, not a hard-coded default). This
//     SUPERSEDES slice 3n's unconditional Forbidden for "dolt-server":
//     the default is now Unknown ("needs consent, exactly like a git
//     push"), and Forbidden only when PolicyContext.RemoteLifecycleClass
//     for the effect's Target (Resource) is "reject" — data on the
//     request (evalcontract.Request.RemoteLifecycle), this spike's
//     stand-in for a future rules.json binding. Nothing here still names
//     BEADS_DOLT_AUTO_START or "no rogue auto-start" as a hard-coded
//     policy fact; that machine invariant is now expressed as the
//     OPERATOR'S OWN configured value, supplied by the caller, not baked
//     into this policy.
//
//   - anything else is outside this vocabulary and fails closed to Unknown.
//
// EXCLUDES any EffectRemote whose Family is non-empty (slice 3y, tc-lc8f
// item 4f; tc-vn5z item 3): "kubectl" (and any future context-bearing
// remote family) is judged by a SEPARATE policy, KubeContextPolicy below,
// because its Operation vocabulary ("read"/"mutation"/"exec") is judged PER
// KUBE CONTEXT, not by this policy's fixed per-Operation table — see
// Effect.Family's own doc comment. Without this exclusion RemoteMutation
// would ALSO judge a kubectl effect unconditionally (its "read" case is an
// unconditional Permitted, exactly the blanket read-permission the
// operator's ruling forbids for kubectl), and the two policies' findings
// would combine worst-of on the SAME effect (judgeNode's fold) rather than
// KubeContextPolicy owning the verdict alone.
type RemoteMutation struct{}

// Name implements Policy.
func (RemoteMutation) Name() string { return "remote-mutation" }

// Judge implements Policy.
func (RemoteMutation) Judge(e cmddesc.Effect, ctx PolicyContext) (Finding, bool) {
	if e.Kind != cmddesc.EffectRemote || e.Family != "" {
		return Finding{}, false
	}
	// A bare `git push`/`git push --force-with-lease` has no remote operand;
	// the schema stands in an implicit, Dynamic "<default-remote>" because
	// WHICH remote is a git-config fact, not argv. That config is the
	// repository's own (R2 repo trust, ADR 0053), so it is not a runtime
	// expansion in the sense the check below guards (a `$REMOTE` the shell
	// substitutes) — the plain push forms treat it as a configured remote.
	defaultRemotePush := e.Dynamic && e.Resource == defaultRemoteResource && e.Source == "implicit" && isGitPushOperation(e.Operation)
	// A bare `git fetch` / `git ls-remote` likewise names the repository's own
	// configured default remote (operator ruling, agent session 59874cef,
	// 2026-12-26).
	defaultRemoteRead := e.Dynamic && e.Resource == defaultRemoteResource && e.Source == "implicit" && (e.Operation == "fetch" || e.Operation == "remote-read")
	if e.Dynamic && !defaultRemotePush && !defaultRemoteRead {
		return Finding{Verdict: Unknown, Reason: "remote resource is a runtime expansion"}, true
	}
	switch e.Operation {
	case "read":
		return Finding{Verdict: Permitted, Reason: "read of a named remote resource"}, true
	case "remote-read":
		// `git ls-remote <name>`, `git remote show <name>`, `git remote
		// get-url <name>`: a read, but only of a configured remote NAME; a
		// URL or path is not a configured name (P3; D8, operator ruling
		// 2026-09-26: "only approve to configured remote names").
		if defaultRemoteRead || isPlainRemoteName(e.Resource) {
			return Finding{Verdict: Permitted, Reason: "read of a configured git remote name"}, true
		}
		return Finding{Verdict: Unknown, Reason: "remote read target is not a plain configured remote name"}, true
	case "push", "push-lease", "push-multiref":
		if e.DryRun {
			return Finding{Verdict: Permitted, Reason: "dry run of an ordinary push mutates nothing"}, true
		}
		// ADR 0075 R6: "git push and --force-with-lease approvable ...
		// Server-side protection is the backstop." Scoped to a configured
		// remote NAME (or the default remote): a URL or path remote would
		// send repository contents to an arbitrary host (the old engine's
		// pg2-abb65 exfiltration incident).
		if defaultRemotePush || isPlainRemoteName(e.Resource) {
			return Finding{Verdict: Permitted, Reason: "ordinary push to a configured remote (ADR 0075 R6)"}, true
		}
		return Finding{Verdict: Unknown, Reason: "push target is not a plain configured remote name"}, true
	case "push-bulk":
		return Finding{Verdict: Forbidden, Reason: "pushes or prunes more than the named refs (--all/--branches/--tags/--prune/--mirror; ADR 0075 R6)"}, true
	case "pr-create-draft":
		if e.Resource == "github" {
			return Finding{Verdict: Permitted, Reason: "draft pull request creation (draft-first landing; pg2-25oru, operator ruling 2026-07-30)"}, true
		}
		return Finding{Verdict: Unknown, Reason: "pr-create-draft is only covered for the github resource"}, true
	case "assume-role":
		return Finding{Verdict: Forbidden, Reason: "an agent must not assume a cloud role: production access comes only from an environment the operator assumed (operator ruling, Phillip, 2026-11-17)"}, true
	case "system-activation", "profile-mutation":
		return Finding{Verdict: Forbidden, Reason: "activating a system configuration or rewriting the user profile (" + e.Operation + ") changes the running machine; the old nix rule rejected it outright"}, true
	case "privilege-escalation", "host-power-state", "filesystem-mount", "disk-partition-format", "raw-block-copy", "raw-network-client":
		return Finding{Verdict: Forbidden, Reason: "host-level operation blocked outright (" + e.Operation + "): an agent must not escalate privilege, change power state, mount, partition or format, copy raw blocks or open a raw network session"}, true
	case "filesystem-list":
		return Finding{Verdict: Permitted, Reason: "mount with no operand and no option other than -l/-t only lists mounted filesystems (read-only; ADR 0075 R5)"}, true
	case "pr-merge":
		return Finding{Verdict: Forbidden, Reason: "merging a pull request now (gh pr merge, gh stack merge, or the REST merge endpoint) bypasses the draft-first landing flow; the merge is a human step"}, true
	case "pr-create":
		return Finding{Verdict: Forbidden, Reason: "a non-draft pull request skips the draft-first landing step (operator ruling 2026-07-30, pg2-25oru: gh pr create without --draft is rejected)"}, true
	case "pr-create-web":
		// gh pr create --web: the CLI opens a browser page and creates nothing; the
		// human chooses draft or not there (the legacy gh rule approved it).
		if e.Resource == "github" {
			return Finding{Verdict: Permitted, Reason: "gh pr create --web only opens the browser create page; the human submits there"}, true
		}
		return Finding{Verdict: Unknown, Reason: "pr-create-web is only covered for the github resource"}, true
	case "pr-ready-undo":
		if e.Resource == "github" {
			return Finding{Verdict: Permitted, Reason: "converting a pull request back to a draft (gh pr ready --undo; operator ruling 2026-10-05, pg2-xu7sz)"}, true
		}
		return Finding{Verdict: Unknown, Reason: "pr-ready-undo is only covered for the github resource"}, true
	case "pr-edit":
		if e.Resource == "github" {
			return Finding{Verdict: Permitted, Reason: "pull request metadata write (gh pr edit; skill-instructed, operator ruling 2026-10-04 on pg2-cjfpy, pg2-19hdz)"}, true
		}
		return Finding{Verdict: Unknown, Reason: "pr-edit is only covered for the github resource"}, true
	case "stack-unstack":
		if e.Resource == "github" {
			return Finding{Verdict: Permitted, Reason: "dissolving a stack grouping on GitHub (gh stack unstack; the PRs and branches stay; skill-instructed, operator ruling 2026-10-04 on pg2-cjfpy, pg2-19hdz)"}, true
		}
		return Finding{Verdict: Unknown, Reason: "stack-unstack is only covered for the github resource"}, true
	case "stack-link":
		if e.Resource == "github" {
			return Finding{Verdict: Permitted, Reason: "creating or extending a stack grouping on GitHub (gh stack link without --open; additive only; skill-instructed, operator ruling 2026-10-04 on pg2-cjfpy, pg2-19hdz)"}, true
		}
		return Finding{Verdict: Unknown, Reason: "stack-link is only covered for the github resource"}, true
	case "fetch":
		if defaultRemoteRead || isPlainRemoteName(e.Resource) {
			return Finding{Verdict: Permitted, Reason: "fetch from a named git remote only brings objects into this clone's own refs"}, true
		}
		return Finding{Verdict: Unknown, Reason: "fetch source is not a plain configured remote name"}, true
	case "tracker-write":
		switch e.Resource {
		case "beads":
			return Finding{Verdict: Permitted, Reason: "issue-tracker bookkeeping write on the beads database (skill-instructed; operator ruling 2026-10-04, pg2-cjfpy)"}, true
		case "jira":
			return Finding{Verdict: Permitted, Reason: "issue-tracker write on Jira (pjira comment|create|transition; skill-instructed, operator ruling 2026-10-04 on pg2-cjfpy, pg2-19hdz)"}, true
		}
		return Finding{Verdict: Unknown, Reason: "tracker-write is only covered for the beads and jira resources"}, true
	case "mutate":
		return Finding{Verdict: Unknown, Reason: "remote resource mutation requires consent"}, true
	case "force-push":
		if e.DryRun {
			return Finding{Verdict: Unknown, Reason: "dry run of a force-push mutates nothing, but a forbidden mutation's dry run is not auto-approved either (operator ruling, Phillip 2026-09-07, tc-ife3/tc-vn5z)"}, true
		}
		return Finding{Verdict: Forbidden, Reason: "force-push rewrites a shared ref"}, true
	case "delete-ref":
		if e.DryRun {
			return Finding{Verdict: Unknown, Reason: "dry run of a delete-ref mutates nothing, but a forbidden mutation's dry run is not auto-approved either (operator ruling, Phillip 2026-09-07, tc-ife3/tc-vn5z)"}, true
		}
		return judgeDeleteRef(e), true
	case "dolt-server":
		if ctx.RemoteLifecycleClass(e.Resource) == "reject" {
			return Finding{Verdict: Forbidden, Reason: "operator configuration rejects Dolt server lifecycle changes to " + e.Resource + " (tc-vn5z)"}, true
		}
		return Finding{Verdict: Unknown, Reason: "Dolt server lifecycle change requires consent (default; operator MAY configure rejection, tc-vn5z)"}, true
	default:
		return Finding{Verdict: Unknown, Reason: "unrecognised remote operation " + e.Operation}, true
	}
}

// KubeContextPolicy judges every EffectRemote effect whose Family is
// "kubectl" (registry_breadth.go's kubectl schema family, slice 3y; tc-lc8f
// item 4f, tc-vn5z item 3) — deliberately a SEPARATE policy from
// RemoteMutation, which explicitly EXCLUDES Family != "" effects (see its own
// doc comment), because kubectl's Operation vocabulary ("read", "mutation",
// "exec") is judged PER KUBE CONTEXT, not by a fixed Operation-to-verdict
// table: RemoteMutation's own "read"/"mutate" cases are UNCONDITIONAL (a
// git/bd read is always Permitted, a bd write is always Unknown), which is
// exactly what the operator's ruling on kubectl forbids.
//
// Operator ruling (Phillip, 2026-09-07, verbatim, recorded on bead tc-vn5z):
// "kubectl should be configured to vary per context. ie, there could be a
// "dev" cluster which would allow most anythkng vs a "prod" which could be
// more restricted." Normalized: kubectl reads are NOT permitted
// unconditionally; the policy varies per kube CONTEXT from OPERATOR
// CONFIGURATION (evalcontract.Request.KubeContexts/KubeContextDefaultAllow,
// this spike's stand-in for a future rules.json binding — mirroring
// RemoteLifecycle's own "data on the request" pattern, slice 3u): a context
// listed there allows only the Operation classes named in its Allow list; an
// unlisted context falls back to KubeContextDefaultAllow (empty by default,
// i.e. Unknown for every class). When the context cannot be determined
// STATICALLY from the command (no --context given at all, or its value is a
// runtime expansion — cmddesc's kubectlInterpreter's own doc comment covers
// how e.Resource/e.Dynamic get set), the verdict is Unknown/Abstain — never
// a blanket read permission, per the ruling's own worked example.
//
// A DryRun-marked "mutation" (kubectl's own `--dry-run=client`, cmddesc's
// TransformDryRun, extended by slice 3y to include "mutation" in
// remoteMutationOps) is judged as if it were a "read": nothing actually
// changes the cluster, so it needs only the SAME per-context permission a
// genuine read would (slice 3w's dry-run precedent, applied here to a third
// Operation vocabulary). `--dry-run=server` is NOT marked (kubectl itself
// still contacts the API server to run admission/validation), so it stays
// judged as an ordinary, un-marked "mutation" — unchanged from a real
// mutation.
type KubeContextPolicy struct{}

// Name implements Policy.
func (KubeContextPolicy) Name() string { return "kube-context-policy" }

// Judge implements Policy.
func (KubeContextPolicy) Judge(e cmddesc.Effect, ctx PolicyContext) (Finding, bool) {
	if e.Kind != cmddesc.EffectRemote || e.Family != "kubectl" {
		return Finding{}, false
	}
	if e.Dynamic || e.Resource == "" {
		return Finding{Verdict: Unknown, Reason: "kube context is not statically known from the command (tc-vn5z)"}, true
	}
	op := e.Operation
	if op == "mutation" && e.DryRun {
		op = "read"
	}
	context := e.Resource
	if ctx.KubeContextKnown(context) {
		if ctx.KubeContextAllows(context, op) {
			return Finding{Verdict: Permitted, Reason: fmt.Sprintf("kube context %q allows %s (operator configuration, tc-vn5z)", context, op)}, true
		}
		if op == "mutation" && e.RemoteVerb != "" && kubeAllows(ctx.KubeContexts[context].AllowVerbs, e.RemoteVerb) {
			return Finding{Verdict: Permitted, Reason: fmt.Sprintf("kube context %q approves %s (operator configuration, allow_verbs)", context, e.RemoteVerb)}, true
		}
		if ctx.KubeContexts[context].AbstainOther {
			return Finding{Verdict: Unknown, Reason: fmt.Sprintf("kube context %q does not approve %s without review (operator configuration, abstain_other)", context, op)}, true
		}
		return Finding{Verdict: Forbidden, Reason: fmt.Sprintf("kube context %q does not allow %s (operator configuration, tc-vn5z)", context, op)}, true
	}
	if ctx.KubeContextAllows(context, op) {
		return Finding{Verdict: Permitted, Reason: fmt.Sprintf("kube context %q is not configured; operator default allows %s (tc-vn5z)", context, op)}, true
	}
	return Finding{Verdict: Unknown, Reason: fmt.Sprintf("kube context %q is not configured (default: needs consent, tc-vn5z)", context)}, true
}

// TargetSpecPolicy judges P8 target-spec mutation policy (docket tc-o14i5.3,
// packet tc-o14i5.3.4): mutation of a PRODUCTION-classed target is
// unconditionally Forbidden; mutation of an UNLISTED target (no target-spec
// entry at all, or one whose identity cannot be statically resolved) is
// Unknown (Abstain); mutation of a TRUSTED-DEV target reports applies=false
// — this policy defers entirely, letting whatever effect-level policy
// already judges the SAME effect (KubeContextPolicy for kubectl,
// PathAccessPolicy/remotePathGuard for ssh/scp) own the verdict alone, per
// Binding decision P8's own wording ("of trusted-dev: judged by effects").
// This is a SEPARATE, ADDITIONAL policy — not a replacement for either of
// those — so a production-classed target REJECTS even when the effect-level
// policy would otherwise have permitted it (judgeNode's
// Forbidden-outranks-everything fold, effectpolicy/evaluate.go), and an
// unlisted target does not relax whatever that other policy already says
// (Unknown never demotes an existing Forbidden — see judgeNode).
//
// Two effect shapes are judged:
//
//   - kubectl (EffectRemote, Family=="kubectl", Operation != "read"): covers
//     both ordinary mutations and the exec-class Operation=="exec" — Binding
//     decision "d"'s "exec into a persistent container/pod" folds into the
//     SAME mutation-class treatment as any other kubectl mutation (both
//     persistent and non-persistent exec-class verbs already carry
//     Operation=="exec"; RemotePersistent further identifies WHICH verbs are
//     which — see cmddesc.Effect's own doc comment — but this policy does
//     not need to branch on it separately, since neither is a "read").
//     Resource holds the kube context name (kubectlScanTargetFlags);
//     Dynamic — forced true by a --kubeconfig/--server/KUBECONFIG override
//     even when Resource's text is visible, see that function's own doc
//     comment — makes the target unresolvable, judged identically to an
//     unlisted target (Unknown) per P3.
//
//   - ssh/scp (EffectPath, Remote != "", a WRITE-class Access): Remote holds
//     the destination host (cmddesc.Effect.Remote's own doc comment — ssh's
//     remote-scope stamping, and scp's direct per-operand stamping). A READ
//     is never judged here — reading FROM a production host is not the
//     mutation P8 is about; remotePathGuard's own remote-abstain-by-default
//     already governs every remote read regardless.
//
// docker and vault are OUT OF SCOPE for this policy: internal/cmddesc has no
// interpreter/schema for either tool yet (Ground Truth, verified
// 2026-09-29 — the only "docker"/"vault" handling anywhere in this tree is
// the OLD engine's internal/rules/docker and internal/rules/vault, which R1
// forbids touching), so there is no cmddesc.Effect shape a docker/vault
// mutation could be judged AGAINST yet. The target-spec DATA layer
// (internal/targetspec) is already kind-agnostic — TargetKindDockerContext/
// TargetKindDockerHost/TargetKindVaultAddress exist today — so a future
// packet that adds a docker/vault interpreter only needs to teach IT to
// stamp Family/Resource (or Remote) the same way kubectl/ssh already do;
// this policy would then gain a third case, but the DATA it reads needs no
// change. git-remote is explicitly this packet's sibling's concern (K9
// git-protection, K10 push-policy — see this packet's own "Out of scope"
// section), not read by this policy at all.
type TargetSpecPolicy struct{}

// Name implements Policy.
func (TargetSpecPolicy) Name() string { return "target-spec-policy" }

// Judge implements Policy.
func (TargetSpecPolicy) Judge(e cmddesc.Effect, ctx PolicyContext) (Finding, bool) {
	// P6 rollback: a nil TargetSpec means the operator has not adopted
	// target-spec configuration AT ALL (as opposed to having adopted it but
	// not listing THIS particular target) — this policy is then a complete
	// no-op, applies=false for every effect, so every pre-existing
	// KubeContexts/RemotePaths-based verdict is completely UNCHANGED by this
	// policy's mere existence. Without this early return, every operator who
	// has never touched target-spec at all would see every kubectl mutation
	// they'd already configured Permitted via KubeContexts silently
	// downgrade to Abstain (found=false => "unlisted" for every context),
	// which is exactly the regression P8's own "the old keys remain for
	// rollback" promises does NOT happen.
	if ctx.TargetSpec == nil {
		return Finding{}, false
	}
	switch {
	case e.Kind == cmddesc.EffectRemote && e.Family == "kubectl":
		if e.Operation == "read" {
			return Finding{}, false
		}
		return judgeTargetSpecMutation(ctx, e.Resource, targetspec.TargetKindKubeContext, e.Dynamic, "kube context")
	case e.Kind == cmddesc.EffectPath && e.Remote != "" && e.Access.IsWrite():
		return judgeTargetSpecMutation(ctx, e.Remote, targetspec.TargetKindSSHHost, e.Dynamic, "ssh host")
	case e.Kind == cmddesc.EffectRemote && e.Family == "" && isGitPushOperation(e.Operation):
		// Packet tc-o14i5.3.10 (R6, D8): a git remote NAME is looked up in
		// the P8 target spec. Only a PRODUCTION-classed remote changes the
		// verdict (Forbidden); an unlisted or trusted-dev remote defers to
		// RemoteMutation, which already abstains on URL/path remotes (R11).
		// Unlike kube/ssh, an unlisted git remote does NOT abstain here: the
		// configured-remotes set lives in git config, not the target spec, and
		// making every push abstain for an operator who only listed kube
		// contexts would silently undo R6.
		if e.Dynamic || e.Resource == "" || !isPlainRemoteName(e.Resource) {
			return Finding{}, false
		}
		if class, found := ctx.TargetSpecClass(e.Resource, targetspec.TargetKindGitRemote); found && class == targetspec.TargetClassProduction {
			return Finding{Verdict: Forbidden, Reason: fmt.Sprintf("git remote %q is a production-classed P8 target: push rejected", e.Resource)}, true
		}
		return Finding{}, false
	default:
		return Finding{}, false
	}
}

// judgeTargetSpecMutation is the ONE P8 verdict ladder (production =>
// Forbidden; unresolvable/unlisted => Unknown; trusted-dev => defer, applies
// false), shared by every effect shape TargetSpecPolicy.Judge recognises so
// the ladder itself is written once rather than duplicated per shape.
func judgeTargetSpecMutation(ctx PolicyContext, name string, kind targetspec.TargetKind, dynamic bool, label string) (Finding, bool) {
	if dynamic || name == "" {
		return Finding{Verdict: Unknown, Reason: fmt.Sprintf("%s is not statically known: cannot resolve its P8 target-spec class", label)}, true
	}
	class, found := ctx.TargetSpecClass(name, kind)
	if !found {
		return Finding{Verdict: Unknown, Reason: fmt.Sprintf("%s %q is not a declared P8 target: abstain (unlisted target)", label, name)}, true
	}
	if class == targetspec.TargetClassProduction {
		return Finding{Verdict: Forbidden, Reason: fmt.Sprintf("%s %q is a production-classed P8 target: mutation rejected", label, name)}, true
	}
	// trusted-dev: defer entirely to whatever effect-level policy already
	// judges this SAME effect (P8's own "judged by effects").
	return Finding{}, false
}

// secretRead reports whether a statically known path is a secret path, via
// pathspec.ResolveAccessWithSecrets' Read facet (P4's secretspec.go —
// WellKnownSecret unconditionally, GenericSecretsDir unless
// pathspec.NonSecret vouches). Shared by PathAccessPolicy's own judgeRead
// (policy.go) and graphpolicy.go's NoContentFlowToUnvettedNetwork (a
// content-flow read, not a node-level path effect) so both name a secret
// read the same way.
//
// A nil ctx.PathEval (graphpolicy_test.go's hand-built graphs construct a
// PolicyContext with no evaluator at all) is handled the same way the
// pre-ADR-0068 secretRead handled it: secretpath.Classify's WellKnownSecret
// match needs no evaluator at all (it is purely lexical), and
// pathspec.NonSecret's own nil-pe handling (pathspec.go) makes the
// GenericSecretsDir vouch fail closed (no vouch) rather than panic — see
// resolvePathAccessAbs's own nil handling.
func secretRead(p string, ctx PolicyContext) (string, bool) {
	abs := resolvePathAccessAbs(ctx.PathEval, p)
	if abs == "" {
		return "", false
	}
	kinds := pathspec.EffectiveKinds(ctx.PathEval)
	if v := pathspec.ResolveAccessWithSecrets(kinds, abs).Read; v.Result == pathspec.Forbidden {
		return v.Reason, true
	}
	return "", false
}

// PathAccessPolicy is the ADR 0068 P5 (tc-mkpaz.5) collapse of the five
// path-only policies that used to live here (NoWriteToReadOnlyPath,
// DeleteAccess, NoReadOfSecretPath, NoReadOfUnreadablePath,
// NoWriteToSecretPath) into ONE policy judging every EffectPath effect,
// regardless of access class — "an Adapter mapping (resolved PathAccess,
// effect.Access) to a verdict, replacing five parallel ladders with one
// lookup" [design: "Policy-layer consequence", cited verbatim]. It wires
// internal/pathspec's now-complete workspace (P1) + OS-spec (P2) +
// session/config-spec (P3) + secret-spec (P4) declarations into the
// resolution, via pathspec.EffectiveKinds/ResolveAccessWithSecrets, and
// wires patheval.MatchedDeniedRoot's fabricated-root detection in as NEW
// ground this ADR opens up — see this type's Judge for the full ladder.
//
// # What still does NOT collapse into the pathspec walk
//
// Five mechanisms are preserved as policy-layer/sidecar logic sitting
// around the one call into pathspec, mirroring the pre-ADR-0068
// DeleteAccess's own ladder structure [design: "What does not collapse
// into a static os/workspace/app path table"]:
//
//  1. Live filesystem/VCS state (worktree/workforest-set membership,
//     pathspec.AtWorktreeRoot/IsWorkforestSetContainer via
//     ProbeWorktreeState/ProbeWorkforestSetState) — a dynamic probe, not a
//     static Kind fact; still the SAME early-ladder special case, BEFORE
//     the declared-spec walk, that DeleteAccess ran.
//  2. The AccessModify secret carve-out (git rm/mv's narrower relief for a
//     tracked-and-not-gitignored WellKnownSecret path) — a POLICY-LAYER
//     rule combining pathspec's secret classification with the effect's
//     access sub-kind (accessModifySecretCarveOut below); P4's
//     secretspec.go deliberately does NOT build this itself (its own doc
//     comment: WellKnownSecret is "Forbidden, unconditionally — no project
//     declaration can relax it").
//  3. Path resolution/normalization plumbing (symlink-escape detection,
//     ~/env expansion) — unchanged, stays in patheval; this policy still
//     calls ctx.PathEval.ResolvePath/Evaluate exactly as the five policies
//     it replaces did, for READ and WRITE's positive zone grant
//     specifically (see judgeRead/judgeWrite) — pathspec's OS-spec Kinds
//     duplicate patheval's classify() zone table faithfully, but only
//     patheval.Evaluate itself carries the symlink-escape guard (a path
//     that textually looks project-rooted but resolves elsewhere), so
//     routing the ordinary positive grant through Evaluate (rather than
//     re-deriving it from the pathspec fold) keeps that guard intact.
//     pathspec's per-facet fold IS used directly for DELETE (whose old
//     zone gate had no escape-guard analogue to preserve — DeleteAccess's
//     own ladder already resolved deletability from the plain resolved
//     path via pathspec.Classify, unaffected by escape status either
//     before or after this packet) and for the NEW allowRead grant, secret
//     Forbidden detection, and every workspace/OS Forbidden declaration
//     (.git, .worktrees, /nix, ~/.ssh, ...), none of which are subject to
//     the escape scenario: a Forbidden opinion only ever narrows, never
//     widens, so honoring it unconditionally cannot reintroduce the
//     escape hazard the guard exists to prevent.
//  4. Fabricated-root detection (patheval.MatchedDeniedRoot) — wired in as
//     NEW ground (operator ruling, Phillip, 2026-09-13, recorded in the
//     ADR: "wire MatchedDeniedRoot consultation into internal/effectpolicy's
//     resolver as part of this ADR's implementation"), as a sidecar
//     consulted early in Judge, before the declared-spec walk, mirroring
//     how IsDenyRead/IsDenyWrite are already consulted directly.
//  5. Remote-scope paths (RemotePathRule/remotePathGuard) — UNCHANGED.
//     remotePathGuard continues wrapping PathAccessPolicy exactly as it
//     wrapped the five policies today (DefaultPolicies, above).
type PathAccessPolicy struct{}

// Name implements Policy.
func (PathAccessPolicy) Name() string { return "path-access" }

// Judge implements Policy. It applies to every EffectPath effect, of every
// access class — the five policies it replaces collectively covered the
// same ground, split by access class; this type keeps that split as
// internal dispatch (judgeRead/judgeWrite/judgeDelete) rather than as
// separate Policy values.
func (PathAccessPolicy) Judge(e cmddesc.Effect, ctx PolicyContext) (Finding, bool) {
	if e.Kind != cmddesc.EffectPath {
		return Finding{}, false
	}
	if e.Dynamic {
		// A relative path whose base directory was lost to a preceding runtime
		// `cd` still names the same credential store whatever that directory is:
		// a well-known secret NAME stays Forbidden, so an unknown working
		// directory never relaxes a Reject to an Abstain (the joint verdict of
		// `cd "$p"` then `tail .env` is no looser than `tail .env` alone).
		if e.Detail == "working directory unknown" && e.Access != cmddesc.AccessStat && secretpath.Classify(e.Path) == secretpath.WellKnownSecret {
			return Finding{Verdict: Forbidden, Reason: "path names a well-known secret; the unknown working directory does not change that"}, true
		}
		return Finding{Verdict: Unknown, Reason: "path is a runtime expansion"}, true
	}
	if ctx.PathEval == nil {
		return Finding{Verdict: Unknown, Reason: "no path evaluator"}, true
	}
	// Fabricated-root sidecar (item 4 above): consulted early, before the
	// declared-spec walk, independent of access class — a model inventing
	// an absolute root is equally wrong whether it then reads, writes, or
	// deletes through it.
	if root, matched := ctx.PathEval.MatchedDeniedRoot(e.Path); matched {
		return Finding{
			Verdict: Forbidden,
			Reason:  root + " does not exist on this machine — " + e.Path + " is a fabricated root; resolve the intended path against the session cwd instead",
		}, true
	}
	switch e.Access {
	case cmddesc.AccessDelete:
		return judgeDelete(e, ctx)
	case cmddesc.AccessRead:
		return judgeRead(e, ctx)
	case cmddesc.AccessStat:
		return judgeStat(e, ctx)
	default: // AccessCreate, AccessModify, AccessTruncate
		return judgeWrite(e, ctx)
	}
}

// resolvePathAccessAbs resolves path exactly as the pre-ADR-0068 policies
// did (ctx.PathEval.ResolvePath), falling back to the cleaned (env/~/cwd-
// expanded, lexically cleaned, NOT symlink-resolved) form when resolution
// itself fails (a broken symlink, a not-yet-existing path), and to path
// itself when pe is nil (secretRead's own doc comment covers why a nil pe
// reaches here at all: graphpolicy.go's flow policy calls secretRead with
// whatever PolicyContext the caller built, which may carry no evaluator) —
// so a pathspec walk always has SOME absolute-shaped string to reason
// about rather than giving up outright.
//
// stripGoPackagePattern is applied to the result (mirroring the
// pre-ADR-0068 classifiedSecretRead/classifiedSecretWrite, which stripped a
// Go package-pattern operand's "/..." suffix ONLY before consulting
// pathspec.NonSecret's git-tracked vouch, never before secretpath.Classify
// — see that function's own doc comment for why: a `go test
// ./internal/rules/secrets/...` operand names a directory in Go's own
// package-pattern SYNTAX, which pathspec's git-tracked-probe rel
// computation cannot resolve directly). Every caller of this function feeds
// its result into a pathspec resolver, never into
// ctx.PathEval.Evaluate/IsDenyRead/IsDenyWrite (those are called with the
// original e.Path, unaffected by this stripping), and secretpath.Classify's
// own component-matching is insensitive to a trailing "/..." component, so
// stripping unconditionally here is safe for every caller, not just the
// read-side one the pre-ADR-0068 code applied it to.
func resolvePathAccessAbs(pe *patheval.PathEvaluator, path string) string {
	if pe == nil {
		return stripGoPackagePattern(path)
	}
	if abs := pe.ResolvePath(path); abs != "" {
		return stripGoPackagePattern(abs)
	}
	return stripGoPackagePattern(pe.CleanPath(path))
}

// accessModifySecretCarveOut mirrors the pre-ADR-0068 classifiedSecretWrite's
// WellKnownSecret+AccessModify branch exactly (see the pre-P5 history in
// this package's git log): a git rm/mv's PathModify effect on a TRACKED,
// non-gitignored WellKnownSecret path (its content recoverable from git
// history — the tc-z806 ruling that demoted git rm from PathDelete to
// PathModify in the first place) is not Forbidden by the secret check; an
// ordinary write policy decides instead. This is POLICY-LAYER logic
// pathspec.ResolveAccessWithSecrets deliberately does not itself apply (see
// PathAccessPolicy's own doc comment, item 2) — P4 built the underlying
// pathspec.NonSecret vouch; this carve-out combines it with the effect's
// access sub-kind, exactly as classifiedSecretWrite did.
func accessModifySecretCarveOut(pe *patheval.PathEvaluator, access cmddesc.PathAccess, abs string) bool {
	if access != cmddesc.AccessModify || abs == "" {
		return false
	}
	if secretpath.Classify(abs) != secretpath.WellKnownSecret {
		return false
	}
	nonSecret, _ := pathspec.NonSecret(pe, stripGoPackagePattern(abs))
	return nonSecret
}

// stripGoPackagePattern maps a Go package-pattern operand's "/..." suffix
// (e.g. "./internal/rules/secrets/..." -> "./internal/rules/secrets") to
// the directory it names — see the pre-ADR-0068 history for why this
// mapping belongs at the policy layer rather than in cmddesc or pathspec.
func stripGoPackagePattern(path string) string {
	return strings.TrimSuffix(path, "/...")
}

// judgeRead is PathAccessPolicy's AccessRead branch — the pre-ADR-0068
// NoReadOfSecretPath + NoReadOfUnreadablePath ladders, unified: a sandbox
// denyRead entry wins first (item 3 sidecar, unchanged); then a secret
// match (pathspec.ResolveAccessWithSecrets' Forbidden, folding P4's
// WellKnownSecret/GenericSecretsDir handling in ahead of the ordinary
// zone); then patheval's own escape-aware zone verdict (item 3); then, only
// once the zone ladder has no opinion, the NEW independent allowRead grant
// (ADR 0068, operator ruling Phillip 2026-09-13 — "allowRead converts to
// its own independent Read: Permitted spec grant... a deliberate WIDENING
// of read access beyond today's override-only behavior") — checked last
// because every OTHER pathspec Read grant (OS zones, project/workspace
// root) is a strict subset of what patheval.Evaluate already grants, so
// only this one NEW grant can ever change the outcome once the zone ladder
// has spoken.
func judgeRead(e cmddesc.Effect, ctx PolicyContext) (Finding, bool) {
	return judgeReadClass(e, ctx, false)
}

// judgeStat judges a METADATA-only observation (AccessStat: ls, stat, du,
// readlink, realpath, a find that only tests and prints). It is judgeRead
// with ONE difference, the operator ruling of 2026-12-20 (ADR 0068
// amendment): a named credential store (or the bare secrets component) is
// not a hard refusal for a metadata observation, it needs consent
// (Unknown), and it is NEVER Permitted. Every other rung (denyRead, the
// fabricated-root sidecar, zone reject) is unchanged.
func judgeStat(e cmddesc.Effect, ctx PolicyContext) (Finding, bool) {
	return judgeReadClass(e, ctx, true)
}

func judgeReadClass(e cmddesc.Effect, ctx PolicyContext, metadataOnly bool) (Finding, bool) {
	if ctx.PathEval.IsDenyRead(e.Path) {
		return Finding{Verdict: Forbidden, Reason: "path is denyRead"}, true
	}
	if reason, secret := secretRead(e.Path, ctx); secret {
		if metadataOnly {
			return Finding{Verdict: Unknown, Reason: "metadata of a credential store needs consent: " + reason}, true
		}
		return Finding{Verdict: Forbidden, Reason: reason}, true
	}
	// ~/.ssh host configuration (config, known_hosts, authorized_keys, *.pub)
	// is no longer a named credential store (operator ruling 2026-12-20), but
	// it is not ordinary zone content either: whatever the surrounding zone
	// says, a read or stat of it needs consent and is never Permitted.
	if isSSHHostConfigPath(ctx.PathEval, e.Path) {
		return Finding{Verdict: Unknown, Reason: "~/.ssh host configuration needs consent"}, true
	}
	access := ctx.PathEval.Evaluate(e.Path)
	switch {
	case access.CanRead():
		return Finding{Verdict: Permitted, Reason: "zone " + access.String()}, true
	case access == patheval.PathReject:
		return Finding{Verdict: Forbidden, Reason: "read of " + access.String() + " zone"}, true
	}
	if abs := resolvePathAccessAbs(ctx.PathEval, e.Path); abs != "" {
		sessionOnly := []pathspec.Kind{pathspec.SessionKind(ctx.PathEval)}
		if v := pathspec.ResolveAccess(sessionOnly, abs).Read; v.Result == pathspec.Permitted {
			return Finding{Verdict: Permitted, Reason: v.Reason}, true
		}
		// Secret-free kernel pseudo-files (/dev/null, /proc/loadavg, ...)
		// are a fact of the OS spec; secrets were already refused above.
		pseudo := []pathspec.Kind{pathspec.PseudoFileKind()}
		if v := pathspec.ResolveAccess(pseudo, abs).Read; v.Result == pathspec.Permitted {
			return Finding{Verdict: Permitted, Reason: "kernel pseudo-file"}, true
		}
	}
	return Finding{Verdict: Unknown, Reason: "zone " + access.String()}, true
}

// judgeWrite is PathAccessPolicy's write-class branch (AccessCreate,
// AccessModify, AccessTruncate — Access.IsWrite() minus AccessDelete,
// exactly the pre-ADR-0068 NoWriteToReadOnlyPath/NoWriteToSecretPath
// carve-out): a sandbox denyWrite entry wins first; then, UNLESS the
// AccessModify secret carve-out applies, a secret match
// (pathspec.ResolveAccessWithSecrets' Forbidden — this now also covers an
// UNVOUCHED GenericSecretsDir write, tightened from the pre-ADR-0068
// Unknown to Forbidden, per P4's secretspec.go: "Forbidden unless vouched
// otherwise" applies uniformly across all three facets, with no
// write-specific carve-out beyond AccessModify); then patheval's own
// escape-aware zone verdict, exactly as NoWriteToReadOnlyPath used it.
func judgeWrite(e cmddesc.Effect, ctx PolicyContext) (Finding, bool) {
	if ctx.PathEval.IsDenyWrite(e.Path) {
		return Finding{Verdict: Forbidden, Reason: "path is denyWrite"}, true
	}
	// A write to one of the standard device sinks (/dev/null, /dev/stdout,
	// /dev/stderr, /dev/tty, /dev/fd/N) carries no data anywhere, exactly as
	// the effect graph already treats a shell redirect to one
	// (hooktypes.IsSafeRedirectTarget). General rule keyed on the literal
	// path, so `curl -o /dev/null` and any other operand-form write agree
	// with `> /dev/null`. A runtime expansion never reaches here (Judge
	// returns Unknown for e.Dynamic first) and a lookalike such as
	// /dev/nullx does not match.
	if hooktypes.IsSafeRedirectTarget(e.Path) {
		return Finding{Verdict: Permitted, Reason: "standard device sink " + e.Path}, true
	}
	abs := resolvePathAccessAbs(ctx.PathEval, e.Path)
	// P5 (tc-o14i5.3.9): a non-git-verb write into the resolved git dir,
	// common dir or core.hooksPath target is Forbidden unless the repo is a
	// temp repo (ADR 0059). git's own verbs declare their `.git` writes as
	// IMPLICIT effects and are judged by the git spec instead. Membership is
	// tested on the symlink-hardened resolution (pathspec.ResolveComponentwise).
	if e.Source != "implicit" {
		gitAbs := pathspec.ResolveComponentwise(ctx.PathEval, e.Path)
		if gitAbs == "" {
			gitAbs = abs
		}
		if gitAbs != "" {
			if v, reason := pathspec.GitDirWriteVerdict(gitAbs); v == pathspec.Forbidden {
				return Finding{Verdict: Forbidden, Reason: reason}, true
			}
		}
	}
	if abs != "" && !accessModifySecretCarveOut(ctx.PathEval, e.Access, abs) {
		kinds := pathspec.EffectiveKinds(ctx.PathEval)
		v := pathspec.ResolveAccessWithSecrets(kinds, abs).Write
		if v.Result == pathspec.Forbidden {
			return Finding{Verdict: Forbidden, Reason: v.Reason}, true
		}
		// tc-whx5o (operator ruling 2026-10-14, "it should abstain"): a HELD
		// (Unknown) write facet, e.g. the R7/D12 advisory Claude config set,
		// abstains ahead of the zone verdict so an outer zone's ordinary
		// CanWrite() cannot approve it. A zone-level reject still wins.
		if v.Result == pathspec.Unknown && v.Held {
			if access := ctx.PathEval.Evaluate(e.Path); !access.CanWrite() && access != patheval.PathUnknown {
				return Finding{Verdict: Forbidden, Reason: "write to " + access.String() + " zone"}, true
			}
			return Finding{Verdict: Unknown, Reason: v.Reason}, true
		}
	}
	access := ctx.PathEval.Evaluate(e.Path)
	// A write that names the .claude directory itself (cp/mv/install SRC
	// .claude, cp -t .claude, cp -r DIR .claude) lands under a file name this
	// effect does not carry, and the directory holds protected entries
	// (settings.json, hooks/, ...) that pathspec lists below it, not on it. The
	// resulting name is unknown, so the write is not approved; a zone reject
	// still wins.
	if abs != "" && isClaudeConfigDirName(abs) && access.CanWrite() {
		return Finding{Verdict: Unknown, Reason: "write names the .claude directory, which holds protected entries; the resulting file name is not known"}, true
	}
	switch {
	case access.CanWrite():
		return Finding{Verdict: Permitted, Reason: "zone " + access.String()}, true
	case access == patheval.PathUnknown:
		return Finding{Verdict: Unknown, Reason: "zone " + access.String()}, true
	default:
		return Finding{Verdict: Forbidden, Reason: "write to " + access.String() + " zone"}, true
	}
}

// isClaudeConfigDirName reports whether abs names a directory called .claude
// (case-insensitive, like claudeProtectedWrite's component match).
func isClaudeConfigDirName(abs string) bool {
	return strings.EqualFold(filepath.Base(filepath.Clean(abs)), ".claude")
}

// judgeDelete is PathAccessPolicy's AccessDelete branch — the pre-ADR-0068
// DeleteAccess's own ladder, per the operator-ruled delete model (Phillip,
// 2026-09-07, design bead tc-z806): "rm would be rejected for paths which
// aren't at least writable. for writable it should abstain (by default)
// and if deletable, then it can approve (by default)."
//
//  1. sandbox denyWrite or denyRead entry            -> Forbidden
//  2. the path IS a worktree root or a pn workforest
//     set container (item 1 sidecar, unchanged)      -> judged by live
//     state, not the declared spec: clean -> Permitted, dirty ->
//     Forbidden, clean-but-ignored or undeterminable -> Unknown
//  3. pathspec.ResolveAccessWithSecrets(...).Delete — folding P1-P4's
//     workspace/OS/secret declarations in ONE call (replacing the old
//     separate secretRead check plus pathspec.Classify call):
//     Forbidden  -> Forbidden (a secret, .git, .worktrees, a pn set's own
//     workforests_dir entry, /nix, ~/.ssh, ...)
//     Permitted  -> Permitted (gitignored, a declared cache/build dir —
//     INCLUDING goKind's GOMODCACHE root even where it sits inside
//     patheval's read-only ~/go/pkg zone: osHomeKind (P2) deliberately
//     leaves that zone's Delete facet Unknown rather than Forbidden, per
//     osspec.go's "The ~/go/pkg exception", so goKind's deeper Permitted
//     is free to win here where the pre-ADR-0068 zone-gate-first ladder
//     could not — this is the GOMODCACHE fix the whole ADR exists for)
//     Unknown    -> falls to the zone-based step below (a declaration that
//     does not cover this facet at all, e.g. the Gradle/XDG OS zones,
//     which OSKinds does not give a Delete opinion)
//  4. zone reject or read-only (patheval.Evaluate)    -> Forbidden (not
//     writable, so not deletable either)
//  5. otherwise                                        -> Unknown (needs
//     consent — writable but not declared deletable, or genuinely unzoned)
func judgeDelete(e cmddesc.Effect, ctx PolicyContext) (Finding, bool) {
	if ctx.PathEval.IsDenyWrite(e.Path) {
		return Finding{Verdict: Forbidden, Reason: "path is denyWrite"}, true
	}
	if ctx.PathEval.IsDenyRead(e.Path) {
		return Finding{Verdict: Forbidden, Reason: "path is denyRead (protected paths are never deletable)"}, true
	}
	if abs := ctx.PathEval.ResolvePath(e.Path); abs != "" {
		if pathspec.AtWorktreeRoot(abs) {
			return worktreeRemovalFinding(abs)
		}
		if pathspec.IsWorkforestSetContainer(abs) {
			return workforestSetRemovalFinding(abs)
		}
	}
	abs := resolvePathAccessAbs(ctx.PathEval, e.Path)
	if abs == "" {
		return Finding{Verdict: Unknown, Reason: "path does not resolve"}, true
	}
	kinds := pathspec.EffectiveKinds(ctx.PathEval)
	pa := pathspec.ResolveAccessWithSecrets(kinds, abs).Delete
	switch pa.Result {
	case pathspec.Forbidden:
		reason := pa.Reason
		if secretpath.Classify(abs) != secretpath.NotSecret {
			reason += " (protected paths are never deletable)"
		}
		return Finding{Verdict: Forbidden, Reason: reason}, true
	case pathspec.Permitted:
		return Finding{Verdict: Permitted, Reason: pa.Reason}, true
	default:
		access := ctx.PathEval.Evaluate(e.Path)
		if access == patheval.PathReject || access == patheval.PathReadOnly {
			return Finding{Verdict: Forbidden, Reason: "delete of " + access.String() + " zone"}, true
		}
		if access.CanWrite() {
			return Finding{Verdict: Unknown, Reason: "delete of a writable path needs consent (" + pa.Reason + ")"}, true
		}
		return Finding{Verdict: Unknown, Reason: pa.Reason}, true
	}
}

// worktreeRemovalFinding maps pathspec.ProbeWorktreeState(abs) to a Finding
// per the operator ruling recorded on judgeDelete's own doc comment: clean
// -> Permitted, dirty -> Forbidden, clean-but-ignored -> Unknown,
// undeterminable -> Unknown (the probe's error, when there is one, is
// folded into the reason so a caller can tell "not actually a git
// repository" apart from "clean").
func worktreeRemovalFinding(abs string) (Finding, bool) {
	state, err := pathspec.ProbeWorktreeState(abs)
	switch state {
	case pathspec.WorktreeClean:
		return Finding{Verdict: Permitted, Reason: "worktree root is clean (no tracked modifications, no untracked or ignored files): " + abs}, true
	case pathspec.WorktreeDirty:
		return Finding{Verdict: Forbidden, Reason: "worktree root is dirty (tracked modifications, staged changes, or untracked files): " + abs}, true
	case pathspec.WorktreeCleanIgnored:
		return Finding{Verdict: Unknown, Reason: "worktree root is clean but has ignored files: " + abs}, true
	default:
		reason := "worktree state could not be determined: " + abs
		if err != nil {
			reason += " (" + err.Error() + ")"
		}
		return Finding{Verdict: Unknown, Reason: reason}, true
	}
}

// workforestSetRemovalFinding maps pathspec.ProbeWorkforestSetState(abs) —
// the WORST WorktreeState among a pn workforest set container's own member
// slots — to a Finding, per the SAME operator ruling worktreeRemovalFinding
// applies to a single slot: any member dirty -> Forbidden (Reject), every
// member clean -> Permitted (Approve), otherwise (a mix, an ignored-only
// member, an undeterminable member, or no members at all) -> Unknown
// (Abstain). ProbeWorkforestSetState never returns WorktreeCleanIgnored
// itself (its own doc comment folds that case into WorktreeUnknown), so
// that branch here is unreachable in practice but kept for the same reason
// worktreeRemovalFinding keeps it.
func workforestSetRemovalFinding(abs string) (Finding, bool) {
	state, err := pathspec.ProbeWorkforestSetState(abs)
	switch state {
	case pathspec.WorktreeClean:
		return Finding{Verdict: Permitted, Reason: "workforest set is clean (every member worktree is clean): " + abs}, true
	case pathspec.WorktreeDirty:
		return Finding{Verdict: Forbidden, Reason: "workforest set has a dirty member worktree: " + abs}, true
	case pathspec.WorktreeCleanIgnored:
		return Finding{Verdict: Unknown, Reason: "workforest set has a clean-but-ignored member worktree: " + abs}, true
	default:
		reason := "workforest set member states could not be determined, or a member is not all-clean: " + abs
		if err != nil {
			reason += " (" + err.Error() + ")"
		}
		return Finding{Verdict: Unknown, Reason: reason}, true
	}
}

// TrustedCheckoutExec judges every EffectExec effect (slice 3x, tc-lc8f item
// 4e; tc-vn5z item 1) — the go tool's own registry schema (cmddesc/
// registry_breadth.go's goTestSchema and siblings) is this effect's only
// producer today. Operator ruling (Phillip, 2026-09-07, verbatim, recorded
// on tc-vn5z item 1): "go test and go generate are fine. go run is trickier.
// i would like it to be parsed, but i dont think there will be a
// definitition of the gonrun for the spexifox situatikn. so abstoan on it."
// Normalized: executing the checkout's own test/generate code, and the go
// toolchain's ordinary build-cache traffic (build/vet/fmt/list/env/version/
// mod), are a PERMITTED class of "executing trusted checkout code" — citing
// this repo's `docs/adr/0053-ceta-threat-model.md`'s "2. What is trusted vs.
// what is screened" (the CWD / project tree is TRUSTED state, "not fenced
// off as untrusted"), and matching what production already approves today
// (internal/rules/buildtools's baseApprovedTools unconditionally lists
// "go") — but ONLY when the
// invocation is actually running inside a checkout this machine recognises,
// never unconditionally by command name: this policy's only question is
// "is CWD inside a declared git/go workspace" (pathspec.
// InsideMarkerWorkspace over pathspec.DefaultKinds' git/go Markers —
// internal/pathspec/workspace.go's gitKind/goKind), Permitted when so,
// Unknown otherwise (a go tool running against some OTHER directory this
// machine has no workspace declaration for is not vouched for merely by
// being the `go` binary). `go run` is deliberately NOT judged by this policy
// at all: goRunSchema's own positional role is KindUnmodeled, which fails
// the interpretation closed (builder-level Insufficient, never Forbidden)
// before any policy sees an effect — "parsed" (its flags and target are
// visible in the interpreted graph) but always Abstain, exactly per the
// ruling's "abstain on it", regardless of what this policy would say.
//
// # Build-tool family routing (tc-8og1 item 3 sub-slice 3; tc-vn5z Q1-Q5,
// # ruled 2026-09-08)
//
// A build-tool-family verb (just/npm/devbox/... — cmddesc's own schema for
// them is tc-8og1 item 3 sub-slice 4, NOT this slice) is expected to
// produce an EffectExec with Effect.Family set to the tool's basename and
// Effect.Operation set to the invoked verb — the SAME two generic,
// per-kind-reusable fields EffectRemote's own kubectl routing already
// established (Family="kubectl" routes to KubeContextPolicy instead of
// RemoteMutation's fixed table; see cmddesc.Effect.Family's own doc
// comment, "kept as a generic string ... so a future ... family can reuse
// the same routing without a new field"). Per Q2's ruling (Phillip,
// 2026-09-08, verbatim on tc-vn5z): "there should be a spec for build
// tools ... leaning toward extending TrustedCheckoutExec's marker list" —
// answering "does a project-tied verb's EffectExec route through the
// EXISTING TrustedCheckoutExec ... or a new per-tool policy?" with "extend
// the existing policy ... one policy for every EffectExec regardless of
// producing tool" — this is handled IN PLACE below (judgeBuildToolVerb),
// not by a sibling policy type, unlike the kubectl/RemoteMutation split.
// No cmddesc schema stamps Family/Operation onto a real EffectExec yet
// (that is sub-slice 4), so this branch has no live golden/corpus trigger
// in this slice — proven only by policy_test.go's direct Judge() calls,
// the same "building block, no behavior change yet" shape slice 3ag's
// workspace verb-discovery facet already established.
//
// Sub-slice 5 (slice 3ak, the FINAL sub-slice of the build-tool family
// design) adds judgeBuildToolVerb's second judged Class,
// evalcontract.VerbClassInstallableReference, for `nix run`'s installable
// child — see that constant's own doc comment (evalcontract/contract.go)
// and judgeBuildToolVerb's own doc comment below for the full contract.
//
// # The pn-workspace.toml marker (bead pg2-qy5u8)
//
// A directory at or under a pn-workspace.toml is ALSO a trusted exec
// location (the "pn" Kind's marker, trustedExecMarkerKinds below). Operator
// ruling (Phillip, 2026-10-12, verbatim choice: "pn-workspace.toml marker
// (Recommended)", over a pn/pnwf-only per-tool route and over keeping the
// inert-literal modelling): the repo-base skills run `pn`/`pnwf` from a
// workforest set directory (`cd <SETDIR> && pn workspace build`) or the
// non-git workspace root, neither of which carries a git/go marker, so
// without the marker every real invocation of a pn/pnwf Exec fact would
// abstain. The widening is by DIRECTORY, not by tool: every producer of an
// EffectExec (go, nix, pg-hooks, ... as well as pn/pnwf) is now Permitted
// from such a directory, exactly the class go test already gets inside a
// git/go checkout. Its reachability review is the P15 report
// testdata/p15/pn-workspace-marker.md (GeneratePnWorkspaceMarkerP15).
type TrustedCheckoutExec struct{}

// trustedExecMarkerKinds names the pathspec Kinds whose Markers make a
// directory (and everything under it) a trusted exec location for
// TrustedCheckoutExec: a git checkout, a go module, or a pn workspace.
var trustedExecMarkerKinds = []string{"git", "go", "pn"}

// Name implements Policy.
func (TrustedCheckoutExec) Name() string { return "trusted-checkout-exec" }

// Judge implements Policy.
//
// # Effective working directory (bead pg2-xj975)
//
// An Exec fact is judged against the directory its command RUNS in, not the
// request's: effectgraph's builder stamps every EffectExec with the
// cd-tracked set of directories its leaf may run in (Effect.CWDs; see the
// builder's "EXEC WORKING DIRECTORY" comment for how `cd X && leaf` differs
// from `cd X; leaf`, subshells, substitutions and loops), and EVERY directory
// in that set must be trusted. So `cd <marker dir> && pn workspace build`
// from an unmarked request cwd is now Permitted, and `cd /tmp/elsewhere &&
// go test ./...` from a git checkout is no longer Permitted on the strength
// of the request cwd. The shapes this cannot track soundly all fail closed
// (Unknown): a cd to a runtime value (`$D`, `cd -`, any `$`), `~user` or a
// `~` path when no PathEvaluator can expand it, a relative target with no
// absolute base, a relative cd inside a loop, and a directory that does not
// resolve. An effect with no stamp (built outside the graph builder) is
// judged against the request cwd, as before.
func (TrustedCheckoutExec) Judge(e cmddesc.Effect, ctx PolicyContext) (Finding, bool) {
	if e.Kind != cmddesc.EffectExec {
		return Finding{}, false
	}
	if e.CWDUnknown {
		return Finding{Verdict: Unknown, Reason: "the working directory is unknown (a preceding cd targets a runtime value, or is re-applied in a loop)"}, true
	}
	dirs := e.CWDList()
	stamped := len(dirs) > 0
	if !stamped {
		dirs = []string{ctx.CWD}
	}
	var permitted Finding
	for _, dir := range dirs {
		f := judgeExecDir(e, dir, stamped, ctx)
		if f.Verdict != Permitted {
			return f, true
		}
		permitted = f
	}
	return permitted, true
}

// judgeExecDir judges e against ONE candidate working directory. stamped says
// dir came from the builder's cd tracking (so it must be absolute or
// `~`-prefixed) rather than from the request's own cwd.
func judgeExecDir(e cmddesc.Effect, dir string, stamped bool, ctx PolicyContext) Finding {
	if dir == "" {
		return Finding{Verdict: Unknown, Reason: "no working directory to locate a checkout from"}
	}
	if stamped {
		if strings.ContainsAny(dir, "$`") {
			return Finding{Verdict: Unknown, Reason: "the working directory holds an expansion: " + dir}
		}
		if strings.HasPrefix(dir, "~") {
			if ctx.PathEval == nil {
				return Finding{Verdict: Unknown, Reason: "cannot expand the ~ in the working directory " + dir}
			}
			dir = ctx.PathEval.CleanPath(dir)
		}
		if !filepath.IsAbs(dir) {
			return Finding{Verdict: Unknown, Reason: "the working directory is not an absolute path: " + dir}
		}
	}
	abs := patheval.ResolveRealPath(dir)
	if abs == "" {
		return Finding{Verdict: Unknown, Reason: "working directory does not resolve"}
	}
	if e.Family != "" {
		f, _ := judgeBuildToolVerb(e, abs, ctx)
		return f
	}
	if pathspec.InsideMarkerWorkspace(pathspec.DefaultKinds(), trustedExecMarkerKinds, abs) {
		return Finding{Verdict: Permitted, Reason: "CWD is inside a recognised git/go/pn workspace (ADR 0053's \"executing trusted checkout code\")"}
	}
	return Finding{Verdict: Unknown, Reason: "CWD is not inside any recognised git/go/pn workspace"}
}

// judgeBuildToolVerb judges a build-tool-family EffectExec — see
// TrustedCheckoutExec's own doc comment, "Build-tool family routing"
// section, for the Family/Operation contract and provenance. e.Family
// names the tool basename (e.g. "just"); e.Operation names the invoked
// verb (e.g. "check"). A dynamic verb (a runtime expansion — Dynamic is
// shared across effect kinds exactly like the path/net effects already
// use it) is Unknown, mirroring NetworkAccess/KubeContextPolicy's own
// "dynamic input -> Unknown" first check. Otherwise: no matching
// PolicyContext.BuildToolVerbs entry for (Family, Operation) is Unknown
// ("not operator-declared"). A matching entry's Class then selects one of
// two judged ladders (evalcontract.VerbScopedApproval's own doc comment
// has the full class vocabulary):
//
//   - "" / evalcontract.VerbClassProjectTied: Permitted ONLY when
//     pathspec.DiscoveredVerbs (slice 3ag) independently finds Operation
//     among the verbs a Kind named Family discovers at or above abs —
//     otherwise Unknown ("operator declared it, but the workspace's own
//     files do not currently define it — abstain, never guess", per Q3's
//     ruling and this slice's own brief).
//   - evalcontract.VerbClassInstallableReference (tc-8og1 item 3 sub-slice
//     5): Permitted when, and ONLY when, Operation is itself shaped like a
//     LOCAL flake reference (isLocalFlakeInstallable) — the operator's
//     declaration is sufficient by itself here (no independent discovery
//     exists for a Nix installable, per Q1), but a non-local reference
//     (a remote/registry-resolved installable) stays Unknown even when
//     declared — see evalcontract.VerbClassInstallableReference's own doc
//     comment for why.
//
// Any OTHER Class value is Unknown ("not yet judged by this policy").
func judgeBuildToolVerb(e cmddesc.Effect, abs string, ctx PolicyContext) (Finding, bool) {
	// A call of a configured recipe runner is judged by the runner default
	// alone (ADR 0144, decision 1); the operator's verb declarations and the
	// workspace's own verbs are not consulted for it.
	if e.RunnerJudged {
		return judgeRunnerEffect(e), true
	}
	if e.Dynamic {
		return Finding{Verdict: Unknown, Reason: "verb is a runtime expansion"}, true
	}
	entry, found := findVerbScopedApproval(ctx.BuildToolVerbs, e.Family, e.Operation)
	if !found {
		return Finding{Verdict: Unknown, Reason: fmt.Sprintf("no operator declaration for %s verb %q", e.Family, e.Operation)}, true
	}
	class := entry.Class
	if class == "" {
		class = evalcontract.VerbClassProjectTied
	}
	switch class {
	case evalcontract.VerbClassProjectTied:
		if workspaceVouchesForVerb(pathspec.DefaultKinds(), abs, e.Family, e.Operation) {
			return Finding{Verdict: Permitted, Reason: fmt.Sprintf("workspace's own %s declaration defines %q as a project-tied verb", e.Family, e.Operation)}, true
		}
		return Finding{Verdict: Unknown, Reason: fmt.Sprintf("%s verb %q is operator-declared project-tied, but no %s file at or above CWD defines it — abstaining rather than guessing", e.Family, e.Operation, e.Family)}, true
	case evalcontract.VerbClassInstallableReference:
		if isLocalFlakeInstallable(e.Operation) {
			return Finding{Verdict: Permitted, Reason: fmt.Sprintf("operator declared %s installable %q vetted (a local flake reference — no independent workspace confirmation exists for flake.nix apps, per Q1's ruling, so the declaration alone governs)", e.Family, e.Operation)}, true
		}
		return Finding{Verdict: Unknown, Reason: fmt.Sprintf("%s installable %q is not a local flake reference (only \".\" and \".#<attr>\" are modeled by this policy); a remote or registry-resolved installable is deliberately out of scope even when operator-declared", e.Family, e.Operation)}, true
	default:
		return Finding{Verdict: Unknown, Reason: fmt.Sprintf("verb class %q is not yet judged by this policy", class)}, true
	}
}

// isLocalFlakeInstallable reports whether s — a `nix run` installable
// operand, captured verbatim as Effect.Operation (tc-8og1 item 3 sub-slice
// 5) — is one of the two flake-reference spellings
// evalcontract.VerbClassInstallableReference judges: the bare
// current-directory flakeref "." (nix's own default when no installable is
// given at all — see cmddesc's nixRunSchema.DefaultVerb doc comment) or a
// "."-relative attribute selector on it, ".#<attr>" (attr may itself carry
// a "^<output>" output selector, e.g. ".#foo^bin" — this function does not
// parse further than the "."/".#"" prefix; the full attr/output text is
// compared verbatim against the operator's declared Verb string by
// findVerbScopedApproval's exact-match lookup, upstream of this call).
//
// Every OTHER syntactically valid nix installable is deliberately treated
// as NOT local, even where a human might call some of them "local enough":
// a relative/absolute PATH flakeref ("./sub", "../sib", "path:...", "/abs")
// — these could point at a flake OUTSIDE the current project tree, or
// require path-arithmetic this function does not attempt; an INDIRECT
// flakeref (a bare registry id like "nixpkgs" or "blender-bin", with or
// without "#attr") — resolved through the (mutable, operator/global)
// flake registry, not project content; a URL-schemed flakeref (github:,
// gitlab:, sourcehut:, git+https:, git+ssh:, tarball:, flake:...) — an
// explicit remote fetch; or a raw /nix/store path. See
// evalcontract.VerbClassInstallableReference's own doc comment for why
// this scope is deliberately narrow (a documented follow-up, not a gap
// found and left unaddressed by accident).
func isLocalFlakeInstallable(s string) bool {
	if s == "." {
		return true
	}
	return strings.HasPrefix(s, ".#")
}

// findVerbScopedApproval returns the first BuildToolVerbs entry matching
// (tool, verb) exactly, or ok=false when none does.
func findVerbScopedApproval(entries []evalcontract.VerbScopedApproval, tool, verb string) (entry evalcontract.VerbScopedApproval, ok bool) {
	for _, e := range entries {
		if e.Tool == tool && e.Verb == verb {
			return e, true
		}
	}
	return evalcontract.VerbScopedApproval{}, false
}

// workspaceVouchesForVerb reports whether pathspec.DiscoveredVerbs finds
// verb among the verbs a Kind named tool discovers at or above abs — the
// "WORKSPACE vouches ... literally defined in-project" check Q3's ruling
// calls for. An empty verb never matches (no operator entry should ever
// have an empty Verb reach here in practice, but this keeps the function
// total and fail-safe on its own).
func workspaceVouchesForVerb(kinds []pathspec.Kind, abs, tool, verb string) bool {
	if verb == "" {
		return false
	}
	for _, vs := range pathspec.DiscoveredVerbs(kinds, abs) {
		if vs.Kind != tool {
			continue
		}
		for _, v := range vs.Verbs {
			if v == verb {
				return true
			}
		}
	}
	return false
}

// isPlainRemoteName reports whether s looks like a configured git remote name
// (as opposed to a URL, a path, or an option-shaped token): non-empty and made
// only of letters, digits and `._-`. It deliberately rejects `/`, `:`, `@`
// and `~`, so `origin` passes while `https://host/x`, `../repo` and
// `git@host:x` do not.
func isPlainRemoteName(s string) bool {
	if s == "" || s[0] == '-' || s[0] == '.' {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

// defaultRemoteResource is the placeholder Resource the git push schema gives
// the implicit default-remote effect of a bare `git push`.
const defaultRemoteResource = "<default-remote>"

// primaryBranchNames are the branch names RemoteMutation treats as a
// repository's primary branch when a delete names one (R6: "deleting the
// primary branch or a tag => REJECT"). The engine has no per-repo primary
// branch signal, so this is the closed conventional set; a delete of any
// other branch is Unknown (abstain), never Permitted.
var primaryBranchNames = map[string]bool{"main": true, "master": true}

// judgeDeleteRef is the R6 delete verdict ladder (packet tc-o14i5.3.10): a
// single-ref delete abstains, EXCEPT deleting the primary branch or a tag,
// which is Forbidden. A delete that names no ref the policy can read
// (`git push --delete origin`) is Unknown.
func judgeDeleteRef(e cmddesc.Effect) Finding {
	for _, ref := range strings.Split(e.DelRefs, "\n") {
		if ref == "" {
			continue
		}
		if strings.HasPrefix(ref, "refs/tags/") {
			return Finding{Verdict: Forbidden, Reason: "deleting tag " + ref + " rewrites published release history (R6)"}
		}
		name := strings.TrimPrefix(ref, "refs/heads/")
		if primaryBranchNames[name] {
			return Finding{Verdict: Forbidden, Reason: "deleting the primary branch " + name + " (R6)"}
		}
	}
	return Finding{Verdict: Unknown, Reason: "deleting a remote ref requires consent (R6: a single-ref delete abstains; only the primary branch or a tag rejects)"}
}

// isGitPushOperation reports whether op is one of the EffectRemote
// Operations a `git push` can produce.
func isGitPushOperation(op string) bool {
	switch op {
	case "push", "push-lease", "push-multiref", "push-bulk", "force-push", "delete-ref":
		return true
	}
	return false
}

// isSSHHostConfigPath reports whether p names one of the ~/.ssh
// host-configuration files, judged on BOTH the cleaned spelling and the
// symlink-resolved one: home-manager links ~/.ssh/config into the nix store,
// where the resolved path no longer looks like a .ssh member and the zone
// ladder would otherwise permit the read.
func isSSHHostConfigPath(pe *patheval.PathEvaluator, p string) bool {
	if secretpath.IsSSHHostConfig(stripGoPackagePattern(p)) {
		return true
	}
	if pe != nil && secretpath.IsSSHHostConfig(pe.CleanPath(p)) {
		return true
	}
	abs := resolvePathAccessAbs(pe, p)
	return abs != "" && secretpath.IsSSHHostConfig(abs)
}

// envFreshLead reports whether component is the fresh-temp-dir marker alone
// or followed by a static absolute suffix ("\x00", "\x00/h").
func envFreshLead(component string) bool {
	rest, ok := strings.CutPrefix(component, cmdparse.EnvFreshTempMarker)
	if !ok {
		return false
	}
	return rest == "" || envIsStaticAbsolutePath(rest)
}

// envResolvedPreserves judges a value cmdparse.ResolveEnvValue resolved: every
// ':'-component must be the caller's own value (the self-reference marker,
// at least once), a static absolute path, or a fresh temp dir. An empty or
// relative component (the working-directory hazard), an ambient variable or
// any unresolved text never reaches here with OK set, or fails here.
func envResolvedPreserves(resolved string) bool {
	preserved := false
	for _, component := range strings.Split(resolved, ":") {
		switch {
		case component == cmdparse.EnvSelfRefMarker:
			preserved = true
		case envFreshLead(component), envIsStaticAbsolutePath(component):
		default:
			return false
		}
	}
	return preserved
}

// envResolvedFreshReplacement: the whole value is one fresh temp directory
// (optionally with a static absolute suffix), with no caller value left.
func envResolvedFreshReplacement(resolved string) bool {
	return !strings.Contains(resolved, ":") && envFreshLead(resolved)
}

// resolvedPathAgentWritable is pathPrependAgentWritable over a resolved
// value: a static component that lands in an agent-writable zone is the same
// hijack whether it was written literally or through an in-command variable.
func resolvedPathAgentWritable(resolved string, ctx PolicyContext) (string, bool) {
	if ctx.PathEval == nil {
		return "", false
	}
	for _, component := range strings.Split(resolved, ":") {
		if !envIsStaticAbsolutePath(component) {
			continue
		}
		if agentWritablePath(ctx, component) {
			return "PATH prepend/append into an agent-writable directory (" + component + ") is a known hijack pattern (Binding decision c)", true
		}
	}
	return "", false
}
