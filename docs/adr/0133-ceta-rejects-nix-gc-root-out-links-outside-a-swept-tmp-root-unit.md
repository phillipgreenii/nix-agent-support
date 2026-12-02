# CETA rejects Nix GC-root out-links outside a swept tmp-root unit, in both engines

**Status**: Proposed (the decider has not ruled; records an exception to ADR 0075 R1 if accepted)
**Date**: 2026-12-02
**Deciders**: Phillip Green II

## Context

Rule L-6 of the agent rules says an agent `nix build` MUST pass `--no-link` and MUST NOT leave a
`./result` link in a scratch or cache directory, because every such link is a GC root that pins its
whole closure. Prose alone did not hold: links kept appearing under directories nothing sweeps, and
a forgotten link under a cache directory once pinned 21.7 GiB of an old system generation until it
was found by hand.

The approver made it worse. The `nix` rule approves `nix build` and `darwin-rebuild build`
unconditionally, `nix-instantiate --add-root` is approved without looking at the root, and
`nix-build` and `nix bundle` have no rule at all, so nothing looked at where the link would go.

The tmp-root modules already define places that are swept automatically: a sweeper removes a whole
unit (a directory a fixed number of levels below the root) at once. A link inside a unit goes away
with the unit.

## Decision

1. **A live rule, `nix-out-link`, rejects a link outside a swept unit.** For every leaf the `nix`
   rule would approve as a build (plus `nix bundle`, `nix-build`, `home-manager build`, the rebuild
   tools' `build` and `build-vm`, `--profile` and `--add-root`) it works out where the GC-root link
   would land. A link that is determinably not an allowed link is a Reject. An undetermined link (an
   unknown variable, `$(...)`, an unresolved `cd`) is a NoOpinion floor that no later Approve lifts;
   it is never approved. An allowed link leaves the chain to decide as before.
2. **One definition of "allowed link".** A link is allowed when its parent directory, after symlink
   resolution, lies under a swept root with the link at least `depth + 1` components below it, the
   first component not exempt and no component starting with `.sweeping.`. The roots arrive in
   `CETA_SWEPT_ROOTS` from the tmp-root modules, and a root counts only while its marker file
   exists. The definition lives in one Go package (`internal/sweptroots`) so the rule, the effect
   engine and the stray-root backstop agree.
3. **Fail open and cover pool sessions.** With no active root the rule is not applicable, so a
   machine without tmp roots behaves as before. The trigger is the roots variable of the hook
   wrapper, not the session's `CLAUDE_CODE_TMPDIR`, so pool sessions are covered too.
4. **A logged exception marker.** `PG_NIX_OUTLINK_EXCEPTION='<reason>'` in front of the command
   makes the rule step aside; each honoured exception is appended to
   `nix-out-link/exceptions.jsonl` and counted. An empty reason is a Reject. The marker spelling is
   pinned against the always-on rules text by the marker parity check.
5. **Placement.** Registered immediately after `pg-gwm-worktree` and before `pathsafety`, `nix`,
   `safecmds`, `buildtools` and `pg-nix-log-wrapped`; `configrules` stays first, so a consumer
   `approvedCommands` entry naming a nix tool would still win.
6. **Both engines.** The effect engine gets the same judgement (a GC-root path effect and a policy
   for it) so the auto-mode classifier path agrees with the live rule. That half is a separate
   change and follows this one.
7. **L-6 is amended** to name the rule, the exact allowed location, `--no-link` as the default and
   the only form in a pool session, and the exception marker.

Rewriting the command (adding `--no-link` silently) was considered and rejected: input processors
run only on Approve or Ask, a silent `--no-link` breaks an agent that then reads `./result`, and
`darwin-rebuild` has no such flag. A `nix` PATH shim was rejected for the same reasons.

## Consequences

- A change to the rule chain order is an exception to ADR 0075 R1 (first-match-wins keeps its
  meaning; a new deny-by-policy rule moves ahead of the approvals it must override). Precedent:
  ADR 0104, ADR 0129 and the `pg-gwm-worktree` deny.
- About 4 denials in the 11 days since L-6 would have been caught, each fixed by one retry with
  `--no-link`; the deny message names the fix first.
- Builds run inside tools the hook never sees (`pn`, `pg-hooks`) are out of reach of the rule; the
  stray-root backstop covers them.
- The roots are only known where the home-manager wrapper renders `CETA_SWEPT_ROOTS`; a hook run
  without it (offline replay) never rejects.
