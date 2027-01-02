# `--monitor-if-empty`

Read this when the session was invoked with `--monitor-if-empty` and the CLAIM query comes back empty, or when you resume as a wake of that monitor.

Accepted as one of this command's `$ARGUMENTS` (composes normally with the
narrowing arguments in "Optional scope arguments" below). It changes ONLY what
happens when the Main loop's atomic CLAIM query (step 1) comes back a
SUCCESSFUL empty result — no agent-workable bead was claimed, the exact
condition that otherwise means Goal met and STOP.

- **Flag ABSENT (default):** unchanged, byte-for-byte — an empty CLAIM result
  still means STOP, exactly as the command documents.
- **Flag PRESENT:** instead of stopping, ARM a recurring self-paced check and
  end the turn:

  ```
  Skill({ skill: "loop", args: "/pb:drain-beads --old --monitor-if-empty <carry
    forward any other $ARGUMENTS this session was invoked with>" })
  ```

  This is a deliberate DELEGATION, never a direct `ScheduleWakeup` call.
  `ScheduleWakeup`'s own tool description scopes it to `/loop` dynamic mode and
  explicitly says not to call it from a drain-beads/orchestrator session — this
  command MUST NOT call `ScheduleWakeup` directly, with or without this flag.
  Only the `loop` skill's own dynamic (self-paced) mode owns that mechanism: it
  arms the recurring `ScheduleWakeup` (a fallback-heartbeat-style delay) and
  re-invokes the SAME command text (`/pb:drain-beads --old --monitor-if-empty …`) on
  each wake (the restart carries `--old`, or a wake-up would switch loops), exactly as any other `/loop` dynamic-mode target.

  **On each wake** (this command running again, invoked by `loop`, from
  "Startup / resume" below): the CLAIM query in Main loop step 1 runs exactly
  as always.
  - Bead found → resume the normal Main loop on it. The flag has no further
    effect once work exists — it only changes what happens at an EMPTY
    result, and this wake's CLAIM already wasn't empty.
  - Still empty → take this SAME arm step again (re-invoke the identical
    `Skill({ skill: "loop", ... })` call) and end the turn. From `loop`'s own
    perspective this is just its next self-paced re-invocation finding
    nothing new; there is no bead work and nothing else to report this turn
    (a quiet re-arm — noop: true).

  A monitor armed this way MUST NOT survive past this session:
  `/pb:stop-draining-beads` and the `session-wrapup:wrap-up-session` skill each
  cancel it (`ScheduleWakeup({stop: true})`) as part of their own stop/close-out
  sequences, independently of each other — see those documents.
