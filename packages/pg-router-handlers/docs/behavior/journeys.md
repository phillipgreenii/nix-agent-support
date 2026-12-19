# Journeys — pg-router-ccpool-handler

Stories, use cases, and journeys, typed and leveled per the behavior-docs method's vocabulary
rules: **user-goal** and **subfunction** level elements are `USECASE-`; **summary**-level
multi-actor arcs stay `JOURNEY-`. Each element carries, on its own definition, what it requires and
what it includes (`INV-22`). None of the code below exists yet — see [README](README.md)'s
Realization gaps; these are the stories Task 5.2 onward realizes.

## Stories

- **`STORY-CCH-RUN`** <!-- uuid: dfd8305b-a52a-441c-a1d8-218337d7c81f --> — As pg-router's core, I
  want a registered handler participant to run an agent session on my behalf through `ccpool` (or
  a bare configured command), so pg-router itself never needs to know how to drive an agent.
  _(→ `USECASE-CCH-DISPATCH`; `INV-CCH-2`, `INV-CCH-3`, `INV-CCH-4`, `INV-CCH-5`,
  `INV-CCH-9`, `INV-CCH-10`, `INV-CCH-14`, `INV-CCH-15`, `INV-CCH-17`, `INV-CCH-18`,
  `INV-CCH-20`, `INV-CCH-21`, `INV-CCH-22`, `INV-CCH-23`, `INV-CCH-24`, `INV-CCH-25`, `INV-CCH-26`, `INV-CCH-27`, `INV-CCH-28`,
  `INV-CCH-29`, `INV-CCH-30`, `INV-CCH-31`, `INV-CCH-32`, `INV-CCH-33`, `INV-CCH-34`, `INV-CCH-35`,
  `INV-CCH-36`, `INV-CCH-37`, `INV-CCH-38`, `INV-CCH-39`, `INV-CCH-40`.)_
- **`STORY-CCH-QUERY`** <!-- uuid: 661a1b2c-4243-42b3-8fcc-607e8ec7e4af --> — As pg-router's core, I
  want a registered source to query beads for events on my behalf, so pg-router itself never needs
  to know beads' query language. _(→ `USECASE-CCH-QUERY`; `INV-CCH-1`, `INV-CCH-4`, `INV-CCH-5`.)_

## Use cases

### `USECASE-CCH-DISPATCH` — run a dispatched event as a handler session <!-- uuid: 3c471620-e5bc-4a7d-b81a-6100cc862f74 -->

**Primary actor:** `ACTOR-CCH-CORE`.
**Level:** user-goal.
**Preconditions:** this module is registered with a reachable core (`phillipgreenii-nix-agent-support`
ADR 0036 — this module never starts a core).
_Requires:_ `INTF-HANDLER`, `INV-CCH-2`, `INV-CCH-3`, `INV-CCH-6`, `INV-CCH-8`, `INV-CCH-11`, `INV-CCH-12`, `INV-CCH-13`, `INV-CCH-14`, `INV-CCH-15`, `INV-CCH-16`, `INV-CCH-17`, `INV-CCH-18`, `INV-CCH-20`, `INV-CCH-21`, `INV-CCH-22`, `INV-CCH-23`, `INV-CCH-24`, `INV-CCH-25`, `INV-CCH-26`, `INV-CCH-27`, `INV-CCH-28`, `INV-CCH-29`, `INV-CCH-30`, `INV-CCH-31`, `INV-CCH-32`, `INV-CCH-33`, `INV-CCH-34`, `INV-CCH-35`, `INV-CCH-36`, `INV-CCH-37`, `INV-CCH-38`, `INV-CCH-39`, `INV-CCH-40`, `INV-CCH-41`, `INV-CCH-42`, `INV-CCH-43`, `INV-CCH-44`, `INV-CCH-45`, `INV-CCH-46`.
_Includes:_ `INTF-CCH-CCPOOL` or a configured command, per the role's own backing kind; `USECASE-CCH-RELEASE-END` for a role whose completion is `close-or-release`; `USECASE-CCH-SPLIT-TRIAGE` for a role whose completion is `close-or-split-triage`; `USECASE-CCH-LAUNCH-DECLINED` for a dispatch whose session failed before it was ready.

1. The core dispatches one event under one tracking id to a bound role.
2. This module starts a fresh handler session of its own (`INV-CCH-30`; extension 2k is the one
   case that waits on an existing session instead): a ccpool-backed role drives `ccpool`; a
   command-backed role execs its configured argv.
   2n. A ccpool-backed role starts with the handler-wide tool grants plus its own extra grants, if
   it sets any, and no other role gets them (`INV-CCH-25`).
   2e. A ccpool-backed role that sets its own effort level starts its sessions at that level, and a
   role that sets none starts them at the handler-wide level (`INV-CCH-31`).
   2m. A ccpool-backed role that sets its own model starts its sessions with that model, and a
   role that sets none starts them with the handler-wide model (`INV-CCH-40`). A session this
   module launches has its model and effort recorded on its `dispatch_start` record.
   2l. A ccpool-backed session that runs under `permissionMode=dontAsk` is sent a code-owned notice
   ahead of the role's own task text: writes to the agent runtime's protected paths (the `.claude/`
   directory, except `.claude/worktrees`) are denied automatically in that mode and no allow-list
   entry can grant them. If the task needs such a write, the session does not attempt or retry it,
   stops at once, and hands the task back through the role's normal hand-back path, stating why and
   carrying the exact intended change (a unified diff, or the full content of a new file). No
   role's prompt template can edit the notice, and it is not sent under any other permission mode
   (`INV-CCH-16`); choosing the mode is a deployment decision.
   2c. While the session runs, this module keeps a supervision lease on it fresh (`INV-CCH-18`),
   so a later dispatch can tell it from an orphan.
3. This module replies inline with a completion outcome, or defers with an ack and finishes the
   session on its own, later.
   3b. The session's turn has ended: this module closes it, non-purge (`INV-CCH-17`), once it is
   quiet and no one else has closed it, so the pool's slot is free again before `ccpool`'s idle
   timeout. How long it waits for quiet is
   the handler-wide window unless the role overrides it (`INV-CCH-23`).

Extensions:

- 2a. The role is already at capacity: this module declines `busy` before starting a session; the
  core re-offers per `INTF-HANDLER`'s pre-accept decline rule.
- 2b. The git origin the dispatch runs against is unavailable (`INV-CCH-10`): this module declines
  `busy` with reason `origin-unavailable` before touching any bead; dispatches into other origins
  are unaffected, and dispatch resumes on the first successful probe, or, for an origin held because a session reported git-auth,
  when the hold expires or an operator runs `origin clear-hold`.
- 2w. The session fails before it is ready (`INV-CCH-34`): this module declines `busy` with reason
  `launch-failed` and kind `fault`, purges the abandoned session and reclaims its worktree, and
  writes nothing to any bead (no stamp, no `human`); the core re-offers the event while it is
  unexpired. It is settled as described in `USECASE-CCH-LAUNCH-DECLINED`.
- 2x. This module starts the payload (`INV-CCH-32`, `INV-CCH-33`): it sets the three item-context
  variables for every payload, a command-backed payload starts from the base environment's keep-list
  when its switch is on, and a ccpool-backed session is launched with the role's `sessionEnv`
  passed through uninterpreted. One `dispatch_start` record, written when the payload starts, names
  the argv or the launch route, the base-environment variable names and the `sessionEnv` entries,
  never a secret, and exactly one outcome record follows it, success included (`INV-CCH-35`). Every
  start of a ccpool-backed session passes the whole environment again, and a send first checks that
  the session is live (`INV-CCH-38`). A role that needs no working tree runs in one fixed directory,
  with no per-dispatch worktree, and a role that only needs to look at a drain worker's work runs
  in that worker's existing worktree, or in a fixed fallback directory, without creating, changing or
  removing anything (`INV-CCH-39`).
- 2h. A dispatch whose role opts in to the pre-launch check and whose check says the dispatch is
  not worth running (`INV-CCH-22`): before any capacity, isolation or launch step this module
  either COMPLETES the event as skipped, when it is moot (a bead already closed, a PR already
  merged, a bead no longer escalated, human-handed-off ones included: `skipped-bead-closed`, `skipped-pr-merged`,
  `skipped-bead-not-escalated`; the router settles it on its first offer and never re-offers it),
  or declines `busy` with a reason that starts `skipped-`, when the work still exists. For a
  REVIEW role the decline is a pending review that already holds content for the head
  (`skipped-pending-review`). For a role that works a
  bead it claims itself (`ready`) a closed bead is completed as skipped, and a decline is a bead
  that is no longer open for another reason, is held by another actor,
  is now marked for a human, is no longer groomed, is deferred or is blocked
  (`skipped-bead-not-open`, `skipped-bead-claimed`, `skipped-bead-human`,
  `skipped-bead-not-groomed`, `skipped-bead-deferred`, `skipped-bead-blocked`); a bead that the
  role's own actor already holds `in_progress` is never declined here, because it is the live
  session of an earlier dispatch, which 2k absorbs while its turn is in progress. It reads only, and
  any failure to read launches as normal, except that a REVIEW check whose connector answers
  `unavailable` declines `busy` with reason `connector-unavailable`, which the router re-offers.
- 2m. Preparing the per-bead isolation fails because the filesystem has run out of room
  (`INV-CCH-8`): the ccpool-backed handler executor does not count this as a launch failure of
  this bead, because a full disk is a transient, system-wide condition that would hit whichever
  bead dispatched next. This module declines `busy` with reason `low-disk` (kind `fault`,
  `INV-CCH-37`) before any session is launched and writes nothing to any bead (no stamp, no
  `human`); the core re-offers the event later with backoff, as for 2a. Any other isolation failure
  is not a decline: the dispatch is accepted and fails (exit `1`) with no label on the bead
  (`INV-CCH-8`).
- 2i. A session dies unexplained before its bead completes (`INV-CCH-7`): this module also logs
  the pool's usage-limit reading once (`INV-CCH-26`), as evidence only; the failure is unchanged,
  except that a death on a usage or spend limit or an API outage never adds `human` to the bead,
  whatever the role's `on_failure` (`INV-CCH-28`, "Limit and outage death of any role"). Any other
  unexplained death is a code-written stop: the handler files one support-request (cause
  `session-died`) that blocks the bead, carries the session's and the work's evidence, and only
  after reading the blocking edge back releases the claim, so the bead is left `open`, unassigned
  and with no `escalated`, `human` or `attention` (`INV-CCH-46`). When the request cannot be filed
  the labels of the previous behavior are written (degraded mode), and the dispatch's failure
  outcome is unchanged.
- 2j. A drain session (completion `close-or-release`) raises a permission dialog nobody can answer
  and sits in `needs_input` (`INV-CCH-29`). After 15 minutes without a write to its transcript, its
  own dispatch sends Escape; if it is still silent one quiet window later, the dispatch closes it
  (not purged) and releases the claim in one call, only when the bead is still held by the role's
  own actor. A bead that stalls twice in a row also gets a support-request (cause
  `needs-input-stall`, `INV-CCH-46`) blocking it, filed before the release, instead of `human`. Two events record it. A session
  that left `needs_input` in between, or kept writing, is not touched, and a session of any other
  role is never cleared this way. Meanwhile the budget watchdog holds its reminder back, because
  the Enter after a paste would accept the dialog.
- 2d. An earlier dispatch's handler died (it crashed or was killed; a daemon restart alone no
  longer kills it, `INV-CCH-14`) and left its session unsupervised: its lease has expired. Before checking
  capacity this module handles each such orphan of its own role (`INV-CCH-18`). An `idle` or
  `errored` one is closed (not purged), its bead claim released if the role's own actor still
  holds it, and its worktree removed; a `starting`, `ready` or `working` one past its time budget
  is hard-stopped as a supervised session would be (`INV-CCH-11`, `INV-CCH-12`), then its worktree is removed;
  an under-budget one, a `needs_input` one, and one with no lease are left alone (an under-budget
  `starting` or `ready` one is then closed and replaced, 2k). The freed pool slot is then
  available to this very dispatch. If this dispatch is instead a redelivery of the event an orphan
  was launched for, and the orphan's turn is still in progress, it absorbs the orphan (2k): it
  takes over the lease and keeps the orphan's original launch time as the start of its budget.
  This is ONE unit of work a dispatch finishes for all of its role's orphans before it checks
  capacity. A role that does not dispatch for a long time does not leave its orphans behind: the
  janitor (2y) reclaims them on its schedule under the same rules.
- 2e. An earlier dispatch's handler died after it leased its worktree from `pg-gwm` but before the
  session existed (or a session was closed by `ccpool` before anyone reclaimed its worktree), so no
  session row leads to the worktree. `pg-gwm` reclaims the worktree once its lease expires
  (`INV-GWM-23`); the handler itself no longer scans a worktree directory. The next janitor run
  (2y) removes lock files nothing has acquired for over seven days and nobody holds
  (`INV-CCH-24`), so the lock directory stays bounded.
- 2f. An earlier teardown of a session in a per-bead worktree was interrupted (a restart, a crash,
  a slow removal) after the session was closed but before its worktree was gone, so its pool
  record was kept (`INV-CCH-20`). At the pool's next closed-bead reconcile (a janitor run, or a
  dispatch that finds the pool full, 2y) this module retries one such record: it
  removes the worktree and its anchor branch from the repository root (or, if the directory is
  already gone or git no longer knows it, deletes the husk and prunes), and then purges the
  record. If another live session still uses the worktree (`INV-CCH-15`), the record is purged and
  the worktree is left for that session. A failed retry leaves the record for the next reconcile.
  Until then the record is never absorbed (`INV-CCH-30`) and never reclaimed as an orphan.
- 2y. Hygiene runs off the dispatch path (`INV-CCH-41`). On a schedule, and once when the daemon
  starts, the janitor runs once per pool (closed-bead reconcile, default-pool stale-session pass,
  lock-file collection) and once per ccpool role (orphans), under a
  deadline, and records what each pass took and reclaimed. A second run that starts while one is
  active does nothing and succeeds. A dispatch that finds its pool full runs the closed-bead
  reconcile once and re-checks capacity once: a freed slot lets it launch, and no freed slot ends in
  the usual decline that says a reconcile was tried; a second decline of the same pool inside a
  short interval does not reconcile again. A dispatch never sweeps worktrees or lock files itself.
  The daemon holds no role's first dispatch behind a startup hook.
- 2g. A role with worktree isolation is configured to pre-fetch (`INV-CCH-21`), as a review of a
  pull request is: after the per-bead worktree exists and before the session launches, this module
  makes the item's commit local (fetching it only when it is not), checks the worktree out at it,
  and writes the change's file statistics and diff to files in the worktree. The prompt is told the
  commit and the file paths, so the session starts already on the commit with the diff on disk,
  and neither the time nor a pool slot is spent on it. If any step fails (an origin that needs a
  credential the handler lacks, a commit that cannot be found), the dispatch still proceeds and the
  prompt is told the pre-fetch did not succeed, so it does those steps itself.
- 2k. The role's pool already holds a session for the same bead and role (`INV-CCH-30`). If that
  session's turn is in progress (working, or paused for a person) for this same event, nobody has
  closed it or begun to tear it down, and its bead is not already closed, this module absorbs it:
  it waits on that session as its own, sends it nothing, and keeps its original launch time as the
  start of its budget. This is the redelivery a daemon restart or a crash window produces. Any
  other attempt still in flight (one being launched; one whose turn has ended or whose session has
  died while its handler still holds the lease; one for another event or with no event id to
  compare; one closed while it still runs; or one whose bead is already closed) makes this module
  decline `busy` with reason `session-in-flight` and launch nothing; a pool that cannot be read is
  treated as holding one in flight and declines `busy` the same way but with its own reason,
  `pool-unreadable`, which the failure-rate alert counts (bead `pg2-s3pjt`). The core re-offers the
  event later, and a dispatch that finds no attempt in flight launches a fresh session. A leftover nobody supervises (still `starting` or `ready`, its lease expired) is closed
  and replaced by this dispatch's own session. Any other session is never reused, whoever closed
  it: a re-review after a head advance, a re-request after a hand-back and a reopened bead each
  get a fresh session.
- 3f. A command-backed payload fails, a prefix tool in its argv included: the dispatch is accepted
  and ends in a handler error (exit `1`) carrying the redacted stderr tail, unless the command
  exited `9`, which is the `command-busy` decline (`INV-CCH-6`, `INV-CCH-34`).
- 3d. The role's completion is `close-or-release` and its session has ended (`INV-CCH-28`): this
  module settles it as described in `USECASE-CCH-RELEASE-END`, which includes the case of a
  session that ended without ever claiming its bead.
- 3g. The role's completion is `close-or-triage` (`INV-CCH-42`): its session works an escalated bead it does not claim, and the
  dispatch is finished when the bead is closed, no longer escalated, is still open with an open blocker (the triager asked for
  context) or is deferred to a future time (the triager answered "not now"). A blocked or future-deferred bead is not a failure,
  so the role's failure action does not run for it. A comment alone does not finish it. Any other end (the session ended not-done,
  the wait ran out, the session died, a pool eviction, a failed nudge send, an orphaned session) is settled by the handler
  deferring the bead and counting the wait or the retry, and by handing the bead to the operator once the waits or the retries
  are used up (`INV-CCH-45`); the role's failure action never runs for it.
- 3h. The role's completion is `close-or-handback` and its worker handed the bead back instead of closing it
  (`INV-CCH-43`): this module classifies why from the worker's own comment, records the hand-back as a `dispatch_end` with
  outcome `handed-back` and the signature, and counts it against the bead. The second consecutive hand-back with no new commit on the
  bead's work branch beyond the first escalates the bead (`escalated`, never `human`) and releases it. A hand-back whose reason is
  git-auth counts no strike and instead holds the origin, so dispatches into it decline `origin-unavailable` until the hold
  expires or an operator clears it (`INV-CCH-10`).
- 3j. A session-backed role's dispatch completes without error: this module reports exactly one result verb, with a `bead` ref
  to the dispatched bead, derived from the bead's observed end state, and a failed dispatch reports none (`INV-CCH-44`).
- 3e. The role's completion is `close-or-split-triage` (`INV-CCH-13`): its session works a bead
  parked for split review, and this module settles the dispatch as described in
  `USECASE-CCH-SPLIT-TRIAGE`.
- 3a. The session hits a post-accept failure (`retryable`, `resource-limit`, `critical`): this
  module surfaces it on its own logs/metrics or as a new event, never as anything but the opaque
  completion outcome the core already stores (`INV-CCH-3`).
- 3c. The session is still working when the role's wait for its bead runs out (`INV-CCH-27`): this
  module applies the role's `on_failure`, as for any other not-complete outcome. The wait is the
  longer of the handler-wide maximum and the role's time budget plus ten minutes, so a role with a
  long time budget is not failed while its budget still has time left; the failure names the wait
  that applied.

### `USECASE-CCH-RELEASE-END` — settle a session that ended, for a role that may give its bead back <!-- uuid: e6c78a04-ae89-4104-9ee8-bf4ee1939436 -->

**Primary actor:** `ACTOR-CCH-CORE`.
**Level:** subfunction (the settle step of `USECASE-CCH-DISPATCH`, for a role whose completion is `close-or-release`).
**Preconditions:** a dispatch has started a session for a bead and is waiting for it.
_Requires:_ `INV-CCH-28`, `INV-CCH-7`, `INV-CCH-15`, `INV-CCH-17`, `INV-CCH-23`, `INV-CCH-30`, `INV-CCH-46`.
_Includes:_ `INTF-CCH-CCPOOL`, `INTF-CCH-BEADS`.

1. The handler keeps reading the bead while the session runs, and remembers the first time it
   sees the bead in progress under the role's own actor (the claim latch).
2. The bead is closed: the dispatch is done.
3. The session stops being active and goes quiet, including its subagents: the session has
   ended. (A session that is merely idle while a subagent still writes is not ended; the handler
   keeps waiting.)
4. The bead is unassigned and open or deferred, and the worker gave it back (the latch is set, or
   the bead carries `human`, a future deferral date or an open blocker, which a restarted handler
   reads as the same thing): the dispatch is done.

Extensions:

- 4a. The bead is held by an actor other than the role's own (a peer won the claim): the handler
  writes nothing to the bead, counts no strike and reports no verb. The dispatch returns without
  an error; like every settled session, this one is never absorbed by a later dispatch
  (`INV-CCH-30`).
- 4b. The session ended and the bead is still `open`, unassigned, not `human`, not deferred and
  without blocker, and the latch was never set (the worker never claimed it): the handler counts
  a strike through the label `drain-unclaimed-end`. The first strike leaves the bead as it is and
  reports the dispatch as unclaimed; the second files a support-request (cause `unclaimed-end`,
  `escalated` rung, `INV-CCH-46`) that blocks the bead instead of adding `human`, and reports it as
  escalated; with no claim to release, it files only if the bead is still `open` and unassigned, and
  otherwise writes nothing. An end on a usage limit, an API outage or an expired login is no strike
  and files nothing. Neither strike is recorded as a session failure.
- 4c. The bead is still held by the role's own actor, or in a status the mode does not
  recognise: the session died holding its claim, so the role's `on_failure` applies, as for
  every other mode (`INV-CCH-7`'s unexplained death, or its external close).
- 4d. The session was closed by ccpool before the bead was handed back, and the bead is not held
  by a peer: `INV-CCH-7` applies (release, comment, strike on `pool-evicted`), ahead of 4b. The
  strike is written before the release; on the second consecutive close the stop files a
  support-request (cause `pool-eviction`, `INV-CCH-46`) that blocks the bead, and the claim is
  released only after the blocking edge is verified.
- 4e. The handler restarts while the session runs: the latch is lost with it. A bead that the
  worker escalated, parked, deferred or converted still reads as handed back (step 4); one it handed back
  inside a single poll interval, with none of those marks, reads as 4b and earns a strike.

### `USECASE-CCH-SPLIT-TRIAGE` — settle a bead parked for split review, for the split-triage role <!-- uuid: e0b4ef0a-189d-4297-b11e-e6454c930cbc -->

**Primary actor:** `ACTOR-CCH-CORE`.
**Level:** subfunction (the work and settle steps of `USECASE-CCH-DISPATCH`, for a role whose completion is `close-or-split-triage`).
**Preconditions:** a dispatch has started a session of the split-triage role for a bead labelled `needs-split-review`, the label the escalation triager gives a budget-stopped bead (labelled `escalated` by `INV-CCH-12`) that it judges splittable, or that an operator adds. The deployment wires the role, its discovery query and its tool grant for the `split` subcommand; this module's own beads-backed source never discovers a bead that carries the label (`INV-CCH-12`).
_Requires:_ `INV-CCH-13`, `INV-CCH-11`, `INV-CCH-12`, `INV-CCH-46`.
_Includes:_ `INTF-CCH-CCPOOL`, `INTF-CCH-BEADS`.

1. The session reads the bead and its stop history (the stopped sessions recorded on it,
   `INV-CCH-11`) and decides whether it can be split.
2. The session records exactly one outcome through this module's own `split` subcommand, as its
   role's prompt template directs, never by hand-built `bd` calls. A JSON plan reaches it as a file (`--file`), never a heredoc. All bead text reaches `bd` as
   discrete arguments taken from the session's input, never through a shell (`INV-CCH-13`).
3. Splittable (`split apply`): the session supplies a plan of at least two children, each with a
   title, a description and acceptance criteria. This module creates each child with the parent's
   labels, except its `budget-stop:*` records, `needs-split-review`, `was-split`, `human`,
   `escalated` and any `split-from:*`, plus a `split-from:` label naming the parent, so no child
   inherits a stop count. It then makes the parent blocked by each child and checks that those
   edges exist, marks the parent `was-split`, comments the decomposition, releases a claim the
   parent still holds (open and unassigned, in one update), and removes `needs-split-review` last.
4. Not splittable (`split unsplittable`): the session supplies the reason, which MUST be
   self-contained (what the work is, briefly, and why it cannot be divided). This module files a
   support-request (cause `split-unsplittable`, kind `question`, operator rung, `INV-CCH-46`)
   whose body carries the reason and the stop history, blocks the bead on it, verifies the edge,
   releases a claim the bead still holds, and removes `needs-split-review` last. The outcome
   comment is not written on the filing stop. In degraded mode it adds `human` and comments as before.
5. The dispatch is done when the bead is closed or `needs-split-review` is gone. The label's
   removal is the completion signal, so both outcomes write it last.

Extensions:

- 3a. The parent is closed, already `was-split`, or itself a split child (it carries a
  `split-from:` label): `split apply` refuses and writes nothing, so a bead is split at most once
  and a child never starts a second round.
- 3b. A split fails after its children exist: the parent fails safe and is not retried. This module
  files a support-request (cause `split-failed`, kind `fault`, operator rung, `INV-CCH-46`) naming
  the error, each child created and which blocking edges exist, releases any held claim and removes
  `needs-split-review` last; in degraded mode the parent gets `human` with the comment, as before.
- 5a. The session hands the bead back or only comments: neither is an outcome, so the dispatch is
  not done; only a close or the removal of `needs-split-review` completes it.
- 5b. The split-triage session itself hits its budget: the budget stop files a support-request on
  the operator rung (`INV-CCH-12`, `INV-CCH-46`) and the bead also has `needs-split-review` removed
  (last), and the role never
  re-enters the split path. No part of this role changes a budget.

### `USECASE-CCH-LAUNCH-DECLINED` — decline a dispatch whose session failed before it was ready <!-- uuid: 35635711-082f-43b9-881d-658c87fc660d -->

**Primary actor:** `ACTOR-CCH-CORE`.
**Level:** subfunction (the start step of `USECASE-CCH-DISPATCH`, for a ccpool-backed role whose session never becomes ready).
**Preconditions:** a dispatch to a ccpool-backed role has passed capacity and isolation and has asked the session tool to launch its session.
_Requires:_ `INV-CCH-9`, `INV-CCH-34`, `INV-CCH-35`, `INV-CCH-37`.
_Includes:_ `INTF-CCH-CCPOOL`.

1. The launch fails before the session is ready: the session tool's launch fails or times out, the
   session's payload fails in its pane, or the agent dies or stalls (`INV-CCH-34`). The failure's
   tail is kept: for a dead pane its exit status or signal and its output tail, for a timeout the
   pane's tail.
2. This module classifies the end as `launch-failed` from the point of failure alone, outranking any
   other signature (`INV-CCH-9`), and purges the abandoned session and reclaims its worktree.
3. It replies with the pre-accept busy decline, reason `launch-failed`, kind `fault`, with the
   redacted evidence as `detail` (`INV-CCH-37`), and writes one `dispatch_decline` record
   (`INV-CCH-35`). It writes nothing to any bead.
4. The core re-offers the event while it is unexpired, and counts the decline toward the role's
   unsuccessful outcomes, never its busy ones (`INV-OBS-3`).
5. An operator reads the `dispatch_decline` record for the role's `sessionEnv`, the reason and the
   evidence, and follows a `sessionEnv` entry that names a prefix tool's spec to that tool's own
   `show` command.

Extensions:

- 1a. The handler's own context is cancelled while the launch is in flight: the shutdown keeps its
  own path and is not declined as a fault (`INV-CCH-34`).
- 2a. The bead carried a `pool-launch-fail` label from an earlier handler: it is ignored, and the
  handler neither escalates the bead nor removes the label (`INV-CCH-34`).
- 4a. The event was born expired: it is dropped, and returns on the source's next poll if it is still
  eligible.

### `USECASE-CCH-QUERY` — answer a source query from beads <!-- uuid: c73f0cd4-5c9b-4862-84da-1b80716ad937 -->

**Primary actor:** `ACTOR-CCH-CORE`.
**Level:** user-goal.
**Preconditions:** this module's beads-backed source is registered and `bd` is reachable.
_Requires:_ `INTF-SOURCE`.
_Includes:_ `INTF-CCH-BEADS`.

1. The core queries this module's beads-backed source, on its own query trigger.
2. This module runs its configured `bd` query and answers inline with events, or defers and
   delivers them later on the callback.

Extensions:

- 2a. The query itself fails (e.g. `bd` unreachable): reported as the source's own failure, not a
  core-side condition.

## Open questions

- **`OQ-CCH-ROLEMODEL`** <!-- uuid: 0ec48c8a-1d82-45b9-b94b-589056323ada --> — whether this
  module's internal role model keeps a `kind` field distinguishing ccpool-backed from
  command-backed roles (mirroring the enum pg-router's core drops per
  `phillipgreenii-nix-agent-support` ADR 0065's "Open question resolved" section), or dispatches by
  some other mechanism (e.g. one registered executor per configured role name). _Gap_: ADR 0065
  explicitly leaves this module's own internal layout to the implementer — "that distinction is
  now the handler's concern" — and no packet has settled it yet. _Owner_: whichever task folds the
  command executor into this module's own handler-dispatch entrypoint. _Path_: settle when that
  entrypoint is built (Task 5.3), as an internal implementation choice, not a behavior-docs
  decision. _Blocks_: nothing today — this module carries no code yet.
