package cmddesc

import (
	"fmt"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
)

// EffectKind enumerates the effect vocabulary a policy can judge.
type EffectKind int

const (
	// EffectOpaque is "something happens that the model cannot describe" — a
	// leaf with no schema. It can never be permitted.
	EffectOpaque EffectKind = iota
	// EffectPath is a filesystem access of some class on a path.
	EffectPath
	// EffectProgram is execution of program text in a dialect.
	EffectProgram
	// EffectEnv is a read or set of an environment variable.
	EffectEnv
	// EffectNet is network traffic to/from a host.
	EffectNet
	// EffectStdio is consumption or production of a standard stream.
	EffectStdio
	// EffectRemote is a read or mutation of a resource that lives outside the
	// local filesystem and is reached BY NAME (a git remote today; a k8s
	// context or a cloud bucket later).
	EffectRemote
	// EffectChdir is a change of the SHELL's working directory (cd, slice
	// 3o): Path is the target as written, Dynamic when it is a runtime value.
	// It is a graph-level effect — the builder re-bases later leaves in the
	// same list against it — and a policy judges only whether the target is
	// statically known.
	EffectChdir
	// EffectExec is a build/test TOOL operating ON or WITHIN a trusted
	// checkout (slice 3x; tc-lc8f item 4e, tc-vn5z item 1): either running
	// the checkout's own code (go test's compiled test binary, go
	// generate's //go:generate directives) or writing to the tool's own
	// declared, disposable build cache (go build/vet/fmt/list/env/version/
	// mod's GOCACHE/GOMODCACHE traffic — internal/pathspec/workspace.go's
	// goKind). Deliberately NOT EffectProgram: that kind's own policy
	// (ProgramInterpreted) is unconditionally Permitted once the dialect
	// interpreter has vouched for the text, which is wrong here — this
	// effect is conditional on the invocation running inside a recognised
	// checkout, judged by TrustedCheckoutExec
	// (internal/effectpolicy/policy.go). Detail and Source (Effect's shared
	// free-text fields) carry the human-readable explanation; no new struct
	// field was needed.
	EffectExec
	// EffectKeyMaterial is a REFERENCE (by path) to a credential file used to
	// authenticate a remote connection — ssh/scp's `-i FILE` (slice 3aa,
	// tc-lc8f item 4g; tc-vn5z item 4). It is deliberately distinct from
	// EffectPath: the file's CONTENT is never read/disclosed anywhere this
	// model can observe (it is handed to the local client's own key-exchange
	// machinery), so treating it as an ordinary read would make
	// NoReadOfSecretPath (internal/effectpolicy/policy.go) Forbid every
	// `-i ~/.ssh/id_rsa` invocation outright, which conflates "reference a
	// key to authenticate with" with "disclose a secret's bytes". No policy
	// in DefaultPolicies judges this kind (deliberately — see
	// cmddesc.KindKeyMaterial's own doc comment), so judgeNode's fail-closed
	// fold (effectpolicy/evaluate.go) always treats it as "no policy judges
	// this effect": Insufficient/Abstain, never Approve or Reject, until a
	// future slice reviews key-material references deliberately.
	EffectKeyMaterial
	// EffectConfigKey is a `git config` WRITE of one key (P16, packet
	// tc-o14i5.3.9): ConfigKey/ConfigValue/ConfigScope are the write as
	// given and ConfigClass is the FACT class LookupGitConfigKey assigned
	// (never a verdict - effectpolicy.GitConfigKeyPolicy maps class and
	// scope to one).
	EffectConfigKey
	// EffectConfigSource is a CONFIG SOURCE the invoked tool will load and
	// obey (docket tc-o14i5.3, packet tc-o14i5.3.5, design item e + P13): a
	// file named on the command line (treefmt --config-file, just -f, ssh -F,
	// curl -K, sqlite3 -init, ssh -o Include=) or a flake reference
	// (nix develop|shell installables, Detail "flake-ref"). Path is the
	// source as written and Dynamic marks a runtime expansion. The engine
	// cannot see what the file DIRECTS the tool to do, so effectpolicy's
	// ConfigExecSourcePolicy judges only WHERE it lives (R2 boundary).
	EffectConfigSource
	// EffectExecProgram is an EXEC SOURCE the invoked tool will run (same
	// packet): ssh -o ProxyCommand|LocalCommand|KnownHostsCommand, go -exec/
	// -toolexec, nix --post-build-hook|--option, sqlite3 -cmd, git
	// --exec-path, and the GIT_EXEC_PATH / SSH_ASKPASS* environment names.
	// Program is the command line or path as written. Dialect is "shell"
	// when Program is a command line the interpreter ALSO handed to the
	// graph builder as a shell child (so its own effects are judged), and ""
	// when the engine cannot see what runs (a bare path or opaque text).
	EffectExecProgram
)

// String returns the deterministic kind name.
func (k EffectKind) String() string {
	switch k {
	case EffectOpaque:
		return "opaque"
	case EffectPath:
		return "path"
	case EffectProgram:
		return "program"
	case EffectEnv:
		return "env"
	case EffectNet:
		return "net"
	case EffectStdio:
		return "stdio"
	case EffectRemote:
		return "remote"
	case EffectChdir:
		return "chdir"
	case EffectExec:
		return "exec"
	case EffectKeyMaterial:
		return "key-material"
	case EffectConfigKey:
		return "config-key"
	case EffectConfigSource:
		return "config-source"
	case EffectExecProgram:
		return "exec-program"
	default:
		return "effect-invalid"
	}
}

// PathAccess is the access class of a path effect. It is the EFFECT-level
// vocabulary (what the command does), distinct from patheval's zone
// classification (what the environment allows) which the policies consult.
type PathAccess int

const (
	// AccessRead reads content.
	AccessRead PathAccess = iota
	// AccessCreate creates a new file.
	AccessCreate
	// AccessModify changes an existing file in place (append, edit).
	AccessModify
	// AccessDelete removes a file.
	AccessDelete
	// AccessTruncate truncates and rewrites a file.
	AccessTruncate
	// AccessStat observes a path's METADATA only (existence, name, size,
	// times, mode, link target, a directory's entry names) and never its
	// content: ls, stat, du, readlink, realpath and a find without an action
	// that could touch content. It is deliberately NOT derived from
	// StdoutMetadata (wc and go test carry that flag and read content). It
	// is a pure observation, so IsWrite is false for it.
	AccessStat
)

// String returns the deterministic access name.
func (a PathAccess) String() string {
	switch a {
	case AccessRead:
		return "read"
	case AccessCreate:
		return "create"
	case AccessModify:
		return "modify"
	case AccessDelete:
		return "delete"
	case AccessTruncate:
		return "truncate"
	case AccessStat:
		return "stat"
	default:
		return "access-invalid"
	}
}

// IsWrite reports whether the access class changes the filesystem. Anything
// that is not a pure read is a write, so a class added later fails closed.
func (a PathAccess) IsWrite() bool { return a != AccessRead && a != AccessStat }

// NetDirection is the direction CONTENT flows in a network effect: outbound
// means local content leaves for Host (an upload, a POST body), inbound means
// content arrives from Host (a fetch). Both are the local side connecting out;
// listening for connections is not modeled in this slice.
type NetDirection int

const (
	// NetOutbound: local content flows out to Host.
	NetOutbound NetDirection = iota
	// NetInbound: content flows in from Host.
	NetInbound
)

// String returns the deterministic direction name.
func (d NetDirection) String() string {
	if d == NetInbound {
		return "inbound"
	}
	return "outbound"
}

// StdioStream names a standard stream.
type StdioStream int

const (
	// StreamStdin is standard input.
	StreamStdin StdioStream = iota
	// StreamStdout is standard output.
	StreamStdout
	// StreamStderr is standard error.
	StreamStderr
)

// String returns the deterministic stream name.
func (s StdioStream) String() string {
	switch s {
	case StreamStdin:
		return "stdin"
	case StreamStdout:
		return "stdout"
	case StreamStderr:
		return "stderr"
	default:
		return "stream-invalid"
	}
}

// Effect is one typed, judgeable consequence of running a leaf. Kind selects
// which field group is meaningful; the others stay zero. Source records where a
// path effect came from ("arg <i>", "redirect", "stdin") so a reason can point
// at it.
type Effect struct {
	Kind EffectKind

	// EffectPath fields. Dynamic is true when the path text contains a runtime
	// expansion and so is NOT statically known; policies must treat it as
	// unknown. FromPositional is true when the path came from a POSITIONAL
	// operand (as opposed to a flag's value, a redirection, or a program's
	// dialect interpretation); TransformInPlace keys on it. It is provenance,
	// not identity, so String() does not render it — Source already names the
	// argument index.
	Path           string
	Access         PathAccess
	Dynamic        bool
	Source         string
	FromPositional bool
	// GCRoot is true when the path is a Nix GC root (see OperandRole.GCRoot).
	GCRoot bool
	// CommitCreating is true when this path effect is the git-dir write of a
	// commit-creating verb (ImplicitEffect.CommitCreating): the command
	// records a new commit on the repository's current branch. It is
	// provenance for effectpolicy.CommitOnCanonicalPrimary (operator ruling
	// D3), so String() does not render it.
	CommitCreating bool
	// WorktreeCreating is true when this path effect is the git-dir write of a
	// worktree-creating verb (ImplicitEffect.WorktreeCreating), or the same
	// stamp the adapter gives EnterWorktree and an isolated Agent call. It is
	// provenance for effectpolicy.PgGwmWorktree, so String() does not render it.
	WorktreeCreating bool
	// RefMoving is true when this path effect is the git-dir write of a verb
	// that moves or creates a local branch ref without a commit
	// (ImplicitEffect.RefMoving). It is provenance for
	// effectpolicy.RefMoveOnCanonicalPrimary, so String() does not render it.
	RefMoving bool

	// Remote is the host a PATH effect's target lives on, when the leaf that
	// produced it is inside a REMOTE scope (slice 3aa, tc-lc8f item 4g;
	// tc-vn5z item 4 — an `ssh HOST CMD` child, and anything nested inside
	// it), OR when the effect names a remote operand directly on a leaf that
	// is not itself scoped remote at all (slice 3ad, tc-lc8f item 4i; tc-vn5z
	// item 4 follow-up — scp's `[user@]host:path`/`scp://host/path`
	// operands, which sit on the SAME local `scp` node as an ordinary local
	// path operand, so there is no remote CHILD/scope to stamp through).
	// "" (the default) means the path is local. There are exactly two
	// producers: effectgraph's builder (cmddesc has no notion of "scope"),
	// which stamps every EffectPath on a node whose scope descends from a
	// remote child invocation with that child's host — see build.go's
	// interpret, the "Remote-scope stamping" comment; and cmddesc's own
	// scpInterpreter (interpreter_scp.go), which sets it DIRECTLY on the one
	// operand effect it already knows is remote, since a single scp leaf can
	// mix local and remote operands and the builder's scope-wide stamp would
	// be all-or-nothing. The builder's own stamping loop only OVERWRITES an
	// effect's Remote when the NODE's scope itself is remote (scpInterpreter's
	// node never is), so the two producers never race or double-stamp one
	// effect. Either way, a path policy can tell "this filesystem path is not
	// this process's local filesystem" from the effect alone, without
	// walking the graph itself. See internal/effectpolicy/policy.go's
	// remotePathGuard, the ONE place that reads this field.
	Remote string

	// CWDs and CWDUnknown are the EFFECTIVE working directories of the leaf
	// that produced an EffectExec (bead pg2-xj975), so TrustedCheckoutExec
	// judges the directory the command really runs in, not the request's.
	// The one producer is effectgraph's builder, which threads the cd-tracked
	// directories per list and subshell (build.go, "EXEC WORKING DIRECTORY").
	// CWDs holds EVERY directory the leaf may run in, NUL-joined so Effect
	// stays a comparable type (use SetCWDs/CWDList): more than one when a
	// preceding cd may not have taken effect (after `;` or `||`, inside an if
	// body). Each is as tracked: absolute, `~`-prefixed, or relative when the
	// request cwd was empty. CWDUnknown is true when a preceding cd's target is
	// a runtime value (`cd "$D"`, `cd -`). Empty CWDs with CWDUnknown false
	// means "not stamped" (an effect built outside the graph builder): the
	// reader falls back to the request cwd. Only EffectExec carries these.
	CWDs       string
	CWDUnknown bool

	// RunnerJudged, RunnerApproved and RunnerReason carry the verdict of the
	// recipe runner default on the EffectExec of a configured runner's call
	// (effectpolicy's pre-pass sets them; nothing in cmddesc does). When
	// RunnerJudged is true the verdict replaces the operator's verb-scoped
	// declaration: RunnerApproved is Permitted, otherwise the effect is Unknown
	// with RunnerReason. Provenance, so String() does not render them.
	RunnerJudged   bool
	RunnerApproved bool
	RunnerReason   string

	// EffectProgram fields.
	Program string
	Dialect string

	// EffectEnv fields. EnvSet is true for an assignment, false for a read.
	EnvName string
	EnvSet  bool

	// EnvValue, EnvExpansion and EnvCleared (slice 3an, tc-8og1 item 5;
	// tc-ife3 item 5) carry the ASSIGNMENT'S value, exactly as
	// cmdparse.EnvAssignment classified it, so effectpolicy.EnvAssignment can
	// port internal/rules/envvars.go's hermetic-env-value approval logic
	// (preservesCallerValue / isHermeticEnvReplacement /
	// isHermeticHomeReplacement's mktemp -d idiom) instead of judging the
	// NAME alone. EnvValue is cmdparse.EnvAssignment.Value verbatim (the
	// live engine's own input to LiteralAssignmentValueText); EnvExpansion
	// is that same assignment's Expansion census; EnvCleared is the LEAF's
	// own EnvCleared (true under `env -i`/`env --ignore-environment`), not a
	// per-assignment fact — it is copied onto every EffectEnv the leaf
	// produces because a policy sees one Effect at a time and has no other
	// way to learn it. All three are the zero value for a read (EnvSet ==
	// false) and for export's own KindEnvAssign operand role
	// (interpreter.go's envAssign, reached only for a bare `export NAME`
	// that marks an existing variable exported — cmdparse.liftAssignmentArgs
	// already lifts every literal `NAME=VALUE` export argument into the
	// leaf's EnvVars before cmddesc ever sees it, so envAssign never has a
	// VALUE token to carry here).
	EnvValue     string
	EnvExpansion cmdparse.ExpansionKind
	EnvCleared   bool

	// EnvGitInvoking (docket tc-o14i5.3, packet tc-o14i5.3.3; absorbs
	// tc-j0aa) is true when the LEAF that produced this EffectEnv set
	// invokes git — its Executable's basename is "git", the same fact
	// cmddesc's own registry lookup keys the gitSchema on (registry.go:396,
	// Provenance "git version 2.54.0, git --help / git help git") — and
	// false for every other leaf. It exists for exactly the reason
	// EnvCleared does (see that field's own doc comment): a policy sees one
	// Effect at a time and has no other way to learn a fact about the LEAF
	// that produced it, so effectgraph's builder copies it onto every
	// EffectEnv the leaf produces (build.go's leaf.EnvVars loop, alongside
	// EnvCleared).
	//
	// The one reader is effectpolicy.EnvAssignment's GIT_DIR/GIT_INDEX_FILE
	// handling: tc-j0aa's ask was to narrow an env-prefix refusal so it
	// fires only when the invoked program actually runs git, not on every
	// command that happens to carry the env prefix (e.g.
	// `GIT_DIR=/tmp/x go test ./...`) — this field is exactly that
	// narrowing signal. It deliberately does NOT attempt to recognise a
	// git-invoking WRAPPER (a porcelain tool that shells out to git as a
	// child) — tc-j0aa's own struck-through pre-ruling scope flagged that as
	// an open design question needing a separate decision, and this slice
	// answers only the direct-invocation case its own Validation section
	// tests. Always false for a read (EnvSet == false), matching EnvCleared.
	EnvGitInvoking bool

	// EnvPersistent (pg2-dbrsg) is true when the LEAF that produced this
	// EffectEnv set is an ASSIGNMENT-ONLY statement (`X=v`, no command word).
	// Unlike a prefix assignment (`X=v cmd`, scoped to that one command's
	// environment), such a statement writes the SHELL's own variable, so it
	// reaches EVERY later command in the expression and the shell's own
	// behaviour (word splitting, `cd` lookup, globbing). It is a LEAF fact
	// copied onto each EffectEnv for the same reason EnvCleared and
	// EnvGitInvoking are: a policy sees one Effect at a time. The reader is
	// effectpolicy.EnvAssignment, which refuses a persistent write of a
	// shell-behaviour variable (IFS, CDPATH, ...) and treats a persistent
	// GIT_DIR/GIT_INDEX_FILE as git-invoking (a later git leaf inherits it).
	// Always false for a read and for a prefix assignment.
	EnvPersistent bool

	// EnvLone is true only when the leaf is an assignment-only statement
	// (`X=v`, no command word): the assignment sets a shell variable, which
	// reaches a program's environment only if the name is already exported.
	// It is false for a prefix assignment, an `export`/`read` operand and an
	// `env` operand. effectpolicy.EnvAssignment is the only reader.
	EnvLone bool

	// EnvResolved/EnvResolvedOK/EnvScoped: the PATH/HOME value with its
	// in-command references resolved (cmdparse.ResolveEnvValue; markers
	// cmdparse.EnvSelfRefMarker and cmdparse.EnvFreshTempMarker), set by the
	// graph builder only for PATH and HOME. EnvResolvedOK is false when any
	// part of the value is not provable. EnvScoped is true when the
	// assignment is a prefix scoped to one real command (not a persistent
	// assignment or an assignment builtin). Only effectpolicy.EnvAssignment
	// reads them.
	EnvResolved   string
	EnvResolvedOK bool
	EnvScoped     bool

	// EffectNet fields. Dynamic (shared with the path fields) is true when the
	// URL is a runtime expansion, in which case Host holds the raw text. Method
	// is the request method when the protocol has one ("" otherwise).
	Host      string
	Direction NetDirection
	Method    string

	// NetProducer names WHICH CLIENT PROGRAM produced this EffectNet
	// connection (slice 3ao, tc-8og1 item 4a; tc-hjtb Q1/Q2). It exists
	// because the operator's "Permit outbound connections to a vetted host"
	// ruling (tc-dpfl) was discovered, mid-implementation, to be generic
	// over EVERY EffectNet producer — ssh/scp's defensively-conservative
	// "the connection COULD carry local content out" marking and curl's own
	// CONFIRMED upload (`-d`/`-T`/`--data`, interpreter_curl.go) both set
	// Direction: NetOutbound, and nothing on Effect told
	// effectpolicy.NetworkAccess apart which one it was looking at — a
	// blanket fix would have silently flipped curl_post_vetted
	// (golden_test.go) from Abstain to Approve, a real behavior change never
	// discussed in tc-dpfl. The operator ruled on tc-hjtb (verbatim,
	// 2026-09-08): Q1 "ssh/scp only — add a producer-distinguishing field",
	// Q2 "Yes, move [NoContentFlowToUnvettedNetwork] in lockstep with Q1's
	// scope" — i.e. via this SAME field, not curl uploads generally. "" (the
	// zero value — curl, and any future EffectNet producer that does not set
	// this) keeps the ORIGINAL treatment: NetworkAccess's Outbound+Vetted
	// branch stays Unknown ("upload to a vetted host requires consent") and
	// NoContentFlowToUnvettedNetwork's parallel branch is unaffected. Only
	// "ssh" (interpreter_ssh.go's sshConnection) and "scp"
	// (interpreter_scp.go's scpInterpreter, one per distinct remote host)
	// set this, and only those two values move NetworkAccess's Outbound
	// branch to Permitted for a vetted host — see
	// effectpolicy.isVettedConnectionProducer, the one place this
	// vocabulary is enumerated, so a THIRD producer added later fails
	// closed (Unknown) until deliberately added there too, exactly like
	// Effect.Family's own routing. Kept as a generic open string (not a
	// bool) for the same reason Family is: a future connection-only,
	// never-uploading producer can join the same routing without a new
	// field.
	NetProducer string

	// SSHUsers and SSHOptions are the ssh/scp connection facts the operator's
	// user and password-option policy judges (effectpolicy.SSHAuthPolicy), set
	// only on an EffectNet whose NetProducer is "ssh" or "scp". SSHUsers holds
	// the distinct lower-cased login users the invocation names, from any
	// spelling (see sshAuthFacts); SSHOptions holds every `-o` option as
	// lower-cased `key=value`. Both are SSHAuthSep-joined so Effect stays
	// comparable; use SSHUserList/SSHOptionList.
	SSHUsers   string
	SSHOptions string

	// EffectStdio fields. Metadata is true when only metadata (not content)
	// flows on the stream.
	Stream   StdioStream
	Metadata bool

	// EffectRemote fields. Resource is the token as given (a remote name like
	// "origin", or a URL); Operation is a small OPEN vocabulary ("push",
	// "force-push", "delete-ref" today) naming what happens to it. Dynamic
	// (shared with the path/net fields) is true when the resource is not
	// statically known (an implicit default remote, resolved from config at
	// runtime). DryRun is true when a dry-run flag (TransformDryRun) applied
	// to this effect — slice 3w (tc-lc8f item 4d; tc-ife3 item 2): a dry run
	// no longer ERASES a remote-mutation effect, it MARKS it, so a
	// forbidden-class operation (force-push, delete-ref) survives to
	// RemoteMutation's policy as a distinct, judgeable state instead of
	// vanishing into an automatic Approve. Marking (rather than deleting)
	// also makes the mark ORDER-INDEPENDENT: retargetRemote (TransformForce/
	// TransformDeleteRef) rewrites only Operation, so DryRun set before a
	// force/delete retarget survives it unchanged, and DryRun set after one
	// still lands on the already-retargeted Operation — either flag order on
	// the command line reaches the same final (Operation, DryRun) pair. It
	// is field-general (not remote-specific in name) in case a future
	// dry-runnable effect kind needs the same marker, though only
	// EffectRemote sets it today.
	Resource  string
	Operation string
	DryRun    bool

	// Refs and DelRefs (packet tc-o14i5.3.10, R6) are the git refs a `git push`
	// remote effect names, newline-separated (a string, not a slice, so Effect
	// stays comparable): Refs are plain `src[:dst]` ref operands, DelRefs the
	// refs being deleted (`:dst` refspecs, or every ref once --delete applied).
	// They are FACTS; effectpolicy.RemoteMutation judges "delete-ref" by them.
	Refs    string
	DelRefs string

	// Family marks WHICH remote-effect FAMILY produced this EffectRemote
	// (slice 3y, tc-lc8f item 4f; tc-vn5z item 3): empty (the zero value,
	// used by every pre-existing producer — git's remote positional, bd's
	// implicit "beads"/"dolt" effects) keeps the ORIGINAL routing, judged
	// unconditionally by effectpolicy.RemoteMutation's fixed Operation
	// vocabulary ("read"/"mutate"/"push"/... always mean the same verdict).
	// "kubectl" (cmddesc/registry_breadth.go's kubectl schema family) routes
	// instead to effectpolicy.KubeContextPolicy, which RemoteMutation
	// explicitly excludes (see its own doc comment) — kubectl's Operation
	// vocabulary ("read"/"mutation"/"exec") is judged PER KUBE CONTEXT
	// (Resource, for a Family=="kubectl" effect, holds the context NAME —
	// see cmddesc's kubectlInterpreter for how it gets there), not by a
	// fixed table, which RemoteMutation's unconditional cases cannot
	// express. Kept as a generic string (not a bool) so a future
	// context-bearing remote family can reuse the same routing without a
	// new field.
	Family string

	// RemotePersistent (P8, docket tc-o14i5.3, packet tc-o14i5.3.4, Binding
	// decision "d": "exec into persistent containers/pods = remote-persistent
	// scope") is true for a Family=="kubectl" EffectRemote whose Operation
	// is "exec" AND the verb attaches to an EXISTING, already-running
	// container/pod (`kubectl exec`, `kubectl attach` — kubectl's own
	// --help text: "exec: Execute a command in a container", "attach:
	// Attach to a running container") rather than one that starts a NEW,
	// throwaway session of its own (`kubectl debug` creates a fresh
	// ephemeral debug container; `kubectl port-forward`/`kubectl proxy`
	// forward traffic rather than running a command inside a container at
	// all — see kubectlExecClassVerb, registry_breadth.go, for the full
	// per-verb classification and its citations). It is field-general (not
	// exec-specific in name) in case a future remote family needs the same
	// marker, though only kubectl's exec-class verbs set it true today; the
	// zero value (false) is exactly today's PRE-EXISTING behavior for every
	// other producer, so this field is purely additive.
	//
	// effectpolicy.TargetSpecPolicy is the one reader: a RemotePersistent
	// effect is judged as a MUTATION-class action against the exec target's
	// P8 target-spec class (production => Reject, unlisted => Abstain,
	// trusted-dev => deferred to the effect itself), exactly like an
	// ordinary kubectl "mutation" Operation — see that policy's own doc
	// comment. It is NOT itself a verdict (P14): this field only records
	// WHICH KIND of session was requested.
	RemotePersistent bool

	// RemoteVerb names the narrow, operator-approvable management form a
	// Family=="kubectl" "mutation" effect has, or "" when it has none:
	// "delete-pod" (`kubectl delete pod|pods NAME`, one named pod), "delete-job"
	// (`kubectl delete job|jobs NAME`) or "scale" (`kubectl scale ...`).
	// cmddesc's kubectlInterpreter sets it only for a statically known, plain
	// shape (no --all, -A, selector, file or runtime expansion), so a context
	// rule can approve these verbs without approving every mutation
	// (evalcontract.KubeContextRule.AllowVerbs). It is a fact about the
	// command, not a verdict; String() does not render it.
	RemoteVerb string

	// EffectConfigKey fields (P16). ConfigClass is a GitConfigClass fact and
	// ConfigScope a GitConfigScope; Dynamic (shared) is true when the key or
	// value is a runtime expansion.
	ConfigKey   string
	ConfigValue string
	ConfigClass GitConfigClass
	ConfigScope GitConfigScope
	// ConfigUnset marks a `--unset`/`--unset-all`/`unset` of the key (no value).
	ConfigUnset bool
	// ConfigRepoDir is the `git -C <dir>` directory the write ran under ("" when
	// there is none, so the session working directory applies);
	// ConfigRepoDirDynamic is true when that directory is a runtime value.
	// ConfigCWDShifted is set by the graph builder when an earlier `cd` (or an
	// unknown working directory) means the leaf did not run in the session
	// working directory: a preceding cd is not proof of where a write lands.
	ConfigRepoDir        string
	ConfigRepoDirDynamic bool
	ConfigCWDShifted     bool

	// EffectOpaque detail (and free text for any kind).
	Detail string
}

// String renders the effect deterministically; it is the text used in Mermaid
// labels and decision reasons, so it must depend only on the effect's fields.
func (e Effect) String() string {
	var b strings.Builder
	b.WriteString(e.Kind.String())
	switch e.Kind {
	case EffectPath:
		fmt.Fprintf(&b, ":%s %s", e.Access, e.Path)
		if e.Dynamic {
			b.WriteString(" (dynamic)")
		}
		if e.Remote != "" {
			fmt.Fprintf(&b, " {remote:%s}", e.Remote)
		}
		if e.Source != "" {
			fmt.Fprintf(&b, " [%s]", e.Source)
		}
	case EffectProgram:
		fmt.Fprintf(&b, ":%s %q", e.Dialect, e.Program)
	case EffectEnv:
		if e.EnvSet {
			fmt.Fprintf(&b, ":set %s", e.EnvName)
		} else {
			fmt.Fprintf(&b, ":read %s", e.EnvName)
		}
	case EffectNet:
		fmt.Fprintf(&b, ":%s %s", e.Direction, e.Host)
		if e.Method != "" {
			b.WriteString(" " + e.Method)
		}
		if e.NetProducer != "" {
			fmt.Fprintf(&b, " {%s}", e.NetProducer)
		}
		if e.Dynamic {
			b.WriteString(" (dynamic)")
		}
		if e.Source != "" {
			fmt.Fprintf(&b, " [%s]", e.Source)
		}
	case EffectStdio:
		fmt.Fprintf(&b, ":%s", e.Stream)
		if e.Metadata {
			b.WriteString(" metadata")
		} else {
			b.WriteString(" content")
		}
	case EffectRemote:
		fmt.Fprintf(&b, ":%s %s", e.Operation, e.Resource)
		if e.Family != "" {
			fmt.Fprintf(&b, " {%s}", e.Family)
		}
		if e.RemotePersistent {
			b.WriteString(" (persistent)")
		}
		if e.Dynamic {
			b.WriteString(" (dynamic)")
		}
		if e.DryRun {
			b.WriteString(" (dry-run)")
		}
		if e.DelRefs != "" {
			fmt.Fprintf(&b, " del=%s", strings.ReplaceAll(e.DelRefs, "\n", ","))
		}
		if e.Source != "" {
			fmt.Fprintf(&b, " [%s]", e.Source)
		}
	case EffectChdir:
		fmt.Fprintf(&b, " %s", e.Path)
		if e.Dynamic {
			b.WriteString(" (dynamic)")
		}
		if e.Source != "" {
			fmt.Fprintf(&b, " [%s]", e.Source)
		}
	case EffectExec:
		if e.Source != "" {
			fmt.Fprintf(&b, ": %s", e.Source)
		}
	case EffectConfigKey:
		fmt.Fprintf(&b, ": %s=%q {%s,%s}", e.ConfigKey, e.ConfigValue, e.ConfigScope, e.ConfigClass)
		if e.Dynamic {
			b.WriteString(" (dynamic)")
		}
	case EffectConfigSource:
		fmt.Fprintf(&b, ": %s", e.Path)
		if e.Dynamic {
			b.WriteString(" (dynamic)")
		}
		if e.Source != "" {
			fmt.Fprintf(&b, " [%s]", e.Source)
		}
	case EffectExecProgram:
		fmt.Fprintf(&b, ":%s %q", e.Dialect, e.Program)
		if e.Dynamic {
			b.WriteString(" (dynamic)")
		}
		if e.Source != "" {
			fmt.Fprintf(&b, " [%s]", e.Source)
		}
	case EffectKeyMaterial:
		fmt.Fprintf(&b, ": %s", e.Path)
		if e.Dynamic {
			b.WriteString(" (dynamic)")
		}
		if e.Source != "" {
			fmt.Fprintf(&b, " [%s]", e.Source)
		}
	}
	if e.Detail != "" {
		fmt.Fprintf(&b, " (%s)", e.Detail)
	}
	return b.String()
}

// SetCWDs records dirs as the working directories e may run in (see Effect.CWDs).
func (e *Effect) SetCWDs(dirs []string) { e.CWDs = strings.Join(dirs, "\x00") }

// CWDList returns the working directories recorded by SetCWDs, nil when none.
func (e Effect) CWDList() []string {
	if e.CWDs == "" {
		return nil
	}
	return strings.Split(e.CWDs, "\x00")
}

// SSHUserList returns SSHUsers split into its entries.
func (e Effect) SSHUserList() []string { return splitSSHAuth(e.SSHUsers) }

// SSHOptionList returns SSHOptions split into its entries.
func (e Effect) SSHOptionList() []string { return splitSSHAuth(e.SSHOptions) }

func splitSSHAuth(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, SSHAuthSep)
}
