# Invariants — ccpool

Rules this set's implementation MUST hold, following the behavior-docs method
(`phillipgreenii-nix-agent-support · behavior-docs/docs/behavior`). Names are namespaced by topic
(`INV-3`) since this set cites the method, and — because ccpool has no pg-router edge by design
(D2) — every clause here is restated at ccpool's own floor: no `owner`/`role`/`item`/`claim`/
`tracker`/`Callback` vocabulary, and no pg-router citation.

## Pool (`INV-POOL-*`)

- **`INV-POOL-1`** <!-- uuid: b9bdb506-7898-4040-98d6-c537cadf2494 --> — **A pool is a directory.**
  Its identity and its runtime substrate both derive from that one canonical location, so two
  pools MUST NOT share a substrate. The guardrails a pool establishes at launch (isolation, the
  autonomous-mode question block) MUST NOT be weakened by a session-level setting.
- **`INV-POOL-2`** <!-- uuid: c6506508-a27c-44ee-9901-f9eda11ba61c --> — Every pool MUST
  self-register in a machine-wide registry at creation, and a periodic, timer-driven sweep MUST
  reap every registered pool per its own policy — independent of whether anything is actively
  dispatching to it. A registry entry whose pool no longer exists MUST be discarded without
  touching any other pool's data.
- **`INV-POOL-3`** <!-- uuid: 422e92cd-079c-430f-98b3-2bdc76f6fb7d --> — Cap eviction MUST count
  only live sessions not spared for a human, MUST close only sessions whose turn has ended (idle,
  errored), oldest-activity first, and MUST leave the pool above its cap when only spared or
  still-working sessions remain (ADR 0072). A session belonging to a run that no longer exists
  MUST NOT accumulate across restarts; the next sweep MUST reclaim it.
- **`INV-POOL-12`** <!-- uuid: 3d7a9c52-6b1e-4f08-8a47-c2e5b9d01f36 --> — **A closed session that
  is still running MUST be closed again by the next sweep.** When a live row already carries a
  close reason and close time and its turn has ended (`idle` or `errored`), the sweep MUST finish
  the close at once, keeping the row's close reason, instead of waiting for the idle timeout; this
  covers a close that was interrupted after the exit was delivered and a close whose session
  survived it. Activity after the close MUST NOT spare the row: background work of a closed
  session (subagents, background shells, monitors) keeps delivering task notifications that advance
  the row's last activity. Only a launch or resume after the close (a run that started after the
  close time) makes the row open again and exempt. A `needs_input` row (`INV-POOL-3`), and a
  starting, ready or working row, MUST NOT be closed by this rule.
  A close MUST also end the session's whole process group: after the terminal session is torn
  down, any process of the group still running MUST be sent SIGTERM, and SIGKILL if it outlives a
  bounded grace, and the close MUST record which ended it (or that none was needed). A sweep MUST
  likewise end the process group of a session ccpool closed (or whose record is gone) when its
  terminal session is no longer live, so a session hung on background work never outlives its
  close. A sweep MUST NOT signal a process group that holds a tmux process: the pool's terminal
  server keeps the launch arguments of the first session started on it, so it can carry a closed
  session's identifier while other sessions still run on it, and ending its group would kill them
  all.
  A close MUST also end a session whose process has died but whose terminal session still
  exists (it can hold background children), not only a session that still runs.
- **`INV-POOL-9`** <!-- uuid: 5c0e0d3a-8f4b-4f0e-9a52-3b7c1d6e2a91 --> — **A closed session record
  MUST NOT be kept forever.** "Closed" is derived: a record is closed when its close time is at or
  after its last activity, and reap MUST NOT rewrite any stored state to say so (ADR 0015, ADR
  0086). Once the session is no longer live and its close is older than the pool's closed-row
  retention (default 7 days; 0 disables), the sweep MUST delete the record, finishing its open run
  first and re-checking under the session's lock, and MUST leave the conversation transcript alone.
  A record whose session died without anyone closing it MUST NOT be deleted by this rule, and a
  dead `needs_input` record keeps its own path (ADR 0086). The cap is unaffected: it counts only
  live, non-spared sessions (`INV-POOL-3`, ADR 0072). (ADR 0119)
- **`INV-POOL-10`** <!-- uuid: 8e2b6f14-1c7d-4a3e-b0d9-6f5a4c9e7b28 --> — **The status metric MUST
  separate dead records nobody closed from dead records someone closed.** The per-state counts
  MUST exclude every dead closed record, so a not-live `working` count holds only records nobody
  closed. A per-pool count of records by kind (live, dead closed, dead unclosed) MUST be served
  alongside it. (ADR 0119, ADR 0086)
- **`INV-POOL-11`** <!-- uuid: 9cb167c9-b47d-4a3e-9b6d-8e5a2f1c7d03 --> — **A sweep MUST NOT ask
  the recorder again about a dead record whose conversation it recently confirmed present.** When
  the sweep finds a session no longer live, it checks that the conversation's original transcript
  is still present; once that check answers "present" for a record, the sweep MUST reuse the
  answer for the same transcript for one hour, across sweeps, and so a sweep over unchanged dead
  records MUST send the recorder no such request. Only a "present" answer is reused, and a changed
  transcript path invalidates it. An answer is never reused to keep a record whose check could not
  be made: a recorder that does not answer MUST read as "the recorder is not available" and the sweep MUST leave
  the record alone, never treat the conversation as gone (`INV-POOL-2`). A record whose original
  transcript disappears is therefore pruned at the first sweep after the reused answer expires.

- **`INV-POOL-13`** <!-- uuid: cb772e83-4930-497e-af37-3e39b0354c30 --> — **A pool's capacity read MUST NOT depend on the
  recorder, and every read that does use it MUST retry before failing.** Whether a session is
  recorded is the recorder's concern: the capacity read answers from the pool's own records and its
  terminal sessions alone, so it MUST succeed with the recorder unreachable, and no dispatch is
  refused up front for want of a recorder answer. A read that needs a recorded fact (a reply, a
  state, a resumable check, a delivery confirmation) MUST try again a bounded number of times with
  growing pauses, covering the connection handshake too, and MUST log each retry. When every attempt
  fails it MUST fail with an error naming the recorder as unavailable, never a guess, and never
  leave a half-started launch.
  - **Retry policy.** Every recorder read is tried up to 4 times (the first try included), with a
    pause of 500 ms before the second try that doubles before each later one, and each try has its
    own 30 s budget, the connection handshake included. Each retry MUST be logged as a warning
    (operation, attempt, pause) and counted in `ccpool_recorder_retries_total{op}`. When the last
    try fails, ccpool MUST log one error line ("recorder read failed after the last attempt") and
    count `ccpool_recorder_read_failures_total{op}`.
  - **Total cap and short budgets.** Every recorder read MUST also stop inside a TOTAL cap of 45 s
    (every try and pause included), applied even when the caller sets no deadline and set at one
    place, so a dead recorder never outlasts the janitor's 60 s per-call budget; a caller's own
    earlier deadline or cancellation still ends the retries at once. The resumable check
    (`OriginalsPresent`) runs under a per-row lock, so it MUST give up within 5 s, not the full
    cap, and not hold the row past it. The pre-delivery feed position taken by `SendWithConfirm`
    is best-effort: it MUST be tried for at most 5 s and a failure MUST NOT delay or block
    delivery (the send reports the confirmation as unknown instead).
  - **Final error text.** The error reads `<op>: the recorder did not answer after N attempts:
the recorder is not available: <cause>; ccpool reads session facts (replies, state,
resumability) from the recorder and does not guess; check that the recorder daemon is running,
then re-run the command`. It MUST match the "recorder not available" error for every cause,
    a slow handshake that missed its budget included, so callers classify it one way. `ccpool
reply`, `result` and `state` print it and exit 1 when the fact they need cannot be read.
  - **No refuse-early pre-gate.** ccpool MUST NOT add a recorder pre-check that refuses a
    command or a dispatch before the command's own reads run (a ping or hello before `reply`,
    `result`, `state` or a launch), unless the operator rules otherwise anew. Operator ruling
    (Phillip, 2026-11-17, verbatim): "ccpool shouldn't be worried aif the session is recorderd or
    not, that is the recorders job to figure out. if it can't connect to recorder to get is
    information, then it should have built in retries/failure recovery".
- **`INV-POOL-4`** <!-- uuid: 627882d5-f2ad-4be6-97be-f24e6963f0c1 --> — **A pool MUST NOT accept
  work while the account's usage window is at its limit.** Whenever the co-resident monitor's
  account-level usage surface (`packages/pa-monitor/docs/behavior · INTF-STATE`) reports the
  short (5-hour) block or the weekly window at its limit with its reset still in the future, a
  dispatch that would launch a session or deliver a prompt MUST be refused with its own distinct
  outcome — never conflated with busy (`INV-SESS-2`) — naming the window and when it resets, and the
  pool's capacity read MUST report no free slot and the limit, whatever its occupancy. This holds
  however the pool is driven, so a caller that re-offers work later is held until the reset. When
  the usage surface cannot be read, or reports a hit window with no known reset, the pool MUST
  keep accepting work: not knowing is never a refusal. (ADR 0080)
- **`INV-POOL-5`** <!-- uuid: d31042c8-954b-4156-abf3-8941935cccc6 --> — **A pool's per-session lock files MUST NOT accumulate
  without bound.** Each session id leaves one empty lock file in the pool directory; the sweep
  that reaps the pool (`INV-POOL-2`) MUST also remove a lock file, and MUST remove one only when
  ALL of the following hold: the name ends in `.lock`; the file's modification time and the
  timestamp embedded in the session id are both more than 24 hours old (an id carrying no
  parseable timestamp is never removed); no session row exists for the id, read again after the
  lock is held and immediately before the removal, so that a session being created cannot lose
  its lock; and the lock can be taken exclusively without waiting, so a lock held by any running
  operation is never removed. Removal MUST NOT weaken the lock's mutual exclusion: an operation
  that was waiting for a lock file at the moment it was removed MUST NOT proceed as if it held
  the lock, and MUST instead take the lock again on the file that now exists. Failing to remove a
  lock MUST NOT fail the sweep.
- **`INV-POOL-6`** <!-- uuid: 3d499bd3-7e63-4c2c-a526-25bf37ce83cc --> — **The agent executable a pool launches is opaque to ccpool.**
  A pool's own configuration names the executable that runs inside each of its sessions. ccpool
  MUST start exactly that executable, directly, with the agent's arguments passed to it unchanged
  and in order, and MUST NOT depend on what the executable is: it MUST NOT resolve it through a
  search path, probe its version, or check it before launching. The same executable is started for
  a brand-new session and for a resumed one, and it is read from the pool's configuration afresh
  on each call, so a configuration change takes effect on the next launch or resume.
- **`INV-POOL-7`** <!-- uuid: 7a1e4c52-9d3b-4f68-a2c7-5b0e8d194f36 --> — **The markers ccpool
  injects into a session's environment are a closed, listed set.** Every session a pool launches or
  resumes MUST be started with exactly these four markers, set after, and so overriding, any
  caller-supplied environment, and no others: `CCPOOL_EXTERNAL_ID` (the session's identity, which
  correlates the session's own signals to its record, so a caller MUST NOT be able to change it);
  `CCPOOL_POOL` (the pool's directory; present
  only when the pool is addressed explicitly rather than by default); and `CCPOOL_AUTONOMOUS`
  (`1`; present only for an autonomous session); and `GIT_OPTIONAL_LOCKS` (`0`, always, so a
  read-only git call made by a hook or plugin inside the session cannot take the repository's
  index lock). Separately, ccpool MUST blank — set to empty, never
  leave inherited — the five markers an agent uses to flag itself as a nested session
  (`CLAUDE_CODE_CHILD_SESSION`, `CLAUDECODE`, `CLAUDE_CODE_ENTRYPOINT`, `CLAUDE_CODE_SESSION_ID`,
  `CLAUDE_CODE_EXECPATH`), so that every session a pool starts is a top-level one whose
  conversation is recorded. Injecting any further marker is a change to this invariant first.
- **`INV-POOL-8`** <!-- uuid: e3b86f10-27c4-4a9d-8e51-c90d7a2b64f8 --> — **A launch MUST NOT wait
  out its full timeout on a launch that has already failed.** While a launch or a resume waits for
  its session to become ready, ccpool MUST also watch the launched process, and MUST arrange, from
  the instant the session is created, that a process that fails leaves its exit status and output
  behind to be read (so one that fails within milliseconds is no different from one that fails
  later). When the process ends before the session is ready, the launch MUST fail at once, and its
  message MUST carry the exit status, or the signal that ended it, and the tail of the output it
  last printed. A process that ended with status 0 before ready leaves nothing to inspect, and
  MUST be reported as having exited cleanly during launch; a session that has vanished MUST be read
  the same way. A launch that reaches its timeout MUST also carry the tail of the session's output.
  A process that is alive but never becomes ready (for example, sitting at a prompt) gives no such
  signal and ends only at the timeout. A launch that failed in either way leaves the session's
  record as it was, not ready, for the caller to clear. A resume is a launch for this purpose, and
  the executable is no more inspected by this watch than elsewhere (`INV-POOL-6`).

## Session lifecycle (`INV-STATE-*`, `INV-SESS-*`, `INV-CCPOOL-CWD-*`)

The two state vocabularies, the six store states, a session's dispatch/status/ingestion
obligations, and ownership of a session's working directory.

### The two state vocabularies (`INV-STATE-*`)

- **`INV-STATE-1`** <!-- uuid: c9bae1bc-6ee6-433b-a18d-3f51e6e9fc7f --> — **Store state and
  reconciled state are two named concepts and MUST NOT be conflated.** Store state is the last
  **observed turn outcome** — a fact recorded by the agent's own signals. Reconciled state is what
  the session is doing **now**, derived on read from liveness plus observation, and MUST NOT be
  cached: liveness is always re-derived, never trusted from a stored value. Any statement about "a
  session's state" MUST say which of the two it means.
- **`INV-STATE-2`** <!-- uuid: 08fcd6eb-2521-436e-960d-dce17b58f272 --> — Store state MUST be
  exactly one of six values, each obliging a consumer to a specific conclusion: **starting**
  (launch under way — MUST NOT be dispatched to); **ready** (accepted for input, nothing dispatched
  yet); **working** (a turn is in flight — a dispatch MUST be refused, `INV-SESS-2`'s busy
  reply); **needs_input** (alive, **non-terminal**, holding a question — **MUST NOT** be read as a
  failure; the work is neither done nor lost); **idle** (the last turn **ended** — means only "the
  turn is over," never "the requested work succeeded"); **errored** (the last turn **failed** —
  absent a failure reason (`INV-SESS-1`), a consumer MUST NOT infer which kind of failure).

### Sessions (`INV-SESS-*`)

- **`INV-SESS-1`** <!-- uuid: 17b28a64-7ee3-4962-ae95-f06c617f6a8a --> — The status surface's
  intended contract includes, alongside `errored`, a **failure classification** (at minimum:
  transient-infrastructure, rate-limited, terminal) and the failing turn's diagnostic text —
  together, the failure reason a consumer needs to tell retry-worthy from fatal. Until that field
  is realized (`## Realization gaps`), a consumer MUST treat `errored` as unclassified rather than
  guess a class. The runtime's own retry logic already tells a transient failure apart from the
  other two classes internally, so this gap is a persistence gap, not a classification one.
- **`INV-SESS-2`** <!-- uuid: 86a26bc7-1018-44d0-8ed7-cfb7ccf1d01a --> — **A session's status is a
  surface a caller reads; ccpool MUST NOT push it anywhere.** The caller polls `INTF-CALLER`'s
  status read whenever it wants an answer. A dispatch aimed at a `working` session MUST be met
  with a busy refusal: the caller is told busy, never queued or silently dropped.
- **`INV-SESS-3`** <!-- uuid: dc315663-564a-481c-a3e0-a911bb3d8aaf --> — A fire-and-forget dispatch
  MAY demand ingestion confirmation (the prompt was actually taken up), and an unconfirmed
  delivery MUST be reported as its own distinct outcome — never conflated with busy or with a
  plain timeout.

- **`INV-SESS-4`** <!-- uuid: 7994abf0-a943-479a-856b-99526f13a5f2 --> — Session metadata is an
  **opaque, caller-owned** key/value set. ccpool MUST NOT interpret a key's meaning; it MUST only
  store what a caller sets, return it uninterpreted, and let a caller filter sessions by it.
  Metadata a caller supplies at dispatch MUST be stored when the session's row is created, before
  ccpool waits for the session to become ready, so a session still launching, or one whose launch
  fails or times out, already carries it.

### Working directory (`INV-CCPOOL-CWD-*`)

- **`INV-CCPOOL-CWD-1`** <!-- uuid: 549deacd-8a8e-430b-b4d8-a29c17dce903 --> — A session's
  **working directory** is **caller-owned**. The dispatching caller MUST be able to state it
  explicitly per session, and ccpool MUST honour that value rather than substituting one of its
  own. Absent an explicit value, ccpool MUST fall back to a **pool-scoped configured default**,
  and failing that to the **invoking process's** working directory. The working directory is
  **decided once, when the session is created**, is **recorded on the session**, and is
  **immutable for the session's life**: resuming a cold session MUST relaunch it in its
  **recorded** directory and MUST NOT re-derive one from the resuming caller's environment. The
  pool's own **state location MUST NOT** be used as a session's working directory. (`ADR 0038`)

## Autonomous mode (`INV-AUTON-*`)

- **`INV-AUTON-1`** <!-- uuid: fbd37bcd-8c37-43ad-a2d4-91f23ebb43ba --> — A session dispatched
  **autonomous** MUST have its human-question channel **structurally removed**: an attempted
  question MUST be denied before it is ever posed, and the denial MUST carry a reason the agent
  inside the session receives, so it can adapt rather than conclude it has been abandoned
  (`ACTOR-CCP-AGENT`, `INTF-DENY`). The mode removes the **channel**, not the **state** — a
  session denied a question MAY still separately enter `needs_input` for an unrelated reason, and
  MUST still be notified per the ordinary rule (`INV-NOTIF-1`). Autonomous mode is set per dispatch
  by the caller and MUST NOT be assumed to persist across a relaunch that does not restate it.

## Budget observation (`INV-METER-*`)

- **`INV-METER-1`** <!-- uuid: 94cd77f1-9ff3-4cda-a65d-53ace679e48d --> — ccpool owns the
  **consumption meter**: a caller MUST be able to read a session's own resource consumption
  from ccpool, on demand (never pushed, as `INV-STATE-1`): the model, the four token totals (input,
  output, cache creation, cache read) and an **estimated** cost in integer USD cents at API list
  prices, priced per model and summed. A session with no transcript yet reads zeros, not an error.
  Policy over that reading — ceilings, wind-down, stopping — is the caller's, out of this set's
  extent: ccpool carries no cap, flag or stop for it. This
  per-session reading is distinct from the co-resident monitor's own **account-level** usage
  surface (`packages/pa-monitor/docs/behavior · INTF-STATE`, declared, not yet consumable
  either) — neither substitutes for the other.

## Notifications (`INV-NOTIF-*`)

- **`INV-NOTIF-1`** <!-- uuid: 3a56b9af-4209-4afb-9726-67a643535075 --> — ccpool MUST emit a
  notification on the **transition into** a notifying state, computed where every transition is
  observed (never sampled), and MUST NOT itself own delivery to the operator — the configured
  notifier owns that, and an absent or misconfigured notifier MUST NOT be read back as a defect
  in the transition itself.

## Trust and consent (`INV-TRUST-*`)

- **`INV-TRUST-1`** <!-- uuid: 80c7bc5c-0302-4c61-a2d5-31e6d0ba0973 --> — A session MUST NOT hang
  on an interactive trust or tool-consent gate the caller cannot see. ccpool MUST pre-establish
  folder trust for a session's directory before launch. An external tool server that directory
  declares but the deployment has not classified MUST NOT be left to an interactive prompt, and
  ccpool MUST NOT write any settings file to prevent that: the deployment keeps such servers out
  of an unattended session by launching the agent in its strict-servers mode (only explicitly
  named servers load), so the set of enabled servers has one source, the deployment's own
  configuration.
