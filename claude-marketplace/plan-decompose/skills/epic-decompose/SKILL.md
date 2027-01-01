---
name: epic-decompose
description: >-
  Use when a program epic's design is too large for one `plan-decompose` pass and needs
  splitting into phases first. Given a program epic id (and its design text), sketches phase
  boundaries for the remaining, not-yet-phased scope, runs an adversarial review and an
  approval gate, then creates each new phase as its own `plan-decompose` docket (an epic-typed
  phase bead) plus a sibling trigger bead that instructs a later claimant to run
  `phase-decompose` against it. Fires on: "this epic is too big to decompose in one pass",
  "split this program epic into phases", "phase this design out", "sketch the next round of
  phases for this epic". May run inline (Skill tool, interactive session) or via the
  `epic-decomposer` agent when offloading context from a heavy session. Do NOT use for
  decomposing an already phase-sized design into work packets (that is `plan-decompose` itself,
  invoked per-phase by `phase-decompose`), and do NOT use to re-verify a phase's design against
  already-landed upstream phases (that is `phase-decompose`'s own step, which dispatches
  `phase-plan-verifier`).
---

# epic-decompose — split a program epic's remaining scope into phases

`epic-decompose` SKETCHES and GATES phase boundaries for a program epic whose design is too
large for one `plan-decompose` pass; it NEVER authors phase content beyond what the design
specifies, and it never itself curates work packets — that happens later, once a person (or an
explicit override) approves the boundaries, via `phase-decompose` and `plan-decompose`
themselves. Design of record for this skill: the plan-decompose phasing design spec
dated 2026-09-04 (provenance only — this skill stands alone).

**Invocation id**: this skill lives in the existing `plan-decompose` plugin (per the design's
Decision 2), matching the convention `plan-decomposer.md` already uses for
`plan-decompose:plan-decompose`. Its plugin-qualified invocation id is
`plan-decompose:epic-decompose` — never the self-referential `epic-decompose:epic-decompose`,
since no plugin named `epic-decompose` exists.

Single mode: `split`. A dispatch brief MAY run it as one of two sub-modes, selected with `SUBMODE`
("Dispatched sub-modes" below). Without `SUBMODE`, `split` runs exactly as its steps state.

## Concepts

- **Program epic** — the bead holding a design too large for one decomposition pass. Owns zero
  or more phase beads directly (a fresh epic has none; a second phasing round finds the ones
  the first round created).
- **Phase bead** — one phase's own `plan-decompose` docket: an epic-typed bead (`-t epic`,
  labels `docket,phase`), never claimed for direct work, holding that phase's design slice.
- **Trigger bead** — a plain task, sibling of its phase bead (same `--parent`, not its child),
  labeled `phase-trigger`, whose sole purpose is to instruct a later claimant to run
  `phase-decompose` against the phase bead once its own upstream dependencies are satisfied.
- **`phased-epic` label** — applied to the program epic once at least one round of phases has
  split off it.

## Agent-nesting depth invariant

`epic-decomposer` (the dispatch agent for this skill) is an ORCHESTRATOR — it may hold the
`Agent`/`Skill` tools and dispatch `phase-split-reviewer`. `phase-split-reviewer` itself is a
depth-2 LEAF: its own agent file grants it `Read, Grep, Glob` only (no `Agent`, no `Skill`), so
it cannot recurse even if instructed to. No dispatch this skill makes exceeds depth 2 relative
to whatever invoked `epic-decompose` in the first place.

## Synthetic `pd_source` convention

Each phase bead's `pd_source` is set to `<program-epic-id>#phase<n>` — an issue-id-based
identifier the existing `pd_source` contract already permits ("path or issue id"). This is what
guarantees no two phases, ever, share a `pd_source`, so `find-docket` never again faces an
ambiguous "same source, different intended round" case.

## Mode `split`

1. **Resolve input**: the program epic id, and — when its design is chunked or externally
   referenced — the design text, read via the existing chunk-index convention (the epic's
   design field holds a header plus a numbered index of comment parts that is followed in
   order; see `plan-decompose-beads`'s `create-docket` mapping).

2. **Claim the program epic** for the run's duration: standard bd claim hygiene, explicit
   actor (the brief's `ACTOR` when it names one; a dispatcher that already holds the epic under
   that actor makes this the idempotent same-actor claim). This prevents two concurrent `epic-decompose` runs from both reading the phase
   inventory and creating overlapping phase/trigger beads. Release it — status open, assignee
   cleared — on EVERY exit path; a run that reaches step 8 (create beads) releases only after
   all beads are created and wired. This claim/release discipline is reused directly from
   `beads-lifecycle`'s existing claim hygiene, not invented here.

3. **`plan-sanity-check` inline**, via the Skill tool (`plan-decompose:plan-sanity-check`,
   never as its own agent dispatch), at level `raw-epic`. A `good_enough: no` verdict halts the
   run: release the claim, and report the gap — to your dispatcher, and (when a tracking bead
   was named) to that bead via `write-report` too. This is the same shape as `plan-decompose`'s
   own mode-`check` gap-report path.

4. **Read the existing phase inventory**: `bd list --parent <program-epic> --label phase
--status all -n 0 --json`. This live query — never a stored "already phased?" flag — is the
   SOLE idempotency signal. A binary flag cannot represent the actual state (some scope
   phased, some not); storing one would reintroduce, one level up, exactly the bug this design
   exists to fix.

5. **Sketch phases for the REMAINING (not-yet-phased) scope only.** Apply the floor: fewer
   than 2 remaining phases ⇒ propose exactly ONE phase covering all remaining scope — NEVER a
   bypass back to calling `plan-decompose` directly against the raw remaining scope, since that
   would skip the synthetic-`pd_source` mechanism above and reproduce this design's own
   motivating bug. Otherwise sketch the full multi-phase split. Boundary rule, reused verbatim
   from `plan-decompose`'s own: split only where a reviewer could reject one phase while
   approving another.

6. **Adversarial review**: dispatch `phase-split-reviewer` (subagent_type
   `plan-decompose:phase-split-reviewer`; a depth-2 leaf — see the invariant above) with three
   absolute FILE PATHS, never their text: the full design (written to one scratch file per run),
   the existing phase inventory (step 4's result, written to a file), and the proposed new
   phase(s) (step 5's sketch, written to a file and rewritten when a finding revises it). It
   checks: every
   design element lands in exactly one phase (existing + new) or is recorded as deliberately
   deferred; no new phase's Consumes cites a Produces shape only a LATER phase would create;
   each boundary is independently reject/approve-able. Findings loop back to step 5, capped at
   2 rounds (mirroring `plan-decompose`'s own semantic post-check cap): a finding recurring
   unresolved into round 2 ⇒ abort — release the claim, create no beads, `write-report` the
   unresolved finding, rather than loop indefinitely.

7. **Approval gate.** Presentation, either mode: a compact table — Phase | one-line scope |
   design elements covered | depends-on (existing or sibling new phases) | reviewer verdict —
   never the full verbatim phase text at this stage (available on request, or after approval,
   from the drafted phase content directly).
   - **Interactive**: present the table; ask a structured question with one option per
     proposed phase ("approve", "revise this phase's boundary"), plus an "approve all" option
     — never a single all-or-nothing yes/no. A "revise" answer loops back to step 5, scoped to
     ONLY the flagged phase(s) — sibling phases the human didn't flag are not re-litigated.
     Cap: after 2 revise-rounds on the SAME phase without full approval, stop, report this as
     a stalled approval (not a productive iteration), and ask the human directly what to do —
     never propose a scripted third option. A stalled approval needs a person's judgment about
     the process itself, not just the phase split.
   - **Background/dispatched**: `write-report` the reviewed table to the program epic AND add
     the label `human` to the program epic (surfacing this exactly like any other "a person
     must decide" state — no separate "hope someone reads the report" mechanism); release the
     claim; STOP with no beads created — UNLESS the brief named an explicit skip-approval
     override, in which case continue directly to step 8 and never apply the `human` label.

8. **Create beads** (only after approval, or under the skip-approval override), per new phase
   `k`, in an order that lets earlier-created phases be named as blockers by later ones. If the
   program epic was labeled `human` at step 7, remove that label in this same sweep — the
   question it marked is now resolved.

   **Choosing `k`**: `k` MUST NOT collide with a phase number already used by an earlier
   phasing round on this same program epic. Read the existing phase inventory's `pd_source`
   values (step 4) and continue numbering from the highest `k` found there on a second-or-later
   round — never restart at 1. This is required to satisfy the synthetic-`pd_source`
   mechanism's own uniqueness guarantee above: a restarted `k` on round 2 would collide with
   round 1's own phase-bead `pd_source` and reproduce the exact bug that mechanism exists to
   prevent.

   **Partial failure**: the design states no rollback/cleanup policy for a failure PARTWAY
   through this step (e.g., some phase/trigger beads already created when a later `bd create`
   or `bd dep add` call fails). Do not invent one. Treat this as "stuck" per your dispatcher's
   escalation ladder: report exactly which beads were created and which step failed, and let a
   human decide whether to clean up or continue by hand; do not silently delete beads or
   silently continue past the failure.
   - **Phase bead**:
     `bd create <title> -t epic --parent <program-epic> --no-inherit-labels --label docket,phase --design-file <phase-slice-file> --metadata 'pd_rev=1,pd_source=<program-epic>#phase<k>,pd_phase=precheck'`
     (plus whatever sizing-policy metadata the brief specifies or the fallback defaults
     supply, per `plan-decompose`'s own metadata table). Deliberately typed `-t epic`: this
     reuses beads' existing epic convention (never claimed for direct work, `bd ready` returns
     it, drain's `--exclude-type epic` keeps its own queue clean) rather than inventing a new
     "phase" bead-type. `--no-inherit-labels` and the explicit `--label` list are REQUIRED:
     without them the phase bead inherits every label the program epic carries, including
     `phased-epic` on a second phasing round, silently polluting the phase bead's label set.
     Title: `Phase <k>: <phase scope>`.

     **Slice content**: `<phase-slice-file>` holds the design's sections for this phase plus the
     design's whole "Major decisions" section, heading included, copied verbatim, whichever path
     led to this step. `phase-decompose` step 2 runs `plan-sanity-check` on the slice, and a slice
     without that section fails it, so the phase would go to a person instead of being
     decomposed. Copy entries, never write, shorten or fill one: an entry counts only in the
     operator's own words.

   - **Trigger bead**: a plain task, sibling of the phase bead — SAME `--parent` as the phase
     bead in this same step, NOT a child of it:
     ``bd create <title> -t task --parent <program-epic> --no-inherit-labels --label phase-trigger -p <phase-priority> -d "Run \`phase-decompose\` on \`<phase-bead-id>\`."``,
     title `Phase <k> decompose-trigger: <phase scope>`. `--no-inherit-labels` on the
     TRIGGER bead is not itself design-stated for this bead shape — it is this skill's own
     safety analogy to the phase bead's identical hazard: the trigger bead is also created
     with `--parent` in this same step, so without `--no-inherit-labels` it would inherit the
     same unwanted program-epic labels (e.g. `phased-epic`).

     **Priority — the trigger MUST carry its own phase bead's priority, never a fixed value.**
     `<phase-priority>` is the priority of the phase bead created just above, READ BACK from it
     (`bd show <phase-bead-id> --json`, jq path `.data[0].priority`) rather than retyped, so it
     is right whether the brief named a priority for that phase bead or `bd`'s own default
     applied. Why: the phase bead is `-t epic` precisely so drain-style consumers skip it
     (drain's `--exclude-type epic`), which means it is never itself claimed — its trigger is
     the ONLY path by which the phase ever gets worked, so the trigger's priority IS the
     phase's effective priority. A fixed priority (an earlier revision of this step hard-coded
     `-p 3`) silently demotes every phase below all ready work of a higher priority, however
     important the program is — observed on program epic `pg2-2j5ac.52` (bead `pg2-39owl`):
     P2 phase beads under a P1 program epic got P3 triggers, which sat ready and unclaimed
     behind unrelated ready P2 tasks.

   - **Wire — never a mixed epic/task edge.** `bd` 1.2.2 rejected `blocks` edges that mix an
     epic and a task in either direction ("epics can only block other epics, not tasks" /
     "tasks can only block other tasks, not epics" — verified 2026-09-10). `bd` 1.3.1 no
     longer enforces that check: re-verified 2026-10-09 in a disposable embedded database,
     where `bd dep add` accepted an epic/task `blocks` edge and rejected only an edge between
     an issue and its own ancestor or descendant. The phase bead is `-t epic`; the trigger is
     `-t task`. This procedure still does NOT wire either
     `bd dep add <phase-bead> --blocked-by <its own trigger>` or
     `bd dep add <trigger> --blocked-by <phase-bead>`: the design keeps the phase bead free of
     any gating edge and gates at the trigger, and that design is unchanged by the bd upgrade
     (whether to revisit it is a separate decision) — do not attempt either. This replaces both the phase-bead-to-trigger edge and the old
     trigger-to-phase-bead cross-phase edge this step previously specified; neither was ever
     actually wired in practice (the phase-bead-to-trigger edge was silently dropped, and the
     cross-phase edge fell back ad hoc to an epic-to-epic edge on the phase beads themselves
     plus a prose note on the trigger) — the exact shape that let concurrent drain sessions
     reclaim the same "ready" trigger forever, since the trigger itself carried no real edge
     (bead `pg2-8fjus`).

     The trigger's real gate is task-level, not phase-level: for every phase this new phase
     depends on (existing or new, from step 5), resolve that dependency down to the specific
     upstream work-packet bead(s) this phase's design actually Consumes, not the whole
     upstream phase — those specific packets are the only thing that could actually
     invalidate this phase's decomposition, and everything else in the upstream phase is
     irrelevant to whether this phase is safe to decompose.

     For each such dependency, query the upstream phase's own work packets — never its
     trigger, since a trigger is a SIBLING of its phase bead, both children of the program
     epic per Concepts above, never a child of the phase bead, so no exclusion filter is
     needed:

     `bd list --parent <that phase's phase-bead> --status all -n 0 --json`

     If every packet this phase's design Consumes-section names for that dependency is
     present in the result, wire the trigger to each named packet (matched the same way
     intra-docket packet ordering already resolves a named task reference to a real bead id,
     per `plan-decompose-beads`'s `wire-ordering` mapping), once per named packet:

     `bd dep add <this phase's trigger> --blocked-by <packet-id>`

     If the design only states phase-level scope with no packet-level Consumes detail, fall
     back to wiring against every packet the query returned instead — over-blocking is safe,
     under-blocking is not.

     If the query returns no packets at all, OR returns some but not the specific one(s) the
     design names, treat this dependency as NOT yet decomposed. This covers both a sibling
     phase created in this same `epic-decompose` run (no packets exist yet) and a phase whose
     decomposition is only partway through running concurrently — this step claims only the
     program epic, never an upstream phase or trigger, so it cannot serialize against that
     race, and the query may see a partial packet set. In either case, wire an interim
     placeholder instead (task-to-task, always legal):

     `bd dep add <this phase's trigger> --blocked-by <that phase's own trigger>`

     and record on this phase's trigger that it is a placeholder pending the upstream phase's
     own decomposition, and that `phase-decompose`'s Closeout step (see that skill) promotes
     it to real packet-level edges once that phase's packets fully exist — this step cannot
     do that promotion itself, since the packets it would need to name don't exist (or don't
     fully exist) yet:

     `bd update <this phase's trigger> --append-notes "<placeholder note>"`

     Each dependency is resolved independently this way — a phase depending on several
     upstream phases may end up with a mix of real packet edges and placeholder edges, one
     per dependency, not an all-or-nothing choice for the new phase as a whole.

     Verify every edge by read-back (`bd dep list`); run `bd dep cycles` after the bulk
     wiring, filtered to this program epic's beads.

     Verify every trigger's priority the same way: read back `.data[0].priority` from
     `bd show <id> --json` for each new trigger AND its phase bead, and compare. A mismatch
     here is an error this run just made (no person has had a chance to re-prioritize
     either bead yet), so correct it — `bd update <trigger> --priority <phase-priority>`, then
     re-read — before releasing the program epic's claim, and name the correction in the
     step 9 report.

9. **Label and report.** Label the program epic `phased-epic` (idempotent) and `write-report`
   the phase-split report (phase index, per-phase design-section coverage, review outcome,
   wiring) to it. Release the claim.

**Abort path**: any early exit (a gap report, review non-convergence at the cap, an
unresolvable ambiguity in step 5, a stalled approval at its own cap) creates no beads, releases
the claim, and leaves the program epic's phase inventory exactly as step 4 found it —
`write-report` states what was attempted.

## Dispatched sub-modes (`SUBMODE`)

For a dispatcher that collects the approval itself, through a support-request, instead of
through step 7's `human` label. The round trip is two dispatches: the first returns the reviewed
phase table, the second creates the beads from the answered table.

The brief carries the absolute repo root(s) and these keys:

| Key          | Value                                                                                           |
| ------------ | ----------------------------------------------------------------------------------------------- |
| `EPIC`       | the program epic id                                                                             |
| `ACTOR`      | the dispatcher's actor id, used for the step 2 claim and every other `bd` write                 |
| `SUBMODE`    | `approval-by-support-request` (first dispatch) or `create-from-table` (after an answer)         |
| `ANSWER`     | `create-from-table` only: `approved` or `revised`                                               |
| `TABLE_FILE` | `create-from-table` only: absolute path of the file holding the approved or revised phase table |

A `create-from-table` brief MUST also quote the operator's recorded answer (who, when, his
words) or name the closed support-request that holds it. Approving phase boundaries is his
decision, so a dispatcher's own `ANSWER` never stands in for his words, and neither does a
request an agent answered (DEC-4).

What each sub-mode runs of mode `split`:

| Step              | `approval-by-support-request` | `create-from-table`, `approved`      | `create-from-table`, `revised`                     |
| ----------------- | ----------------------------- | ------------------------------------ | -------------------------------------------------- |
| 1 to 3            | run                           | run                                  | run                                                |
| 4 (inventory)     | run                           | run, then re-check the table (below) | read only: input to the review and to choosing `k` |
| 5 (sketch)        | run                           | skip                                 | skip                                               |
| 6 (review)        | run                           | skip                                 | run ONCE, with `TABLE_FILE` as the sketch file     |
| 7 (approval gate) | replaced by the hand-back     | already passed                       | already passed, once the review passes             |
| 8 and 9 (create)  | skip                          | run                                  | run only when the review passes                    |

- **`approval-by-support-request`**: write the reviewed step 7 table, in that format, to a
  scratch file, and name each covered design element by its heading or number, because the second
  dispatch has only the table and the design to rebuild each phase slice from. Do NOT add `human`
  to the program epic and do NOT write the table to it: the dispatcher's request carries it.
- **`approved`**: the re-check fails when a design element in the table is already covered by an
  inventory phase or is no longer in the design, or when a `depends-on` names an existing phase
  the inventory does not hold. A failed re-check creates nothing and hands back `ABORTED`.
- **`revised`**: the operator's table is never edited or re-sketched here. Any review finding, or
  a file that holds no phase table, creates nothing and hands back `REVIEW-FAILED`; the findings
  go to a scratch file. The number of rounds is bounded by his answers, not by step 6's cap.
- **Phase slices** in `create-from-table` are rebuilt from the design's sections the table names;
  step 8's "Slice content" rule applies to them unchanged.

Release the claim on every exit, as step 2 states, then hand back. The report's FIRST line is
exactly one of these; details start on the second line:

- `APPROVAL-NEEDED table=<absolute path>`: the reviewed table is in that file; no beads exist.
- `CREATED phases=<id>,<id>,...`: the phase bead ids, in phase order; their triggers exist too.
- `REVIEW-FAILED findings=<absolute path>`: a revised table failed its review; no beads exist.
- `ABORTED reason=<text>`: every other non-success exit: a brief with a missing key, an unknown
  value, no operator answer or a skip-approval override next to `SUBMODE`; a refused claim; a
  `plan-sanity-check` `no`; step 6 unresolved at its cap; a failed re-check; a step 8 partial
  failure, whose details name the beads that were created.

**The dispatcher's side.** On `APPROVAL-NEEDED`, file a support-request on the `human` rung
(`support-request file --kind question --rung human --options-file <table>`) that blocks the bead
waiting for the split, and ask the operator to reply `approve` or to reply with a revised phase
table. Once it is answered, a response whose trimmed text is `approve` (any case) is
`ANSWER=approved`, with `TABLE_FILE` holding the request's own table; any other response, an
empty one included, is `ANSWER=revised`, with `TABLE_FILE` holding the response verbatim. On
`REVIEW-FAILED`, file a new request with the findings and the revised table.

## Consumers

`epic-decompose` may be run inline by an interactive session, or dispatched via the
`epic-decomposer` agent (this plugin) when a heavy session wants to offload the context cost.
Either path uses the same steps above. Its outputs — phase beads and trigger beads — are
consumed by `phase-decompose` (dispatched per phase-trigger bead) and, in turn, by
`plan-decompose` itself, run once per phase.

## Usage

- "this epic's design is too big for one `plan-decompose` pass — split it into phases" →
  resolve the program epic id, then run mode `split` inline or dispatch `epic-decomposer` with
  the program epic id, absolute repo root(s), and an optional tracking bead for gap reports.
- "sketch the next round of phases for `<program-epic>`" → same entry point; step 4's live
  phase-inventory query is what makes a second round safe to run without re-splitting already
  landed phases.
