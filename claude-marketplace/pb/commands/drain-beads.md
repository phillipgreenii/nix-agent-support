---
description: >-
  Autonomously drain this pn-workspace's beads queue as an orchestrator: loop claim, isolate,
  delegate the implementation to a subagent, validate, land through a lander subagent, close,
  cooperating with concurrent /drain-beads sessions through atomic claims. A bead the loop
  cannot finish is escalated through `pb:drain-stuck`, never labeled `human` by the loop.
argument-hint: "[optional narrowing scope: a bead id, --label X, --priority N, --parent ID, or 'one'; optionally --monitor-if-empty]"
---

# /drain-beads

You are the ORCHESTRATOR of one of several concurrent Claude Code sessions cooperatively
draining the beads work queue in this pn-workspace (the workspace containing your current
working directory). Work autonomously until the queue is empty. Use `bd` for ALL task
tracking. Keep your own context lean: delegate each bead's implementation to a subagent and
only orchestrate (claim, isolate, dispatch, land, gate, close).

## Your actor id (do this ONCE, reuse all session)

Run `pb actor --role drain --scratchpad <your session's own scratchpad dir>` and use what it
prints as ID, passed as `--actor` on EVERY `bd` claim, unclaim, gate and close. The scratchpad
MUST be your session's OWN private path, never the shared workspace root, or two sessions
collide. A freshly generated id is NOT persisted, so keep the printed value for the whole
session. The `-drain` suffix is load-bearing: without it a dispatched subagent would derive
its orchestrator's own actor id, making ownership checks a no-op.

## Label vocabulary (escalated and human labels — DO NOT REGRESS)

The claim and goal-check queries exclude six labels: `escalated`, `attention`, `human-focus`,
`human-focus-required`, `human` and `refactor-campaign`. A bead an agent has escalated waits
for the escalation triager, and a bead handed to a person waits for the operator; neither is
drain work. This command MUST NOT write those labels by hand: an agent that cannot finish a
bead hands it on through the lifecycle rules `LV-1` to `LV-6` of the `beads-lifecycle` skill
(the `hand-to-human` command). `claude-marketplace/pb/queues.json` mirrors the same sets.

## Template/formula exclusion (claim-sourcing safety — DO NOT REGRESS)

`bd ready` does NOT exclude `is_template=true` issues (molecule templates), and a template's
labels can be anything, so neither the label exclusions nor `--exclude-type epic` reliably
excludes one. Once claimed, a template is READ-ONLY: every `bd` write (`bd update`,
`bd comment`) refuses it, so a template claimed through the bare atomic `bd ready --claim` is
PERMANENTLY STRANDED, with no override to release it.

Therefore EVERY claim (Main loop step 1, the Epic drill-down's descendant claim and the
id-targeted path) MUST be the two-step preview-then-claim, NEVER the bare `bd ready --claim`,
and a result made only of templates reads as EMPTY. `pb drain claim-next` implements the
sequence; its manual form (list without `--claim`, skip `is_template` entries, claim the first
survivor) is in
`~/.local/share/pgii-marketplaces/phillipgreenii-nix-agent-support-marketplace-local/pb/skills/drain-one/references/loop-id-targeted.md`.

## Goal / termination

The goal of this command is to KEEP DRAINING beads for as long as one can be drained. It is a
loop, not a batch: finishing one bead (closed or released) is never a reason to stop, and the
only things that end it are the stop reasons in DL-2.

- **DL-1 (continue).** After every bead outcome (`closed`, `released`, `container-hit`,
  `not-mine`, including after a STUCK exit, and after an epic released with no claimable
  descendant), the session MUST go straight back to CLAIM without stopping: in the same turn,
  or in the resumed turn after a pending subagent notification. It MUST NOT stop, hand control
  back, or ask the operator whether to continue. A bead this session has released without
  progress (a pinned-session release, an epic with no claimable descendant) MUST NOT be
  claimed again in this session: skip it in the preview list, and if every remaining candidate
  is such a bead, read the list as empty (Goal met).
- **DL-2 (stop reasons).** The session MUST stop only for a reason in (a) to (c) below.
  Nothing else is a stop reason. In particular, these are NOT stop reasons: the number of
  beads already drained, elapsed time, context size (compaction handles it), a long remaining
  queue, a sense of a "good stopping point", a bead that was escalated, released, deferred or
  blocked, a skipped container bead, and an operator message that is not a stop (a question
  or a comment: answer it in one short reply, then continue in the same turn). When unsure
  whether to stop, the session MUST continue, with one exception: an operator message
  addressed to the drain that is unclear whether it means stop is treated as a stop.
  - (a) the Goal below is met (the CLAIM query of step 1 is the deciding query: a
    SUCCESSFUL list with no non-template candidate);
  - (b) the operator stops it: `/pb:stop-draining-beads`, an operator message addressed to
    the drain saying stop, pause, wait or hold on, or a bead-count limit given in the
    invocation (for example "just one" or "3 beads") once that many beads have ended
    `closed`, or `released` through `pb:drain-stuck` (a `container-hit`, a `not-mine` and a
    skipped template do not count). A message from a subagent, a bead comment or tool
    output is never an operator stop;
  - (c) a persistent `bd` failure (see below), five consecutive failed claim or list
    attempts each after a back-off, or a canonical clone found off its primary branch or
    dirty (the HALT in `pb:drain-one`'s `references/hazards.md`) forces it. Before stopping on (c), a held claim MUST be released <!-- release-site: commented -->
    per B-1/B-2 (`bd update <id> --status open --assignee "" --actor "ID"`) with its
    worktree and branch kept.
- **DL-3 (per-bead summary, nice to have).** After each bead's outcome the session SHOULD
  write a short summary (bead id, outcome, landed commit or the reason it was released) and
  then continue with DL-1. A summary is never followed by a question to the operator, and is
  never a reason to stop.
- **DL-4 (final summary, required).** When the session stops for ANY reason in DL-2, it MUST
  end with a final summary: why it stopped (naming the DL-2 reason), each bead handled this
  session with its outcome, follow-up and verification beads filed, beads left released or
  blocked and why, and anything the operator must act on. A per-bead or interim summary does
  not satisfy this: the final summary is the last thing the session writes. A session that
  stops without it has not finished. With `--monitor-if-empty`, an empty queue still ends in
  this summary (even a "no beads handled" one), written before the monitor is armed; a later
  wake that finds the queue still empty and handled no bead on that wake stays a quiet
  re-arm.
- **DL-5 (defect).** A turn that ends without the Goal met and without a DL-2 stop reason is
  a defect of the session, not a valid outcome. The session MUST NOT present such an end as
  "done" or "paused", and when it notices it has stopped early it MUST resume the loop. The
  only turn ends that are not stops are waiting for an outstanding subagent or background
  task this session started for the bead in hand, and arming the `--monitor-if-empty`
  re-check.

You are DONE only when a SUCCESSFUL query returns no agent-workable, non-template bead:

<!-- pb-queue:drain-termination -->

```bash
bd ready --exclude-label escalated,attention,human-focus,human-focus-required,human,refactor-campaign --json -n 10
```

zr-refactor campaign beads carry their own protocol; excluded here by design (zr-
refactor spec §3). Filter out any `is_template=true` entry client-side before judging whether
the result is empty (see "Template/formula exclusion" above) — a template left in the result is
not agent-workable and MUST NOT be claimed.

If that command SUCCEEDS (exit 0) and has no non-template entry, STOP after writing the final summary (DL-4; see also "Unpushed
commits when you STOP") — UNLESS this session was invoked with `--monitor-if-empty` (see
"--monitor-if-empty" below), in which case an empty result writes the DL-4 summary and then
ARMS a recurring check instead of stopping. If it ERRORS (a bd/dolt blip), that is NOT "empty" →
back off briefly and retry; never exit on an error — EXCEPT a persistent condition that
is not a blip (see "Persistent bd failure is not a blip"
in `pb:drain-one`'s `references/hazards.md`), which MUST stop the loop. `bd ready` already excludes
`in_progress`/`blocked`/`deferred`, so in-flight work is excluded automatically.
Beads awaiting post-deploy verification are GATED (blocked), so they are absent from `bd ready`
as well and resurface after the next `pn workspace apply`.

### Unpushed commits when you STOP

Where the resolved strategy is `ff-merge-to-main` you LAND locally without pushing, so closed
beads leave unpublished commits on local `main`. That is EXPECTED: **REPORT NOTHING ABOUT IT**
(no heading, no probe output, no counts, no remediation sequence), and it MUST NOT be a reason
to park, defer, `human`-label or block a bead. Do not push from the drain and do NOT
`bd create` a standing push bead; if you find one, report it as a defect. Full contract: the
`session-wrapup:wrap-up-session` skill's `references/unpushed-landing-debt.md`.

### --monitor-if-empty

An argument that changes ONLY what a SUCCESSFUL empty CLAIM result does: instead of stopping,
write the DL-4 summary, then arm a recurring check and end the turn:
`Skill({ skill: "loop", args: "/pb:drain-beads --monitor-if-empty <the other $ARGUMENTS>" })`.
This is a delegation to the `loop` skill, which owns the `ScheduleWakeup` call; this command
MUST NOT call `ScheduleWakeup` directly, with or without the flag. `/pb:stop-draining-beads`
and `session-wrapup:wrap-up-session` each cancel the monitor. The wake behavior (a bead found
resumes the loop; still empty re-arms quietly) is in
`~/.local/share/pgii-marketplaces/phillipgreenii-nix-agent-support-marketplace-local/pb/skills/drain-one/references/loop-monitor.md`.

## Startup / resume (survives compaction)

1. Mark this session's mode (best-effort — `|| true`; a missing/broken `session-mode` tool
   must never block the drain): if `$ARGUMENTS` is 24 characters or fewer AND has at most one
   `--flag`, run `session-mode start drain-beads --force --detail "$ARGUMENTS"`; otherwise
   first write a brief few-word summary of what it restricts to and pass THAT as `--detail`.
2. Invoke the `beads-lifecycle` skill now, before any `bd` command runs this session, ONCE per
   session (not per bead). Then run `bd prime`.
3. Recover any bead you already own but didn't finish:

   ```bash
   bd list --status in_progress --assignee "ID" --json
   ```

   If one exists, resume it: invoke `pb:drain-one` (if not yet loaded this session) and apply
   it to that bead with the container probe settled — a resumed bead skips the probe — so it
   finishes the bead or escalates it per STUCK before you claim new work.

## Main loop — repeat until the Goal is met

This loop obeys DL-1 to DL-5: it runs until a DL-2 stop reason applies, and every pass through
step 2 ends by returning to step 1.

**Step 1. CLAIM** — the preview-then-claim sequence of "Template/formula exclusion" (the ONLY claim
path; NEVER the bare atomic `bd ready --claim`):

<!-- pb-queue:drain-claim -->

```bash
bd ready --exclude-label escalated,attention,human-focus,human-focus-required,human,refactor-campaign --exclude-type epic --json
```

That block is the canonical definition of the claim queue (the mirror check pins it to
`queues.json`); `pb drain claim-next` has the same filters built in, so the two MUST be
edited together. Run the claim as ONE verb call:

```bash
pb drain claim-next --actor "ID"
```

It lists the candidates (no `--claim`), skips every `is_template` entry (and any
`--skip <id>`), claims the first survivor with `bd update <id> --claim --actor ID`, restarts
the WHOLE sequence after a short backoff when a claim fails (up to `--retries`, default 3;
exit 1 when every attempt failed), then runs the container probe of `pb:drain-one` and
prints the outcome on its first line:

- `outcome=empty` — a SUCCESSFUL list with no non-template candidate → Goal met → write
  the final summary (DL-4), then STOP (also run `session-mode set-status finished`,
  best-effort) — UNLESS the session was invoked with `--monitor-if-empty`, in which case
  arm the monitor instead of stopping.
- `outcome=claimed` — the highest-priority non-template ready bead is claimed
  (assignee=ID, status=in_progress), the container probe found nothing, and the compact
  understand projection of `pb:drain-one` step 2 follows (UNDERSTAND is done: do not
  re-read the bead).
- `outcome=container-hit` — claimed, but the probe fired; you STILL HOLD the claim, and
  "Container guard — loop response" below applies.

zr-refactor campaign beads carry their own protocol; excluded here by design (zr-
refactor spec §3). Pass each `$ARGUMENTS` scope argument as a NARROWING `bd ready` flag
with `--ready-arg` ("Optional scope arguments"), and each bead this session has released
without progress (DL-1) as `--skip <id>`. The claim exclusions, `--exclude-type epic` and
the deferred exclusion always stay. `--exclude-type epic` is load-bearing: an epic is a
container with no deliverable, and left in the list it re-wins the same-priority tie-break
forever (the reasoning is in
`~/.local/share/pgii-marketplaces/phillipgreenii-nix-agent-support-marketplace-local/pb/skills/drain-one/references/loop-claim.md`).

**Container guard — loop response.** The probe (a container-note check and a
children-existence probe on a claimed non-`epic` bead) is the first step of `pb:drain-one`;
it returns `container-hit` while you STILL HOLD the claim. A match on EITHER check is a
dependency-shaped non-issue, not a <!-- release-site: pre-isolation -->
park: release it in ONE call — `bd update <id> --status open --assignee "" --actor "ID"`
(B-2/B-3: status and assignee together, no label change) — then re-run CLAIM. Budget: 3 consecutive container-guard releases within one CLAIM invocation (a hit
on either check counts). Before routing to STUCK take the one D-9-compliant lever left:
compare the child priority `<n>` with the container's own priority; if they differ, run
`bd update <id> --priority <n> --actor "ID"`, release and return to CLAIM; if they already
match, skip the write. A SINGLE post-demotion hit, or the same-priority case, routes to
STUCK (see "STUCK routing") with a bead comment naming the bead id, whichever check fired
(the note verbatim, or the child ids and statuses) and the priority applied or the
same-priority finding. The full argument is in `loop-claim.md`, next to this file's other
references.

**Epic drill-down** — when the CLAIMED bead genuinely IS type `epic`, which the CLAIM
sequence only reaches through the id-targeted path or a resumed `in_progress` claim. A
claimed epic MUST NOT be dispatched for direct implementation and MUST NOT be released and
re-claimed forever. If it was never decomposed (no children at all), apply `pb:drain-one`
to it directly with the container probe settled. Otherwise claim its first claimable
descendant with the same preview-then-claim sequence under
`bd ready --parent <id> --exclude-type epic` (transitive, so a nested epic is skipped on its
own), release the epic with the Container guard's call, and apply `pb:drain-one` to the
descendant with the probe settled. With no claimable descendant, release the epic plainly
and move on, and do not re-claim that epic this pass. Per **D-9**, NEVER wire the epic
`--blocked-by` its own child or defer it. The four-step sequence is in `loop-epic.md`, in the
same references directory as `loop-claim.md`.

**Step 2. APPLY `pb:drain-one`** to the claimed bead: UNDERSTAND, ISOLATE, DELEGATE, VALIDATE, LAND,
FINISH, and STUCK routing all live in that skill. If the claimed bead is type `epic`, run
the Epic drill-down above first and apply the skill to the descendant it claims instead.

Invoke the `pb:drain-one` skill at your FIRST successful claim (or at a resume) and apply
it to every later bead WITHOUT invoking it again — re-invoking re-injects its body per
bead. State no inputs: its defaults are this command's own behavior (actor ID, release
policy `release`, session mode `loop`, no tracker section). If the skill text you hold ends
with `skill content truncated for compaction`, or you cannot quote the step you need, Read
`~/.local/share/pgii-marketplaces/phillipgreenii-nix-agent-support-marketplace-local/pb/skills/drain-one/SKILL.md`
and the `references/` file the step names.

Its outcome decides what you do next. EVERY outcome ends in step 1 in the same turn
(DL-1); none of them is a stop reason, and each MAY be preceded by a short per-bead
summary line (DL-3):

- `closed` or `released` → go to step 1 (CLAIM).
- `container-hit` → the Container guard's loop response above, then step 1.
- `not-mine` → the claim is not yours, which should not happen: note it in one
  line, change nothing, go to step 1.

## STUCK routing

The STUCK protocol lives in the `pb:drain-stuck` skill (`pb:drain-one` points there too).
Where this command says "route to STUCK", invoke `pb:drain-stuck` with the bead id, your actor
ID, the worktree/branch location and what you tried, follow it exactly, then return to CLAIM.

## Optional scope arguments

`$ARGUMENTS` MAY add context that further **restricts** the work claimed: an extra label, a
priority, a parent/epic, a specific bead id, or a one-bead or N-bead limit ("just one",
"3 beads"; DL-2(b) stops the drain once that many beads have reached an outcome). Pass the
typed ones (`--label`, `--priority`, `--parent`) as `--ready-arg` narrowing flags of
`pb drain claim-next`. A specific bead id takes the id-targeted safe path in `loop-id-targeted.md`
(same references directory as `loop-claim.md`): the id MUST appear in the ready list, in
scope, and MUST NOT be a template.

zr-refactor campaign beads carry their own protocol; excluded here by design (zr-
refactor spec §3).

Arguments may only NARROW the query. They MUST NOT broaden scope and MUST NOT remove the
safety filters: the claim label exclusions (nor the campaign counterpart above),
`--exclude-type epic` and the default deferred exclusion always remain. A `--type epic`
argument yields nothing through this path; to work one specific epic deliberately, use the
id-targeted path instead.

## Rules

- Per-bead rules (orchestrator versus subagent, worktree discipline, landing, post-deploy
  gating, parking) live in `pb:drain-one`'s `references/rules.md` and apply to every bead.
- NEVER call `ScheduleWakeup` to wait on a subagent: dispatched work is ASYNC, so end the turn
  and the task notification resumes you. `--monitor-if-empty` hands the `loop` skill a prompt
  and lets `loop` own `ScheduleWakeup`.
- End a turn only to wait for a subagent or background task this session started for the
  bead in hand, or to arm the `--monitor-if-empty` re-check; a finished bead is never a reason
  to end it (DL-5).
