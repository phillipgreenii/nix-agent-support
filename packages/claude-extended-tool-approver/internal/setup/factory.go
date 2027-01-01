package setup

import (
	"os"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/engine"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/patheval"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/assume"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/bgkill"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/buildtools"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/claudetools"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/configrules"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/curl"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/dangerouscmds"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/deniedroots"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/docker"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/envvars"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/gh"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/ghstack"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/git"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/gitdir"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/killprobe"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/killshell"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/kubectl"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/mcp"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/monorepo"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/nix"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/nixoutlink"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/pathsafety"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/pb"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/pgattentionactions"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/pgccaudit"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/pgconnector"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/pgdiskreclaimer"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/pggitlander"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/pggwm"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/pggwmworktree"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/pgnixlogwrapped"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/pgreconcilerepo"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/pgreview"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/pgrouter"
	pingrule "github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/ping"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/pnwf"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/pnworkspace"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/prelandeval"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/primarycommit"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/primarypush"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/rcpreflight"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/recipehumanonly"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/safecmds"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/secrets"
	sqlite3rule "github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/sqlite3"
	sshrule "github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/ssh"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/supportrequest"
	vaultrule "github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/vault"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/webfetch"
)

// NewEngineForCWD constructs a fully-configured engine for the given CWD.
// Used by the evaluate subcommand (offline replay) and by the hook handler when
// no persistent shell store is available. The killshell rule then has no
// ownership store and fails secure (Ask).
func NewEngineForCWD(cwd string) *engine.Engine {
	return newEngineForCWD(cwd, nil, nil)
}

// NewEngineForCWDWithShellStore is like NewEngineForCWD but injects a persistent
// shell-ownership store into the killshell rule, so KillShell of an
// agent-tracked background shell is auto-approved. The live PreToolUse handler
// uses this once it has opened the ask-log store.
func NewEngineForCWDWithShellStore(cwd string, shells killshell.ShellStore) *engine.Engine {
	return newEngineForCWD(cwd, shells, nil)
}

// NewEngineForCWDLive is NewEngineForCWDWithShellStore plus the bgrun job store
// the bgkill rule reads (bgrun's own state directory). The live PreToolUse
// handler uses it; offline replay does not, so the bgkill rule abstains there.
// shells MAY be nil, as for NewEngineForCWD.
func NewEngineForCWDLive(cwd string, shells killshell.ShellStore) *engine.Engine {
	return newEngineForCWD(cwd, shells, bgkill.NewFileStore())
}

// NewEngineForCWDLiveUnattended is NewEngineForCWDLive for a session that has no
// human to answer a permission dialog (hookio.HookInput.IsUnattended): its path
// evaluator is extended with the unattended-only roots (patheval.ExtendForUnattended,
// bead pg2-b1lir W3). The attended constructors never call it, so an interactive
// session's zones are exactly what they were.
func NewEngineForCWDLiveUnattended(cwd string, shells killshell.ShellStore) *engine.Engine {
	cfg := configrules.Load(configrules.DefaultPath())
	return buildEngineForCWD(cwd, shells, bgkill.NewFileStore(), cfg, true)
}

func newEngineForCWD(cwd string, shells killshell.ShellStore, jobs bgkill.JobStore) *engine.Engine {
	// Load the consumer config ONCE PER CALL and inject its structured
	// sub-configs into the kubectl, build-tools, ssh, vault, curl, and monorepo
	// rules (DI, ADR 0033), so the base binary stays generic and all consumer
	// specifics live in rules.json.
	//
	// This function (and therefore NewEngineForCWD / NewEngineForCWDWithShellStore,
	// and the live PreToolUse hook handler in cmd/claude-extended-tool-approver's
	// main.go) is UNCHANGED by pg2-rszk3's replay-path engine cache: it still
	// re-reads rules.json from disk on every call, exactly as before. The hook
	// handler is one process per invocation (main() parses one hookio.HookInput
	// and exits), so it already pays this cost exactly once; the replay cache
	// (EngineCache, in enginecache.go, this package) exists ONLY for the
	// evaluate/baseline/compare CLI subcommands, which replay hundreds of
	// thousands of rows against a small set of distinct CWDs in one process.
	cfg := configrules.Load(configrules.DefaultPath())
	return newEngineForCWDWithConfig(cwd, shells, jobs, cfg)
}

// newEngineForCWDWithConfig is newEngineForCWD with the consumer config
// factored out as a parameter, so EngineCache (enginecache.go, replay-only)
// can supply an already-loaded *configrules.Config once and skip re-parsing
// rules.json for every distinct CWD. Everything else here is still rebuilt
// per CWD: the project-root walk, the path evaluator, the sandbox config read,
// and the ~17 rule modules RuleChain constructs — only the config PARSE is
// shared.
func newEngineForCWDWithConfig(cwd string, shells killshell.ShellStore, jobs bgkill.JobStore, cfg *configrules.Config) *engine.Engine {
	return buildEngineForCWD(cwd, shells, jobs, cfg, false)
}

// buildEngineForCWD is the one constructor body; unattended extends the path
// evaluator with the unattended-only roots and the session's own $TMPDIR.
func buildEngineForCWD(cwd string, shells killshell.ShellStore, jobs bgkill.JobStore, cfg *configrules.Config, unattended bool) *engine.Engine {
	projectRoot := patheval.DetectProjectRoot(cwd)
	pe := patheval.NewWithCWD(projectRoot, cwd)
	if unattended {
		pe.ExtendForUnattended()
	}

	sandboxCfg := patheval.LoadSandboxFilesystemConfig(cwd)
	pe.SetSandboxConfig(sandboxCfg)

	eng := engine.New()
	eng.SetPathEvaluator(pe)
	if os.Getenv("CLAUDE_TOOL_APPROVER_TRACE") == "1" {
		eng.SetTrace(true)
	}

	eng.RegisterRules(RuleChain(eng, pe, cfg, shells, jobs)...)

	return eng
}

// RuleChain is the SINGLE SOURCE OF TRUTH for the production rule chain: which
// rule modules ceta consults and — because engine.Evaluate is first-match-wins —
// in what order. newEngineForCWD is its only production caller; the engine
// integration suite's own harness (internal/engine, package engine_test) builds
// its chain from this same function so the two CANNOT diverge (pg2-v94d7).
//
// Why that matters: a rule absent from the test harness is invisible to every
// integration case, so its first-match-wins ORDERING against its neighbours is
// untested — and ordering is load-bearing here (envvars' scoped Approve is only
// safe because it runs early; an ungated Approve there was measured to become a
// universal auto-approve prefix). Unit tests cannot catch that class of defect:
// it lives in the COMPOSITION, not in any one rule. The `gitdir` rule shipped
// hard, non-overridable Rejects with unit coverage only precisely because the
// harness had hardcoded its own list and omitted it (pg2-3hk7t).
//
// Therefore: register new rules HERE and nowhere else. Do not reintroduce a
// second, hand-maintained rule list in a test.
//
// VOCABULARY, for anyone adding a rule (ADR 0043). A rule returns
// (hookio.RuleResult, error) and the three outcomes are NOT interchangeable:
//
//	hookio.NotApplicable()          "not my business" — the chain CONTINUES. This is
//	                                what almost every pre-ADR-0043 `Abstain` meant,
//	                                and it is what a rule ordered BEFORE another rule
//	                                that owns the input must return.
//	{Decision: NoOpinion, …}, nil   "handled, and my answer is no gate" — TERMINAL.
//	                                Emits {} and STOPS the chain, so no later rule can
//	                                approve. Only pathsafety's agent-config write
//	                                branch uses it today (ADR 0041).
//	{}, someOtherError              "I could not determine" — counted per rule in
//	                                internal/metrics, then the chain continues.
//
// Older comments in this package and in internal/rules still say "Abstain" and
// "Abstains" for the pre-ADR-0043 combined sentinel; read those as not-applicable
// unless the surrounding code says otherwise. The SERIALIZED value is still
// "abstain" for both NoOpinion and an exhausted chain.
//
// eng is passed back in because the recursive rules (nix, kubectl, envvars,
// docker) take the engine as their Evaluator so a nested command/substitution
// body can be re-evaluated through the whole chain. shells MAY be nil — the
// killshell rule then fails secure (Ask). jobs MAY be nil — the bgkill rule then
// never approves (offline replay).
func RuleChain(eng *engine.Engine, pe *patheval.PathEvaluator, cfg *configrules.Config, shells killshell.ShellStore, jobs bgkill.JobStore) []hookio.RuleModule {
	nixRule := nix.NewWithEvaluator(eng)
	dockerRule := docker.New(eng, pe)

	// primary-commit and primary-push share one on-disk resolver (canonical/primary/
	// current-branch detection) so the commit-side and push-side R-6/R-8 guards agree.
	primaryResolver := primarycommit.NewFileResolver()

	return []hookio.RuleModule{
		// pg-attention-actions is FIRST, before config-rules: the chain is first-match
		// per leaf and config-rules approves a consumer's approvedCommands entry
		// argument-blind, so a later position would let such an entry approve
		// `pg-attention-actions run <id> --human`. The rule is reject-unless-exact.
		pgattentionactions.New(),
		// recipe-human-only is SECOND, before config-rules, for the same reason: an
		// approvedCommands entry for a recipe runner would approve the human-only flag
		// and the calls that print a secret argument-blind. Not applicable without a
		// buildtools.recipeRunners entry.
		recipehumanonly.New(cfg.Buildtools.RecipeRunners),
		configrules.NewFromConfig(cfg),
		// denied-roots runs FIRST among the generic security validators (pg2-fxu7k):
		// a fabricated-absolute-root reference (a machine-configured root known not
		// to exist here — CETA_DENIED_ROOTS, populated by the
		// claude-extended-tool-approver home-manager module from
		// phillipgreenii.programs.claude-code.knownAbsentRoots, the same option
		// home/programs/agent-rules already renders into the A-1 prose rule) is a
		// "this cannot be right" signal independent of every other check below, so
		// it should Reject before gitdir/dangerouscmds/secrets spend any effort
		// classifying a path that was never real to begin with. first-match-wins
		// makes ordering the override; a machine with an empty knownAbsentRoots
		// list (the Linux/NixOS default) makes this rule a no-op ErrNotApplicable
		// on every call, so ordering it first costs nothing where it is
		// unconfigured.
		deniedroots.New(pe),
		// Generic security validators run in an early band — after the consumer
		// configrules (so an explicit consumer decision still wins) but before the
		// generic path/command approvers, so a `.git`/dangerous command is never
		// silently approved by pathsafety or safe-commands (hook-support parity).
		// first-match-wins makes ordering the override.
		gitdir.New(),
		dangerouscmds.New(),
		// There is deliberately NO lexical traversal rule here. `pathtraversal`
		// (a `strings.Contains(cmd, "../..")` test over the raw command text ->
		// Ask) was DELETED per the operator ruling recorded in pg2-4yy4r item 6
		// and implemented in pg2-bn7sx: `../..` and variables MUST be accounted
		// for during PATH DETERMINATION, not by a substring test.
		//
		// It was actively HARMFUL, not merely redundant. Running here it preempted
		// `secrets`/`patheval` — which resolve a relative path against the cwd —
		// and substituted its weaker Ask for their `deny`. Measured on the commit
		// before its removal, cwd = this repo, permission_mode=auto:
		//
		//	cat ../.ssh/id_rsa      ask/secrets          (single `../`: rule silent)
		//	cat ../../.ssh/id_rsa   ask/PATH-TRAVERSAL   (masked deny/secrets)
		//
		// And its coverage was an artifact of the literal substring rather than a
		// policy: of five spellings of one `.git/config` read, only the `../..`
		// one was gated (`.git/config`, `./.git/config`, `../.git/config` and the
		// absolute form all reached allow/safe-commands), so an agent one
		// directory shallower got no gate at all. Removal makes the spellings
		// AGREE. Do not reintroduce a lexical traversal rule; if a path needs
		// gating, gate it in the path model (see pg2-dswtg for the `.git` case).
		//
		// secrets runs early (after consumer configrules, before the generic
		// path/command approvers) so a credential/secret-path reference is
		// prompted (Ask) instead of being silently approved by pathsafety or
		// safe-commands (pg2-to8pe). first-match-wins makes ordering the override.
		secrets.New(pe),
		// envvars is DECISIVE for flagged vars and runs before safe-commands so a
		// dangerous `export VAR=…` cannot be re-approved as a bare `export`
		// (pg2-gkd5e). It takes the engine as its Evaluator so a dynamic value's
		// substitution body can be recursed through the full chain.
		envvars.NewWithEvaluator(eng),
		assume.New(),
		new(webfetch.Rule),
		// pg-gwm-worktree MUST precede claudetools (which auto-approves
		// EnterWorktree and Agent) and the git rule (which approves
		// `git worktree add`): first-match-wins, and it denies a raw worktree in
		// a pg-gwm-managed repository unless a logged exception reason is given.
		// It is not-applicable for everything else, including every repository
		// the pg-gwm configuration does not list.
		pggwmworktree.New(),
		// nix-out-link rejects a Nix GC-root out-link (nix build, rebuild tools,
		// --profile, --add-root) outside a swept tmp-root unit (L-6). It MUST
		// precede pathsafety, nix, safecmds, buildtools and pg-nix-log-wrapped
		// (first-match-wins: the nix rule approves `nix build`), and follows
		// configrules so a consumer approvedCommands entry still wins. Not
		// applicable unless CETA_SWEPT_ROOTS names an active root.
		nixoutlink.New(),
		claudetools.New(),
		// killshell gates the (non-Bash) KillShell tool by shell ownership. It is
		// harmless for every other tool (ErrNotApplicable — NOT a terminal NoOpinion,
		// which would shadow path-safety below it), and claudetools is likewise
		// not-applicable on KillShell, so ordering here is safe. shells may be nil
		// (offline replay / no store) — the rule then fails secure (Ask).
		killshell.New(shells),
		pathsafety.New(pe),
		mcp.New(),
		// primary-commit MUST precede the generic git rule (first-match-wins): git
		// approves a plain `git commit`, so primary-commit has to get its verdict in
		// first. That ordering is also why its UNRESOLVED-DIRECTORY branch is a
		// fail-closed Ask (Reject in an auto-approving mode) rather than the fail-open
		// not-applicable the rest of the rule uses — ErrNotApplicable there would let
		// `git -C $WT commit`, whose target repository and branch are unknowable from
		// the command text, fall through to git and be APPROVED. This is the same
		// "identity check the rule could not complete" carve-out ADR 0043's error
		// policy names for killshell (pg2-h2npt).
		primarycommit.New(primaryResolver),
		// primary-push mirrors primary-commit for `git push` advancing the canonical
		// primary. It MUST precede the generic git rule (first-match-wins): git treats a
		// non-force push as an approved subcommand, so primary-push has to hard-deny an
		// auto-approving push-to-primary before git can approve it. The one exception is
		// a PLAIN push (see isPlainPush in primarypush), on which primary-push gives no
		// opinion in every mode so that git approves it.
		primarypush.New(primaryResolver),
		git.New(pe),
		gh.New(gh.NewExecResolver()),
		// gh-stack approves/gates the `gh stack <verb> ...` GitHub CLI extension's
		// command family per the per-subcommand design ruled in bead pg2-s4lzw — see
		// that package's doc comment for the full classification and citations. It
		// MUST come after gh (first-match-wins is not actually load-bearing here: gh's
		// own resource/subcommand switch never matches "stack", so ordering relative
		// to gh is inert today, but placing it immediately after its sibling keeps the
		// gh-family rules together for readability). Like pnworkspace/killprobe/
		// pgccaudit above and below, it takes no consumer config — the classification
		// is fixed and applies uniformly.
		ghstack.New(),
		monorepo.New(pe, cfg.Monorepo),
		nixRule,
		dockerRule,
		// Command-aware classifiers (curl/ssh/vault) are config-driven MECHANISMS
		// (kubectl/buildtools template) fed the rules.json ssh/vault/curl blocks.
		// They report not-applicable on an empty config, so with no injected data
		// they defer to the rest of the chain.
		// They MUST precede safe-commands: once a consumer supplies data, a
		// configured ssh/vault/curl leaf has to be decided by its dedicated rule,
		// not pre-approved by safe-commands as a bare "safe command". safe-commands
		// is currently not-applicable on these executables anyway, but ordering them
		// first makes that guarantee explicit and robust against future safe-list drift.
		curl.New(cfg.Curl).WithEvaluator(pe),
		sshrule.New(cfg.Ssh),
		vaultrule.New(cfg.Vault),
		// pn-workspace approves the routine, non-destructive `pn workspace`
		// subcommand family per operator ruling (Phillip, 2026-09-17, bead
		// pg2-4zyqf/pg2-vlpe1). Unlike curl/ssh/vault immediately above, it takes
		// no consumer config — the base allowlist is fixed and applies
		// uniformly. Ordering relative to safe-commands/build-tools does not
		// matter (neither recognizes "pn" as a basename at all today), but it is
		// placed alongside its command-aware-classifier siblings for readability.
		pnworkspace.New(),
		// pnwf approves/gates the repo-base `pnwf` workforest helper's own command
		// family (pnwf <subcommand> ...) — a DIFFERENT executable than `pn`, invoked
		// directly by phillipg-nix-repo-base's fork-workforest/validate-workforest/
		// land-workforest/cleanup-workforest skills, so pnworkspace's basename check
		// (requires the executable to BE "pn") never matches it. Per-subcommand
		// classification (bead pg2-9w035) — see that package's doc comment. Like
		// pnworkspace/ghstack/killprobe/pgccaudit, it takes no consumer config and
		// ordering relative to its neighbours does not matter ("pnwf" is recognized
		// by no other rule in this chain); placed alongside its sibling pnworkspace
		// for readability.
		pnwf.New(),
		// pg-nix-log-wrapped is a transparent pass-through wrapper (bead tc-ny0h1): it
		// takes the engine as its Evaluator and forwards the verdict of the wrapped
		// command, so it can never launder a nix/darwin-rebuild switch.
		pgnixlogwrapped.NewWithEvaluator(eng),
		// kill-probe approves the narrow `kill -0`/`kill -s 0` null-signal
		// liveness-probe idiom (pg2-z3u4f, ADR 0074) — a runtime-composed shape,
		// not a plugin-prescribed one, so unlike pnworkspace above it needs no
		// operator-ruling citation, just its own self-contained safety argument
		// (see the package doc). It takes no config for the same reason
		// pnworkspace does not: the recognized signal-0 spellings are fixed and
		// apply uniformly, with no per-consumer data to inject. Ordering
		// relative to its neighbours does not matter — `kill` is recognized by
		// no other rule in this chain (dangerouscmds' denylist deliberately
		// excludes it) — it is placed here, alongside pnworkspace, because both
		// are small fixed-allowlist Bash-command classifiers.
		killprobe.New(),
		// bgkill approves `bgkill NAME` for a still-running bgrun job THIS session
		// launched (bead pg2-1kygx, ADR 0104; operator ruling Phillip 2026-10-22).
		// Raw `kill <pid>` stays unapproved. jobs may be nil (offline replay) — the
		// rule then never approves. `bgkill` is recognized by no other rule here, so
		// ordering relative to its neighbours does not matter.
		bgkill.New(jobs),
		// pg-ccaudit approves the first-party pg-ccaudit CLI's command family
		// per its own main.go usage text's read-only/ingest split (bead
		// pg2-xu4aq, follow-up to pg2-amzvw's plugin-conformance-check
		// allowlisting it). Like pnworkspace/killprobe above it takes no
		// consumer config — the classification is fixed and applies
		// uniformly. Ordering relative to its neighbours does not matter:
		// "pg-ccaudit" is recognized by no other rule in this chain.
		pgccaudit.New(),
		// pg-review approves `pg-review agent q`, the one command the unattended
		// analyst runs, mirroring the pg-review command spec (which alone drives
		// only evaluate/replay, not this chain). No consumer config; "pg-review"
		// is recognized by no other rule here.
		pgreview.New(),
		// pg-gwm approves the read-only verbs (list, info, preserved list, config
		// check, reap --dry-run, completion, version), mirroring the pg-gwm command
		// spec, which alone drives only evaluate/replay. The raw-worktree deny is the
		// separate pggwmworktree rule above.
		pggwm.NewWithPaths(pe),
		// pg-router approves `doctor` and `doctor --clauses` from a trusted checkout,
		// mirroring the pg-router command spec, which alone drives only
		// evaluate/replay. Without it a dontAsk session was denied doctor.
		pgrouter.New(),
		// ping approves a bounded ICMP probe (-c or -w, closed numeric operands,
		// one plain destination), mirroring pingSchema, which alone drives only
		// evaluate/replay. "ping" is recognized by no other rule here.
		pingrule.New(),
		// pg-git-lander approves its read-only verbs and the resume forms
		// (--abort/--quit/--continue/--skip) of an interrupted land or rebase,
		// mirroring the pg-git-lander command spec, which alone drives only
		// evaluate/replay. Without it every pg-git-lander call abstained live, so an
		// unattended (dontAsk) lander could not abort a stopped land. Starting a
		// land stays unapproved here.
		pggitlander.New(pe),
		// pg-reconcile-repo approves `pg-reconcile-repo <abs path>` and --help (also under
		// bgrun and after a cd prefix), mirroring pgReconcileRepoSchema, which alone drives
		// only evaluate/replay. Without it the path form abstained live and a dontAsk
		// session was denied it. --check-cmd and --no-check stay unapproved.
		pgreconcilerepo.New(pe),
		// pre-land-eval approves `pre-land-eval [--no-ifd] <abs repo> <ref>` and --help (also
		// under bgrun and after a cd prefix), mirroring preLandEvalSchema, which alone drives
		// only evaluate/replay. Other flags and a third positional stay unapproved.
		prelandeval.New(pe),
		// pb approves the verbs and flags the pb command spec models (actor, drain
		// isolate|reclaim|claim-next, gate create|check|attach-verified-child, unstick), per the
		// operator ruling that skill-prescribed pb commands are auto-approved; the
		// spec alone drives only evaluate/replay, so without it every pb call
		// abstained live and a dontAsk drain session could not isolate a bead.
		// Unmodeled forms (gate check --stale-handler, completion, help) abstain.
		pb.New(),
		// support-request approves the helper's verbs and flags for every session and
		// abstains on decline (operator ruling 2026-12-10: approve everywhere except when
		// declining), mirroring the cmddesc schema, which alone drives only evaluate/replay.
		supportrequest.New(),
		// pg-disk-reclaimer approves its read-only forms (list, --help, and reclaim
		// as a dry run with explicit item ids), per global agent rule C-3; --apply,
		// auto, go-cache-* and a bare reclaim abstain.
		pgdiskreclaimer.New(),
		// pg-connector approves the `pg-connector issue show/comment/update/
		// close` verb family already granted by
		// PG_ROUTER_CCPOOL_HANDLER_CONFIG's allowedTools (bead pg2-s9zh5),
		// authoritatively -- rather than leaving it to Claude Code's own
		// native --allowedTools text-prefix match, which breaks under the
		// escalation-triager's prompt-mandated PG_CONNECTOR_ISSUE_BEADS_DIR=
		// env-var prefix (bead pg2-r848s; see that package's doc comment for
		// the full root-cause account). Like pgccaudit/pnwf above, it
		// takes no consumer config -- the classification mirrors a fixed,
		// already-authorized grant and applies uniformly. Ordering relative
		// to its neighbours does not matter: "pg-connector" is recognized by
		// no other rule in this chain.
		pgconnector.New(),
		// rc-preflight approves/gates the work nix repo's zr-refactor
		// plugin's worktree-pool lifecycle script per its own per-flag
		// classification (bead pg2-o9rcj, follow-up to pg2-xf564) -- see that
		// package's doc comment for the full classification and citations,
		// including why buildtools' verbScopedApprovals structurally cannot
		// resolve rc-preflight's dash-prefixed "subcommands" as a verb. Like
		// pgccaudit/pnwf/ghstack above, it takes no consumer config -- the
		// classification is fixed and applies uniformly. Ordering relative to
		// its neighbours does not matter: "rc-preflight" is recognized by no
		// other rule in this chain.
		rcpreflight.New(),
		// safecmds takes the engine as its Evaluator (pg2-1zrup) so its
		// `xargs sh|bash -c '<script>'` inner-command handling can delegate
		// through the I13 structural entry point (EvaluateStructure) rather than
		// self-recursing on rule-constructed text — mirroring nixRule/dockerRule
		// above and kubectl below.
		safecmds.NewWithEvaluator(eng, pe),
		kubectl.New(eng, pe, cfg.Kubectl),
		buildtools.New(pe, cfg.Buildtools),
		sqlite3rule.New(pe),
	}
}
