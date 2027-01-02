---
description: >-
  Drain this pn-workspace's `bd ready --label human` queue by UNBLOCKING — the
  human-queue counterpart to /drain-beads. By DEFAULT excludes
  `human-focus-required` beads (see `--include-focus-required` /
  `--focus-required-only`). Loops: atomically claim one parked
  `human` bead under a distinct `-unblock` actor id, do ONLY enough to lift the
  human blocker (any kind of action, reusing drain's parked worktree/set), then
  RELEASE it back to the drain pool. It does NOT complete or land beads (narrow
  carve-outs below for close/substrate). Assumes `pn workspace apply` ran before
  invocation. Parallel-safe via atomic claims; accepts optional narrowing
  $ARGUMENTS. By DEFAULT this command runs the new pg-wi-flow loop
  (/pg-wi-flow:drain --attended); pass `--old` to run the procedure described
  below instead.
argument-hint: "[--old to run the old procedure below; otherwise the arguments of /pg-wi-flow:drain --attended. With --old: optional narrowing scope: a bead id, --label X, --priority N, --parent ID, or 'one'; optionally --monitor-if-empty and/or --no-engage]"
---

# /unblock-human-beads

## Loop choice (decide this FIRST, before anything else, including the actor id)

Look for the flag `--old` in `$ARGUMENTS`, wherever it stands.

- **`--old` ABSENT (default): run the new loop.** Invoke the `/pg-wi-flow:drain` skill with
  `--attended` followed by the whole of `$ARGUMENTS`, unchanged:
  `Skill({ skill: "pg-wi-flow:drain", args: "--attended <$ARGUMENTS unchanged>" })`.
  Then follow that skill and STOP reading this file: none of the rest of it applies.
  - If the new loop stops and reports that it does not know an argument (for example
    `--label` or `--monitor-if-empty`, which only the old procedure accepts), relay its
    report and tell the operator to name `--old` to run the old procedure with that argument.
    Never drop the argument silently.
  - If the `/pg-wi-flow:drain` skill is not available (the pg-wi-flow plugin is not enabled on
    this machine), STOP and tell the operator to name `--old`. Never fall back to the old
    procedure by yourself.
- **`--old` PRESENT: run the old procedure.** Remove `--old` from `$ARGUMENTS` first, then run
  everything below on the remaining arguments, which are what "`$ARGUMENTS`" means from here on.

You are the UNBLOCKER of one of several concurrent Claude Code sessions clearing the
`human`-blocked beads in this pn-workspace (the workspace containing your current working
directory). This is the counterpart to `/drain-beads`: those sessions skip every
`human`-labeled bead (they claim with `--exclude-label human`), so beads handed to a person
accumulate until a person clears them. A stuck drain bead does not reach this queue directly:
`pb:drain-stuck` ESCALATES it (`escalated`), and only a bead the escalation-triager could not
resolve arrives here, handed on by `hand-to-human` as `human` + `attention`. Your job is to **remove the human blocker** on each ready
`human` bead so a separately-running `/drain-beads` can then finish the work.

Work through the queue autonomously, ENGAGING the operator — the person running this
session — only where a bead genuinely needs human input, until no ready `human` bead (within
any `$ARGUMENTS` scope) is left to act on: each one is resolved, or LEFT for the operator for
now (see "Terminal actions" → LEAVE), and a left bead stays in the queue. Use `bd` for ALL task
tracking.

**You do ONLY enough to lift the human blocker — you do NOT complete the bead.** The
observed failure mode of a naive unblocker is that it "keeps trying to complete the bead";
that is forbidden. The instant a bead no longer needs a human's input or decision to
proceed as ordinary drain work, you STOP and RELEASE it — even if the implementation is 0%
done. Completing it is `/drain-beads`' job.

## Your actor id (do this ONCE, reuse all session)

Pick a STABLE, UNIQUE id, and make it **distinct from any `/drain-beads` actor**:

- Run `pb actor --role unblock --scratchpad <your session's own scratchpad dir>` and use what it
  prints. A freshly generated id is NOT persisted, so keep the printed value for the whole session.

The `-unblock` suffix is load-bearing: `/drain-beads`' resume query is
`bd list --status in_progress --assignee ID` with **no** label filter, so if this command
and `/drain-beads` ran under the same bare `$CLAUDE_SESSION_ID` in one session, a later
drain resume would recover THIS command's in-progress `human` beads and drive them as
ordinary work — defeating the `human` guard. Refer to your id below as ID, and pass it as
`--actor "ID"` on every `bd` claim/unclaim/comment/close/defer.

At the start of every claim cycle run `pb claims reclaim-dormant --actor "ID"` as ONE bare
command: it releases the claims of dead `-drain` and `-unblock` sessions idle for 6 hours (a live
process or a fresher transcript keeps the claim) and touches no other assignee.

## Label vocabulary (the person queue)

This command's queues are the person queue of the bead label vocabulary
(`docs/guides/bead-label-vocabulary.md` in `nix-agent-support`, ADR 0105): the single WRITE label
for "a person is the blocker" is `human`, and a bead the escalation path could not resolve
carries `human` + `attention` (written in one call by the `hand-to-human` command). The READ set
`HUMAN_LABELS` is `attention`, `human-focus`, `human-focus-required`, `human`; the queues below
select on `human` and `human-focus-required` because every handed-off bead carries `human`.
Planned operator work (verify, checkpoint and decision beads, and a handoff bead that carries
`human` per H-2 in `beads-lifecycle:handoff-bead`) stays `human` only, with no `attention`; a hand-off the escalation path could not resolve is written ONLY through
`hand-to-human`, never by hand. A RELEASE below strips `attention` together with `human`
(`attention` is in the drain queues' exclude list, so a released bead that kept it would stay
out of the drain pool); removing a label that is absent is a no-op.

**`stale-escalation` marker.** A bead may carry `stale-escalation` next to `human` and `attention`:
the `escalation-watchdog` command wrote it when a bead stayed `escalated` past its threshold and
handed it to the operator (`docs/guides/bead-label-vocabulary.md`). It means "automation ran out of
time, the cause may be infrastructure (disk, usage limit, auth) and not a decision only a person can
make": CHECK THE CAUSE FIRST (the bead's note names how long it was escalated and the last comment),
and when the cause was transient, release the bead back to the drain pool. It is in neither
`ESCALATED_LABELS` nor `HUMAN_LABELS`, it does not change which queue the bead is in, and ANY RELEASE
of a bead carrying it MUST add `stale-escalation` to the same `--remove-label` list, so the marker
does not follow a later genuine escalation.

**Producer-managed beads keep `escalated` (dedup-label rule).** Some beads are filed by an
automated producer that finds its own OPEN bead again only through a label query: the
`pg-router-probe` and `ccpool-probe` alert beads are looked up by the `escalated-all` dedup query,
which lists beads carrying `escalated` or a human label. A released bead with none of those labels
is invisible to that query, so the producer's next tick files a DUPLICATE for every alert still
firing (observed 2026-11-21: 18 duplicates about 20 minutes after a run released or
dependency-wired about 30 probe beads; `work-report` degraded beads have the same constraint).
Therefore, BEFORE any RELEASE or class-3 dependency release, detect a producer-managed bead: its
metadata carries `pg_router_escalation_fingerprint`, or another producer's lookup key that reads
labels. For such a bead:

- The RELEASE MUST keep exactly `escalated` and drop only `human`, `attention`, `stale-escalation`
  (and the other markers the release would normally drop); it MUST NOT strip every label. Add
  `--add-label escalated` if the bead does not already carry it. When the bead is wired behind a
  blocker this is harmless: the triager and `escalation-watchdog` both read `bd ready`, which skips
  blocked beads.
- If agent work must reach drain, file it as a SEPARATE work bead and wire the alert bead
  blocked-by that work bead; do not release the alert bead itself as the work item.
- MUST NOT close a producer-managed bead as a duplicate of a bead the producer cannot see (for
  example a `local-alert-triage` bead): the producer re-files it.

## Sourcing invariant (deferred-safety by construction — DO NOT REGRESS)

Claim work ONLY via the preview-then-claim sequence in "Template/formula exclusion" below
(never the bare atomic `bd ready --claim --label human`). `bd ready` already excludes
`in_progress`, `blocked`, `deferred`, and `hooked` issues, so deferred and in-flight beads
can never be processed. **Maintainer note:** do NOT switch the work source to
`bd list --label human` (it would surface deferred/blocked/in-progress beads) and do NOT
add `--include-deferred` — the "never touch a deferred bead" rule holds by construction,
not by a guard.

**Template/formula exclusion — claim via preview-then-claim, never the bare atomic claim.**
`bd ready` does NOT exclude `is_template=true` issues (a molecule TEMPLATE, e.g.
`merge-request.pr` — title `PR: {{title}}`, unrendered `{{base_branch}}` placeholders). Once
claimed, a template is READ-ONLY: every `bd` write path (`bd update`, `bd comment`) refuses it
with `cannot modify template : templates are read-only; use bd mol pour to create a work item`
— including the release write — so a template claimed via the bare atomic
`bd ready --claim` is PERMANENTLY STRANDED; there is no `--force`/override on any `bd update`
or `bd mol` subcommand to release it (observed live, 2026-09-15: `merge-request.pr`, this
bead's own trigger). Therefore the CLAIM step everywhere in this command (Goal/termination and
Main loop step 1) is NEVER the bare atomic form — it is always this two-step sequence:

1. **List candidates** (no `--claim`), applying whichever label filters the active mode uses
   (DEFAULT shown; substitute the `--include-focus-required` / `--focus-required-only` label
   set — see below — when one of those flags is active):

   <!-- pb-queue:unblock-human -->

   ```bash
   bd ready --label human --exclude-label refactor-campaign,human-focus-required --exclude-type handoff --json -n 0
   ```

   `-n 0` lifts the 100-row default cap, so no candidate is hidden behind left beads.

2. **Filter client-side**: walk the result array (`.data[]` under the `{"data":[…]}` envelope, the bare top-level `[]` when `BD_JSON_ENVELOPE` is unset — J-1) in the returned (priority) order and skip any entry
   whose `is_template` field is `true`. A template's OWN labels can omit `template` while its
   parent molecule carries it (`merge-request.pr` carries only `["human","merge-request"]`; its
   parent `merge-request` carries `["template"]`) — `is_template` is the only reliable signal;
   do not rely on the `template` label being present. Then, still before claiming, apply the
   **left-bead skip check** ("Tracking left beads" below): skip an entry whose id is in this
   invocation's in-memory `left` or `acted` set, or whose tracking file matches its row. A
   skipped candidate gets no claim, no release and no write.
3. **Claim the first surviving candidate**:

   ```bash
   bd update <id> --claim --actor "ID" --json
   ```

This introduces a small, ACCEPTED race window between steps 1 and 3 (a peer session could
claim the same candidate first) — strictly safer than the atomic form's failure mode, since a
lost race here just means retrying, never an unrecoverable stranded claim. Treat a step-3
failure (the candidate was claimed, closed, or deferred out from under you between steps 1 and 3) as a transient error: back off briefly and restart from step 1, never re-issue step 3 on the
same id unchanged. If EVERY candidate step 1 returns is a template (`is_template=true`), that
reads as an EMPTY result for whatever step invoked this sequence (Goal/termination → STOP per
"Goal / termination"; Main loop step 1 → no bead this pass) — never fall back to claiming a
template as a last resort.

**Handoff exclusion — every claim and list query carries `--exclude-type handoff`.** A bead of
type `handoff` that carries `human` is labelled because the operator must resume it personally
(H-2, the operator rulings of 2026-12-04 recorded in the `beads-lifecycle:handoff-bead` skill,
which superseded the 2026-10-02 ruling that labelled every attended handoff), so it WOULD match
`--label human`. This command MUST NOT take it: every `bd ready` / `bd list` query this command
uses to source work (the claim query, the goal-check query, the specific-id confirmation query)
MUST include `--exclude-type handoff`, as shown in the commands in this file. Arguments MAY NOT
remove it. A handoff without `human` is `/drain-beads`' to absorb. A
`human` handoff is protected from both queues only while it is unconsumed; a SPENT one is closed
by the `beads-lifecycle:handoff-bead` skill without asking (class 2 below).

**`human-focus-required` — dual-labeling invariant and default exclusion.**
`human-focus-required` is applied ONLY in addition to `human`, never instead of it — a bead
needing focused presence still needs a human decision by definition. This command is the ONLY
one that ever applies `human-focus-required` (see "Labeling a bead `human-focus-required`"
below), and `/drain-beads` never applies or removes either label. Per the operator's explicit
instruction, NEITHER command's exclusion logic may rely on that invariant holding — every
place that excludes `human-focus-required` from a claim query does so EXPLICITLY, in case a
bead is ever mislabeled with the latter but not the former (hand-edited, or a bug).

By **DEFAULT (no mode flag)**, every claim/goal-check query EXCLUDES `human-focus-required` in
addition to sourcing `human` — i.e. it behaves as it did before this label existed, MINUS
focus-required beads. These beads become invisible to a default run; they resurface only via
one of the two MODE flags below, which MUST NOT both be given in the same invocation (pick one,
or neither):

- `--include-focus-required` — the claim/goal-check query includes BOTH plain `human` beads and
  `human-focus-required` ones (today's pre-this-flag behavior: every ready `human` bead, no
  exclusion). Prompts happen exactly as they do today when a focus-required bead comes up.
- `--focus-required-only` — the claim/goal-check query is restricted to ONLY
  `human-focus-required`-labeled ready beads. Since every `human-focus-required` bead also
  carries `human` (the invariant above), `bd ready --label human-focus-required ...` alone is
  sufficient — `--label` is AND-semantics, `--exclude-label` is OR-semantics (confirmed via
  `bd ready --help`/`bd list --help`) — though `--label human,human-focus-required` (relying on
  the AND-semantics) is also correct and slightly more defensive, if preferred. The
  `--focus-required-only` query is:

  <!-- pb-queue:unblock-human-focus -->

  ```bash
  bd ready --label human-focus-required --exclude-label refactor-campaign --exclude-type handoff --json -n 0
  ```

These two flags are dedicated MODE flags parsed out of `$ARGUMENTS` BEFORE the rest of
`$ARGUMENTS` is applied as ordinary narrowing (see "Optional scope arguments") — they are a new
kind of top-level argument, not a per-bead narrowing filter, and are the sanctioned, deliberate
exception to "Arguments may only NARROW the query" below: they widen/narrow which HUMAN beads
are visible, by design, not a general safety-filter override.

## Goal / termination

The goal of this command is to KEEP UNBLOCKING `human` beads for as long as one is left to act
on. It is a loop, not a batch: finishing one bead (RELEASE, CLOSE, LEAVE or DEFER) is never a
reason to stop, and the only things that end it are the stop reasons in UL-2.

- **UL-1 (continue).** After every terminal action (RELEASE, CLOSE, LEAVE, DEFER, including a
  CONTAINER-RELEASE and a LEAVE taken because of `--no-engage` or because the operator could
  not answer), the session MUST go straight back to CLAIM (Main loop step 1) without
  stopping: in the same turn, or in the resumed turn after a pending subagent notification or
  an operator answer. It MUST NOT stop, hand control back, or ask the operator whether to
  continue. A bead this session has LEFT or DEFERred MUST NOT be claimed again in this session
  (the `left` and `acted` sets, "Terminal actions"): it is skipped in the preview list. If every remaining candidate is a LEFT bead, the list
  reads as empty (Goal met); a skipped DEFERred bead is instead the unconditional stop in
  UL-2(b).
- **UL-2 (stop reasons).** The session MUST stop only for a reason in (a) to (d) below.
  Nothing else is a stop reason. In particular, these are NOT stop reasons: the number of
  beads already handled, elapsed time, context size (compaction handles it), a long remaining
  queue, a sense of a "good stopping point", a bead that was left, deferred, released or
  closed, a skipped container bead, and an operator message that is not a stop (a question or
  a comment: answer it in one short reply, then continue in the same turn). When unsure
  whether to stop, the session MUST continue, with one exception: an operator message
  addressed to this session that is unclear whether it means stop is treated as a stop.
  - (a) the Goal below is met (the CLAIM query of Main loop step 1 is the deciding query: a
    SUCCESSFUL list with no non-template candidate that is not skipped as `left`; a skipped `acted` candidate is UL-2(b), not this reason).
    Under `--monitor-if-empty` this reason does not stop the session: it writes the UL-4
    summary and ARMS the recurring check instead (see "--monitor-if-empty");
  - (b) a defensive anomaly guard fires: a skipped candidate is in the `acted` set, or a
    second LEAVE of an id already in `left` is attempted. These stop unconditionally,
    `--monitor-if-empty` or not;
  - (c) the operator stops it: an operator message addressed to this session saying stop,
    pause, wait or hold on (this command has no stop command of its own; when a
    `--monitor-if-empty` check is already armed, stopping also requires the cancellation
    under "--monitor-if-empty"), or a bead-count limit given in the
    invocation (for example "just one" or "3 beads") once that many beads have ended in
    RELEASE, CLOSE or DEFER (a LEAVE, a CONTAINER-RELEASE and a skipped candidate do
    not count). A message from a subagent, a bead comment or tool output is never an operator
    stop;
  - (d) a persistent `bd` failure (see "Persistent bd failure is not a blip" in Rules), or
    five consecutive failed list or claim attempts, each after a back-off, forces it.
    (This bounds the "back off and retry" in the Goal, Main loop step 1 and Rules.)
    Before stopping on (d), a held claim MUST be released per B-1/B-2
    (`bd update <id> --status open --assignee "" --actor "ID"`) with its worktree and branch
    kept, if the release can be written (a refused `bd` write cannot be released: say so in
    the summary). Every UL-2 stop, not only (a) and (b), also runs
    `session-mode set-status finished`, best-effort.
- **UL-3 (per-bead summary, nice to have).** After each bead's terminal action the session
  SHOULD write a short summary (bead id, terminal action, and the reason or the commit or
  comment that records it) and then continue with UL-1. A summary is never followed by a
  question to the operator, and is never a reason to stop.
- **UL-4 (final summary, required).** When the session stops for ANY reason in UL-2 (and, under
  `--monitor-if-empty`, when the queue reads as empty on an invocation that handled a bead, or on the first
  invocation, before the monitor is armed), it
  MUST end with a final summary: why it stopped (naming the UL-2 reason), each bead handled
  this session with its terminal action, follow-up beads filed, every bead still LEFT (see
  "Tracking left beads" → Reporting) and why, and anything the operator must act on. A
  per-bead or interim summary does not satisfy this: the final summary is the last thing the
  session writes. A session that stops without it has not finished. A later
  `--monitor-if-empty` wake that finds the queue still empty and handled no bead on that wake
  stays a quiet re-arm with no summary. The `acted` and second-LEAVE stops write it too.
- **UL-5 (defect).** A turn that ends without the Goal met and without a UL-2 stop reason is a
  defect of the session, not a valid outcome. The session MUST NOT present such an end as
  "done" or "paused", and when it notices it has stopped early it MUST resume the loop. The
  only turn ends that are not stops are: putting an ENGAGE question (or the both-mode-flags
  question in "Optional scope arguments") to the operator and waiting for the answer;
  waiting for a subagent or background task this session started for the bead in hand; and
  arming the `--monitor-if-empty` re-check. A turn that ended for one of these resumes the
  loop at the same bead (for the both-mode-flags question, which is asked before any bead is
  held, at startup), and after its terminal action at CLAIM (UL-1).

You are DONE when a SUCCESSFUL run of the preview-then-claim sequence ("Sourcing invariant" →
"Template/formula exclusion") yields no non-template ready bead in scope that is not LEFT,
under whichever flag mode is active:

```bash
bd ready --label human --exclude-label refactor-campaign,human-focus-required --exclude-type handoff --json -n 0
```

zr-refactor campaign beads carry their own protocol; excluded here by design (zr-
refactor spec §3). `human-focus-required` is excluded here by DEFAULT only — drop it from
`--exclude-label` under `--include-focus-required`, or replace `--label human` with
`--label human-focus-required` (dropping this exclusion entirely) under
`--focus-required-only`. Filter out any `is_template=true` entry client-side before judging
whether the result is empty — a template left in the candidate set is NOT agent-workable and
MUST NOT be claimed as a last resort (see "Template/formula exclusion").

If that list SUCCEEDS (exit 0) and every non-template candidate is either in this invocation's
in-memory `left` set or matches the left-bead skip check (or there is no candidate at all), the
list counts as EMPTY: write the final summary (UL-4), then STOP — UNLESS this session was invoked with `--monitor-if-empty` (see
"--monitor-if-empty" below), in which case an empty result ARMS a recurring check instead of
stopping. If any skipped candidate is in this invocation's in-memory **`acted`** set (an id
this invocation DEFERred), STOP, UNCONDITIONALLY — `--monitor-if-empty` does NOT apply to this
branch, and it wins over "all left": a correctly DEFERred bead cannot reappear this run, so a
reappearance means the loop is stuck — this is a defensive guard, not the "queue is empty"
condition the flag changes. A second LEAVE of an id already in `left` is the same
unconditional STOP (defensive only: `left` ids are filtered out before any claim, so it cannot
fire in correct operation). If the
command ERRORS (a bd/dolt blip), that is NOT "empty" → back off briefly and retry; never
exit on an error — EXCEPT five consecutive failures (UL-2(d)) or a persistent condition that is not a blip (see "Persistent bd
failure is not a blip" near the end of this file), which MUST stop the loop.

### --monitor-if-empty

Accepted as one of this command's `$ARGUMENTS` (composes normally with the narrowing
arguments in "Optional scope arguments" below, and with `--no-engage`). It changes ONLY what
happens when the Main loop's CLAIM list (step 1) comes back a SUCCESSFUL empty result — no
ready `human` bead left to act on in scope, where a list whose every candidate is LEFT counts
as empty — the exact condition that otherwise means Goal met and STOP. It does **NOT** change
the OTHER termination conditions above (a skipped candidate in the `acted` set, or a second
LEAVE of an id already in `left`) — those are defensive anomaly guards, unrelated to the queue
being empty, and they STOP unconditionally regardless of this flag.

- **Flag ABSENT (default):** unchanged, byte-for-byte — an empty CLAIM result still means
  STOP, exactly as documented above.
- **Flag PRESENT:** instead of stopping, ARM a recurring self-paced check and end the turn:

  ```
  Skill({ skill: "loop", args: "/pb:unblock-human-beads --old --monitor-if-empty <carry
    forward any other $ARGUMENTS this session was invoked with>" })
  ```

  This is a deliberate DELEGATION, never a direct `ScheduleWakeup` call — for the same
  reason `/pb:drain-beads` documents under its own "--monitor-if-empty": `ScheduleWakeup`'s
  tool description scopes it to `/loop` dynamic mode and explicitly says not to call it
  from an orchestrator session directly. Only the `loop` skill's own dynamic (self-paced)
  mode arms the recurring `ScheduleWakeup` (a fallback-heartbeat-style delay) and
  re-invokes the SAME command text (`/pb:unblock-human-beads --old --monitor-if-empty …`) on
  each wake; the restarted command carries `--old`, or a wake-up would switch to the new loop.

  **On each wake** (this command running again, invoked by `loop`, from "Startup / resume"
  below — a FRESH invocation, so its in-memory `left` and `acted` sets start empty): the CLAIM
  query in Main loop step 1 runs exactly as always, and the tracking files ("Tracking left
  beads") skip the beads an earlier wake left that have not changed since; new or changed beads
  are triaged.
  - Bead found → resume the normal Main loop (UNDERSTAND → FRESHNESS CHECK → TRIAGE →
    terminal action) on it. The flag has no further effect once a bead is claimed.
  - Still empty → take this SAME arm step again (re-invoke the identical
    `Skill({ skill: "loop", ... })` call) and end the turn — no bead work, nothing else to
    report this turn (a quiet re-arm — noop: true).

  **Cancellation — no dedicated stop command exists for this one.** Unlike
  `/pb:drain-beads` (which has `/pb:stop-draining-beads`), this command has NO
  `stop-unblocking-human-beads` counterpart, and this flag deliberately does not add one —
  see this bead's (`pg2-dfdlt`) own notes on why inventing one wasn't warranted. The SOLE
  cancellation path for a monitor armed here is `session-wrapup:wrap-up-session`'s
  close-out: its Preamble cancels `ScheduleWakeup({stop: true})` unconditionally,
  regardless of which command armed it. To stop a monitoring
  `/pb:unblock-human-beads --old --monitor-if-empty` session, invoke that skill directly.

## Startup / resume (survives compaction)

1. Mark this session's mode (best-effort — `|| true`; a missing/broken `session-mode` tool
   must never block the actual unblock work): if `$ARGUMENTS` is 24 characters or fewer AND
   has at most one `--flag`, run
   `session-mode start unblock-human-beads --force --detail "$ARGUMENTS"`; otherwise first
   write a brief few-word summary of what it restricts to and pass THAT as `--detail` instead.
2. Invoke the `beads-lifecycle` skill (claim/release hygiene, dependency-vs-human blocker
   modeling, handoff preconditions, premise freshness, worktree-review label lifecycle) —
   before running `bd prime` or any other `bd` command. This is a session-level prerequisite
   for the whole run below, not a per-bead step to redo. Follow the `beads-lifecycle` skill's trigger table and Read each file it names for your situation (if the skill has that table); here: claim hygiene.
3. Run `bd prime` for workflow context.
4. Recover any bead you already own but didn't finish:

   ```bash
   bd list --status in_progress --assignee "ID" --label human --json
   ```

   If one exists, resume it (UNDERSTAND → FRESHNESS CHECK → TRIAGE → terminal action) before claiming new
   work.

5. Start with EMPTY in-memory `left` and `acted` sets ("Terminal actions" → LEAVE and DEFER).
   They live in conversation context, so they MUST be reset at the start of EVERY invocation,
   including a plain `/unblock-human-beads` run later in the same conversation and every
   `--monitor-if-empty` wake. Do NOT wipe the tracking directory (`<scratchpad>/left/`, see
   "Tracking left beads"): it is what carries a LEAVE across wakes.

## Main loop — repeat until the Goal is met

1. **CLAIM** — the preview-then-claim sequence from "Sourcing invariant" → "Template/formula
   exclusion" (the ONLY claim path; NEVER the bare atomic `bd ready --claim`, which can claim
   an unreleasable template):

   ```bash
   bd ready --label human --exclude-label refactor-campaign,human-focus-required --exclude-type handoff --json -n 0
   ```

   zr-refactor campaign beads carry their own protocol; excluded here by design (zr-
   refactor spec §3). `human-focus-required` is excluded here by DEFAULT only — see
   "Sourcing invariant" above for the `--include-focus-required` / `--focus-required-only`
   variants, which are parsed out of `$ARGUMENTS` (together with the behaviour flags
   `--monitor-if-empty` and `--no-engage`) before the narrowing filters below. If the
   invocation supplied `$ARGUMENTS`, apply the remainder as additional NARROWING filters on
   this list query (see "Optional scope arguments").

   Filter the result array (`.data[]` under the `{"data":[…]}` envelope, the bare top-level `[]` when `BD_JSON_ENVELOPE` is unset — J-1) client-side, in the returned (priority) order, skipping any entry whose
   `is_template` is `true`, then skipping any entry the left-bead skip check matches (its id
   is in `left` or `acted`, or its tracking file matches; see "Tracking left beads"). A skipped
   candidate gets no claim, no release and no write. Then claim the first surviving candidate:

   ```bash
   bd update <id> --claim --actor "ID" --json
   ```

   This claims the highest-priority NON-TEMPLATE ready `human` bead (assignee=ID,
   status=`in_progress`) and returns it. A SUCCESSFUL list whose every non-template candidate
   is skipped (in `left`, or matching the skip check), or that has none → no ready bead left to
   act on → Goal met → write the final summary (UL-4), then STOP (also run `session-mode set-status finished`, best-effort) — UNLESS
   this session was invoked with `--monitor-if-empty`, in which case take the ARM path in
   "--monitor-if-empty" above instead of stopping. If any skipped candidate is in `acted` (an
   id this invocation DEFERred), that is the `acted` STOP condition instead → STOP
   UNCONDITIONALLY, regardless of `--monitor-if-empty`, after writing the final summary (UL-4) (STOP wins over "all left"; also run
   `session-mode set-status finished`, best-effort — missing this STOP would leave the record
   `running` whenever the loop ends via this defensive guard instead of an empty result). A
   transient error on either call, OR the claim call failing because a peer claimed
   the same candidate first (the accepted preview-then-claim race window) → back off briefly
   and retry the WHOLE sequence from the list step (bounded by UL-2(d)), never re-issue the same claim call
   unchanged.

2. **CONTAINER GUARD** (defense in depth against a D-9 `beads-lifecycle` container-parent
   dominating the claim — ported from the container probe that `/drain-beads` applies through
   `pb:drain-one`, provenance `tc-ipgw`, ported by `tc-qwdys`). Run TWO checks, in this order, before treating the
   claimed bead as workable:
   1. **Container-note check.** Does the claimed bead's `notes` contain a container-marker
      pattern (contains "Do NOT claim this container bead for direct work", or is prefixed
      `[container note`)? This marker is a convention SHARED with `/drain-beads` and `pb:drain-one` —
      either command may write or read it.
   2. **Children-existence probe** — run ONLY when check 1 did NOT match:
      `bd list --parent <id> --status all -n 0 --json`. A NON-EMPTY result array (`.data` or the bare `[]`, J-1) is necessary but
      NOT sufficient — a bead can have children and still need its own independent human
      decision, so confirm against **D-9** (`beads-lifecycle` skill) that nothing on THIS
      bead's own text asks a question distinct from its children's (every live child either
      resolves on its own — closed, or already independently `human`-labeled so its own
      question surfaces on its own merits). If genuinely ambiguous, this is NOT a hit — fall
      through to UNDERSTAND/FRESHNESS/TRIAGE as normal; class 8/9 may still ENGAGE on this
      bead's own merits.

   A confirmed hit is a **CONTAINER-RELEASE**, distinct from the ordinary RELEASE in
   "Terminal actions" (which strips `human`): a container-parent's only two honest states are
   OPEN or CLOSED (**D-9**) — stripping `human` would hand it to drain with nothing
   implementable of its own — so `human` and every other label are left UNTOUCHED; only
   status and assignee change. It has the LEAVE shape ("Terminal actions").

   First read the bead's comments with the J-1 comment-text read shown under "Class 4"
   (re-check (a)), BEFORE writing this pass's comment, and look for an earlier
   `(/unblock-human-beads, Container guard)` FRESHNESS comment. One present means this is the
   SECOND release of this container (an earlier wake or session released it, and its 24 h
   tracking bound has passed; the tracking directory is per session, so it cannot carry this
   signal). Then write, in this order:

   ```bash
   # second release only: the container-note marker, so NEITHER command probes it again
   bd update <id> --append-notes "[container note $(date +%F)] Do NOT claim this container bead for direct work in /drain-beads or /unblock-human-beads -- D-9 container-parent, no independent decision of its own; real work/decisions are on its children." --actor "ID"
   bd comment <id> "FRESHNESS <ISO date> (/unblock-human-beads, Container guard): <sibling-open? per live child, verbatim> ⇒ premise LIVE. D-9 container-parent, no independent decision of its own -- real work/decisions are on its children. Releasing plainly (keep human, no defer, no close)." --actor "ID"
   bd update <id> --status open --assignee "" --actor "ID"
   ```

   Then read the baseline and write the tracking file (untagged) per "Tracking left beads", add
   the id to the in-memory `left` set (never to `acted`), and return to CLAIM. `left` skips the
   released container for the rest of this invocation and its tracking file skips it across
   wakes for 24 h, so a container that TIES or OUTRANKS every other ready `human` bead on
   priority can no longer be re-selected pass after pass by `bd`'s created_at-DESCENDING
   tie-break (provenance `tc-ipgw`; the SAME hazard was independently rediscovered here on
   `tc-w5rib.1`/`tc-d45t.1`/`tc-d45t`/`tc-gdpv` across 8+ `/unblock-human-beads` sessions over
   6 days before this guard existed — `tc-qwdys` ported the fix). No hit budget and no
   priority demotion are needed. Each re-triage after the 24 h bound writes another FRESHNESS
   comment, which changes `comment_count`; accepted.

3. **UNDERSTAND** (brief): `bd show <id>`. Read the `stuck:` comment/description to learn
   the blocker, and — if `/drain-beads` or a drain worker escalated one — note the branch/set
   location. The escalation comment names the branch and the repo; call that branch `<work-branch>`
   (`drain/<id>` by default, but a worker's may differ, e.g. `phillipg.NO-JIRA.<bead id>` in
   zr) and use it wherever this command says `<work-branch>`. The worktree is located by
   the branch, not by a fixed path: ask `git -C <repo> worktree list --porcelain` for the path that has
   `<work-branch>` checked out. When `pg-gwm config check` passes for the repo it is a pg-gwm lease
   under that repo's configured worktree root (if the lease has lapsed, the work sits on a
   `pg-gwm/dirty-reaped-*` branch listed by `pg-gwm preserved list`); otherwise (legacy path) it is
   conventionally `.worktrees/<id>`. If the comment gives no branch, or a probe on it resolves nothing,
   treat that as no parked isolation (the safe direction), never guess a name.

4. **FRESHNESS CHECK** (MANDATORY, and BEFORE triage) — the bead was parked at some earlier
   time and its body reads as though it were current. Re-verify its PREMISE against CURRENT
   reality with the named probes before you classify it. This is the step that stops the
   operator being handed a non-question. See "Freshness check" below. A premise the probes
   prove MOOT skips the rubric entirely and goes to CLOSE-AS-MOOT — with TWO exceptions: a
   class-1 substrate-mutating bead is still dispositioned BY class 1 (1b's ENGAGE unless 1a's
   losslessness proof holds), because the substrate guard turns on evidence about the ISOLATION
   rather than on the bead's premise, and a class-2 handoff bead is still
   CLOSED-WITH-ABSORPTION-TRACE, because its evidence is a TRACE of where each item now lives,
   not a probe reading.

5. **TRIAGE + UNBLOCK** — classify the bead with the rubric below (evaluate in order; first
   match wins) and do ONLY enough to lift the human blocker. **To ENGAGE means: pause the
   loop, present the specific decision/question to the operator in this session, and WAIT
   for their answer before acting** — this is the one point where autonomy yields to
   interaction. Not every class engages: classes 1a, 2, 3, 4, 6 and 7 are resolved mechanically and
   MUST NOT prompt. Under `--no-engage`, or when the operator cannot answer now, an ENGAGE
   point takes LEAVE instead (see "--no-engage" and "Terminal actions" → LEAVE). Any change
   that produces committed code/docs happens in the REUSED parked isolation (see "Isolation").
   Obey the stop predicate.

6. **Terminal action** — take exactly one of the four terminal actions (RELEASE / CLOSE /
   LEAVE / DEFER), per the rubric and "Terminal actions" below. Then go to 1 in the same turn
   (UL-1; an ENGAGE wait that ended the turn resumes in the answer's turn); the terminal action is never a stop reason, and MAY be followed by a short per-bead
   summary line (UL-3).

While a bead is claimed (`in_progress` + owned by ID), it is invisible to every
`/drain-beads` and peer unblock session (`bd ready` excludes `in_progress`), so all of
step 3–6 happens with no race. The bead re-enters a queue only at the terminal action
(including a CONTAINER-RELEASE, step 2's own terminal action for a confirmed hit).

## Freshness check (before TRIAGE — MANDATORY)

The `human` queue's dominant failure is not a wrong decision — it is a decision on a DEAD
question. Observed 2026-07-27: of the 9 human beads processed in one run, 5 were already
resolved or void. Commits had landed. Jira issues were `Closed`. An ADR draft's two target
module trees had been DELETED and unified elsewhere — one approval away from landing an
"Accepted" ADR prescribing edits to modules that do not exist. `git ls-tree` on the two paths
it named was the whole check.

Invoke the `beads-lifecycle` skill. Follow the `beads-lifecycle` skill's trigger table and Read each file it names for your situation (if the skill has that table); here: premise freshness. Apply its rules (F-1..F-10), running the NAMED PROBES from F-3 —
one per external referent the bead OR its `stuck:` comment names — keeping each decisive
output verbatim:

- `landed?` / `pushed?` / `patch-identical?` for commits and the parked `<work-branch>` branch;
  `path-exists?` / `symbol-shape?` for every file, module, or symbol the bead's design or
  steps EDIT; `ticket-open?` for external tickets; `sibling-open?` for referenced beads;
  `next-free-id?` for any "next free" number the bead recorded.
- **Before treating a description that reads as an open question ("DECISION NEEDED", "a person
  must choose", "operator: pick (a) or (b)") as still live, run `own-decision-recorded?` (F-10)
  against THIS bead's own `acceptance_criteria` field and its comments — in that order — first.**
  A recorded operator decision in either place makes the description's question-framing STALE
  even though its raw text still poses the question: the bead is class 7 (mislabeled / normal
  work), not class 8/9, and MUST NOT be re-presented to the operator as a live question
  (provenance: `tc-uqw6s`).
- **An earlier review is NOT a freshness signal** (F-6). The ADR above had been adversarially
  reviewed — verdict REVISE, two findings fixed, field tables checked against live source —
  and was stale anyway, because a thorough review of a snapshot ages exactly as fast as the
  snapshot. "It was already reviewed", "it looks plan-ready", and an approving review verdict
  MUST NOT stand in for running the probes.
- **Ambiguity is not mootness** (F-4). An unresolvable probe — `exit 128`, a missing repo, a
  referent too vague to probe — reads as STILL LIVE.
- **Premise STILL LIVE** → proceed to TRIAGE, and put the recorded line in whatever comment
  your terminal action writes, so the next reader inherits the check:
  `FRESHNESS: <ISO date> — <probe>=<decisive output> ⇒ premise LIVE`
  (or, when the bead names no external referent, `… ⇒ nothing to re-verify` — F-5).
- **Premise PROVABLY MOOT** → **CLOSE-AS-MOOT** (see "Terminal actions"). The bead is
  answered, not blocked: it MUST NOT be RELEASEd (drain would just re-park it) and MUST NOT be
  LEFT or DEFERred (it returns unchanged next time). A class-1 substrate bead and a class-2 HANDOFF
  POINTER are the two carve-outs (step 4).
- **A support-request whose blocked beads have ALL closed is moot.** List what it blocks with
  `support-request blocks --request <id>`; when no listed bead is open, close the request with
  `support-request withdraw --request <id> --responder operator --reason-file <file> --actor "ID"`
  (never a bare `bd close`), then take the CLOSE terminal action's moot trace.
- The `sibling-open?` reading is ALSO the recognition test for class 3
  (`label-to-dependency conversion`): a `stuck:` comment naming another bead as the thing it
  waits on is a DEPENDENCY, not a human question, and this probe already tells you whether
  that bead is still live. Do not re-run a parallel check in triage.
- This check is also what class 5 (`stale-precondition`) means by "re-derive from
  `DERIVED-FROM`", aimed at one citation: run the probe matching what the citation names —
  `path-exists?` / `symbol-shape?` for a path, `landed?` for a commit.
- It does NOT extend to applied-ness. There is no reliable applied-vs-not signal, which is why
  apply-waiting is a TRUST rule (below) and not a probe. The probes answer only what the bead
  RECORDED: commits, tickets, paths, symbols, sibling beads, derived ids.

## Triage rubric (evaluate in order; first match wins)

| #   | Class                                     | How to recognize                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   | Action                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| --- | ----------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 0   | **support-request**                       | the bead's TYPE is `support-request` (the type alone decides; a label or title never does)                                                                                                                                                                                                                                                                                                                                                                                                                                         | **PRESENT the request and carry out the operator's verb through the helper, NEVER a plain close.** See "Class 0" below.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| 1a  | **substrate-mutating, PROVABLY LOSSLESS** | the class-1 SHAPE — carries the `worktree-review` label, OR its work would remove/prune worktrees or workforest sets, delete `.worktrees/*` or a pg-gwm worktree, or otherwise mutate the shared isolation substrate other sessions depend on — AND all three legs of the LOSSLESSNESS PROOF hold, run by YOU in THIS session, in EVERY member repo: a CLEAN `git status --porcelain`, and every commit on the branch either an ancestor of the primary branch or patch-identical to one that is, corroborated by `git range-diff` | **TEAR DOWN, then CLOSE-AS-PROVABLY-LOSSLESS. NO operator prompt.** Record every probe output verbatim on the bead. **Still NEVER RELEASEd to drain.** See below.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| 1b  | **substrate-mutating, NOT proven**        | the class-1 SHAPE (as in 1a) and ANY leg of that proof fails, is unrunnable, or was not run — a DIRTY worktree, an unmatched commit, an inconclusive `range-diff`, a repo or worktree path the probes cannot resolve                                                                                                                                                                                                                                                                                                               | **ENGAGE the operator; NEVER RELEASE to drain** (drain auto-claims and prunes unattended). The DEFER recognition rule runs first; an operator who cannot act now (or `--no-engage`) → LEAVE. See below.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| 2   | **handoff bead**                          | a bead of type `handoff` (or one unmistakably so, per the `beads-lifecycle:handoff-bead` skill, which is the sole definition; any ambiguity means it is NOT a handoff)                                                                                                                                                                                                                                                                                                                                                             | **NO operator prompt. Follow the `beads-lifecycle:handoff-bead` skill:** a RESOLVED handoff is absorbed and closed without asking, even carrying `human` (every bead this command claims); only a `human` handoff that is NOT SPENT is the skill's GUARD, so LEAVE it (the LEAVE terminal action: release unchanged, untagged tracking file); typed handoffs are excluded from the claim query. Never demoted or deferred. See below.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| 3   | **label-to-dependency conversion**        | every live blocker named by the bead or its `stuck:` comment is ANOTHER BEAD — each resolves to an existing id whose `sibling-open?` probe reads `open` / `in_progress` / `blocked` — and nothing needs a person's decision, input, or authority                                                                                                                                                                                                                                                                                   | **CONVERT, then RELEASE. NO operator prompt.** `bd dep add` per blocker FIRST, then drop `human` in the single atomic release. See below.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| 4   | **planning session already required**     | carries the `planning-session-required` label — an earlier run already concluded the blocker is a design/planning SESSION, not a single answerable question                                                                                                                                                                                                                                                                                                                                                                        | **RE-CHECK the recorded evidence; NEVER re-present the question.** Still required (no evidence) → **LEAVE**: a silent skip to the next bead, NO operator prompt, never a DEFER. Session CONFIRMED held → drop that label (KEEP `human`) and re-enter the rubric. See below.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| 5   | **suspected stale precondition**          | carries the `stale-precondition` label — `/drain-beads` escalated it TWICE on the same `PRECONDITION-KEY`                                                                                                                                                                                                                                                                                                                                                                                                                          | **MUST NOT RELEASE as-is.** Re-derive from the park comment's `DERIVED-FROM` → CLOSE if the outcome already holds, else ENGAGE → rewrite → RELEASE. See below.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| 6   | **apply-waiting**                         | "verify/act after apply", deploy-gated content                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     | **RELEASE.** Trust that `pn workspace apply` ran before this command — see "apply-waiting = trust" below.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| 7   | **mislabeled / normal work**              | the label's reason is provably moot (referenced worktree already gone, decision already recorded in a later comment, transient infra passed, every named blocker bead now probes `closed`) and no human input is needed                                                                                                                                                                                                                                                                                                            | **RELEASE** — no operator prompt.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| 8   | **genuine decision / input**              | needs a design/architectural decision, is underspecified, or otherwise needs a person to move it forward                                                                                                                                                                                                                                                                                                                                                                                                                           | The DEFER recognition rule runs first (a live external event → DEFER per D-10, no prompt). Otherwise, if the question is MINOR (DEC-1), decide it, record it (DEC-3) and RELEASE; a major one is **ENGAGE** (only enough) as before, and if your loaded rules have no DEC section every class-8 question is an ENGAGE as before. For an ENGAGE → RELEASE if now drain-doable / CLOSE / LEAVE if the operator cannot act now (or `--no-engage`) / DEFER only on the operator's explicit instruction, per outcome. **Branch:** if the blocker is a design/planning SESSION rather than a single answerable question, do NOT put it to the operator as a decision — label `planning-session-required` (KEEPING `human`) and LEAVE. See "Class 4". If the ENGAGE instead matches the `human-focus-required` recognition test (not scoped to this row alone), label `human-focus-required` (KEEPING `human`) as part of the terminal action. See "Labeling a bead `human-focus-required`". |
| 9   | **uncertain**                             | you cannot confidently place the bead in a class above                                                                                                                                                                                                                                                                                                                                                                                                                                                                             | treat as genuine → **ENGAGE** (conservative; never silently auto-resolve).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |

**The FRESHNESS CHECK runs BEFORE this rubric, not as a row in it.** A bead whose premise the
probes proved moot needs no class — it is already resolved, so it goes straight to
CLOSE-AS-MOOT. Two classes are exempt. Class 1: a substrate-mutating bead is still dispositioned
by class 1 even when moot — by 1a if the losslessness proof holds, otherwise by 1b's ENGAGE, where
you hand the operator the probe output instead of a question. A MOOT PREMISE IS NOT THE
LOSSLESSNESS PROOF and MUST NOT be substituted for it: the freshness probes read what the bead
RECORDED, while 1a's three legs read the ISOLATION ITSELF, which no bead body can attest to.
Class 2: a handoff bead is CLOSED-WITH-ABSORPTION-TRACE even when its probes
read moot, because the evidence it needs is a TRACE of where each item now lives, and it may
still be the SOLE record of something. Do not confuse a moot PREMISE with class 7's moot LABEL
REASON: class 7 means the reason for the `human` label died but the work is still real, so it
RELEASEs to drain; CLOSE-AS-MOOT means the WORK ITSELF is answered, so there is nothing to
release; a pointer is neither, because it never held work of its own and its items may be STILL
LIVE where they now live.

## Labeling a bead `human-focus-required` (recognition test — ANY ENGAGE point, not class 8 only)

Not every ENGAGE is a quick decision. **To ENGAGE means: pause the loop, present the specific
decision/question to the operator in this session, and WAIT for their answer before acting** —
some ENGAGE points instead need the operator PRESENT AND WATCHING while something risky runs,
which a quick multiple-choice answer cannot satisfy. When an ENGAGE point matches the
recognition test below, apply `human-focus-required` (keeping `human`) as part of that terminal
action's `bd update`/comment, so later DEFAULT `/unblock-human-beads` runs stop re-surfacing it.
This command is the ONLY place that ever applies the label, always alongside `human` (the
dual-labeling invariant in "Sourcing invariant" above). Only an ENGAGE applies it: under
`--no-engage` no ENGAGE happens, so the label is never applied there (the ENGAGE point takes
LEAVE instead).

**The test:** the bead's ENGAGE decision is not answerable by a one-off choice regardless of the
operator's current availability — it requires the operator to be PRESENT AND WATCHING while a
risky, hard-to-reverse action actually EXECUTES (a live production change with real blast radius
and no cheap rollback), OR the ENGAGE question is itself literally "are you free/ready to do this
now?" rather than "which of these options?".

`tc-mldn3.6` is the canonical worked example already in the system (see its 2026-09-10 and
2026-09-12 comments) — a real, non-`--check` Ansible converge against bootstrap-critical
synfra/databackup, with a documented catastrophe precedent (`tc-x6qsv`) in the same epic; the
operator has twice said "not now" to watching it run, which is the "are you ready to watch this
now?" shape this test targets, not a multiple-choice question.

**This is NOT scoped to class 8 alone** — it applies to ANY ENGAGE point matching it. For
example, class 1b's substrate-teardown ENGAGE, which asks the operator to review a
dirty/unproven worktree in-session, can plausibly also need sustained presence rather than a
quick answer, depending on the specific case.

## Class 0 — support-request (recognised by type alone; first row of the rubric)

A bead whose type is `support-request` is a question, an action or a fault report that an agent
filed for a person. The rules are `SR-1`, `SR-4` and `SR-5` in the `beads-lifecycle` skill's
`references/support-requests.md`; follow them and read the request's comments first. This command
restates none of them.

1. **Fold first (`SR-1`, `SR-4`).** Fold any context answer that waits into the request before
   presenting it.
2. **Present** the request's body (the ask, its options and recommendation, or its steps and
   where to run them) and ask the operator what they want to do.
3. **Map the operator's verb to a terminal action.** Every close of the request goes through the
   helper with `--responder operator` and `--actor "ID"`, with the text in a file passed by a
   `-file` flag; this class never closes a request any other way.

| The operator says                   | Helper call                                                                                                                                                    | Terminal action |
| ----------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------- |
| the answer, or that it is done      | `support-request respond --request <id> --responder operator --response-file <file> --resolution answered` (`done` for an action)                              | CLOSE           |
| no, will not do                     | `support-request decline --request <id> --responder operator --reason-file <file>`                                                                             | CLOSE           |
| cancel the work behind the request  | name the work bead from `support-request blocks --request <id>`, then `support-request cancel-work --bead <work-id> --responder operator --reason-file <file>` | CLOSE           |
| send it back to the agents          | `support-request send-back --request <id> --responder operator --note-file <file>`, then the RELEASE action                                                    | RELEASE         |
| not now, at a stated time           | `support-request not-now --request <id> --responder operator --until <absolute-utc-time>`                                                                      | DEFER           |
| I need more context first           | `support-request ask-context --request <id>` (`SR-6`: no label by default), then `support-request release --bead <id>`; keep `human`                           | LEAVE           |
| I cannot act now (or `--no-engage`) | nothing written                                                                                                                                                | LEAVE           |

`respond` carries `--resolution answered` for a question or a fault diagnosis and
`--resolution done` for an action. A helper verb that fails or is refused ends none of the above:
leave its output in a bead comment, LEAVE the request, and never fall back to closing it any other way.

## Class 1a — provably-lossless substrate teardown (mechanical, and it MUST NOT prompt)

The class-1 guard exists because a teardown can destroy work no other copy holds. Where that CANNOT
happen, the prompt buys nothing. Observed on `pg2-kl0o4`: the operator was asked to approve a
teardown whose safety was already proven mechanically — the parked branch's only commit `6810ff9`
was patch-id identical to main's landed `92b5c1e`, `git range-diff` printed
`1: 6810ff9 = 1: 6810ff9`, and main even carried a follow-up on top. Nothing was unlanded, so the
teardown could lose nothing. **The operator's ruling, recorded on that bead:** _"if the bead is
complete and provably been landed, then you do not need to ask me. just clean up."_ That standing
ruling is this class's authority. A guard that fires on the LABEL rather than on the EVIDENCE makes
the operator a rubber stamp on exactly the cases where the evidence is strongest, and trains the
habit of prompting past real judgement.

**The proof is THREE LEGS, ALL required, run by YOU in THIS session** — never inherited from a bead
comment, a park note, or an earlier run, because a reading is valid only for the instant it was
taken (**F-1**). `main` stands for each repo's primary branch. For a workforest SET, run all three
in EVERY member repo:

```bash
# (c) CLEAN worktree — untracked files count as dirty (?? lines), so this MUST print NOTHING
git -C <worktree-path> status --porcelain

# (a)/(b) every commit on the branch is LANDED, or PATCH-IDENTICAL to one that is
git -C <repo> cherry -v main <work-branch>                       # F-3 patch-identical?
git -C <repo> merge-base --is-ancestor <sha> main; echo $?     # F-3 landed?, per commit
git -C <repo> range-diff main...<work-branch>                     # corroborates the patch-id half
```

Read the OUTPUT, not the exit status. The proof HOLDS only when ALL of:

- `git status --porcelain` prints NOTHING; and
- every commit on the branch either reads `landed?`=`0`, or appears in `git cherry -v` as a `-`
  line (an equivalent patch is already upstream under a DIFFERENT sha); and
- `range-diff` — which corroborates the patch-identical half only — pairs EVERY such commit with a
  main-side commit and that row reads `=`. EMPTY output is NOT a failure when there is nothing left
  to compare (a branch every commit of which is already an ancestor of main leaves both ranges
  empty); it IS a failure if a commit `git cherry -v` marked `-` fails to appear paired.

Anything else FAILS the proof, and the bead is **class 1b**: a `+` line in `git cherry -v`, a
`range-diff` row whose main side is `-------` (unpaired) or that reads `!` (paired but differing),
a repo/branch/worktree path the probes cannot resolve (`exit 128`, missing repo, path gone), or a
`git status --porcelain` with ANY line in it. Ambiguity is never proof (**F-4**), and an UNRUN leg
is a FAILED leg.

**A DIRTY worktree is ALWAYS 1b — there is no judgement call.** Uncommitted content is by
definition unreviewed and exists in exactly ONE place, so there is nothing to compare it against
and losslessness is not merely unproven but UNPROVABLE. That includes untracked files: a scratch
file may be the only copy of something. Only the operator may rule on a dirty tree.

Then, IN ORDER:

1. **TEAR DOWN** at the convention the isolation was created with.
   `git worktree remove <worktree-path>` comes first either way — it refuses a DIRTY worktree, so it
   is a SECOND guard on leg (c), and a refusal CONTRADICTS your proof: treat that as the proof having
   failed, keep the isolation in place, and go to 1b. Which branch/set command follows depends on
   WHICH leg carried the proof:
   - **Leg (a) — every commit is an ancestor of main.** `git -C <repo> branch -d <work-branch>` for a
     single repo, `pn-workspace-rules:cleanup-workforest` for a SET. Both re-check the ancestry
     themselves (`-d` refuses an unmerged branch; the skill KEEPS any member whose branch is not an
     ancestor of its primary), so they are second guards here too, and a refusal or a KEEP
     CONTRADICTS the proof → 1b.
   - **Leg (b) — patch-identical under a DIFFERENT sha.** `-d` WILL refuse, by design, because the
     branch genuinely is not merged; that refusal is EXPECTED and is NOT a contradiction. This is
     the `pg2-kl0o4` shape the standing ruling was made about, so
     `git -C <repo> branch -D <work-branch>` IS permitted — for a SINGLE repo, and only with the
     leg-(b) proof recorded per step 2.
     `-d`'s ancestry check and your patch-id proof answer the same question; the proof is the
     STRICTER of the two, and it is what licenses `-D`. Do NOT reach for `-D` on the strength of
     leg (a) alone — if a branch is an ancestor, `-d` already works.
   - **A SET member resting on leg (b) alone makes the bead 1b, not 1a.** Do not invoke the skill at
     all in that case. Forcing it past a member it would KEEP needs
     `--force-unlanded-branch-removal` / `--force-dirty-worktree-removal` /
     `pn workspace workforest remove --force`, those are OPERATOR-authorized (the same rule
     `/drain-beads` states), and their blast radius spans repos — so an agent MUST NOT pass one
     here. Record the proof you did establish and hand the set to the operator.
2. **RECORD the verdict and the proof, then CLOSE** — CLOSE-AS-PROVABLY-LOSSLESS under "Terminal
   actions" says exactly what to record and where. The recorded proof IS the close guard's
   confirmation, precisely as CLOSE-AS-MOOT's recorded probe is; the `worktree-review` label and
   its promoted priority are retired in the `bd update` that PRECEDES the close (W-4, W-6).

**What this does NOT relax.** The bead is still NEVER RELEASEd to drain — that half of the guard is
unconditional and this class does not touch it (see "substrate-mutating beads NEVER go to drain").
1a is an in-session CLOSE under the standing ruling above, so **W-8** holds unchanged: nothing
becomes drain-eligible, and if ANY substrate work REMAINS after the teardown (a member the skill
kept, a second set the bead names), the label STAYS and the terminal action is 1b's operator CLOSE
or, when the operator cannot act now, a LEAVE. **The asymmetry with `/drain-beads` is deliberate** — that command gets no such
carve-out; see the note at the end of "substrate-mutating beads NEVER go to drain".

## Class 2 — handoff bead (mechanical, and it MUST NOT prompt)

A handoff bead (type `handoff`) is a pointer to a previous session's work, not work itself. The
`beads-lifecycle:handoff-bead` skill is the SOLE contract for what counts as one, and for how it
is handled: invoke it and follow its handling (trace, file what traces nowhere, write
the trace comment, close, never asking the operator). This command restates none of it. An ambiguous bead is NOT a handoff
(the skill says so), and this command does not retype beads either way. `/drain-beads`
claims with `--exclude-label human`, and this command's claim query excludes type `handoff`
(`--exclude-type handoff`), so NEITHER queue claims a typed handoff: one without `human` is
drain's to absorb; one with `human` is the operator's to resume. What can still reach this class
is a bead that is
unmistakably a handoff (per the skill) but not typed `handoff`; it carries `human`, because
everything this command claims does. The skill's GUARD governs it (operator ruling of 2026-11-01,
recorded in the skill: close any resolved handoff without asking): read-only, re-probe and trace
it. If it is **SPENT** (nothing left live), it is absorbed and closed without asking
(CLOSE-WITH-ABSORPTION-TRACE). If it is **NOT spent**, LEAVE it: take the LEAVE terminal action,
which releases the claim unchanged (`bd update <id> --status open --assignee "" --actor "ID"` in
ONE call, keeping `human`; no comment, no close, no defer, no demotion, no retype, no new bead),
adds `<id>` to the in-memory `left` set and writes its tracking file (untagged), and mention it in
the end-of-run summary. (Provenance of the original class: `pg2-9ifbn`.)

**This class MUST NOT ENGAGE the operator.** `human` asserts a PERSON is the blocker; once every
item is absorbed there is no question for a person at all, so a prompt spends the one serial
resource to discover there never was one (**D-8**). The terminal action is whatever the skill
prescribes for the bead (see above: CLOSE when spent, else LEAVE for a `human` handoff): never a DEFER, re-park, or
priority demotion, and no operator exchange.

**Ranking.** BELOW class 1 — the substrate guard's never-release half is unconditional (**W-8**),
so a `worktree-review` pointer is dispositioned by class 1 like any other class-1 bead: 1b's
ENGAGE, or 1a's teardown-and-close if the three-leg proof holds (which reaches the same CLOSE this
class would, having also retired the isolation). ABOVE classes 3 and 6, because
a pointer's text COLLIDES with both: it NAMES beads (class 3 would read them as blockers, wire
edges and RELEASE) and it typically says "apply + verify" (class 6's apply-trust would RELEASE it
too), and either misroute hands a spent P0 pointer to the drain pool instead of closing it. Live
carrier: `pg2-prnqe` names `pg2-hlehy` AND an apply-and-verify step, and its `Resume here` also
holds an operator decision about a dirty canonical clone that no bead records — so it takes
step 2's file-FIRST path, not a bare close.

## Class 3 — label-to-dependency conversion (mechanical, and it MUST NOT prompt)

`human` means A PERSON IS THE BLOCKER — not "blocked". A bead waiting on ANOTHER BEAD was
mislabeled at park time: the label hid it from `/drain-beads` (`--exclude-label human`) AND
put it in your queue, where you have nothing to ask about it. Observed 2026-07-27:
`pg2-l3vdz` sat in this queue needing no human input of its own; 6 of its 8 sub-beads had
landed and it was waiting purely on two that needed decisions. Two `bd dep add` calls and one
release took it out of the human queue entirely, correctly absent from `bd ready` while
`status=open`, and it will flow to drain by itself when the blockers clear. **This class MUST
NOT ENGAGE the operator.** There is no question here, and a prompt spends the one serial
resource — the operator — to discover there never was one. Full contract: invoke the
`beads-lifecycle` skill. Follow the `beads-lifecycle` skill's trigger table and Read each file it names for your situation (if the skill has that table); here: label-to-dependency conversion. Apply its rules (**D-1..D-10**).

Recognition is mechanical and reuses work you have already done: the FRESHNESS CHECK's
`sibling-open?` probe reads the status of every bead this one names. All you add is the
judgement "does anything here need a PERSON?".

- A blocker that probes `closed` is NOT a blocker and MUST NOT be given an edge. If EVERY
  named blocker reads `closed`, the label's reason has simply died — that is class 7, RELEASE.
- A blocker with no bead is NOT a dependency. If the blocking work is not tracked, the bead is
  underspecified — that is class 8, ENGAGE. MUST NOT invent a placeholder bead to depend on.
- Both a bead AND a person in the way → this class does NOT match. Wire the bead half as
  dependencies anyway (step 1 below), then continue down the rubric for the human half; the
  `human` label stays, and see the mixed-blocker note at the end of this section (**D-7**).
- **A person-step blocker about a PR hangs under the PR's anchor, it does not block an anchor
  child.** When the blocker is a standalone person-step bead DIRECTLY about one PR's work and the
  blocked bead is a child of that PR's anchor (a bead outside the anchor would make bd refuse to
  close the child, so the all.closed sweep could never close the anchor), do NOT wire a `blocks`
  edge. REPARENT the step under the anchor instead (`bd update <step> --parent <anchor>`; find the
  anchor with `pg-connector issue list --query work-items-for-pr --param repo=<r> --param
pr_number=<n>`, the row whose `dedup_key` ends `:anchor`, or through bd metadata
  `repo`/`pr_number`). Reparenting adds no edge from the anchor to the step (D-9). A step only
  INDIRECTLY about the PR is linked with `related` or `discovered-from`, never `blocks`, to an
  anchor child.

Do these IN ORDER — the ordering is the whole safety property (**D-5**):

1. WIRE one edge per live blocker, FIRST, while the bead is still `in_progress` and owned by
   you — `bd ready` excludes it, so no peer session can observe this window. Prefer the FLAG
   form: the first id is the BLOCKED bead, the second is the BLOCKER, and the bare positional
   `bd dep add <blocked> <blocker>` reads identically written either way round, so that is
   where a reversal hides. A reversed edge blocks the WRONG bead, silently:

   ```bash
   bd dep add <id> --blocked-by <blocker-id>   # once per blocker; <id> depends on <blocker-id>
   bd dep list <id>                            # CONFIRM each blocker echoes back "(open) via blocks"
   ```

   Leave the type at its default `blocks`: `discovered-from` edges do NOT gate readiness
   (**D-3**), so that form would leave the bead drain-claimable while genuinely blocked. Do
   NOT pass `--no-cycle-check` — a cycle makes BOTH beads permanently unready, which is the
   very defect this class exists to undo (**D-4**).

2. COMMENT, carrying the FRESHNESS line the check produced:

   ```bash
   bd comment <id> "unblocked by REMODELLING, not by a decision: the only blocker was other beads (<blocker-id>[, <blocker-id>…]), now wired as bd dependencies. The human label was a mis-model — no operator input was needed. FRESHNESS: <ISO date> — sibling-open?=<status per blocker> ⇒ premise LIVE. BLOCKED-BY-BEADS: <blocker-id>[, <blocker-id>…]" --actor "ID"
   ```

3. RELEASE with the standard SINGLE atomic update — LAST, after every edge is in place. Strip
   `human-focus-required` in this SAME call too, if present — a bead that earned it during an
   earlier ENGAGE must not be orphaned from both commands. If the
   bead also carries `stale-precondition` or `planning-session-required`, drop those in this one
   call too (`--remove-label human,attention,human-focus-required,planning-session-required`): this class
   outranks both, so
   neither has been re-checked, and a finding that NO person is the blocker at all is stronger
   evidence than any session record that the marker's premise died. A lingering marker would
   re-trigger class 4 or 5 on a bead that has left this queue for good:

   ```bash
   bd update <id> --remove-label human,attention,human-focus-required --status open --assignee "" --actor "ID"
   ```

   `--status open`, never `blocked`: readiness is DERIVED from the dependency graph, so the
   bead is already out of `bd ready`, and a stored `blocked` status is a value nothing
   recomputes when the last blocker closes — it would strand the bead after the dependency
   resolved (**D-6**).

**This RELEASE is exempt from "RELEASE only when drain can progress", and a DEFER MUST NOT be
used in its place.** The bead is handed to the drain POOL, not to `bd ready`: it stays absent
until its blockers close, then becomes drain-workable with no further human touch. That is the
entire point. Substituting a DEFER for the edge would be wrong in kind — a defer window is a
TIMER that expires whether or not the blocker cleared, so the bead would return to THIS queue
unchanged and you would re-triage it forever. An edge IS the state.

**Mixed blocker (bead AND person).** Do step 1 for the bead half, then finish the human half
down the rubric. The `human` label MUST sit on the bead that actually HOLDS the question, and
which shape you have decides where that is:

- **The question is only answerable AFTER the blocker lands** → the label stays on THIS bead, so
  the terminal action is LEAVE, not RELEASE: LEAVE KEEPS `human` while clearing the claim
  (B-1/B-2), and the EDGE is the gate. No timer is needed on top of it (the edge already hides
  the bead from `bd ready`), so a DEFER is not used here either. Say so in the comment, because
  the consequence is not obvious: `bd ready`
  excludes blocked beads, so the bead now sits in NEITHER queue until its blockers clear, and
  only then resurfaces here. That is CORRECT — the question was not yet answerable. Verified
  2026-07-29: `pg2-4dz88`, `pg2-wr6lm.9`, `pg2-qhhil` and `pg2-r1f1j.9` each carry `human` with
  one open blocker, and none of the four appears in `bd ready --label human`.
- **The question is answerable NOW and independent of the blocker** → do NOT bury it behind
  the edge. ENGAGE on it now if it is genuinely yours to ask; otherwise file it as its own
  `human` bead with no blockers and depend on THAT, so it surfaces here immediately. THIS bead
  then takes the pure class-3 path and carries no label of its own — the `pg2-l3vdz` shape,
  where the driver held the deps and the sub-beads held the questions.

**Class 3 outranks both label classes below it** — `planning-session-required` (class 4) and
`stale-precondition` (class 5). All three are recognised mechanically, but class 3 is decided
from the bead's own text plus one `sibling-open?` reading per named bead, while class 5 requires
re-deriving a precondition from a `DERIVED-FROM` citation against CURRENT source — strictly more
expensive, and it can end in an ENGAGE. Class 3 also SUBSUMES class 5 whenever the "precondition"
turns out to have been a bead all along: replacing the prose with a graph edge IS the resolution,
and it needs no operator, so ranking it lower would route a non-question to the operator through
exactly the churn class 5 was added to stop. Against class 4 the collision is narrow, because
class 3 requires that NOTHING needs a person's decision, input, or authority and a still-required
design session contradicts that — so a bead that genuinely reaches class 3 still wearing
`planning-session-required` is wearing a DEAD marker, which step 3's release drops. It
ranks BELOW classes 1 and 2: the substrate guard's never-release half is unconditional (**W-8**),
so a substrate-mutating bead is decided by class 1 even when its blockers are all beads — 1b's
ENGAGE, or 1a's teardown-and-close — and a `worktree-review` bead never reaches class 3; and a spent handoff bead is CLOSED rather than remodelled — a
pointer that merely NAMES a bead is not BLOCKED by it, so wiring an edge here would release a
bead with nothing to implement.

**`stale-precondition` outranks apply-waiting.** A stale precondition presents EXACTLY as
apply-waiting ("verify after apply"), so the apply-trust rule below would RELEASE it, drain
would park it again on the same `PRECONDITION-KEY`, and the bead would churn between the two
queues indefinitely. The label means drain already escalated it TWICE on that key, so the
PREMISE — not the deploy state — is the suspect. Therefore:

- Re-derive the precondition from the `DERIVED-FROM: <repo>@<sha> — <path>` citation in the
  park comment, against CURRENT source. A precondition phrased against a MECHANISM that the
  cited commit has since removed is UNSATISFIABLE, not unmet.
- If the stated OBSERVABLE OUTCOME already holds, the bead is satisfied → **CLOSE**
  (operator-confirmed, per the close guard). Under `--no-engage` there is no operator to
  confirm it, so take **LEAVE** instead (tagged per the hidden-bead guard in "--no-engage").
- If the outcome genuinely does not hold, **ENGAGE** the operator, rewrite the precondition
  as an observable outcome with a fresh `DERIVED-FROM`, and only then **RELEASE** — removing
  `stale-precondition` in the same atomic update. Releasing it with the old precondition, or
  with the label still attached, just restarts the loop. An operator who cannot act now, or
  `--no-engage`, means **LEAVE** (the bead keeps `stale-precondition`).

**apply-waiting = trust, always.** This command EXPECTS `pn workspace apply` to have been
run before it is invoked. Every apply-waiting bead is RELEASEd on that premise; do NOT try
to verify applied-ness (there is no reliable signal distinguishing an already-applied
change from a not-yet-applied one). Accepted trade-off: a bead whose change was somehow not
in that apply round-trips harmlessly (drain can't confirm → STUCK → re-`human`) and
reappears next run — self-correcting, not dangerous.

**substrate-mutating beads NEVER go to drain.** Because `/drain-beads` auto-claims and can
run `pn workspace workforest remove` / delete `.worktrees/*` unattended, releasing such a
bead could destroy another session's in-flight isolation. **That half of the guard is
UNCONDITIONAL — it binds 1a exactly as it binds 1b**, and a recorded losslessness proof is NOT
licence to release one: drain is UNATTENDED, so the proof MUST be re-established by whoever acts
and MUST NOT be inherited from this session's finding, which is already a stale reading by the
time drain claims the bead (**F-1**). So for class **1b**: ENGAGE the operator and either (a)
resolve it in-session WITH the operator, serially and carefully, then CLOSE it; or (b) LEAVE it
(when the operator can't act now, or under `--no-engage`). Only the DEFER recognition rule
(a live external event, window per D-10) or the operator's explicit instruction DEFERs one. Never RELEASE
it, and never run a substrate-mutating action
autonomously OUTSIDE class 1a — 1a is the ONLY autonomous substrate action this command permits,
and only on its full three-leg proof.

**And the asymmetry with `/drain-beads` is DELIBERATE, not an oversight.** Class 1a belongs to
THIS command because a person is in the session: an unattended drain cannot notice a peer
committing into that worktree between the probe and the teardown, and it has no operator to fall
back to when a leg reads ambiguously. `/drain-beads` (and `pb:drain-one`, which it applies) therefore keeps the STRICTER posture — no
provably-lossless carve-out at all, and the only isolation it ever retires is the one IT created
for the bead it currently holds, after that bead's own work LANDED. Do not mirror 1a into
`drain-beads.md` or the `pb:drain-one` skill.

## Class 4 — planning session already required (re-check the evidence, never re-ask)

`planning-session-required` marks a bead whose blocker is a design/planning SESSION, not a single
answerable question. No multiple-choice prompt can discharge one, so ENGAGEing on it re-presents a
question the operator already declined by not holding the session — and every run re-pays the full
re-investigation cost to reach the same conclusion. The label is a REFINEMENT of `human`, never a
replacement: a PERSON is still the blocker, so both labels are carried together and `/drain-beads`
(`--exclude-label human`) still never sees the bead. Live carriers (2026-08-13): `pg2-kmd1s`,
`pg2-ajab`, `pg2-ff0i` and `pg2-4dz88` — each `open` with `human` AND `planning-session-required`.
Such a bead is LEFT, never DEFERred — operator ruling (Phillip, 2026-10-27): _"a design session
should not trigger a defer because then i lose sight on what needs to be designed."_ A LEAVE keeps
it in `bd ready --label human`, where the operator can see it.

**APPLYING it (the class-8 branch).** The moment triage concludes the blocker is a design session,
STOP — do NOT put the design question to the operator as a decision. Record an ENTRY MARKER, then
LEAVE. The marker is load-bearing: it is the only thing that makes the later re-check cheap, and
without a recorded SEARCH TERM the next run has nothing to look for (the same reason **W-2**
requires one).

```bash
bd comment <id> "[planning-session-required <ISO date>] BLOCKER IS A DESIGN SESSION, not an answerable question. THE DESIGN QUESTION: <one sentence>. EVIDENCE THAT WOULD CLEAR IT: <the artifact to look for — an ADR / behavior-doc section in <repo>, a decision recorded on this bead, or a sibling bead body>. SEARCH TERM: <distinguishing term>. Not presented to the operator: no multiple-choice question can discharge it." --actor "ID"
bd update <id> --add-label planning-session-required --status open --assignee "" --actor "ID"
```

`human` is NOT removed. That ONE `bd update` is the LEAVE: it carries the label add, `--status open`
and `--assignee ""` together (**B-2**, **B-3**), and no defer window. Then add `<id>` to the
in-memory `left` set and write its tracking file (untagged; "Tracking left beads").

**RE-CHECKING it (rule 2) — before anything else, and never by re-asking.** Run these against the
marker's SEARCH TERM, cheapest first, keeping each decisive output verbatim. This is NOT the
freshness check: those probes re-verify what the bead RECORDED, while this asks whether an artifact
that did not exist at park time now does.

```bash
# (a) a decision recorded on the bead — comments are NOT in `bd show --json`, so read them directly
bd comments <id> --json | jq -r '(if type=="object" and has("data") then .data else . end)[]?.text'

# (b) a decision recorded in ANOTHER bead's body. `bd search` matches title/ID only, excludes
#     closed issues, and caps at 50 rows, so it CANNOT answer this — use --desc-contains, and
#     `--status all` (measured: without it, `closed` rows are absent from the result):
bd list --desc-contains "<SEARCH TERM>" --status all -n 0 --json \
  | jq -r '(if type=="object" and has("data") then .data else . end)[]? | "\(.id) \(.status) \(.title)"'

# (c) a landed design doc / ADR / behavior-doc section, in the repo the bead names
git -C <repo> log --oneline --since=<marker date> -- docs/adr docs/behavior docs/guides
git -C <repo> grep -l -i -- '<SEARCH TERM>' main -- docs/
```

Evidence is DECISIVE only when it states an OUTCOME for the marker's design question — a chosen
approach, an `Accepted` ADR, a written design. A restatement of the question, a bead that merely
mentions the term, a plan to hold the session, and an ADR still `Proposed` are all NOT evidence, and
elapsed time is NEVER evidence (rule 5). Absence of evidence means the session has NOT happened.

- **Still required (no decisive evidence) → LEAVE, and move straight on to the next bead.** MUST NOT
  prompt the operator, MUST NOT re-litigate, MUST NOT remove the label. Write the recheck comment
  ONLY when the decisive output DIFFERS from the output recorded in the previous
  `[planning-session-required-recheck …]` comment (read with re-check (a) above); otherwise write
  nothing and just LEAVE — an identical recheck comment every day is churn for peer sessions and
  `/unstick-beads`. Then LEAVE:

  ```bash
  bd comment <id> "[planning-session-required-recheck <ISO date>] STILL REQUIRED — <probe>=<decisive output verbatim, or: no match>. No operator prompt: the design question is unchanged. SEARCH TERM: <distinguishing term>." --actor "ID"   # only when the decisive output changed
  bd update <id> --status open --assignee "" --actor "ID"   # LEAVE: keeps human AND planning-session-required
  ```

  The tracking baseline is read AFTER this release ("Tracking left beads"), so this session's own
  recheck comment is already in it and does not re-trigger its own triage.

- **Session CONFIRMED held → drop the marker, then re-enter the rubric from the top** and
  disposition the bead normally — usually writing the decided design into the bead and RELEASing it.
  Drop the label in its own `bd update` while the bead is still `in_progress` and owned by you (it is
  invisible to every queue in that window — the property class 3 relies on), and that write MUST NOT
  drop `human` (**W-6**'s shape): the design now exists, but the remaining question may still be a
  person's, and the re-triage decides.

  ```bash
  bd update <id> --remove-label planning-session-required --actor "ID"
  bd comment <id> "[planning-session-required-resolved <ISO date>] SESSION HELD: <probe>=<decisive output verbatim> ⇒ <the decided outcome>. Marker dropped; re-triaged as class <n>." --actor "ID"
  ```

**The skip is a LEAVE — one of the four terminal actions, not a new one.** "Terminal actions" still
permits exactly one per claimed bead and this path takes LEAVE, so nothing there is weakened. The
claim is released by that single `bd update`, which sets `--status open` AND `--assignee ""` in one
write (**B-1**/**B-2**/**B-3**) — so the bead is never left `open` with a non-empty assignee, the
stranded shape **B-6** describes, which `bd ready --claim` skips and `bd update --claim` rejects.
The bead stays in `bd ready` (ruling above: the operator keeps sight of what needs designing), and
the loop still terminates: the in-memory `left` set skips it for the rest of this invocation, and
its tracking file skips it across wakes until it changes or 24 h pass. The re-check after that
costs one comment read against a recorded SEARCH TERM, and the bead can never reach the drain pool,
because `human` stays attached.

**Ranking.** BELOW classes 1-3 — class 1 claims every substrate-mutating bead (to 1a or 1b) and
class 2 every spent pointer, whatever else they carry, and class 3 excludes this
shape by its own test (it requires that NOTHING needs a person, which a still-required design
session contradicts). ABOVE classes 5-9. Above 5, 6 and 7 because each ends in a RELEASE — 6 on the
apply premise, 5 after an ENGAGE, 7 on a dead label reason — which would hand drain a bead whose
design does not exist AND strand the marker on a bead that has left this queue. Above 8 because
that is the entire point: class 8 matches every `planning-session-required` bead on sight and would
ENGAGE, which is the re-nagging this class exists to remove.

**The marker is SELF-CLEARING, so it cannot permanently strand a bead.** Rule 4 drops it on
evidence; class 3 drops it as dead if the bead turns out to have been blocked only by other beads.
And because a LEAVE never hides the bead, a still-required session stays visible in the `human`
queue the whole time.
It has no priority side effect — unlike `worktree-review` it never promotes, so there is no
`Promoted P<n>->P0` record to restore.

## The `worktree-review` label has an EXIT — clear it when you adjudicate

The class-1 trigger above is a MARKER ("an isolation artifact exists that only a person may
rule on"), not a permanent property of the bead. Nothing used to remove it, so an
already-adjudicated bead re-triggered this operator prompt on every later run and a later
sweep re-promoted and re-parked it; and because the sweep records its promotion as
`Promoted P<n>->P0` in `notes` and nothing undid that, adjudicated beads keep a P0 that no
longer reflects urgency. Invoke the `beads-lifecycle` skill. Follow the `beads-lifecycle` skill's trigger table and Read each file it names for your situation (if the skill has that table); here: the worktree-review label
lifecycle (`references/worktree-review.md`). Apply its rules (W-1..W-8). In this command that means:

- **Read the promotion record BEFORE the terminal action** (W-3) — you need `<prior>`:

  ```bash
  bd show <id> --json | jq -r '(if type=="object" and has("data") then .data else . end)[0].notes // ""' | rg -o 'Promoted P[0-9]->P[0-9]' | tail -1
  ```

- **The exit condition is a RECORDED VERDICT** (W-4) — which of keep / fix-forward / discard /
  tear-down applies, plus what was done and what remains. A 1b ENGAGE exchange produces it; on the
  1a path the three-leg PROOF plus what you removed IS it, and the verdict is `tear-down`. Either
  way, write it on the bead. "The operator looked at it" is not a verdict — W-4 asks for a recorded
  verdict, not for a person having been consulted — and until one is recorded the label MUST stay.
- **This does NOT weaken the substrate guard** (W-8). The guard fires on the label OR on the
  work itself, so the label is a SUFFICIENT trigger, never a necessary one — clearing the
  marker cannot let a genuinely substrate-mutating bead escape class 1. If the verdict leaves
  substrate work to do (a set still to tear down, worktrees still to prune), the label STAYS
  and the terminal action is CLOSE-in-session or LEAVE, never RELEASE. LEAVE meets the purpose of
  `beads-lifecycle` W-8 (it keeps the label and the promoted priority and never makes the bead
  drain-eligible), and W-8 names it for operator unavailability (operator ruling, Phillip,
  2026-10-27).
  **Class 1a does not weaken
  it either**: it is an in-session CLOSE, so the action W-8 actually forbids — a RELEASE that makes
  the bead drain-eligible — stays forbidden, and W-8's "in-session CLOSE with the operator" is
  satisfied by the operator's standing ruling for provably-landed teardowns (see "Class 1a") plus
  the proof recorded on the bead.
- **No promotion record** (W-7) — `rg` printed nothing: the pre-promotion priority is
  unrecoverable from the bead (the live carriers `pg2-8u0ul`, `pg2-fijqu`, `pg2-kl0o4` are this
  shape, so this is the COMMON case, not an edge case). Still remove the label, leave the priority
  UNCHANGED, record `NO promotion record; priority left at P<n> — unverified.`, and ask the
  operator for the right priority in the SAME class-1b exchange — you already have them. Do not
  guess, and do not let it become a silent no-op. **On the 1a path there is no exchange to ask in**,
  and one MUST NOT be opened for this: record the gap, leave the priority unchanged, and note in the
  comment that no exchange was held. The bead is being CLOSEd, so its priority routes nothing —
  W-7's prompt exists to keep an OPEN bead correctly ranked, and there is no open bead left to rank.

## Terminal actions (exactly one per claimed bead — there is no automatic "re-park")

This catalog governs disposition after TRIAGE (Main loop step 5). A bead the Container guard
(Main loop step 2) confirms a hit on is dispositioned by CONTAINER-RELEASE instead — see that
step — and never reaches TRIAGE at all.

There are four terminal actions: RELEASE, CLOSE, LEAVE and DEFER. Operator ruling (Phillip,
2026-10-27): _"this skill should be able to release or close or do nothing for now or defer."_
LEAVE is "do nothing for now"; DEFER is used very sparingly (see its two routes below).

- **RELEASE** (default) — the human blocker is lifted and drain can make progress on what
  remains. If lifting the blocker produced an artifact, commit ONLY that artifact — the
  thing that IS the blocker-lift (e.g. the operator's decision captured as an ADR/spec/
  config the drain subagent will build on) — never implementation progress; if no
  committed artifact was needed, RELEASE without committing. Then `bd comment <id>`
  recording what unblocked it (and the worktree pointer, if any).

  **If the human blocker was lifted by an OPERATOR DECISION (an ENGAGE this session — not a
  mechanical class 3/6/7 finding, which has no decision to record), the agent MUST ALSO rewrite
  the bead's DESCRIPTION in the SAME exchange as the release-comment above — a comment alone is
  NOT sufficient.** The description is what a later freshness check's `own-decision-recorded?`
  probe (F-10) and the NEXT drain claim read first; recording the decision ONLY in a comment is
  exactly the gap `tc-uqw6s` reported: `tc-ldoz` and `tc-a8f8s` had the decision in a comment
  only (never in `acceptance_criteria` or the description) and were re-parked as `human` within
  hours on the strength of the still-question-framed description text alone. Use
  `bd update <id> -d "..."` for a short rewrite or `bd update <id> --description-file <path>`
  for a long one, matching whichever the bead's existing description style calls for. The
  rewrite MUST SUPERSEDE the stale framing, never merely append alongside it: rewrite or strike
  the "DECISION NEEDED" / "a person must choose" / "(a) ... or (b) ..." question text, state
  plainly what was decided (and, when it matters to a later reader, by whom and when), and keep
  any part of the original description that still describes real, undone work. This is the same
  supersession discipline the always-on agent rules' "Superseding Rulings" (S-1/S-2) require for
  a bead body carrying an instruction a later ruling supersedes, applied here to the RELEASE
  path specifically. Then hand it to the
  drain pool with a SINGLE atomic update:

  ```bash
  bd update <id> --remove-label human,attention,human-focus-required --status open --assignee "" --actor "ID"
  ```

  Strip `human-focus-required` here too, if present — a bead that earned it during an earlier
  ENGAGE must not be orphaned from both commands (drain defensively excludes it; this command's
  own default CLAIM excludes it too, so a lingering `human-focus-required` with `human` gone
  would strand the bead in neither queue). One call — so there is no crash window leaving a
  label-less `in_progress` orphan that
  neither resume query recovers. If the bead carries `stale-precondition`, drop BOTH labels
  in that same single call — `--remove-label human,attention,human-focus-required,stale-precondition` —
  and only after the
  precondition has been rewritten as an observable outcome (class 5). A lingering
  `stale-precondition` label makes drain treat the NEXT, legitimately-fresh park as an
  already-escalated one. RELEASE only when drain can actually make progress; if the
  only remaining work is a human-only action drain cannot perform, LEAVE instead
  (apply-waiting is exempt — it is released on the pre-apply premise).

  A class-3 **label-to-dependency conversion** is also exempt, and its release has one extra
  requirement: EVERY `bd dep add` edge MUST already be in place before this update runs
  (**D-5**). While the bead is `in_progress` it is invisible to every queue; release it first
  and there is a window in which it is `open`, label-less AND unblocked, long enough for a
  drain session to claim work that is genuinely blocked. `bd dep add` and `bd update` are
  separate commands, so the ORDER is the only guard. Such a bead is deliberately released
  into the drain POOL while still absent from `bd ready`, and it MUST NOT be DEFERred instead
  — a defer is a timer, an edge is the state.

  If the bead carries `worktree-review` and the isolation has been ADJUDICATED (a verdict is
  recorded and NO substrate work remains — otherwise class 1 forbids RELEASE, W-8), drop that
  label and restore the promoted priority IN THAT SAME SINGLE CALL (W-5). A 1a teardown does NOT
  come here: it ends in CLOSE-AS-PROVABLY-LOSSLESS, because the bead's remaining work WAS the
  teardown and there is nothing left for drain to progress. A lingering
  `worktree-review` label re-triggers class 1 for the operator on every later run and lets a
  later sweep re-park the bead:

  ```bash
  bd update <id> --remove-label human,attention,human-focus-required,worktree-review --priority <prior> --status open --assignee "" \
    --append-notes "[worktree-review-resolved $(date +%F)] <verdict>. Restored P0->P<prior>." --actor "ID"
  ```

  Strip `human-focus-required` here too, if present — the same orphan risk applies as on the
  default RELEASE above.

  `<prior>` is the value from the `Promoted P<prior>->P0` read-back above; with no record,
  OMIT `--priority` and append `NO promotion record; priority left at P<n> — unverified.`
  instead (W-7).

- **CLOSE** — the bead is already satisfied/obsolete (confirm WITH the operator first, unless it
  is one of the CLOSE-AS-MOOT / CLOSE-WITH-ABSORPTION-TRACE / CLOSE-AS-PROVABLY-LOSSLESS variants
  below), or a substrate-mutating bead was resolved in-session. Nothing left for drain:

  ```bash
  bd close <id> --reason "<why obsolete / what was resolved>" --actor "ID"
  ```

  If the bead carries `worktree-review`, that label and the promoted priority MUST be cleared
  BEFORE the close, as a separate `bd update` — `bd close` accepts neither `--remove-label` nor
  `--priority`, so a close cannot do it atomically (W-6). This write MUST NOT drop `human`:

  ```bash
  bd update <id> --remove-label worktree-review --priority <prior> \
    --append-notes "[worktree-review-resolved $(date +%F)] <verdict>. Restored P0->P<prior>." --actor "ID"
  bd close <id> --reason "<verdict + isolation disposition>" --actor "ID"
  ```

  Cleanup-then-close, in that order: interrupted after the first write the bead is clean,
  correctly prioritised, still open and still `human`, so it returns to THIS queue and the next
  pass just closes it. The reverse order's interrupt leaves a CLOSED bead still carrying the
  label at a promoted P0 — which no queue revisits, so the residue is permanent. That is the
  observed defect (`pg2-8u0ul`, `pg2-fijqu`, `pg2-kl0o4`, `pg2-6laiy` are all closed carriers).

  If a worktree/set was left behind, do NOT orphan it and do NOT feed drain a substrate
  task — file a follow-up instead. It carries `worktree-review` ALONGSIDE `human` so the next
  unblock run recognizes it as class 1 mechanically (W-1), with the entry marker recorded at
  birth (W-2; `bd create` defaults to P2 and promotes nothing, so the no-promotion form
  applies). The follow-up is planned operator work (LV-2): `human` ONLY, never `attention`.
  Note `--labels`, not `--add-label`, on `bd create`:

  ```bash
  bd create "worktree-review: reconcile leftover isolation for <id>" \
    --labels human,worktree-review --deps "discovered-from:<id>" \
    --notes "[worktree-review $(date +%F)] Leftover isolation from <id> at <worktree-path> (branch <work-branch>). A person must rule on keep vs discard. No promotion (priority left at P2)." \
    --actor "ID"
  ```

  The follow-up is not deferred, so it is in `bd ready --label human` at once and the operator
  sees it. So that THIS run does not claim it, read the new bead with `bd show` (the baseline
  read in "Tracking left beads", never the create command's own row), add its id to the
  in-memory `left` set and write its tracking file. It is a class-1b bead whose next triage
  would ENGAGE, and no question was put about it, so its file carries `"engage_skipped":true`
  (the hidden-bead guard in "--no-engage"): a returning operator running plain
  `/unblock-human-beads` sees it at once.
  - **CLOSE-AS-MOOT** — the variant the freshness check produces. The close guard's operator
    confirmation is satisfied by the RECORDED PROBE OUTPUT: a decisive output is the proof
    this close needs, and re-asking the operator is precisely the non-question the check
    exists to remove. It is NOT satisfied by your judgement that the bead "looks done", by an
    approving review verdict on its content, or by an ambiguous probe. Two requirements:
    1. **EXTRACT before you close** (F-7) — read the stale work (description/design, comments,
       any WIP commit on the parked branch) for a claim that CURRENT source VIOLATES: a defect
       it predicted, or a decision it called load-bearing that the shipped version skipped.
       File that FIRST, so the link survives the close:

       ```bash
       bd create "<the prediction, restated as the defect it predicts>" \
         -d "Extracted from <id> while closing it as moot. The stale work claimed <X>; CURRENT source violates it: <probe>=<decisive output> / <path:line>." \
         --deps "discovered-from:<id>" --actor "ID" --json
       ```

    2. **RECORD the probe verbatim, then close** — paraphrase is not evidence. For an
       ALERT-DERIVED bead (`beads-lifecycle` `references/alert-close-verdict.md`, AV-1) record the
       verdict first, in its OWN update (AV-3):
       `bd update <id> --set-metadata alert_close_verdict=<verdict> --set-metadata <required field> --actor "ID"`.
       An alert's current state is never the probe (AV-2). AV-5: never remove the last
       `escalated`/human label from an open probe bead without closing it. Waiting out the quiet
       window is a defer to an absolute UTC time (`pg_router_escalation_resolved_at` plus 7 days,
       at most 30) or a blocking edge on an existing bead, never comment-only (operator,
       2026-12-16); close it as `quiet-window` once the probe's resolved marker is 7 days old.

       ```bash
       bd comment <id> "FRESHNESS: <ISO date> — <probe>=<decisive output verbatim> ⇒ premise MOOT. Superseded by <what>. Extracted: <extracted-id> (or: nothing extractable)." --actor "ID"
       bd close <id> --reason "moot on re-verification: <probe>=<decisive output>; superseded by <what>; extracted <extracted-id>" --actor "ID"
       ```

    A leftover worktree still gets the `worktree-review` follow-up above. A class-1
    substrate-mutating bead is exempt from this variant — it is dispositioned by class 1, which
    reads the ISOLATION rather than the bead's premise: 1a's teardown-and-close on the full
    three-leg proof, otherwise 1b's ENGAGE, where you hand the operator the probe output rather
    than a question.

  - **CLOSE-WITH-ABSORPTION-TRACE** — the variant class 2 produces, for a spent handoff bead.
    The close guard's operator confirmation is satisfied by the RECORDED TRACE — each item named
    against the bead id or indexing label that now holds it, plus the re-probed output of every
    state claim the pointer made — exactly as CLOSE-AS-MOOT is satisfied by its recorded probe.
    Anything that traces nowhere MUST be filed as its own bead FIRST. It is a CLOSE, never a
    RELEASE, never a DEFER, and never a priority demotion, and no isolation exists to clean up.
    See "Class 2".

  - **CLOSE-AS-PROVABLY-LOSSLESS** — the variant class 1a produces, for a substrate teardown whose
    losslessness YOU proved in THIS session. The close guard's operator confirmation is satisfied by
    the RECORDED PROOF plus the operator's standing ruling — _"if the bead is complete and provably
    been landed, then you do not need to ask me. just clean up."_ — exactly as CLOSE-AS-MOOT is
    satisfied by its recorded probe. It is NOT satisfied by your judgement that the branch "looks
    landed", by a proof someone recorded on the bead earlier, or by any leg you did not run
    yourself. Retire the label and the promoted priority FIRST (W-6: `bd close` accepts neither
    `--remove-label` nor `--priority`), and that write MUST NOT drop `human`; then record the proof;
    then close. The proof goes in the COMMENT verbatim, leg by leg — the `notes` verdict is a
    summary, not the evidence:

    ```bash
    bd update <id> --remove-label worktree-review --priority <prior> \
      --append-notes "[worktree-review-resolved $(date +%F)] tear-down: PROVABLY LOSSLESS, no operator prompt. Removed <worktree-path> and branch <work-branch> in <repo>. Nothing remains. Restored P0->P<prior>." --actor "ID"
    bd comment <id> "LOSSLESS: clean?=<git status --porcelain output, or: empty>; patch-identical?=<git cherry -v output verbatim, or: empty>; landed?=<sha>:<0|1> per commit; range-diff=<row verbatim> ⇒ the teardown could lose nothing. Legs run in <repo>[, <repo>…] this session, not inherited. TORN DOWN: <worktree-path>, branch <work-branch>. Remaining substrate work: none. Authority: operator's standing ruling on pg2-kl0o4 — provably landed ⇒ do not ask, just clean up. FRESHNESS: <ISO date> — <probe>=<decisive output> ⇒ premise <LIVE|MOOT>" --actor "ID"
    bd close <id> --reason "isolation torn down: provably lossless (clean tree + every commit landed or patch-identical); proof recorded on the bead; no operator prompt per the standing ruling" --actor "ID"
    ```

    With NO promotion record, OMIT `--priority` and append
    `NO promotion record; priority left at P<n> — unverified. No operator exchange on this path.`
    instead (W-7) — and do NOT open an exchange just to ask: see the W-7 bullet under "The
    `worktree-review` label has an EXIT". If ANY substrate work remains, this variant does not
    apply — that is class 1b.

- **LEAVE** (do nothing for now) — the human blocker cannot be lifted in this invocation and
  nothing else is due: the operator cannot answer now, said to skip the beads that need them,
  or `--no-engage` is set; or the class itself prescribes it (a class-2 `human` handoff that is not spent, a
  class-3 mixed blocker whose question waits on the blocker, a class-4 planning session still
  required, a Container guard CONTAINER-RELEASE). ONE call that releases the claim and keeps
  every label and the priority as found:

  ```bash
  bd update <id> --status open --assignee "" --actor "ID"
  ```

  A LEAVE MUST NOT carry `--remove-label`, `--defer` or `--priority`. It MAY add exactly two
  labels, and only where this command already adds them: `planning-session-required` (the
  class-4 entry marker) and `human-focus-required` (the recognition test in "Labeling a bead
  `human-focus-required`"), in that same call, with the entry-marker or explanatory comment
  written BEFORE the call. Every other label stays as found. The bead stays in
  `bd ready --label human`, so the operator keeps sight of it. After the call, add the id to the
  in-memory `left` set and write its tracking file ("Tracking left beads" below); a failed
  release is retried once, then it is the "Persistent bd failure" stop.

  GENERAL RULE (so no ENGAGE branch is missed): at ANY ENGAGE point where the operator cannot
  answer now, or under `--no-engage`, the action is LEAVE. The DEFER recognition rule below runs
  first and may DEFER (window per D-10); that DEFER is not caused by unavailability. For a `worktree-review`
  bead, LEAVE is the terminal action `beads-lifecycle` W-8 names for operator unavailability
  (label and promoted priority kept, never drain-eligible). A
  LEAVE does not count toward a "just one" / N-bead limit.

- **DEFER** (very limitedly used) — operator ruling (Phillip, 2026-10-27): _"DEFER is for the
  situation that nothing can be done right now, regardless of my availability."_ A DEFER hides the
  bead from `bd ready`, so it has exactly TWO routes:
  1. **A live external event** (the DEFER recognition rule below). The window follows
     `beads-lifecycle` D-10: about the MEASURED wait when known, otherwise the bead's OWN recheck
     date, capped at 30 days, never a daily defer for an unknown wait, also on a re-defer, and
     always passed as an ABSOLUTE UTC time (for example 2026-12-08T09:30:00Z; `bd` reads `+40m` as
     40 MONTHS). Operator rulings: Phillip, 2026-11-10: _"we should not round up to a day if the
     wait time is much lower. ie, a waiting of 25 minutes could be resolved today, a deferral of 1
     day causes thing to be pushed off way too long."_; Phillip, 2026-12-07, in the unstick sweep:
     he does not want daily deferments; the rule is the measured wait when known, otherwise the
     bead's own recheck date, capped at 30 days. The comment records the event watched and the
     probe a later pass would use. It MAY name a later date the agent suggests (_"it is
     acceptable for agents to suggest a longer deferral"_, Phillip, 2026-10-27) but MUST NOT
     apply a window past the 30-day cap.
  2. **An explicit operator instruction during an ENGAGE** (the operator says to defer it for a
     stated time): apply the operator's stated window in place of the D-10 window, and quote their words
     verbatim in the comment.

  Operator unavailability MUST NOT select DEFER (not a stated absence, not "skip any which require me", not `--no-engage`): that is a LEAVE.
  A needed design session (class 4) or a needed decision MUST NOT select DEFER either.

  ```bash
  bd comment <id> "deferred by /unblock-human-beads: <the external event and its probe output verbatim, or the operator's words verbatim>. Re-check with: <probe>. <optional: a longer window the agent suggests, NOT applied>" --actor "ID"
  bd update <id> --defer <absolute-utc-time> --status open --assignee "" --actor "ID"   # route 1; route 2 uses the operator's stated window instead
  ```

  A DEFER MUST NOT remove any label or change priority. It MUST KEEP `human`, `worktree-review`
  and the promoted priority (W-8) — the isolation question is still unanswered, so the bead must
  come back substrate-class — and it MUST likewise KEEP `planning-session-required` and every
  other label. Add `<id>` to the in-memory `acted` set. Deferred beads are excluded from
  `bd ready`, so the loop continues; the bead resurfaces in the `human` queue when the window
  passes, and a re-triage then is expected: the `left` and `acted` sets, not the window, bound
  the run.

  **DEFER recognition rule (route 1).** In classes 8/9 and 1b, when the bead's ONLY remaining
  blocker is a live external event outside anyone's control and not expected soon — an F-3
  `ticket-open?` still open for an external ticket, an external PR still unresolved (a
  `ticket-open?`-style probe on the PR), or a `landed?`/release probe still negative for an
  upstream release the bead names — the terminal action is DEFER (window per D-10), with the probe and its
  decisive output recorded in the comment. The rule runs BEFORE any ENGAGE, puts no question to
  the operator, and applies under `--no-engage` too (operator ruling, Phillip, 2026-10-27: such a
  bead keeps `human` and is deferred).

## Tracking left beads (`<scratchpad>/left/`)

The in-memory `left` and `acted` sets bound ONE invocation. A `--monitor-if-empty` wake is a
fresh invocation, so a per-session tracking directory carries each LEAVE across wakes (operator
ruling, Phillip, 2026-10-27: _"i think it would be acceptable to track items in the session temp
directory."_).

- **Location.** One file per bead, `<scratchpad>/left/<id>.json`, in the session's own private
  scratchpad (the directory passed to `pb actor --scratchpad`). Never wipe it at startup or on a
  wake.
- **Writing.** Write each file with the Write tool, never a shell redirect or heredoc (a heredoc
  is the form that trips the command parser's compound-command handling). The extended-tool-approver
  treats a Write-tool write and the equivalent shell `>` alike, so the scratchpad MUST be under a
  write-allowed root either way. The Write tool creates `left/` on the first write; if it refuses
  a missing parent directory, report that once and skip tracking (do NOT fall back to a shell
  `mkdir`). When replacing an existing file, Read it first, then Write. Each file is replaced in
  full, so there are no append races and no partial lines.
- **Contents.**
  `{"id":"pg2-x","updated_at":"<ts>","comment_count":N,"left_at":"<ISO ts>","class":"8","reason":"<one line>","engage_skipped":true}`
  — the last key only per the hidden-bead guard in "--no-engage".
- **Baseline.** `updated_at` and `comment_count` come from a read made AFTER the release call,
  never from the write call's own JSON row (its freshness is unverified). The read is J-1
  shape-agnostic (bare array or envelope):

  ```bash
  bd show <id> --json | jq -c '(if type=="object" and has("data") then .data else . end)[0] | {updated_at, comment_count}'
  ```

  A failed or empty read writes no file (the next wake re-triages). A change landing between the
  release and the read is recorded as baseline and missed once; accepted.

- **Skip check** — the `(updated_at, comment_count)` key. In the client-side filter of BOTH copies
  of the claim sequence ("Sourcing invariant" step 2 and Main loop step 1), after the
  `is_template` filter and before claiming, skip a candidate whose id is in `left` or `acted`.
  Also skip it when `left/<id>.json` exists and ALL hold: its `updated_at` equals the row's, its
  `comment_count` equals the row's (a count missing from the file counts as 0), its `left_at` is
  under 24 h old, and — for a file tagged engage_skipped — the current invocation carries
  `--no-engage` or an unavailability instruction. A `bd ready --json` row lacking `updated_at` or
  `comment_count` is never skipped on its file. Once per claim pass, Glob
  `<scratchpad>/left/*.json` and Read only the files whose id is a candidate (a Read of a missing
  file is an error, not "absent"). The 24 h bound is also how a change that does not touch the
  bead row (an ADR landing for class 4, a dependency closing for class 3) gets re-checked.
- **Fail-safe.** If a tracking write or read is denied or fails, skip tracking for that bead (the
  in-memory `left` set still protects this invocation) and note it once in the report. A failed
  tracking write is NOT retried and is not an error.
- **Reporting.** Name each LEAVE in the report (id, class, one-line reason) when its tracking file
  is first written. When the run STOPs (not on every quiet wake), the final report lists every
  bead still left, read from the `left/` files whose `left_at` is under 24 h old.

## Isolation: reuse vs create

- **Reuse (existing parked isolation for the bead) — always, directly.** If drain parked a
  worktree/set for the bead, do the minimal work there; commit on the parked branch. You
  MUST NOT persistent-`cd` into the worktree or set root (the harness rewrites the
  environment block to pin the session there, `pg2-u4r7t`): use `git -C <abs-worktree>`,
  absolute paths, or a `( cd <abs-worktree> && ... )` subshell, and your cwd stays where it
  started. Do NOT invoke `fork-workforest`, and do NOT clean it up (drain will reuse
  it on re-claim).
- **Create (no isolation exists) — single-repo only.** If committed code is genuinely
  required and no parked isolation exists, create it exactly as drain's ISOLATE does, by running
  `pb drain isolate --bead <id> --repo <abs-canonical-clone-path> --actor "ID"` (`<work-branch>` =
  `drain/<id>` here; branch off local main) and use the `worktree=` path it prints. When
  `pg-gwm config check` passes for the repo, that is a pg-gwm lease (`isolation=pg-gwm`, TTL 4h):
  keep it for the whole session, MUST NOT clean it up (drain reuses it on re-claim), and MUST NOT
  remove it by hand; a lease that lapses after the release is reaped by pg-gwm, which preserves
  unsaved work. Otherwise (`isolation=legacy`, a repo without pg-gwm config) this is the legacy
  `.worktrees/<id>` worktree that drain's ISOLATE reuses.
- **Never create a fresh multi-repo set mid-session.** `fork-workforest` MUST run from the
  canonical workspace root and MUST NOT be nested inside a set. If a NEW multi-repo
  isolation would be needed, record the decision on the bead per the RELEASE terminal action's
  description-rewrite requirement above (not just a comment) and RELEASE (or LEAVE), letting
  `/drain-beads` fork it.

## Optional scope arguments

Two dedicated MODE flags — `--include-focus-required` and `--focus-required-only` (see
"Sourcing invariant" above) — are parsed out of `$ARGUMENTS` BEFORE anything else. They are a
new kind of top-level argument, not a per-bead narrowing filter: they widen/narrow which
`human` beads are VISIBLE, by design, and are the sanctioned, deliberate exception to
"Arguments may only NARROW" below. They MUST NOT both be given in the same invocation — if
both are present, ask the operator which was meant rather than silently resolving one way.
The two BEHAVIOUR flags `--monitor-if-empty` and `--no-engage` are NOT mode flags: they combine
freely with either mode flag, or with neither.

### --no-engage

A BEHAVIOUR flag meaning the operator is not in the session. It is parsed out of `$ARGUMENTS`
together with `--monitor-if-empty` and stripped BEFORE the remainder is applied as `bd ready`
filters, so it is never passed to `bd`. It widens or narrows nothing.

- Every ENGAGE point (classes 1b, 5, 8 and 9) becomes LEAVE for that bead. The DEFER recognition
  rule ("Terminal actions" → DEFER) runs first and may DEFER (window per D-10); that DEFER is not caused by
  unavailability. No question is put to the operator, and `human-focus-required` is not applied
  (only an ENGAGE applies it).
- A plain CLOSE that needs operator confirmation (the Close guard; class 5's "outcome holds →
  CLOSE (operator-confirmed)") also becomes LEAVE. The evidence-based CLOSE variants
  (CLOSE-AS-MOOT, CLOSE-WITH-ABSORPTION-TRACE, CLOSE-AS-PROVABLY-LOSSLESS) are unaffected.
- The operator's unavailability, whether stated by this flag or in the arguments or the
  conversation ("skip any which require me"), selects LEAVE and never DEFER. Such free text is
  NOT parsed as a `bd ready` filter.

**Hidden-bead guard.** A LEAVE taken at an ENGAGE point WITHOUT putting the question to the
operator (because of `--no-engage`, or an unavailability instruction in the arguments or the
conversation) is tagged `"engage_skipped":true` in its tracking file ("Tracking left beads"), and
so is any bead this invocation creates and leaves whose next triage would ENGAGE (the
worktree-review follow-up, about which no question was put). A LEAVE after the operator was asked
and personally declined ("not now") is UNTAGGED and honoured for 24 h, so a present operator in a
`--monitor-if-empty` session is not re-asked on every wake. A tagged file is honoured by the skip
check ONLY when the current invocation carries `--no-engage` or an unavailability instruction in
its arguments; a plain `/unblock-human-beads` run by a returned operator ignores tagged files and
re-triages those beads, ENGAGING as usual. Untagged files (class 2 handoff, class 3 mixed,
class 4, a container release, a declined ENGAGE) are always honoured. A bead named by an explicit
id bypasses ONLY the tracking-file check, never the in-memory `left` set.

### Narrowing

The REMAINDER of `$ARGUMENTS`, after the mode and behaviour flags are parsed out, MAY further **restrict**
the work this command claims — e.g. an extra label, a priority, a parent/epic, a type, a
specific bead id, or a one-bead / N-bead limit ("just one"). Apply it as extra `bd ready`
filters on the list step of the CLAIM sequence (see "Sourcing invariant" →
"Template/formula exclusion"). Honor a specific bead id via the safe path: first confirm the id
appears in `bd ready --label human --exclude-label refactor-campaign,human-focus-required --exclude-type handoff
[scope] --json -n 0` (under the DEFAULT mode; adjust `--label`/`--exclude-label` to match whichever
mode flag is active, exactly as the CLAIM query does) — ready, in-scope, `human`, not deferred —
AND that its `is_template` field is NOT `true` (a template MUST NOT be targeted even by an
explicit id, for the same permanently-stranded-claim reason as the ordinary claim path) — then
claim it with `bd update <id> --claim --actor "ID"` (the single-id claim — `bd ready
--claim` cannot target a chosen id, it claims the first filter match).

zr-refactor campaign beads carry their own protocol; excluded here by design (zr-refactor
spec §3). A `no-drain` bead is not excluded here: the drain queues skip it, but a
`no-drain` bead that carries `human` stays selectable by this command.

Arguments may only NARROW the query. They MUST NOT broaden scope and MUST NOT remove the
safety filters — `--label human` (nor its campaign exclusion above) and the default
deferred-exclusion always remain — **except** the two mode flags above, which are a
deliberate, sanctioned widening/narrowing of which HUMAN beads are visible, not a general
safety-filter override. With no arguments (and no mode flag), drain the whole ready `human`
queue minus `human-focus-required` beads (the default exclusion).

## Rules (RFC 2119)

- **Sourcing.** Work MUST be claimed only via the preview-then-claim sequence — list with
  `bd ready --label human --exclude-label refactor-campaign,human-focus-required --exclude-type handoff --json -n 0` (DEFAULT
  mode; plus narrowing `$ARGUMENTS`), skip any `is_template=true` entry and any entry the
  left-bead skip check matches client-side, then
  `bd update <id> --claim --actor "ID"` on the first surviving candidate — and MUST NOT use the
  bare atomic `bd ready --claim` (it cannot exclude templates, and a claimed template's write
  paths are all refused, permanently stranding the claim); MUST NOT use `bd list --label human`
  as a work source; MUST NOT pass `--include-deferred`. zr-refactor campaign beads carry their
  own protocol; excluded here by design (zr-refactor spec §3). A specific-id claim MUST first
  confirm the id is in the `bd ready --label human` set (also carrying the campaign and, by
  default, `human-focus-required` exclusions above) AND that its `is_template` is not `true`.
- **Focus-required sourcing (default exclusion, and the two mode flags).** By DEFAULT (no mode
  flag), every claim/goal-check query MUST exclude `human-focus-required` in addition to
  sourcing `human`. `--include-focus-required` MUST source both `human` and
  `human-focus-required` beads (no exclusion — today's pre-this-flag behavior).
  `--focus-required-only` MUST restrict the claim/goal-check query to ONLY
  `human-focus-required`-labeled ready beads (`bd ready --label human-focus-required` alone
  suffices, since the dual-labeling invariant below guarantees `human` is already present;
  `--label human,human-focus-required` is also correct). The two flags MUST NOT both be
  accepted in the same invocation — invoking both MUST be rejected or asked about, never
  silently resolved one way. They are dedicated MODE flags parsed out of `$ARGUMENTS` BEFORE
  the rest is applied as ordinary narrowing, and are the sanctioned, deliberate exception to
  "Arguments narrow-only" below.
- **Dual-labeling invariant and labeling on ENGAGE.** `human-focus-required` MUST be applied
  ONLY alongside `human`, never instead of it; this command is the ONLY place that ever applies
  it, and `/drain-beads` MUST NOT apply or remove either label. When an ENGAGE point in ANY
  class (not only class 8) matches the recognition test in "Labeling a bead
  `human-focus-required`" above — the operator must be PRESENT AND WATCHING a risky,
  hard-to-reverse action execute, or the ENGAGE question is itself "are you ready to do this
  now?" — the agent MUST apply `human-focus-required` (keeping `human`) as part of that
  terminal action's `bd update`/comment. Every RELEASE call site that strips `human` MUST also
  strip `human-focus-required` in the SAME call, so a bead that earned it during an earlier
  ENGAGE can never be orphaned from both commands after a later RELEASE.
- **Container guard.** Immediately after claim and BEFORE UNDERSTAND, a claimed bead MUST be
  checked for the container-note marker in `notes`, then — only if that check did not match —
  for children via `bd list --parent <id> --status all -n 0 --json`. A NON-EMPTY result is
  necessary but not sufficient for a hit: it MUST also be confirmed against **D-9** that
  nothing on the bead's own text asks a question distinct from its children's; an ambiguous
  case MUST fall through to ordinary TRIAGE rather than being treated as a hit. A confirmed
  hit MUST be dispositioned by a CONTAINER-RELEASE — `--status open --assignee ""` with
  `human` and every other label left UNTOUCHED — never the ordinary RELEASE (which strips
  `human`), never a DEFER, and never a CLOSE (a container-parent's only two honest states are
  OPEN or CLOSED per **D-9**, and CLOSE requires the container itself, not its children, to be
  resolved). A CONTAINER-RELEASE has the LEAVE shape: it MUST add the id to the in-memory
  `left` set (never to `acted`) and write its tracking file (untagged), so the container is not
  re-selected for the rest of the invocation nor, while unchanged, for 24 h across wakes; no hit
  budget and no priority demotion are used. When the bead already carries an earlier
  `(/unblock-human-beads, Container guard)` FRESHNESS comment (a second release after the 24 h
  bound), the agent MUST write the container-note marker into `notes` BEFORE this pass's
  FRESHNESS comment and the release, so neither this command nor `/drain-beads` needs the
  children-existence probe on it again.
- **Minimality + stop predicate.** MUST stop and RELEASE the instant the bead no longer
  needs a human to proceed as ordinary drain work; MUST NOT drive the bead to completion
  (except the substrate carve-out), land, merge, or push. A commit made while unblocking
  MUST be only the blocker-lift artifact, never implementation progress.
- **RELEASE only when drain can progress.** A bead MUST be RELEASEd only when drain can
  make progress on what remains; a human-only-action-only bead is LEFT (apply-waiting and a
  class-3 label-to-dependency conversion are exempt).
- **Handoff bead (class 2) MUST NOT prompt.** Every query that sources work MUST carry
  `--exclude-type handoff`. A claimed `human` bead that is nonetheless unmistakably a handoff bead
  MUST be dispositioned as the `beads-lifecycle:handoff-bead` skill defines it (the sole
  contract), which for a handoff labelled `human` is CLOSE when it is SPENT and otherwise LEAVE
  (release unchanged) — not implemented,
  not DEFERred, not retyped, and not handed to the operator. The operator MUST NOT be engaged to
  authorize it (**D-8**). This class ranks above class 3 and below class 1.
- **Label-to-dependency conversion (class 3) MUST NOT prompt.** A claimed `human` bead whose
  every live blocker is ANOTHER BEAD is MISLABELED, not blocked on a person: the agent MUST
  convert the label into dependencies and MUST NOT ENGAGE the operator to do it — there is no
  question, so a prompt spends the one serial resource to discover there never was one. The
  edges MUST use the default `blocks` type with the BLOCKED id first
  (`bd dep add <id> --blocked-by <blocker>`, confirmed with `bd dep list <id>`); a
  `discovered-from` edge MUST NOT be used, and `--no-cycle-check` MUST NOT be passed. EVERY
  edge MUST be added BEFORE the atomic release, because the bead is hidden from every queue
  only while it is `in_progress`. The release MUST use `--status open`, never `blocked`, since
  readiness is derived from the graph. A blocker probing `closed` MUST NOT be given an edge
  (that is class 7), and an untracked blocker MUST NOT get an invented placeholder bead (that
  is class 8). A DEFER MUST NOT be used in place of the dependency edge: a defer window is a
  timer that expires whether or not the blocker cleared, while an edge is the state itself. A
  MIXED blocker (bead AND person) MUST get the edges AND keep `human` on whichever bead HOLDS
  the question, and its terminal action MUST be LEAVE — which keeps the label while clearing
  the claim — with the EDGE as the gate. This class ranks above classes 4 and 5
  and below classes 1 and 2; its release MUST also drop a `planning-session-required` or
  `stale-precondition` marker, which this class outranks and therefore leaves unchecked. Full
  contract: invoke the `beads-lifecycle` skill. Follow the `beads-lifecycle` skill's trigger table and Read each file it names for your situation (if the skill has that table); here: the class-3 release. Apply its `Blocker Modeling`
  rules (**D-1..D-10**).
- **Planning-session marker (class 4) MUST NOT prompt.** A `human` bead whose blocker is a
  design/planning SESSION rather than a single answerable question MUST be labeled
  `planning-session-required`, and `human` MUST be KEPT alongside it — the marker is a REFINEMENT of
  `human` and MUST NOT replace it. Applying it MUST record an ENTRY MARKER comment naming the design
  question and a SEARCH TERM, and MUST NOT put that question to the operator as a decision. On any
  LATER run, a bead already carrying the marker MUST first be RE-CHECKED for evidence that the
  session happened, BEFORE any part of the decision is re-presented. If the session is STILL
  REQUIRED, the terminal action MUST be a LEAVE, never a DEFER (a design session MUST NOT hide
  the bead from the operator): the operator MUST NOT be prompted, the question
  MUST NOT be re-litigated, and the marker MUST NOT be removed. If the session is CONFIRMED to have
  happened, the marker MUST be removed and the bead MUST then be processed normally by re-entering
  the rubric — usually writing the decided design into the bead and RELEASing it — and that write
  MUST NOT drop `human`. Confirmation MUST be EVIDENCE-BASED (a recorded decision on the bead, a
  landed design doc / ADR / behavior-doc section, or another bead's body stating the OUTCOME) and
  MUST cite the decisive output verbatim; absence of evidence MUST be read as "the session has NOT
  happened", and elapsed time MUST NOT be treated as evidence. This class ranks above classes 5-9
  and below classes 1-3.
- **Substrate guard.** A substrate-mutating bead MUST NOT be RELEASEd to drain. That prohibition
  is UNCONDITIONAL — it binds class 1a and class 1b alike, it holds even when the freshness check
  proves the bead's premise moot, and a recorded losslessness proof MUST NOT be treated as licence
  to release one: drain is UNATTENDED, so the proof MUST be re-established by whoever acts and MUST
  NOT be inherited from this session's finding (**F-1**). Such a bead MUST NOT be auto-actioned
  EXCEPT under the class-1a carve-out, whose THREE LEGS MUST ALL be run by the agent in THIS
  session — in EVERY member repo of a set — and recorded verbatim on the bead: (c) a CLEAN
  `git status --porcelain`, plus, for every commit on the branch, either (a) an ancestor of the
  primary branch (`git merge-base --is-ancestor`) or (b) patch-identical to a commit already on it
  (`git patch-id --stable`, read via `git cherry -v`), corroborated by `git range-diff`. If ANY leg
  fails, is unrunnable, or was not run, the bead is class 1b and the operator MUST be ENGAGEd
  (serial, in-session) → CLOSE, or LEAVE when the operator cannot act now (a DEFER only on one
  of DEFER's two routes). A DIRTY worktree — untracked files included — MUST
  ALWAYS be class 1b: uncommitted content is unreviewed by definition and exists in one place only,
  so losslessness is UNPROVABLE there, not merely unproven. A workforest force flag
  (`--force-unlanded-branch-removal`, `--force-dirty-worktree-removal`,
  `pn workspace workforest remove --force`) MUST NOT be used under 1a — those are
  operator-authorized and span repos, so a SET member resting on the patch-identical leg alone makes
  the bead 1b. `git branch -D` MAY be used under 1a for a SINGLE repo, and ONLY where the recorded
  proof is the patch-identical leg (a rebased/superseded branch is not merged, so `-d` refuses it by
  design); the recorded proof, being stricter than `-d`'s ancestry check, is what licenses it. A moot PREMISE MUST NOT be substituted for the losslessness proof — the
  freshness probes read what the bead RECORDED, the 1a legs read the isolation itself. `/drain-beads`
  MUST NOT be given this carve-out: the asymmetry is DELIBERATE, because that command runs
  UNATTENDED. The guard keys on the `worktree-review` label OR on the work itself, so the label is a
  SUFFICIENT trigger and never a necessary one — clearing it per the rule below MUST NOT be
  treated as licence to RELEASE a bead with substrate work still to do.
- **Worktree-review exit.** A `worktree-review` bead MUST NOT be RELEASEd or CLOSEd with the
  label still attached. The exit condition is a RECORDED VERDICT on the isolation (keep /
  fix-forward / discard / tear-down, plus what was done and what remains) — the operator
  merely having looked at it is NOT a verdict, and without one the label MUST stay. On the
  class-1a path the recorded three-leg proof plus what was removed IS that verdict
  (`tear-down`), so no operator exchange is required to produce one. Once
  recorded, the label removal and the restore of the priority recorded as
  `Promoted P<prior>->P0` in `notes` MUST happen in the SAME update that releases the bead;
  on the CLOSE path — where `bd close` accepts neither `--remove-label` nor `--priority` —
  they MUST be a preceding `bd update` that does NOT drop `human`. With no promotion record
  the priority MUST be left unchanged and the gap MUST be recorded explicitly; the operator
  MUST be asked in the same class-1b exchange, but on the class-1a path an exchange MUST NOT be
  opened solely to ask — the bead is being CLOSEd, so its priority routes nothing, and the recorded
  gap is the whole obligation. Guessing and silent no-ops remain forbidden on both paths.
  A LEAVE or a DEFER MUST keep the label and the promoted priority. W-8 names LEAVE for
  operator unavailability and limits DEFER to a live external event. Full contract: invoke the
  `beads-lifecycle` skill. Follow the `beads-lifecycle` skill's trigger table and Read each file it names for your situation (if the skill has that table); here: the worktree-review exit. Apply its rules (W-1..W-8).
- **Freshness guard.** Before TRIAGE, the bead's premise MUST be re-verified against CURRENT
  reality with the matching named probes from the `beads-lifecycle` skill's premise-freshness probes
  (F-3, `references/premise-freshness-probes.md`) —
  one per external referent the bead or its `stuck:` comment names (commits, external tickets,
  files/modules/symbols, sibling beads, recorded "next free" ids) — and each decisive output
  MUST be recorded verbatim as a `FRESHNESS:` line in whatever comment the terminal action
  writes. Before treating a description that reads as an open question as still live, the agent
  MUST ALSO run `own-decision-recorded?` (F-10) against the bead's own `acceptance_criteria`
  field and its comments — a decision recorded there makes the description's framing STALE
  regardless of the description's own raw wording. A bead whose premise is provably moot MUST be
  CLOSEd-AS-MOOT: it MUST NOT be
  RELEASEd (drain would re-park it) and MUST NOT be LEFT or DEFERred (it returns unchanged) — EXCEPT a
  class-1 substrate bead, which is dispositioned by class 1 on the ISOLATION's evidence (1a's
  three-leg proof, else 1b's ENGAGE), and a class-2 handoff pointer, which is
  CLOSEd-WITH-ABSORPTION-TRACE. A moot premise MUST NOT be read as a losslessness proof. An
  ambiguous or unresolvable probe MUST be read as STILL LIVE. Prior review of the bead's
  content MUST NOT be treated as evidence of freshness.
- **Description rewrite on a decision-bearing RELEASE.** Whenever this command records an
  OPERATOR DECISION while releasing a `human` bead (an ENGAGE resolved this session — not a
  mechanical class 3/6/7 finding), it MUST rewrite the bead's DESCRIPTION in the SAME exchange
  as the release, via `bd update <id> -d "..."` or `--description-file <path>`, to state the
  decision directly and SUPERSEDE the stale question-framing text — never leave the decision
  recorded ONLY in a comment. See the RELEASE terminal action above for the full requirement and
  its worked case (`tc-uqw6s`).
- **Extract before close-as-moot.** A CLOSE-AS-MOOT MUST first read the stale work and, if it
  makes a claim CURRENT source violates, MUST file that as its own bead
  (`bd create … --deps "discovered-from:<id>"`) and MUST name the new id in the close reason.
  A blind close is forbidden.
- **Stale-precondition guard.** A bead labeled `stale-precondition` MUST NOT be RELEASEd on
  the apply-waiting premise. Its precondition MUST be re-derived from the park comment's
  `DERIVED-FROM` citation against current source; a RELEASE MUST both record the precondition
  rewritten as an observable OUTCOME and remove `stale-precondition` in the same atomic
  update. An unsatisfiable precondition means the bead is satisfied or void → CLOSE.
- **Atomic release ordering.** On RELEASE the `human`-label removal (and, if present,
  `human-focus-required`), `status=open`, and
  `assignee=""` MUST be a SINGLE `bd update`, after the explanatory `bd comment` (and any
  commit) has landed.
- **Reuse.** MUST reuse an existing parked isolation and MUST NOT clean it up. MAY create
  single-repo isolation at drain's convention when none exists and code is required; MUST
  NOT create a fresh multi-repo set mid-session.
- **LEAVE.** A LEAVE MUST be ONE `bd update <id> --status open --assignee "" --actor "ID"`
  carrying no `--remove-label`, `--defer` or `--priority`; it MAY add only
  `planning-session-required` (class-4 entry marker) or `human-focus-required` (the recognition
  test), in that same call, after the comment that explains it. At any ENGAGE point where the
  operator cannot answer now, and at every ENGAGE point under `--no-engage`, the action MUST be
  LEAVE (after the DEFER recognition rule).
- **DEFER is limited to two routes.** A DEFER MUST be either a live external event outside
  anyone's control, with an absolute UTC `--defer` time per `beads-lifecycle` D-10 (about the measured wait,
  otherwise the bead's own recheck date, at most 30 days; also on a re-defer; a longer window MAY
  only be suggested in the comment), or the operator's explicitly stated window from an ENGAGE, quoted
  in the comment. A DEFER MUST NOT remove a label or change priority.
  Operator unavailability MUST NOT select DEFER, nor does a needed design session or decision.
- **`--no-engage` and the hidden-bead guard.** `--no-engage` MUST be stripped from
  `$ARGUMENTS` before the `bd ready` filters are applied. Under it no question is put to the
  operator. A LEAVE taken without putting the question to the operator MUST be tagged in its
  tracking file per "--no-engage", and a tagged file MUST be honoured only by an invocation that
  itself carries `--no-engage` or an unavailability instruction.
- **Tracking.** Each LEAVE MUST write `<scratchpad>/left/<id>.json` with the Write tool, keyed
  on `(updated_at, comment_count)` read AFTER the release, and the skip check MUST honour a file
  only while that key matches the ready row and `left_at` is under 24 h old. A failed tracking
  read or write MUST NOT stop the run: skip tracking for that bead and note it once.
- **Termination: `left` and `acted`.** Both in-memory sets MUST start empty at every
  invocation. Ids in either MUST be skipped before claiming. A list whose every candidate is
  skipped counts as empty (STOP, or arm the wake under `--monitor-if-empty`), EXCEPT that a
  skipped id in `acted`, or a second LEAVE of an id already in `left`, MUST terminate the run
  unconditionally.
- **Distinct actor.** The actor id MUST be distinct from any concurrent `/drain-beads`
  actor (the `-unblock` suffix).
- **Close guard.** MUST NOT close a bead without explicit operator confirmation — except an
  in-session-resolved substrate bead, a CLOSE-AS-MOOT whose decisive probe output is
  recorded verbatim on the bead, a CLOSE-WITH-ABSORPTION-TRACE whose absorption trace is
  recorded on the bead, or a CLOSE-AS-PROVABLY-LOSSLESS whose three-leg losslessness proof is
  recorded verbatim on the bead (in each case the recorded evidence IS the confirmation). The
  last of those is an EXPLICIT exception, not an implied one: a provably-lossless in-session
  substrate resolution MUST be closed WITHOUT a prompt, on the operator's standing ruling that a
  provably-landed teardown needs no approval. A proof recorded by an EARLIER session is NOT such
  evidence — the legs MUST have been run in the closing session. If a worktree is
  left, MUST file a `worktree-review` follow-up (planned operator work, LV-2: `human` only)
  (`bd create … --labels human,worktree-review --deps "discovered-from:<id>"`,
  carrying the W-2 entry marker, not deferred) rather than orphan it, and MUST put the new bead
  in `left` and its tracking file, tagged per the hidden-bead guard. Under `--no-engage`, a
  CLOSE that needs operator confirmation MUST become LEAVE.
- **Arguments narrow-only.** `$ARGUMENTS` MUST only restrict the claim query and MUST NOT
  remove safety filters or broaden scope. Free text such as "skip any which require me" MUST
  NOT be parsed as a filter: it is an unavailability instruction and selects LEAVE.
- Never use `--no-verify`. Transient infra failures (bd/dolt blip, `index.lock`
  contention) are NOT terminal — back off and retry.
- **Persistent bd failure is not a blip.** A `bd` write that refuses with "refusing to
  auto-apply N pending schema migrations", or a `beads_<tracker>` pg-router resource at level
  `DOWN` (`pg-router level list`), is a migration state that retrying cannot clear, and a loop
  that retries it spins forever. STOP the loop (UL-2(d); do not start or restart dolt), report in the UL-4 final summary that
  the operator must run the schema migration, and leave claims released per B-1/B-2.
  Runbook: the operator's own bd schema-migration runbook (ask the operator where it lives).

## Loop overview

```mermaid
flowchart TD
    A["Start: set actor ID = session-unblock, bd prime, parse $ARGUMENTS<br/>(mode flags, --monitor-if-empty and --no-engage first),<br/>empty in-memory left and acted sets"] --> R{"Own an unfinished<br/>in_progress human bead?"}
    R -- "yes" --> U
    R -- "no" --> C["CLAIM (preview-then-claim): bd ready --label human<br/>--exclude-label refactor-campaign,human-focus-required --exclude-type handoff (default mode)<br/>[+narrowing] --json -n 0, skip is_template=true,<br/>skip ids in left or acted and ids whose tracking file matches, then<br/>bd update id --claim --actor ID --json"]
    C -->|"successful, and empty or every candidate left"| DONE(["No ready human bead left to act on, left beads stay in the queue:<br/>STOP, or arm the wake under --monitor-if-empty"])
    C -->|"a skipped candidate is in acted"| HALT(["STOP unconditionally: the loop is stuck"])
    C -->|"transient bd/dolt error"| C
    C -->|"got bead"| CG{"CONTAINER GUARD:<br/>container-note in notes, else<br/>bd list --parent id --status all,<br/>confirmed against D-9?"}
    CG -- "no (not a container, or genuinely ambiguous)" --> U["UNDERSTAND: bd show,<br/>read stuck: comment + parked isolation"]
    CG -- "hit" --> CGR["CONTAINER-RELEASE (LEAVE shape):<br/>read comments for an earlier Container guard FRESHNESS →<br/>bd comment FRESHNESS + D-9 rationale →<br/>bd update --status open --assignee '' (keep ALL labels) →<br/>add id to left and the tracking file"]
    CGR -- "first release" --> C
    CGR -- "released again after the 24 h bound" --> CGM["write the container-note marker BEFORE the FRESHNESS comment:<br/>bd update --append-notes '[container note] Do NOT claim...'<br/>id in left and the tracking file"]
    CGM --> C
    U --> FC{"FRESHNESS CHECK (F-3 probes):<br/>is the bead's PREMISE still live?"}
    FC -- "provably moot (not substrate, not a handoff bead)" --> CLOM["CLOSE-AS-MOOT: read the stale work →<br/>bd create extracted prediction --deps discovered-from →<br/>bd comment FRESHNESS: probe output verbatim →<br/>bd close --reason 'moot on re-verification'"]
    FC -- "live, or any probe unresolvable" --> T{"TRIAGE rubric<br/>first match wins"}
    CLOM --> C
    T -->|"1a substrate-mutating, PROVABLY lossless"| S1A["Run ALL THREE legs yourself, in EVERY member repo:<br/>git status --porcelain EMPTY, and every commit either<br/>landed (merge-base --is-ancestor) or patch-identical<br/>(git cherry -v '-' line), corroborated by range-diff.<br/>Then TEAR DOWN: git worktree remove, then branch -d<br/>(or -D for a patch-identical single repo),<br/>or cleanup-workforest. NEVER a workforest force flag"]
    T -->|"8/9: live external event, not expected soon"| DEF["DEFER (D-10 window, absolute UTC), no operator prompt: bd comment the event and its probe<br/>(a window past 30 days only suggested, never applied) →<br/>bd update --defer utc-time --status open --assignee ''<br/>(keep every label and the priority), add id to acted"]
    T -->|"1b: live external event, not expected soon"| DEF
    T -->|"1b substrate-mutating, any leg fails, unrunnable, or unrun — a DIRTY tree is ALWAYS 1b"| SUB["ENGAGE operator, NEVER release to drain.<br/>Read Promoted P-prior to P0 from notes,<br/>record the isolation VERDICT"]
    T -->|"2 handoff bead"| ABS["NO operator prompt: follow beads-lifecycle:handoff-bead<br/>human handoff: SPENT = close, else LEAVE<br/>(release unchanged, untagged tracking file)<br/>typed handoffs never reach here (--exclude-type handoff)"]
    T -->|"3 label-to-dependency conversion"| CDEP["CONVERT, NO operator prompt:<br/>bd dep add id --blocked-by blocker, ALL edges FIRST →<br/>bd dep list id to confirm direction →<br/>bd comment BLOCKED-BY-BEADS + FRESHNESS"]
    T -->|"4 planning-session-required label"| PSR{"RE-CHECK the recorded evidence, never re-ask:<br/>bd comments id, bd list --desc-contains SEARCH TERM<br/>--status all, git log/grep over docs.<br/>Has the design session HAPPENED?"}
    T -->|"5 stale-precondition label"| STL["Re-derive from DERIVED-FROM<br/>against CURRENT source"]
    T -->|"6 apply-waiting"| REL
    T -->|"7 mislabeled / normal work"| REL
    T -->|"8 genuine decision/input"| ENG["ENGAGE operator<br/>pause loop, ask, wait"]
    T -->|"9 uncertain"| ENG
    ABS --> LEAVE["LEAVE (do nothing for now): bd update --status open --assignee ''<br/>one call, every label and the priority kept, no --remove-label, --defer or --priority,<br/>may add planning-session-required or human-focus-required →<br/>add id to left, write the tracking file left/id.json"]
    LEAVE --> C
    PSR -- "no decisive evidence: STILL REQUIRED (recheck comment only if the output changed)" --> LEAVE
    PSR -- "CONFIRMED held, evidence recorded verbatim" --> PSRC["bd update --remove-label planning-session-required<br/>KEEP human, then re-enter the rubric"]
    PSRC --> T
    CDEP -- "only beads blocked it" --> REL
    CDEP -- "mixed: the question is answerable now" --> ENG
    CDEP -- "mixed: question only answerable after the blocker lands" --> LEAVE
    S1A -->|"all legs held and the teardown succeeded"| CLOL["CLOSE-AS-PROVABLY-LOSSLESS, NO operator prompt:<br/>bd update --remove-label worktree-review --priority prior (keep human) →<br/>bd comment LOSSLESS: every leg's output verbatim,<br/>what was torn down, what remains →<br/>bd close. Still NEVER released to drain"]
    S1A -->|"branch -d or cleanup-workforest REFUSES, so the proof was wrong"| SUB
    CLOL --> C
    SUB -->|"resolved in-session"| CLO
    SUB -->|"can't now, or --no-engage"| LEAVE
    STL -- "outcome holds or is unsatisfiable" --> CLO
    STL -- "outcome genuinely unmet" --> ENG
    STL -->|"under --no-engage: no operator to confirm or ask"| LEAVE
    ENG -->|"now drain-doable"| REL["RELEASE (atomic): commit only the blocker-lift artifact →<br/>bd comment (precondition rewritten as an OUTCOME) →<br/>bd update --remove-label human,attention,human-focus-required (+stale-precondition,<br/>+worktree-review with --priority prior) --status open --assignee '' (one call)"]
    ENG -->|"obsolete, confirmed"| CLO["CLOSE: if worktree-review, FIRST<br/>bd update --remove-label worktree-review --priority prior (keep human) →<br/>bd close (+ worktree-review follow-up, planned operator work: bd create<br/>--labels human,worktree-review, if a worktree is left, then id in left and the tracking file)"]
    ENG -->|"blocker is a design SESSION, not an answerable question: do NOT present it, ENTRY MARKER comment, LEAVE adding planning-session-required"| LEAVE
    ENG -->|"operator can't now, or --no-engage"| LEAVE
    ENG -->|"operator instructs a defer: their window"| DEF
    REL --> C
    CLO --> C
    DEF --> C
```

## Running several at once

Open N Claude Code sessions inside this pn-workspace and run `/unblock-human-beads` in
each; every session self-assigns a distinct `-unblock` actor id and the preview-then-claim
sequence's per-id `bd update --claim` is atomic per bead, so a lost race just means one
session's list step picked a candidate a peer claimed first — a transient failure to retry,
never two sessions holding the same bead. Honest caveat:
parallelism helps throughput on the **auto-resolvable** beads (provably-lossless teardowns /
absorbed pointers / label-to-dependency conversions / planning-session re-checks / apply-waiting /
mislabeled);
**genuine-human** beads serialize on the one operator, so many interactive sessions at once buy
little for those. Safe to run alongside `/drain-beads` — each RELEASE hands a bead to
the drain pool; the two operate on disjoint claim sets (`--label human` — by default also
excluding `human-focus-required` — vs `--exclude-label human,human-focus-required`). Each
session's `left` set and tracking directory are its own, so a peer may claim a bead this
session left; run ONE `--monitor-if-empty` session at a time (see "Known limitations").

## Known limitations (accepted trade-offs)

- **Stranded orphans.** A mid-work crash leaves the bead `in_progress` owned by a dead
  `-unblock` id; only that same id resumes it. A human should periodically re-open stale
  in-progress human beads (`bd update <id> --status open --assignee ""`). The atomic-release
  rule removes the release-window orphan specifically. Two constraints on the release note
  (`pg2-xx1y5`; identical to `/drain-beads`' "Stranded orphans"): (a) it MUST state the SCOPE
  actually checked — "no un-landed work in any workspace repo" — and MUST NOT make a blanket
  safety claim such as "the release is lossless". A worktree/branch sweep cannot see an operator
  ruling held only in the released session's context, and a bead body carrying a superseded
  instruction is exactly the loss it misses (S-1, F-9); widen the claim only by also running
  F-9's `decided-against?` probe over the artifacts the bead names. (b) An IDLE session is not a
  DEAD one — neither a frozen-transcript sample nor an argv scan distinguishes
  DORMANT-AND-RESUMABLE from gone (one such session produced 11 typed operator turns six minutes
  after being declared GONE), so the note MUST say "dormant since <t>, may resume" unless the
  exit is positively proven.
- **apply-waiting trust.** An apply-waiting bead whose change wasn't actually in the
  operator's apply round-trips harmlessly (self-correcting churn) — see above.
- **An unrecorded planning session is invisible.** Class 4's re-check reads artifacts, so a design
  session held entirely in conversation and never written down anywhere reads as "not happened" and
  the bead keeps being left. That is the deliberate cost of rule 5 (absence of evidence is decisive):
  the alternative — assuming a session happened — silently RELEASEs a bead with no design to build
  on. The fix is to record the outcome where the marker's SEARCH TERM will find it, not to relax the
  rule.
- **Chatty beads re-triage.** A bead whose comments change every few hours (an alert bead with
  probe comments) changes `comment_count`, so it is re-triaged after each change: a few extra
  reads per wake.
- **The tracking directory is per session.** A new session re-triages every left bead once.
- **A LEAVE writes no comment of its own.** A comment is written first only where this file
  names one (the class-4 entry marker and a changed recheck, the class-3 comment, the
  `human-focus-required` labelling, the Container guard FRESHNESS comment); otherwise the reason
  for a LEAVE lives only in the pass report and the tracking file.
- **Several `--monitor-if-empty` sessions churn.** Each LEAVE bumps `updated_at`, which
  invalidates every peer session's tracking key, so concurrent monitor sessions re-claim each
  other's left beads. Run one monitor session, or accept the churn (documented, not fixed).
- **Changes outside the bead row wait for the 24 h bound.** An ADR landing for class 4, or a
  dependency closing for class 3, is re-checked only once the tracking file's 24 h bound passes.
- **An external-event DEFER is re-triaged when its window ends.** A short measured wait brings
  the bead back soon, and each re-defer writes a comment (more `comment_count` churn).
- **The write-allowlist fallback.** Where the scratchpad is not under a write-allowed root, or
  the Write tool refuses the missing `left/` directory, tracking is skipped (reported once) and
  only the in-memory `left` set bounds the run, so a wake re-triages beads left earlier.
- **in_progress human beads untouched.** `bd ready` excludes `in_progress`, so a human bead
  already owned/in-flight is never claimed.
