# Drain helper verbs move deterministic steps out of prose, under a context budget

**Status**: Accepted (the operator approved the implementation plan on 2026-12-02; supersedes the
freshness self-check of ADR 0089)
**Date**: 2026-12-03
**Deciders**: the operator (Phillip), by the plan approval and rulings of 2026-12-02

## Context

A permanent drain assistant starts a session with about 92k tokens of context (measured, 92,461
tokens at the first claim) before it has touched a bead. The `/pb:drain-beads` command, the
`beads-lifecycle` skill and the `pb:drain-one` skill dominate what this repository controls. The
drain context limit is 222,222 tokens, with a warning at 80%, an interrupt at 90% (about 200,000) and
a kill at 100% (operator ruling, Phillip, 2026-12-02, verbatim: "warn at 80%, interupt at 90%, kill at
100%, but bump the limit to 222222, which puts the 90% at around 200k."). Each full bead costs about
40k tokens today, so a session finishes two or three beads before the interrupt. Much of that cost is
deterministic procedure written as prose that the model re-reads and re-executes: derive the actor,
start the session mode, resume claims, probe for containers, count container hits, renew a lease.
The approved plan is `docs/superpowers/plans/2026-12-02-drain-context-diet.md`.

## Decision

1. **Deterministic drain steps become `pb drain` verbs.** A step with no judgment in it MUST be a verb
   whose first stdout line is `key=value` pairs starting `outcome=<word>`, with a `next=<word>` key
   naming the caller's next action when one exists. A payload MAY follow after one blank line. A
   refusal MUST print its line BEFORE the process exits non-zero. Callers MUST branch on the
   `outcome=` line first and treat the exit code as a redundant signal. The verbs of this change are
   `start`, `show`, `renew` and `container-hit`, plus new flags and hints on `claim-next`,
   `isolate`, `release` and `reclaim`. They are documented in `packages/pb/README.md`.
2. **Free text never rides a flag.** A flag value MUST be a plain token, a closed word vocabulary
   (the sentence is composed in Go) or a file path, because the live tool approver abstains on a
   quoted sentence. `reclaim --reason` therefore takes one of `halt`, `pinned`, `max-reached`,
   `persistent-bd`, `off-primary`.
3. **Context budget.** Drain's limit, warning, interrupt and kill points are the rulings quoted
   above. The verbs and the later size guards exist so that a session completes more beads before
   those points. The goal is a context at the first claim under 73k tokens (measured baseline
   92,461). A size budget on the always-loaded files, and pinned-phrase checks, stop it regrowing;
   they are tooling in this repository, never a runtime dependency of an installed plugin.
4. **Supersession of ADR 0089's self-check.** ADR 0089 records that the command's freshness
   SELF-CHECK diffs `drain-beads.md` only. The operator ruled (Phillip, 2026-12-02, verbatim): "remove
   the stale command check, i don't think it has really helped, but has caused confusion." The
   freshness self-check, its stale-command halt path and the `pb drain self-check` verb MUST NOT
   exist; plugin freshness is the operator's apply concern. This supersedes only that self-check
   clause of ADR 0089; the rest of ADR 0089 stands.

```mermaid
flowchart LR
    S["pb drain start"] -->|"resume=id"| W["pb drain show --probe"]
    S -->|"resume=none"| C["pb drain claim-next"]
    C -->|"container-hit"| H["pb drain container-hit"]
    H -->|"reclaim"| C
    H -->|"stuck, claim held"| T["STUCK routing"]
    C -->|"claimed"| I["pb drain isolate"]
    W --> I
    I --> R["pb drain renew at each step boundary"]
    R --> L["land, then pb drain release or reclaim"]
```

## Consequences

- A session pays for one verb call and one `outcome=` line instead of a prose procedure. The cost
  is that the prose and the verb MUST agree; the README per-verb sections are the reference.
- Exit codes added: 25 (`renew`, lease lost, equal to pg-gwm's own code), 26 (`container-hit`,
  stuck with the claim held). 11 (not mine) and 4 (not found) are the shared codes. Existing verbs
  keep their codes; `isolate` max-reached stays 12.
- With the self-check gone, a stale installed command is no longer detected by the command itself.
  A drain session that behaves like an old plugin is fixed by the operator applying the workspace.
- Later phases of the plan add further verbs (landing verification, stamp checks, a pointer brief)
  and slim the command and skills. Each documents itself in the README and does not change this ADR.
