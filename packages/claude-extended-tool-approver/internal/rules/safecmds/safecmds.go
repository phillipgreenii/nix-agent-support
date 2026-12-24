package safecmds

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/patheval"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/primarycommit"
)

var alwaysSafe = map[string]bool{
	"echo": true, "true": true, "false": true, ":": true, "printf": true,
	"cut": true, "df": true, "ps": true, "tr": true, "where": true, "pgrep": true,
	"sleep": true, "tree": true,
	// "test" ("[") is deliberately NOT here — see the pg2-4k7yd doc on
	// browsingPathIssue. It stats a path operand (a filesystem access every
	// other member of this map does not perform) and gets its own zone-checked
	// branch in Evaluate instead of this unconditional continue.
	// `declare` / `typeset` are DELIBERATELY ABSENT — pg2-c2non, decision: DECLINE,
	// permanently for now. They are the same builtin family as `export` immediately
	// below and an unflagged `declare NAME=VALUE`/`typeset NAME=VALUE` is just as
	// much a plain shell-variable assignment (internal/cmdparse/incommandvars.go's
	// assignmentBuiltinReads already reads it that way for in-command resolution,
	// pg2-ft2hl) — but `export` earns its place here because cmdparse's lowering
	// LIFTS its assignments into the leaf's EnvVars field, which is what makes them
	// visible to internal/rules/envvars' guard. A `declare`/`typeset` leaf's
	// assignments stay in the leaf's Args (declWrites reads them from there; the
	// lowering that would lift them into EnvVars was deliberately NOT widened,
	// per pg2-ft2hl's close reason), so the env-var guard's Evaluate — which only
	// ever inspects pc.EnvVars — never sees them at all.
	//
	// MEASURED on this tree (pg2-c2non, engine-level probe against the real
	// production rule chain, bypassPermissions): `LD_PRELOAD=/tmp/evil.so echo hi`
	// and `export LD_PRELOAD=/tmp/evil.so && echo hi` both correctly REJECT via
	// envvars' injector-name guard; `declare -x LD_PRELOAD=/tmp/evil.so && echo hi`,
	// `declare LD_PRELOAD=/tmp/evil.so && echo hi` and
	// `typeset LD_PRELOAD=/tmp/evil.so && echo hi` all measured ABSTAIN (no rule
	// claims the leaf) — the injector screen is completely bypassed. That stays
	// SAFE only because `declare`/`typeset` are also absent from THIS map: adding
	// them here would flip that abstain straight to safe-commands' unconditional
	// Approve, turning the abstain into a live env-var-guard bypass — the same
	// class of hole pg2-a12rl and pg2-6c85x closed for git. Safe-listing `declare`/
	// `typeset` requires FIRST lifting decl assignments into EnvVars (the
	// prerequisite pg2-c2non's bead names), which changes what EVERY rule sees for
	// a `declare` leaf and needs its own corpus replay — do not add them here
	// without that landing first.
	// Shell builtins and environment queries (no filesystem access)
	"basename": true, "dirname": true, "realpath": true, "readlink": true,
	"which": true, "type": true, "command": true, "unset": true, "export": true,
	"env": true, "printenv": true, "id": true, "whoami": true,
	"date": true, "uname": true, "hostname": true, "uptime": true, "pwd": true, "cd": true,
	// uuidgen (pg2-b1lir W4): prints a fresh UUID and touches no file, network or
	// state; same class as date/uname/hostname above.
	"uuidgen": true,
	"sw_vers": true,
	// set (pg2-uejmb): toggles shell OPTIONS (-e/-u/-o pipefail/-x/+H/…) or
	// positional parameters (`set -- a b c`) — zero filesystem/network access,
	// same class as read/break/continue below. NOT the same risk family as
	// `declare`/`typeset` (deliberately excluded above, pg2-c2non): those are
	// NAME=VALUE assignment builtins whose assignments stay in Args rather
	// than being lifted to EnvVars, bypassing the env-var injector guard.
	// Bash's `set` has no such NAME=VALUE assignment form at all (that is a
	// csh-ism, not bash/POSIX sh) — there is no assignment for the injector
	// guard to miss. Bare `set` (no args) lists all shell vars/functions,
	// exactly the same exposure `env`/`printenv` above already carry
	// unconditionally, so this does not raise the bar those two already set.
	// Root cause of a real corpus row (pg2-uejmb, identify-hook-misses Step 5,
	// asks.db row 453778): a `set -e` preamble leaf had no rule claim it,
	// dragging the whole compound command to abstain and on to an auto-mode
	// classifier denial for an otherwise-safe `bd ready --claim` call.
	"set": true,
	// macOS system tools. launchctl and sfltool are DELIBERATELY left blanket-approved
	// pending an operator ruling (pg2-usuewr, R4 ruling pg2-ul2nt5): `launchctl
	// bootstrap|load|submit` loads a launchd job definition whose Program/
	// ProgramArguments then RUN, so those are program-execution verbs; the operator
	// asked what bootstrap does and did not rule. plutil and colima are NOT here: they
	// are argument-checked in colima_plutil.go (pg2-ul2nt5).
	"sfltool": true, "system_profiler": true, "launchctl": true,
	"claude-extended-tool-approver": true, "claude-pretool-hook": true,
	"shellcheck": true, "contained-claude": true,
	"my-code-review-support-cli": true,
	// integrate-branch-support (tc-v666, per tc-18vu's analysis): a repo-local
	// read-only reporting CLI, the same class as the other support-CLI entries
	// immediately above. It takes no positional args and only one flag
	// (--facts, plus the framework-injected --help/--version); any other input
	// is a hard usage error. Internally it only calls read-only git plumbing
	// (git rev-parse --is-inside-work-tree, git config --get, …) and prints
	// either a KEY=value fact block or a JSON strategy-advisory object — it has
	// no mutation surface at all (cannot land, push, or write anything). Since
	// alwaysSafe approval is basename-only, this single entry covers both
	// `integrate-branch-support` and `integrate-branch-support --facts`.
	"integrate-branch-support": true,
	// read (pg2-lpcpn): the shell builtin has NO file-operand form — it only
	// ever reads from stdin or a file descriptor via -u, never an arbitrary
	// named file — so unlike base64/paste below it belongs here unconditionally,
	// not in the zone-checked safeReadCmds.
	"read": true,
	// break/continue/return/exit (pg2-lpcpn): shell control-flow keywords with
	// zero filesystem/network side effects of their own, same class as read.
	"break": true, "continue": true, "return": true, "exit": true,
	// shift (pg2-xu4aq): shell builtin that only mutates the invoking shell's
	// own positional-parameter list ($1, $2, ... and $#); its sole optional
	// operand is a shift COUNT (defaulting to 1), never a file/path — no
	// filesystem or network access at all, same class as break/continue/
	// return/exit immediately above. This repo's own bash-scripting skill
	// prescribes the standard `case`-in-`while` argument-parsing loop
	// (claude-marketplace/bash-scripting/skills/bash-scripting/SKILL.md),
	// which uses a bare `shift` as its own statement — that is what pg2-amzvw's
	// plugin-conformance-check flagged as unrecognized.
	"shift": true,
	// bgcheck: the bgrun background-job status probe — a read-only wrapper
	// over `ps` + `tail` designed for blanket approval, the same class as
	// ps/pgrep above. Unlike bgrun (its launcher sibling, which unwraps at the
	// cmdparse layer instead of living here — see commandRunnerPrefixes), it
	// never runs an inner command, so an unconditional Approve is safe.
	"bgcheck": true,
	// bgwait (pg2-027m0): the blocking sibling of bgcheck. It polls the same
	// job state (pid liveness + the NAME.exit record) on a sleep loop capped
	// below the foreground Bash limit, then prints bgcheck's report once. Like
	// bgcheck it never runs an inner command and writes nothing, so an
	// unconditional Approve is safe; it exists so an agent waits ONCE instead
	// of repeating bgcheck.
	"bgwait": true,
	// session-mode / wtdone (pg2-hel4i): this repo's own worktree/session-
	// lifecycle CLIs (packages/session-mode, packages/wtdone). Neither basename
	// was recognized by any rule module, so every invocation fell through to
	// the "Unknown command" default at the end of this Evaluate loop and
	// abstained via chain exhaustion (not a deliberate floor) despite a
	// 132/132 historical approval rate, all approval_source=auto (pg2-qhdpy).
	// The two have a real mutation-surface difference, so — unlike
	// integrate-branch-support/bgcheck above — this is NOT a "zero mutation
	// surface" entry for both:
	//   - session-mode (see packages/session-mode/session-mode/session-mode.md)
	//     only starts/refreshes/reads a local status-line state file
	//     (start/set-status/show) — pure local state, no filesystem access
	//     outside that one record, the same class as bgcheck.
	//   - wtdone (see packages/wtdone/wtdone/wtdone.md) is honestly NOT
	//     trivial: it removes a git worktree from disk and runs a non-force
	//     `git branch -d` (never `-D`). It is safe-listed anyway because both
	//     effects are liveness-guarded (it refuses outright if a process on its
	//     blocking allow-list is still anchored inside the worktree via
	//     `lsof`; other anchored processes are ignored) and bounded to what
	//     a plain, non-force branch delete allows — the same "agent-initiated,
	//     low-risk, and reversible enough" bar claudetools.go's EnterWorktree
	//     comment states for its own real-side-effect entry, not the stronger
	//     "no mutation surface at all" claim made for integrate-branch-support.
	"session-mode": true, "wtdone": true,
}

// browsingCmds list/stat filesystem entries but don't read file contents.
//
// pg2-4k7yd DECISION — browsingCmds' and "test"'s path operand now gets a zone
// check (browsingPathIssue), landing at the SAME readPathIssue/patheval
// authority every content reader already uses, rather than approving
// unconditionally.
//
// MEASURED ON MAIN: `ls /etc/shadow` and `test -f /etc/shadow` both measured
// `allow`, bare, no substitution — because this arm's only guard
// (hasRejectPath) tested for patheval.PathReject, a value Evaluate() never
// actually returns outside a container evaluator (confirmed by grep; see
// TestSafecmds_GluedQuoteParity_PathCandidate's now-updated case), so the check
// never fired. `cat` on the identical path already abstains, via readPathIssue.
//
// THE CALL: under a pure content-confidentiality model neither `ls` nor `test`
// leaks the secret — `ls` reads directory metadata, `test -f` reads an inode,
// neither reads file bytes. But both leak EXISTENCE and, for `ls`, ownership/
// size/mtime — a real signal for a credential store — and it is inconsistent
// for `cat /etc/shadow` to abstain while `test -f /etc/shadow`/`ls /etc/shadow`
// on the SAME path auto-approve. The asymmetry that makes tightening cheap:
// over-matching costs one unnecessary Abstain/prompt on a browsing command
// whose target happens to be unreadable; under-matching costs the entire
// readability authority for every zone it does not special-case. So this
// reuses pe.Evaluate(...).CanRead() — the exact predicate readPathIssue already
// applies to reads — rather than inventing a new verdict category.
//
// browsingPathIssue deliberately does NOT reuse readPathIssue wholesale and
// does NOT apply argHasDynamicExpansion: TestSafecmds_BrowsingCmdsKeepDynamicPaths
// is a pg2-2ke04 DELIBERATE exclusion (`ls $d` stays Approve) because a dynamic
// path fed to a metadata-only, no-stdout-content command is not an
// exfiltration primitive, and that decision is untouched here.
//
// SCOPE: only browsingCmds (below) and "test" get this check. The rest of
// alwaysSafe (echo/printf/true/false/cut/df/ps/tr/where/pgrep/sleep/tree/…)
// either performs no filesystem access on its operands at all (echo just
// prints its argument text) or was not the measured defect, so widening the
// check to them is out of scope. safeCmdSubstitutions' readlink/realpath/
// basename/dirname are explicitly OUT OF SCOPE per pg2-zpct4 (which deliberately
// left no relation to preserve there) and this bead's own scope guard — they
// are UNCHANGED and pinned by TestSafecmds_SafeCmdSubstitutions_Unaffected.
//
// Safe to run on any in-zone path since browsingCmds only expose names, sizes,
// timestamps — never content.
//
// "find" is DELIBERATELY ABSENT (tc-zo10s, moved out of this map): it gets its
// own dedicated branch (findDangerousFlag / findPathIssue, below) rather than
// this shared browsingPathIssue treatment, for two reasons this map's plain
// zone check cannot express — a find PREDICATE (`-name`, `-path`, …) takes a
// PATTERN operand, not a path find ever opens, and a find PREDICATE (`-exec`,
// `-delete`, …) can mutate or run an arbitrary program, which disqualifies the
// whole invocation the same way grep's `--pre`/`--filter` does (pg2-ygjs5) —
// screening the OTHER arguments as paths does not make an `-exec` payload
// read-only. find otherwise stays conceptually part of THIS pg2-4k7yd
// decision (still metadata-only, still zone-checked); see findPathIssue's own
// doc for the one deliberate widening beyond browsingPathIssue's check.
//
// "fd" stays here but is refused up front when it carries an exec flag
// (-x/-X/--exec/--exec-batch, see fdExecFlag): those run a program for every
// match, the same capability as find's -exec.
var browsingCmds = map[string]bool{
	"ls": true, "fd": true, "du": true, "stat": true, "file": true,
	"lsof": true,
}

// safeReadCmds read file contents — require path to be in a known zone.
var safeReadCmds = map[string]bool{
	"cat": true, "head": true, "tail": true, "less": true, "more": true,
	"wc": true, "diff": true,
	"sort": true, "uniq": true, "awk": true,
	"jq": true, "tq": true, "xxd": true,
	// strings dumps a file's printable content, so it reads file contents and
	// is routed through the same readPathIssue zone check as cat/head/tail
	// (pg2-t76k8). Previously it hit the unknown-command fallthrough and abstained.
	"strings": true,
	// base64 (pg2-51v0k): a pure stdin/stdout text transform, the same safety
	// class as xxd/jq — but like them it ALSO accepts a file operand (GNU
	// `base64 [OPTION]... [FILE]`; macOS `base64 -i in_file`) and prints that
	// file's encoded/decoded content to stdout, so it is a content reader, not
	// a zero-filesystem-access command. It belongs HERE, not in alwaysSafe:
	// `base64 /etc/shadow` must get the same zone check `cat /etc/shadow`
	// already gets, not an unconditional Approve. The bead that requested this
	// entry (pg2-51v0k, quoting pg2-cvmiu) asserted base64's siblings
	// jq/tq/xxd/cat/head/tail already live in alwaysSafe — checked directly
	// against this file and that is NOT the current layout; they are members
	// of THIS map. Placing base64 in alwaysSafe as originally proposed would
	// have been a real bypass (the same "one variable hop erases the
	// deny-list" class of hole readPathIssue's doc records for reads), so this
	// follows the map their actual membership sits in rather than the bead's
	// description of it. The idiom the bead exists for
	// (`gh api ... --jq .content && base64 -d`) still approves: with no file
	// operand, readPathIssue finds no path candidate to check at all.
	"base64": true,
	// paste (pg2-lpcpn): a pure stdin/stdout text transform like base64/xxd/jq,
	// but it too accepts file operands (`paste FILE1 FILE2...`) and prints their
	// content to stdout, so it is a content reader and belongs here (zone-checked),
	// not in alwaysSafe.
	"paste": true,
}

// logReadSubcommands are the macOS unified-logging verbs that only read; the
// mutating verbs (erase/config/collect) are NOT approved.
var logReadSubcommands = map[string]bool{
	"show": true, "stream": true, "stats": true,
}

// yq is a member (pg2-1wt3b) even though it also has its own dedicated branch
// above (the `basename == "yq"` check), exactly like `cp` does: membership is
// what makes the shared dynamic-expansion guard (`argsHaveDynamicExpansion`,
// just below) and the generic hasUnsafeWritePath check reachable for yq's
// in-place/split writes once that branch falls through instead of handling the
// write case itself. See the `basename == "yq"` branch's doc for why the
// fall-through is load-bearing and not just a stylistic dedup.
var safeWriteCmds = map[string]bool{
	"rm": true, "cp": true, "mv": true,
	"mkdir": true, "touch": true, "chmod": true,
	"tee": true, "yq": true,
}

var lspServices = map[string]bool{
	"typescript-language-server": true, "gopls": true, "bash-language-server": true,
	"pylsp": true, "rust-analyzer": true,
}

type Rule struct {
	eval *patheval.PathEvaluator
	// exprEval is this rule's I13 structural delegate for the `xargs sh|bash -c
	// '<script>'` inner command (pg2-1zrup). nil for New() — every other branch
	// of Evaluate is unaffected, and the xargs sh/bash -c branch fails closed to
	// NotApplicable when it is nil (the same construction-state posture
	// kubectl/nix use for their own exprEval, not a judgement about the inner
	// script).
	exprEval hookio.Evaluator
}

func New(eval *patheval.PathEvaluator) *Rule {
	return &Rule{eval: eval}
}

// NewWithEvaluator is New plus the I13 structural delegate used to evaluate an
// `xargs sh|bash -c '<script>'` inner command through the full rule chain
// (pg2-1zrup) — mirrors nix.NewWithEvaluator/docker.New/kubectl.New's own
// production wiring (all take the engine as their Evaluator).
func NewWithEvaluator(exprEval hookio.Evaluator, eval *patheval.PathEvaluator) *Rule {
	return &Rule{eval: eval, exprEval: exprEval}
}

func (r *Rule) Name() string {
	return "safe-commands"
}

// refuse is this rule's ADR 0044 refusal-and-continue return, and every site that
// uses it carries the same shape: safe-commands KNOWS this command family, has
// examined this invocation, will not clear it — and yet must not stop the chain,
// because kubectl, build-tools and sqlite3 still run after it.
//
// ADR 0043 had no outcome for that. Those sites became ErrNotApplicable and their
// reasons were demoted to comments opening "Former Reason, kept because it is the only
// record of WHY". This restores each one as a real Reason, and the restoration is not
// cosmetic: a not-applicable leaves the leaf indistinguishable from one NO rule ever
// examined, so `rm -rf /etc` reported as a chain EXHAUSTION (measured on this tree,
// 2026-08-13: every one of the 26 rules answered "rule does not apply"). A consumer
// acting on an exhaustion — envvars' cleared-body predicate — would then have cleared
// it. The refusal is what makes the classification true.
//
// It can only make a leaf MORE restrictive: the engine folds it as a floor and keeps
// going, so a later rule's Ask or Reject still wins and nothing is shadowed.
func (r *Rule) refuse(reason string) (hookio.RuleResult, error) {
	return hookio.Refused(r.Name(), reason)
}

// refuseCategorized is refuse's sibling for a refusal readPathIssue has already
// classified (pg2-4x2mu): category rides along on the returned RuleResult so a
// downstream consumer (envvars' narrow relief) can act on WHAT KIND of refusal
// this is without parsing reason text. Passing hookio.RefusalCategoryUnspecified
// here is equivalent to refuse — every readPathIssue call site uses this helper
// uniformly rather than branching on whether a category was actually assigned.
func (r *Rule) refuseCategorized(category hookio.RefusalCategory, reason string) (hookio.RuleResult, error) {
	return hookio.RefusedWithCategory(r.Name(), reason, category)
}

func (r *Rule) Evaluate(input *hookio.HookInput) (hookio.RuleResult, error) {
	if input.ToolName != "Bash" {
		return hookio.NotApplicable()
	}
	parsed, err := hookio.LeavesOf(input)
	if err != nil {
		return hookio.RuleResult{}, fmt.Errorf("safe-commands: read bash command: %w", err)
	}
	if len(parsed) == 0 {
		return hookio.NotApplicable()
	}
	baseEval := r.eval
	if input.PathEval != nil {
		baseEval = input.PathEval
	}
	cwd := input.CWD
	if cwd == "" {
		cwd = baseEval.ProjectRoot()
	}
	pe := baseEval.WithCWD(cwd)
	for i, pc := range parsed {
		// Data leaves (a for word list, a case subject, an arithmetic/test/let
		// command's embedded substitution — cmdparse's emitDataSpan,
		// PipelineID -1, no Executable) are never commands and must never be
		// judged as one (pg2-0h53n). Without this skip, filepath.Base("") is
		// "." — a lookup miss in every map below — which fell through to the
		// unknown-command path and abstained the WHOLE compound even when
		// every REAL command leaf was safe-listed (verified: `for i in 1; do
		// true; done` abstained despite `true` being alwaysSafe). Substitution
		// walking for a data leaf's own text is a separate, engine-level
		// concern this rule never touches (it has no Substitutions reference
		// anywhere), so skipping it here loses no check.
		if pc.PipelineID == -1 {
			continue
		}
		basename := filepath.Base(pc.Executable)
		// cat/ls never read ~/.claude/projects (pg2-ra5o5s); see claudeProjectsIssue.
		if issue := claudeProjectsIssue(basename, pc.Args, pe); issue != "" {
			return r.refuse("safe-commands: " + basename + " " + issue + " (deferred to claude-code)")
		}
		// The variables THIS SAME command establishes for leaf i (pg2-yeli3, wiring
		// the pg2-wq3ki InCommandVars/ExpandInCommand seam into the read guard —
		// the identical primarycommit.LeafVars overlay envvars' preservesCallerValue
		// (pg2-qhhil) and primarycommit's own inspectCommit (pg2-eqacu) already use).
		// Under the engine `input.InCommandVars` carries the bindings the OUTER
		// expression's earlier leaves established, computed once per synthetic leaf;
		// a direct/test caller handing this rule a multi-leaf compound is covered by
		// LeafVars reading the leaves THIS reparse produced off `parsed` instead. Read
		// unconditionally (not lazily inside the read-guard branches below) to match
		// the sibling rules' own placement and keep the leaf-index bookkeeping in one
		// place; the cost of an unused overlay on a leaf that never reaches
		// readPathIssue is one cheap map-shaped no-op.
		vars := cmdparse.MergeInCommandVars(
			primarycommit.LeafVars(input.InCommandVars, parsed, i),
			cmdparse.InCommandLoopVars(parsed, i),
		)
		if alwaysSafe[basename] || lspServices[basename] {
			continue
		}
		// find: see findDangerousFlag/findPathIssue's own docs (tc-zo10s) for why
		// this is its own branch rather than a browsingCmds member.
		if basename == "find" {
			if flag, dangerous := findDangerousFlag(pc.Args); dangerous {
				return r.refuse("safe-commands: find " + flag + " mutates or runs a program, so this is not a read-only invocation (deferred to claude-code)")
			}
			if issue := findPathIssue(pc.Args, pe); issue != "" {
				return r.refuse("safe-commands: find " + issue + " (deferred to claude-code)")
			}
			continue
		}
		// handoff-create (pg2-8ksxn): see handoffCreatePathIssue's doc. It is
		// deliberately NOT an alwaysSafe member (unlike wtdone/session-mode): its
		// flag surface is closed and one flag reads a file, so it gets an
		// argument-aware branch.
		if basename == "handoff-create" {
			if issue, cat := handoffCreatePathIssue(pc.Args, pe, vars); issue != "" {
				return r.refuseCategorized(cat, "safe-commands: handoff-create "+issue+" (deferred to claude-code)")
			}
			continue
		}
		// plan-decompose packet scripts by verified absolute marketplace path
		// (pg2-zp3fl): see marketplace_packet_scripts.go. Gated on the executable's
		// IDENTITY, not its basename, so an unverified spelling falls through to
		// the checks below exactly as before.
		if spec, ok := marketplacePacketScript(pc.Executable); ok {
			if issue, cat := marketplacePacketScriptIssue(spec, pc.Args, pc.ArgLiveExpansion, pe, vars); issue != "" {
				return r.refuseCategorized(cat, "safe-commands: "+basename+" "+issue+" (deferred to claude-code)")
			}
			continue
		}
		// behavior-docs-conformance skill-local check scripts by verified
		// absolute marketplace path (see marketplace_packet_scripts.go).
		if spec, ok := marketplaceSetScript(pc.Executable); ok {
			if issue, cat := marketplaceSetScriptIssue(spec, pc.Args, pe, vars); issue != "" {
				return r.refuseCategorized(cat, "safe-commands: "+basename+" "+issue+" (deferred to claude-code)")
			}
			continue
		}
		// Read-only recorder and pa-monitor queries (see readonly_queries.go).
		if issue, isQuery := readOnlyQueryIssue(basename, pc.Args, pc.ArgLiveExpansion); isQuery {
			if issue != "" {
				return r.refuse("safe-commands: " + basename + " " + issue + " (deferred to claude-code)")
			}
			continue
		}
		if browsingCmds[basename] {
			if basename == "fd" {
				if flag, dangerous := fdExecFlag(pc.Args); dangerous {
					return r.refuse("safe-commands: fd " + flag + " runs a program for every match, so this is not a read-only invocation (deferred to claude-code)")
				}
			}
			if issue := browsingPathIssue(pc.Args, pe); issue != "" {
				return r.refuse("safe-commands: " + basename + " " + issue + " (deferred to claude-code)")
			}
			continue
		}
		// test / [ : stats a path operand (pg2-4k7yd) — see browsingCmds' doc
		// for the decision. Uses the SAME zone check as browsingCmds, not
		// readPathIssue's stricter one: `test`, like `ls`/`find`, emits no file
		// CONTENT (its whole result is an exit status), so the pg2-2ke04
		// dynamic-path exclusion applies here too.
		//
		// "[" is POSIX's alias for "test" (`[ -d /tmp ]` == `test -d /tmp`) — and
		// the more common spelling in real shell scripts — so it MUST take the
		// identical branch, not fall through to the unknown-command case and
		// abstain the whole compound (pg2-fl9sh).
		if basename == "test" || basename == "[" {
			if issue := browsingPathIssue(pc.Args, pe); issue != "" {
				return r.refuse("safe-commands: " + basename + " " + issue + " (deferred to claude-code)")
			}
			continue
		}
		if basename == "colima" {
			result, err := r.evaluateColima(pc, input, pe, cwd)
			if err != nil {
				return result, err
			}
			if result.Decision != hookio.Approve {
				return result, nil
			}
			continue
		}
		if basename == "plutil" {
			if issue := plutilIssue(pc.Args, pe); issue != "" {
				return r.refuse("safe-commands: " + issue + " (deferred to claude-code)")
			}
			continue
		}
		// "$command --help" or "$command $subcommand --help" is always safe
		if isHelpRequest(basename, pc.Args) {
			continue
		}
		// xargs: evaluate the inner command being run
		if basename == "xargs" {
			innerExec, innerArgs, replStrs, argFiles := extractXargsCommand(pc.Args)
			if innerExec == "" {
				return hookio.NotApplicable()
			}
			// pg2-b0qcjc: `-a FILE` / `--arg-file FILE` make xargs itself open FILE
			// and run the inner command once per item read from it, so FILE is a
			// read exactly as `cat FILE` is, whatever the inner command is. Hold it
			// to the strict read-path check (readPathIssue: the one `cat` gets), not
			// the looser browsing one, because the file's CONTENT is consumed.
			// A leading-dash value gets a "./" prefix so pathCandidate cannot
			// mistake a file literally named `-x` for a flag and skip it.
			if len(argFiles) > 0 {
				files := make([]string, len(argFiles))
				for k, v := range argFiles {
					if strings.HasPrefix(v, "-") {
						v = "./" + v
					}
					files[k] = v
				}
				if issue, cat := readPathIssue(files, pe, "", true, vars); issue != "" {
					return r.refuseCategorized(cat, "safe-commands: xargs -a/--arg-file "+issue+" (deferred to claude-code)")
				}
			}
			// pg2-imjrv: xargs substitutes every replacement string (-I, -J, -i,
			// --replace) with each stdin item, in the command name and every
			// argument. A replacement string inside the executable or the sh/bash
			// `-c` flag/script makes the program or the shell code itself
			// runtime-chosen by stdin, which no static look at the text can judge.
			// The positional form (`sh -c 'echo "$1"' _ {}`) passes the string as a
			// separate argument after the script and is not caught here.
			if xargsReplacementIn(replStrs, innerExec) {
				return r.refuse("safe-commands: xargs replacement string appears in the command name (deferred to claude-code)")
			}
			innerBase := filepath.Base(innerExec)
			if issue := claudeProjectsIssue(innerBase, innerArgs, pe); issue != "" {
				return r.refuse("safe-commands: xargs " + innerBase + " " + issue + " (deferred to claude-code)")
			}
			// sh/bash -c '<script>': delegate the SOLE -c script argument through
			// the I13 structural entry point (pg2-1zrup).
			//
			// innerArgs[1] is that ONE script string — cmdparse already unquoted
			// it, as an ordinary argument, when it parsed the OUTER
			// `xargs ... sh -c '<script>' [extra...]` command. Any innerArgs[2:]
			// are POSITIONAL PARAMETERS the shell binds to $0/$1/… inside the
			// script and NEVER executes as code. The former
			// `strings.Join(innerArgs[1:], " ")` glued those onto the script text
			// with a space and re-parsed the RESULT, so a positional argument's
			// own content could be promoted into new top-level command syntax the
			// script never contained (e.g. a trailing arg starting with `;` or
			// `&&`). Using innerArgs[1] alone is what stops that; it is also what
			// makes this a STRUCTURAL delegation rather than a rule-constructed
			// command string re-entered for evaluation (ADR 0039 I13) — the only
			// text handed onward is the SAME source cmdparse.Parse below lowers.
			if (innerBase == "sh" || innerBase == "bash") && len(innerArgs) >= 2 && innerArgs[0] == "-c" {
				scriptText := innerArgs[1]
				if xargsReplacementIn(replStrs, innerArgs[0]) || xargsReplacementIn(replStrs, scriptText) {
					return r.refuse("safe-commands: xargs stdin item substituted into shell code (deferred to claude-code)")
				}
				innerParsed := cmdparse.Parse(scriptText)
				if len(innerParsed) == 0 {
					return hookio.NotApplicable()
				}
				if r.exprEval == nil {
					// DELIBERATELY NOT a refusal (ADR 0044) — the same construction-
					// state posture kubectl.evaluateExec and nix use for their own nil
					// exprEval guard: this Rule was built via New, not
					// NewWithEvaluator, so it never looked at the inner script at all.
					return hookio.NotApplicable()
				}
				stack := []hookio.StackFrame{{RuleName: r.Name(), Command: "xargs sh -c", Expression: normalizeExpr(pc.Raw)}}
				scoped := *input
				scoped.CWD = cwd
				scoped.PathEval = pe
				// ADR 0043 RECURSION BOUNDARY. NOT `..., nil`: an inner NoOpinion is
				// the inner chain's loop-exhaustion verdict, and returning it as this
				// rule's own verdict would STOP the outer chain where the pre-ADR
				// forwarded Abstain continued it. hookio.FromRecursion states the
				// translation in one place: an inner ERROR (loop exhaustion) forwards
				// as ErrNotApplicable UNCHANGED — the pre-ADR-0043 "inner Abstain, so
				// the outer chain continues" outcome — and since ADR 0044 an inner
				// REFUSAL's RuleResult is forwarded WITH ErrRefused, so a downstream
				// consumer still sees WHY the inner command was not clearable instead
				// of an indistinguishable exhaustion.
				//
				// outerVars/outerTempDirVars nil,nil (pg2-zsv1c widening): the xargs sh -c
				// script is not lexically nested inside an enclosing expression this rule
				// already has InCommandVars/InCommandTempDirVars for — see
				// hookio.Evaluator.EvaluateStructure's own doc for the one exception (nix.go).
				result, err := hookio.FromRecursion(r.exprEval.EvaluateStructure(scriptText, innerParsed, stack, &scoped, nil, nil))
				if err != nil {
					return result, err
				}
				if result.Decision != hookio.Approve {
					return result, nil
				}
				continue
			}
			if alwaysSafe[innerBase] || lspServices[innerBase] {
				continue
			}
			// find: mirrors the main loop's dedicated "find" branch above (tc-zo10s).
			if innerBase == "find" {
				if flag, dangerous := findDangerousFlag(innerArgs); dangerous {
					return r.refuse("safe-commands: xargs find " + flag + " mutates or runs a program, so this is not a read-only invocation (deferred to claude-code)")
				}
				if issue := findPathIssue(innerArgs, pe); issue != "" {
					return r.refuse("safe-commands: xargs find " + issue + " (deferred to claude-code)")
				}
				continue
			}
			if browsingCmds[innerBase] {
				// fd exec flags: mirrors the main loop's fd refusal above.
				if innerBase == "fd" {
					if flag, dangerous := fdExecFlag(innerArgs); dangerous {
						return r.refuse("safe-commands: xargs fd " + flag + " runs a program for every match, so this is not a read-only invocation (deferred to claude-code)")
					}
				}
				if issue := browsingPathIssue(innerArgs, pe); issue != "" {
					return r.refuse("safe-commands: xargs " + innerBase + " " + issue + " (deferred to claude-code)")
				}
				continue
			}
			// test / [ : mirrors the main loop's dedicated "test" branch above
			// (pg2-4k7yd) — same zone check, no dynamic-expansion refusal.
			// "[" is included alongside "test" for the same reason as the main
			// loop's branch (pg2-fl9sh): it's POSIX's alias for "test".
			if innerBase == "test" || innerBase == "[" {
				if issue := browsingPathIssue(innerArgs, pe); issue != "" {
					return r.refuse("safe-commands: xargs " + innerBase + " " + issue + " (deferred to claude-code)")
				}
				continue
			}
			// grep/rg: skip pattern arg before path checking
			if innerBase == "grep" || innerBase == "rg" {
				// The read-only disqualification applies through xargs too (pg2-ygjs5).
				// `xargs rg --pre CMD` runs CMD exactly as the direct spelling does, and
				// a guard on only the direct route is the one-spelling coverage this
				// whole family of defects is made of.
				if flag, executes := cmdparse.GrepExecFlag(innerBase, innerArgs); executes {
					return r.refuse("safe-commands: xargs " + innerBase + " " + flag + " runs a program, so this is not a read-only invocation (deferred to claude-code)")
				}
				fileArgs, malformed := cmdparse.SkipGrepPattern(innerBase, innerArgs)
				if malformed {
					return r.refuse("safe-commands: xargs " + innerBase + " has malformed glued quoting (deferred to claude-code)")
				}
				if issue, cat := readPathIssue(fileArgs, pe, "", true, vars); issue != "" {
					return r.refuseCategorized(cat, "safe-commands: xargs "+innerBase+" "+issue+" (deferred to claude-code)")
				}
				continue
			}
			// No program-operand exemption here: `xargs awk '{print $1}'` is not a
			// real shape, and the conservative direction (a needless Abstain) is the
			// safe one to take for it.
			if safeReadCmds[innerBase] {
				if issue, cat := readPathIssue(innerArgs, pe, "", true, vars); issue != "" {
					return r.refuseCategorized(cat, "safe-commands: xargs "+innerBase+" "+issue+" (deferred to claude-code)")
				}
				continue
			}
			if safeWriteCmds[innerBase] {
				// pg2-imjrv: an argument carrying a replacement string is a path xargs
				// fills in from stdin at run time, so hasUnsafeWritePath is judging the
				// placeholder text, not the real target (`xargs -J echo rm -rf echo`
				// looks like an in-project `rm -rf echo`).
				for _, a := range innerArgs {
					if xargsReplacementIn(replStrs, a) {
						return r.refuse("safe-commands: xargs " + innerBase + " has a stdin item substituted into its arguments, so the target is not statically known (deferred to claude-code)")
					}
				}
				if unsafe, path := hasUnsafeWritePath(innerArgs, pe); unsafe {
					return r.refuse("safe-commands: xargs " + innerBase + " references non-writable path " + path + pe.ScratchHint(path) + " (deferred to claude-code)")
				}
				continue
			}
			// Unknown inner command — abstain
			return hookio.NotApplicable()
		}
		// bash/sh -n: syntax check only, no execution — safe read command
		if (basename == "bash" || basename == "sh") && hasBashSyntaxCheckFlag(pc.Args) {
			// pg2-52eod: this used to pre-filter through extractBashSyntaxCheckFiles,
			// which did nothing readPathIssue does not already do ITSELF — both called
			// pathCandidate per argument and dropped the ones it rejected — so the
			// pre-filter was a redundant pass that additionally LOST the malformed bit
			// pathCandidate now reports (it collected only the candidate string into a
			// []string, with no room for a second return value). Passing pc.Args
			// straight through is behaviour-preserving for the clean case (readPathIssue
			// applies the identical pathCandidate-based filter inline) and closes that
			// loss for the malformed case. extractBashSyntaxCheckFiles is deleted below.
			if issue, cat := readPathIssue(pc.Args, pe, "", true, vars); issue != "" {
				return r.refuseCategorized(cat, "safe-commands: "+basename+" -n "+issue+" (deferred to claude-code)")
			}
			continue
		}
		// sysctl -n / pmset -g / mktemp / tar -x (pg2-b1lir W4 and W6, operator ruling
		// pg2-r9kv7): the host scalars and the scratch writes a pool session needs; see
		// hostprobes.go for each closed-form check.
		if basename == "sysctl" {
			if issue := sysctlIssue(pc.Args); issue != "" {
				return r.refuse("safe-commands: sysctl " + issue + " (deferred to claude-code)")
			}
			continue
		}
		if basename == "pmset" {
			if issue := pmsetIssue(pc.Args); issue != "" {
				return r.refuse("safe-commands: pmset " + issue + " (deferred to claude-code)")
			}
			continue
		}
		// host-activity classify: reads the process table and one config file only.
		if basename == "host-activity" {
			if issue := hostActivityIssue(pc.Args, pe, cwd); issue != "" {
				return r.refuse("safe-commands: " + issue + " (deferred to claude-code)")
			}
			continue
		}
		// daily-post-calendar: one read-only pg-connector calendar list call, prints JSON.
		if basename == "daily-post-calendar" {
			if issue := dailyPostCalendarIssue(pc.Args); issue != "" {
				return r.refuse("safe-commands: " + issue + " (deferred to claude-code)")
			}
			continue
		}
		if basename == "mktemp" || basename == "tar" {
			if argsHaveDynamicExpansion(pc.Args) {
				return r.refuse("safe-commands: " + basename + " has a dynamically expanded argument, so its target is not statically known (deferred to claude-code)")
			}
			eval := evaluateMktemp
			if basename == "tar" {
				eval = evaluateTar
			}
			result, err := eval(pc.Args, pe, cwd, r.Name())
			if err != nil {
				return result, err
			}
			if result.Decision != hookio.Approve {
				return result, nil
			}
			continue
		}
		// unzip: read archive, optionally write to -d destination or cwd
		if basename == "unzip" {
			result, err := evaluateUnzip(pc.Args, pe, cwd, r.Name())
			// See the cp call site for why the RuleResult is forwarded with the error.
			if err != nil {
				return result, err
			}
			if result.Decision != hookio.Approve {
				return result, nil
			}
			continue
		}
		// jar: tf/xf are safe read operations
		if basename == "jar" {
			if len(pc.Args) >= 1 && (pc.Args[0] == "tf" || pc.Args[0] == "xf") {
				if issue, cat := readPathIssue(pc.Args[1:], pe, "", true, vars); issue != "" {
					return r.refuseCategorized(cat, "safe-commands: jar "+pc.Args[0]+" "+issue+" (deferred to claude-code)")
				}
				continue
			}
			return hookio.NotApplicable()
		}
		// log (macOS unified logging): show/stream/stats read; erase/config/
		// collect mutate — approve only the read verbs, defer the rest.
		if basename == "log" {
			sub := ""
			// pg2-wxbr9: NOT routed through pathCandidate. This loop hunts for the
			// log SUBCOMMAND KEYWORD (show/stream/stats/erase/config/collect), not a
			// path — a glued flag's value carries no subcommand-name signal, so
			// extracting it would only risk misidentifying a flag's value as the
			// subcommand.
			for _, a := range pc.Args {
				if !strings.HasPrefix(a, "-") {
					sub = a
					break
				}
			}
			if logReadSubcommands[sub] {
				continue
			}
			return hookio.NotApplicable()
		}
		// yq: a read command UNLESS isYqInPlace's flags are present, in which case
		// it is deliberately NOT handled here — it falls through to the generic
		// safeWriteCmds machinery below (yq is a member, pg2-1wt3b), exactly like
		// `cp`'s own special-case branch does. That is not incidental: pre-pg2-1wt3b,
		// yq was ABSENT from safeWriteCmds and this branch handled the write case
		// itself with a direct hasUnsafeWritePath call — which skipped the dynamic-
		// expansion guard (`safeWriteCmds[basename] && argsHaveDynamicExpansion`
		// below) that every OTHER safeWriteCmds member gets for free. MEASURED, this
		// tree, pre-fix: `yq -i '.a=1' "$f"` (a DYNAMICALLY-EXPANDED write target)
		// answered `allow` — hasUnsafeWritePath only inspects PATH-SHAPED args
		// (looksLikePath), so a bare `$f` token was invisible to it and the write
		// went through unexamined, the same "one variable hop" bypass shape
		// readPathIssue's doc records for reads (pg2-2ke04). Falling through instead
		// of early-`continue`-ing is what lets yq inherit that guard rather than
		// needing its own copy of it.
		if basename == "yq" && !isYqInPlace(pc.Args) {
			if issue, cat := readPathIssue(pc.Args, pe, "", true, vars); issue != "" {
				return r.refuseCategorized(cat, "safe-commands: yq "+issue+" (deferred to claude-code)")
			}
			continue
		}
		// sed: read command unless -i/--in-place is present
		if basename == "sed" {
			if isSedInPlace(pc.Args) {
				if unsafe, path := hasUnsafeWritePath(pc.Args, pe); unsafe {
					return r.refuse("safe-commands: sed -i references non-writable path " + path + pe.ScratchHint(path) + " (deferred to claude-code)")
				}
				continue
			}
			sedOp, sedOpLive := programOperand("sed", pc.Args, pc.ArgLiveExpansion)
			if issue, cat := readPathIssue(pc.Args, pe, sedOp, sedOpLive, vars); issue != "" {
				return r.refuseCategorized(cat, "safe-commands: sed "+issue+" (deferred to claude-code)")
			}
			continue
		}
		// gofmt: read-only unless it WRITES. -l (list), -d (diff), -s (simplify),
		// -e (all errors) and bare/path/stdin forms only print to stdout; -w
		// rewrites files in place. A -w invocation is NOT approved (deferred to the
		// normal flow); a read-only invocation is treated like a read command —
		// path-like args must be in a readable zone (matches cat/sed/yq).
		if basename == "gofmt" {
			if isGofmtWrite(pc.Args) {
				return hookio.NotApplicable()
			}
			if issue, cat := readPathIssue(pc.Args, pe, "", true, vars); issue != "" {
				return r.refuseCategorized(cat, "safe-commands: gofmt "+issue+" (deferred to claude-code)")
			}
			continue
		}
		// grep/rg: first non-flag arg is a pattern, not a file — skip it in path checks
		if basename == "grep" || basename == "rg" {
			// A flag that makes grep/rg RUN A PROGRAM disqualifies the whole
			// invocation (pg2-ygjs5). These commands are approvable because they only
			// READ; `rg --pre CMD` searches the output of CMD per file and ugrep's
			// `--filter`/`--pager`/`--view` likewise name programs, so the invocation
			// is an execution primitive and no amount of screening its ARGUMENTS makes
			// it read-only. Screening the operand as a path is not the fix either: it
			// catches `--pre /tmp/evil` only because that is spelled as a path, and
			// misses `--pre evilcmd` entirely.
			if flag, executes := cmdparse.GrepExecFlag(basename, pc.Args); executes {
				return r.refuse("safe-commands: " + basename + " " + flag + " runs a program, so this is not a read-only invocation (deferred to claude-code)")
			}
			fileArgs, malformed := cmdparse.SkipGrepPattern(basename, pc.Args)
			if malformed {
				return r.refuse("safe-commands: " + basename + " has malformed glued quoting (deferred to claude-code)")
			}
			if issue, cat := readPathIssue(fileArgs, pe, "", true, vars); issue != "" {
				return r.refuseCategorized(cat, "safe-commands: "+basename+" "+issue+" (deferred to claude-code)")
			}
			continue
		}
		// jq: skip value arguments for --arg, --argjson, --slurpfile, --rawfile
		// which take two args (name value) that may look like paths but aren't.
		if basename == "jq" {
			fileArgs := cmdparse.SkipJqValueFlags(pc.Args)
			// live is nil here: fileArgs is SkipJqValueFlags-filtered and not
			// index-aligned with pc.ArgLiveExpansion, so this stays the fully
			// conservative (operandLive always true) reading — see
			// programOperand's and readPathIssue's docs.
			jqOp, jqOpLive := programOperand("jq", fileArgs, nil)
			if issue, cat := readPathIssue(fileArgs, pe, jqOp, jqOpLive, vars); issue != "" {
				return r.refuseCategorized(cat, "safe-commands: jq "+issue+" (deferred to claude-code)")
			}
			continue
		}
		if safeReadCmds[basename] {
			op, opLive := programOperand(basename, pc.Args, pc.ArgLiveExpansion)
			if issue, cat := readPathIssue(pc.Args, pe, op, opLive, vars); issue != "" {
				return r.refuseCategorized(cat, "safe-commands: "+basename+" "+issue+" (deferred to claude-code)")
			}
			continue
		}
		// A write command with a dynamically-expanded path arg ($VAR / $(...) /
		// backtick) hides its real target from path evaluation (looksLikePath only
		// matches literal /, ./, ../, ~/). Defer such writes to Claude's prompt.
		// READS get the SAME refusal, one argument at a time, inside readPathIssue —
		// see its doc for why (pg2-2ke04: one variable hop erased the credential
		// deny-list on every read command). Only browsingCmds (ls/find/du/stat/file/
		// lsof) stay exempt: they expose names, sizes and timestamps, never file
		// CONTENT, so `ls $d` is not an exfiltration primitive. Command substitution
		// is also caught at the engine choke point for all commands.
		if safeWriteCmds[basename] && argsHaveDynamicExpansion(pc.Args) {
			return r.refuse("safe-commands: " + basename + " has a dynamically-expanded path arg (deferred to claude-code)")
		}
		if basename == "cp" {
			result, err := evaluateCp(pc.Args, pe, r.Name())
			// `return result, err` rather than `return RuleResult{}, err`: since ADR
			// 0044 the helper's non-nil error may be a REFUSAL, whose RuleResult is the
			// floor and must not be dropped. For a genuine failure the helper returns
			// the zero RuleResult anyway, so this is behaviour-preserving there.
			if err != nil {
				return result, err
			}
			if result.Decision != hookio.Approve {
				return result, nil
			}
			continue
		}
		if safeWriteCmds[basename] {
			if unsafe, path := hasUnsafeWritePath(pc.Args, pe); unsafe {
				return r.refuse("safe-commands: " + basename + " references non-writable path " + path + pe.ScratchHint(path) + " (deferred to claude-code)")
			}
			continue
		}
		// Unknown command - not our jurisdiction
		return hookio.NotApplicable()
	}
	return hookio.RuleResult{
		Decision: hookio.Approve,
		Reason:   "safe-commands: all commands are safe",
		Module:   r.Name(),
	}, nil
}

// hasSubcommands lists commands known to use subcommand syntax (e.g. "git log", "kubectl apply").
var hasSubcommands = map[string]bool{
	"git": true, "gh": true,
	"docker": true, "docker-compose": true, "podman": true,
	"kubectl": true,
	"nix":     true, "nix-env": true, "nix-store": true,
	"darwin-rebuild": true, "nixos-rebuild": true, "home-manager": true,
	"cargo": true, "go": true, "rustup": true,
	"npm": true, "yarn": true, "pnpm": true, "npx": true,
	"pip": true, "uv": true, "poetry": true,
	"gradle": true, "gradlew": true,
	"helm": true, "terraform": true, "aws": true, "gcloud": true,
	"bd": true,
	// pg-connector (pg2-r848s): the first-party umbrella connector CLI's own
	// resource/verb groups (issue, pr, ci, scm, thread, calendar,
	// attention, search, ledger, cache, auth, config — root.go's AddCommand
	// list) are exactly the "$command $subcommand" shape this map exists for,
	// so `pg-connector issue --help` (and `pg-connector help issue`, etc.) is
	// as safe as `git rebase --help`/`kubectl apply --help` above. Root cause
	// this closes: `pg-connector` was previously absent from this map, so its
	// 2-arg `--help` form fell to isHelpRequest's unknown-command branch and
	// abstained — the SAME shape TestSafecmds_Help_NotApproved already pins as
	// unapproved for "unknowncmd sub --help" — leaving it to Claude Code's own
	// native --allowedTools text-prefix match, which the escalation-triager's
	// prompt-mandated `PG_CONNECTOR_ISSUE_BEADS_DIR=<dir>` env-var prefix
	// (docs/superpowers/specs/2026-09-22-pg-router-ccpool-escalation-design.md's
	// "Tracker targeting" section) breaks (same class as ADR 0070's
	// export/inline-env-var-prefix finding), so it was denied outright under
	// permissionMode=dontAsk despite the bare 1-arg `pg-connector --help` form
	// working fine (that form matches this file's unconditional 1-arg branch,
	// which needs no hasSubcommands entry at all).
	"pg-connector": true,
}

// isHelpRequest returns true if the args represent a safe help invocation.
// Matches:
//   - "$command --help"
//   - "$command $subcommand --help" (if command has subcommands and subcommand starts with a letter)
//   - "$command help" (if command has subcommands)
//   - "$command help $subcommand" (if command has subcommands and subcommand starts with a letter)
func isHelpRequest(basename string, args []string) bool {
	if len(args) == 1 && args[0] == "--help" {
		return true
	}
	if len(args) == 2 && args[1] == "--help" && startsWithLetter(args[0]) && hasSubcommands[basename] {
		return true
	}
	// "help" subcommand form: "$command help" or "$command help $subcommand"
	if hasSubcommands[basename] && len(args) >= 1 && args[0] == "help" {
		if len(args) == 1 {
			return true
		}
		if len(args) == 2 && startsWithLetter(args[1]) {
			return true
		}
	}
	return false
}

// startsWithLetter returns true if s is non-empty and starts with an ASCII letter.
func startsWithLetter(s string) bool {
	if len(s) == 0 {
		return false
	}
	c := s[0]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// pathCandidate returns the token a per-argument zone scan should test in place
// of arg, whether there is a candidate at all, and whether that candidate's
// quoting is MALFORMED beyond what cmdparse can resolve. It is this file's
// zone-model counterpart to internal/rules/secrets.firstSecretRef's use of
// cmdparse.GluedFlagValue (pg2-cu3ro): a bare positional is tested as itself, a
// flag glued to a value via "=" is tested by that VALUE — the flag NAME is not a
// filename, but the value is exactly what the command opens — and a value-free
// flag contributes no candidate at all.
//
// pg2-wxbr9: every scanner below used to skip ANY `-`-prefixed token whole,
// which is right for a bare flag name but wrong for `--flag=value`: the value
// was discarded along with the name, so `cat --file=/etc/shadow` never reached
// the zone check that `cat --file /etc/shadow` correctly ran. That is the same
// one-token-hides-two-halves shape pg2-cu3ro fixed for the secrets deny-list,
// reconciled here for the zone model (project root / workspace root / sandbox
// zones). Measured on this tree before the fix: `cat --file=/etc/shadow`
// approved while `cat --file /etc/shadow` correctly abstained.
//
// AN UNRECOGNIZED GLUED FLAG'S VALUE IS EMITTED, not dropped, matching
// cmdparse.SkipGrepPattern's own documented direction: the cost of testing one
// extra candidate that fails looksLikePath is nothing, the cost of missing a
// real one is this defect.
//
// # THE QUOTED GLUED SPELLING WAS STILL A HOLE (pg2-52eod)
//
// cmdparse.GluedFlagValue used to hand back the value HALF verbatim, quote
// characters and all: `--output='/etc/shadow'` reached this function as the
// 17-byte literal `'/etc/shadow'`, which looksLikePath rejects outright (no
// unquoted `/`/`./`/`../`/`~` prefix) — so the zone check below never ran at
// all, and the caller fell through to the unconditional Approve exactly as if
// the argument had never been supplied. MEASURED on this tree before this fix:
//
//	cat --output='/etc/shadow'   safe-commands: ALLOW   (--output=/etc/shadow: abstain)
//	mkdir --mode='/etc/shadow'   safe-commands: ALLOW   (--mode=/etc/shadow:   abstain)
//
// GluedFlagValue now unwraps that quoting itself (see its doc for the
// centralization decision, which this bead's SkipGrepPattern audit settled), so
// cand below is already the CLEAN value for the common case. malformed is
// GluedFlagValue's decline signal for the residual case an unwrap cannot
// resolve (double-wrapped, an interior wrapper character, a mismatched quote
// pair) — cand is then STILL quote-wrapped, exactly as before this fix, and
// EVERY CALLER BELOW MUST CHECK malformed AND FAIL CLOSED rather than let it
// fall through the same looksLikePath gap unremarked. This is pg2-mp9oq's
// established pattern (detect the decline, return NoOpinion/Refused, never
// approve), generalized from its one call site (evaluateCp's bespoke
// `--target-directory=` CutPrefix, which does not route through this function
// and is intentionally untouched) to every consumer of pathCandidate.
//
// Not every skip site in this file is a zone scan — see the inline comments at
// the sites that are NOT routed through this helper (the `log`/xargs/unzip
// subcommand-or-executable-name scans and programOperand's role classifier) for
// why a glued value carries no path signal there.
func pathCandidate(arg string) (cand string, ok bool, malformed bool) {
	if value, glued, isMalformed := cmdparse.GluedFlagValue(arg); glued {
		if !isMalformed {
			// A glued value that kept quote characters after the unwrap
			// (`--output=''/etc/x`) is judged as the shell resolves it.
			value, _ = cmdparse.ResolveMixedQuotes(value)
		}
		return value, true, isMalformed
	}
	if strings.HasPrefix(arg, "-") {
		return "", false, false
	}
	// A mixed-quoted word (`''.env`, `''/etc/x`) keeps its quote characters
	// through the lowering and so would not look like the path the shell opens.
	arg, _ = cmdparse.ResolveMixedQuotes(arg)
	return arg, true, false
}

// looksLikePath DELEGATES to cmdparse.LooksLikePath, which is now the single definition
// of "is this token shaped like a filesystem path" for the whole repo (pg2-zpct4).
//
// It stays as a named function rather than being inlined at its ~20 call sites so this
// rule reads unchanged and so the delegation has ONE place to be read. The delegation is
// the reconciliation's other half: cmdparse's static substitution seam DELEGATES path
// READABILITY to this rule's readPathIssue, and in exchange both seams answer "which
// tokens are paths" from the same predicate. Two definitions of that question is how a
// captured read came to clear `/etc/shadow` while the bare read refused it — the two
// screens disagreed about the answer, and nothing made them meet. Do not re-inline a
// local copy here; see THE pg2-zpct4 RECONCILIATION in cmdparse/parser.go for why the
// lexical half lives there (no config, no filesystem) and the readability half lives here
// (both, plus the zone model).
//
// The tc-sfpto bare-"~" and tc-fielf "~user" bypasses this predicate closes are recorded
// on the cmdparse definition; safecmds_test.go's TestLooksLikePath still pins them from
// this side, which is what proves the delegation preserved the behaviour.
func looksLikePath(arg string) bool {
	return cmdparse.LooksLikePath(arg)
}

// argHasDynamicExpansion reports whether ONE argument contains a shell expansion
// ($VAR, ${VAR}, $(...), backtick) that would resolve a path at runtime, hiding it
// from static path evaluation.
//
// It is deliberately a TEXT test over a PARSED ARGUMENT, never over the raw command
// string: the argument's syntactic ROLE is what makes the expansion a path, so a
// commit message or a `bd comment` body that merely QUOTES `cat $F` carries the same
// bytes in a non-operand position and must not be gated (the pg2-5b901 failure mode,
// and the shape this bead's own report criticises in the `pathtraversal` rule,
// which pg2-bn7sx has since DELETED for exactly that reason).
//
// KNOWN LIMIT — resolving the variable is out of scope. This makes the read
// NON-APPROVING, not denied: a true `deny` would need the binding
// (`F=/Users/me/.ssh/id_rsa`) followed into the dereferencing leaf, i.e. an
// intra-command dataflow pass. pg2-553z3 weighs the SAME capability for the
// PATH/HOME component predicate, so when either is built the two MUST share one
// primitive rather than each growing their own.
func argHasDynamicExpansion(arg string) bool {
	return strings.ContainsAny(arg, "$`")
}

// programOperandValueFlags lists, per command, the flags that consume the NEXT
// argument as a value, so the scan for the program operand does not stop on it.
// Only the glue-free spellings matter: a glued `-F'\t'` / `-v x=1` is one token
// starting with `-`, which the scan already skips.
//
// jq's `-L` / `--library-path directory` belongs here, not in cmdparse's
// SkipJqValueFlags (pg2-mu8zg, following pg2-wrxg6's sibling fix). `-L` takes a
// directory operand, but it is not itself the program — jq's FILTER still
// follows as the next positional. Without this entry, programOperand's scan
// stopped on the first non-flag token it saw, which was `-L`'s directory value,
// and claimed IT as the program — judged by the narrower isDynamicPathOperand
// instead of full path screening, so a deny-listed directory named through `-L`
// measured `abstain` while the same directory named positionally measured
// `reject`. Listing `-L`/`--library-path` here makes the scan skip past the
// directory value to the real filter, so the directory falls through to the
// ordinary path-operand screening every other positional gets.
var programOperandValueFlags = map[string]map[string]bool{
	"awk": {"-v": true, "--assign": true, "-F": true, "--field-separator": true},
	"jq":  {"-L": true, "--library-path": true},
	"sed": {},
}

// programOperandFromFlag lists, per command, the flags that supply the PROGRAM
// itself. When one is present there is NO positional program, so every positional
// is a path and gets the full path-operand treatment.
var programOperandFromFlag = map[string]map[string]bool{
	"awk": {"-f": true, "--file": true, "--source": true, "-e": true},
	"jq":  {"-f": true, "--from-file": true},
	"sed": {"-e": true, "--expression": true, "-f": true, "--file": true},
}

// programOperand returns the argument that plays the PROGRAM role for basename —
// awk's program text, jq's filter, sed's script — or "" when the command has no
// such operand or supplies it through a flag.
//
// It exists because those three commands' first positional is CODE, not a path, and
// code legitimately contains a literal `$`: awk field references (`{print $1}`), sed
// end-of-line anchors (`s/x$//`), jq variables bound by `--arg` (`{a:$a}`). The args
// this rule sees are POST-UNQUOTE, so a single-quoted `$` — which the shell never
// expands — is textually identical to a live expansion. Without this role split the
// read guard gated all three, breaking the pg2-gkd5e acceptance matrix
// (`action_meta=$(jq -nc --arg a b '{a:$a}')` must approve) and every everyday
// `awk '{print $2}' file`.
//
// The program operand is NOT exempted from the guard, only judged by the narrower
// isDynamicPathOperand — a program that is ITSELF a bare expansion (`awk $F`) is
// indistinguishable from a path and is refused. Its ZONE check is unchanged, so
// nothing this rule used to defer becomes approvable.
//
// operandLive is pg2-pui5w's provenance answer for the returned operand: false
// only when live (aligned index-for-index with args, i.e. cmdparse's
// ParsedCommand.ArgLiveExpansion for the SAME args slice) proves that operand's
// `$`/backtick bytes are not a live shell expansion — see readPathIssue's use of
// it for what changes. Passing live as nil (the jq call site, whose args is a
// SkipJqValueFlags-filtered slice with no aligned provenance available) or an
// args slice this scan never finds an operand in both answer operandLive=true,
// the historical, fully-conservative reading: "treat it as if it might be
// live", which is exactly the READING isDynamicPathOperand always got before
// this bead — so a caller with no provenance to offer changes nothing by
// omitting it.
func programOperand(basename string, args []string, live []bool) (operand string, operandLive bool) {
	valueFlags, known := programOperandValueFlags[basename]
	if !known {
		return "", true
	}
	fromFlag := programOperandFromFlag[basename]
	// pg2-wxbr9: NOT routed through pathCandidate. This loop classifies which
	// single ARGUMENT plays the PROGRAM role (awk's script, jq's filter, sed's
	// expression) so readPathIssue can judge it by the narrower
	// isDynamicPathOperand instead of the ordinary path check — it does not
	// itself zone-check anything. Every argument, including a glued flag's
	// value, still reaches readPathIssue's own per-argument scan over this
	// same args slice, which is where the pg2-wxbr9 parity fix lives (see
	// pathCandidate). A glued spelling of one of THIS table's own flags
	// (`--field-separator=x`) is harmlessly treated as "just a flag" here: its
	// value is not a separate args[] token to mis-skip, so nothing is lost by
	// not extracting it in this classifier.
	for i := 0; i < len(args); i++ {
		a := args[i]
		if fromFlag[a] {
			return "", true
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			if valueFlags[a] {
				i++ // skip the flag's value; the loop's own i++ skips the flag
			}
			continue
		}
		operandLive := i >= len(live) || live[i]
		return a, operandLive
	}
	return "", true
}

// isDynamicPathOperand reports whether an argument in the PROGRAM role is
// nonetheless indistinguishable from a dynamically resolved PATH. Three shapes
// qualify, and only three:
//
//   - the whole argument is one expansion — `$F`, `${F}`, `$(cmd)`, or a
//     backtick-wrapped command;
//   - it is path-shaped and carries an expansion — `~/$F`, `/tmp/$F`, `./$F`;
//   - it STARTS with an expansion and contains a path separator — `$D/id_rsa`,
//     `$(dirname x)/y`.
//
// `{print $1}`, `s/x$//`, `{a:$a}` and `.count = $count` match none of them, which
// is the whole point: they are code, and their `$` is never a shell expansion.
func isDynamicPathOperand(arg string) bool {
	if !argHasDynamicExpansion(arg) {
		return false
	}
	if looksLikePath(arg) {
		return true
	}
	if strings.HasPrefix(arg, "$") || strings.HasPrefix(arg, "`") {
		return strings.Contains(arg, "/") || isBareVarReference(arg)
	}
	return false
}

// isBareVarReference reports whether arg is exactly one variable reference or one
// command substitution and nothing else: `$NAME`, `${...}`, `$(...)`, or a
// backtick-wrapped command.
func isBareVarReference(arg string) bool {
	switch {
	case strings.HasPrefix(arg, "$(") && strings.HasSuffix(arg, ")"):
		return true
	case strings.HasPrefix(arg, "${") && strings.HasSuffix(arg, "}"):
		return true
	case len(arg) >= 2 && arg[0] == '`' && strings.HasSuffix(arg, "`"):
		return true
	case strings.HasPrefix(arg, "$") && len(arg) > 1:
		for i := 1; i < len(arg); i++ {
			if !isVarNameByte(arg[i]) {
				return false
			}
		}
		return true
	}
	return false
}

// isVarNameByte reports whether c may appear in a shell variable NAME.
func isVarNameByte(c byte) bool {
	return c == '_' ||
		(c >= 'a' && c <= 'z') ||
		(c >= 'A' && c <= 'Z') ||
		(c >= '0' && c <= '9')
}

// argsHaveDynamicExpansion reports whether any non-flag arg contains a shell
// expansion ($VAR, ${VAR}, $(...), backtick) that would resolve a path at
// runtime, hiding it from static path evaluation. Used by the WRITE path, whose
// commands (rm/cp/mv/mkdir/touch/chmod/tee/yq) take path operands only; the READ
// path applies the same per-argument predicate through readPathIssue.
func argsHaveDynamicExpansion(args []string) bool {
	for _, a := range args {
		// pg2-wxbr9: route through pathCandidate so a glued `--flag=$VAR` is
		// tested by its VALUE rather than discarded whole with its flag name.
		cand, ok, malformed := pathCandidate(a)
		if !ok {
			continue
		}
		// pg2-52eod: malformed glued quoting is a SEPARATE "cannot classify"
		// signal from dynamic expansion, but this predicate's caller has only
		// one refusal message and treating malformed as if it were dynamic
		// gets the SAME fail-closed refusal, never approve — see
		// pathCandidate's doc.
		if malformed || argHasDynamicExpansion(cand) {
			return true
		}
	}
	return false
}

// claudeProjectsIssue returns a REASON FRAGMENT when program is cat or ls and one
// of its path operands is ~/.claude/projects or anything under it (also after
// symlink resolution), and "" otherwise. pg2-ra5o5s, operator ruling 2026-10-29 on
// pg2-rh805n item 3: the session transcripts there can hold secrets from earlier
// sessions, so cat and ls of them are deferred, in every session. The ruling names
// only cat and ls; rg, grep, head, tail, find and every other read command are
// deliberately NOT narrowed (a shipped skill instructs `rg -l -F <id>
// ~/.claude/projects`). Read/Grep/Glob and Bash writes are unchanged.
func claudeProjectsIssue(program string, args []string, pe *patheval.PathEvaluator) string {
	if program != "cat" && program != "ls" {
		return ""
	}
	for _, a := range args {
		cand, ok, malformed := pathCandidate(a)
		if !ok || malformed {
			continue
		}
		if looksLikePath(cand) && pe.InClaudeProjects(cand) {
			return "reads " + cand + " under ~/.claude/projects, which holds session transcripts"
		}
	}
	return ""
}

// browsingPathIssue returns a REASON FRAGMENT describing the first argument a
// browsingCmds (or "test") invocation cannot statically clear, or "" when
// every argument is clear. See browsingCmds' doc comment for the pg2-4k7yd
// decision this implements.
//
// FORMERLY hasRejectPath, which only refused an argument whose zone evaluated
// to the literal patheval.PathReject — a value Evaluate() never actually
// returns outside a container evaluator (grep-confirmed; see
// TestSafecmds_GluedQuoteParity_PathCandidate), so that check could never fire
// and `ls /etc/shadow` auto-approved exactly like an in-zone path. This now
// requires pe.Evaluate(cand).CanRead() — the SAME predicate readPathIssue
// already applies to every content reader — so an unknown or rejected zone is
// refused alike, matching how `cat` already treats the identical path.
//
// Deliberately narrower than readPathIssue in one respect: it does NOT call
// argHasDynamicExpansion. TestSafecmds_BrowsingCmdsKeepDynamicPaths pins a
// pg2-2ke04 DELIBERATE exclusion (`ls $d` stays Approve) because a dynamic path
// fed to a command that emits no file content is not an exfiltration
// primitive, and this bead does not reopen that decision.
func browsingPathIssue(args []string, pe *patheval.PathEvaluator) string {
	for _, a := range args {
		// pg2-wxbr9: see pathCandidate's doc.
		cand, ok, malformed := pathCandidate(a)
		if !ok {
			continue
		}
		// pg2-52eod: malformed glued quoting cannot be classified at all, so it
		// is reported through the SAME choke point as an unclearable zone —
		// mirrors readPathIssue's identical handling.
		if malformed {
			return "has malformed glued quoting " + cand
		}
		if looksLikePath(cand) {
			if !pe.Evaluate(cand).CanRead() && !isProcSafeReadPath(cand) {
				return "references unknown path " + cand
			}
		}
	}
	return ""
}

// findPatternFlags are find predicates whose OPERAND is a PATTERN matched
// against the walk, never a path find opens — the same table (by role, not by
// import — a rule may not import another rule's package) as
// internal/rules/gitdir's findPathPredicates. `find . -name '../secret'`
// compares "../secret" against each walked entry's NAME; find never opens it
// as a path, so findPathIssue's candidate scan must skip a findPatternFlags
// value entirely rather than zone-checking it as one.
var findPatternFlags = map[string]bool{
	"-path": true, "-wholename": true, "-ipath": true, "-iwholename": true,
	"-name": true, "-iname": true, "-regex": true, "-iregex": true,
}

// handoffCreateBoolFlags / handoffCreateValueFlags are handoff-create's ENTIRE
// flag surface (packages/handoff-create/handoff-create/handoff-create.sh's
// argument loop: anything else is a `die "unknown argument"` usage error, and
// the `--flag=value` glued spelling is not accepted either).
var handoffCreateBoolFlags = map[string]bool{
	"--attended": true, "--unattended": true, "--needs-human": true,
	"-h": true, "--help": true, "-v": true, "--version": true,
}

var handoffCreateValueFlags = map[string]bool{
	"--session-id": true, "--title": true, "--body-file": true,
	"--label": true, "--actor": true, "--bd-dir": true,
}

// handoffCreatePathIssue judges one handoff-create invocation (pg2-8ksxn); it
// returns ("", _) when the invocation may be approved, else a reason fragment
// plus its refusal category.
//
// WHY ARGUMENT-AWARE rather than an alwaysSafe basename entry like wtdone: the
// script's whole effect is ONE `bd create` (type handoff/task, P0) plus a
// `bd show` read-back through the same `bd` that the "bd" entry already
// approves unconditionally (hasSubcommands / buildtools), so it adds no
// mutation surface beyond what `bd create` already has. It does, however, take
// a --body-file whose CONTENT is copied into the bead body, i.e. a file-read
// primitive. That read is held to the same zone check every content reader
// (cat/head/…) gets (readPathIssue), and --bd-dir (a tracker root handed to
// `bd -C`) gets the same check. Free-text flag values (--title, --label,
// --actor, --session-id) are NOT paths and are not zone-checked. Any flag
// outside the closed surface above, any missing value, or any positional
// argument is refused, since the script would only reject it anyway.
func handoffCreatePathIssue(args []string, pe *patheval.PathEvaluator, vars map[string][]string) (string, hookio.RefusalCategory) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case handoffCreateBoolFlags[a]:
		case handoffCreateValueFlags[a]:
			if i+1 >= len(args) {
				return "flag " + a + " is missing its value", hookio.RefusalCategoryUnspecified
			}
			i++
			if a == "--body-file" || a == "--bd-dir" {
				if issue, cat := readPathIssue([]string{args[i]}, pe, "", true, vars); issue != "" {
					return a + " " + issue, cat
				}
			}
		default:
			return "has an argument outside its closed flag surface: " + a, hookio.RefusalCategoryUnspecified
		}
	}
	return "", hookio.RefusalCategoryUnspecified
}

// findDangerousFlags are find predicates that MUTATE (-delete), RUN A PROGRAM
// (-exec/-execdir/-ok/-okdir), or WRITE their match list to a file
// (-fprint/-fprint0/-fprintf/-fls). Presence alone disqualifies the whole
// invocation, regardless of the flag's own operand — an -exec payload is
// opaque (`-exec sh -c '…'` doubly so) — the same "a flag that makes the
// invocation not read-only" disqualification grep/rg's GrepExecFlag already
// applies (pg2-ygjs5), generalized to find's own predicate vocabulary
// (tc-zo10s). Mirrors cmdparse/pipesink.go's identical find-writer table (kept
// as a separate local table here for the same reason pipesink.go's own doc
// gives for not sharing one across rule packages).
var findDangerousFlags = map[string]bool{
	"-delete": true, "-exec": true, "-execdir": true, "-ok": true, "-okdir": true,
	"-fprint": true, "-fprint0": true, "-fprintf": true, "-fls": true,
}

// findDangerousFlag reports the first findDangerousFlags member present in
// args, or ("", false) when none is.
func findDangerousFlag(args []string) (string, bool) {
	for _, a := range args {
		if findDangerousFlags[a] {
			return a, true
		}
	}
	return "", false
}

// fdValueShortFlags are fd's short flags that take a value; in a clustered or
// glued short-flag argument everything after one of them is that flag's value,
// not further flags (`-ex` is `--extension x`, not `-e -x`).
const fdValueShortFlags = "dEetSocj"

// fdExecFlag reports the first fd flag in args that runs a program for every
// match: -x/--exec or -X/--exec-batch. It recognizes the separate, =-glued
// (`--exec=rm`), glued-value (`-xrm`) and clustered (`-Hx`) spellings. Like
// findDangerousFlag, presence alone disqualifies the whole invocation: the
// command payload is opaque and not path-shaped, so browsingPathIssue cannot
// see it. fd is otherwise a browsingCmds member and keeps that treatment.
func fdExecFlag(args []string) (string, bool) {
	for _, a := range args {
		switch {
		case a == "--exec" || strings.HasPrefix(a, "--exec="):
			return "--exec", true
		case a == "--exec-batch" || strings.HasPrefix(a, "--exec-batch="):
			return "--exec-batch", true
		case strings.HasPrefix(a, "--") || !strings.HasPrefix(a, "-"):
			continue
		}
		for _, c := range a[1:] {
			if c == 'x' || c == 'X' {
				return "-" + string(c), true
			}
			if strings.ContainsRune(fdValueShortFlags, c) {
				break
			}
		}
	}
	return "", false
}

// findPathIssue is browsingPathIssue's find-specific counterpart (tc-zo10s),
// called only after findDangerousFlag has already cleared the invocation.
// Two differences from the plain browsingPathIssue check:
//
//  1. A findPatternFlags value is skipped entirely — see that table's doc.
//
//  2. In addition to browsingPathIssue's ordinary zone check
//     (pe.Evaluate(cand).CanRead()), a candidate that is a proper ANCESTOR of
//     a real, non-fabricated project root (PathEvaluator.ProjectRootGrantsZone)
//     also clears. find only lists names under a search root — it never
//     reads their content — so an ancestor of the agent's own granted
//     project zone grants nothing beyond LISTING directories that already
//     sit above proven-own-working-area, the identical "expose names, never
//     content" rationale browsingCmds' doc already gives find; this just
//     extends it from "the target itself is in zone" to "the target CONTAINS
//     an in-zone target" (tc-zo10s, absorbing the corpus's dominant
//     miss-caught-by-settings find shape: `find $HOME`, `find
//     $HOME/workspace`, … from a project nested under either).
//
//     The bare filesystem root "/" is deliberately EXCLUDED from this
//     widening even though it is technically an ancestor of everything:
//     granting it is equivalent to lifting the zone check for find
//     entirely (a whole-filesystem enumeration), which is a broader call
//     than this exemption is scoped to make — `find /` still needs the
//     ordinary zone check (and so still abstains, deferring to
//     claude-code) unless its own operand independently resolves in-zone.
func findPathIssue(args []string, pe *patheval.PathEvaluator) string {
	var projectRoot string
	if pe.ProjectRootGrantsZone() {
		projectRoot = pe.ProjectRoot()
	}
	skipNext := false
	for _, a := range args {
		if skipNext {
			skipNext = false
			continue
		}
		if findPatternFlags[a] {
			skipNext = true
			continue
		}
		cand, ok, malformed := pathCandidate(a)
		if !ok {
			continue
		}
		if malformed {
			return "has malformed glued quoting " + cand
		}
		if !looksLikePath(cand) {
			continue
		}
		if pe.Evaluate(cand).CanRead() {
			continue
		}
		if projectRoot != "" {
			if resolved := pe.ResolvePath(cand); resolved != "" && resolved != "/" && patheval.PathContains(resolved, projectRoot) {
				continue
			}
		}
		return "references unknown path " + cand
	}
	return ""
}

// readPathIssue returns a REASON FRAGMENT describing the first argument this rule
// cannot statically clear for reading, or "" when every argument is clear. It is
// the single choke point every read surface funnels through (the safeReadCmds
// branch, jq/sed/yq/gofmt/grep/rg, `jar tf|xf`, `bash -n`, and the xargs inner
// command), so both refusals below apply uniformly to all of them.
//
// Two things disqualify an argument:
//
//  1. It is path-like (looksLikePath) and its zone is not readable. ReadOnly and
//     ReadWrite are both acceptable for a read.
//
//  2. It carries a shell expansion — $VAR / ${VAR} / $(...) / backtick — so the
//     path it names is chosen by the target shell at runtime and is NOT statically
//     determinable here (pg2-2ke04, P0 SECURITY).
//
// WHY (2) APPLIES TO READS. It was previously wired to safeWriteCmds ONLY, and the
// asymmetry was a live, silent credential bypass in every permission mode: because
// looksLikePath matches only a literal `/`, `./`, `../` or `~/` prefix, a `$F`
// argument is not path-like, so NO zone check ran and the leaf auto-approved —
//
//	cat /Users/me/.ssh/id_rsa        -> deny     (the secrets rule's deny-list)
//	F=/Users/me/.ssh/id_rsa; cat $F  -> ALLOW    (the bypass: one variable hop)
//	F=/Users/me/.ssh/id_rsa; rm  $F  -> abstain  (write: the guard already fired)
//
// One hop through a shell variable erased the entire deny-list. A credential READ
// is an EXFILTRATION primitive — the secret leaves the machine — so if anything the
// read path warrants this refusal MORE than the write path, and treating the two
// alike introduces no new concept: it is the same predicate
// (argHasDynamicExpansion) the write path has always used.
//
// This is a NON-APPROVAL (Abstain), not a deny. ceta cannot resolve the variable,
// so it hands the call back to Claude Code's own prompt rather than claiming to
// know the target. Restoring a true `deny` needs the variable RESOLVED by
// intra-command dataflow, which is deliberately out of scope here — see the
// dataflow note on argHasDynamicExpansion.
//
// MEASURED PROMPT-VOLUME COST — replay of the full logged corpus through
// `claude-extended-tool-approver evaluate`, 333,349 rows graded before and after,
// 2026-07-31:
//
//	allow   -> abstain   3,455
//	abstain -> ask         250
//	allow   -> ask         142
//	                     -----
//	changed              3,847   (1.15% of the corpus)
//
// NOTHING moves toward allow — 0 rows in any `* -> allow` class, which is the
// invariant that makes this change safe to land. 3,597 rows lose an `allow`; that is
// 14.96% of the 24,045 corpus rows that both approved and contain a `$` or a
// backtick. The cost lands on benign dynamic idioms — `grep pat "$HOME/…/x.log"`,
// `cat "$f"` in a loop, `awk … $SCRATCH/out.tsv` — which now prompt instead of
// auto-approving. That is the accepted trade-off: option 1 of pg2-2ke04 makes the
// bypass NON-SILENT; only resolving the variable restores a true `deny`.
//
// The programOperand role split below is what keeps that number bounded: judging
// awk/sed/jq program text by the coarse predicate instead measured 4,524 changed
// rows, so the split saves 677 prompts AND is required for correctness — the
// coarse form breaks the pg2-gkd5e acceptance matrix.
//
// WHAT WOULD JUSTIFY CHANGING IT. Two things, and neither is "the prompt count
// feels high":
//
//   - QUOTE AWARENESS. The predicate runs on POST-UNQUOTE args, so on its own it
//     cannot tell a live `$F` from a single-quoted literal `$` the shell never
//     expands. pg2-pui5w closed this for the PROGRAM OPERAND specifically:
//     cmdparse now retains, per argument, whether the AST word behind it carries
//     a live expansion (ParsedCommand.ArgLiveExpansion) — programLive below is
//     that bit for the operand programOperand identified, and the general
//     answer readPathIssue's own doc used to say this needed. It is USED only
//     to make the isDynamicPathOperand narrowing conditional (a single-quoted
//     `'{print $1}'` no longer needs the shape check at all — provenance alone
//     says it is static); it is NOT used to widen the ORDINARY per-argument
//     `argHasDynamicExpansion` check below, which stays the byte-scan it always
//     was. Widening that one too is future work, gated on its own corpus
//     replay: `argHasDynamicExpansion` runs over candidate strings recovered
//     from filtered/derived args slices (SkipJqValueFlags, SkipGrepPattern,
//     GluedFlagValue) that do not all carry an aligned live slice today.
//   - RESOLVING THE VARIABLE (option 2 of pg2-2ke04): a single-leaf dataflow pass
//     would turn these Abstains back into a precise allow/deny instead of a prompt.
//     DONE for the narrow in-command-literal case — see the pg2-yeli3 note below.
//     What remains future work is the WIDER case: a variable whose value is
//     genuinely unknowable at hook time (ambient, or assigned from something
//     non-literal) still Abstains exactly as before.
//
// Narrowing it any other way — exempting a command, or keying on the raw command
// text instead of parsed args — reopens the bypass.
//
// # pg2-yeli3 — RESOLVING THE IN-COMMAND-LITERAL CASE
//
// Post-apply measurement (pg2-a66hc/pg2-yeli3) found this Abstain firing on ~4.46%
// of ALL tool calls — 3.9x the pre-land replay's headline figure — and the excess
// concentrated on ONE textually-provable, benign shape:
//
//	D=/some/workspace/path; sed -n '1,5p' "$D/lib/scripts/foo"
//
// The variable's value is NOT unknowable here: it is assigned, as a literal, by an
// EARLIER LEAF of this SAME command string. vars is that in-command environment —
// cmdparse.MergeInCommandVars(primarycommit.LeafVars(input.InCommandVars, parsed,
// i), cmdparse.InCommandLoopVars(parsed, i)) at the call site, the identical
// pg2-wq3ki InCommandVars/ExpandInCommand seam pg2-qhhil wired into envvars'
// preservesCallerValue and pg2-eqacu wired into primarycommit's own inspectCommit
// — WIDENED by pg2-jk1t5 to also fold in a for-loop's own iteration-variable
// binding(s), which is why vars is now MULTI-VALUED (map[string][]string) rather
// than a single literal per name: a for-loop body executes once per word in its
// list, and this seam cannot know statically which iteration produced the leaf
// being judged, so it must examine ALL of them. Before returning the Abstain
// below, a candidate that trips argHasDynamicExpansion is first offered to
// cmdparse.ExpandInCommandMulti(cand, vars): on ok=true EVERY resolved literal is
// routed through the EXACT SAME zone check (looksLikePath + pe.Evaluate(...).
// CanRead()) a literally-spelled path argument already gets a few lines below, and
// ALL of them must pass — so a resolved-but-dangerous literal (`V=/etc/shadow; cat
// $V`, or a for-loop variant of the same shape) is caught exactly as `cat
// /etc/shadow` would be, and the zero-toward-allow invariant this whole function
// protects is unweakened.
//
// ExpandInCommandMulti's contract is what keeps this narrow and safe: it is
// ALL-OR-NOTHING (an ambient variable, an unresolvable name, a `$(...)`, a later
// non-literal reassignment that REVOKES an earlier literal binding — see
// cmdparse.InCommandVars' own doc for the revocation rule, or a for-loop word list
// that itself carries a live expansion — see shellparse.go's lowerLoop) and returns
// ok=false for every one of them, falling straight through to the unchanged
// "has a dynamically-expanded path arg" refusal below. Nothing here widens WHICH
// values can resolve — only WHETHER a value this seam already proves literal gets
// tested instead of blindly refused. The PROGRAM-operand narrowing above (the
// `dynamic = programLive && isDynamicPathOperand(cand)` line) runs UNCHANGED before
// this resolution attempt, so awk/sed/jq code text is unaffected either way.
// readPathIssue returns ("", _) when no argument raises a concern, and otherwise a
// non-empty REASON FRAGMENT plus the hookio.RefusalCategory that fragment belongs
// to (pg2-4x2mu). Exactly ONE fragment shape is categorized
// hookio.RefusalCategoryDynamicPathRead: "has a dynamically-expanded path arg " —
// the pg2-2ke04 shape, a read-only command's path operand that could not be
// pinned to a literal even through the in-command $VAR seam just below. Every
// other fragment (malformed glued quoting, or a path that WAS resolved/known and
// judged unreadable) returns hookio.RefusalCategoryUnspecified: the path is
// KNOWN, not merely unresolvable text, which is a substantive finding this
// category deliberately excludes — see the category's own doc for why that
// distinction is load-bearing for envvars' relief.
func readPathIssue(args []string, pe *patheval.PathEvaluator, program string, programLive bool, vars map[string][]string) (string, hookio.RefusalCategory) {
	for _, a := range args {
		// pg2-wxbr9: route through pathCandidate so a glued flag's VALUE (not
		// just a bare positional) is tested — see pathCandidate's doc. `program`
		// is always a bare positional token (programOperand's own scan never
		// returns a `-`-prefixed value), so comparing the extracted candidate
		// against it is safe: a glued flag's value can only equal `program` in
		// the harmless coincidental case where the literal strings match.
		cand, ok, malformed := pathCandidate(a)
		if !ok {
			continue
		}
		// pg2-52eod: malformed glued quoting cannot be classified at all, so it
		// is reported through the SAME choke point as an unknown/dynamic path —
		// see pathCandidate's doc for the measured pre-fix bypass this closes.
		if malformed {
			return "has malformed glued quoting " + cand, hookio.RefusalCategoryUnspecified
		}
		dynamic := argHasDynamicExpansion(cand)
		if program != "" && cand == program {
			// The PROGRAM operand is code, not a path, so it is judged by the
			// narrower predicate — see programOperand for why — and ONLY when
			// programLive says this operand's `$`/backtick bytes could genuinely
			// be a live expansion. When provenance instead proves every one of
			// them survived from single-quoting or a backslash escape, the
			// operand is fully static code (an awk field ref, a sed anchor) and
			// dynamic is forced false without even consulting the shape check —
			// pg2-pui5w's reduction of this role split.
			dynamic = programLive && isDynamicPathOperand(cand)
		}
		if dynamic {
			// pg2-yeli3: cand is unresolvable text ($VAR, ${VAR}, $D/sub/path, …).
			// Before refusing, see whether THIS SAME command's own earlier text
			// already pins it to a literal (ExpandInCommand's all-or-nothing
			// contract — see this function's doc). An ambient variable, an
			// unknown name, or a revoked/non-literal binding all report ok=false
			// and fall straight through to the unchanged refusal.
			if resolvedList, resolvedOK := cmdparse.ExpandInCommandMulti(cand, vars); resolvedOK {
				// pg2-jk1t5: cand may resolve to MORE THAN ONE literal text — a
				// for-loop iteration variable's word list executes the body once
				// per word, and this seam cannot know statically which iteration
				// produced the leaf being judged, so EVERY resolved candidate is
				// judged by the IDENTICAL test a literally-spelled argument gets
				// below, and ALL of them must pass before the argument clears.
				// A single-valued binding (the pre-pg2-jk1t5 shape) is exactly
				// one candidate here, so this is behaviour-preserving for it.
				for _, resolved := range resolvedList {
					if looksLikePath(resolved) {
						if !pe.Evaluate(resolved).CanRead() {
							return "references unknown path " + resolved, hookio.RefusalCategoryUnspecified
						}
					}
				}
				continue
			}
			// pg2-8oaug: cand may instead be a `$(readlink -f <path>)` /
			// `$(realpath <path>)` command substitution — ExpandInCommand never
			// reaches this shape at all (its own doc lists `$(…)` among the
			// constructs it unconditionally declines), so this is a SEPARATE
			// resolution attempt, not a wider case of the one just above. See
			// resolveReadlinkRealpathSubstitution's doc for why this hook-time
			// resolution was chosen over porting envvars.go's pg2-kzqw2
			// allowlist-only relief.
			if resolved, resolvedOK := resolveReadlinkRealpathSubstitution(cand, pe); resolvedOK {
				// resolved is already an absolute, cleaned, symlink-resolved path
				// (patheval.PathEvaluator.ResolvePath's contract), so it is judged
				// by the same zone check a resolved literal gets above, minus the
				// looksLikePath gate that text does not need.
				if !pe.Evaluate(resolved).CanRead() {
					return "references unknown path " + resolved, hookio.RefusalCategoryUnspecified
				}
				continue
			}
			return "has a dynamically-expanded path arg " + cand, hookio.RefusalCategoryDynamicPathRead
		}
		if looksLikePath(cand) {
			if !pe.Evaluate(cand).CanRead() && !isProcSafeReadPath(cand) {
				return "references unknown path " + cand, hookio.RefusalCategoryUnspecified
			}
		}
	}
	return "", hookio.RefusalCategoryUnspecified
}

// procSafeTopLevelFiles are exact `/proc` paths (no PID component) that are
// pure OS-wide, read-only diagnostics — the same risk class `ps`/`uptime`/
// `df` (already unconditionally in alwaysSafe above) already expose, just
// gated here by a literal path rather than a bare command name because the
// zone model (patheval, scoped to the project/workspace/sandbox roots) has
// no opinion on `/proc` at all: it is a virtual, machine-global filesystem
// outside every one of those roots, so every `/proc` read previously
// abstained ("references unknown path /proc/...") regardless of how benign
// the target file actually was. None of these can carry a filesystem secret
// or act as a symlink to somewhere else (see procSafePerPIDFiles' doc for
// the entries that DO and are therefore excluded).
//
// DELIBERATELY EXCLUDES `/proc/sys/kernel/random/*` (uuid, boot_id, and
// siblings): those files do not just REPORT state, they GENERATE a fresh
// unpredictable value on every read, which is a materially different
// capability from every entry actually listed below. MEASURED regression
// (tc-424ks, via `evaluate --baseline`): with `/proc/sys/kernel/random/uuid`
// admitted here, `ACTOR_ID="$(cat /proc/sys/kernel/random/uuid)-drain"` moved
// from `deny` to `allow` — internal/rules/envvars' "value is unverifiable"
// guard recursively evaluates a value's command substitution and treats an
// Approve as POSITIVE PROOF the value is verifiable, which a randomness
// source is definitionally not. No entry below shares that generative
// property (they all report existing kernel/process STATE), so this
// exclusion is scoped to the one subtree that does, not a broader retreat
// from `/proc/sys/kernel/*`.
var procSafeTopLevelFiles = map[string]bool{
	"/proc/loadavg":   true,
	"/proc/diskstats": true,
	"/proc/uptime":    true,
	"/proc/meminfo":   true,
	"/proc/cpuinfo":   true,
	"/proc/version":   true,
	"/proc/stat":      true,
	"/proc/sys/kernel/unprivileged_userns_clone": true,
	"/proc/sys/kernel/osrelease":                 true,
	"/proc/sys/kernel/ostype":                    true,
	"/proc/sys/kernel/hostname":                  true,
}

// procSafePerPIDFiles are the LEAF filenames (the FINAL path component only)
// safe to read under `/proc/<pid>/` for ANY pid — process-introspection data
// no more sensitive than what `ps aux` (already unconditionally in
// alwaysSafe) already exposes for every process on the machine, including
// its full command line.
//
// DELIBERATELY EXCLUDES every entry that IS, or can act AS, a handle to
// something OUTSIDE `/proc` itself:
//
//   - cwd, root, exe — symlinks to the process's real working directory,
//     chroot, or binary. Admitting these would let a `/proc`-prefixed
//     literal smuggle an ARBITRARY real path straight past the zone model —
//     `cat /proc/self/root/etc/shadow` reads `/etc/shadow` through a literal
//     this predicate would otherwise see only as "under /proc".
//   - fd (and any fd/<n>) — each entry is a symlink to whatever that file
//     descriptor currently has open; reading it reads THAT file's live
//     content, the identical escape shape as root/cwd/exe one level down.
//   - environ — may carry secrets passed via the process's own environment,
//     the same class internal/rules/secrets already gates for ordinary
//     files.
//   - maps, mem — raw memory contents.
//
// isProcSafeReadPath consults this map only AFTER confirming the candidate
// is exactly `/proc/<pid>/<leaf>` (its own two-segment shape check), so this
// map cannot accidentally admit `/proc/<pid>/root/status` — the "root"
// segment fails that shape check before the leaf name is ever consulted.
var procSafePerPIDFiles = map[string]bool{
	"status":        true,
	"io":            true,
	"wchan":         true,
	"stat":          true,
	"statm":         true,
	"cmdline":       true,
	"comm":          true,
	"oom_score":     true,
	"oom_score_adj": true,
}

// isProcSafeReadPath reports whether cand — already confirmed path-shaped by
// the caller's own looksLikePath check — names a known-safe `/proc` read
// target: either an exact procSafeTopLevelFiles entry, or a
// `/proc/<pid-or-self>/<leaf>` path whose leaf is in procSafePerPIDFiles.
//
// cand is re-cleaned here (filepath.Clean) rather than trusted as-is: this
// check runs as an ALTERNATIVE to pe.Evaluate(cand).CanRead(), which cleans
// internally, so a `..`-bearing spelling must be judged on the SAME cleaned
// form or a traversal could dodge both checks. Cleaning `/proc/../etc/shadow`
// yields `/etc/shadow`, which fails the `/proc/` prefix test below outright —
// the traversal cancels itself out of `/proc` entirely rather than needing a
// dedicated `..` guard here.
func isProcSafeReadPath(cand string) bool {
	clean := filepath.Clean(cand)
	if procSafeTopLevelFiles[clean] {
		return true
	}
	rest, ok := strings.CutPrefix(clean, "/proc/")
	if !ok {
		return false
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 2 {
		// Not exactly `/proc/<pid>/<leaf>` — in particular this rejects any
		// THIRD segment (`/proc/<pid>/root/<anything>`, `/proc/<pid>/fd/<n>`),
		// which is the shape check that keeps procSafePerPIDFiles' exclusions
		// load-bearing even if a future edit widened that map by mistake.
		return false
	}
	pid, leaf := parts[0], parts[1]
	if pid != "self" && pid != "thread-self" && !isDigits(pid) {
		return false
	}
	return procSafePerPIDFiles[leaf]
}

// isDigits reports whether s is non-empty and every byte is an ASCII digit —
// isProcSafeReadPath's PID-shape check (a literal `/proc/<pid>/...` entry is
// always numeric on Linux; `self`/`thread-self` are the only non-numeric
// aliases the kernel itself provides, and isProcSafeReadPath checks those
// separately).
func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// resolveReadlinkRealpathSubstitution reports whether cand — an argument
// readPathIssue already found to be dynamically expanded — is EXACTLY one
// `$(readlink -f <path>)` / `$(realpath <path>)` command substitution over a
// LITERAL path operand, and if so returns pe's own clean+symlink-resolved
// form of that operand (patheval.PathEvaluator.ResolvePath) for the caller to
// zone-check.
//
// pg2-8oaug (root cause: pg2-z9qw1) offered two designs and left the choice
// to the implementer:
//
//   - (a) port envvars.go's pg2-kzqw2 "substitution safety" relief
//     (componentSafeSubstitution) into readPathIssue: accept the outer arg
//     once its body is on the static cmdparse.IsSafeSubstitutionBody
//     allowlist AND its own inner literal operand is separately in a
//     readable zone.
//   - (b) resolve the substitution at hook time for the narrow
//     readlink -f/realpath case and zone-check the RESOLVED result, the way
//     ExpandInCommand's resolved literal already is a few lines above.
//
// This implements (b). readPathIssue's question is "is the file diff/cat/…
// will actually open readable", and for readlink -f/realpath that file is
// the substitution's OUTPUT, not its literal operand — a symlink whose own
// path sits in a readable zone can still point anywhere, so (a)'s "operand
// is in a readable zone" guarantee does not carry over to the resolved
// target the outer command reads. (b) answers the real question directly,
// with the identical pe.Evaluate(...).CanRead() zone check every other
// resolved literal in this function already gets, and reuses
// patheval.PathEvaluator.ResolvePath — the same clean+symlink-resolve
// primitive this package already relies on for its own reference paths —
// rather than calling filepath.EvalSymlinks directly and re-deriving
// cwd-relative/`~`/env-var handling patheval already owns.
//
// Deliberately narrow, matching readlinkRealpathOperand's own scope: only a
// substitution that is the WHOLE of cand (no literal prefix or suffix
// alongside it, mirrored from cmdparse's identical whole-value requirement in
// its computeIsFreshTempDirAssignment) can resolve here. Anything else —
// more than one substitution, a process substitution, a body that is not
// exactly one recognized readlink/realpath invocation, or an operand this
// package cannot itself resolve (broken symlink, filesystem root reached
// with no existing ancestor) — reports ok=false and leaves the caller on its
// existing fail-closed refusal.
func resolveReadlinkRealpathSubstitution(cand string, pe *patheval.PathEvaluator) (resolved string, ok bool) {
	subs := cmdparse.EnumerateSubstitutions(cand)
	if len(subs) != 1 || !subs[0].IsCommandSubstitution() {
		return "", false
	}
	var wrapped string
	switch subs[0].Kind {
	case cmdparse.SubstCommand:
		wrapped = "$(" + subs[0].Body + ")"
	case cmdparse.SubstBacktick:
		wrapped = "`" + subs[0].Body + "`"
	default:
		return "", false
	}
	if cand != wrapped {
		// A literal prefix/suffix survived alongside the substitution — out of
		// scope for this narrow relief.
		return "", false
	}
	operand, ok := readlinkRealpathOperand(subs[0].Body)
	if !ok {
		return "", false
	}
	resolvedPath := pe.ResolvePath(operand)
	if resolvedPath == "" {
		// Unresolvable (unexpanded variable inside operand, broken symlink, or
		// the filesystem root reached with no existing ancestor) — fail closed,
		// same direction ExpandInCommand's own ok=false takes.
		return "", false
	}
	return resolvedPath, true
}

// readlinkRealpathOperand returns the single literal path operand of body —
// a substitution BODY as cmdparse.EnumerateSubstitutions returns it — when
// body is EXACTLY a `readlink -f <path>` or `realpath <path>` invocation, and
// ok=false otherwise.
//
// Deliberately narrow to the canonicalizing spellings: bare `readlink`
// (no `-f`) only dereferences ONE symlink hop and can return a relative or
// even non-path string, semantics patheval.PathEvaluator.ResolvePath's
// clean-then-fully-resolve does not reproduce, so it is NOT admitted here.
// `realpath` has no such bare/canonicalizing split — every spelling this
// package trusts elsewhere (cmdparse's safeCmdSubstitutions,
// internal/rules/safecmds' alwaysSafe) is unconditional — so a bare single
// operand is enough. Anything else — an unrecognized executable, more than
// one positional argument, an unrecognized flag, or an operand that is
// ITSELF still dynamically expanded (so there is no literal text to resolve)
// — declines.
func readlinkRealpathOperand(body string) (path string, ok bool) {
	leaves := cmdparse.Parse(body)
	if len(leaves) != 1 {
		return "", false
	}
	leaf := leaves[0]
	var operand string
	switch filepath.Base(leaf.Executable) {
	case "readlink":
		if len(leaf.Args) != 2 || leaf.Args[0] != "-f" {
			return "", false
		}
		operand = leaf.Args[1]
	case "realpath":
		if len(leaf.Args) != 1 {
			return "", false
		}
		operand = leaf.Args[0]
	default:
		return "", false
	}
	if argHasDynamicExpansion(operand) {
		return "", false
	}
	return operand, true
}

// hasUnsafeWritePath returns (true, path) if any path-like arg is not in a writable zone.
// Only ReadWrite paths are acceptable for write operations.
func hasUnsafeWritePath(args []string, pe *patheval.PathEvaluator) (bool, string) {
	for _, a := range args {
		// pg2-wxbr9: see pathCandidate's doc.
		cand, ok, malformed := pathCandidate(a)
		if !ok {
			continue
		}
		// pg2-52eod: malformed glued quoting cannot be classified, so it is
		// treated as unsafe to write exactly like an unwritable zone — see
		// pathCandidate's doc for the measured pre-fix bypass this closes
		// (`mkdir --mode='/etc/shadow'`).
		if malformed {
			return true, cand
		}
		if looksLikePath(cand) {
			if !pe.Evaluate(cand).CanWrite() {
				return true, cand
			}
		}
	}
	return false, ""
}

// minAbbrevTargetDirectory is the Long-flag ABBREVIATION MINIMUM for cp's
// `--target-directory`, whose VALUE evaluateCp reads and rules on (pg2-1xq3m,
// widening pg2-os1kq's class beyond `git`). GNU coreutils' parse-options-style
// long-option matching accepts any UNAMBIGUOUS PREFIX, exactly like git's, so an
// exact-token test for `--target-directory` is bypassable the same way `--hard`
// was.
//
// MEASURED on this tree, 2026-08-18, GNU coreutils 9.11 (`cp (GNU coreutils)
// 9.11`, resolved via this machine's `cp` — /etc/profiles/per-user/*/bin/cp on
// this nix-darwin machine, and coreutils' own `cp` on a NixOS one): with a fresh
// `src/a.txt` and an empty `dst/`, `cp --t dst src/a.txt`, `cp --ta dst
// src/a.txt`, `cp --target-d dst src/a.txt` and `cp --target-director dst
// src/a.txt` ALL copied `a.txt` into `dst/` — i.e. all four spellings PERFORMED
// the same directory-target copy as the full `--target-directory`, and an
// exact-token test sees none of them. `cp --help` lists exactly one long option
// beginning with `t` (`-t, --target-directory=DIRECTORY`), so `--t` is git-style
// unambiguous and is the shortest measured minimum: len("t") = 1.
//
// THIS IS THE MEASURED-MINIMUM SIDE OF THE CHOICE cmdparse.HasAbbrevLongFlag's
// doc and internal/rules/git/git.go's hasAbbrevLongFlag doc both record: the
// glued VALUE below becomes the write DESTINATION hasUnsafeWritePath-equivalent
// logic rules on, so an over-match (the open cmdparse.HasLongFlagPrefix) has no
// safe direction here — it could attribute a stray flag's value to
// target-directory and skip the real destination check entirely. A measured
// bound is required instead.
const minAbbrevTargetDirectory = len("t")

// evaluateCp handles cp with source (read) and destination (write) semantics.
func evaluateCp(args []string, pe *patheval.PathEvaluator, module string) (hookio.RuleResult, error) {
	// Check for -t/--target-directory, in any abbreviated spelling GNU coreutils
	// would accept (see minAbbrevTargetDirectory for the measurement).
	targetDir := ""
	for i, a := range args {
		if a == "-t" && i+1 < len(args) {
			targetDir = args[i+1]
			break
		}
		v, ok := cmdparse.HasAbbrevLongFlag(args[i:i+1], "target-directory", minAbbrevTargetDirectory)
		if ok && v == "" {
			// Separate-token spelling (`--t DIR` / `--target-director DIR` /
			// `--target-directory DIR`): the value is the NEXT token, exactly as
			// the pre-abbreviation exact-token arm read it.
			if i+1 < len(args) {
				targetDir = args[i+1]
			}
			break
		}
		if ok {
			// Glued spelling (`--t=DIR` / `--target-director=DIR` /
			// `--target-directory=DIR`).
			// THE VALUE HALF IS UNWRAPPED (cmdparse.UnwrapGluedQuotes, pg2-6f2gu)
			// before targetDir is used below. v now comes from
			// cmdparse.HasAbbrevLongFlag (pg2-1xq3m widened this arm from a bespoke
			// `strings.CutPrefix(a, "--target-directory=")` to cover every
			// abbreviated spelling too — see minAbbrevTargetDirectory), but the
			// UNWRAP GAP pg2-6f2gu closed is unchanged and applies identically to
			// every spelling: `--target-directory='/etc/'` (and equally
			// `--t='/etc/'`) arrives as the literal 8-byte value `'/etc/'`, quote
			// characters and all. looksLikePath requires an UNquoted
			// `/`/`./`/`../`/`~` prefix, so that leading quote made
			// looksLikePath(targetDir) false below — not merely "path looks
			// unfamiliar", but the entire writability/zone check for the
			// destination SKIPPED, and evaluateCp fell through to the unconditional
			// Approve at the end of this branch. MEASURED on this tree before the
			// pg2-6f2gu fix: with cwd /home/user/project, `cp ./a.txt
			// --target-directory=/etc/` correctly abstained (destination not
			// writable) while both `cp ./a.txt --target-directory='/etc/'` and the
			// double-quoted spelling APPROVED. The separate-token spellings (`-t
			// /etc/`, `-t '/etc/'`, and now `--t /etc/` / `--target-director
			// '/etc/'`) are unaffected — cmdparse's ordinary lowering already
			// strips a quote wrapping a WHOLE token, so only THIS glued form needs
			// the explicit unwrap.
			//
			// NOT ROUTED THROUGH pathCandidate/GluedFlagValue: this extraction is a
			// one-flag special case that has never gone through either (it
			// predates pg2-wxbr9's pathCandidate seam), and folding it in now would
			// mean re-deriving this same targetDir value from a candidate that
			// could ALSO match a non-flag positional — pathCandidate's whole
			// point. A direct, explicit unwrap on the value this loop already
			// extracted keeps the change to the one shape that regressed, matching
			// secrets.firstSecretRef's identical call and UnwrapGluedQuotes' own
			// pg2-9zgso decision record for why a shared helper is called
			// explicitly rather than pushed into a lower layer.
			unwrapped := cmdparse.UnwrapGluedQuotes(v)

			// pg2-mp9oq: UnwrapGluedQuotes DECLINES — returns v UNCHANGED — on
			// malformed quoting: a double-wrapped value (`''/etc/''`), one whose
			// interior holds the wrapper character (multi-segment concatenation
			// `'/etc/'x'/etc/'`, or adjacent glued quotes `'/etc'"'"'/passwd'`),
			// or a mismatched-quote-character pair. (A truly UNTERMINATED quote,
			// by contrast, makes the whole command unparseable — cmdparse.Parse
			// returns zero commands and evaluateCp is never reached for it; that
			// path is not this bug and is unaffected by this change — see
			// TestEvaluateCp_TargetDirectoryMalformedGluedQuotingAbstains.)
			//
			// A declined value stays quote-wrapped, so it still fails
			// looksLikePath below (no unquoted `/`/`./`/`../`/`~` prefix) EXACTLY
			// as the pre-pg2-6f2gu bug did for the CLEAN case: the destination
			// zone/writability check is skipped entirely and this branch falls
			// through to the unconditional Approve. MEASURED on this tree before
			// this fix (post pg2-6f2gu): with cwd /home/user/project,
			// `cp ./a.txt --target-directory='/etc/'x'/etc/'` and
			// `cp ./a.txt --target-directory=''/etc/''` both APPROVED regardless
			// of destination — the exact "unclassifiable value defaults to the
			// wrong thing" shape as pg2-9zgso/pg2-6f2gu, just for the malformed
			// subset UnwrapGluedQuotes itself declines to touch.
			//
			// FIX: detect the decline directly (unwrapped == v, and v opened
			// with a quote character — so UnwrapGluedQuotes actually attempted
			// and declined, rather than trivially passing through a value that
			// was never quoted at all) and refuse via hookio.Refused, the SAME
			// "can't tell, won't clear it" verdict (NoOpinion/Abstain) this file
			// already uses one line below for "destination is not writable" and
			// throughout readPathIssue for "references unknown path" / "has a
			// dynamically-expanded path arg". This is fail-closed and consistent
			// with the rest of the file's vocabulary: an unclassifiable
			// destination must defer to Claude Code's own prompt, never
			// silently clear.
			if unwrapped == v && len(v) > 0 && (v[0] == '\'' || v[0] == '"') {
				return hookio.Refused(module, "safe-commands: cp target directory has malformed quoting "+v+" (deferred to claude-code)")
			}
			targetDir = unwrapped
			break
		}
	}

	if targetDir != "" {
		if looksLikePath(targetDir) && !pe.Evaluate(targetDir).CanWrite() {
			return hookio.Refused(module, "safe-commands: cp target directory is not writable "+targetDir+" (deferred to claude-code)")
		}
		for _, a := range args {
			// pg2-wxbr9: see pathCandidate's doc.
			cand, ok, malformed := pathCandidate(a)
			if !ok {
				continue
			}
			// pg2-52eod: same decline detection as the --target-directory= arm
			// above, generalized through pathCandidate to this loop's OTHER
			// positional (source) arguments — see pathCandidate's doc.
			if malformed {
				return hookio.Refused(module, "safe-commands: cp source has malformed glued quoting "+cand+" (deferred to claude-code)")
			}
			if cand == targetDir {
				continue
			}
			if looksLikePath(cand) && !pe.Evaluate(cand).CanRead() {
				return hookio.Refused(module, "safe-commands: cp source references non-readable path "+cand+" (deferred to claude-code)")
			}
		}
		return hookio.RuleResult{Decision: hookio.Approve, Reason: "safe-commands: cp with known paths", Module: module}, nil
	}

	// Standard mode: last path-like arg is destination (write), rest are sources (read)
	var pathArgs []string
	for _, a := range args {
		// pg2-wxbr9: see pathCandidate's doc.
		cand, ok, malformed := pathCandidate(a)
		if !ok {
			continue
		}
		// pg2-52eod: a malformed candidate fails looksLikePath below (still
		// quote-wrapped) exactly as an ordinary non-path argument does, so
		// without this check it was silently DROPPED from pathArgs instead of
		// being judged as a source or destination — the standard-mode analog
		// of the -t/--target-directory= bypass pg2-mp9oq closed. It must
		// refuse immediately rather than let the loop continue, since a
		// dropped destination candidate can leave pathArgs empty and reach
		// the unconditional "cp with no explicit paths" Approve below.
		if malformed {
			return hookio.Refused(module, "safe-commands: cp has malformed glued quoting "+cand+" (deferred to claude-code)")
		}
		if looksLikePath(cand) {
			pathArgs = append(pathArgs, cand)
		}
	}

	if len(pathArgs) == 0 {
		return hookio.RuleResult{Decision: hookio.Approve, Reason: "safe-commands: cp with no explicit paths", Module: module}, nil
	}

	dest := pathArgs[len(pathArgs)-1]
	if !pe.Evaluate(dest).CanWrite() {
		return hookio.Refused(module, "safe-commands: cp destination is not writable "+dest+" (deferred to claude-code)")
	}

	for _, src := range pathArgs[:len(pathArgs)-1] {
		if !pe.Evaluate(src).CanRead() {
			return hookio.Refused(module, "safe-commands: cp source references non-readable path "+src+" (deferred to claude-code)")
		}
	}

	return hookio.RuleResult{Decision: hookio.Approve, Reason: "safe-commands: cp with known paths", Module: module}, nil
}

// normalizeExpr collapses whitespace for use as an I13 structural-delegate
// stack-frame key (pg2-1zrup) — the same whitespace-collapsing normalisation
// internal/engine's own normalizeExpression and internal/rules/docker's own
// normalizeExpr apply, reimplemented locally per that package's established
// convention (each delegating rule owns its own copy; hookio cannot export
// the engine's unexported one without a new dependency).
func normalizeExpr(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

// xargs option tables. extractXargsCommand parses the flags getopt-style so the
// VALUE of a value-taking flag is never mistaken for the inner command
// (pg2-imjrv: `xargs -E echo rm -rf` takes `echo` as the EOF string and runs
// `rm -rf <items>`, not `echo`). A dash token that appears in no table makes
// the whole leaf un-judgeable: guessing whether it takes a value is exactly how
// the wrong inner command got approved.
//
// Short flags (GNU findutils and BSD/macOS xargs together), by the letter that
// follows the dash. A cluster such as `-0rt` or `-n1` is walked letter by
// letter, as getopt does.
const (
	// xargsShortNoValue take no value.
	xargsShortNoValue = "0rtpxo"
	// xargsShortValue take a value: the rest of the token when non-empty
	// (`-n5`, `-I{}`), otherwise the NEXT argument (`-n 5`, `-I {}`).
	xargsShortValue = "adEIJLnPRSs"
	// xargsShortOptGlued are GNU's optional-argument flags (`-e[eof]`,
	// `-i[replace]`, `-l[lines]`): the value, if any, must be glued; they never
	// consume the next argument.
	xargsShortOptGlued = "eil"
	// xargsShortReplace take a replacement string (every occurrence in the
	// command is substituted with a stdin item). `-i` is the GNU optional-glued
	// spelling; its default replacement string is "{}".
	xargsShortReplace = "IJ"
)

// xargsDefaultReplace is the replacement string GNU `-i` / `--replace` use
// when none is glued on.
const xargsDefaultReplace = "{}"

// xargsLongNoValue are long flags that take no value (and no `=value`).
var xargsLongNoValue = map[string]bool{
	"null": true, "no-run-if-empty": true, "verbose": true, "interactive": true,
	"exit": true, "open-tty": true, "show-limits": true,
}

// xargsLongValue are long flags that require a value, given as `--flag value`
// or `--flag=value`.
var xargsLongValue = map[string]bool{
	"arg-file": true, "delimiter": true, "max-args": true,
	"max-procs": true, "max-chars": true, "process-slot-var": true,
}

// xargsLongOptGlued are long flags whose value is optional and, when present,
// MUST be glued with `=` (`--eof=END`, `--replace=R`, `--max-lines=2`); the
// next argument is never consumed.
var xargsLongOptGlued = map[string]bool{
	"eof": true, "replace": true, "max-lines": true,
}

// xargsReplacementIn reports whether any xargs replacement string occurs in
// text. An empty replacement string matches everything (fail closed).
func xargsReplacementIn(replStrs []string, text string) bool {
	for _, rs := range replStrs {
		if strings.Contains(text, rs) {
			return true
		}
	}
	return false
}

// extractXargsCommand parses xargs' own flags and returns the inner command
// executable, its remaining arguments, the replacement strings (-I, -J, -i,
// --replace) that xargs substitutes with each stdin item, and the values of
// every -a / --arg-file flag. Returns ("", nil, nil, nil) when no command is
// found OR when an option is not in the tables above (the leaf cannot be
// judged).
//
// The -a / --arg-file values are FILES XARGS ITSELF OPENS and reads for its
// items (pg2-b0qcjc): they are not the inner command's operands, so judging only
// the inner command's args never looked at them, and `xargs -a /etc/shadow cat`
// approved while `cat /etc/shadow` did not. The caller applies the read-path
// check to them.
func extractXargsCommand(args []string) (string, []string, []string, []string) {
	var repl, argFiles []string
	i := 0
	for i < len(args) {
		a := args[i]
		// pg2-wxbr9: NOT routed through pathCandidate. This loop finds where
		// xargs' OWN flags stop so it can return the INNER COMMAND NAME —
		// which, by definition, is whatever token does not start with "-". A
		// glued xargs flag's value carries no signal about that boundary, so
		// extracting one here would answer a question this loop never asks.
		// The inner command's own args (returned below) go through this
		// file's ordinary zone checks once Evaluate recurses into them.
		if !strings.HasPrefix(a, "-") {
			return a, args[i+1:], repl, argFiles
		}
		i++
		switch {
		case a == "--":
			// End of xargs' options: the next token is the command.
			if i < len(args) {
				return args[i], args[i+1:], repl, argFiles
			}
			return "", nil, nil, nil
		case strings.HasPrefix(a, "--"):
			name, val, glued := strings.Cut(a[2:], "=")
			switch {
			case xargsLongNoValue[name] && !glued:
			case xargsLongValue[name]:
				if !glued {
					if i >= len(args) {
						return "", nil, nil, nil
					}
					val = args[i]
					i++
				}
				if name == "arg-file" {
					argFiles = append(argFiles, val)
				}
			case xargsLongOptGlued[name]:
				if name == "replace" {
					if glued {
						repl = append(repl, val)
					} else {
						repl = append(repl, xargsDefaultReplace)
					}
				}
			default:
				return "", nil, nil, nil
			}
		default:
			for j := 1; j < len(a); j++ {
				c := a[j]
				if strings.IndexByte(xargsShortNoValue, c) >= 0 {
					continue
				}
				if strings.IndexByte(xargsShortOptGlued, c) >= 0 {
					if c == 'i' {
						if rest := a[j+1:]; rest != "" {
							repl = append(repl, rest)
						} else {
							repl = append(repl, xargsDefaultReplace)
						}
					}
					break
				}
				if strings.IndexByte(xargsShortValue, c) < 0 {
					return "", nil, nil, nil
				}
				val := a[j+1:]
				if val == "" {
					if i >= len(args) {
						return "", nil, nil, nil
					}
					val = args[i]
					i++
				}
				if strings.IndexByte(xargsShortReplace, c) >= 0 {
					repl = append(repl, val)
				}
				if c == 'a' {
					argFiles = append(argFiles, val)
				}
				break
			}
			if a == "-" {
				return "", nil, nil, nil
			}
		}
	}
	return "", nil, nil, nil
}

// isYqInPlace returns true if args carry a flag that turns yq into a WRITER:
// `-i`/`--inplace` (edits the given file in place) or `-s`/`--split-exp`/
// `--split-exp-file` (pg2-1wt3b — writes ONE NEW FILE PER RESULT, named from the
// expression; verified against yq's own `--help`, 2026-08-18, yq v4.34.2: "print
// each result (or doc) into a file named (exp)").
//
// PRE-pg2-1wt3b THIS TESTED ONLY `-i`/`--inplace`, so the split family fell
// through to the READ branch below (readPathIssue) instead of the write branch
// (hasUnsafeWritePath). For a path that is READABLE but NOT WRITABLE — the
// canonical case being `patheval`'s ReadOnly zone, e.g. `/nix/store/…` — that
// misclassification MEASURABLY auto-approved a write: on this tree, pre-fix,
// `yq -s '.a' /nix/store/abc123/file.yaml` answered `allow` (the read check sees
// only that the SOURCE is readable; the write branch's writability check never
// ran, and the split's real output file — typically written into the CWD, named
// from the expression — was never evaluated as a write target AT ALL). Folding
// this into the single MutatingFlags["yq"] vocabulary (cmdparse.HasAnyFlag) —
// rather than hand-duplicating the flag list a second time — is what keeps this
// function and pipesink.MutatingFlags["yq"] (its other consumer, for
// cmdparse.StageWritesInput) from drifting apart the way `-i` and `-s` just did.
//
// EXACT-TOKEN "--inplace" IS NOT THE pg2-os1kq/pg2-1xq3m BUG CLASS HERE — MEASURED
// NOT AFFECTED. That class needs a long-flag parser that accepts unambiguous
// PREFIX abbreviations (GNU getopt_long / GNU coreutils' parse-options); mikefarah/
// yq's flag parser (spf13/pflag, via cobra) does not. MEASURED on this tree,
// 2026-08-18, yq v4.53.2 (`yq (https://github.com/mikefarah/yq/) version v4.53.2`,
// this machine's `yq`) and separately yq v4.34.2: `yq --inplac '.a = 2' f.yaml`,
// `yq --in '.a = 2' f.yaml` and `yq --i '.a = 2' f.yaml` all answered `Error:
// unknown flag: --inplac` (etc.) and left the file UNCHANGED, exit 1 — every
// abbreviation pflag refuses outright, identically to a random unknown flag; only
// the full `--inplace` spelling (and the short `-i`) is ever recognised. So there
// is no shorter spelling to widen this test for, and adding one would be dead code
// for a spelling yq itself rejects. cmdparse.HasAnyFlag's exact-token-or-glued-`=`
// matching does not change that: an unrecognised abbreviation matches no key in
// MutatingFlags["yq"] either way.
func isYqInPlace(args []string) bool {
	return cmdparse.HasAnyFlag(args, cmdparse.MutatingFlags["yq"])
}

// isSedInPlace returns true if args contain -i, -i<suffix>, or any abbreviated
// spelling of --in-place.
//
// MEASURED AFFECTED FOR GNU sed, NOT REACHABLE VIA THIS SESSION'S RESOLVED `sed`
// (pg2-1xq3m, widening pg2-os1kq's class beyond `git`). This machine's `sed` on
// PATH resolves ONLY to /usr/bin/sed (BSD sed): `sed --version` answers `sed:
// illegal option -- -`, and even the FULL spelling is refused the same way —
// `sed --in-place 's/hi/bye/' f` errors identically before ever reaching the
// abbreviation question, so BSD sed itself is not this bug's shape. But this repo
// explicitly ships for NixOS too (see this repo's CLAUDE.md), where `sed` is
// ordinarily GNU sed, and GNU sed genuinely has the getopt_long abbreviation
// behavior the git class is about. MEASURED on this tree, 2026-08-18, GNU sed 4.9
// (`sed (GNU sed) 4.9`, built from this workspace's own nix store — no `gsed` is
// on THIS session's PATH, so it was invoked by its store path directly): with a
// fresh one-line file, `sed --in-place`, `--in-plac`, `--in` and even `--i` (the
// single character after `--`) ALL edited the file in place — i.e. every prefix
// down to the minimum possible length PERFORMED the write, and the prior
// exact-token test saw none but the first. `--i` is a BOOLEAN dangerous-flag test
// (only whether in-place mode is on, never the optional `=SUFFIX` value), so
// per cmdparse.HasLongFlagPrefix's doc an OPEN, unbounded prefix match is the
// correct — and fail-safe — matcher: over-matching only routes MORE invocations
// through hasUnsafeWritePath's write-path check below instead of the read-only
// readPathIssue path, never the other way. Using it also incidentally starts
// recognising the `--in-place=SUFFIX` glued form, which the old exact-token test
// never matched at all.
func isSedInPlace(args []string) bool {
	if cmdparse.HasLongFlagPrefix(args, "in-place") {
		return true
	}
	for _, a := range args {
		if a == "-i" || (strings.HasPrefix(a, "-i") && !strings.HasPrefix(a, "-in")) {
			return true
		}
	}
	return false
}

// isGofmtWrite reports whether gofmt args request writing files in place.
// gofmt only mutates with -w (a bool flag); every other flag (-l, -d, -s, -e,
// -r) and bare/path/stdin invocations print to stdout and leave files
// untouched. Go's flag package treats -w and --w identically and accepts
// -w=<bool>, so all those forms are matched. Anything containing -w is
// conservatively classified as a write so a mutating invocation is NEVER
// approved (the rare -w=false read-only form Abstains, which is safe).
func isGofmtWrite(args []string) bool {
	for _, a := range args {
		if a == "-w" || a == "--w" ||
			strings.HasPrefix(a, "-w=") || strings.HasPrefix(a, "--w=") {
			return true
		}
	}
	return false
}

// unzipValueFlags lists unzip flags that consume the next argument.
var unzipValueFlags = map[string]bool{
	"-d": true, "-x": true, "-P": true,
}

// evaluateUnzip handles unzip with archive (read) and destination (write) semantics.
func evaluateUnzip(args []string, pe *patheval.PathEvaluator, cwd string, module string) (hookio.RuleResult, error) {
	var archivePath, destDir string
	readOnly := false // -l or -t means list/test only — no extraction

	i := 0
	for i < len(args) {
		a := args[i]
		if a == "-l" || a == "-t" {
			readOnly = true
			i++
			continue
		}
		if a == "-d" && i+1 < len(args) {
			destDir = args[i+1]
			i += 2
			continue
		}
		if unzipValueFlags[a] && i+1 < len(args) {
			i += 2
			continue
		}
		// pg2-wxbr9: NOT routed through pathCandidate. unzip is an
		// Info-Zip-style tool: every flag is single-dash (-d, -x, -P, -l, -t,
		// plus the unenumerated -o/-q/-n/... that fall through to here) and
		// NONE support the GNU `--flag=value` glued convention, so there is no
		// glued value for cmdparse.GluedFlagValue to ever find on this
		// command — this skip is a genuine "not a candidate at all", not an
		// instance of the glued-value-discarding defect.
		if strings.HasPrefix(a, "-") {
			i++
			continue
		}
		if archivePath == "" {
			archivePath = a
		}
		i++
	}

	// Validate archive path is readable
	if archivePath != "" && looksLikePath(archivePath) {
		if !pe.Evaluate(archivePath).CanRead() {
			return hookio.Refused(module, "safe-commands: unzip archive references unknown path "+archivePath+" (deferred to claude-code)")
		}
	}

	// For read-only operations (-l, -t), no write check needed
	if readOnly {
		return hookio.RuleResult{Decision: hookio.Approve, Reason: "safe-commands: unzip read-only operation", Module: module}, nil
	}

	// Validate write destination
	writeDest := destDir
	if writeDest == "" {
		writeDest = cwd
	}
	if looksLikePath(writeDest) && !pe.Evaluate(writeDest).CanWrite() {
		return hookio.Refused(module, "safe-commands: unzip destination is not writable "+writeDest+" (deferred to claude-code)")
	}

	return hookio.RuleResult{Decision: hookio.Approve, Reason: "safe-commands: unzip with known paths", Module: module}, nil
}

// hasBashSyntaxCheckFlag returns true if args contain -n as a standalone flag.
func hasBashSyntaxCheckFlag(args []string) bool {
	for _, a := range args {
		if a == "-n" {
			return true
		}
	}
	return false
}

// DELETED, and the deletion is a coverage claim (pg2-52eod): extractBashSyntaxCheckFiles.
//
// It pre-filtered bash -n's args through pathCandidate before handing the survivors to
// readPathIssue, which promptly filters through pathCandidate AGAIN — the same helper,
// called twice, doing nothing the second call did not already do on its own. Worse, the
// pre-filter collected only the candidate STRING into a []string, with no room for
// pathCandidate's malformed return value, so a malformed glued value's fail-closed signal
// was lost between the two calls. The bash -n call site now hands pc.Args to readPathIssue
// directly — see the comment there.
