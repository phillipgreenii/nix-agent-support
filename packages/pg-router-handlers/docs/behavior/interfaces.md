# Interfaces — pg-router-ccpool-handler

This module has two kinds of interaction: the two interfaces it **realizes** as pg-router's
counterparty, and the boundary crossings it makes into its own backing tools. Task 5.2/5.3 (folded
together, commit `c6b016fb`) built this module's implementation against the contract below; see
[README](README.md)'s Realization gaps for what has not yet caught up.

## Realized (this module is the implementer, pg-router's core is the counterparty)

- Realizes **`INTF-SOURCE`** — typed events into the core, over pg-router's one opaque source
  contract. **Counterparty:** `ACTOR-CCH-CORE`. Fully defined by
  `packages/pg-router/docs/behavior/interfaces.md`'s `INTF-SOURCE` section
  (uuid `fe42416a-5f10-4db1-b8c3-46b1609213c7`); not restated here — this module implements it,
  it does not own it.
- Realizes **`INTF-HANDLER`** — dispatch to a handler session and its accept-or-decline/deferred-ack
  reply. **Counterparty:** `ACTOR-CCH-CORE`. Fully defined by
  `packages/pg-router/docs/behavior/interfaces.md`'s `INTF-HANDLER` section
  (uuid `10939663-7a48-4d44-8c4a-9a2df8ae4654`); not restated here.

Both ride pg-router's default CLI transport (`DEC-WIRE-1`). Where this module reaches back into the
core, it does so over the core's socket through the callback commands the core hands it with their
address and token already baked in (`DEC-WIRE-2`), which are part of `INTF-CLI`.

This module's own obligations under both — tolerating a duplicate event, supporting the deferred
ack form, reporting `unavailable`/`busy` pre-accept declines, never leaking a post-accept failure
class back to the core as anything but an opaque outcome string — are exactly the obligations
those two sections already state on the implementer. Restating them here would risk the two
copies drifting; this module is bound by the upstream text as written. That includes the stable
substrings a handler error carries for the core to classify (the "Budget-stop sentinel",
"Upstream-killed sentinel" and "Usage-limit sentinel" of that `INTF-HANDLER` section): this module
emits the usage-limit one, `session ended on a usage limit or API outage`, in the error of an
unclaimed end, or of a dead session of any role, that died on a usage or spend limit or an API
outage (`INV-CCH-28`), and in the error of an unclaimed end (not a death) whose login expired
(`api-auth`); the wording is
the core's and is never reworded here.

Its pre-accept declines carry the optional `kind` and `detail` that `DEC-WIRE-1` adds to the decline
body, mapped by this module from its own reasons (`INV-CCH-37`), and it answers the optional
`validate` subcommand of the same decision (`INV-CCH-36`).

One reply field is this module's to fill in, and is stated here only to name where it comes from.
A dispatch that adopts a session an earlier offer launched (`INV-CCH-30`'s one exception) reports
that session's recorded launch time as the optional `startedAt` of its dispatch reply, as
`INTF-HANDLER` allows an adopting handler to (`DEC-EVENT-5`). A dispatch that launches its own
session, and an adopted session that recorded no launch time, reply with no `startedAt`.

## This module's own operator-facing surface

Beside the dispatch and source entry points above, this module exposes the following to an operator
and to the deployment. Each is fully defined by the invariant cited; none is declared to the core.

- **`validate`** — the optional generic subcommand of `DEC-WIRE-1`: a role object in, a list of
  problems out. It checks a role's `[role.config]` table strictly, its `sessionEnv` keys and that each
  referenced pool directory exists, and it runs no payload (`INV-CCH-36`).
- **The role table's `sessionEnv`** — a setting a ccpool-backed role's own `[role.config]`
  table carries: a string-to-string map the handler passes to a ccpool-backed session uninterpreted
  (`INV-CCH-33`). A command-backed role has no environment setting: its payload always starts from
  the base environment (`INV-CCH-32`). `validate` checks the table strictly.
- **The decline reasons and kinds** — the fixed, bounded reasons of the pre-accept busy declines
  (`at-capacity`, `usage-limit`, `capacity-unknown`, `pool-unreadable`, `low-disk`, `session-in-flight`,
  `command-busy`, `connector-unavailable`, `origin-unavailable`, `launch-failed` and the `skipped-*` reasons), each mapped to
  a kind (`INV-CCH-37`).
- **The `dispatch_start`, outcome and `dispatch_decline` event-log records** — what an accepted
  dispatch ran, written when its payload starts (`role`, `item_id`, `item_type`, then `argv`,
  `base_env_names` for a command-backed role, or `route` (`launched` or
  `adopted`), `session` and `session_env` for a ccpool-backed one, plus `model` and `effort` when
  the route is `launched`); how it ended, as exactly one
  outcome record after it, which is `dispatch_result` for a failure (`role`, `pool`, `bead`,
  `session`, `failure_signature`, `signature_evidence`; `INV-CCH-9`) and `dispatch_end` for every
  other end, success included (`role`, `item_id`, `item_type`, `outcome`, and `session` for a
  ccpool-backed role); and why a dispatch declined (`role`, `item_id`, `reason`, `decline_kind`,
  `session_env`, `evidence`, `failure_signature`) (`INV-CCH-35`).
- **The failure action and the request labels** — settings of a ccpool-backed role's `[role.config]`
  table. The failure action `on_failure` (`onFailure`) takes the values `unclaim`, `escalate`
  and `support-request`; the last files a support-request for the stop and blocks the bead on it
  (`INV-CCH-7`, `INV-CCH-46`). The former value `add-human` is rejected at load with a message
  naming `support-request`, and has no alias. The optional `request_labels` (`requestLabels`, default empty) is a list
  of plain label tokens, matching `^[A-Za-z0-9][A-Za-z0-9._:/@+-]*$` and never `escalated`, `human`
  or `attention`; the handler adds exactly those, plus the labels of the request's rung, to every
  request it files and nothing copied from the work bead. A token that breaks the rule is a load
  error that names the role and the token, so `validate` fails (`INV-CCH-36`).
- **The support-request records** — the event-log records `support_request_filed` (`role`, `bead`,
  `session`, `cause`, `rung`, `support_request`, `reused`, `repeat`), `support_request_degraded`
  (`role`, `bead`, `session`, `cause`, `reason`, and `unwithdrawn` when not empty) and
  `support_request_skipped` (`role`, `bead`, `session`, `cause`, `reason`), the `support_request` field
  of a dispatch's end record, and the request's metadata keys `kind`, `filed_by` (`pg-router-handler`),
  `stop_cause` (`budget-stop`, `session-died`, `session-timeout`, `needs-input-stall`, `unclaimed-end`,
  `pool-eviction`, `split-unsplittable`, `split-failed`) and `stop_session` (`INV-CCH-46`).
- **The environment of a payload** — the three item-context variables `PG_ROUTER_ROLE`,
  `PG_ROUTER_ITEM_ID` and `PG_ROUTER_ITEM_TYPE` the handler sets for every payload, and, for a
  command-backed role, the keep-list of the base environment (`INV-CCH-32`).

## Boundary crossings (this module is the initiator; named, not fully specified)

Per this set's floor, each backing tool's own internal behavior is out of extent — only what
crosses the line is named here, mirroring `packages/pa-monitor/docs/behavior/interfaces.md`'s
treatment of its own named boundaries (its `INTF-BRIDGE` — example only, not a citation).

- **`INTF-CCH-CCPOOL`** <!-- uuid: d1fc9c42-5d04-4df3-bfb1-a11cc97d668d --> — a ccpool-backed
  handler session's crossing into the `ccpool` CLI to start, observe, and reap an agent session.
  This module's `preShutdown` hook makes NO ccpool crossing: it answers at once (`INV-CCH-14`), and
  the session cleanup that once ran there runs on the janitor (`INV-CCH-41`) and on dispatch.
  **Counterparty:** `ccpool` (boundary; `packages/ccpool/docs/behavior` owns its
  internals). **Initiator:** this module. **Multiplicity:** one per ccpool-backed handler session
  for the per-dispatch crossing, plus one lease write per poll interval for as long as that
  dispatch runs and one role-scoped orphan reconcile per dispatch; none per daemon shutdown; and
  one janitor run per schedule interval (`INV-CCH-41`), which reconciles
  every pool and every ccpool role, plus at most one closed-bead reconcile in a dispatch that finds
  its pool full.
  A daemon shutdown MUST NOT close, purge or touch any session or worktree (`INV-CCH-14`); the
  passes that do (the janitor's closed-bead close, the orphan reconcile and the `purge_pending`
  retry) MUST spare every actively working session and leave its worktree untouched.
  Each dispatch launches a fresh session of its own; it waits on an existing session instead only
  when that session's turn for the same event is still in progress, it declines while any other
  attempt for the bead and role is in flight, it closes a leftover `starting` or `ready` session
  that no handler supervises before launching, and it never adopts a settled session
  (`INV-CCH-30`).
  When a dispatch reaches a terminal outcome, this module also closes (without purging) the one
  session it launched or absorbed, if it is settled and quiet (`INV-CCH-17`).
  Every launch of a ccpool-backed session passes the role's `sessionEnv`, the markers and the
  item-context variables, because the session tool keeps none of them (`INV-CCH-33`,
  `INV-CCH-38`); the agent it starts is whatever executable the pool names, which the session tool
  treats as opaque. A pre-ready failure of the launch is a decline (`INV-CCH-34`).
  While a dispatch runs, this module writes a supervision lease into the session's metadata
  (`INV-CCH-18`), never as a `ccpool` label. Before checking capacity, a dispatch also reconciles
  its own role's orphaned sessions in that role's pool: a session whose lease has expired is
  reclaimed (at once when its process is gone) or, if still live and working over its time budget, hard-stopped (`INV-CCH-18`).
  A dispatch of a role with worktree isolation also holds a shared per-bead worktree lock for its
  whole run. The janitor (`INV-CCH-41`), not the dispatch, reconciles closed-bead sessions, the default pool's stale
  sessions and the lock directory (`INV-CCH-14`, `INV-CCH-24`). A dispatch reconciles closed-bead
  sessions only when its pool is full, once, and then declines as always if no slot freed.
  A session in a per-bead linked worktree is torn down in two phases (`INV-CCH-20`): this module
  closes it without purging, removes the worktree and its anchor branch, and only then purges the
  record, so a removal interrupted midway leaves a record the next reconcile of the same pool
  retries (one per closed-bead reconcile) rather than a worktree
  no record leads to. While such a teardown is unfinished, the record is never absorbed
  (`INV-CCH-30`). This marking is a `ccpool` metadata write, never a `ccpool` label.
  The worktree removal itself is paced (`INV-CCH-20`): the tree is renamed into a `.trash` directory
  and deleted in batches with a pause between them, so a large checkout never produces one burst of
  filesystem events.
  A role configured to pre-fetch also runs `git` in the per-bead worktree before the session
  launches (`INV-CCH-21`): it resolves or fetches one commit from the configured remote, checks it
  out detached, and writes two files under an ignored directory of the worktree.
- **`INTF-CCH-BEADS`** <!-- uuid: 01dd79ce-ffbc-4234-9d6e-e7125561694f --> — this module's
  beads-backed source querying `bd` for events, and a handler session's completion policy writing
  a result back to `bd`. **Counterparty:** `bd` (boundary). **Initiator:** this module.
  **Multiplicity:** one query surface plus one write path per handler session that closes a bead.
  A code-written stop (`INV-CCH-46`) adds to the write path: the write path then creates a bead (a
  support-request, with its metadata and labels) and a blocking edge from the stopped bead to it, in one
  call, reads both back, and only then releases the claim. It also reads the tracker's registered types
  and the stopped bead's blockers. A bead is never labeled `escalated`, `human` or `attention` by this
  path in normal operation.

None of these two crossings is declared to pg-router's core in any form — per the boundary
principle pg-router's own README states, a `command`-backed handler session's argv is a
pass-through the core never reads, and these two are exactly the concrete tools that pass-through
may resolve to once configured. `INTF-CCH-CCPOOL`/`INTF-CCH-BEADS` are this
module's own decision, not the core's, and adding a third backing tool never touches
`packages/pg-router`.
