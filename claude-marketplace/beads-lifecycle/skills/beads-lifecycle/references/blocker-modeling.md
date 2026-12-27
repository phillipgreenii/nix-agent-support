# Blocker Modeling: Dependency vs Human (D-1 to D-10)

> The two agent queues are keyed on ONE label. `/drain-beads` claims with
> `--exclude-label human`; `/unblock-human-beads` claims with `--label human`. So `human` does not
> mean "blocked" — it means **A PERSON IS THE BLOCKER**. Applied to "another issue must finish
> first" it does two wrong things at once: it hides the issue from the agent queue that would
> eventually work it, AND it puts a non-question in front of the operator, who is the one serial
> resource. Observed 2026-07-27: a bead was labeled `human` while needing no human input of
> its own, because 6 of its 8 sub-issues had landed and it was waiting purely on two that needed
> decisions. Re-modeled as two `blocks` edges it left the human queue and stayed `status=open`,
> yet correctly absent from `bd ready`: `bd show` reported `status open` with no `human`, `bd dep
list` echoed both blockers as `(open) via blocks`, and the id was absent from `bd ready`
> (verified 2026-07-29). The difference that
> matters is not tidiness. A label is a stored flag somebody must remember to remove, whereas
> readiness is DERIVED from the dependency graph — so the edge clears ITSELF when the last blocker
> closes, and the work flows back to the agent queue with no human touch at all.

- **D-1** Before applying `human`, an agent MUST classify each blocker by what would clear it:
  ANOTHER ISSUE that must finish first (⇒ a dependency), or a PERSON whose decision, input,
  approval, or out-of-band action is required (⇒ a PERSON is the blocker). `human` MUST NOT be
  used as a generic "not workable right now" park, and MUST NOT be applied without that
  determination being made. For a bead an agent HOLDS and cannot finish, "a person is the
  blocker" is a finding the agent files as a support-request (SR-9 to SR-12), not a label it
  writes. An agent writes `human` itself only on NEW planned operator work (LV-2).
- **D-2** A blocker that is another issue MUST be modeled as a blocking dependency and MUST NOT be
  labeled `human`. The FIRST id is the BLOCKED issue and the SECOND is the BLOCKER — per
  `bd dep add --help`, "`issue-123` depends on (is blocked by) the specified issue":

  ```bash
  bd dep add <blocked-id> --blocked-by <blocker-id>
  bd dep list <blocked-id>   # CONFIRM: each blocker echoes back "(open) via blocks"
  ```

  The `--blocked-by` / `--depends-on` flag form SHOULD be preferred over the equivalent bare
  positional `bd dep add <blocked-id> <blocker-id>`, which reads identically whichever way round
  it is written and is therefore the form a reversal hides in. A reversed edge blocks the WRONG
  issue, silently. The `bd dep list` read-back is the cheap proof of direction and MUST be run.

- **D-3** The edge MUST be left at its default `blocks` type. `discovered-from`, `related`,
  `relates-to` and `supersedes` edges do NOT gate readiness — verified 2026-07-29: a bead
  carried `discovered-from` to an OPEN P0 bead, and was claimed as
  ready anyway. So the `--deps "discovered-from:<id>"` form — correct for recording PROVENANCE on
  `bd create` — MUST NOT be used to express "must finish first".
- **D-4** An agent MUST NOT pass `--no-cycle-check` when wiring a single edge. A cycle makes BOTH
  issues permanently unready, absent from every queue, which is this defect in its worst form. A
  bulk wiring that did skip the check MUST be followed by `bd dep cycles`.
- **D-5** ORDERING IS LOAD-BEARING: every dependency edge MUST be added BEFORE the claim is
  released. While the issue is `in_progress` and owned, `bd ready` excludes it, so the edges land
  in a window no peer can observe. Released first, the issue is momentarily `open`, unlabeled AND
  unblocked — long enough for a peer agent to claim work that is genuinely blocked. `bd dep add`
  and `bd update` are separate commands and cannot be made atomic, so the ORDER is the only guard
  (the same reasoning as the W-6 close ordering in `worktree-review.md`).
- **D-6** The release MUST set `--status open` and MUST clear the assignee in the SAME call
  (B-2, B-3 in the core):

  ```bash
  bd dep add <id> --blocked-by <blocker-id>   # once per blocker, FIRST
  bd update <id> --remove-label human --status open --assignee "" --actor "ID"
  ```

  `open` is correct and `blocked` is not: readiness is derived from the graph, so the issue is
  already out of `bd ready`, while a stored `blocked` status is a value nothing recomputes when the
  last blocker closes — it would strand the issue after the dependency resolved. The
  `--remove-label human` clause belongs in that same call whenever the issue already carried it.

- **D-7** A MIXED blocker — part issue, part person — MUST get BOTH treatments; neither half may be
  dropped. The agent MUST record the consequence, because it is not obvious: `bd ready` excludes
  blocked issues, so a planned operator issue carrying `human` AND an open blocker is absent from
  BOTH queues until the blockers clear, and only then resurfaces in `bd ready --label human`
  (verified 2026-07-29). That is CORRECT when the question is only answerable after the blocker
  lands. When the question is answerable NOW and independent of the blocker, the agent MUST NOT
  bury it behind the edge: it files the question as a support-request that blocks this issue
  (SR-10), so the operator sees it immediately while this issue carries no label of its own.
- **D-8** THE REVERSE CONVERSION IS MANDATORY TOO, AND IT NEEDS NO PERSON. An issue already labeled
  `human` whose only live blockers are other issues is MISLABELED, not blocked on a person.
  Whoever finds it MUST convert the label into dependencies per D-2/D-5/D-6, and MUST
  NOT engage a person to authorize that conversion: there is no question to ask, so a prompt spends
  the one serial resource to discover there was never one. A blocker that probes `closed`
  (the `sibling-open?` probe, see `premise-freshness.md`) is not a blocker at all and MUST NOT be
  given an edge — that issue's label reason simply died. A dependency MUST NOT be substituted by a
  DEFER window either: a defer is a TIMER that expires whether or not the blocker cleared, while an
  edge IS the state.
- **D-9** A PARENT MUST NOT BE HELD OUT OF THE QUEUE WHILE ITS CHILDREN ARE STILL TO BE WORKED.
  `bd` propagates BOTH `blocked` AND `deferred` DOWN parent-child, so a parent in either state
  hides its ENTIRE subtree from `bd ready` — the children read `status=open`, unassigned,
  undeferred, with no blocking edge of their own, and are still absent. Two consequences, and
  neither is discoverable from the children:
  - An agent MUST NOT wire a parent `--blocked-by` its OWN child. That shape is a DEADLOCK, not a
    dependency: the parent is blocked because the child is open, and the child is hidden because
    the parent is blocked, so neither side can ever be worked and nothing external clears it. This
    is the one place D-2's "model it as a blocking dependency" MUST NOT be applied — a
    container parent's relationship to its children is ALREADY expressed by parent-child.
  - An agent MUST NOT `--defer` a parent whose children it still wants worked. A defer looks like
    bookkeeping on one issue and silently parks the whole subtree.
    The exception: a support-request MAY block a bead with open children. It is never a child of the
    bead it blocks, so there is no deadlock; the children are paused until it closes.
    A container parent with no deliverable of its own therefore has exactly two honest states: OPEN
    (and re-triaged whenever it surfaces), or CLOSED. `bd close` refuses it with "cannot close epic
    <id>: N open child issue(s)"; `--force` is the documented override and is NON-DESTRUCTIVE —
    verified 2026-08-19 that after a forced close the children stay `open` and READY and
    `bd list --parent <id> --status all -n 0` still reconstructs the roll-up.
    Observed 2026-08-19: applying the
    convert-to-dependency remedy to three bb container epics removed 4 ready decision beads from
    every queue, and the SAME shape pre-existed under two other epics, leaving 18 open bb leaves
    permanently unworkable — which is why `bd ready --exclude-label human --label bb` read EMPTY
    while the decomposition had 18 open leaves. Removing the parent→child edges restored them
    immediately. Diagnosing this MUST be done with the claim RELEASED: `bd ready` excludes
    `in_progress` on its own, so the test is vacuous while the parent is claimed.
- **D-10** D-1's classification is NOT a strict binary. A blocker that is neither ANOTHER ISSUE
  (D-2) nor a decision/input/approval/out-of-band action only a PERSON can supply is a THIRD case —
  a LIVE EXTERNAL EVENT or OBSERVATION that occurs on its own schedule (a metric that has not yet
  fired, a window that has not yet occurred) and that no one, person or agent, can force to happen
  sooner. `human` MUST NOT be applied to this case either: it MUST NOT be reached by elimination
  merely because a blocker failed D-2's ANOTHER-ISSUE test, and "no PERSON decision is actually
  needed" MUST be checked as its own, affirmative question — not inferred from "it wasn't a bead".
  Model it with `--status open --defer <date>` (re-checked periodically, no label; see the status
  rule below), never a dependency edge (a
  defer is a TIMER, D-8's last sentence) and never `human`. A DEFER is "very limitedly used" and
  is for the situation that nothing can be done right now regardless of the operator's
  availability; an AUTOMATED defer MUST last about the MEASURED wait when it is known (a 25-minute wait
  is deferred about 25 minutes, never rounded up to a day), otherwise until the bead's OWN recheck
  date (the date its own text or comments name for the next observation), and MUST NOT exceed 30
  days; it MUST NOT be a daily defer for a wait of unknown length, also on a re-defer. The value
  passed to `--defer` MUST be an ABSOLUTE UTC time (for example `2026-12-08T09:30:00Z`), never a
  relative value: `bd` reads `+40m` as 40 MONTHS. Operator rulings (Phillip, 2026-11-10: "we
  should not round up to a day if the wait time is much lower. ie, a waiting of 25 minutes could
  be resolved today, a deferral of 1 day causes thing to be pushed off way too long."; Phillip,
  2026-12-07, in the unstick sweep: he does not want daily deferments, and 30 days was applied to
  unknown-wait events, the rule being the measured wait when known, otherwise the bead's own
  recheck date, capped at 30 days). These supersede the earlier ruling (Phillip, 2026-10-27:
  "automated deferral should be only one day"); the same 2026-10-27 ruling that "it is acceptable
  for agents to suggest a longer deferral" still stands for anything past the 30-day cap.
  **Status rule:** a deferral WITH a date MUST be written `--status open --defer <absolute-utc-time>`
  and MUST NOT be left at `status=deferred` (a bare `bd update --defer <date>` and `bd defer
--until` both set that status): on the server-mode tracker `bd` does not wake a `deferred` bead
  when its date passes, so it vanishes from every queue, while an `open` bead with a future
  `defer_until` is hidden from `bd ready` until the date and listed again after it. A deferral
  with NO date (a real hold, such as the stamp refusal's `--status deferred --assignee ""`) stays
  `status=deferred`.
  Verified live 2026-09-22:
  one bead, "confirm block-limit-hit + nudge.deferred counters on next live 100% five-hour
  window", whose own 2026-07-21 comment already ruled "No human decision required" — was
  re-labeled `human` at least three times across 2026-07-21..09-22 because the classification step
  that actually applies the label (`pb:drain-stuck` STUCK step 3) had only the PERSON/ISSUE
  binary, so this bead fell into PERSON by elimination on every re-park. A standing
  "no human decision required" comment recorded on a bead is EVIDENCE of this branch, not the
  test for it — a bead of this same shape that has never yet been ruled on must still route here
  on its FIRST park, not only after a person has said so once. `pb:drain-stuck`'s DEFER-ON-EVENT
  exit is the operational form of this rule.
  Finished work that is committed but unlanded is NEVER a defer reason, under D-10 or any other rule
  (operator ruling, Phillip, 2026-11-11: "don't defer beads which need to be landed ... the
  alternative should be to create a child bead which blocks the parent which describes that it needs
  to be landed."). A persistent landing obstacle (repeated lost fast-forward races, host load, a
  hook timeout) is not a live external event: file ONE separate landing bead joined by a `blocks`
  edge (not parent-child, D-9) via `pb:drain-stuck`'s CONVERT-LANDING-TO-BEAD, and release the
  parent open with no defer.
