---
name: phase-decompose
user-invocable: false
description: >-
  Use when a claimed phase-trigger bead is ready to run: verifies the paired phase bead's
  design text against what actually landed from its upstream phases, escalates to a person (a
  support-request blocking the trigger) on
  drift that needs judgment or on a sanity-check failure, and otherwise hands off to
  `plan-decompose` mode `decompose` to run that phase's own decomposition to completion. Fires
  on: claiming or working a `phase-trigger`-labeled bead, "run phase-decompose on this trigger",
  "verify this phase against its upstream phases and decompose it". Normally dispatched via the
  `phase-decomposer` agent by whoever claims the phase-trigger bead (a drain session, an
  interactive session, or a dispatched generic worker reading its instructions). Do NOT use to
  sketch new phase boundaries for a program epic (that is `epic-decompose`, which CREATES the
  phase and trigger beads this skill later consumes), and do NOT use to curate a phase-sized
  design into work packets directly — that is `plan-decompose` itself, which this skill hands
  off to unchanged once verification passes.
---

# phase-decompose — verify a phase against landed upstream state, then decompose it

`phase-decompose` VERIFIES one phase bead's design text against the ACTUAL landed state of the
phases it depends on, and otherwise defers entirely to `plan-decompose`: it never curates work
packets itself. Design of record for this skill: the plan-decompose phasing design spec
dated 2026-09-04 (provenance only — this skill stands alone).

**Invocation id**: this skill lives in the existing `plan-decompose` plugin (per the design's
Decision 2), matching the convention `plan-decomposer.md` already uses for
`plan-decompose:plan-decompose`. Its plugin-qualified invocation id is
`plan-decompose:phase-decompose` — never the self-referential `phase-decompose:phase-decompose`,
since no plugin named `phase-decompose` exists.

Single mode, no sub-modes.

## Concepts

- **Trigger bead** — a plain task, sibling of its phase bead, whose sole purpose is to instruct
  a later claimant to run `phase-decompose` against the paired phase bead once every phase it
  depends on has closed. This skill's whole procedure starts from a claimed trigger bead
  [design: §4 "Trigger bead"].
- **Phase bead** — the paired `plan-decompose` docket (an epic-typed bead) holding that phase's
  design slice, created with `pd_phase=precheck` already set — this skill never creates one,
  it only verifies and then hands one to `plan-decompose` [design: §8 step 5].

## Agent-nesting depth invariant

`phase-decomposer` (the dispatch agent for this skill) is an ORCHESTRATOR — it may hold the
`Agent`/`Skill` tools. It invokes `plan-sanity-check` and `plan-decompose` itself INLINE via the
Skill tool (no new dispatch depth: a skill invoked by whichever agent already holds the context
never creates one), and dispatches `phase-plan-verifier` via the Agent tool as a depth-2 LEAF —
that agent's own file grants it `Read, Grep, Glob, Bash` only (no `Agent`, no `Skill`), so it
cannot recurse even if instructed to. No dispatch this skill makes exceeds depth 2 relative to
whatever invoked the outermost skill [design: §3 Decision 9, §5.3].

## Mode (single, no sub-modes)

1. **Claim the trigger bead** — standard `bd` claim hygiene, explicit actor (the ACTOR your
   dispatcher passed; when the dispatcher already holds the claim under that actor, the claim
   is the idempotent same-actor claim). This prevents two
   claimants from both running `phase-decompose` against the same phase. Resolve, from the
   trigger bead's own text, the phase-bead id it names, and keep the trigger bead's own id —
   both are needed by every later step, including closeout. Release the claim on EVERY exit
   path except the success closeout (step 7), which closes the bead outright instead of
   releasing it. This claim/release discipline is reused directly from `beads-lifecycle`'s
   existing claim hygiene (B-1..B-6), not invented here [design: §8 step 1; §2
   "beads-lifecycle's dependency-vs-human modeling... and claim hygiene"].

2. **`plan-sanity-check` inline**, via the Skill tool (`plan-decompose:plan-sanity-check`, never
   as its own agent dispatch), at level `phase`, against the phase bead's CURRENT design text.
   A `good_enough: no` verdict routes straight to step 4's escalation mechanism, reason
   `"sanity check failed"` — do not simply leave the trigger open on a failing verdict; a
   silently-reclaimable failing trigger would re-fail identically forever [design: §8 step 2].

3. **Dispatch `phase-plan-verifier`** (depth-2 leaf) with all five of: the phase bead's own id,
   the trigger bead's own id (both already resolved at step 1), the phase bead's design text,
   the ids of the UPSTREAM phases this phase depends on, and the absolute repo root(s).
   - **Resolving the upstream-phase ids**: query `bd dep list <trigger-bead-id>` — NEVER
     `bd dep list <phase-bead-id>` (the phase bead itself carries no gating edge at all; by
     design nothing is wired to or from it for this purpose (bd 1.2.2 also rejected any
     epic/task-mixed edge; 1.3.1 no longer does) — see `epic-decompose`'s Wire step). The trigger bead's `--blocked-by` list is
     TASK-LEVEL, not phase-level: each entry is either an upstream work-packet bead (the
     common case) or, transiently, another phase's trigger bead (the PLACEHOLDER case, before
     that upstream phase has been decomposed — see `epic-decompose`'s Wire step). For each
     blocker, `bd show <blocker-id>` and check its labels: if it does NOT carry
     `phase-trigger`, it is a work packet, and its own `.parent` field IS the upstream
     phase-bead id directly — packets are children of their phase bead, never of the program
     epic, so this is always a single hop, never a membership scan. If it DOES carry
     `phase-trigger`, it is a placeholder blocker: its own `.parent` is the program epic (like
     any trigger, per Concepts above), not a phase-bead id, so parse its phase-bead id from
     its own description text instead — the same text-parsing convention step 1 above uses to
     resolve THIS phase's own trigger's phase-bead id ("Run `phase-decompose` on
     `<phase-bead-id>`."). Deduplicate to the distinct set of upstream PHASE ids this yields;
     that set is what gets forwarded to `phase-plan-verifier`.
   - **Why both ids are forwarded**: `phase-plan-verifier` needs the phase-bead id to know which
     bead's design field it may direct-edit on unambiguous drift, and needs BOTH ids to fill in
     the escalation-bead template's `Phase: <phase-bead-id> / Trigger: <trigger-bead-id>` header
     (step 4 below) and to wire `bd dep add <trigger-bead-id> --blocked-by <new bead>` on a
     genuine open question — neither id is otherwise available to it, since it is a fresh
     subagent with no other context [design: §8 step 4's template fields; §8 step 1, "the
     phase-bead id... and the trigger bead's own id" already resolved by this point].
   - The subagent reads the ACTUAL landed state of those upstream phases (their closed packets'
     `close_reason`s, and the real repo code/interfaces they produced) and compares it against
     what this phase's design text ASSUMES those phases produced.
   - **Unambiguous drift** (a cited interface/path/shape changed in a way the phase's design
     text can be mechanically corrected to match): the subagent ITSELF — it holds Bash/`bd`
     access for exactly this — direct-edits the phase bead's design field with the correction,
     and records what changed and why in an appended note. No `pd_rev` bump: no packets exist
     yet under this docket, so nothing is stale relative to the old text; bumping the revision
     here would track a distinction that has no consumer.
   - **Genuine open question**: the subagent ITSELF escalates via step 4's mechanism (it also
     holds `bd` access for this), reason `"open question"`, with the evidence it gathered.
   - **How you learn which outcome occurred**: the dispatched subagent's own final text report
     states plainly which of the two it did (naming the support-request id if it escalated) —
     you (phase-decomposer) branch on that report text, not a separate structured return field;
     there is no other channel [design: §8 step 3; §10 agent table row phase-plan-verifier,
     "Bash (repo inspection + bd CLI for its own direct edits/escalation bead)"].

4. **Escalation** (one shared mechanism, reused by steps 2, 3, and 6's abort case — not three
   separate patterns): file a support-request on the human rung that blocks the trigger bead,
   the same form `phase-plan-verifier` uses (filing rules: `beads-lifecycle` SR-9 to SR-11,
   which this file does not restate). Do NOT `bd create` a new human-labelled bead, and NEVER
   label the trigger bead itself. The text is read from files; the ask file uses this body
   template VERBATIM, so a person finding it cold can act on it without having read the design
   doc:

   ```
   Phase: <phase-bead-id> — <phase title>
   Trigger: <trigger-bead-id>
   What the phase design assumed: <...>
   What actually landed (or: what failed, and how): <...>
   Why this needs a person: <...>
   Options considered: <...>
   To resolve: edit the phase bead's design field to reflect your decision (state what you
   changed and why in your edit), then close this bead. The trigger unblocks automatically
   once you do — no separate step needed.
   ```

   ```bash
   support-request file --kind question --rung human --blocks <trigger-bead-id> \
     --title-file <title-file> --ask-file <ask-file> --actor "<ACTOR>"
   ```

   The helper writes the blocking edge to the trigger bead; read back `bd dep list
<trigger-bead-id>` to confirm it. When the helper is absent or prints `outcome=unregistered`,
   file the decision bead as `phase-plan-verifier`'s "Degraded exit" does, with the same body.
   Then release the trigger claim (status open, assignee cleared, using the ACTOR) — it is now
   genuinely blocked, so it cannot be reclaimed and re-fail until the open request closes. This
   dependency edge is what actually stops the loop, not a retry counter. Report back to
   whichever step invoked this: blocked, see `<new-request-id>`. `phase-decompose` halts here.
   Because resolving REQUIRES editing the phase bead's design as part of closing the request,
   the next `phase-decompose` run (triggered automatically once the dependency clears) sees the
   updated design text — `phase-plan-verifier` re-verifies against the NEW text and, correctly,
   does not re-raise the same question [design: §8 step 4].

5. **On a clean verify** (no drift, or drift fixed, and no escalation raised at step 3):
   invoke `plan-decompose` mode `decompose` INLINE via the Skill tool — you (phase-decomposer)
   continue as yourself; you do NOT dispatch a second `plan-decomposer` agent. Run it against
   the phase bead, which `find-docket` resolves as an existing docket with `pd_phase=precheck`
   (set explicitly at phase-bead creation time, never absent) and correctly RESUMES from that
   phase, proceeding through `plan-decompose`'s existing, completely unmodified pipeline: its
   own mode `check`, curate, size, pre-filter, cold-read, semantic post-check, wire, release
   [design: §8 step 5].

6. **If that inner `plan-decompose` run ABORTS** (`pd_phase=failed:<phase>`, per its own
   existing, unchanged abort semantics): escalate via step 4's mechanism, reason
   `"decomposition did not converge"`, citing the inner run's own failure report. Do not leave
   the trigger silently open [design: §8 step 6].

7. **Closeout** — only on a genuine `pd_phase=released` result from step 5.
   - **Promote any downstream placeholders FIRST**, before closing this trigger. Query `bd
dep list <this phase's own trigger-bead id> --direction=up` — `bd`'s reverse-dependents
     query, "what depends on this issue" (NOT the mutating `bd dep add` syntax; this is a
     read). The only thing ever wired `--blocked-by` a trigger bead is another phase's
     placeholder (`epic-decompose`'s Wire step, applied when that other phase hadn't been
     decomposed yet), so every result here is one such downstream trigger. For each one
     found: parse ITS OWN description text for the phase-bead id it names (the same
     text-parsing convention step 1 above uses), read THAT phase-bead's design field, and
     resolve which of THIS (closing) phase's just-created packets the DOWNSTREAM phase's
     design Consumes-section names — never this phase's own design, which cannot cite itself
     (same resolution `epic-decompose`'s Wire step already applies to an already-decomposed
     upstream phase). `bd dep add <downstream trigger> --blocked-by <packet-id>` once per
     named packet (falling back to every packet of THIS phase if the downstream phase's
     design only states phase-level scope), then `bd comment <downstream trigger>` recording
     the promotion. Do NOT explicitly remove the placeholder edge to this phase's trigger —
     closing this trigger below makes `bd` self-clear it automatically, same as any other
     blocker. Verify the new edges by read-back (`bd dep list <downstream trigger>`) before
     proceeding. If the `--direction=up` query returns nothing, there is nothing to promote —
     proceed directly to closing.
   - **Priority drift check — WARN only, never fix.** For each downstream trigger the
     promotion step above handled, compare its priority with its own phase bead's
     (`.data[0].priority` from `bd show <id> --json` on each — the two beads that step already
     reads). `epic-decompose` creates them equal and verifies that, because the trigger carries
     the phase's effective priority (consumers skip the epic-typed phase bead, so the trigger
     is the only thing ever claimed). A difference now means one of the two was re-prioritized
     since, and which one reflects the intended priority is an operator's judgment, not a
     mechanical correction — so change neither. State the mismatch (both ids, both
     priorities) in the promotion `bd comment` above and in your report back to your
     dispatcher. This covers only the downstream triggers this step already touches; it is
     not a sweep of every trigger under the program epic.
   - `bd close` the trigger bead with a reason citing the release. Because `bd` dependency
     edges self-clear when their blocker closes, this automatically unblocks every downstream
     trigger that was wired `--blocked-by` one of THIS phase's packets (real edges, from the
     promotion step above or from `epic-decompose`'s Wire step when this phase was already
     decomposed at sketch time) — each such trigger unblocks once the SPECIFIC packets it
     actually depends on close, not merely once this phase is fully decomposed, and not only
     once every packet in this phase closes. "The next phase isn't planned until the packets
     it actually needs are done" holds by construction, at whatever granularity the design
     names — this is a deliberate loosening of the earlier phase-level gate (operator
     ruling, bead `pg2-8fjus`, 2026-09-11): the old phase-bead-level gate (which epics'
     no-auto-close-until-every-child-closed behavior would have given, had the mixed-type
     edge been wired; bd 1.2.2 could not wire it at all) required the WHOLE upstream phase done; this requires only the
     specific packets named, which may leave the upstream phase's own unrelated packets still
     open.

## Consumers

`phase-decompose` is dispatched, normally via the `phase-decomposer` agent (this plugin), by
whoever claims a `phase-trigger`-labeled bead — a drain session, an interactive session, or a
dispatched generic worker reading its own instructions. Its output is either an escalation support-request
(a person's decision blocking the trigger) or a fully released `plan-decompose` docket for that
phase, whose trigger bead closing is what unblocks the next phase's own trigger in turn.

## Usage

- "this phase-trigger bead is ready — run phase-decompose on it" → claim the trigger bead, then
  run this skill's mode inline or dispatch `phase-decomposer` with the trigger bead's id and
  absolute repo root(s). Progress: the trigger bead's claim state, the phase bead's `pd_phase`,
  and any support-request filed along the way.
