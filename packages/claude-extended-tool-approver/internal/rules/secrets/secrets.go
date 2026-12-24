// Package secrets prompts (Ask) before any tool call touches a well-known
// credential/secret file, so such reads/writes are never silently
// auto-approved by a later rule — e.g. the safe-commands rule approving
// `cat <readable-path>` where the path is ~/.claude/.credentials (pg2-to8pe).
//
// secretpath.IsSecret is a lexical predicate, so WHICH SPELLING it is handed
// decides what the rule can see. Every path this rule tests is therefore tested
// in two normalizations — as NAMED and symlink-RESOLVED — so a link into a
// credential directory cannot be used to slip the access past it (pg2-cdmb1).
// pathRef holds that contract and the reasoning behind it.
//
// # What is screened, and why it is scoped this way
//
// Settled by the OPERATOR RULING of 2026-08-13 on beads pg2-fhb9q (credential
// coverage was only `secrets` + `.ssh`, so ~/.aws, ~/.gnupg, ~/.kube, ~/.docker
// and ~/.netrc were screened by NOTHING) and pg2-pmk9q (the `secrets` component
// fires on this repo's OWN internal/rules/secrets/ source, so working the CETA
// queue prompts on reading this file). One mechanism settles both.
//
// THE MEASURED ROOT CAUSE, on main @93846155, isolated XDG_DATA_HOME,
// permission_mode=default:
//
//	cat ~/.ssh/id_rsa          -> deny      (.ssh IS in secretpath's dir list)
//	cat ~/.aws/credentials     -> abstain
//	cat ~/.gnupg/secring.gpg   -> abstain
//	cat ~/.kube/config         -> abstain
//	cat ~/.netrc               -> abstain
//
// All five parent directories were ALREADY in the nix-managed
// sandbox.filesystem.denyRead that patheval.LoadSandboxFilesystemConfig loads and
// that this rule already held an evaluator for. They abstained because
// secretpath.IsSecret GATED whether the deny-list was consulted at all: decide()
// only ran on a reference the lexical list had already matched, so a path the Go
// list did not recognize never reached patheval.IsDenyRead. The two lists were not
// redundant — the LEXICAL one sat UPSTREAM of the CONFIGURED one, and that
// inversion was the defect.
//
// The four scoping decisions, each ruled explicitly:
//
//  1. CREDENTIAL DIRECTORIES ARE CONFIG-DRIVEN. The deny-list is consulted for ANY
//     path, independent of secretpath (see configRef). Covering a new credential
//     store is therefore a CONFIG edit, not a code edit — the alternative, a
//     second hardcoded Go list, was rejected because it drifts from the machine
//     config that already names the same directories.
//  2. THE `.env` / `.env.*` ARM STAYS LEXICAL AND REPO-BLIND. Explicitly NOT
//     repo-scoped: a `.env` inside a repo is the most common real credential file
//     an agent reads, so making it config-only would silently retire a live
//     control.
//  3. THE BARE `secrets` COMPONENT IS NOT AN ASK SIGNAL AT ALL — REMOVED
//     ENTIRELY (operator ruling, 2026-09-09, pg2-s39l5, superseding both the
//     git-repo read relaxation this decision used to describe and pg2-n4i7n's
//     narrower Go-source exception on top of it — neither is reachable any
//     more). Ruling, verbatim: "remove the ASK-tier bare path-substring
//     'secrets' check entirely — it flags the tool's own source, not real
//     secrets." A directory or file NAMED "secrets" says nothing about WHAT is
//     stored there — unlike `.ssh`, `.gnupg`, or a named credential basename —
//     and the asklog kept surfacing it against this very rule's own source
//     (secrets.go/secrets_test.go, pg2-pmk9q/pg2-kfyv2) and other
//     role-describing "secrets" trees holding no credential content at all.
//     secretpath.GenericSecretsDir is still a reportable Kind — Classify still
//     tells a caller a bare `secrets` component was seen — but lexicalHit never
//     treats it as a hit; see its doc comment. A REAL credential store that
//     happens to sit under a directory named "secrets" is still caught, just by
//     a MORE SPECIFIC arm: WellKnownSecret (`secrets/.ssh/id_rsa`,
//     `secrets/id_rsa.pem`) or the CONFIG-DRIVEN deny-list (configRef, decision
//     1 above). A "secrets" tree whose contents are NOT independently
//     recognized (`deploy/secrets/token`, `secrets/prod.env`) no longer Asks
//     either, on EITHER direction — covering such a tree now needs an explicit
//     sandbox.filesystem.denyRead/denyWrite entry, exactly like any other
//     credential store decision 1 already requires config for.
//  4. EXTENSION ARMS ARE OUT OF THIS RULE — no `*.p12`, `*.pfx`, `*.keystore`,
//     `service-account*.json` — on false-positive grounds: a repo full of test
//     fixtures named `*.pem` is common. `*.pem`/`*.key` themselves WERE this
//     open question, and pg2-ia640.1 resolved it — UNCONDITIONALLY INCLUDE,
//     accepting the fixture false positives — but the arm lives in
//     secretpath.IsSecret itself (M4 in its doc comment), not here; this rule
//     only screens for it indirectly by calling IsSecret. One measured
//     consequence of that arm landing: `yq`'s `.key` filter token would have
//     newly matched unless carved out below (secretCandidateArgs' "jq", "yq"
//     case) exactly as jq's own filter positional already is. A SECOND,
//     related consequence was measured by pg2-ia640.1's own required runtime
//     audit (replaying the production asklog through before/after binaries)
//     and deliberately left UNFIXED there, filed instead as pg2-e1163: a
//     `git grep -E '\.pem|\.key' ...` PATTERN argument newly matched, because
//     secretCandidateArgs' grep/rg pattern carve-out below was keyed on
//     `filepath.Base(pc.Executable)`, which is "git" for `git grep`, not
//     "grep" — so it fell into the "bd"/"git"/"gh" branch instead, which had
//     no concept of a search pattern. pg2-e1163 (this fix) closes that gap:
//     gitGrepArgs recognizes a `git grep` / `git -C <dir> grep` invocation and
//     routes its args through the SAME cmdparse.SkipGrepPattern carve-out the
//     bare `grep`/`rg` case gets — see gitGrepArgs and secretCandidateArgs
//     below. Nothing else about the "bd"/"git"/"gh" message-arg handling
//     changes.
//
// Decision 3 SUPERSEDES pg2-pmk9q's read-only, git-repo-scoped relaxation
// (2026-08-13) and pg2-n4i7n's narrower Go-source write exemption layered on top
// of it — both are now moot, since the bare `secrets` component never Asks in
// either direction, in or out of a repo, for any file extension. It also
// supersedes pg2-ifbfa's write-side guard for a "secrets"-named tree holding
// nothing else independently recognizable (formerly pinned by
// TestRule_EditingAGenuineCredentialFileStillAsks in secrets_test.go, now folded
// into the "never Asks" coverage there). Nothing about decisions 1, 2 or 4
// changes: a WellKnownSecret match and the config-driven deny-list still apply
// exactly as before, on both reads and writes.
package secrets

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/patheval"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/secretpath"
)

// maxShellUnwrap bounds how deep the rule follows nested `sh -c '<inner>'`
// wrappers when scanning a Bash command for secret paths.
const maxShellUnwrap = 3

// maxResolutions bounds how many symlink resolutions ONE Evaluate may perform
// while scanning a Bash command (see resolvedRef).
//
// The lexical pass is filesystem-free, so the resolving pass is the only part
// whose cost scales with a command's argument count — and it runs precisely on
// the commands the lexical pass cleared, i.e. the overwhelming majority of
// calls. Each resolution is a filepath.EvalSymlinks walk plus, for a path that
// does not exist, one further EvalSymlinks per ancestor, so an unbounded pass
// turns a string check into a per-call stat storm on exactly the calls that gain
// nothing from it.
//
// The cap weakens only the symlink REFINEMENT and never the lexical check: every
// argument of an over-long command line is still tested AS NAMED, which is all
// this rule did before the resolving pass existed. So the failure mode of the cap
// is the pre-existing behavior, not a new hole.
const maxResolutions = 32

// writeTools are the file tools whose access is a write (deny-listing is
// checked against denyWrite rather than denyRead).
var writeTools = map[string]bool{
	"Write": true, "Edit": true, "MultiEdit": true, "Delete": true,
}

// Rule flags tool calls that reference a well-known credential/secret path.
//
// It is registered EARLY in the chain — after the consumer `configrules` (so an
// explicit consumer decision still wins) but before the generic path/command
// approvers `path-safety` and `safe-commands`. The engine's per-leaf evaluation
// is first-match-wins, so this ordering is what lets the rule override a
// downstream Approve.
//
// Decision policy: for a secret path that the user has ALSO deny-listed
// (sandbox.filesystem.denyRead/denyWrite) the rule returns Reject — preserving
// the hard block that path-safety would otherwise give (path-safety runs after
// this rule, so this rule must honor the deny-list itself rather than let its
// Ask silently downgrade the block). For a secret path that is not deny-listed
// it returns Ask: the goal is to replace a silent auto-approval with a human
// prompt, not to hard-block a legitimate read.
type Rule struct {
	pe *patheval.PathEvaluator
}

func New(pe *patheval.PathEvaluator) *Rule { return &Rule{pe: pe} }

func (r *Rule) Name() string { return "secrets" }

func (r *Rule) Evaluate(input *hookio.HookInput) (hookio.RuleResult, error) {
	switch input.ToolName {
	case "Read", "Write", "Edit", "MultiEdit", "Delete":
		path, err := input.FilePath()
		if err != nil {
			return hookio.RuleResult{}, fmt.Errorf("secrets: read file_path: %w", err)
		}
		isWrite := writeTools[input.ToolName]
		if ref, ok := r.pathRef(path, isWrite); ok {
			return r.decide(ref, isWrite), nil
		}
	case "Glob", "Grep":
		path, err := input.SearchPath()
		if err != nil {
			return hookio.RuleResult{}, fmt.Errorf("secrets: read search path: %w", err)
		}
		if ref, ok := r.pathRef(path, false); ok {
			return r.decide(ref, false), nil
		}
	case "Bash":
		leaves, err := hookio.LeavesOf(input)
		if err != nil {
			return hookio.RuleResult{}, fmt.Errorf("secrets: read bash command: %w", err)
		}
		ref, found, malformed := r.bashRef(leaves, input.InCommandVars)
		if malformed {
			// pg2-52eod: a glued flag value's shell quoting could not be
			// resolved (cmdparse.GluedFlagValue's decline, generalized from
			// pg2-mp9oq's one call site), so this rule cannot rule out that it
			// names a credential path. NotApplicable would let a later rule
			// (safe-commands, path-safety) fill the gap with an unqualified
			// Approve exactly as the pre-fix bug did for a bare secret name
			// like `.env`, which safe-commands' zone check never even
			// considers (it is not path-shaped) — so this returns Ask
			// directly, the same "cannot classify — fail closed" verdict
			// decide() gives a classified-but-not-deny-listed reference.
			return hookio.RuleResult{
				Decision: hookio.Ask,
				Reason:   "a glued flag value has shell quoting this rule cannot resolve, so it cannot rule out a credential/secret reference — prompting instead of auto-approving",
				Module:   r.Name(),
			}, nil
		}
		if found {
			// Bash read/write intent is ambiguous per-argument; treat as a
			// read for deny-list purposes (the bead is about reads).
			return r.decide(ref, false), nil
		}
	}
	// NOT-APPLICABLE, not NoOpinion: this rule exists to stop path-safety and
	// safe-commands (both registered AFTER it) from silently approving a
	// credential path, so on a path it did NOT match those rules MUST still be
	// reached (ADR 0043's Decision, point 2 — Shape B).
	//
	// The three malformed-input branches above used to land HERE, on this one
	// shared return, so "no secret path in this call" and "I could not read the
	// tool input" were the same value — the gitdir dual-meaning defect in a second
	// place. They are now genuine errors, recorded per rule, and the chain still
	// continues, so the decision is unchanged.
	return hookio.NotApplicable()
}

// secretRef is a path reference that matched secretpath.IsSecret. It carries the
// form the call NAMED as well as — only when it was the symlink-resolved form
// that matched — what that name resolves to, so the decision reason can name the
// indirection a reader of the asklog would otherwise have to reconstruct.
type secretRef struct {
	named    string
	resolved string // "" when the named form itself matched
}

// describe renders the reference for a decision reason. For a named-form match
// it is the name alone, byte-identical to what this rule emitted before the
// resolving pass existed.
func (ref secretRef) describe() string {
	if ref.resolved == "" {
		return ref.named
	}
	return ref.named + " -> " + ref.resolved
}

// candidateMatch tests one candidate path string for secret-ness. The rule runs
// THREE of them over the same candidates — lexicalRef, then resolvedRef, then
// configRef — so the traversal is written once (see firstSecretRef).
//
// Each is built for one Evaluate and closes over that call's ACCESS DIRECTION,
// because two of the three answers depend on it: the in-repo relaxation of the
// generic `secrets` arm applies to reads only, and the deny-list has separate
// read and write halves.
type candidateMatch func(string) (secretRef, bool)

// pathRef tests a path a tool call NAMES against the lexical classifier in BOTH
// normalizations, mirroring pathsafety's isAgentConfigWrite (pathsafety.go): the
// path as NAMED, and the symlink-RESOLVED path. Either matching is a hit — the
// named form so a credential file that is ITSELF a symlink still matches (its
// target is typically not in a credential directory), the resolved form so a
// symlink elsewhere pointing INTO a credential directory cannot be used to slip
// the access past this rule (`~/mykeys/id_rsa -> ~/.ssh/id_rsa`).
//
// The named form is the RAW string, not eval.CleanPath(path) as pathsafety uses.
// The two differ deliberately: pathsafety's predicate inspects a path's parent
// directory, so it needs an absolutized path, whereas secretpath.IsSecret is
// purely lexical and matches the `~/`, `$VAR/` and cwd-relative spellings
// directly. Keeping the named form raw also keeps it working with a nil
// evaluator, which is a supported configuration here (see resolve).
//
// A RESOLVED PATH IS CLASSIFIED WHEREVER IT LANDS — there is no check that it
// stays inside the project root, the workspace, or any other known zone. That is
// deliberate, and it is the point: the shape most worth catching is a link out of
// the workspace to credentials that live outside it (`~/mykeys ->
// /Volumes/backup/.ssh`), so a zone gate would reopen the bypass for exactly the
// worst case. It is also safe in the only direction that matters — this rule's
// output is Ask, or Reject when the user has deny-listed the path, and NEVER
// Approve — so classifying an out-of-zone resolution can only ADD a prompt, never
// grant access. Whether the file is reachable at all is patheval.Evaluate's
// question, and it is asked later by path-safety.
//
// Resolution is UNCONDITIONAL here, with none of the gating bashRef applies: a
// file tool's `file_path` and a search tool's `path` ARE paths by the tool's own
// contract, and there is exactly one of them per call, so neither the
// path-shapedness question nor the resolution budget arises.
//
// The CONFIG arm runs last, for the same reason bashRef orders its passes that
// way: it can only fire where both lexical forms declined, so it only ever
// converts an Abstain into a Reject.
func (r *Rule) pathRef(path string, isWrite bool) (secretRef, bool) {
	if path == "" {
		return secretRef{}, false
	}
	if r.lexicalHit(path) {
		return secretRef{named: path}, true
	}
	if ref, ok := r.resolvedForm(path); ok {
		return ref, true
	}
	if r.denyListed(path, isWrite) {
		return secretRef{named: path}, true
	}
	return secretRef{}, false
}

// bashRef returns the first secret path referenced by a Bash command, testing the
// same normalizations as pathRef but in THREE SEPARATE PASSES over the command:
// every candidate as NAMED first; only if that finds nothing, the candidates worth
// RESOLVING; and only if that finds nothing either, the candidates the user has
// DENY-LISTED.
//
// The pass split is load-bearing in two ways, so it must not be collapsed into a
// per-candidate `named || resolved || denied`:
//
//   - It makes the change strictly additive. A command whose lexical pass hits
//     selects the SAME first reference it always did, so its decision — including
//     the Reject that a deny-listed reference earns — is unchanged. Only commands
//     that used to Abstain can move, and they can only move to Ask or Reject.
//     Interleaved, a resolved hit on an early argument could outrank a deny-listed
//     named hit on a later one and downgrade that Reject to an Ask.
//   - It keeps the filesystem out of the hit path as far as possible: neither the
//     resolving pass nor the deny-list pass runs for a command the cheap pass
//     already answered. The cheap pass is no longer filesystem-FREE in every case
//     (see lexicalHit), but it touches the filesystem only where the generic
//     `secrets` arm matched — never on the majority path.
//
// EACH RESOLVING PASS GETS ITS OWN maxResolutions BUDGET rather than sharing one.
// They resolve the SAME candidate strings, so the second pass's walks are
// cache-warm repeats of the first's and the real cost is far below 2x; sharing one
// budget would instead let a long argument list spend the whole allowance on pass
// 2 and silently disable the deny-list pass, which is the fail-OPEN direction for
// a control the user configured explicitly.
//
// vars is hookio.HookInput.InCommandVars — the shell variables THIS SAME
// expression's own earlier text binds to a literal value (pg2-wq3ki),
// engine-computed per leaf. It is threaded into EVERY ONE of the three
// passes below (see expandCandidate): a candidate that is a
// `$NAME`/`${NAME}…` reference to one of these is tested against its BOUND
// VALUE, not its unexpanded text (pg2-q5ogr — see lexicalRef's doc for why
// this was missing, and why the fix could not be confined to the lexical
// pass alone: patheval's own path cleaning silently substitutes an unknown
// `$NAME` with the EMPTY string via os.ExpandEnv rather than leaving it
// unexpanded, so resolvedRef's and configRef's filesystem-touching passes
// could otherwise still classify the mangled remainder as a plausible, but
// entirely wrong, absolute path).
func (r *Rule) bashRef(leaves []cmdparse.ParsedCommand, vars map[string]string) (ref secretRef, found bool, malformed bool) {
	// Bash read/write intent is ambiguous per-argument, so every candidate is
	// judged as a READ for the CONFIG arm (configRef/denyListed) — the only
	// place `isWrite` still matters on this route, now that lexicalHit's
	// GenericSecretsDir relaxation (and the read/write split it needed) is gone
	// entirely (pg2-s39l5). A deny-listed path is still screened correctly:
	// denyRead-only coverage is the intended, narrower behavior for a Bash
	// command whose direction cannot be determined from the argument alone.
	const isWrite = false
	// shellCScriptCache is shared by all three passes below (pg2-k1c91). Each
	// pass independently needs to descend into any `bash`/`sh -c` leaf's
	// script argument (see firstSecretRefIn), and before this cache existed
	// each pass called cmdparse.Parse on that SAME script text itself —
	// three re-parses of one string per Evaluate, measured at 533 corpus rows
	// (guard3_parsecount_test.go's knownGuard3Residual class 2; LOWERING.md's
	// Guard 3 (I7) section). The cache makes the first pass to reach a given
	// script text pay for the parse and the other two reuse the result,
	// purely an efficiency change: cmdparse.Parse is a pure function of its
	// argument, so which pass parses it first cannot affect what any pass
	// sees.
	cache := newShellCScriptCache()
	// pg2-52eod: malformed is checked BEFORE match ever runs inside firstSecretRef,
	// so it is deterministic per COMMAND, not per candidateMatch — every pass would
	// report the same malformed verdict for the same cmd. The first pass that finds
	// EITHER a match OR a malformed value short-circuits the remaining passes.
	if ref, found, malformed := firstSecretRefIn(cache, leaves, maxShellUnwrap, r.lexicalRef(vars)); found || malformed {
		return ref, found, malformed
	}
	if r.pe == nil {
		return secretRef{}, false, false
	}
	resolveBudget := maxResolutions
	if ref, found, malformed := firstSecretRefIn(cache, leaves, maxShellUnwrap, r.resolvedRef(&resolveBudget, vars)); found || malformed {
		return ref, found, malformed
	}
	denyBudget := maxResolutions
	return firstSecretRefIn(cache, leaves, maxShellUnwrap, r.configRef(&denyBudget, isWrite, vars))
}

// expandCandidate substitutes a shell-variable reference (`$NAME`/`${NAME}…`,
// whole or as a prefix) that THIS SAME command's own earlier text binds to a
// literal value, returning the substituted text when cmdparse.ExpandInCommand
// can fully resolve it and path UNCHANGED otherwise (pg2-q5ogr). It is the
// one seam all three of bashRef's passes call before doing whatever
// filesystem/config work that pass already does, so every pass judges the
// SAME real path when one exists — see lexicalRef's doc for why leaving even
// one pass on the raw, still-variable-shaped text reopens the bug this
// function exists to close.
//
// A candidate with no resolvable binding — no "$" at all, an unknown name, a
// `$(…)`, a backtick, a glob, or a leading `~` — comes back byte-identical to
// path (ExpandInCommand's own fail-safe default), so a command with nothing
// for vars to resolve is completely unaffected: every existing caller's
// behaviour before this bead is preserved exactly.
func expandCandidate(path string, vars map[string]string) string {
	if expanded, ok := cmdparse.ExpandInCommand(path, vars); ok {
		return expanded
	}
	return path
}

// shellCScriptCache memoizes cmdparse.Parse for the descent into a nested
// `bash`/`sh -c '<inner>'` script body (see firstSecretRefIn/shellDashC), so
// bashRef's three independent candidate-match passes over the same leaves —
// lexicalRef, resolvedRef, configRef — share ONE parse of any such script
// they each need to look inside, instead of each calling cmdparse.Parse on
// the identical text (pg2-k1c91; the fixed half of guard3_parsecount_test.go's
// knownGuard3Residual class 2 / LOWERING.md's Guard 3 (I7) section).
//
// Keying purely on the raw script text is safe REGARDLESS of which pass or
// recursion depth reaches it first: cmdparse.Parse is a pure function of its
// argument (the same purity property IsFreshTempDirAssignment's own doc
// relies on for its memoization), so the cached result is identical to
// whatever a fresh parse would have produced.
//
// One instance is created per bashRef call — i.e. per Bash Evaluate — and
// never shared beyond it, so there is no cross-call staleness to reason
// about and no lifetime beyond a single hook decision.
type shellCScriptCache struct {
	leaves map[string][]cmdparse.ParsedCommand
}

func newShellCScriptCache() *shellCScriptCache {
	return &shellCScriptCache{leaves: map[string][]cmdparse.ParsedCommand{}}
}

// parse returns cmdparse.Parse(script), computing and caching it on the
// first call for a given script text and returning the cached slice on every
// later call for that same text.
func (c *shellCScriptCache) parse(script string) []cmdparse.ParsedCommand {
	if leaves, ok := c.leaves[script]; ok {
		return leaves
	}
	leaves := cmdparse.Parse(script)
	c.leaves[script] = leaves
	return leaves
}

// lexicalRef is the lexical candidate test: the candidate exactly as the call
// named it, run through lexicalHit — or, when the candidate is a shell
// variable reference (`$NAME`/`${NAME}…`, whole or as a prefix) that THIS SAME
// command's own earlier text binds to a literal value, the candidate with
// that binding substituted in (pg2-q5ogr).
//
// WHY THIS WAS NEEDED (historical motivation; the mechanism still matters even
// though the specific bug it fixed, decision 3's now-removed in-repo
// relaxation, is gone — pg2-s39l5). A bare candidate string can be a shell
// variable reference the ENGINE already knows the bound value of
// (hookio.HookInput.InCommandVars / cmdparse.ExpandInCommand, pg2-wq3ki) — e.g.
// `P=~/.ssh; cat $P/id_rsa` binds `$P` to a real path THIS SAME command's own
// earlier text assigns. Without expanding it first, lexicalHit would see only
// the literal, un-substituted text `$P/id_rsa`, which secretpath.Classify does
// not recognize as anything — a false Abstain on a plainly WellKnownSecret
// path (`~/.ssh/id_rsa`) once $P's binding is applied. Every OTHER candidate
// shape (a literal path, a path already symlink-resolved by resolvedRef) is
// unaffected — only a candidate that is itself an unexpanded shell-variable
// reference needs this.
//
// THE FIX REUSES THE EXISTING SEAM RATHER THAN BUILDING A NEW ONE.
// hookio.HookInput.InCommandVars / cmdparse.ExpandInCommand (pg2-wq3ki)
// already solve exactly this — resolving a $NAME the SAME expression's own
// earlier text assigns a literal, engine-computed once per leaf — and
// internal/rules/safecmds already reused it for its own path guard
// (pg2-yeli3; see its TestSafecmds_InCommandLiteralRelief_* tests for the
// identical shape). vars here is that same map, threaded down from Evaluate
// through bashRef. ExpandInCommand's own fail-safe defaults carry over
// unchanged — an unknown name, a `$(…)`, a backtick, a glob, or a leading `~`
// all report ok=false, and this then falls back to testing the ORIGINAL
// candidate text exactly as bashRef did before this bead, so a command with
// no resolvable binding (the overwhelming majority — vars is nil whenever the
// engine found no qualifying assignment) is completely unaffected.
//
// EVERY ONE OF bashRef's THREE PASSES NEEDS THIS, not just this lexical one —
// see expandCandidate's doc.
func (r *Rule) lexicalRef(vars map[string]string) candidateMatch {
	return func(path string) (secretRef, bool) {
		candidate := expandCandidate(path, vars)
		if !r.lexicalHit(candidate) {
			return secretRef{}, false
		}
		if candidate != path {
			// Mirror resolvedForm's reporting: the reason names both the text the
			// call used and what it resolved to, so an asklog reader is not left
			// to reconstruct the substitution themselves.
			return secretRef{named: path, resolved: candidate}, true
		}
		return secretRef{named: path}, true
	}
}

// lexicalHit applies secretpath's classification, counting only a
// WellKnownSecret match as a hit.
//
// secretpath.GenericSecretsDir — the bare, ROLE-DESCRIBING `secrets` path
// component alone, with no other recognized signal — is DELIBERATELY EXCLUDED,
// by the operator's 2026-09-09 ruling on pg2-s39l5 (see the package comment's
// decision 3). It used to gate an Ask that a git-repo read relaxed (pg2-pmk9q)
// and a Go-source file exempted on both directions (pg2-n4i7n) — both of those
// mechanisms are now gone rather than gated, because the asklog kept surfacing
// the bare component against this very rule's own source
// (secrets.go/secrets_test.go) and other role-describing "secrets" trees with
// no credential content at all: "secrets" alone says nothing about WHAT is
// stored there, unlike `.ssh`, `.gnupg`, or a named credential basename.
//
// A real credential store that happens to sit under a directory named
// "secrets" is still caught — just by a MORE SPECIFIC arm: WellKnownSecret
// (`secrets/.ssh/id_rsa`, `secrets/id_rsa.pem`) or the CONFIG-DRIVEN deny-list
// (configRef). Only the WEAKEST, name-alone signal is dropped. A "secrets"
// tree whose contents are NOT independently recognized (`deploy/secrets/token`,
// `secrets/prod.env`) no longer Asks either, on EITHER direction — covering
// such a tree now needs an explicit sandbox.filesystem.denyRead/denyWrite
// entry, exactly like any other credential store already needed one for.
//
// This function no longer needs `isWrite` or the filesystem at all: unlike
// before pg2-s39l5, it is now a pure function of secretpath.Classify.
func (r *Rule) lexicalHit(path string) bool {
	return secretpath.Classify(path) == secretpath.WellKnownSecret
}

// resolvedRef builds the resolving candidate test for one Evaluate, spending from
// a shared budget (maxResolutions).
//
// It resolves only PATH-SHAPED candidates. A Bash argument is not necessarily a
// path — which is the whole reason secretCandidateArgs exists — and resolution
// ABSOLUTIZES against the cwd, so resolving a bare word would reclassify it as a
// file in the current directory: `kubectl get secrets` would resolve `secrets` to
// `<cwd>/secrets` and match the secrets/ directory arm, which is precisely the
// false-positive class pg2-ia640.2 removed.
//
// The cost of that bound, stated plainly: a bare-basename symlink in the cwd
// (`cat mykey` where `./mykey -> ~/.ssh/id_rsa`) is NOT resolved and so is not
// detected. Closing it means resolving every bare word of every command, which
// buys back that false-positive class and the stat storm together. A path-shaped
// spelling of the same link IS caught, including `./mykey`.
//
// vars is expandCandidate's substitution map (pg2-q5ogr): the candidate is
// substituted BEFORE the isPathShaped gate and the resolve call, so a
// `$NAME`-prefixed candidate this SAME command binds to a literal value is
// resolved from its real value rather than from patheval.cleanPath's
// os.ExpandEnv-mangled reading of the raw text (see lexicalRef's doc for the
// measured false-Ask that reading produced). named on the returned reference
// stays the ORIGINAL, unexpanded path — what the call actually wrote — so the
// substitution is invisible in the reason text unless resolve() ALSO finds a
// further symlink indirection worth reporting.
func (r *Rule) resolvedRef(budget *int, vars map[string]string) candidateMatch {
	return func(path string) (secretRef, bool) {
		candidate := expandCandidate(path, vars)
		if *budget <= 0 || !isPathShaped(candidate) {
			return secretRef{}, false
		}
		*budget--
		resolved := r.resolve(candidate)
		if resolved == "" || !r.lexicalHit(resolved) {
			return secretRef{}, false
		}
		return secretRef{named: path, resolved: resolved}, true
	}
}

// resolvedForm tests the symlink-resolved form of path.
func (r *Rule) resolvedForm(path string) (secretRef, bool) {
	resolved := r.resolve(path)
	if resolved == "" || !r.lexicalHit(resolved) {
		return secretRef{}, false
	}
	return secretRef{named: path, resolved: resolved}, true
}

// configRef is the CONFIG-DRIVEN candidate test: a path the user has deny-listed
// for THIS direction of access, whether or not any lexical arm recognizes it.
//
// This is the arm that makes credential-directory coverage a CONFIG edit rather
// than a code edit (the package comment's decision 1). It is also the arm that
// closes the measured hole: before it existed, secretpath.IsSecret gated whether
// the deny-list was consulted at all, so `cat ~/.aws/credentials` abstained even
// though `.aws` was deny-listed. path-safety consults the deny-list too, but only
// for the FILE and SEARCH tools — a Bash argument path never reaches it, so for
// Bash this rule is the only place the deny-list can be applied.
//
// IT IS GATED ON isPathShaped, for exactly the reason resolvedRef is and with more
// force: IsDenyRead ABSOLUTIZES against the cwd, so a bare word would be
// reclassified as a file in the current directory. With a cwd anywhere under a
// deny-listed tree, `kubectl get secrets` would resolve `secrets` to
// `<cwd>/secrets`, land inside that tree and hard-REJECT — a false positive worse
// than the pg2-ia640.2 class, since a Reject cannot be waved through.
//
// vars is expandCandidate's substitution map (pg2-q5ogr), applied for the SAME
// reason resolvedRef takes it: IsDenyRead/IsDenyWrite resolve through
// patheval.cleanPath too, so a `$NAME`-prefixed candidate would otherwise be
// deny-listed (or cleared) against the os.ExpandEnv-mangled reading of the raw
// text rather than the value this command actually binds.
func (r *Rule) configRef(budget *int, isWrite bool, vars map[string]string) candidateMatch {
	return func(path string) (secretRef, bool) {
		candidate := expandCandidate(path, vars)
		if *budget <= 0 || !isPathShaped(candidate) {
			return secretRef{}, false
		}
		*budget--
		if !r.denyListed(candidate, isWrite) {
			return secretRef{}, false
		}
		return secretRef{named: path}, true
	}
}

// denyListed reports whether the user's sandbox.filesystem deny-list blocks this
// direction of access to path. It is the single place the read/write halves of the
// deny-list are selected between, so configRef's screen and decide's verdict
// cannot disagree about which half applies.
//
// READS AND WRITES ARE DELIBERATELY NOT UNIONED. A path in denyRead only is not
// blocked for writing here, matching path-safety's own split — denyWrite is the
// key that governs writes, and answering a write with the read list would make the
// two rules disagree about the same config.
func (r *Rule) denyListed(path string, isWrite bool) bool {
	if r.pe == nil {
		return false
	}
	if isWrite {
		return r.pe.IsDenyWrite(path)
	}
	return r.pe.IsDenyRead(path)
}

// resolve returns the symlink-resolved absolute form of path, or "" when no
// resolved form can be produced.
//
// A NIL EVALUATOR IS A SUPPORTED CONFIGURATION and is what makes this rule
// cwd-independent (ad-hoc per-row A/B harnesses construct it that way — see
// pg2-faaq2). Resolution needs the evaluator's cwd and home to expand a relative
// or `~`-prefixed path, so with a nil evaluator it DEGRADES: "" here means the
// resolved-form check simply never matches, the named-form check still runs, and
// the rule behaves exactly as it did before this pass existed. It must not panic
// and must not skip the named form.
//
// "" is also what the evaluator itself returns for a path that cannot be resolved
// at all — a broken symlink, or an unexpanded variable — and it is handled the
// same way, since secretpath.IsSecret("") is false.
func (r *Rule) resolve(path string) string {
	if r.pe == nil {
		return ""
	}
	return r.pe.ResolvePath(path)
}

// isPathShaped reports whether a candidate looks like a filesystem path rather
// than a bare word: it contains a separator, or begins with `~` or `$` (a home or
// variable reference the evaluator expands into one). See resolvedRef for why the
// resolving pass is gated on this and the named pass is not.
func isPathShaped(path string) bool {
	return strings.Contains(path, "/") ||
		strings.HasPrefix(path, "~") ||
		strings.HasPrefix(path, "$")
}

// decide returns Reject when the referenced secret is one the user has
// deny-listed for the relevant access, otherwise Ask.
//
// The deny-list is consulted with the NAMED form: patheval's IsDenyRead /
// IsDenyWrite resolve symlinks themselves, so a symlink into a deny-listed
// directory is already covered and pre-resolving here would gain nothing.
//
// A reference the CONFIG arm found (configRef) necessarily takes the Reject
// branch, since that arm's whole screen is this same predicate. The re-check is
// kept rather than short-circuited so there is ONE place the verdict is decided:
// every arm hands decide a reference and decide alone chooses Reject vs Ask.
func (r *Rule) decide(ref secretRef, isWrite bool) hookio.RuleResult {
	if r.denyListed(ref.named, isWrite) {
		return hookio.RuleResult{
			Decision: hookio.Reject,
			Reason:   "credential/secret path is deny-listed: " + ref.describe(),
			Module:   r.Name(),
		}
	}
	return hookio.RuleResult{
		Decision: hookio.Ask,
		Reason:   "references credential/secret path " + ref.describe() + " — prompting instead of auto-approving",
		Module:   r.Name(),
	}
}

// firstSecretRef returns the first reference in the command that match accepts —
// whether an argument or an I/O redirection target (e.g. `cat < secrets/x`) — and
// separately reports malformed: whether ANY glued flag value along the way carried
// shell quoting that could not be resolved (pg2-52eod). It also descends one
// `sh`/`bash -c '<inner>'` level at a time (up to depth) so the check cannot be
// trivially bypassed by wrapping the read in a shell string.
//
// match is the candidate test — lexicalRef, resolvedRef or configRef. The
// traversal is identical for all three, and bashRef runs it once per pass —
// cache is bashRef's single shellCScriptCache, threaded through so all three
// passes' descents into the SAME `-c` script text share one parse of it
// (pg2-k1c91) rather than each calling cmdparse.Parse itself.
//
// malformed IS CHECKED BEFORE match EVER RUNS, so it is the SAME verdict on every
// one of bashRef's three passes for the same command — it does not depend on which
// candidateMatch was supplied. found and malformed are therefore mutually exclusive
// in practice (a malformed value returns immediately, before any match call), but
// both are reported explicitly rather than folding "cannot classify" into "not
// found": a caller that dropped the distinction would let the malformed subset fall
// through to secrets.Rule's NotApplicable exactly like an ordinary non-match — the
// P0 bypass this bead exists to close. See GluedFlagValue's doc for why this
// primitive is now the single source of the unwrap, and for the measured
// `grep --file='.env' x.log` row this centralization fixes.
func firstSecretRef(cache *shellCScriptCache, cmd string, depth int, match candidateMatch) (ref secretRef, found bool, malformed bool) {
	return firstSecretRefIn(cache, cache.parse(cmd), depth, match)
}

// firstSecretRefIn is firstSecretRef's core, over an ALREADY-PARSED leaf set
// rather than a text `cmd` to re-parse — ADR 0039 step 3's fix for the
// OUTERMOST call: bashRef used to hand this function the same round-tripped
// command text three times (once per candidateMatch pass), each re-parsing
// identically. bashRef now parses once (through hookio.LeavesOf, which
// reads the engine's already-threaded structure when available) and calls
// this directly.
//
// The RECURSIVE `sh`/`bash -c` descent below still goes through
// firstSecretRef, not this function directly, because `inner` is a shell
// string extracted from an ARGUMENT value, genuinely new text the engine's
// own parse never saw. It is no longer a FRESH parse on every call, though
// (pg2-k1c91): firstSecretRef now asks cache for it, so the descent is
// parsed once per distinct script text per bashRef call — shared across
// bashRef's three passes — rather than once per pass.
func firstSecretRefIn(cache *shellCScriptCache, leaves []cmdparse.ParsedCommand, depth int, match candidateMatch) (ref secretRef, found bool, malformed bool) {
	for _, pc := range leaves {
		if depth > 0 {
			if inner, ok := shellDashC(pc); ok {
				if ref, found, malformed := firstSecretRef(cache, inner, depth-1, match); found || malformed {
					return ref, found, malformed
				}
				continue
			}
		}
		// AN `--opt=value` TOKEN IS TESTED BY ITS VALUE, NOT SKIPPED WHOLE
		// (pg2-cu3ro). isFlag below is right that a flag NAME is not a filename,
		// but `--file=<path>` is ONE argv token, so skipping the token discarded
		// the path with it and `git commit --file=~/.ssh/id_rsa` measured ALLOW
		// while both `-F` and the space-separated `--file` measured DENY. The
		// space form only ever worked because the path was a SEPARATE token that
		// isFlag does not match, i.e. the coverage was incidental to the spelling.
		//
		// secretCandidateArgs runs FIRST, which is what keeps this loop from
		// re-opening the false positives its siblings closed: SkipMessageArgs
		// already drops a `--reason=<prose>` token whole (its own equalsFlagName
		// branch), and the grep/rg and jq skippers have already removed their
		// value-flag operands in both spellings. So a glued token that reaches
		// here is one no carve-out claims, and its value is a candidate path.
		// argsMalformed reports the grep/rg branch's OWN glued-flag decline
		// (cmdparse.SkipGrepPattern, e.g. `grep --file='.env'x'.env' x.log`) —
		// a value this loop never even sees as a `--flag=value` token, because
		// SkipGrepPattern already reduced it to a bare candidate.
		args, argsMalformed := secretCandidateArgs(pc)
		if argsMalformed {
			return secretRef{}, false, true
		}
		for _, arg := range args {
			// THE VALUE HALF IS UNWRAPPED by cmdparse.GluedFlagValue ITSELF
			// (pg2-52eod centralizes what used to be a per-call-site
			// cmdparse.UnwrapGluedQuotes call here, pg2-6f2gu). GluedFlagValue's
			// own doc records the measured rows this fixed and the audit that
			// resolved the DRY-vs-blast-radius tradeoff pg2-9zgso and pg2-6f2gu
			// each declined to close, because cmdparse.SkipGrepPattern's own
			// consequences (see argsMalformed above) had never been reviewed.
			//
			// malformed is GluedFlagValue's decline signal for a value an unwrap
			// could not resolve (double-wrapped, an interior wrapper character,
			// a mismatched quote pair). It MUST be treated as "cannot classify —
			// fail closed", never as an ordinary non-match: falling through to
			// `match(value)` on a still quote-wrapped value would silently miss
			// a real secret reference the same way the pre-fix bug did, and
			// falling through to `continue` would report it as "no secret path
			// in this call" when the true answer is "unknown."
			if value, glued, isMalformed := cmdparse.GluedFlagValue(arg); glued {
				if isMalformed {
					return secretRef{}, false, true
				}
				value, _ = cmdparse.ResolveMixedQuotes(value)
				if ref, ok := match(value); ok {
					return ref, true, false
				}
				continue
			}
			if isFlag(arg) {
				continue
			}
			// A mixed-quoted word (`''.env`) is tested as the shell resolves it.
			if resolved, ok := cmdparse.ResolveMixedQuotes(arg); ok {
				arg = resolved
			}
			if ref, ok := match(arg); ok {
				return ref, true, false
			}
		}
		for _, redir := range pc.Redirections {
			if ref, ok := match(redir.Path); ok {
				return ref, true, false
			}
		}
	}
	return secretRef{}, false, false
}

// secretCandidateArgs returns the subset of a command's arguments that could be
// FILE-path references worth testing against secretpath.IsSecret — filtering out
// arguments that merely LOOK path-like but are not files, which is what produced
// the grep/rg/jq false positives (pg2-ia640.2), and — for yq — the pg2-ia640.1
// false positive described below:
//
//   - grep/rg: the positional search PATTERN and value-flag values (a bare .env
//     pattern, `-e .env`, `-f .env`, `rg -g '*.env'`) are not searched files.
//   - jq/yq: the value-flag arguments (`--arg x .env`) and the bare FILTER
//     program (the first positional, e.g. `.credentials`, or `.key` once
//     pg2-ia640.1's M4 suffix arm existed) are not files. The filter is only
//     exempt when it IS a positional — with -f/--from-file the filter comes
//     from a file and the first positional is instead an INPUT file, so it is
//     kept (avoids missing a secret input file). yq REUSES jq's helpers
//     wholesale (SkipJqValueFlags, jqFilterFromFile, dropFirstPositional)
//     rather than getting its own table: yq (mikefarah/yq, this rule's target
//     — see safecmds' isYqInPlace doc for the version this repo verified
//     against) shares jq's `[flags] EXPRESSION [FILES...]` positional shape,
//     so the SAME first-positional-is-the-filter carve-out applies. jq's
//     `--arg`/`--argjson`/`--indent`/`-f`/`--from-file` value-flag tables are
//     harmless no-ops for yq, which does not define those flags, so reuse
//     costs nothing beyond the (already-accepted) risk that a future yq
//     version defines a same-named flag with different arity — the identical
//     risk profile jq's own tables already carry release-to-release.
//     MOTIVATING CASE: `yq '.key' file.yaml` — without this carve-out, M4's
//     unconditional `*.key` suffix match makes the bare filter token `.key`
//     itself look like a secret basename, and the whole invocation would
//     newly Ask on every yq call shaped like this, independent of whether
//     `file.yaml` is itself secret.
//   - bd/git/gh: the value of a MESSAGE flag (`bd close --reason <prose>`,
//     `bd create --title/--description <prose>`, `git commit -m <prose>`,
//     `gh pr comment --body <prose>`) and the trailing body positional of
//     `bd comment <id> <body>` are free text, not files (pg2-ia640.5). The
//     enumerated flag/positional boundary lives in cmdparse.SkipMessageArgs.
//   - git grep (pg2-e1163): `git grep ...` / `git -C <dir> grep ...` is
//     recognized by gitGrepArgs and its args are routed through the SAME
//     cmdparse.SkipGrepPattern carve-out the bare grep/rg case above gets —
//     the positional search PATTERN is not a file for `git grep` any more
//     than it is for bare `grep`. This is narrowly scoped to the literal
//     "grep" subcommand; no other git subcommand's argument handling changes.
//   - bb (tc-3bmy): the SAME free-text-is-not-a-file principle as the bd/git/gh
//     arm above, but bb has no message FLAGS at all — its prose is the bare
//     positional of `bb note <id> <text>` / `bb comment add <target-id>
//     <text>` / `bb add <title>` / `bb task create <title>`, or the value half
//     of `--set`/`--set-json <field>=<value>` for a known prose field
//     (body.title, body.description, body.text). The enumerated shape lives in
//     cmdparse.SkipBBProseArgs.
//
// WHY THE MESSAGE CARVE-OUT IS NOT A BYPASS. A message value is STORED AS TEXT:
// the command never opens, executes or transmits it as a path, so a credential
// path spelled inside one grants no access whatsoever — while prompting on it
// costs the human a paragraph-length retype (the ~40-line bead comment of asklog
// row 325419). Every way of getting the FILE'S CONTENT into such a message is a
// DIFFERENT construct in the same command, and each is still checked:
// `< secrets/x` is a redirection (firstSecretRef tests pc.Redirections),
// `"$(cat ~/.ssh/id_rsa)"` is a substitution body the ENGINE recurses into as its
// own evaluation unit, `bash -lc '<inner>'` is unwrapped by shellDashC, and
// `-F`/`--file`/`--body-file` read the message FROM a path — which is exactly why
// those flags are absent from the message tables. The skip is also keyed on an
// ENUMERATED, CLOSED set of executables, so it cannot leak to a command that does
// open its arguments (`cp ~/.ssh/id_rsa /tmp` is unaffected).
// secretCandidateArgs' second return, malformed, reports cmdparse.SkipGrepPattern's
// pg2-52eod decline signal for the grep/rg branch — a glued file-flag value whose
// shell quoting it could not resolve — and, since pg2-e1163, for a "git" command
// that gitGrepArgs recognizes as `git grep ...`, which routes through the exact
// same SkipGrepPattern call. It is false for every other branch (including a
// "git" command gitGrepArgs does NOT recognize as `git grep`), since none of them
// route through SkipGrepPattern's own GluedFlagValue call; the plain
// default/bd/git(non-grep)/gh/jq/yq branches hand their args to firstSecretRef's
// OWN GluedFlagValue call unchanged, which carries its own malformed detection
// already.
func secretCandidateArgs(pc cmdparse.ParsedCommand) (args []string, malformed bool) {
	switch filepath.Base(pc.Executable) {
	case "grep", "rg":
		return cmdparse.SkipGrepPattern(filepath.Base(pc.Executable), pc.Args)
	case "jq", "yq":
		// yq (mikefarah/yq) shares jq's `[flags] EXPRESSION [FILES...]` shape,
		// so its FILTER positional needs the identical carve-out jq gets — see
		// secretCandidateArgs' doc for why this reuse was added (pg2-ia640.1)
		// and jqFilterFromFile's doc for the one place the reuse is imprecise.
		args := cmdparse.SkipJqValueFlags(pc.Args)
		if !jqFilterFromFile(pc.Args) {
			args = dropFirstPositional(args)
		}
		return args, false
	case "bd", "git", "gh":
		exe := filepath.Base(pc.Executable)
		if exe == "git" {
			// pg2-e1163: `git grep ...` shares grep's own positional-PATTERN
			// shape, which SkipMessageArgs below has no concept of at all — it
			// only strips MESSAGE flag values, so the regex pattern of
			// `git grep -E '\.pem|\.key' ...` reached secretpath.IsSecret
			// unfiltered and tripped M4's unconditional suffix rule. Recognize
			// ONLY the literal `git grep` / `git -C <dir> grep` shape (see
			// gitGrepArgs) and route it through the SAME carve-out the bare
			// grep/rg case gets above — every other git subcommand keeps going
			// through SkipMessageArgs, unchanged.
			if grepArgs, ok := gitGrepArgs(pc.Args); ok {
				return cmdparse.SkipGrepPattern("grep", grepArgs)
			}
			// pg2-zybju: `git ls-files` only LISTS tracked names, so its pathspec
			// operands are not files being read — see gitLsFilesDirs. Only the
			// `-C <dir>` operands stay candidates.
			if dirs, ok := gitLsFilesDirs(pc.Args); ok {
				return dirs, false
			}
			// pg2-1bzov: the carve-out is off here (some option may OPEN a file),
			// so every operand is screened as before — but `-X.envrc` is ONE token
			// that firstSecretRefIn skips as a flag, so its glued file value is
			// surfaced as an operand too, giving it the same verdict as the
			// separated `-X .envrc`.
			if files, malformed := gitLsFilesGluedExcludeFiles(pc.Args); malformed {
				return nil, true
			} else if len(files) > 0 {
				return append(cmdparse.SkipMessageArgs(exe, pc.Args), files...), false
			}
		}
		return cmdparse.SkipMessageArgs(exe, pc.Args), false
	case "bb":
		// tc-3bmy: bb (the beads-like task tool) has the same underlying
		// prose-read-as-a-path problem the bd/git/gh case above fixes, but a
		// different shape — bb has no --description/--notes/--reason/--title
		// NAMED FLAGS at all, so it cannot share messageFlags/SkipMessageArgs.
		// Its prose is a bare POSITIONAL (`bb note <id> <text>`, `bb comment
		// add <target-id> <text>`, `bb add <title>`, `bb task create <title>`)
		// or the value half of `--set`/`--set-json <field>=<value>` for a
		// known prose field. See cmdparse.SkipBBProseArgs' doc (next to
		// bbSetProseFields/bbProseIndex) for the full enumeration and how it
		// was verified against bb's actual CLI.
		return cmdparse.SkipBBProseArgs(pc.Args), false
	case "xargs":
		// pg2-b0qcjc: `xargs -a.env cat` is ONE short-flag token that
		// firstSecretRefIn skips as a flag, so the file xargs itself opens never
		// reached the screen, while `xargs -a .env cat` and `cat .env` did.
		// Surface each glued -a value as an operand too (every other token is
		// still screened as before, so this only ADDS candidates).
		args := append([]string(nil), pc.Args...)
		for _, a := range pc.Args {
			if v, ok := xargsGluedArgFile(a); ok {
				args = append(args, v)
			}
		}
		return args, false
	default:
		return pc.Args, false
	}
}

// xargsGluedArgFile returns the FILE of a short-flag token that glues xargs'
// -a value on, as `-a<file>` or inside a cluster of value-less flags such as
// `-0a<file>` (xargs' no-value short flags are 0, r, t, p, x and o). A token
// where -a is not last-in-cluster-after-no-value-flags, or carries no glued
// text, yields ok=false; it is the same walk safecmds' xargs parser does, kept
// deliberately narrow because a false negative here is a missed secret.
func xargsGluedArgFile(arg string) (string, bool) {
	if len(arg) < 2 || arg[0] != '-' || arg[1] == '-' {
		return "", false
	}
	for j := 1; j < len(arg); j++ {
		switch c := arg[j]; {
		case strings.IndexByte("0rtpxo", c) >= 0:
			continue
		case c == 'a':
			if rest := arg[j+1:]; rest != "" {
				return rest, true
			}
			return "", false
		default:
			return "", false
		}
	}
	return "", false
}

// gitGrepArgs reports whether pc.Args — a "git" command's arguments — spell a
// `git grep ...` invocation, optionally preceded by one or more leading
// `-C <dir>` pairs. It consumes each `-C <dir>` pair positionally (mirroring
// cmdparse's own stripGitDashC in parser.go, which keeps that seam's
// git-subcommand detection scoped to "-C" alone rather than a general "skip
// any leading global option" scan — see its doc for why a broader scan is
// the wrong tradeoff there) and then checks whether the NEXT token is
// literally "grep". Nothing in the reproducers this fixes (pg2-e1163) needs
// any other global flag recognized, so a git invocation using some other
// global flag before "grep" (e.g. `git -c foo grep …`) is NOT recognized here
// and falls back to the ordinary SkipMessageArgs handling — a false-negative
// (a missed carve-out, costing one extra Ask) rather than a false-positive,
// which is the safe direction for this table to be incomplete in. This is the
// SAME "-C is the one global flag this file bothers to recognize" tradeoff
// gitTakesMessage's own doc comment already makes for the message-flag case.
//
// When it IS a `git grep` shape, it returns the args that FOLLOW the "grep"
// token — exactly the slice a bare `grep` invocation's own pc.Args would
// carry — so the caller can hand them to cmdparse.SkipGrepPattern("grep", …)
// unchanged. When it is not (a trailing bare `-C` with no operand, or a
// subcommand other than "grep"), ok is false and the caller must fall back to
// its normal git handling (SkipMessageArgs).
func gitGrepArgs(args []string) (grepArgs []string, ok bool) {
	i := 0
	for i < len(args) && args[i] == "-C" {
		if i+1 >= len(args) {
			return nil, false // trailing bare -C, no operand: not a recognizable git-grep call
		}
		i += 2
	}
	if i < len(args) && args[i] == "grep" {
		return args[i+1:], true
	}
	return nil, false
}

// gitLsFilesDirs recognizes a `git [-C <dir>]... ls-files ...` invocation that only
// LISTS names and returns the `-C` directory operands, the only arguments of such a
// call that remain candidates. ok is false for every other shape, which keeps its
// normal handling.
//
// WHY THE OPERANDS ARE NOT READS. `git ls-files [options] [--] [<pathspec>...]`
// prints the names (and metadata: object ids, stages, eol info) of the tracked,
// untracked or ignored files that MATCH its pathspecs. It never opens one or prints
// its content, so `git ls-files -- .env.yarn */.env.yarn` is an existence check.
// Treating `.env.yarn` as a secret READ made this rule ask about it, and in an
// unattended session that Ask became a denial of a benign command (measured on a
// real review worker, pg2-zybju).
//
// WHAT STAYS A CANDIDATE.
//   - The `-C <dir>` operands: git enters that directory, and this rule has always
//     screened it.
//   - EVERYTHING, when any option could make git OPEN a named file: `-X <file>`,
//     `--exclude-from=<file>` and `--exclude-per-directory=<name>` read the file as
//     exclude patterns. git accepts any unambiguous abbreviation of a long option, so
//     every `--e...` long option (which also covers the harmless `--exclude-standard`
//     and `--eol`) and a glued `-X<file>` makes this return ok=false: an extra
//     prompt, never a missed read.
//
// SCOPE. Only the literal `ls-files` subcommand, for the same reason gitGrepArgs is
// scoped to `grep`: `git diff -- .env`, `git show`, `git log -p` and `git add` PRINT
// or STAGE content, so their operands keep being screened. `git status` and
// `git ls-tree` also list names only, but no false positive has been measured for
// them, so they are left alone on purpose.
func gitLsFilesDirs(args []string) (dirs []string, ok bool) {
	dirs, rest, ok := gitLsFilesOperands(args)
	if !ok {
		return nil, false
	}
	for _, a := range rest {
		if (isShortFlagCluster(a) && strings.Contains(a, "X")) || strings.HasPrefix(a, "--e") {
			return nil, false
		}
	}
	return dirs, true
}

// gitLsFilesOperands recognizes a `git [-C <dir>]... ls-files ...` invocation and
// returns the `-C` directory operands plus every argument after the `ls-files` token.
// ok is false for any other shape (including a trailing bare `-C`).
func gitLsFilesOperands(args []string) (dirs, rest []string, ok bool) {
	i := 0
	for i < len(args) && args[i] == "-C" {
		if i+1 >= len(args) {
			return nil, nil, false // trailing bare -C, no operand: not a recognizable ls-files call
		}
		dirs = append(dirs, args[i+1])
		i += 2
	}
	if i >= len(args) || args[i] != "ls-files" {
		return nil, nil, false
	}
	return dirs, args[i+1:], true
}

// isShortFlagCluster reports whether arg is a single-dash short-option token
// (`-X.envrc`, `-oX.envrc`, `-o`), as opposed to a `--long` option, a bare `-` or a
// non-flag.
func isShortFlagCluster(arg string) bool {
	return len(arg) >= 2 && arg[0] == '-' && arg[1] != '-'
}

// gitLsFilesGluedExcludeFiles returns the FILE operands that a `git ls-files` call
// names through a short-option cluster that GLUES the value to `-X`: `-X.envrc`, or
// `-oX.envrc`, where git reads `.envrc` as exclude patterns exactly as it does for the
// separated `-X .envrc`. The separated form's file is its own argv token, which the
// operand loop already screens (the carve-out is off whenever a `-X` is present, see
// gitLsFilesDirs); the glued form is ONE token that the loop would skip as a flag, so
// the value half is surfaced here as a candidate. A `-X` that ends its cluster has no
// glued value and yields nothing (its file is the next token).
//
// The value is the text after the FIRST `X` of the cluster, matching how git's option
// parser treats a cluster (an option that takes a value consumes the rest of the
// token). A lowercase `-x<pattern>` carries a pattern, not a file, and is not matched.
// Where `-x` precedes an `X` inside one cluster the "value" is really part of that
// pattern; screening it anyway is the fail-safe direction (an extra prompt, never a
// missed read). malformed is the cmdparse.GluedFlagValue-style decline for a value
// whose shell quoting could not be resolved: the caller must fail closed.
func gitLsFilesGluedExcludeFiles(args []string) (files []string, malformed bool) {
	_, rest, ok := gitLsFilesOperands(args)
	if !ok {
		return nil, false
	}
	for _, a := range rest {
		if !isShortFlagCluster(a) {
			continue
		}
		_, value, found := strings.Cut(a, "X")
		if !found || value == "" {
			continue
		}
		unwrapped := cmdparse.UnwrapGluedQuotes(value)
		if unwrapped == value && (value[0] == '\'' || value[0] == '"') {
			return nil, true
		}
		files = append(files, unwrapped)
	}
	return files, false
}

// jqFilterFromFile reports whether the jq filter is supplied via -f/--from-file
// (in which case there is no positional FILTER program to exempt).
//
// SHARED WITH yq (pg2-ia640.1), and this is the one place that reuse is
// imprecise rather than exact: mikefarah/yq does not define a `-f`/
// `--from-file` flag at all, so for a yq command this always returns false
// and dropFirstPositional always runs — which is the CORRECT behavior for yq
// (its filter/expression is always a positional, never file-supplied), just
// arrived at by a check that is really testing jq's vocabulary. If a future
// yq version adds a same-spelled flag with different semantics, this would
// need its own yq-specific check; nothing observed today requires one.
func jqFilterFromFile(args []string) bool {
	for _, a := range args {
		if a == "-f" || a == "--from-file" {
			return true
		}
	}
	return false
}

// jqPreFilterValueFlags lists jq flags — beyond the LITERAL-operand ones
// cmdparse.SkipJqValueFlags already strips — that consume the NEXT token as a
// value which is NOT the filter, so dropFirstPositional's scan must step past
// it rather than mistake it for the exempt filter positional.
//
// `-L` / `--library-path <dir>` (pg2-mu8zg) is the only one: its directory
// operand is deliberately absent from cmdparse's jqOneArgFlags/jqValueFlags
// (see argflags.go's doc — that operand is a path jq OPENS, same rule as
// pg2-wrxg6), so it survives unchanged into args here. Before this table
// existed, dropFirstPositional treated `-L`'s own directory value as "the
// first non-flag token" and dropped IT instead of the real filter, exempting
// a deny-listed directory from secret-path screening entirely — a hole
// independent of, and not fixed by, safecmds' programOperandValueFlags fix
// for the SAME command shape, because this rule computes the jq
// filter/program role with its own copy of the logic rather than sharing it.
//
// `--rawfile`/`--slurpfile`/`--argfile name file` are NOT here: they take TWO
// operands (NAME then FILE) and are already correct by coincidence — the
// token dropFirstPositional drops is the harmless NAME, leaving the real FILE
// operand in the result untouched. `-L` has only ONE operand, so there is no
// harmless token to drop instead; it must be skipped explicitly.
var jqPreFilterValueFlags = map[string]bool{
	"-L": true, "--library-path": true,
}

// dropFirstPositional returns args with the first non-flag argument removed,
// preserving order of the rest. A flag in jqPreFilterValueFlags is skipped
// PAST — its own value is kept, not misclassified as the positional to drop.
func dropFirstPositional(args []string) []string {
	result := make([]string, 0, len(args))
	dropped := false
	skipNextValue := false
	for _, a := range args {
		if skipNextValue {
			result = append(result, a)
			skipNextValue = false
			continue
		}
		if !dropped && jqPreFilterValueFlags[a] {
			result = append(result, a)
			skipNextValue = true
			continue
		}
		if !dropped && !isFlag(a) {
			dropped = true
			continue
		}
		result = append(result, a)
	}
	return result
}

// shellDashC returns the inner command string of a shell `-c` invocation —
// `sh -c '<inner>'` / `bash -c '<inner>'` (or zsh/dash) — INCLUDING combined
// single-dash short-flag groups that END in `c`, e.g. `bash -lc '<inner>'` or
// `sh -ilc '<inner>'`, where the `-c` still takes the NEXT token as its command
// string (pg2-ia640.4).
//
// It matches ONLY single-dash short-flag GROUPS whose final flag is `c`
// (`-c`, `-lc`, `-ilc`). It deliberately does NOT match:
//   - `--` long options — even ones that contain or end in `c`
//     (`--rcfile FILE`, `--norc`): treating those as a `-c` wrapper would wrongly
//     scan the following token (e.g. the rcfile path) as an inner command.
//   - non-terminal-`c` groups such as `bash -cx …`: there bash's `-c` inline-
//     consumes the REST OF THE SAME token (`x`) as its command string, so the
//     next token is a positional parameter, not a command to run — there is
//     nothing to unwrap, so we intentionally Abstain rather than mis-scan it.
func shellDashC(pc cmdparse.ParsedCommand) (string, bool) {
	switch filepath.Base(pc.Executable) {
	case "sh", "bash", "zsh", "dash":
	default:
		return "", false
	}
	for i, a := range pc.Args {
		if isShortFlagGroupEndingInC(a) && i+1 < len(pc.Args) {
			return pc.Args[i+1], true
		}
	}
	return "", false
}

// isShortFlagGroupEndingInC reports whether arg is a single-dash short-flag
// group whose last flag is `c` — i.e. a shell `-c` wrapper whose command is the
// NEXT token. True for `-c`, `-lc`, `-ilc`; false for `--` long options
// (`--rcfile`, `--norc`), for a bare `-`, and for groups not ending in `c`
// (`-l`, `-cx`).
func isShortFlagGroupEndingInC(arg string) bool {
	return len(arg) >= 2 && arg[0] == '-' && arg[1] != '-' && arg[len(arg)-1] == 'c'
}

func isFlag(arg string) bool {
	return len(arg) > 0 && arg[0] == '-'
}
