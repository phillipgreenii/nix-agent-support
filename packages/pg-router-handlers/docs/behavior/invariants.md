# Invariants — pg-router-ccpool-handler

Rules this module's implementation MUST hold (see [README](README.md)'s Realization gaps for the
residual the build has not yet caught up to). A rule pg-router's own core
already states (event shape, at-least-once delivery, the offer/decline machinery) is not restated
here — see `packages/pg-router/docs/behavior/invariants.md`. These are the rules specific to this
module as an **implementer** of `INTF-HANDLER`/`INTF-SOURCE`.

- **`INV-CCH-1`** — this module's Go module MUST import `packages/pg-router` (its wire schemas and
  the `conformance` package, the suite `INV-INTF-2` requires of every implementer) and
  `packages/pg-router` MUST NOT import this module back. The dependency
  is one-way (`phillipgreenii-nix-agent-support` ADR 0065's "New module" decision); a reverse
  import would put concrete participant behavior back inside the generic core it was extracted
  out of, against `GOAL-MIN-1`.
- **`INV-CCH-2`** <!-- uuid: af2237aa-da29-47c2-922e-95a3c7cea2c9 --> — a handler session MUST tolerate a duplicate event and MUST support the
  deferred-ack reply form, matching `INTF-HANDLER`'s obligations on every implementer; this module
  states no exception of its own. The core's own de-duplication by event id (`INV-EVT-3`) is bounded
  by its retention and does not lift the obligation. Tolerating a duplicate never means adopting a finished session:
  only the same event's turn still in progress is absorbed, and every other dispatch either runs
  in a fresh session of its own or, while another attempt is in flight, declines (`INV-CCH-30`). A command-backed role
  likewise declines a redelivered event while an earlier run of it is alive (`INV-CMA-11`).
- **`INV-CCH-3`** — a handler session's post-accept outcome (`retryable`, `resource-limit`,
  `critical`) MUST be surfaced only on this module's own logs/metrics or turned into a new event —
  never reported back to the core as anything but the opaque completion-outcome string
  `INTF-HANDLER` already grants (`packages/pg-router/docs/behavior/interfaces.md`'s `INTF-HANDLER`
  section, "A handler's run status is not part of this contract").
- **`INV-CCH-4`** — this module's own coverage-thresholds file
  (`packages/pg-router-handlers/tests/coverage-thresholds.txt`) is never merged with, or copied
  into, `packages/pg-router/tests/coverage-thresholds.txt`. The module boundary is also the
  coverage-gate boundary: a bar activated on one side never silently moves the other side's ratchet
  (`phillipgreenii-nix-agent-support` ADR 0065's "New module" decision).
- **`INV-CCH-5`** — this module MUST NOT name a concrete backing tool (`ccpool`, `bd`, or
  any operator-configured command) anywhere in `packages/pg-router`'s own contract surface (its
  `--help` text, config schema, or wire messages). Naming a backing tool is this module's own
  business, per the Floor stated in both this set's and pg-router's own `## Scope`.
- **`INV-CCH-6`** <!-- uuid: e610349b-f6eb-4273-a87a-952bf2821108 --> — a handler MUST query pool capacity before preparing isolation or
  launching a session and MUST NOT launch when the pool reports no free slot or cannot be
  read; capacity is the handler's own to enforce (`INV-CONC-1`). It signals this ONLY through the
  transport's pre-accept busy decline (`conformance.ExitBusy`, exit `9` on the default CLI
  transport of `DEC-WIRE-1`), so the core re-offers the event with backoff, at one cadence
  whatever the decline reason (`INV-FAIL-1`); it mutates no bead
  and creates no worktree. This is consistent with `INV-CCH-3`: busy is a pre-accept signal,
  not a post-accept outcome. A pool that reports its account usage window at its limit
  (`packages/ccpool/docs/behavior · INV-POOL-4`) has no free slot by construction, so it takes this
  same path under the same decline reason, and a launch that ccpool refuses for that reason after
  the capacity read is the same decline: the handler MUST NOT stamp or escalate the bead for it.
  - **A command-backed role.** A command-backed role whose configured argv exits `9` is the same
    signal: the handler MUST report it as the pre-accept busy decline (reason `command-busy`, kind
    `busy`, `INV-CCH-37`), not as a handler failure, and MUST NOT carry the command's stderr into
    that decline. The mapping is unconditional: the handler cannot tell which layer of the argv
    ended with `9`, so a prefix tool in the argv that exits `9` reads as `command-busy` too, a risk
    this module accepts (`INV-CCH-34`).
- **`INV-CCH-7`** — when a session ends before its bead completes, the handler MUST read
  ccpool's recorded close reason. An external close (`idle_ttl`, `cap_eviction`, `operator`)
  MUST release the bead (status open, assignee cleared) with a comment naming the reason,
  regardless of the role's `on_failure`. The second consecutive external close of the same bead is a
  code-written stop with the cause `pool-eviction` (`INV-CCH-46`): the handler MUST file a
  support-request on the `escalated` rung and block the bead on it instead of adding `human`, and the
  strike (the `pool-evicted` label) MUST be decided BEFORE the release: it is written before the
  request is created and stays whatever the filing outcome. The release follows the verified edge,
  and on the stop that files, the release comment is not written (the request carries it); the first
  close still writes it. Only an unexplained death, or a close the
  handler itself requested (`handler`), applies `on_failure`. That death also MUST release the
  claim (status open, assignee cleared) whichever `on_failure` the role has, in the SAME single
  update that applies it (so the degraded-mode `human` write releases in one write), and the dispatch
  MUST report the unclaim verb (alongside the escalation verb for that write): a bead is never
  left `in_progress` under a session that no longer exists. That death is a code-written stop with the
  cause `session-died` (`INV-CCH-46`) when the role's `on_failure` is `support-request`: the handler files the
  request on the `escalated` rung, verifies the blocking edge and only then releases the claim with the
  guarded update below, writing neither `escalated`, `human` nor `attention` on the bead. Under the other
  `on_failure` values, and in degraded mode, the labels are written as before and the `human` label policy
  is unchanged.
  Bead `pg2-0fsuu`. Every write that parks a bead as `human` this way (this death in degraded mode,
  and the second consecutive stall of `INV-CCH-29`) MUST first write one park comment on the bead
  through the same bd runner: the trigger (with the close reason and exit facts the handler holds,
  or the stall bound), the session and role, the bead's drain worktree and branch with whether it
  has commits ahead of the primary branch (discovery is best effort and bounded; it MUST NOT block
  or fail the park), and a statement that no person-question was identified, so the bead is
  resume-or-land work and not a decision. A failed comment write MUST NOT stop the label-and-release
  update. When the stop files a support-request, that content is the evidence requirement of
  `INV-CCH-46` and goes into the request's body (the session's facts and the work's facts, with the
  commit subjects and changed files), so the park comment is not written on the filing stop; it is still
  written in degraded mode. Bead `pg2-78mxs`. The death release MUST be guarded by the claim it observed
  (`--if-assignee <observed holder> --if-status in_progress`), because the dead session usually held
  the claim under another actor and bd's claim guard refuses an unguarded cross-actor release; it
  MUST NOT be a bare `bd reclaim` (a lapsed lease does not prove the session is gone). A release that
  fails (including a guard that went stale because the claim changed hands) MUST NOT be discarded: it
  MUST be logged, MUST be counted as one `death_release_failed` eventlog record, and the dispatch MUST
  report no unclaim/escalation verb for it. Bead `pg2-qyc3h`. A claim release of any kind (the
  death release above, the `on_failure` unclaim, the stall and hand-up releases) MUST read the
  bead first and MUST NOT write to a bead found closed: the release writes status open, which would
  reopen a bead another agent closed after the dispatch and lose its close reason. A closed bead is a
  skipped release, not a failed one.
- **`INV-CCH-8`** — when preparing per-bead isolation (leasing the checkout from pg-gwm) is refused
  because the filesystem has run out of room, the handler MUST NOT treat it as a failure of that bead — a full
  disk is a transient, system-wide condition that would hit whichever bead happened to dispatch
  next, not a defect in the one that hit it first. It MUST signal this ONLY through the
  transport's pre-accept busy decline (`conformance.ExitBusy`, reason `low-disk`, kind `fault`,
  `INV-CCH-37`), mutating no bead, so the core simply re-offers the event later with backoff. This
  is consistent with `INV-CCH-3`/`INV-CCH-6`: a system-wide resource shortage is a pre-accept
  signal, not a post-accept or per-bead outcome.
  - **Free-space floor.** The handler no longer measures free space or creates worktrees itself:
    pg-gwm owns the disk floor for the checkouts it leases, and its low-disk refusal takes the
    decline above. The `minFreeBytes` setting is retained only so existing configurations still
    load. A role with worktree isolation dispatched with no pg-gwm client configured MUST fail the
    dispatch as an accepted failure (see the next bullet) and MUST create no directory.
    The handler has no worktree-directory setting any more, and the janitor no longer counts or
    sizes worktrees: the `worktree_dir` configuration key, the `PG_ROUTER_WORKTREE_DIR`
    variable, the `reclaim-interrupted` subcommand and the `ccpool_worktree_*` gauges are gone. A
    configuration that still sets the `[pool].worktree_dir` key MUST be rejected at load (an
    unknown `[pool]` key is never silently ignored), and the variable is ignored.
  - **Any other isolation failure.** A non-low-disk failure to prepare per-bead isolation (a
    per-bead worktree defect, before any session exists) is NOT a decline. It is an accepted failure
    (exit `1`) that adds no label to the bead and sets no `human`, and it counts as unsuccessful in
    the role's progress (`INV-OBS-3`). The pre-ready decline of `INV-CCH-34` does not cover it.
- **`INV-CCH-9`** <!-- uuid: 07323b67-c77c-417c-8f24-684ca5eabaa9 --> — whenever this module records why a handler session failed, or why a check
  it runs before launching one failed, it MUST name the cause as exactly one failure signature
  from a closed set: `git-auth`, `git-network`, `mount-or-path`, `budget`, `index-lock`,
  `api-transient`, `api-rate-limit`, `api-auth`, `context-limit`, `session-errored`,
  `session-idle`, `session-gone`, `permission-denied`, `needs-person`, `transient`, `launch-failed`, or `unknown`.
  `permission-denied`, `needs-person` and `transient` are a worker's own stated reason for a hand-back, never the product
  of an error-text rule (`INV-CCH-43`). It MUST NOT use a free-form or empty label. The
  signature MUST come from one classification that every caller in this module shares, applied in a fixed precedence order,
  so two callers never label the same failure text differently. Text that matches no rule is
  `unknown`. That includes text that shows success even though the process exited non-zero, and
  a word such as "oauth" in unrelated prose. Any evidence recorded beside the signature MUST be
  the matched context with credentials masked (URL userinfo, bearer tokens, provider-prefixed
  tokens, long hex/base64 runs, private-key blocks). The masking MUST happen BEFORE the evidence
  is cut to at most 300 characters, so a credential that straddles the cut cannot leave a
  fragment behind. The raw failure text MUST never be logged or returned. Naming a cause is a
  judgment about the work, not an observed session fact, so this classification lives on the
  handler side and never in ccpool (`phillipgreenii-nix-agent-support` ADR 0015's "Decision").
  - **Dispatch result.** `dispatch_result` is the FAILURE outcome record of `INV-CCH-35`: it is
    written for a failure only, never for a success (the success outcome is that invariant's
    `dispatch_end`), so every row of it carries a `failure_signature`. When a dispatched session
    fails, exits without completing its bead, or is hard-stopped by the budget watchdog, the handler
    MUST record one `dispatch_result` event-log
    entry (and a log line) carrying `failure_signature`, `signature_evidence` (redacted, at most
    300 characters, and never empty for a dispatched session), `role`, `pool`, `bead`, and
    `session`. The signature MUST be classified from the last 64 KB of the session transcript
    (its `tool_result` and text content, with a truncated first line dropped) together with the
    ccpool session facts last observed for the session (its state, whether it was live, whether
    it was still listed, and its close reason), and MUST be captured BEFORE any step that closes
    or purges the session, because teardown can make the transcript unreadable. An empty or
    unreadable transcript path is classified on the session facts alone. A transcript match
    always outranks the session facts: `api-transient` (a 5xx or `529 Overloaded` API error, a
    dropped socket or idle stream), `api-rate-limit`, `api-auth`, and `context-limit` name an
    error Claude Code wrote into the transcript. When no transcript text explains the exit, the
    facts decide: `session-errored` (state `errored`), `session-idle` (the turn ended and the
    bead is not complete), `session-gone` (the pane is dead or the row vanished). When the
    signature is `unknown` or one of the `session-*` signatures, the evidence MUST be the
    session facts followed by the last three non-empty transcript lines, so it is never empty.
    `api-rate-limit` covers every wording of an account limit Claude Code writes, including the
    spend-limit status line (`You've hit your individual spend limit`, with a straight or curly
    apostrophe, or `You have hit your individual spend limit`) as well as `You've hit your limit`
    and a 429; a session that errored for any other reason stays `session-errored`.
  - **Unclaimed end.** The `unclaimed_end` event-log record of `INV-CCH-28` MUST carry the same
    `failure_signature` and `signature_evidence`, classified by this same shared classification and
    captured before the session is closed or purged. It keeps its kind and its other fields, and an
    unclaimed end still writes NO `dispatch_result` record; its one outcome record is the
    `dispatch_end` of `INV-CCH-35` with outcome `unclaimed-end`.
    ccpool reports no process exit status or signal (`ADR 0015`: observed state only), so none is
    recorded. `budget` MUST be set only for a watchdog hard stop and reuses its `limit`, `used`,
    and `cap` fields; there MUST be no second budget
    counter. The raw transcript MUST never be logged. There is no new metric or store: "first
    seen" and "how often" are answered from the event log's own timestamps (see
    `docs/runbooks/dispatched-session-failure-signatures.md` in the repo root).
  - **Launch-failed.** `launch-failed` names the pre-ready decline of `INV-CCH-34`: the session
    never became ready, because the launch through the session tool failed or timed out, the
    session's own payload failed in its pane, or the agent died or stalled before ready. It is decided
    by the point of failure, never by matching text, and it outranks every other signature, because
    nothing a session did can explain an end that happened before the session was ready. An end after
    the session was ready is classified as before. The evidence MUST be the redacted, bounded tail the
    failed launch returned (the dead pane's exit status or signal and its output tail, or on a timeout
    the pane's tail), never empty (an unreadable or empty source is stated in words). It rides on the
    `dispatch_decline` record of `INV-CCH-35` as the decline's `detail` and evidence, not on a
    `dispatch_result`, because no dispatch was accepted.
- **`INV-CCH-10`** <!-- uuid: b9cc174c-4c9f-43e0-bc9a-8d36fadbd36e --> — before accepting a dispatch, the handler MUST decline it when the git
  origin the dispatch needs is unavailable, and MUST NOT decline a dispatch for any other
  reason of origin state. Availability is per origin, keyed by a normalized repo key
  `<host>/<org>/<repo>`; a dispatch whose repo root is not a watched origin's repo root has no
  origin and MUST NEVER be gated, and a gated origin MUST NOT decline a dispatch into a different
  origin. The decline is the transport's pre-accept busy decline (`conformance.ExitBusy`) with the
  fixed reason `origin-unavailable`, kind `neutral` (`INV-CCH-37`): it MUST mutate no bead, make no beads or
  ccpool call and set no `human`, and the core re-offers the event as for `INV-CCH-6`/`INV-CCH-8`. The origin key MUST appear only in the handler's own log and event
  records, never in the reason, so the reason stays a bounded label. The gate lives here, at the
  handler boundary, because only the handler knows which repo a dispatch runs in; the core's
  global gate over its fixed named set (`INV-LIFE-2`) is not changed by it.
  - Alongside its own probe, the handler MUST ask pg-origin-guard's Check (the certificate-and-presence
    answer for the repo's realm, exit 3 of `pg-origin-guard check`; it never uses the network) before accepting a dispatch that has a repo
    root, and a refused or unavailable answer MUST decline with the same `origin-unavailable` reason.
    A fault of the check itself (any other exit code or a timeout, not "unavailable") MUST fail open: the dispatch
    proceeds and the fault is logged. The review pre-fetch MUST ask the same check before its network
    fetch and, when the answer is unavailable, MUST skip the fetch and record a distinct outcome
    (`origin-unavailable`, not a failed fetch); the session then does those steps itself.
  - The probe MUST check that the repo root exists and holds a git checkout, then MUST ask the
    origin for its HEAD under a hard timeout, in the same hermetic git environment every other git
    child of this module gets (repository-naming variables dropped; credential delivery such as
    the ssh agent socket kept) with terminal prompts disabled. It MUST name the outcome as one of
    `ok`, `mount-missing`, `auth-unavailable`, `network`, `timeout`, or `unknown`, deriving all but
    `ok`, `timeout`, and a missing repo root from the shared failure-signature classification of
    `INV-CCH-9` rather than any table of its own. Anything it records or logs about a failure MUST
    be that classifier's redacted output; raw probe output MUST NOT be logged or persisted.
  - **Session-reported hold.** The handler's probe runs in the handler's own environment and a
    dispatched session in another (its tmux server's), so an ok probe proves nothing about whether a
    session can authenticate. A dispatch of a `ccpool` role whose hand-back or session death carries the
    `git-auth` signature (`INV-CCH-9`, `INV-CCH-43`) is therefore itself an authoritative report, and the
    handler MUST gate the origin that dispatch ran against by that report alone: it MUST record a hold of
    30 minutes, and each further `git-auth` report MUST double the next hold up to a cap of 4 hours (the
    level survives a hold's expiry, so a `git-auth` report after expiry doubles). While a hold is in
    force the gate MUST decline with the same `origin-unavailable` reason and MUST NOT run, or be lifted
    by, the handler's own probe: the first ok probe MUST NOT clear a hold. A dispatch that ends
    without a `git-auth` signature (a close, or a hand-back or death with any other signature) MUST clear
    the hold and reset its level; a dispatch that was interrupted, superseded or left to a peer MUST NOT. An operator MUST
    be able to lift a hold by hand (`origin clear-hold <key>`), and `origin status` MUST list each hold
    with its level, expiry and redacted evidence. The per-origin kill switch below outranks a hold. A
    claimed worker that dies on `git-auth` MUST be released with no `human` and no `escalated`, like the
    hand-back of `INV-CCH-43`. The existing `pg-router-origin-unavailable` alert covers a hold because it
    keys on the decline reason.
  - An origin MUST be gated only after K consecutive failed probes (default 2), so one transient
    failure does not gate; the first ok probe MUST clear a probe-gated origin (a session-reported hold above
    is not probe-gated and is not cleared by it). A result MAY be reused for a TTL
    (default 60 seconds), except that a result showing fewer than K consecutive failures MUST NOT
    be reused, so a confirming probe is not delayed. While gated, each dispatch attempt MUST
    re-probe subject to the TTL, so recovery is noticed without a timer.
  - An operator MUST be able to list watched origins with their class, since, and last error, and
    to switch a single origin's probe off (a kill switch under which the probe is a no-op and the
    origin never declines). An operator MUST NOT be offered a hand-set "pause this origin": the
    automatic clear would fight it, and the existing global pg-router pause is the tool for that.
    (`origin clear-hold` lifts a session-reported hold; it does not pause an origin, it undoes a hold the handler set.)
  - **Trade-off.** A declined event is re-offered only until it expires (`INV-EVT-4`). An outage
    longer than the event lifetime therefore lets events expire. That is accepted: events
    re-derive from their source on discovery once the origin returns.
  - **Telemetry.** The handler has no metrics emitter. The decline reaches
    `pg_router_failures{class=declined,reason=origin-unavailable}` through the core's existing
    handling of a busy decline's reason. Gated and cleared transitions are structured log and
    event-log records carrying the origin key, class, duration, and redacted stderr tail; a hold and
    its reset are the `origin_held` and `origin_hold_reset` records of the same origin event log
    (`origin-events.jsonl`). An alert on them is separate work.
  - **Ruling (Phillip, 2026-11-09, verbatim).** "if pg-router sessions are not able to authenticate, they
    should report back that they are not available. ie, this should be considered a resource not
    available situation ... to keep trying causes other problems. when i returned to the computer, i had
    hundreds of tabs open trying to authenticate. that should not happen." The session-reported hold is
    that ruling's realization; its timing (30 minutes doubling to a 4-hour cap, `clear-hold` as the manual
    override) is the operator's answer of 2026-12-16 below.
- **`INV-CCH-11`** — when the budget watchdog hard-stops a session it owns the terminal outcome
  of (it won the single-terminal claim against the bead-poll), the handler MUST record that stop
  on the bead BEFORE returning it to the pool, and MUST NOT change any budget. The record is one
  label `budget-stop:<session-id>` per stopped session; the per-bead count is the number of
  DISTINCT such labels, so writing the same session id again is a no-op and two racing writers
  cannot lose an increment. It is written through the same bd runner (and tracker) the handler
  already uses for that bead. On any bd failure the handler MUST log it and fall back to today's
  plain unclaim (the safe direction). Each recorded stop adds the bead comment
  `budget stop <n> of <threshold> (session <id>)` and the `hard_stop` event-log record gains
  `budget_stops=<n>`. The record is cleared only when the bead is CLOSED; a reopened bead keeps
  its history. The threshold is the role setting `budget_stop_escalate_after` (default 3, `0`
  disables all of the above). This invariant only counts; acting on the count is `INV-CCH-12`. The labels and the count stay on the work bead
  as counters when a support-request is filed for the stop (`INV-CCH-46`); filing neither clears nor
  rewrites them.
  The handler has no metrics emitter, so it emits no metric for this. A hard stop MUST NOT reset or
  clean a worktree that `pg-gwm` manages (`INV-CCH-15`): only `pg-gwm` cleans up a leased worktree,
  because it preserves unsaved work. A hard stop MAY reset and clean a worktree with no lease.
- **`INV-CCH-12`** — when a hard stop (any budget limit: time, tokens or cost) brings a bead's
  recorded stop count (`INV-CCH-11`) to the threshold or above, the handler MUST file a
  support-request for the stop (`INV-CCH-46`, cause `budget-stop`, kind `fault`) and block the work
  bead on it, and MUST verify that blocking edge BEFORE the unclaim (operator ruling, Phillip,
  2026-10-14: "a session which fails due to time should immediatly go to escalated", which the
  request's starting rung keeps): (a) a bead dispatched to a triage role (role name containing
  `triage`) is the one case whose request starts on the operator rung, carrying `human` and
  `attention` (the strict operator pair; vocabulary in nix-agent-support
  `docs/guides/bead-label-vocabulary.md`), because a triager MUST NOT escalate its own bead back to
  itself; when the bead carries `needs-split-review`, that label is removed LAST, after the verified
  edge. (b) Every other bead, whatever its role (implementation, `review`, already `was-split` or a
  `split-from:*` child), gets a request on the `escalated` rung, and its body carries the
  split-eligibility note for `review`, `was-split` and `split-from:*` beads: the bead MUST NOT be
  sent to split review. The exceptions of `INV-CCH-46` hold: a dispatched support-request is handed up one
  rung and nothing is filed, and a work bead that already carries `escalated` or a human label takes
  the label write it took before and files nothing. The handler no longer writes `needs-split-review`
  itself: sending an escalated bead to split review is the escalation triager's decision. The claim is
  still released (status open, assignee cleared) once the edge is verified: the blocking edge, not a
  label, keeps the bead out of the pool, because a ready query lists no bead with an open blocker. The
  deployment's discovery queries for roles that can hit a budget stop still exclude `escalated` as well
  as `human` (the drain, worker, feedback and review queries do), now to cover a bead in degraded mode and
  one not yet converted, and the handler still force-excludes `needs-split-review` from every
  beads-ready discovery it runs, whatever the query config says. The threshold comment rules: below the
  threshold the stop comments are written as before; on the stop that files they are not (the request
  carries them), and the `budget-stop:<session>` label is written on every stop. The hard-stop
  event-log record gains `escalation=<escalated|human>`, which now names the request's rung, and a
  `budget_escalation` record carries role, pool, outcome, reason, `budget_stops`, `threshold`, and the
  request's id and rung when one was filed or handed up. The count is never reset, so the next stop
  after a response finds a counted earlier response and files a request on the operator rung
  (`INV-CCH-46`, repeats); a reopened bead likewise keeps its history. A bead found closed at
  escalation time gets no write and is NOT unclaimed (that would reopen it). A failed filing takes
  degraded mode (`INV-CCH-46`): the label write of the previous behavior, then the plain unclaim. Threshold
  `0` disables escalation (and counting).
  Budgets are never changed. The handler has no metrics emitter, so
  `pg_router_budget_escalations_total` is NOT emitted; the event log and bead comments are the
  record until a metric transport exists.
- **`INV-CCH-13`** — the split-triage role (bead pg2-47rsh) works a bead labelled
  `needs-split-review` (`INV-CCH-12`) and MUST record exactly one outcome through the handler's own
  `split` subcommand, never by hand-built `bd` calls. Its completion is `close-or-split-triage`: the
  dispatch is done when the bead is closed or the `needs-split-review` label is gone (a hand-back
  and a new comment are NOT outcomes). (a) `split apply <id>` (JSON plan on stdin, or in a file named by a trailing `--file <path>`; at least 2
  children, each with title, description and acceptance criteria) creates each child labelled with
  the parent's labels MINUS every `budget-stop:*`, `needs-split-review`, `was-split`, `human`,
  `escalated` and `split-from:*` label PLUS `split-from:<id>` (so a child inherits no stop count),
  wires the parent BLOCKED-BY each child (`bd dep add <parent> <child>`, blocked id first, default
  `blocks` type) and verifies the edges with `bd dep list <parent>`, adds `was-split`, comments the
  decomposition, releases a held claim (status open + assignee cleared in one update), and removes
  `needs-split-review` LAST. It refuses a closed, `was-split` or `split-from:*` parent, writing
  nothing. (b) `split unsplittable <id>` (reason on stdin or `--file`) hands the bead to the operator: it files a support-request of the cause `split-unsplittable` (kind `question`, operator
  rung, `INV-CCH-46`) whose body carries the reason, which MUST be self-contained, and the stop history, blocks the bead on it, verifies
  the edge, releases a held claim, and removes `needs-split-review` last (after the read-back; with no claim held the release is
  skipped and the removal still comes last). The outcome comment is not written on the stop that files. In degraded mode
  one update adds `human` and `attention` and removes `escalated`, with the comment as before. If a split fails
  after children exist, the parent fails safe rather than being retried: a support-request of the cause `split-failed` (kind `fault`, operator rung)
  naming the error and each created child, with the same ordering (claim released, `needs-split-review` removed last), and in degraded
  mode `human` + `attention` with the label removed and the claim released. The label is still removed last. A triage session that hits its own budget is the one stop whose request starts on the operator rung by `INV-CCH-12`
  and, additionally, has `needs-split-review` removed (last); it never re-enters the split path. The one
  exception to "only the `split` subcommand" (operator ruling, Phillip, 2026-11-03) is a docket-wide
  SCOPE pattern: the reference prompt has the role file ONE reconcile bead per docket with `bd create`
  (a bead telling a drain agent to run `plan-decompose` mode `reconcile`), comment its id on the
  escalated packets and block them on it, then either split as above or just remove
  `needs-split-review`; no new label, role or `plan-decompose` access exists for it. No part
  of this role changes any budget. All bead text reaches `bd` as discrete argv elements from stdin
  or that file, never via a shell. The reference prompt MUST pass a JSON plan as a file (the session
  writes it with its file-write tool): a Bash command whose heredoc body holds a brace followed by a
  double quote is refused by the permission mode a pool session runs in, so a JSON heredoc never runs
  and the bead stays parked (recorded as `session-idle`). The reference prompt is `docs/roles/split-triager-prompt.txt`; where it reads the `stuck:` comment it also reads the work bead's closed support-requests with `support-request list --bead ID --status closed --json --bd-dir <tracker root>` (a `fault`'s body gives the evidence and branch, its response the proposed seam), and a child of a split gets no edge to the request; the
  role, its discovery query (`ready --label needs-split-review --exclude-label human`) and the
  `allowedTools` grant for the `split` subcommand are wired in the deployment config. The role
  opts in to the `split-triage` dispatch precheck of `INV-CCH-22`, so a moot or
  human-labelled bead launches no session.
- **`INV-CCH-14`** <!-- uuid: 9f2a7d86-926a-41ac-8c26-851e459c40b0 --> — when the daemon shuts down (this module's `preShutdown` hook), the handler
  MUST answer at once and MUST NOT list, close, purge or reconcile any session, look up any bead,
  remove any worktree or anchor branch, or start any process: a shutdown leaves every session,
  worktree and anchor branch exactly as it found them. The hook used to run a global sweep, which
  was the largest fixed cost of a stop with nothing in flight and spent the shutdown budget; its
  passes (the `purge_pending` retry, the closed-bead close, the orphan reconcile) run in the janitor
  (`INV-CCH-41`) and on dispatch instead, and nothing about a session is lost by deferring them to
  the next run. The rules that spared a session at shutdown now govern those passes, which MUST
  hold them: a session that is actively working (`starting`, `ready`, `working`) is never closed,
  its worktree and anchor branch are untouched, even if its bead has already closed (operator
  ruling, Phillip, 2026-09-30: "spare working sessions entirely"); a closed-bead close applies only
  to a session whose turn has ended (`idle`, or `needs_input` with its bead already closed), and a
  `needs_input` session whose bead is still open, or whose bead status cannot be determined, is
  preserved so a person can still attach; a closed session's worktree is a `pg-gwm` lease named
  `<role>/<bead>`, which the teardown MUST release by that name (and expire when `pg-gwm` reports
  the tree dirty) and MUST NOT remove with `git worktree remove`: each role holds its own
  worktree, so no peer session shares it and no live-process check applies. Only a session whose
  row carries a lease id is torn down this way; a session without one (a `none`, `path`,
  `workforest` or `bead-worktree` session, or one in flight when leasing was introduced) owns no
  worktree the handler may remove, so its record is purged in one step and its working directory is
  left alone. The `pg-router/<bead>` anchor branch is then deleted only
  when no worktree holds it and it has no commit the canonical clone's HEAD lacks. A release that
  fails leaves the two-phase purge pending (`INV-CCH-20`) to retry; a lease that is not found,
  lost or already released counts as released; and a session whose supervision lease (`INV-CCH-18`) has not expired is left to
  its handler, because a dispatch of a ccpool-backed role outlives a daemon restart (see below).
  A session mid-launch is protected by its state, not by a lease: it is `starting` from the moment
  its row is created (and a resumed one is flipped to `starting` before it launches), `ready` once
  launched.
  - **What bounds a spared session after the daemon exits.** Sparing leaves a deliberate, bounded
    leak. (a) The closed-bead reconcile purges it, worktree included, once its turn has ended
    (`idle` or `needs_input`) and its bead is closed. It runs in the janitor (`INV-CCH-41`), once
    per pool per run, and in a dispatch that finds its pool full (capacity pressure,
    `INV-CCH-41`); it no longer runs before every dispatch. A daemon shutdown does not run it.
    This is the only bound for a session parked in `needs_input` with an open bead, which
    waits for a person by design (a drain session, supervised, is also bounded by `INV-CCH-29`). (b) `ccpool`'s own reaper closes any live session that is not in
    `needs_input` once its last activity is older than `idle_ttl`, and evicts `idle`/`errored`
    sessions over `max_sessions` (never `starting`/`ready`/`working`); both stamp a close reason
    (`phillipgreenii-nix-agent-support` ADR 0072). (c) Spared sessions still count toward
    `max_sessions`, so `INV-CCH-6` stops the next daemon from launching past the cap while they
    run. (d) A daemon restart MUST NOT kill the dispatch of a ccpool-backed role: the daemon does
    not cancel it and does not wait for it, so the handler keeps supervising its session (and
    refreshing the lease) across the restart. The unsettled offer is re-offered by the next
    daemon. While the session's turn is still in progress, that redelivered dispatch absorbs the
    session (`INV-EVT-2`, `INV-CCH-2`, `INV-CCH-30`) rather than launching a second one; two
    handlers then watch one session, both finish idempotently, and the daemon that is running
    accounts the outcome once. What a redelivered dispatch does in every other case, including a
    session whose turn has already ended, is `INV-CCH-30`'s rule. A handler whose
    daemon is gone cannot deliver its reply; that is not a failure, and it MUST exit normally.
    Only if a handler dies anyway (a crash, a kill) does its lease expire, and the next dispatch
    of the same role, or the janitor, reclaims the session: an idle one is closed and its bead claim released, a
    working one has its time budget enforced from its launch time. Until then the session runs
    unsupervised. (e) A worktree left with no session row at all
    is reclaimed by `pg-gwm` once its lease expires (`INV-GWM-23`).
- **`INV-CCH-15`** — a worktree-isolation dispatch MUST lease its worktree from `pg-gwm` under
  the name `<role>/<bead>` (each role holds its own worktree, so no worktree is shared between
  roles and there is no peer-sharing rule and no live-process check), and when the session
  reaches a terminal outcome the handler MUST end that lease instead of removing the directory:
  it releases the lease, and expires it when `pg-gwm` reports the tree dirty. The settled session
  is closed (`INV-CCH-17`) before the lease is ended. A session that is still live when the
  dispatch returns (parked) MUST keep its lease, renewed for the parked TTL and never shortened
  to the working lease TTL. A lease that is not found, lost or already released is already over.
  The refusal of a lease call maps to an outcome, and each refusal MUST write an `events` row
  carrying the error name, its hint and the holder (the handler adds no counter of its own):
  - `max-reached` and `busy` are a capacity decline (`busy` includes `pg-gwm` refusing a new
    creation because its limit of concurrent creations is reached), and `branch-in-use` is a busy
    decline that names the holder;
  - a lease call that times out is a capacity decline too, never a handler error: `pg-gwm` stops
    the call and keeps the worktree record under the lease name, so the next attempt finds it by
    name. The lease call (and only it) is bounded by the role's `LeaseTimeout`, default 10
    minutes: the monorepo pool's measured creation took a mean of 92.3 seconds
    (1845.5 s / 20 creates, 2026-12-01, host load average 58) and under load longer than the
    two minutes that still bound the short verbs `renew`, `release` and `expire`. The
    `events` row carries the timeout;
  - a lease that pg-gwm grants (or renews) for a worktree whose directory does not exist is a
    capacity decline too, never a handler error: the handler checks the path after the lease call,
    asks pg-gwm to expire the lease (and carries on when that is refused, for example as still
    being prepared), and declines; pg-gwm retires the abandoned record (`INV-GWM-7`,
    `INV-GWM-30`), so the next attempt is leased a fresh slot and nothing pages or repeats;
  - `low-disk` is an `ErrLowDisk` decline;
  - `name-held` is an internal error;
  - `ref-unresolvable`, `broken` (pg-gwm's own refusal) and any other refusal are a dispatch failure, which runs the
    role's `onDispatchFail` action.
- **`INV-CCH-16`** — when a ccpool-backed handler session runs under `permissionMode=dontAsk`, the
  prompt the handler sends it MUST carry, ahead of the role's task text, a code-owned notice (not
  editable through any role's prompt file) that writes to the agent runtime's protected paths --
  the `.claude/` directory, except `.claude/worktrees` -- are denied automatically in that mode and
  cannot be granted by any allow-list entry. The notice MUST instruct the session that, if the task
  requires such a write, it MUST NOT attempt or retry the write, MUST stop at once, and MUST hand
  the task back through the role's normal hand-back path stating the reason and carrying the exact
  intended change (unified diff, or full content for a new file). The notice MUST NOT be sent when
  the session runs under any other permission mode. This invariant does not choose the permission
  mode; that remains a deployment decision.
- **`INV-CCH-17`** <!-- uuid: 63bd1585-4262-45c5-b8fe-46f1ffa22d7d --> — once a dispatch reaches a terminal outcome (success, an applied failure
  action, or a budget stop), the handler MUST close, without purging, the settled session it
  launched or absorbed, so a finished session does not hold a counted slot of the pool until
  `ccpool`'s idle timeout. The close applies to that session only, never to another row, and only
  when ALL of the following hold at the moment of closing: the session is quiet (neither it nor
  its Agent-tool subagents have written for the quiet window; for every isolation type, not only
  worktrees); a fresh read shows the row present, not yet closed by anyone, and `idle` or
  `errored`. A `needs_input` session (`phillipgreenii-nix-agent-support` ADR 0037), a session still starting, ready or working, a session already closed (the budget-stop
  watchdog, an external idle-timeout, eviction or operator close), and any dispatch ended by daemon
  shutdown are exempt; the closed-bead reconcile owns that teardown. A session that is not yet quiet is
  left open and the deferral is logged. A failed close MUST NOT change the dispatch's outcome; it
  is logged and the session is left to the closed-bead reconcile (`INV-CCH-41`) and `ccpool`'s next
  reap sweep. A close the handler's one-minute bound cuts off after the close reason is stamped
  leaves a row that reads closed while its session still runs, and so does a close whose session
  survives the exit and the force kill; the handler does not retry it, because it skips a row that
  already carries a close reason. `ccpool`'s reap finishes it instead: a live `idle` or `errored`
  row that is already closed is closed again on the next sweep (reason kept), not after the idle
  timeout, even when the session's background work (subagents, background shells, monitors) kept
  delivering notifications after the close; only a launch or resume after the close makes the row
  open again (`INV-POOL-12` in `ccpool`'s behavior docs). That option was chosen over raising the handler's bound or retrying from the
  handler because the sweep already runs on a timer for every pool, needs no new handler state, and
  bounds the stall to one sweep interval whatever the host load. The exemptions above stay: reap
  never closes `needs_input`, starting, ready or working rows. A settled session's row, whether
  this close reached it or not, MUST NOT be absorbed by a later dispatch, whatever its event id,
  head or outcome, and whoever closed it: while its handler still holds its lease a later dispatch
  declines, and after that the later dispatch runs in a fresh session of its own (`INV-CCH-30`).
  Operator ruling (Phillip, 2026-10-05, bead `pg2-58edz`), narrowing
  the purge-on-teardown of `phillipgreenii-nix-agent-support` ADR 0015 to a non-purge close; see
  ADR 0082. The earlier rule that a handler-closed settled row stayed a duplicate for a
  redelivery of the same event, narrowed in turn by the event id (`pg2-uprw5`), the item's pinned
  head (`pg2-afre3`) and the outcome of the dispatch (`pg2-tc9c3`), is superseded by `INV-CCH-30`
  (operator ruling, Phillip, 2026-10-12, bead `pg2-yunrp`; ADR 0094).
  A session is closed once: a step that finds the session's row already closed and the session
  gone (the budget hard stop or the wait's unexplained-death branch, when another close got there
  first) MUST NOT close it again, because a second close re-stamps the row and appends another
  close event for the same session (`pg2-92rfu`: 268 close events for one session). A row that
  carries a close reason but whose session is still live is a failed teardown, and is closed
  again. A worktree that an earlier dispatch already removed is reported once as already removed,
  not as a failed cleanup left for the sweep.
  Order: when the dispatch's worktree is eligible for removal (`INV-CCH-15`'s row and quiet
  checks have passed), the settled-session close comes first and the worktree removal after it,
  so the session's own process is gone when the process-working-directory guard looks.
- **`INV-CCH-18`** <!-- uuid: ac18ca7c-745d-476c-b9a0-f568e673fda6 --> — a session the handler launched MUST NOT stay unsupervised once its handler is
  gone. While a handler is alive it MUST keep a supervision lease on its session: the lease is
  stamped when the session's row is created, before the launch wait (`ccpool new --meta` writes the
  dispatch's metadata at row insert, not once the session is ready; the initial lease covers the
  whole launch wait plus one TTL, so a session still starting, or what a failed launch leaves
  behind, is never mistaken for an orphan and carries its dispatch tags), refreshed every quarter of the lease TTL (not on every poll) for as long as the dispatch
  runs, and covers the wait, the budget watchdog, the worktree cleanup and the close of the settled
  session. A failure to refresh the lease MUST NOT fail the dispatch; it is logged, and repeated
  consecutive failures are logged at error level so a live handler whose lease is lapsing is
  visible. The lease TTL is configurable and MUST be at least ten poll intervals and at least one minute, so four refresh ticks fit in one TTL and a few missed ticks never expire a live handler's lease. A session of a
  role's own pool that carries that role's tags and an expired lease is an **orphan**; a session
  with no lease at all (launched before leases existed or before `ccpool` applied `--meta` at row
  insert, or by a handler whose lease TTL is not positive) is never an orphan, and neither is a
  closed one. Such a live `starting` or `ready` session may still be inside its launch, so a
  dispatch treats it as in flight for one launch window (the launch wait plus one lease TTL) from
  its last activity and, after that, as a leftover (`INV-CCH-30`). Before checking capacity, a dispatch MUST handle every orphan of its own role, one
  at a time, while holding an exclusive per-session lock (an orphan whose lock is held is skipped)
  and only after re-reading the session to confirm the lease is still expired:
  - **`idle` or `errored`, and quiet** (neither it nor its subagents wrote within the quiet
    window): apply the role's completion rule to its bead. A role that claims its beads
    (close-only, close-or-handback, close-or-release) MUST release the claim, with a comment naming the session,
    only when the bead is still in progress AND claimed by that role's own actor or by an actor
    that carries the orphan's own Claude session id (a session that derived its actor from its
    id), or by any other actor while no other open, live session works the same bead (the
    dispatcher's own record that it started the orphan for that bead attributes the claim), with
    the release guarded by the holder just read; a bead that is
    open or closed, or claimed under an actor with no session id while another live session works the bead, is not written, and a role that never claims its
    bead (the triage roles) writes nothing. If the bead cannot be read, nothing is done this
    time. Then the session MUST be closed without purging, and its worktree lease released by name
    (expired when the tree is dirty; `INV-CCH-14`), with its anchor branch deleted only when no
    worktree holds it and it has no commit the canonical clone's HEAD lacks. A session without a
    lease id on its row is torn down the old way.
  - **`starting`, `ready` or `working`, and not live** (its process is gone, for instance after a host
    reboot): a **dead orphan**. Nothing is left to wait out, so it MUST be reclaimed at once,
    whatever its state and wherever it stands against the time budget, and MUST NOT be budget-stopped:
    no budget-stop record, no escalation and no budget comment is written to its bead, because the
    loss was not the bead's size. The role's completion rule applies to the bead as for an `idle`
    orphan, with one stricter guard: a role that claims its beads releases the claim, with a comment
    naming the session, only when the bead is still in progress, held by the role's actor, by an
    actor carrying the orphan's own Claude session id, or by any other actor the dispatcher can
    attribute to the orphan, AND no other open, live session works the same bead (a newer session
    of the same role may hold that claim now); a bead that is open or closed is not written, and a
    role that never claims its bead writes nothing. The
    quiet window does not apply, because a dead session writes nothing more. A bead that is closed, or
    does not exist (the tracker reports it not found), is not written at all, and the session is still
    closed; any other failure to read the bead leaves the orphan for the next dispatch. Then the
    session MUST be closed without purging, its worktree lease ended as above (never while another
    live session shares the checkout), and an `orphan_reclaimed` event recorded. A `starting`,
    `ready` or `working` orphan that is still live follows the next rule, unchanged.
  - **`starting`, `ready` or `working`, and live**: enforce the role's time budget, measured from the
    session's recorded launch time. Over budget, the handler MUST apply the same hard stop a
    supervised session gets (`INV-CCH-11`) and then end the worktree lease as above; under budget
    it MUST leave the session alone and MUST renew its worktree lease for the working lease TTL,
    because no handler is left to renew it. A role with no time budget leaves such an
    orphan alone, and an over-budget orphan whose bead is already closed is never hard-stopped (that would
    reopen it). A `working` one is left to the closed-bead reconcile once its turn ends; a `starting` or
    `ready` one has never taken a turn, which the closed-bead reconcile (`idle` and `needs_input`
    only, `INV-CCH-14`) never reaches, so over its budget with its bead closed it MUST be closed
    without purging (nothing to wrap up, the bead is not written) and its worktree lease ended; one whose bead is still open takes the hard stop, and one under budget is left
    alone. A `starting` or `ready` orphan left alone here has no turn in progress, so the
    dispatch then closes and replaces it as a leftover (`INV-CCH-30`).
  - **`needs_input`**: left alone (`phillipgreenii-nix-agent-support` ADR 0037); a SUPERVISED drain
    session is bounded by `INV-CCH-29`, an orphan is not.
    A dispatch that absorbs a session whose turn is still in progress (`INV-CCH-30`, `INV-EVT-2`)
    MUST take the same per-session lock and refresh the lease before it starts waiting, and MUST
    measure that session's budget from its original launch time, so absorbing an orphan still at
    work within its budget never grants it a fresh budget. A session reclaimed as an orphan is
    closed, so it is never absorbed: a redelivery of the same dispatch launches a fresh session
    (`INV-CCH-30`). Every reclaim and every orphan hard stop is
    recorded as an event naming the session, bead, role, pool, state, lease expiry and launch time.
    **Orphans are one inline unit, and the janitor also reclaims them.** The orphan handling above
    is ONE unit of work that a dispatch completes, for every orphan of its role and not only those
    of its own bead, before it checks capacity and before it plans an absorb. It is never split into
    a fast part and a deferred part, and it reads the pool listing the dispatch's plan also uses (the
    per-session re-read under the lock stays, because it is the correctness guard). The janitor
    (`INV-CCH-41`) applies the same rules, per ccpool role, on its schedule, so an orphan of a role
    that does not dispatch for a long time is reclaimed too; the earlier caveat that an orphan was
    handled only when its OWN role next dispatched is withdrawn. Not covered, accepted: a role with
    no time budget leaves a `working` orphan alone; and only the time budget is enforced for an
    orphan, not tokens or cost. Operator rulings (Phillip, 2026-10-05, bead `pg2-g2u9m`; and
    2026-10-30, verbatim: "do the orphan processing as one unit of work before"); see ADR 0083 and
    ADR 0117.
- **`INV-CCH-20`** — a session's pool record MUST NOT be deleted until its `pg-gwm` worktree lease
  has been released or confirmed over; a failed release MUST be retried by the next reconcile of
  the same pool; until then the record is being torn down and MUST NOT be absorbed
  (`INV-CCH-30`). The handler
  therefore tears a leased session down in two phases: it marks the record `purge_pending`, closes
  it without purging, releases the lease by name (expiring it when `pg-gwm` reports the tree dirty)
  and deletes the anchor branch when that is safe, and only then purges the record. A lease that is
  not found, lost or already released counts as released. A session that holds no lease (no
  isolation, an unrelated path, or a `bead-worktree` session's drain worktree, which is never
  removed, `INV-CCH-39`) is purged in one step and its working directory is kept. A failed release
  leaves the record in place. Each
  closed-bead reconcile of the pool (a janitor run, or a dispatch at capacity pressure,
  `INV-CCH-41`) MUST first retry at most one such record, whether or not its
  session is still live (a live one that is not `starting`, `ready` or `working` is closed again
  first), and that record MUST be neither closed again as a closed-bead session (`INV-CCH-14`'s
  closed-bead reconcile) nor reclaimed as an orphan (`INV-CCH-18`) in the same pass. The
  Bound: the next closed-bead
  reconcile of the same pool; a record with no
  transcript can be pruned by the pool's own reaper first. Not covered, accepted: the retry finishes
  one record per reconcile, so a backlog drains over several runs.
  - **Paced removal.** Removing a worktree MUST NOT unlink its files at full speed, because each
    unlink and rmdir is a filesystem event for every listener on the host (measured 2026-11-04:
    about 284,000 events from two monorepo worktrees, and every delete method emits the same count).
    Every removal this handler performs (the two-phase teardown, the orphan and closed-bead
    reconciles and dispatch-time cleanup) MUST keep git's own refusals
    (not a linked worktree, locked, and for a non-forced removal uncommitted or untracked files),
    stop the worktree's own git fsmonitor daemon (the `core.fsmonitor` setting itself stays on),
    rename the tree aside into a `.trash` directory beside the per-bead worktrees (one rename; the
    worktree path is free and git's registration is pruned at once, so the removal is complete for
    every other rule here), and delete the trash in batches: 500 unlink or rmdir calls, then a
    250 ms pause, within a 3 minute budget per removal. A delete cut short by the budget, a restart
    or a crash MUST leave only the trash entry, and a record whose worktree is in the trash is
    purged as for any removed worktree.
    All deletes in the process also draw from ONE shared budget: at most 60,000 unlink or rmdir
    events per minute in total (so concurrent removals spread out instead of adding up), and at
    most 8 drains pending at once. A drain that finds the queue full leaves its tree untouched in
    the trash, so a full queue costs latency and never loses a removal, including
    across a restart (the queue is memory only; the trash is on disk). The two numbers are tunable
    with `PG_ROUTER_WORKTREE_REMOVAL_EVENTS_PER_MINUTE` (0 disables the rate budget) and
    `PG_ROUTER_WORKTREE_REMOVAL_MAX_PENDING`.

- **`INV-CCH-21`** — a role with worktree isolation MAY be configured to pre-fetch. When it is,
  the handler MUST, after the per-bead worktree exists and BEFORE the session is launched (so no
  pool slot is held while it runs): (a) resolve the item's commit locally and fetch the configured
  ref from the configured remote only if it does not resolve; (b) check the worktree out DETACHED
  at that commit; (c) when a diff base is configured, write `git diff --numstat <base>...<commit>`
  and `git diff <base>...<commit>` to files inside the worktree, never leaving a partial file; and
  (d) tell the prompt the outcome (whether it succeeded, the commit, and the two file paths when
  they exist). The commit MUST render to a 7 to 64 digit hexadecimal object id, and the fetch ref,
  remote and base MUST NOT begin with `-` or contain whitespace, because item metadata is
  externally sourced; a value that fails either check is a pre-fetch failure, not a git call.
  The pre-fetch is BEST EFFORT: any failure, including a fetch that needs a credential the
  handler's environment lacks (`docs/runbooks/dispatched-session-git-origin-auth.md`), MUST be
  logged and MUST NOT fail or decline the dispatch; the prompt is told it did not succeed and does
  the steps itself. The files MUST live in a directory the repository ignores (the handler adds it
  to the repository's `info/exclude` BEFORE creating it, and creates nothing if that fails),
  because every non-force worktree removal in this module (`INV-CCH-15`,
  `INV-CCH-20`) refuses a worktree holding untracked files. The outcome is also recorded in the
  worktree, so a prompt rendered for that worktree reports the outcome of the pre-fetch that
  prepared it. Pre-fetch is invalid with any isolation other than the worktree strategy, and a role
  config that says otherwise MUST be rejected at load time, since the checkout would otherwise
  land in a directory this module does not own. Not covered, accepted: the fetch uses the
  daemon's own credentials and so fails wherever the daemon cannot fetch; a commit already local
  is trusted as is. Bead `pg2-hh32y`.

  Rebase-only detection (operator ruling, 2026-12-16): when a diff base is configured, the
  pre-fetch ALSO refreshes the base branch (best effort, a base of the form `<remote>/<branch>`),
  computes the whole-diff `git patch-id --stable` of the commit against its merge base with the
  base (`git diff --no-ext-diff <merge-base>..<commit>`; whole-diff because the PRs squash-merge)
  and records it in the outcome as `diff_patch_id` on every pre-fetch. It then looks up the most
  recent CLOSED review item of the same PR that reviewed a head (it carries a `head_sha` and was
  not closed as superseded) and compares: that item's recorded `diff_patch_id` when it has one,
  else the patch-id recomputed from its head when the head is local or fetchable. Only an exact
  match records `rebase_only_of_item=<that item's id>` in the outcome; any failure or doubt
  records nothing, so a changed or unknowable diff always gets a full review. The pre-fetch itself
  never skips or closes anything: the review prompt acts on the field and writes nothing to the PR.

  Recovery of a worktree left by a killed pre-fetch checkout (decision, 2026-11-04): the
  handler-owned scratch worktree is repaired, not left to the session. A stale `index.lock` or an
  unfinished-checkout marker (and no live session sharing the worktree) makes the next checkout
  forced. A checkout that fails because the per-worktree index is truncated or corrupt ("index file
  smaller than expected" and the like) has that index file deleted and is retried once with
  `--force`, which rebuilds it; this is skipped while a live session shares the worktree. Files the
  old commit tracked and the new one does not remain as untracked files afterwards. The failure to
  locate `info/exclude` is EXPECTED, not repaired, when the worktree's gitdir is missing or
  unreadable: nothing is created and the pre-fetch fails best effort, the session doing the steps
  itself.

- **`INV-CCH-22`** <!-- uuid: 347d82ef-4149-4a35-945b-754ba35a8e6a --> — before a dispatch preflights anything that costs a session (capacity,
  isolation, launch), a role that opts in MUST have the handler check, read-only and at zero model
  cost, that the dispatch is still worth running, and MUST launch no session and write nothing
  when the check says no (the one exception: the triage check's comment and `escalated` strip of a
  bead carrying `escalated` and a human label, rule (d) below). The check is chosen by the role's `precheck` setting:
  `review` (also the default for the role named `review`, so that role is unchanged), `ready` or
  `triage` or `split-triage`; a role with none of them is never prechecked. What a "no" comes to depends on whether
  the dispatch is MOOT, that is, nothing it asks for can ever need doing:
  - **A moot outcome is accepted and completed as skipped, never declined.** The handler accepts
    the event, does nothing, and replies with an inline outcome that also carries the reason as the
    optional `skipped` field, so the router settles the event on its first offer and never
    re-offers it. A decline is re-offered until the event expires and the queue is a serial FIFO
    per handler (`DEC-EVENT-2`), so a dead event declined at the head of the queue blocks every
    later event for that handler (observed 2026-10-15: a closed bead's event declined 288 times
    over 15 hours while no other event of its type was dispatched; bead `pg2-57oql`). Exactly
    four outcomes are moot, plus the two of the triage checks named at the end of this list: the bead is closed (`skipped-bead-closed`, for every check, a closed
    status being read as this and not as not-open), the pull request is merged (`skipped-pr-merged`)
    and the bead no longer carries `escalated` (`skipped-bead-not-escalated`; this includes a bead
    that carries `human` but not `escalated`, which was handed to a person through hand-to-human
    and leaves no triager work, bead `pg2-4u0d0u`) and the triage check's bead that carries
    `escalated` together with a human label, after the check commented and removed `escalated`
    (`skipped-bead-human-escalated`, bead `pg2-n7pufu`); the `split-triage` check adds the two
    analogues, `skipped-bead-not-split-review` and `skipped-bead-human-split-review`
    (below), and the triage and `split-triage` checks' bead that is dependency-blocked
    (`skipped-bead-blocked-triage`) or deferred (`skipped-bead-deferred-triage`), which is moot
    for that EVENT, not for the bead (see the `triage` item for why dropping it is safe). The router counts
    the completion on its own counter (`pg_router_skipped_total`, by type, role and reason) and
    NOT as throughput or as role progress, so a stream of them cannot make a stuck queue look
    like it is progressing (`pg-router-queue-stalled`).
  - **Every other outcome is declined** with the pre-accept busy decline of `INV-CCH-6`, carrying
    one reason per case, because the work still exists and a completion would drop it:
    `skipped-pending-review`, `skipped-bead-human`, `skipped-bead-human-strip-failed` (retryable),
    `skipped-bead-not-groomed`,
    `skipped-bead-blocked`, `skipped-bead-deferred`, `skipped-bead-claimed`,
    `skipped-bead-not-open` (any status other than open and closed) and `connector-unavailable`.

  Every `skipped-` reason starts with that prefix, so the failure-rate alert can exclude the
  declines among them as routine. Each outcome, completed or declined, is logged with a message
  distinct per case and written to the event log as a `precheck_skip` record carrying role, bead,
  PR (review only) and reason. Every check MUST fail OPEN: an unreadable bead, an item that names no well-formed PR, or
  any connector failure (binary missing, timeout, error answer, malformed answer) is logged and the
  dispatch proceeds exactly as without this invariant, with ONE exception: a connector answer of
  error class `unavailable` (the `review` check only, below) declines the dispatch retryably.
  - **`review`.** Skip (the first two, moot: completed as skipped) or decline (the third) when ANY of
    these holds, in this order: (a) the review bead is already
    closed (its status as just re-read at dispatch, no further bead call); (b) the pull request the
    item names (`<repo>#<number>` from the item's metadata) is merged; (c) the acting identity
    already has a pending review on that pull request that holds content for the PR's live head
    (the connector's own `stale` verdict is false: a comment anchored to the head, a body section
    for it, or a review of the identity at it). A pending review that holds content only for an
    older head is stale and does NOT skip. The handler cannot tell a human-edited pending review
    from one it wrote (the connector's pending record carries no authorship marker, because
    create-or-append deletes nothing), so (c) is "a pending review already covers the head", not
    "a human edited it". Reasons: `skipped-bead-closed`, `skipped-pr-merged`,
    `skipped-pending-review`. Every PR read goes through the connector's read-only verbs; a PR
    merged-state read MAY be served from the connector's cache, which is safe because a cached
    "open" only means the dispatch proceeds. Where the connector's backend keeps its own store
    and daemon (ADR 0090), the pending-review read (c) is unchanged in kind and is served from
    that backend's pending group, which has a two-minute freshness window. An `unavailable`
    answer, which the connector classes as retryable (a daemon that is briefly down, a reserved
    rate budget), is the one connector failure that does NOT fail open: the check declines the
    dispatch with the pre-accept busy decline of `INV-CCH-6`, reason `connector-unavailable`, kind
    `busy`, so the router re-offers the event once the connector is back, and it stops reading
    (a launch against a connector that cannot answer would act on an unchecked dispatch). The
    reason deliberately does NOT start `skipped-`: the dispatch is not proven moot, and a
    sustained outage stays visible to the failure-rate alert. The class is read from the
    connector's error envelope even when its process exits non-zero, which is how the connector
    reports an error answer. Every OTHER connector failure (a missing binary, a call that
    outlives its bound, another error class such as `not_found` or `unauthenticated`, a
    malformed answer) still fails open and launches.
  - **`ready`** (a role that works a bead it claims itself, such as a drain worker). The check
    reads only the bead as just re-read at dispatch (its status, assignee, labels, deferral date
    and dependencies; no further bead call) and declines, except where it says moot, when ANY of
    these holds, in this order:
    (a) the bead is not `open` (`skipped-bead-not-open`; a `closed` status is MOOT and completed
    as `skipped-bead-closed`; a `deferred` or `blocked` status gets
    `skipped-bead-deferred` or `skipped-bead-blocked` instead); (b) an actor other than the role's
    own actor holds or is assigned the bead (`skipped-bead-claimed`); (c) the bead now carries
    `human`, `human-focus-required`, `needs-split-review` or `escalated` (`skipped-bead-human`; after a
    code-written stop these labels mark only a bead in degraded mode or not yet converted, `INV-CCH-46`,
    and the discovery query keeps excluding them for that reason);
    (d) the bead no longer carries `has-acceptance-criteria` (`skipped-bead-not-groomed`); (e) the
    bead's deferral date is in the future (`skipped-bead-deferred`; a worker that parks a bead
    until an event leaves exactly `open` plus a future deferral date); (f) the bead has an open
    `blocks` dependency (`skipped-bead-blocked`; a worker that converts a bead into a prerequisite
    leaves exactly `open` plus a blocker edge, and so does a code-written stop that filed a
    support-request, which is the normal path of `INV-CCH-46`). A bead that is `in_progress` and assigned to the
    role's own actor MUST NOT be declined, whatever else it carries: it is the live session of an
    earlier dispatch, and the dispatch that follows a daemon restart absorbs it while its turn is
    still in progress (`INV-CCH-2`, `INV-CCH-14`, `INV-CCH-30`). An unreadable bead (no bead came
    back) proceeds, and so does a deferral date
    that does not parse as a timestamp. A dependency counts only when it was read from the single-bead
    read; the list reads a source query uses carry a different dependency shape and are never used
    for this check.

  - **`triage`** (a `close-or-triage` role, such as the escalation triager, which works a bead it
    does not claim). The check reads only the bead as just re-read at dispatch and declines unless
    the bead still matches the role's own discovery query (open, undeferred, unblocked, carrying
    `escalated`, not carrying `human`). It declines when ANY of these holds, in this order: (a)
    the bead is `closed` (MOOT, completed as `skipped-bead-closed`, which is the head-of-queue
    case of `pg2-57oql`); (b) the bead no longer carries `escalated`, because it was de-escalated
    after the event was queued, or was handed to a person through hand-to-human (which removes
    `escalated` and adds `human`) (MOOT, completed as `skipped-bead-not-escalated`, whatever its
    status and whether or not it carries `human`: no triager work can remain, and a decline of
    such an event at the head of the queue jammed it, bead `pg2-4u0d0u`); (c) the bead is not
    `open` otherwise (`skipped-bead-not-open`; a `deferred` or `blocked` status gets the MOOT
    `skipped-bead-deferred-triage` or `skipped-bead-blocked-triage` instead); (d) the bead carries `escalated`
    together with any label of `HUMAN_LABELS` (`attention`, `human-focus`, `human-focus-required`,
    `human`), a state the discovery query never lists and the park step no longer creates: the
    check adds a bead comment saying what it did, THEN removes `escalated` (safe under LV-4, a
    human label is already present) and completes the event as skipped (MOOT,
    `skipped-bead-human-escalated`, no session, bead `pg2-n7pufu`); a repeat of the event is moot
    through (b). A failed comment or removal declines retryably
    (`skipped-bead-human-strip-failed`) and is tried again. The `ready` check is unchanged and
    still declines a human bead (`skipped-bead-human`); (e) the bead's
    deferral date is in the future (MOOT, completed as `skipped-bead-deferred-triage`); (f) the
    bead has an open `blocks` dependency (MOOT, completed as `skipped-bead-blocked-triage`).
    **Why (e) and (f) are completions, not declines** (operator ruling, Phillip, 2026-10-27,
    verbatim: "it must be that when a triager escalates to a human, it must not sure up it the
    triager queue. waiting for a time out is not acceptable."): an agent models "wait for the fix
    bead" as a `blocks` edge on the escalated bead and leaves `escalated` on it, and any
    re-emitted event for that bead (a comment changes its hash) declined at the head of the
    serial queue held every later event until its 6-hour expiry (observed 2026-11-12: 100 and 35
    declines for two beads, the queue pending count doubling while nothing was in flight). A
    completion drops the event, which is safe only because the bead cannot be lost: the source
    query is `ready --label escalated --exclude-label human`, so a blocked or deferred bead is
    OUT of the discovery set, and when its last blocker closes or its deferral passes it
    re-enters the set, which pg-connector's ledger reports as `added` with the full entity
    "whether or not its content differs from before it left", and the source adapter gives an
    `added` row of a bead (no head or version) its own id, so the router enqueues a fresh
    `escalated.pg2` event and the triager sees the bead again (pinned by
    `TestLedgerRefresh_ReEntryAfterRemovalIsAddedEveryTime` in pg-connector and
    `TestChanges_RetryWindow_ReEnteringRevisionlessEntityGetsDistinctIDs` in the source adapter).
    This relies on the source observing the bead out of the discovery set at least once; a
    blocker added and closed between two polls leaves the ledger unchanged (a `changed` row
    coalesces into the already-completed id), a window accepted as far narrower than the
    6-hour jam it removes. The `ready` check keeps declining these two cases
    (`skipped-bead-blocked`, `skipped-bead-deferred`) because a drain event is born expired and
    offered once, so a decline holds no queue. Who holds the bead is NOT checked: the discovery query
    lists an open bead whatever its assignee, and this role never claims its bead. An unreadable
    bead (no bead came back) proceeds, and so does a deferral date that does not parse as a
    timestamp. **Why.** An event for such a role queues behind a running session and can arrive
    after the bead closed or was handled, and a removed change from the source re-enters as a
    fresh event for a bead that is already closed; completion counts a closed bead as done on its
    first poll, but only after the session has launched and spent its turn. Bead `pg2-p9lcg`. A
    role config that names this value is read only by a handler that knows it (an unknown
    precheck value is rejected at load), so the handler MUST be deployed before a role config
    names `triage`.

  - **`split-triage`** (a `close-or-split-triage` role, the split triager of `INV-CCH-13`, which
    works a bead it does not claim). **Decision** (2026-11-02): the split
    triager MUST get a precheck, and it is the `triage` check parameterised by the label, because
    its discovery query (`ready --label needs-split-review --exclude-label human`) has the same
    shape as the escalation triager's and has the same failure: with no precheck, a `removed`
    change, or an event for a bead that is closed, handed to a person (`human`) or no longer
    carrying `needs-split-review` (the split path already recorded its outcome), launches a full
    session, and a bead carrying `needs-split-review` AND a human label (which the query never
    lists) would launch one too. The check is `triage` with `needs-split-review` in place of
    `escalated`, in the same order: (a) `closed` is MOOT (`skipped-bead-closed`); (b) no
    `needs-split-review` is MOOT (`skipped-bead-not-split-review`, whatever the status and other
    labels, so a bead handed to a person by `split unsplittable` is settled, not declined); (c)
    `needs-split-review` together with any `HUMAN_LABELS` label (operator direction, Phillip,
    2026-11-02, verbatim: "if an escalation role is given a bead which has human, it should
    remove escalation, add a note/comment saying what they did and then stop with that bead"): a
    bead comment saying what was done, THEN removal of `needs-split-review` only (a human label
    is already present, so LV-4 holds and the bead keeps it), completed as skipped (MOOT,
    `skipped-bead-human-split-review`, no session); a failed write declines retryably
    (`skipped-bead-human-strip-failed`); (d) not `open` (`skipped-bead-not-open`, a decline), or `deferred` or `blocked` by status, a
    future deferral date or an open `blocks` dependency, which are MOOT for the event exactly as
    in the `triage` check (`skipped-bead-deferred-triage` / `skipped-bead-blocked-triage`, the
    bead re-enters the `needs-split-review` discovery set when unblocked). Who holds the bead is not checked. The role config names it with
    `precheck = "split-triage"` (rendered as `ccpool.precheck`), and, as for `triage`, the handler
    MUST be deployed before a role config names the value.

  A role with `ready` prechecking narrows, but cannot close, the window in which a bead is taken
  or parked between the check and the worker's own claim; a peer winning that claim is handled by
  the completion mode of `INV-CCH-28`, not here. **Telemetry.** The handler has no metrics emitter;
  the declines reach `pg_router_failures{class=declined,reason=skipped-*}` through the core's
  existing handling of a busy decline's reason, and the failure-rate alert excludes the `skipped-`
  reasons. **Trade-off.** A declined event costs one bead re-read (and, for `review`, up to two
  connector reads). What happens next depends on the event: a review event is re-offered until
  the source stops listing the bead or the event expires (`INV-EVT-4`), so a sustained rate of
  declines is expected there, and (c) also skips a same-head re-dispatch after a session that died
  mid-review, leaving its pending review for the human; a drain event is born expired, so the core
  offers it once and drops it, and there is no retry. Bead `pg2-5x29j` (review); the `ready`
  check and the generalisation are bead `pg2-nk6th.3` (the `triage` check: `pg2-p9lcg`), plan `2026-10-08-drain-worker-roles`
  section A2; found by the 2026-10-07 router health review (about 11 of 50 review sessions in 72
  hours had nothing worth reviewing).

- **`INV-CCH-23`** — the quiet window `INV-CCH-15` and `INV-CCH-17` wait for (neither the session
  nor its Agent-tool subagents have written for that long, before the worktree is removed and the
  settled session closed) is a handler-wide default of 2 minutes, and a role MAY override it for
  its own dispatches only. A role that does not set the override MUST behave exactly as before. The
  override MUST be a positive duration, MUST be at least two poll intervals (20 seconds at the
  default 10 second poll, because the check samples once per poll and a window under two samples
  can pass between two writes of a subagent that is merely between tool calls), and MUST NOT
  exceed the handler's bound on how long it waits for quiet (a longer window could never be
  satisfied before the wait gives up and leaves the worktree in place); a role config that says
  otherwise MUST be rejected at dispatch, before any session is launched. An explicit zero or
  negative override is rejected, not read as "disable the check". A handler-wide window of zero or
  less (the check disabled) is an operator switch no role override re-enables. The override
  applies to the dispatch-time cleanup and close of that role's own dispatches; the closed-bead
  reconcile and the default-pool stale-session pass (run by the janitor, and the closed-bead
  reconcile also at capacity pressure, `INV-CCH-41`) act on sessions of every role and keep the
  handler-wide window. **Why.** While a finished session sits idle and unclosed it still counts
  against the pool's `max_sessions`, because capacity counts every live session that is not
  `needs_input`; the handler closes the session only after the quiet window and the worktree
  removal. Measured 2026-10-07 over 23 review dispatches (handler log against the pool event
  log): last `working` to `idle` until the session was closed took a median of 206 seconds
  (minimum 150, maximum 614), about 23 percent of the session's slot hold, of which the 120 second
  window is the bulk and the worktree removal most of the rest (a full monorepo worktree takes
  about 30 to 65 seconds to remove; the close itself follows within a median of 2 seconds). In a
  `max_sessions = 1` pool no other review can start in that span. **Trade-off (straggler
  subagents).** The window is a heuristic, not a proof: a transcript is written when a message or
  tool call completes, so a subagent inside one long generation or one long tool call (a
  multi-minute test run) writes nothing for that span and looks quiet once the window passes. A
  shorter window shortens the span a silent subagent is tolerated, so it raises the chance of
  removing a worktree, or closing the session, under a subagent that is still working. The
  consequence is bounded only AFTER the role's own bead has completed: removal is non-force (git
  refuses a dirty tree), the close does not purge, and a removed worktree only strands a subagent
  that was still running once the bead was done. That statement does NOT hold for the
  END test of a session that claims its bead (`INV-CCH-28`), which asks the same question BEFORE the bead
  completes, where a wrong "quiet" kills the running call, releases the claim, parks the bead and
  counts a failure; that test therefore also treats an unanswered tool call as activity (bead
  `pg2-r4ig2`, see `INV-CCH-28`), while the window itself, and so the post-completion cleanup and
  settled-session close (`INV-CCH-15`, `INV-CCH-17`) and the review role's override, are
  unchanged and never wait for an unanswered call. The default stays at 2
  minutes for a role that fans out subagents (code review fan-out); a role that finishes in one
  flat pass with few or no subagents, such as review, MAY shorten it (20 to 30 seconds is the
  intended range). The window is not shortened by default because the risk is invisible until a
  worktree is removed under a live subagent. Not covered, accepted: the worktree removal time
  still holds the slot after the window (a handler could close the session before removing the
  worktree, which this invariant does not change). Bead `pg2-uyahp`, follow-up of `pg2-hh32y`
  item 3 and `pg2-vlk1f`; see ADR 0082.

- **`INV-CCH-24`** — the handler's lock directory MUST NOT grow without bound. Every session and
  every per-bead worktree of a role that does not lease from `pg-gwm` leaves one empty lock file there (`INV-CCH-18`), so the
  janitor (`INV-CCH-41`) MUST also remove lock files, once per lock directory per run and after the
  role passes, and only one for which ALL of the following hold (a dispatch does not run this
  collection): its name ends in `.lock`; nothing has acquired it for more than seven
  days (each acquisition refreshes its modification time); and the lock can be taken exclusively
  without waiting, so one held by any live dispatch or reclaimer, shared or exclusive, is never
  removed. Removal MUST NOT weaken the lock's mutual exclusion: a taker that had the file open
  when it was removed MUST retry on the file that now exists rather than report a lock it does not
  hold. The same pass MUST also remove the records the retired worktree sweep kept beside the locks
  (keep, first-seen and last-examined records). A removal
  that fails is logged-and-ignored, never a dispatch or janitor failure. Beads `pg2-bjhoq`,
  `pg2-fx5x0l.2`. The collection moved from every dispatch of a worktree-isolation role to the
  janitor (operator ruling, Phillip, 2026-10-30; ADR 0117).

- **`INV-CCH-25`** — the tool grants a dispatched session starts with are the handler-wide list
  plus, for a role that sets them, that role's own extra grants, and no other role sees them. The
  merged list MUST be the handler-wide grants first in their original order, then the role's grants
  in the order given, with a grant that already appears (in the handler-wide list or earlier in the
  role's) dropped, so no grant repeats. A role that sets none MUST get the handler-wide list
  unchanged. A blank grant in a role config MUST be rejected when the role is loaded. A grant only
  one role needs, `git push` above all, MUST be given to that role and MUST NOT be added to the
  handler-wide list, which would widen every role. **Why.** The session runs deny-by-default
  (`dontAsk`, no prompt), so a role whose protocol needs a tool the handler-wide list lacks would
  have it denied, and widening the one handler-wide list widens every role. **Accepted limitation.**
  A grant is a prefix match: `Bash(git -C:*)` also permits `git -C <path> push`, and `Bash(gh pr:*)`
  also permits `gh pr merge`, so a rule such as "no push" or "no merge" behind a prefix grant is
  enforced by the role's prompt only; give a narrow grant (`Bash(gh pr create:*)`) where one
  exists. Bead `pg2-nk6th.5`, plan `2026-10-08-drain-worker-roles` section A4.

- **`INV-CCH-26`** — when a session dies unexplained (the death branch of `INV-CCH-7` that applies
  `on_failure`, not an external or handler close), the handler MUST log the pool's usage-limit
  reading once, at that moment: whether an account usage window was at its limit and, if so, which
  window, its used percentage and when it resets. The reading is observe-only evidence for an
  operator deciding how such deaths should be classified: it MUST NOT change the failure text, the
  failure class, any mark on the session's row, any metric or the return value, and the death path MUST NOT
  wait on it beyond a short fixed bound. A reading that fails or times out is logged and dropped.
  The explained branches (clean completion, budget hard stop, external or handler close) MUST NOT
  log it. **Why.** Review sessions sometimes die mid-run while usage-limit windows are reached, and
  nothing recorded whether the two line up. Bead `pg2-n3ila`.

- **`INV-CCH-27`** — how long a dispatch waits for its session's bead to complete before giving up
  and applying the role's `on_failure` MUST NOT be shorter than the role's time budget plus ten
  minutes. The wait is the longer of the handler-wide maximum wait (30 minutes unless the
  deployment changes it) and the role's time budget plus ten minutes; a role with no time budget
  waits the handler-wide maximum, unchanged. The wait is derived only: there is no per-role setting
  for it. The failure recorded when the wait runs out MUST name the wait actually applied, not the
  handler-wide maximum. **Why.** A role whose time budget outlasts the handler-wide maximum
  (a long-running worker) would otherwise be failed, and its bead flagged for a person, while a
  live session still held the bead and the budget watchdog had not yet stopped it. The ten minutes
  let the budget's hard stop and the session's wrap-up land first, so the wait expiring is the
  fallback for a session the budget did not stop, not the usual end. The default roles' waits are
  therefore 35 minutes for a 25-minute budget and 40 minutes for a 30-minute budget. Bead
  `pg2-nk6th.2`, plan `2026-10-08-drain-worker-roles` section A1.

- **`INV-CCH-28`** <!-- uuid: dea93749-b558-4331-9b46-5ac4c4d399ae --> — a role whose session claims its bead and MAY legitimately give it back
  unfinished (a drain worker that escalates, parks, defers, converts or refuses a bead) MUST be able to use the
  completion mode `close-or-release`, alongside `close-only`, `close-or-handback`,
  `close-or-triage` and `close-or-split-triage`; the other modes are unchanged except for the end
  test below. A dispatch under
  it is done when the bead is closed, or when the session has ENDED and the bead has been handed
  back: `open` or `deferred` and unassigned.
  - **Session ended.** A session counts as ended only when ccpool no longer reports it active AND
    the transcript and subagent quiet check of `INV-CCH-15`/`INV-CCH-23` holds. A bare `idle`
    MUST NOT count: ccpool maps a stop to `idle` and nothing moves it back, so an orchestrator
    session that ends its turn while an asynchronous subagent still runs looks dead, and treating
    that as an end would act on a bead the session still works. While the session is not yet
    quiet, the handler keeps waiting under the same time bound as every other mode. The
    release test runs only once the session has ended, and again after the one bounded re-read
    that `INV-CCH-7`'s death branch already makes. A `close-or-handback` dispatch whose session
    has ended with the bead `in_progress` and assigned to an actor that is neither the
    role's own actor nor a claim made by the dispatched session (an assignee equal to the session's
    Claude session id or prefixed by it) MUST be treated as a peer end: NO bead write, NO
    unclaim, NO support-request, NO strike, no verb, ahead of the external-close and
    session-died handling, so a peer's claim is never released and no false session-died request
    is filed. When the dispatched session's Claude session id is not known, ownership cannot be
    judged and the ordinary session-ended handling applies. The same end test applies to a
    `close-or-handback` role, whose session claims its bead and may delegate the work in the same
    way; only the end test is shared, and its hand-back is still read from an open bead at any
    poll. ccpool keeps an idle row idle when a finished subagent or a Monitor event wakes the
    session, so the row reads `idle` through that whole next turn and only the transcripts show it.
  - **Waiting on work it started is activity, in every mode.** A live session that ccpool reads as
    `idle` MUST NOT count as ended, whatever the role's completion mode and however old its
    transcripts, while its transcript shows work it started and waits for: a Monitor that has not
    ended and is inside its own timeout, or a background subagent that has not ended (at most two
    hours after its launch) or that the session's last turn left running and that still writes
    (`INV-CCH-30`). Such a session ended its turn on purpose and will be woken. Only the final
    notification of the Monitor or subagent, or a stop of it, ends that wait: a Monitor EVENT, a
    command that names the subagent's output file, or a subagent that reports while background work
    of its own still runs does not. The question MUST be asked again after the quiet wait, because
    a session can wake, start a new Monitor and end its turn again within it. The bounds keep a
    lost watcher from holding a session for ever.
  - **An unanswered tool call is activity** (bead `pg2-r4ig2`). The transcript-write heuristic
    cannot see a subagent inside ONE long Bash call (a `git commit` running the pre-commit hooks,
    a pre-land hook run): it writes nothing until the call returns, and closing the pane then
    kills the call, releases the claim, parks the bead human and counts a handler-error. A
    session is therefore NOT ended, whatever its transcripts' age, while its own transcript or any
    subagent transcript holds a Bash tool call with no result yet AND the time since that
    transcript's last write is still inside the call's declared timeout (120 seconds when it
    declares none, never more than 600 seconds) plus a grace of 30 seconds. Once that time has
    elapsed with still no result, or when the newest entry is a finished result, the plain quiet
    test decides as before, so a genuinely dead session is still detected and handled as today
    (`session-idle`, the bead parked human). Limit: a call started in the background returns at
    once, so it is not seen. This applies to the end test ONLY: the post-completion cleanup and
    settled-session close (`INV-CCH-15`, `INV-CCH-17`) keep the plain `INV-CCH-23` window, so a
    finished dispatch never holds its pool slot for an unanswered call. **Why not a longer
    window.** The same window gates the post-completion work, so lengthening it would hold every
    successful dispatch's slot longer, and a role override cannot exceed the quiet bound of
    `INV-CCH-23` while one call may run to 600 seconds. **Why not the process tree.** ccpool does
    not expose the session's process id to the handler.
  - **Claim latch.** The handler latches that the session claimed its bead the first time it
    reads the bead `in_progress` AND assigned to the role's own actor. A bead held by anyone else
    MUST NOT set the latch (a peer can win the claim between the precheck and the worker's own
    claim, and the handler must not then treat the peer's bead as its worker's). This is a
    property of this mode only: `close-or-handback` and `close-or-triage` keep latching on any
    `in_progress` read.
  - **Classification at the end of a session.** In this order:

    | Bead when the session has ended                                                                             | Result                                                                           |
    | ----------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------- |
    | `closed`                                                                                                    | done                                                                             |
    | `deferred`, unassigned (a worker's refusal of a stamp)                                                      | done                                                                             |
    | `open`, unassigned, latch set                                                                               | done (a hand-back)                                                               |
    | `open`, unassigned, no latch, and `escalated`, `human`, a future deferral date or an open `blocks` edge     | done (the latch was lost to a restart or a missed poll, but the worker released) |
    | held by an actor other than the role's own, or `in_progress` with no assignee                               | peer end: NO bead write, NO strike, no verb                                      |
    | `open`, unassigned, no latch, no `escalated`, no `human`, not deferred, no future deferral, no open blocker | unclaimed end                                                                    |
    | assigned to the role's own actor (still `in_progress`, or `open`/`deferred` but not unassigned)             | failure: the role's `on_failure`, as in every other mode                         |
    | any other status                                                                                            | failure: the role's `on_failure`                                                 |

    A deferral date or an open blocker is read from the single-bead read only, and an unreadable
    bead (twice in a row) is a failure. The `escalated` and `human` label rows of the table are the
    degraded and unconverted path (`INV-CCH-46`): a bead a code-written stop gave back normally
    carries neither, and reads as handed back through its open `blocks` edge to a support-request.

  - **Unclaimed end.** A session that ended without ever claiming its bead (it refused on a
    check, or lost a race, or died first) earns two strikes: the first leaves the bead `open` and
    does NOT add `human`; the second is a code-written stop with the cause `unclaimed-end`
    (`INV-CCH-46`): it files a support-request on the `escalated` rung and blocks the bead on it (the
    blocking edge keeps the bead out of the role's drain query from then on), instead of adding `human`.
    There is no claim to release, so the request is filed only if the re-read shows the bead still
    `open` and unassigned; otherwise nothing is written but one `support_request_skipped` record. In
    degraded mode the second strike adds `human` as before. The strike is carried by a plain label `drain-unclaimed-end` (never the `budget-stop:`
    prefix, which `INV-CCH-11` owns), added on the first strike and read on the second, removed on
    any end where the session did claim its bead and on close. The first strike reports the
    dispatch as unclaimed, the second as escalated; neither is a session failure, so neither
    writes a `dispatch_result` failure record. Each end writes one `unclaimed_end` record carrying
    `failure_signature` and `signature_evidence` (`INV-CCH-9`), which is how an end is told apart
    from a limit death below. A claim made and released inside one poll interval
    can miss the latch; the guard that the bead is `open`, neither `escalated` nor `human`, not
    deferred and without blocker keeps a worker's own escalation, park, deferral or conversion in
    that window from being struck (a drain worker that cannot finish a bead escalates it with the
    `escalated` label, `pb:drain-stuck`'s ESCALATE exit, bead `pg2-zpj6z`).
    Not covered, accepted: a bead that cannot take a label because it is a read-only template
    earns the strikes but cannot be given `human`, so it would be re-offered without bound; the
    role's query is expected to exclude templates, and the worker's own check ends without
    claiming one.
  - **Limit and outage exemption.** An unclaimed end whose session died on a usage or spend limit,
    an API outage or an expired Claude login is NOT a strike (operator ruling, Phillip, 2026-10-14,
    superseding the earlier "policy MUST NOT change" for the limit and outage class only; widened
    to `api-auth` by the operator ruling of Phillip, 2026-12-02, answer "a" to "exempt api-auth
    from strikes", which supersedes, for `api-auth` only, the 2026-10-14 ruling's "every other
    signature ... keeps the two-strike policy"). The class is read from the failure signature of
    `INV-CCH-9` alone: `api-rate-limit` (a usage or spend limit, a 429), `api-transient` (a 5xx,
    `529 Overloaded`, a dropped socket, an unreachable API) and `api-auth` (a 401, `Please run
/login`: the login expired, which no bead caused and which a second session cannot fix). Such
    an end MUST NOT add `drain-unclaimed-end`, MUST NOT add `human`, MUST NOT file a support-request, and MUST leave an existing
    `drain-unclaimed-end` exactly as it was (neither added to nor cleared, so the count of
    consecutive ends for other causes is preserved); it writes nothing to the bead and reports no
    verb. The decision MUST NOT depend on the capacity usage-limit reading that `INV-CCH-26` logs
    at a death: that reading was `false` inside a blocked window, so it cannot be the key. Every
    other signature (`context-limit`, `git-*`, `session-*`, `unknown`, and so on) keeps the
    two-strike policy above exactly. The accepted cost for `api-auth`: while the login is expired
    the router relaunches a short session per ready bead each poll until the operator runs
    `/login`; the critical alert `pg-router-claude-login-expired` is what tells the operator.
    The error the dispatch returns for an exempt end, `api-auth` included, MUST
    contain the stable substring `session ended on a usage limit or API outage`
    (`packages/pg-router/docs/behavior/interfaces.md`, "Usage-limit sentinel"), so the router can count it under its own reason
    instead of as an unexplained handler failure; the parenthesized signature in the error text
    (`api-auth`) tells the cases apart.
  - **Limit and outage death of any role.** The same class is exempt from the role's `on_failure`
    when the session dies on the death path of `INV-CCH-7` (the bead was claimed, or the role is a
    triager that works a bead it never claims) instead of ending unclaimed (operator ruling,
    Phillip, 2026-10-14, `pg2-e0imq`, applied to this path by `pg2-jzttp` after a triager session
    that hit a spend limit left its bead `human`). A death whose failure signature (`INV-CCH-9`) is
    `api-rate-limit` or `api-transient` MUST be handled as `on_failure = unclaim` whatever the role
    declares: the dead session's claim is released with the same guarded update, and the bead MUST
    NOT get `human`, MUST NOT get a park note, MUST NOT get a support-request (neither exemption files
    one), and the result MUST NOT report an `escalated` verb. An exempt death still releases the claim.
    The decision keys on the signature alone, never on the capacity usage-limit reading of
    `INV-CCH-26`. The dispatch is still a failure: it writes its `dispatch_result` with the
    signature, and the error it returns contains the same stable substring, so the router counts it
    as `usage-limit` (below `triager-failure` for a triage role, which keeps its own bulkhead
    reason). Every other signature keeps the role's `on_failure` exactly.
  - **Absorption.** A dispatch under this mode that ends with its bead still open leaves a settled
    session like any other, and a settled session is never absorbed (`INV-CCH-17`, `INV-CCH-30`):
    a same-event re-request after a hand-back runs in a fresh session.
  - **Orphans.** `INV-CCH-18`'s orphan reconcile treats this mode as one that claims its bead (it
    releases a claim only when the bead is `in_progress` and held by the role's own actor). The
    release leaves the bead `open` and ready for any worker; that is accepted as the outcome of a
    lost handler.

  **Why.** `close-or-handback` reads every `open` bead after a claim as a hand-back and has no
  notion of a bead that was never claimed, so a drain worker that could not claim its bead looked
  like a success to it; and its latch would have made the handler add `human` to a bead a peer
  holds. Bead `pg2-nk6th.3`, plan `2026-10-08-drain-worker-roles` section A2.

- **`INV-CCH-29`** — a drain session MUST NOT stay parked in `needs_input` without a person
  indefinitely. A drain role is a ccpool role whose completion is `close-or-release`
  (`INV-CCH-28`); every other role is outside this invariant, and its `needs_input` session stays
  preserved for a human (`phillipgreenii-nix-agent-support` ADR 0037, `INV-CCH-14`). The dispatch
  that supervises a drain session MUST clear it, without a person, once it has sat in QUIET
  `needs_input` for the stall bound: 15 minutes by default, the handler config key `needsInputStall`
  (`0` disables it), which a role MAY override with its own `needsInputStall`.
  - **Quiet.** The clock starts when the session is first seen in `needs_input` (or at its
    `last_activity_at` when that is older and its transcript can be observed, so absorbing the
    session after a handler restart (`INV-CCH-30`) does not grant a fresh bound) and restarts at the newest write
    to its transcript or its subagents' transcripts. A poll that sees any other state resets it.
    ccpool leaves `needs_input` only at the next stop, so a session whose dialog was answered still
    reads `needs_input` while it works; the write test is what keeps a healthy session from being
    cleared. A transcript that cannot be observed does not delay the bound.
  - **Escape, then close.** At the bound the handler MUST send Escape (`ccpool cancel`). If the
    transcript then stays quiet for one worktree quiet window (`INV-CCH-23`, never under two polls)
    it MUST close the session (not purged, reason `handler`) and release the claim; a write after
    the Escape ends the episode and nothing is closed. The whole clear is bounded by the stall
    bound plus one quiet window plus one poll (17 minutes 10 seconds by default).
  - **The release** is ONE bd call, `bd update <id> --status=open --assignee=`, and only for a bead
    that is `in_progress` under the role's own actor, read first: an unreadable bead changes nothing
    and is retried on the next poll. The session is closed before the claim is released. A bead that
    is closed, held by anyone else, or already open and unassigned is never written to (the session
    is still closed, and a peer-held bead ends the dispatch with no verb, as in `INV-CCH-28`).
  - **Two strikes.** The first stall of a bead adds the label `drain-needs-input-stall` and a
    comment; the second consecutive one is a code-written stop with the cause `needs-input-stall` (`INV-CCH-46`): the
    session is closed first, then a support-request is filed on the `escalated` rung and the bead blocked
    on it, and only after the verified edge is the claim released (the request's body carries the
    pending tool call, the permission mode and the role's grants, so no park comment is written on the
    filing stop); in degraded mode it adds `human` in the same call as the release, as before; a completed
    dispatch removes the label. The dispatch reports unclaimed on the first strike and escalated on
    the second, and writes no `dispatch_result` failure record: the event below is its record.
  - **Surfacing.** The event log records `needs_input_escape` and `needs_input_cleared`, one each per
    clear, beside the `needs_input` alert. The handler files no escalation bead for a stuck session.
  - **The budget watchdog** MUST NOT paste its reminder into a session that is in `needs_input`, or
    whose state cannot be read: the Enter after a paste accepts a pending permission dialog. The
    reminder is not latched, so it is sent after the session leaves `needs_input`; the hold is
    logged once (`reminder-suppressed`, reason `needs_input`). The wrap-up that follows the 90%
    cancel is held the same way when the cancel left the session in `needs_input`.
  - **Not covered, accepted.** An orphan in `needs_input` (`INV-CCH-18`) is still left alone: its
    handler is gone, and the orphan reconcile runs when its role next dispatches and in each
    janitor run (`INV-CCH-41`).

  **Why.** Six sessions (five of them drain sessions) stalled on a permission dialog nobody could
  answer between 2026-10-10 and 2026-10-13, the longest for about 80 minutes, each holding its bead's
  claim and its pool's slot. The bound is the one remedy that covers every trigger. It lives in the supervising
  dispatch because that dispatch is the one holding the lane: no later dispatch runs while it is
  blocked. Bead `pg2-zybju`, `phillipgreenii-nix-agent-support` ADR 0083's Amendment of 2026-10-13
  (which amends ADR 0037).

- **`INV-CCH-30`** <!-- uuid: 7c2e9f4a-31d8-4b6e-9a05-d2f8e61c4b73 --> — every dispatch of a
  ccpool-backed role MUST run in a **fresh session**: one it launches itself, with its own launch
  time, budget clock and supervision lease (`INV-CCH-18`). It MUST NOT adopt a session an earlier
  dispatch launched, except in the one case below, whatever the role's pool already holds for the
  same bead and role. Once no earlier attempt of the same bead and role is in flight, a fresh
  session is therefore launched for a new event; for a re-dispatch of the same event at a new head
  (a re-review after the pull request's head advanced); for a re-request after a hand-back, a
  release, a budget stop or a failure left the bead open; for a reopened bead; and whenever the
  earlier session has **settled** (its turn has ended, or it is no longer live), whoever closed its
  row and whether or not anyone did. Reuse is the rare, enumerated exception, never a default
  narrowed by bounds. Operator ruling (Phillip, 2026-10-12, recorded while unblocking bead
  `pg2-pq2ej`), verbatim: "in docs, i think we need to update them such that re-using a ccpool
  session should not be the default, for this very reason. so if there is new review, then there
  should be a new session. re-using a session should be rare." Bead `pg2-yunrp`; see ADR 0094.
  - **In flight.** An earlier session of the same bead and role is **in flight** while its **turn
    is in progress** (the session is live and `working` or `needs_input`: a turn under way, or one
    paused for a person), or while a handler still holds its supervision lease, whatever its state
    and whether or not it is still live: launching it, waiting on it, settling it (the quiet wait,
    worktree removal and close of `INV-CCH-15` and `INV-CCH-17`) or handling its death. One bead and
    role have at most one attempt in flight: while one is, a dispatch MUST NOT launch a session
    beside it. Every session the pool holds for the bead and role counts, not only the first one
    found, and a pool whose sessions cannot be read is treated as holding one in flight.
  - **The one exception: absorb the same event's turn in progress.** A dispatch MUST **absorb** an
    earlier session (wait on it as its own instead of launching one) when ALL of the following
    hold: its turn is in progress; it records this dispatch's own event id; nobody has closed it or
    begun to tear it down (`INV-CCH-20`); and its bead, as read at dispatch, is not already closed.
    That is the redelivery of an event whose turn is still running: the re-offer after a daemon
    restart that left the dispatch running (`INV-CCH-14`), a crash-window redelivery
    (`INV-EVT-2`), or a redelivery that finds the session of a dead handler still at work
    (`INV-CCH-18`). The head is deliberately not compared: a dispatch re-reads its bead's head when
    it starts, so a redelivery after a head advance carries the new head while the turn it
    duplicates still works on the old one, and the source asks again for the new head once that
    attempt ends. The absorbing dispatch takes the session's lock and lease (`INV-CCH-18`), sends
    it nothing, measures its budget from its original launch, and settles it like a session of its
    own (`INV-CCH-17`). It MUST also report that launch time to the core, as the optional
    `startedAt` of its dispatch reply (`INTF-HANDLER`, `DEC-EVENT-5`), so that the dispatch's queue
    wait and run are timed from its real start and not from the re-offer. A dispatch that launches
    its own session, and an absorbed session that recorded no launch time (one an older build
    launched), MUST reply with no `startedAt`.
  - **Also absorbed: an idle orchestrator waiting on a background agent.** A live session that
    ccpool reads as `idle` is still at work when its last turn ended with a background agent
    running (a drain orchestrator waits on its subagent this way) and that agent is not silent. A
    dispatch MUST absorb such a session on the same conditions as above (same event id, not closed
    or being torn down, bead not closed), whether or not a handler still holds its lease. Declining
    it would count the role as idle while the session holds the pool slot, so every other queued
    bead would be offered and declined at capacity and the queue-stalled alert would fire for the
    whole run, and the dispatch result would never be recorded. An idle session with no running
    background agent is not absorbed.
  - **Any other attempt in flight: decline.** A dispatch that finds an attempt in flight it may not
    absorb (one still being launched; one whose turn has ended, with no background agent running,
    or whose session has died, while its
    handler still holds the lease; one for another event, or for an event it cannot compare because
    either side records no event id; one that someone has closed while it still runs; one whose
    bead is already closed) MUST NOT absorb it and MUST NOT launch a session beside it. It declines
    with the pre-accept busy decline (`INV-CCH-6`), reason `session-in-flight`, mutating nothing.
    Like a full pool, this decline is routine backpressure, not a failure, so the failure-rate
    alert MUST NOT count it. The core re-offers the event later, and the first dispatch that finds
    no attempt in flight launches a fresh session.
  - **A pool it cannot read: decline, loudly.** A pool whose sessions cannot be read is treated as
    holding an attempt in flight: the dispatch MUST NOT launch, and declines with the same
    pre-accept busy decline, mutating nothing. Unlike an attempt in flight this is not routine
    backpressure, so the decline carries its own reason, `pool-unreadable`, which the failure-rate
    alert MUST count: a pool that stays unreadable pages instead of only logging a warning (bead
    `pg2-s3pjt`).
  - **A leftover nobody supervises.** A live session still `starting` or `ready` (no turn in
    progress) whose supervision lease has expired has no handler and no turn: a launch whose handler
    gave up or died before its prompt was taken, or a session a cancel left `ready` after its
    handler had gone. It is not in flight and MUST NOT be handed this dispatch's prompt. The
    dispatch closes it, without purging and under the same per-session lock an absorb takes
    (`INV-CCH-18`), and then launches its own session, so the leftover neither holds the pool's slot
    nor hands the new attempt a budget clock that started at the earlier launch, in a worktree
    prepared for an earlier item. This close is the dispatch's own, apart from the settled-session
    close of `INV-CCH-17`.
  - **Redelivered finished work.** A redelivery of an event whose attempt has already settled (the
    narrow crash window, or a daemon restart that lands just as the attempt settles) is a dispatch
    like any other. A role with a pre-launch check (`INV-CCH-22`) completes it as skipped at zero
    model cost when its bead is already closed, and the closed-bead reconcile (`INV-CCH-14`,
    `INV-CCH-41`) usually purges the settled session of a closed bead before the dispatch looks for
    one, because the janitor runs it on a schedule and a dispatch that finds its pool full runs it.
    A dispatch that finds free capacity does not run it, so it may still see that settled session;
    it is never absorbed.

  **Not covered, accepted.**
  - A role without a pre-launch check launches one fresh session for a dispatch whose bead is
    already closed: a redelivered event, or an event that was declined while an earlier attempt ran
    and closed the bead. That was already the outcome whenever the closed-bead reconcile purged
    the settled session first, which is the usual case.
  - A declined event is re-offered only until it expires (`INV-EVT-4`): a born-expired event is
    dropped at once and re-derived on its source's next query, and an event of another type can
    expire while an attempt of the same bead and role stays in flight.
  - A lease outlives a handler that returned early by whatever is left of it (for a launch that
    failed, up to one launch wait plus one lease TTL), so a later dispatch declines for that long
    before it closes and replaces the leftover.
  - A session whose handler has gone while its subagents still write has settled and is not in
    flight, so in a pool with a free slot a fresh session can start in the shared per-bead worktree
    before they stop (a one-slot pool declines at capacity instead, `INV-CCH-6`).
  - A redelivery that arrives while the earlier dispatch is still creating its session, before the
    pool lists it, cannot see it; a pool with a free slot can then run two sessions for the bead and
    role (ADR 0085).

  **Why.** A second session beside a running attempt would put two agents on one bead in one
  shared per-bead worktree, race the first for the claim, and take a second pool slot, so an
  attempt in flight is waited on or declined, never duplicated. Absorbing is kept to a turn in
  progress because only then is the budget it measures honest: the time measured is the attempt's
  real running time, so a stop it triggers is the stop the attempt's own watchdog would have made.
  Neither reason holds for a settled session. Its turn is over, so a fresh session duplicates no
  work in progress, and absorbing it starts the absorbing dispatch's budget at the original launch:
  that is how a re-review after a head advance was hard-stopped at once (`pg2-afre3`: 4065 seconds
  measured against a 1500 second cap) and how a handed-back bead looped (`pg2-tc9c3`; `pg2-92rfu`:
  one row closed 268 times). Nor can a dispatch tell a redelivery of a settled attempt
  from a new request for the same bead: the event id is the same for every event of one type and
  bead, so each bound added to that path (the event id, `pg2-uprw5`; the item's pinned head,
  `pg2-afre3`; the outcome of the dispatch, `pg2-tc9c3`) left another case open. The ruling flips
  the default instead of adding a fourth bound. Considered and rejected: keeping a settled session
  absorbable when it served the same event at the same head and its dispatch completed the bead.
  The closed-bead reconcile already purges such a session first in the usual case, a pre-launch
  check answers the redelivery at zero model cost, and keeping it would keep alive the one path
  behind every false budget stop so far, here on a bead that is already done.

- **`INV-CCH-31`** <!-- uuid: 3b342787-b7d7-48f3-81f6-1a80c3130958 --> — a role MAY override the claude `--effort` level its own
  launched sessions run at, and a role that does not set the override gets the handler-wide
  launch-config effort (`medium` by default). The override MUST be
  empty (no override) or one of the levels `claude --help` lists for `--effort` (`low`,
  `medium`, `high`, `xhigh`, `max`); a role config that says otherwise MUST be rejected at
  load, before any session is launched. The override replaces only the effort of that role's own
  dispatches; it MUST NOT change the model or any other role's effort, and the handler-wide value
  stays the default for every other role. A change takes effect for sessions launched after the
  pg-router daemon restarts on the new config: a running session keeps the effort it started with. **Why.** Effort was a
  single handler-wide value, so every role launched at `max`, and a role that needs less (the
  drain roles, measured 2026-10-14 at about 23 percent of drain spend in output tokens) could be
  lowered only by lowering every role. **Not decided here.** Whether a subagent a session starts
  follows the session's effort (for the drain, ADR 0113 "Drain subagents are named agents with their own model" settles it): nothing in this module or the roles' configuration sets a subagent
  effort, so a subagent most likely follows the session flag, but that is a property of claude and
  is confirmed from a subagent transcript after a change, not assumed.

## Payload environment (item context, session environment, pre-ready failure)

A role, or a query, is a command plus the minimal base environment and the item context, and
pg-router declares nothing else about how the command is run (`INV-ROLE-4`). This module realizes
that for both backing kinds: a command-backed role runs the argv it is given, and a ccpool-backed
role starts a session through `ccpool`. Whatever a command begins with, a prefix tool such as
`pg-wrap`, which applies an ordered chain of command prefixes around the payload, is part of the
command: this module and pg-router neither know nor check it, and the tool owns its own
configuration. The rules below state the names this module sets, how it starts a payload, how it tells
a failure before a session is ready from the payload's own failure, and what it records. Nothing here
changes a core gate or `INV-LIFE-2`.

- **`INV-CCH-32`** <!-- uuid: 38febdc2-f642-4817-9104-c4bbc9029df7 --> — the environment a payload
  starts in is the item context, plus, for a command-backed role, the base environment, and the
  handler MUST give the payload nothing else of an item.
  - **Item context.** For every payload of both backing kinds the handler MUST set exactly three
    variables: `PG_ROUTER_ROLE` (the role's name), `PG_ROUTER_ITEM_ID` and `PG_ROUTER_ITEM_TYPE`.
    The item's id and type come from the dispatched item. Its **title is not passed**: a title is
    untrusted free text, and a command-backed role that needs it templates it into an element of its
    argv, which is never shell-parsed. For a ccpool-backed role these three travel with the session
    environment of `INV-CCH-33`.
  - **The base keep-list of a command-backed role, by explicit name.** The base environment of
    `INV-ENV-2` is, for the processes this module starts itself, the system variables (`HOME`,
    `USER`, `LOGNAME`, `TMPDIR`, `LANG`, and `PATH` fixed to `/usr/bin:/bin:/usr/sbin:/sbin`); the
    terminal variables (`TERM`, and `COLORTERM` where set); the markers this module's participants
    inject, `BEADS_ACTOR`, `BEADS_DIR`, `WORKSPACE_ROOT` and `PG_ROUTER_TEST_MODE` (the last set by
    the core's smoke-test command); and the three item-context variables. The list is revisable by
    decision. A prefix match (every `BEADS_` variable) is forbidden: it would keep names that are not
    markers. A payload that needs more names it in its own command, or in the spec of the prefix tool
    its command starts with.
  - **No switch.** The base environment is the only mode for a command-backed role: there is no
    `strictBaseEnv` setting (the key is an unknown key in the role's `[role.config]` table), and the
    payload sees only the keep-list plus the item context, so a variable that exists only in the
    handler's environment never reaches it. The handler's own work (the origin probe, the review prefetch) keeps its ambient
    environment, because that work still needs it.
  - **A ccpool-backed session is not started by this module.** The terminal multiplexer starts the
    agent with its own environment plus what `ccpool new` passes, so the handler cannot narrow it. A
    prefix tool in front of the agent narrows it, from its own spec, and the markers that spec keeps are
    the participant's markers, the item context and the markers the session tool injects; the
    variables the session tool blanks so that a session does not believe it is a child session
    **MUST NOT** be among them. The deployment renders that spec.
  - **Cancellation.** The handler MUST start every command-backed payload in its own process group
    and cancel by `SIGTERM` to the group, escalating to `SIGKILL` after a grace period, because
    cancelling only the direct child would orphan a payload behind a prefix tool that does not
    replace itself (`INV-ENV-4`).
  - **A caveat for operators.** The core's `run-role` smoke command runs under the operator's own
    shell environment, not the daemon's; the payload's environment is the base environment either
    way, so a `run-role` is representative of it.

- **`INV-CCH-33`** <!-- uuid: e2cb7026-8b23-4812-858d-76969c96cbc5 --> — a ccpool-backed role MAY
  carry `sessionEnv`, and the handler MUST pass it through to the session without interpreting it.
  - **What it is.** `sessionEnv` is a generic string-to-string map in the role's `[role.config]` table. The
    handler passes every entry to the session tool's `new --env`, as it passes `BEADS_ACTOR`, and
    never reads, orders or acts on one. A deployment uses it to hand the agent's launch whatever its
    prefix tool needs, for example the one entry that names the prefix tool's spec file (`pg-wrap`'s
    `PG_WRAP_SPEC`).
  - **Load errors.** The role's configuration is in error, and the handler MUST refuse it, when a key
    collides with a marker the handler sets (`BEADS_ACTOR`, `BEADS_DIR`, `WORKSPACE_ROOT`, or any name
    beginning `PG_ROUTER_`), when a key is empty, or when a key contains `=`.
  - **No secrets.** `sessionEnv` MUST NOT carry a secret: it is visible in the session's environment
    and in the event records of `INV-CCH-35`. A secret belongs inside the prefix tool, in its own spec,
    where it is fetched and applied to the payload alone. `validate` (`INV-CCH-36`) warns on a key
    whose name matches `TOKEN`, `SECRET`, `KEY` or `PASSWORD`.
  - **Every launch.** Every start of a ccpool-backed session passes `sessionEnv`, the markers
    `BEADS_ACTOR`, `BEADS_DIR` and `WORKSPACE_ROOT`, and the item context of `INV-CCH-32` again,
    because the session tool keeps none of them (`INV-CCH-38`).

- **`INV-CCH-34`** <!-- uuid: 0864dce3-0619-4b24-a86e-8b58072bd3a6 --> — a failure BEFORE a
  ccpool-backed session is ready is a pre-accept decline, never a handler failure, and the handler
  MUST NOT escalate the bead for it.
  - **What it covers.** A failed or timed-out launch through the session tool; the session's own
    payload failing in its pane before ready, a prefix tool in front of the agent included; and the agent
    dying or stalling before ready.
  - **The decline.** The handler MUST reply with the transport's pre-accept busy decline
    (`conformance.ExitBusy`, exit `9` on the default CLI transport of `DEC-WIRE-1`), reason
    `launch-failed`, kind `fault` (`INV-CCH-37`), with the redacted evidence as `detail`. It never
    counts as delivered, and the core re-offers the event while it is unexpired, at the one cadence
    of `INV-FAIL-1`; an event born expired is dropped and comes back on the source's next poll if it
    is still eligible (`INV-EVT-4`). The failure signature `launch-failed` (`INV-CCH-9`) names it.
  - **Cleanup and no bead write.** The decline reuses the purge and worktree reclaim of an abandoned
    launch, as the usage-limit refusal at launch of `INV-CCH-6` does. It mutates NO bead: this module
    never claims a bead, the session does.
  - **Shutdown is not a decline.** When the handler's own context is cancelled the handler MUST NOT
    reply with this decline, because the core checks busy before shutdown and the shutdown would be
    counted as a fault.
  - **Not covered.** A non-low-disk isolation failure happens before any session exists and is not
    this decline (`INV-CCH-8`).
  - **A flox activation failure is its own reason.** When the failure text, the captured pane tail
    included, contains the marker `pg-wrap[flox]`, the handler MUST reply with the same pre-accept
    decline, kind `fault`, but with reason `flox-unavailable` instead of `launch-failed`, and the
    same redacted evidence as `detail`; the purge, the worktree reclaim and the no-bead-write rules
    above apply unchanged. The marker contract: the string is exactly `pg-wrap[flox]`; the wrap
    entry's flox layer MUST print a line starting `pg-wrap[flox]:` to stderr and MUST exit with a
    dedicated code that is not `9` (a prefix tool that exits `9` reads as busy, `INV-CMA-9`); the
    core matches the same text in a handler error (`metrics.FloxUnavailableMarker`), and a test pins
    the two copies together.
  - **The reason is counted, not routine.** `pg-router-flox-unavailable` pages
    it (critical), the role's progress counts it as unsuccessful, and `pg-router-failure-rate`
    excludes it so it pages once. A role that declares the flox requirement is held, not re-offered
    on every poll, while the `flox_*` resource reads `UNAVAILABLE`, and resumes when the resource
    reads `AVAILABLE` (the resource is measured by the `flox-sensor` subcommand of
    `pg-router-sensors`).
  - **No per-bead brake.** The handler MUST NOT stamp a bead `pool-launch-fail`, MUST NOT add `human`
    on a second failed launch, and MUST NOT remove a `pool-launch-fail` label after a good launch;
    that escalation is retired. A `pool-launch-fail` label an earlier handler left on a bead is
    harmless and ignored. The brake against a role that keeps failing to launch is the core's
    per-role progress gauges and the alerts that read them (`INV-OBS-3`), not a mark on a bead.
  - **A command-backed role.** A failing command, a failing prefix tool in its argv included, is NOT
    a decline: it is an accepted dispatch that ends in a handler error (exit `1`). It is re-offered
    only if the role opted into dispatch retries with a transient class, and it counts as
    unsuccessful in the role's progress (`INV-OBS-3`). The outcome carries the redacted stderr tail,
    where a `pg-wrap[<stage>]:` line names the failing layer. A layer that exits `9` reads as
    `command-busy` (`INV-CCH-6`), a risk this module accepts.

- **`INV-CCH-35`** <!-- uuid: dafefee7-edda-40ef-af3c-de3a08b40a1f --> — the handler MUST be able to
  tell an operator what a dispatch ran, how it ended and why a dispatch declined, without recording a
  secret. Its event log follows one rule (operator ruling 33, 2026-10-22: "dispatch_start before
  command run sounds correct, the next event of error or declined or success or ... would show up
  based upon the result"): `dispatch_start` when the payload starts, then exactly one outcome record.
  - **`dispatch_start`.** For every accepted dispatch the handler MUST write one `dispatch_start`
    event-log record carrying the role, the item's id and type, and, for a command-backed role, the
    argv as rendered, and the **names** of the base-environment
    variables the payload received (never their values, and never the item-context values); for a
    ccpool-backed role, the route the session was launched by, the model and effort a launched
    session started with (`INV-CCH-40`) and the `sessionEnv` entries, values included, since they
    are non-secret by `INV-CCH-33`. The agent's own environment is the prefix tool's: an operator follows the `sessionEnv` entry that names its spec to that tool's
    own `show` command. For a command-backed role the record MUST be written BEFORE the payload
    starts, so a payload that hangs or is killed still has it; because that role's busy exit `9` is
    only known after the command ran, an exit `9` leaves a `dispatch_start` followed by a
    `dispatch_decline`. For a ccpool-backed role the record is written once the dispatch is past
    every pre-accept decline (`ccpool new` returned ready, or a live session was adopted), so a
    declined launch writes none.
  - **The outcome record.** Every accepted dispatch, command-backed or ccpool-backed, MUST write
    exactly one outcome record after its `dispatch_start`, success included, and no accepted dispatch
    writes two. It is the `dispatch_result` failure record of `INV-CCH-9` when the dispatch FAILED,
    and a `dispatch_end` record for every other end. The operator's `dispatch_failed` is that
    existing `dispatch_result` kind, not a new kind, and `dispatch_result` is NOT written for a
    success, because its readers (the failure-signature queries and alerts) select on the kind and
    read `failure_signature` from every row. A command-backed dispatch fails when its payload exits
    non-zero (any code but `9`) or cannot start; a ccpool-backed one fails as `INV-CCH-9` says, and
    also when the send of its nudge fails. The `dispatch_end` outcomes are `completed` (the payload
    exited `0`, or the session completed its work), `unclaimed-end` (`INV-CCH-28`), `peer-held`
    (`INV-CCH-28`), `needs-input-stalled` (`INV-CCH-29`) and `interrupted` (the dispatch's context
    ended, as at shutdown or when a hung payload was cancelled, so the end is not a session failure).
    A pre-accept decline, including a command-backed busy exit `9`, writes `dispatch_decline` as its
    one record and no outcome record.
  - **`dispatch_decline`.** For every pre-accept decline the handler MUST write one
    `dispatch_decline` record carrying the role, the item's id, the reason, the kind (`INV-CCH-37`),
    the role's `sessionEnv`, the redacted evidence tail and the failure signature (`INV-CCH-9`),
    each of the last two where the decline has one.
  - **What the records never hold.** No record holds an item-context value, a prompt, an item's
    content or an unredacted failure text.
  - **The fields as implemented.** All go to the handler's event log, `events.jsonl` in the handler
    state directory, as one JSON object per line with the log's own `time`, `level`, `kind` and `msg`.
    `dispatch_start` adds `role`, `item_id` and `item_type`, then for a command-backed role `argv`
    (as rendered) and `base_env_names` (sorted), and for a ccpool-backed role `route`, `session` (the session's external id) and
    `session_env` (the role's entries, values included). `route` is `launched` when this dispatch
    launched a fresh session through `ccpool new` and it returned ready, and `adopted` when it took
    over a live session of the same event's turn (`INV-CCH-30`): ccpool does not report its own
    internal route to its caller, so the record names the route the handler took. When the route is
    `launched`, the record also carries `model` and `effort`, the claude `--model` and `--effort`
    values the dispatch launched with after the role's overrides (`INV-CCH-31`, `INV-CCH-40`);
    `model` is `""` when none was set, and an `adopted` record carries neither (the adopted session
    keeps the values it started with). A command-backed
    `dispatch_start` is written before the payload starts, so one exists for a payload that exits
    `9` (then followed by the cmd layer's `dispatch_decline`), cannot start, hangs or is killed. A
    ccpool-backed one is written once `ccpool new` returned ready or the adoption took over, before
    the nudge is sent. `dispatch_end` adds `role`, `item_id`, `item_type`, `outcome` (one of the
    values above) and, for a ccpool-backed role, `session` (the session's external id); it is logged
    at `info`. The failure `dispatch_result` keeps the fields of `INV-CCH-9` for both role types:
    `role`, `pool` (`default` or the role's pool directory; `""` for a command-backed role), `bead`,
    `session` (`""` for a command-backed role), `failure_signature` and `signature_evidence`. A
    command-backed failure is classified by the same shared classifier from the payload's standard
    error, else from the error that stopped it, redacted and bounded, with the evidence never empty.
    `dispatch_decline` adds `role`, `item_id`,
    `reason`, `decline_kind` (the kind of `INV-CCH-37`: the record's own `kind` field names the
    record), `session_env` (the role's entries; an empty object for a command-backed role),
    `evidence` (the redacted, bounded tail of the `ccpool new` error, `""` unless the reason is
    `launch-failed`) and `failure_signature` (`launch-failed` for that reason, else `""`). A decline
    of kind `fault` is logged at `warn`, the others at `info`; `dispatch_start` at `info`.

- **`INV-CCH-36`** <!-- uuid: aa67ccb6-b7ca-4d1d-b111-726493428b0a --> — the handler MUST provide
  `validate`, the adapter's one validation entry point, and `validate` MUST NOT run a payload.
  - **The subcommand.** It is the optional, generic `validate` of `DEC-WIRE-1`: the role object as
    JSON in, a list of problems out, empty when the role is valid. The build that renders a role, the
    core at startup (`INV-ROLE-5`) and the core's `doctor` all call it, so no check has a second home.
  - **What it checks.** It checks the role's `[role.config]` table strictly, so an unknown field or a field
    of the wrong type is a problem naming the field; the `sessionEnv` keys against the load errors of
    `INV-CCH-33`; and that each pool directory the role references exists. It warns, without failing,
    on a `sessionEnv` key matching `TOKEN`, `SECRET`, `KEY` or `PASSWORD`.
  - **What it does not do.** It never runs `pg-wrap` or any other prefix tool, whose own check is the tool's, and it
    verifies nothing about pg-router.
  - **A caveat for operators.** `run-role` runs under the operator's shell, so a clean `validate`
    and a successful `run-role` say nothing about the environment of the daemon's payload
    (`INV-CCH-32`).

- **`INV-CCH-37`** <!-- uuid: a4dc6e2a-97a2-4570-8d29-86ba87c361a9 --> — every pre-accept decline
  the handler gives MUST carry a `kind`, mapped from its reason by this module and never by the core,
  and an optional bounded, redacted `detail`.
  - **The kinds.** The kind is one of `busy`, `fault` or `neutral` (`DEC-WIRE-1`). The core counts
    the role's progress by kind alone (`INV-OBS-3`); it never reads the reason (`GOAL-MIN-1`).
  - **The mapping.**

    | kind      | reasons                                                                                                                                                                                                                                                                                                        |
    | --------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
    | `busy`    | `at-capacity`, `usage-limit` (a usage-window refusal: its own reason, kind `busy`, class `declined`, never a page of its own; `pg-router-queue-stalled` is suppressed per role while these declines occur), `session-in-flight`, `command-busy`, `connector-unavailable` (the `review` precheck, `INV-CCH-22`) |
    | `fault`   | `capacity-unknown`, `pool-unreadable`, `low-disk`, `launch-failed`                                                                                                                                                                                                                                             |
    | `neutral` | `origin-unavailable` (the origin gate has its own rule, `INV-CCH-10`) and every non-moot `skipped-*` reason (`INV-CCH-22`; a moot one is completed as skipped, not declined)                                                                                                                                   |

  - **The detail.** `detail` says why, for a reader. It is bounded, and redacted with the masking of
    `INV-CCH-9`, and the core never parses it. It MUST NOT carry an item's content, a prompt or the
    origin key of `INV-CCH-10`.

- **`INV-CCH-38`** <!-- uuid: 356cc628-ea43-4068-9423-ab520efbcfb0 --> — the handler MUST start or
  resume a ccpool-backed session through one path only, and every send MUST first check that the
  session is live.
  - **One launch path.** The handler starts or resumes a session only through the ensure that
    launches it through the session tool with the full environment of `INV-CCH-33`.
  - **A send resumes with nothing.** Every send goes through the session tool's reply, which resumes a
    session that has gone cold with an EMPTY environment, so a resumed session would lose `BEADS_ACTOR`,
    `BEADS_DIR` and `WORKSPACE_ROOT`. The callers of a send are the watchdog's reminder and its
    wrap-up, and the nudge right after ensure.
  - **The rule.** Each caller MUST first check that the session is live, and treat "not live" as ended,
    by the dead-session path this module already has, never resume it.
  - **Accepted race.** Between the check and the send the session can die. That race is accepted, and
    its outcome is bounded: a resume into a session that has just died fails at once, rather than
    waiting for a launch that cannot happen.
  - **The nudge's ingestion confirmation has headroom.** The nudge asks the session tool to confirm
    the model started a turn within a window. The session tool does more than wait the window:
    before it, a resume of a cold session and a recorder query for the feed position; after it, a
    second recorder query to tell "not ingested" from "the recorder did not answer". Each recorder
    query can run to its own 30 second deadline under load. The handler's bound on that one call
    MUST therefore exceed the window by at least the sum of that work, so that a slow recorder makes
    the session tool report "ingestion unknown" (exit 9, which the nudge treats as delivered)
    rather than the handler killing the call and failing the dispatch.

- **`INV-CCH-39`** <!-- uuid: 260b4781-bcc2-4270-ab3f-33eaf2a9496b --> — a role that needs no working
  tree of its own MUST NOT cost a per-dispatch worktree: it runs with the `path` isolation (one fixed,
  create-or-reuse directory that is never cleaned up), not the default per-bead worktree.
  - **Which roles.** The split-triage role (`INV-CCH-13`) and the escalation triage roles that work
    the pg2 tracker run with `path` isolation at the workspace root, which is not a git repository. The
    split triager reads and writes only beads. An escalation triager needs at most READ access to a
    branch or worktree an earlier session left for the bead, which it reaches by naming the repository
    by absolute path (`git -C <path>`), because its working directory is no longer a repository.
    The escalation triage role of a tracker whose beads live in a repository may use the
    `bead-worktree` isolation below instead of the default per-bead worktree (bead `pg2-b49ydt`).
  - **No persistent role worktree.** No role has a persistent, role-named, writable worktree: no triage
    role needs one, and one MUST NOT be built for them (operator ruling, 2026-10-27: a triager uses a
    single named worktree per role only if it needs its own, and may need only to look at an existing
    one or neither). Bead `pg2-96ogzy`.
  - **No worktree commands.** A dispatch of a `path`-isolated role runs no `git worktree add` and no
    `git worktree remove`, and its session's working directory is the configured path. The teardown
    of its session, which tries to remove the session's working directory as a worktree, finds a
    directory outside any repository, removes nothing and does not warn (`INV-CCH-20`).
  - **A role that only looks: `bead-worktree` isolation.** A role that needs to READ the work a stuck
    or budget-stopped drain worker left MAY run with the `bead-worktree` isolation (bead
    `pg2-b49ydt`). At dispatch the handler searches the role's configured repositories, in order, for a
    worktree checked out on the branch `drain/<bead>`: the same lookup the park note uses to name the
    drain work it left behind, except that only a worktree on that branch counts (a branch with no
    worktree, or a worktree git still lists whose directory is gone, does not).
    - **Found.** The session's working directory and `WORKSPACE_ROOT` are that worktree.
    - **Not found.** They are the role's configured fallback directory (the workspace root; an
      existing directory, never created), and no git worktree command runs at all. With no repositories
      configured the handler's repository root is searched; with no fallback it is that
      repository root too.
    - **Ambiguous: found in two repositories.** A bead with a drain worktree in more than one
      configured repository MUST fail the dispatch with an error naming each; the handler MUST NOT pick
      one, in any configured order. A configured repository that cannot be searched is an error, not
      "not found". The same worktree reached through two configured checkouts of one repository counts
      once.
    - **Nothing is created, changed or removed.** The type MUST NOT create, reset, clean or remove
      anything, and a dispatch ends leaving the found worktree, its branch and its uncommitted files
      exactly as they were. Because every teardown path (the closed-bead and
      stale-session reconciles, the `purge_pending` retry, `INV-CCH-20`) runs for sessions of every role
      without knowing the role's isolation, the type is stamped on the session row at dispatch
      (`pgrouter.keep_worktree`); a row carrying it is purged and its directory is never removed. The dispatch-end cleanup, the
      abandoned-worktree reclaim and the orphan reconcile are scoped to the `worktree` isolation and never act on it; a
      `drain/<bead>` worktree is not.
    - **Access is NOT enforced read-only.** The session is an ordinary session and can write in the
      found worktree. The role's prompt MUST forbid edits; nothing in the handler prevents them.
    - **Scope.** The type is for roles that look; it is not a persistent role worktree (see "No
      persistent role worktree" above) and it takes no pre-fetch (`INV-CCH-21`).
  - **The origin gate is unchanged.** A `path` role is gated by the origin watched at its OWN path
    (`INV-CCH-10`), not by the handler-wide repository root: a role moved to a directory that is not a
    watched repository is no longer declined while that repository's origin is down, and a `path`
    role whose path IS a watched repository root is still declined. The gate is neither dropped nor
    widened for any other role.

- **`INV-CCH-40`** <!-- uuid: d0f95279-8084-4d39-ad72-4802a72e4285 --> — a role MAY override the
  claude `--model` its own launched sessions run with, and a role that does not set the override
  uses the handler-wide launch-config model (`claude-sonnet-5-5` by default). Both the override and
  the handler-wide model MUST be empty or a model name or alias with no whitespace and no leading
  `-`; a role config or a launch config that says otherwise MUST be rejected at load, before any
  session is launched. The override replaces only the model of that role's own dispatches: it MUST NOT
  change the effort or any other role's model, and the effort override of `INV-CCH-31` applies
  alone, with or without a model override. A change takes effect for sessions launched after the
  pg-router daemon restarts on the new config: a running session keeps the model it started with. A
  dispatch that launches a session records the model and the effort it launched with on its
  `dispatch_start` record (`INV-CCH-35`); a dispatch that adopts a live session carries neither.
  **Why.** Model was a handler-wide value only, so every role ran on the `~/.claude/settings.json`
  fallback model, whatever that happened to be, and a role that needs a different model could not say
  so. **Not decided here.** The model of a subagent a session starts: that is the session's own
  agent configuration, not this module's (for the drain, ADR 0113 "Drain subagents are named agents
  with their own model" settles it).

- **`INV-CCH-41`** <!-- uuid: 0c1a76a6-a616-4426-95f5-e903126ac521 --> — housekeeping MUST NOT sit on a dispatch's path: a dispatch pays
  only for what THAT call needs, and the rest of the hygiene runs on a schedule, once per pool, in a
  **janitor**.
  - **What the janitor does.** One janitor run performs, per pool, the closed-bead reconcile
    (`INV-CCH-14`, `INV-CCH-20`), the default-pool stale-session pass and the lock-file collection
    (`INV-CCH-24`); and, per ccpool role, the orphan reconcile (`INV-CCH-18`). It applies the rules of those
    invariants unchanged; this invariant adds only where and when they run.
  - **A closed-bead session that holds work is kept.** The closed-bead reconcile, in every pool,
    MUST NOT tear down a session whose worktree is dirty, or holds a commit beyond its upstream
    (or, with no upstream, beyond the canonical clone's HEAD), or whose state it cannot read. It
    keeps the session and examines it again on the next run, except that a keep for work the
    reconcile actually read (uncommitted entries or commits beyond the upstream, never an
    unreadable worktree) is remembered per pool: while the worktree's git state is unchanged (its
    HEAD, index, branch and remote-tracking refs, repository config and top directory, read from
    file stats with no git process) and the record is under 6 hours old, the janitor's walk skips
    the candidate without a git or bead call and counts it as `cached`, so a pool of many kept
    sessions is walked within a role's share instead of being cut on most runs. A change to that
    state, or an older record, brings the candidate back to a full examination; a dispatch's
    capacity-pressure reconcile and the default pool never use the record. A role pool takes only this
    clean-and-pushed check; the 7 day idle wait stays specific to the default pool, whose rows may
    belong to a person. The pool-level passes
    run once per distinct pool however many roles share it, including a role on the default pool
    and a role whose own pool is unset.
  - **Single-flight.** At most one janitor run is active on a machine. A run that finds another
    active MUST do nothing, report that one is already running, and end as a success, never as a
    failure.
  - **Bounded.** A run has a wall-clock deadline, shorter than the interval at which it is
    scheduled, and each role gets a share of it, with the role the run starts on rotated between
    runs, so one slow role or one slow worktree cannot starve the others on every run. A run that
    reaches its deadline returns what it did and ends as a success; the outcome is in its record.
    A role whose own share expires mid-pass also ends the run as the deadline outcome even when the
    whole run is well inside its deadline, and the record names those roles (`roles_cut`), apart from
    the roles never reached (`roles_skipped`).
    Each pass is best effort: a pass that fails does not stop the others.
  - **Observable.** Every run records one event naming the run's outcome (completed, skipped
    because another run was active, or deadline reached), each pass's elapsed time and the count of
    things it reclaimed, and emits a heartbeat the operator can alert on (a last-success time, the
    run's duration, per-pass error and reclaim counts). A janitor that stops running MUST be
    detectable as stale. The heartbeat is published as gauges through the generic gauge emitter of
    `ccpool` (the handler itself carries no telemetry client): last-success time (moved only by a
    completed run), a per-role last-success time (moved for each role that ran all its passes inside its own share, so a run ended as deadline by one slow role still shows the others were swept), run duration, whether the run hit its deadline, and per-pass error and reclaim
    counts, each pushed once per run that was not skipped. Each orphan reclaim or hard stop also
    publishes the time of the latest such event per role and kind. Three alerts watch the heartbeat:
    neither a completed run nor a finished role for three intervals, three consecutive deadline runs, and a pass failing on
    every run or nothing reclaimed for hours while a pool has no free slot.
  - **Progress counters.** A run MUST also record, per pass and per role (a pool-level pass under
    the role that ran it), how many candidates it saw (`candidates`), examined, skipped as cached
    (`cached`), kept, removed and did not reach (`unexamined`), so a run that reclaimed nothing can
    be told from one that was stuck. They add up: `candidates = examined + cached + unexamined`
    and `kept + removed <= examined`. They are written into the run's record and published
    as gauges (`ccpool_janitor_candidates`, `_examined`, `_cached`, `_kept`, `_unexamined` by pass
    and role). A pass MAY also record the milliseconds of its phases (`list_ms`, `probe_ms`,
    `scan_ms`, published as `_phase_seconds` by pass, role and phase) and the age of its
    longest-waiting unreached candidate (`ccpool_janitor_oldest_unexamined_age_seconds` by pass);
    no pass records either today, since the worktree sweep that did was removed. The fourth alert
    fires when that age stays above two hours. A fifth alert fires when, for one pass and role, at least
    six runs in a row over two hours saw candidates and examined or skipped none of them, and a
    sixth when more than a quarter of the passes over six hours spent 55 seconds or more in the
    list phase (the session list is killed at 60 seconds). Their thresholds and the steps to take
    are in `docs/runbooks/ccpool-janitor-progress-alerts.md` of the repository.
  - **Self-description.** The janitor also publishes information about the handler's own system,
    through the same gauge emitter and best effort. **Build information.** After a run's outcome,
    duration and heartbeat gauges are settled, every run that
    was not skipped MUST publish `ccpool_build_info` with value 1 for two components: label
    `component="pg-router-handler-ccpool"` with the handler's own stamped version (`dev` when
    unstamped) and `component="ccpool"` with the output of `ccpool version`, read once per run
    (`unknown` when that fails, which MUST NOT fail the run), each with a `version` label.
  - **Dry run.** An operator MUST be able to ask a janitor run what each pass WOULD reclaim,
    without it reclaiming anything.
  - **Capacity pressure in a dispatch.** A dispatch handles its role's orphans first (`INV-CCH-18`).
    It then checks capacity (`INV-CCH-6`). When the pool is full and no usage limit is in force, it
    MUST run the closed-bead reconcile of its pool once and re-check capacity once: if a slot is now
    free it proceeds, and if not it declines exactly as a full pool always has, with the same
    decline reason and kind, the decline's error text (logged; an at-capacity reply carries no detail on the wire) saying that a reconcile was tried. It MUST NOT loop. A
    reconcile that cannot run, or that errors, still ends in that clean decline. Because a pool that
    stays full would otherwise pay the reconcile on every re-offer, a decline-time reconcile that
    found nothing MUST be remembered per pool for a short interval (launch configuration key
    `declineReconcileMinInterval`, 30 seconds by default, zero disables), and a decline inside the
    interval MUST NOT reconcile again. A dispatch MUST NOT run the default-pool stale-session pass
    or the lock-file collection.
  - **Boot.** The daemon starts no role's dispatch behind a startup hook: the handler's startup
    hook (`postStartup`) validates the request, starts one janitor run without waiting for it, and
    replies `ok`. The single-flight rule makes that run harmless beside the scheduled one. What
    protects a role's first dispatch after a boot is the capacity-pressure reconcile, the inline
    orphan unit and that janitor run.
  - **Scope.** The janitor and its schedule are required on macOS only; no Linux supervisor is
    required of the handler or the daemon.
  - **Why.** The inline passes ran before every dispatch and at every boot: four roles hit the
    five-minute startup bound at one boot, a dirty worktree was re-examined with `git status` 271
    to 508 times, and only the closed-bead reconcile was often productive (339 dispatch-time hits
    against 3 leaked worktrees, 17 stale locks and 0 orphans in the same period). Operator ruling
    (Phillip, 2026-10-30), verbatim: "proceed, don't worry about linux machine support for the
    handler/daemn", given in reply to the plan and to a recommendation to approve this change;
    orphans stay inline as one unit (verbatim: "do the orphan processing as one unit of work
    before"). Epic `pg2-fx5x0l`; see ADR 0117.

- **`INV-CCH-42`** <!-- uuid: 6367534b-8f64-4fcc-95f9-cc41837d1d76 --> — a dispatch for a `close-or-triage` role (the escalation triager, which works a bead it does
  not claim) is FINISHED when the bead, as re-read, meets ANY of these conditions, and in no other case:
  - **Closed.** The bead is `closed`.
  - **De-escalated.** The bead no longer carries `escalated` (the triager removed it, as a hand-to-human does).
  - **An open blocker.** The bead is still open and has an open `blocks` dependency (the triager asked for context by filing a
    request that blocks the bead). The dependency is read from the single-bead read, as for the release completion of
    `INV-CCH-28`.
  - **A future deferral.** The bead has a `defer_until` later than now (the triager answered "not now").
    A bead left open that is blocked or deferred to a future time MUST NOT be treated as a failed dispatch: the role's failure
    action (the `human` label) MUST NOT run for it. A new comment alone is NOT a finished condition: a comment-only triage
    leaves the bead ready and escalated, and the dispatch feed only re-emits a bead that leaves and re-enters the ready set, so
    such a bead would wait for an outside edit. A bead deferred to a past time and still escalated is NOT finished either. A
    hand-back of an open bead the dispatch had seen claimed also finishes it, as for `close-or-handback`. A dispatch that ends
    without a finished condition is settled by `INV-CCH-45`. The completions `close-or-split-triage` and `close-or-release`, and
    the dispatch precheck of the `triage` kind, are unchanged by this invariant (the precheck already declines a blocked or
    deferred bead and writes nothing).
- **`INV-CCH-43`** <!-- uuid: 5d0c3a3e-7a4e-4b8e-9d57-2f6c1e0b7a91 --> — a dispatch for a `close-or-handback` role MUST tell a close from a hand-back,
  and MUST count the hand-backs of one bead so that a bead nobody can finish stops being offered.
  A hand-back is the bead read `open` after the worker was seen to claim it (the completion of
  `INV-CCH-28`'s sibling mode); the completion check MUST name the kind of completion (closed,
  handed back, or another done-outcome of a triage mode), not only whether the bead is done.
  - **Record.** For each hand-back the handler MUST classify why, once, with `INV-CCH-9`'s one
    classification: the bead's latest comment first (a first line `HANDBACK reason=<git-auth|
permission-denied|needs-person|transient|other>: <one sentence>` states the reason and is read
    before any error text; `other`, an unknown reason, or a comment without that line is classified as
    raw text), and, when that comment yields `unknown`, the signature captured from the session's
    transcript and exit facts before any teardown. It MUST write one `dispatch_end` record (`INV-CCH-35`)
    with outcome `handed-back`, the `failure_signature` and redacted `signature_evidence`, whether the hand-back was
    counted, whether the branch moved, the strike count and whether the bead was escalated, and the
    dispatch's report MUST carry the `handed-back` verb (plus `escalated` when it escalated). The
    handler has no metrics emitter (`INV-CCH-10`'s telemetry note): the per-signature count is the
    `dispatch_end` records, not a counter.
  - **Strike.** The handler keeps no database; the record is bead state. On a hand-back whose signature is
    not `git-auth` the handler MUST read the head of the bead's work branch and compare it with the
    `handback_head` metadata stamped at the previous hand-back. The first hand-back of a bead MUST
    only stamp. A hand-back at the SAME head is a no-progress strike: one `handback:<session>` label per
    session, so a repeat is idempotent and two racing writers cannot lose a count. A hand-back at a
    DIFFERENT head advanced the branch: it MUST remove every `handback:` label and re-stamp, and MUST
    NOT count a strike. A bead with no work branch to find has head `none`, which equals itself. A
    close MUST remove every `handback:` label.
  - **Escalation.** At 2 strikes (2 consecutive hand-backs with no progress) the handler MUST write one
    findings comment (the signatures of the hand-backs and each unpushed commit named by
    `git patch-id --stable`, never by commit id) and then, in ONE update, add `escalated` and release the claim. It MUST NOT add `human`
    (only the escalation-triager hands a bead to a person). The escalation is the one path of
    `INV-CCH-7`'s death escalation (`EscalateAndUnclaimHeld`); there is no second.
  - **Exemptions.** A hand-back whose signature is `git-auth` MUST count no strike and MUST NOT change the
    stamp: the cause is the origin's login, handled by the hold of `INV-CCH-10`. A claimed session's death on
    `git-auth` MUST likewise add no `human` or `escalated`.
  - **Pool-evicted.** A hand-back MUST NOT clear the `pool-evicted` strike (`INV-CCH-7`); only a close does. A
    hand-back is not a success.
  - **Worker prompt.** The worker prompt states the first line above and, for `needs-person` and
    `permission-denied`, has the worker escalate (one update: `escalated`, open, unassigned, after its comment)
    instead of releasing; `transient` and `git-auth` stay a plain release. The handler count is the backstop.
  - **Ruling (Phillip, 2026-12-16, interactive session abdcfbff-0eab-4a79-b7ea-d44e1b9cc585, answering the three
    questions of the decision bead), verbatim: "do the recommendations".** Applied as: (1) Threshold:
    escalate after 2 consecutive hand-backs with no progress (no new commit on the bead's branch), labelled
    `escalated` so the escalation-triager takes it. (2) git-auth hold: 30 minutes, doubling to a 4-hour cap
    while git-auth repeats; the existing origin-unavailable alert fires. (3) Worker prompt: escalate for
    needs-person and permission-denied reasons, plain hand-back for transient and git-auth; the handler counter
    stays as the backstop.
  - **Resolves a deferral.** `docs/superpowers/specs/2026-06-11-pr-pool-worker-contract-design.md` deferred a
    "Re-dispatch-loop guard for repeated no-progress hand-backs (permissive for
    now; `bd ready` sorts by priority, so revisit if a livelock is observed)". The livelock was observed (a fix committed 2026-12-03 06:28 and five worker sessions that each
    failed to push and handed back); this invariant is that guard.
- **`INV-CCH-44`** <!-- uuid: 7c1a5b08-2a34-42ea-af86-cffa40f1c723 --> — a dispatch of a session-backed role (drain, worker,
  feedback, review, the triagers) that completes without error MUST end with exactly one result verb in its
  report, with a `bead` ref to the dispatched bead, so the dispatch log's `actions` field says what the dispatch
  did. The handler MUST derive the verb from the bead's observed end state (the completion kind of
  `INV-CCH-43` and the bead's final status and labels against its labels when the wait began); no agent prompt
  states or writes it.
  - **Verbs**, first match wins:
    - `closed`: the bead is closed.
    - `handed-to-human`: the bead ended carrying `human` or `attention` and did not at the start.
    - `escalated`: the bead ended carrying `escalated` and did not at the start, or a triage role
      (`close-or-triage`, `close-or-split-triage`) ended its dispatch with the bead still `escalated` (a blocker,
      a deferral or a comment).
    - `handed-back`: the worker released the bead open or deferred, or a `close-or-triage` role took `escalated`
      off a bead that was open. A `close-or-handback` hand-back keeps its own report of `INV-CCH-43` (`handed-back`,
      plus `escalated` when it escalated).
    - `no-op`: none of the above, or no bead read to compare.
  - **Failures** keep the verbs of `INV-CCH-7` (`unclaimed`, `escalated`); a dispatch that failed MUST NOT also
    report a result verb.
  - **Metric.** The router counts each reported action per role on
    `pg_router_role_dispatch_actions_total{role,verb}` (a verb that is not a short lower-case tag reports as
    `other`), so a per-role outcome rate is a query, not a log read.
- **`INV-CCH-45`** <!-- uuid: 389c2e75-decd-47d5-aebc-521793955bac --> — every `close-or-triage` dispatch, on EVERY end (the session
  ended not-done, the wait ran out, the session died of any cause, a ccpool eviction of the session, a handler loss or orphan, a
  failed nudge send, a retryable precheck decline), MUST leave the bead in a state that guarantees it comes back: closed,
  de-escalated, blocked by an open blocker, deferred to a future time, or handed to the operator. The role's `on_failure` and
  `on_death` MUST NOT run for such a dispatch (a triager is never parked as `human` by the failure path).
  - **Blocks and waits.** A block returns when its blocker closes, so a triager MUST block only on a bead some queue will work
    (not `human`, not deferred far out, not itself escalated). A wait is a dispatch that ends with the bead deferred to a future
    time, by the triager or by the fallback below; a block is not a wait. A wait MUST outlast at least one poll of the dispatch
    feed, which re-emits a bead only when it leaves and re-enters the ready set.
  - **Stored shape.** Every deferral the handler writes (the end fallback, the send fallback, the death fallback, and the
    counting of a triager's own deferral) MUST store the bead as `status=open` with a future `defer_until`, written in the SAME
    `bd update` as `--status open --defer <absolute UTC time>`. A bead stored as `status=deferred` is never woken by the
    server-mode tracker when its date passes, so it would leave every queue and the dispatch's promise that the bead comes back
    would be broken. An open bead with a future `defer_until` is hidden from `bd ready` until the date and listed again after it,
    with no wake step. A triager's own deferral that was stored as `deferred` is rewritten as `open` by the count.
  - **End fallback.** When the dispatch ends with none of those states, the handler MUST defer the bead by the role's
    `waitFallback` (default 6 hours) and then comment, in ONE shared write sequence, run once, after the session has been settled and
    closed: (a) read the bead and proceed only if it is open, or deferred to a past time, unassigned, labelled `escalated` and
    without any human-family label; (b) ONE update that sets the deferral, the wait counter and the clock stamp, guarded on the
    status it read and on no assignee; (c) only if (b) succeeded, a comment naming the end, the deferral and the wait number. A
    guard that no longer holds, or a dispatch whose session a newer dispatch took over, writes neither the update nor the
    comment. A death on a usage limit or an API outage defers the same way but is not counted as a wait; it is counted as a retry
    (see the retry bound below).
  - **Send fallback.** When the nudge never took (a real send failure, whether the prompt was not ingested or the send errored) or
    a retryable precheck decline ends the attempt before any model turn, the handler MUST run the same guarded write sequence
    with the role's `sendRetryDefer` (default 30 minutes, at least `minWait`) as the deferral. The deferral is not a counted wait
    and does not write the clock stamp. The router's own retry of the event is then declined as moot by the precheck, and the
    bead's return brings a fresh event. A decline that yields to a live session (an attempt of the bead already in flight, an
    unreadable pool) or absorbs a duplicate event's turn in progress MUST write nothing, so a redundant event never defers a bead
    under a live session.
  - **Orphan.** When the orphan reconcile reclaims the idle session of a `close-or-triage` role (the handler that supervised it is
    gone), it MUST first read the bead afresh and apply the completion rule: a bead not done gets the end fallback as a counted
    wait; a bead the triager itself deferred to a future time gets the counted increment and the `minWait` lengthening
    that the end of the dispatch would have given it; a bead closed, de-escalated or blocked is left untouched.
  - **Retry bound.** The bead metadata `pg_router_triage_retries` (an integer, written only by the handler) counts the deferrals
    that are not counted waits: each send fallback and each end fallback of a death on a usage limit or an API outage increments
    it. It resets to 0 when a launched dispatch ends in anything but such a deferral (a counted wait, a block, a close, a
    de-escalation or a hand-back); a death on a usage limit or an API outage increments it and does not reset it. When an increment
    would exceed the role's `maxRetries` (default 24, about twelve hours of send failures at the default deferral), the handler
    hands the bead to the operator with the same writes as the wait bound (`human` and `attention` added, `escalated` removed, the
    deferral cleared with the status set to open when the bead was deferred, both counters reset) plus the `stale-escalation`
    label.
  - **One count per session.** Every counter write also records the external id of the session it counted in the bead metadata
    `pg_router_triage_counted_session`, and an increment for a session already recorded there is skipped, so the end of a dispatch
    and the orphan reconcile cannot both count one wait after a lease lapse.
  - **Wait counter.** The bead metadata `pg_router_triage_waits` (an integer, written only by the handler) counts waits: the
    fallback's counted deferrals and a triager's own deferral, which the handler detects after the dispatch and counts in the same
    update that lengthens a deferral shorter than the role's `minWait` (default 10 minutes) to that minimum. It resets to 0 when the
    dispatch ends with the bead closed or de-escalated. Up to `maxWaits` (default 3) counted waits are allowed; the dispatch that
    would be the next hands the bead to the operator instead: it adds `human` and `attention`, removes `escalated`, clears the
    deferral (setting the status to open when the bead was deferred), resets the counter and comments the waits.
  - **Clock stamp.** The handler writes `pg_router_triage_last_at` (the time, RFC 3339) when the dispatch launches its session and in
    every counted settle write, so a watchdog can see that the bead is being worked. The launch write queues one redundant event for
    the bead; the router declines that event while the session is in flight, or as moot once the dispatch has settled.
  - **Configuration.** The role's `waitFallback`, `minWait`, `maxWaits`, `sendRetryDefer` and `maxRetries` are optional keys of its
    configuration with these defaults; a role of this completion MUST NOT set a finite tokens, cost or time budget, so the budget watchdog cannot stop a
    triager outside this path (the pool-wide thresholds every ccpool role carries are not a budget).
- **`INV-CCH-46`** <!-- uuid: 9b1fc70b-e3a0-4625-bcca-731054c212a5 --> — when handler code decides, with no agent involved, to stop
  work on a bead (a code-written stop), the handler MUST file ONE support-request that blocks that work
  bead, verify the blocking edge, and only then release the claim; in normal operation it MUST NOT write
  `escalated`, `human` or `attention` on a work bead. This invariant is the one definition of that contract;
  `INV-CCH-7`, `INV-CCH-11`, `INV-CCH-12`, `INV-CCH-13`, `INV-CCH-28` and `INV-CCH-29` name the stops and
  hold only what is particular to each. Operator ruling (Phillip, 2026-12-08): the stops router code writes
  with no agent involved MUST move to the same model as the stops an agent writes.
  - **The eight causes.** Each stop carries exactly one cause (the request's `stop_cause`), a kind and a
    starting rung:

    | Cause                | Kind       | Starting rung | Claim step, after the edge is verified                                                                                                                                                       |
    | -------------------- | ---------- | ------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
    | `budget-stop`        | `fault`    | `escalated`   | Guarded release. A bead found closed gets no write and no release                                                                                                                            |
    | `session-died`       | `fault`    | `escalated`   | Guarded release. A failed release keeps the `death_release_failed` record of `INV-CCH-7`; the bead stays claimed and blocked                                                                 |
    | `session-timeout`    | `fault`    | `escalated`   | None: the claim is kept, as before                                                                                                                                                           |
    | `needs-input-stall`  | `fault`    | `escalated`   | The session is closed first (`INV-CCH-29`); then the release of the role's own claim                                                                                                         |
    | `unclaimed-end`      | `fault`    | `escalated`   | None: there is no claim. File only if the re-read shows the bead still `open` and unassigned; otherwise write nothing but one `support_request_skipped` record, reason `not-open-unassigned` |
    | `pool-eviction`      | `fault`    | `escalated`   | Guarded release. The strike is decided BEFORE the release: its label is written before the request is created and stays whatever the filing outcome                                          |
    | `split-unsplittable` | `question` | operator      | Guarded release of a held claim, then `needs-split-review` removed LAST (the completion signal)                                                                                              |
    | `split-failed`       | `fault`    | operator      | As `split-unsplittable`                                                                                                                                                                      |

    The starting rung depends on the cause and on whether the role is a triage role (a role whose name
    contains `triage`). Every stop of a triage role starts on the operator rung, so a stop never routes back
    to the triager that stopped. The rung is one table keyed by cause and by that role test, so a later
    ruling changes one entry. Operator ruling (Phillip, 2026-12-08, verbatim, answering whether the stops
    other than the budget stop should start with the triager, as the budget stop does, instead of going
    straight to the operator as before): "escalted is fine". A request on the `escalated` rung carries the
    label `escalated` and no other rung label; a request on the operator rung carries `human` and `attention`.
    A triage role's own budget stop on a work bead that carries neither `escalated` nor a human label (the
    split triager's bead, which carries `needs-split-review`) is the `budget-stop` cause on the operator rung,
    and the label only decides whether `needs-split-review` is removed last.

  - **The sequence.** A stop re-reads the bead with a single-bead read, then:
    1. A closed bead gets no write.
    2. A bead that is itself a support-request is handed up, not filed against: a request carrying neither
       `escalated` nor `human` gets `escalated` added (and a held claim released in the same update); one
       carrying `escalated` gets `human` and `attention` added and `escalated` removed; one already carrying
       `human` changes no label. The stop is ONE comment on the request and its body is not rewritten. A
       hand-up that fails is an ordinary failed label write: it is logged, changes no claim and the next
       dispatch repeats the stop.
    3. A work bead that already carries `escalated` or a human label (an unconverted bead, or one written in
       degraded mode) gets the label write the case made before support-requests existed and nothing is
       filed; one `support_request_skipped` record, reason `labeled-work-bead`, is written. This keeps a
       closed request from returning the bead to the triager's queue at its stop count.
    4. A tracker that has not registered the type `support-request` takes degraded mode (below).
    5. Otherwise the handler lists the bead's blockers (every blocker, open and closed, with type and status)
       and keeps the support-requests with this stop's cause (the request's `stop_cause`). An open one is
       reused and nothing is created. A closed one that was not withdrawn is an earlier response (repeats,
       below). With none, or only withdrawn ones, a new request is filed on the starting rung.
    6. The new request and its blocking edge (the work bead is blocked by the request) are created in ONE bd
       call. After a reuse or a failed create the handler reads the work bead's dependencies and adds the edge
       with a separate call only when it is missing. It then reads the work bead and the request back.
    7. Only when the read-back shows an open `blocks` dependency of the work bead on the request does the
       case's claim step run (table above). The release leaves the work bead `open`, unassigned and without
       `escalated`, `human` or `attention`, and MUST NOT set its status to `blocked`. A guarded release is the
       update that requires the holder it observed and the status `in_progress`.
    8. One event-log record and the dispatch's report (below).
  - **The request.** The edge is the only link between the work bead and the request: no metadata names the
    blocked bead. Its metadata is `kind`, `filed_by` (always `pg-router-handler`), `stop_cause` (one of the
    eight causes) and `stop_session` (the pool session's external id). Its priority is the work bead's and
    its title is one line that is the ask. It carries exactly the labels of its rung plus the plain label
    tokens of the role's `request_labels` setting, and no label copied from the work bead (operator ruling,
    Phillip, 2026-12-09, verbatim, on how a support-request gets its labels: "i think we are over complicating
    this. don't copy anything, but let the agent specify which additional labels to add to it."). The handler
    has no agent to name labels, so a role's configuration does; a token that is not a plain label, or that is
    `escalated`, `human` or `attention`, is a load error of the role. The handler never attaches a stopped
    bead to another bead's request, never folds, never declines a request and never sends one back; only the
    operator refuses. A request MAY be filed against a bead that has open children, which then wait while it
    is open. All bead-derived text reaches `bd` as discrete arguments or on standard input, never through a
    shell.
  - **Repeats.** Among the work bead's support-request blockers with the same cause, a closed one counts as
    an earlier response only when its resolution is not `withdrawn` (a withdrawn request comes from a filing
    failure, a work bead that closed or a review bead that was reopened, and answered nothing). When a counted
    one exists the new request starts on the operator rung, a closed request the operator declined counting
    like any other response, and no limit applies to how many are filed. Nothing links the two requests but
    the body, which says what the earlier request asked, what the response was (its close reason, bounded) and
    that the same stop happened again with the new evidence; the earlier request's id is a reference only.
  - **The body.** The ask comes first. A fault carries its evidence, including a freshness line that is
    mechanical because code runs no probe: not probed, filed by router code, and the bead's status, assignee
    and labels as read at filing. The responder MUST be able to understand the fault and respond without
    opening the work bead, a transcript, the event log or a checkout: the relevant part is copied in, never
    only a path or an id. The body names the work bead (id and title) as a reference and MUST NOT copy its
    description, acceptance criteria or comments. It states in one fixed sentence what closing the request
    leads to: the work bead returns to the work queue and a new session starts on it. Per cause the evidence is
    the stopped session's facts (id and role, start and last transcript write, close reason and exit facts,
    failure signature with its evidence, last assistant message, last tool call and whether it returned) and
    the work's facts (worktree, branch, commits ahead with their subjects, dirty state, changed files), plus
    what is particular to the cause: the limit hit, used and cap and whether progress was made
    (`budget-stop`); the wait bound and the session's last observed state, with a warning that releasing a
    live session's claim lets two sessions work the bead (`session-timeout`); the pending tool call, the
    permission mode and the role's grants (`needs-input-stall`); the status, assignee and labels at each end
    (`unclaimed-end`); both close reasons and the pool's limits (`pool-eviction`); the split triager's
    self-contained reason and the options with a pro and a con each, with no recommendation
    (`split-unsplittable`); the error text and each created child's id, title and edges (`split-failed`).
    Every copied text part is cut at 2000 bytes and ends with `[truncated]` when cut, at most 20 commit
    subjects and 50 changed file names are copied, and a cut list ends with one line saying how many more. A
    part of the evidence that cannot be read becomes one line saying so and never blocks the release.
  - **Comments on the stop that files.** The stop's record is in the request, so on a stop that files (or
    reuses a request) the handler MUST NOT write the comments it wrote before: the budget stop's
    interruption, count and threshold comments (the stop is counted first), the park note of a death and of a
    stall, the release comment of a pool eviction, and the split outcome comment. A reused request gets the
    stop's record as ONE comment on it. The same comments are still written on an earlier retry below the
    threshold or strike count, and in degraded mode. The `budget-stop:<session>` label and every strike label
    are still written on every stop, and they stay on the work bead as counters.
  - **Degraded mode** is the fallback to the previous behavior, with one ordering fix. Its reason is
    `type-unregistered` (the tracker's registered types, read through the role's bd runner before the create,
    do not name the type) or `file-failed` (the create, the edge or the read-back failed, or that read itself
    failed or could not be understood). The handler writes the labels the case wrote before, with that case's
    comments; for a pool eviction it adds `human` and releases in ONE guarded update, so the label is never
    written after the release, and a stale guard writes neither. On a failure it first tries, best effort, to
    close each stray request it created with the resolution `withdrawn`, and it MUST NOT count a withdrawn
    request as asked on a later stop; when one cannot be withdrawn it writes ONE comment on the work bead
    naming it. Each use is one `support_request_degraded` record. The label writes of the previous behavior
    remain in the handler for this path and for a work bead that already carries those labels.
  - **A failed or interrupted sequence is safe to re-run.** A stop that dies after the create but before the
    verified edge leaves a request that blocks nothing: the next stop of the same cause finds no blocking
    request and files a new one, and a sweep withdraws the stray. A stop that dies after the edge but before
    the claim step leaves the bead blocked and claimed: the next dispatch reuses the open request and then
    performs the claim step. The claim step failing keeps the behavior of its case and never undoes the
    request. The release is never earlier than the verified edge.
  - **Resolution.** The handler records a request's `resolution` (with `responder` set to `agent`) before it
    closes it, and does not close a request whose metadata write failed.
  - **Observability.** `support_request_filed` is one record per filing or reuse (role, bead, session, cause,
    rung, request id, `reused`, `repeat`); `support_request_degraded` one per use of degraded mode (role,
    bead, session, cause, reason, and `unwithdrawn` when a stray could not be withdrawn);
    `support_request_skipped` one per stop that files nothing (reason `labeled-work-bead`, or
    `not-open-unassigned`). A hand-up writes no `support_request_filed` record. The dispatch report keeps its
    boolean `escalated` ("the bead was put on the escalation path", also true in degraded mode) and gains the
    request id in `support_request` when one was filed or handed up.
  - **Queries are unchanged.** The open blocking edge keeps the stopped bead out of any ready query, so the
    work roles' discovery queries keep excluding both label sets (they now catch only degraded mode and
    unconverted beads), and each MUST remain a ready query, since a list query ignores blockers. A request
    that closes returns the work bead to the queue.
