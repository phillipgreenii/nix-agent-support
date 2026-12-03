# pg-assistants supervises on a short cadence, never skips to kill and reports live status

**Status**: Accepted (supersedes [0128](0128-pg-assistants-minimal-supervisor-for-permanent-assistants.md);
the operator, Phillip, ruled 2026-12-02: "don't ammend ADR 0128, supercede it.", and approved the design
the same day: "1) yes.")
**Date**: 2026-12-02
**Deciders**: Phillip Green II

## Context

ADR 0128 gave each assistant one reconcile pass, run at the assistant's own `tick`, that checked tmux
liveness, the exit request, the usage meters and idleness, took one ladder step, and then started the
assistant if it was not running. That suits starts (an assistant that finds nothing to do on most starts
wants a long tick) and not the rest. Measured on 2026-12-02 with `drain` (tick 30m):

- The context reading was correct (tokens from `pg-claude-control usage` over the configured
  `context.limit`, 100000). The first readings of three successive sessions were 121%, 134% and 148%
  (121707, 134557 and 148480 tokens, each divided by 100000 and floored as the daemon prints it). Each
  session was nudged on that reading and then ended through its own exit request; none was interrupted or
  killed that day. Because the ladder fires one rung per tick, a session already past its kill point would
  take three ticks (90 minutes from its first tick, 3 x 30m) to climb nudge, interrupt, kill, and the grace
  timers could only be evaluated at a tick too.
- The sessions ended through the exit-request path, which also waited for a tick.
- `pg-assistants status` printed the last tick's snapshot: a session that had already stopped still
  showed `RUNNING yes` and its last context figure.

The operator ruled on 2026-12-02, verbatim: "it does feel like we need different ticks to accommodate
different kinds of checks/tasks."; on the ladder: "it should keep [checking] every minute. it should send a
message only one time after reaching a specific threshold (skips are still allowed)" and "only send one
message when a rung is skipped"; on status: "status should be pulled from the most live information, so no
older than 1m. yes, improve the language."; on drain's points, superseding an earlier "the limit should be
200k": "no extra time, but can we change the percentages? warn at 80%, interupt at 90%, kill at 100%, but
bump the limit to 222222, which puts the 90% at around 200k."; on what a sent message means: "submit is
sufficient."; on whether a meter
promotion waits for the grace windows: "a; if we have problems, we can come back to this later. For now,
keep it simple."; on a first reading at or past the kill point: "c"; on persisting the rung across a daemon
restart: "b"; on `/clear`: "b"; and on delivery of a rung's message: "ladder file should include if message was sent.
update the file after the message is sent. better to have duplicate messages than 0".

## Decision

This ADR supersedes ADR 0128 in full. Decisions 1 to 4, 7 and 9 to 11 and the remainder of decision 8 of
ADR 0128 are carried forward unchanged (ADR 0128's wording is the wording of record); this ADR restates
only the decisions below, which replace decisions 5 and 6 and the one-tick bound of decision 8.

1. **Two cadences per assistant.** The assistant's `tick` (default the global `tick`) paces starts and
   restarts: whether a not-running enabled assistant is started, the crash backoff, the block hold and the
   missing-`cwd` retry are decided on a start tick. The operator ruling of 2026-11-16, verbatim, "restart
   on next tick. if a particular agent can't handle on its own to poll or wait, then the config for it
   could use a different timer interval", is kept, with "tick" meaning the start tick. A start tick that
   falls due while a session runs is consumed by that pass (its start check is skipped), so the session
   after it starts on the first start tick after the end. The **supervision
   cadence** (`[supervision] interval`, default 1m) paces everything done to a session or about one: tmux
   liveness, the exit-request check, the ladder, idleness and the context meter read. An assistant whose
   `tick` is shorter than the interval supervises at its `tick`. The effective interval is derived in one
   function used by the config loader and the supervisor. The orphan sweep and each orphan loop run at the
   interval; an orphan loop runs only the exit and disabled ladders and makes no meter read.
2. **Order inside a supervision tick.** (1) tmux liveness (adoption, end accounting); (2) the exit-request
   check; (3) for a session on a ladder that does not use the context meter (exit, disabled, orphan, or at
   or past the kill rung) one ladder step, with no usage read before it; a usage read after a step that took
   no action is for observation only (the block tracker, the displayed reading, the session-id check) and
   cannot affect these ladders; (4) for a session on the meter ladder, the context meter read
   (`pg-claude-control usage`, bounded at 15 s), the session-id check, the start-stall check, then ONE ladder
   step with every meter available (the context meter when the read answered, the cached quota meter and the
   block meters always), at most one action; (5) the quota read, when due, after the step. A slow, hung or
   failing meter read MUST NOT delay steps 1 to 3 and delays a meter-ladder time step by at most the read's
   15 s bound. An exit request is acted on once the session's turn has ended, or once it has been on file
   one supervision interval, whichever comes first (a graceful stop aborts the running turn). Its age counts
   from the time the request file records, or from the pass that first saw it when that time is unreadable
   or later than the first sighting. An orphan loop (no config entry, so no transcript) acts on an exit
   request at the first pass that sees it.
3. **Quota cadence.** The quota meter is read at `[supervision] quota_interval` (default 5m); its last
   value is used between reads and dropped once `2 * quota_interval` has passed since the last successful
   read. Block readings arrive with every meter read.
4. **The meter ladder checks every supervision tick, decides each rung once per session, may skip the
   nudge and never skips to kill.** A rung is decided once and the ladder only moves up; each rung's message
   is handed to the control mod at least once, normally exactly once (decision 9). When a
   meter reading is already at or past a rung above the next one, the meter ladder moves directly to that
   rung, except that it never moves to the kill rung from the none or nudge rung: a reading at or past the
   kill point there fires the interrupt (the operator's ruling, "c"), and the kill follows when the reading
   is still at or past the kill point on the next pass, or by the `grace.kill` time step. On the meter
   ladder the only skip is therefore from none to interrupt. The ladder sends only the message of the rung
   reached (the nudge text for the nudge rung; the interrupt and its stop text for the interrupt rung; for
   the kill rung the signal, which carries no message), never those of skipped rungs; the action's event
   records the skipped rungs. Meter promotions and skips are not held back by the grace windows (the
   operator's ruling, "a; if we have problems, we can come back to this later. For now, keep it simple."):
   `grace.interrupt` and `grace.kill` apply only when no meter promotes. Two other paths reach the kill
   rung from none and are not skips: the exit ladder, whose graceful stop is that path's kill rung, and a
   start that never answered (`start_stalled`); their events record no skipped rungs. The priority (exit
   request, disabled or orphan, meters), force kill on every call after a kill and the `NudgeIgnored` hint
   are unchanged. **The idle rule** (stated here because ADR 0128 decision 5 predates it): on the meter
   ladder a session whose turn has ended and whose transcript has had no write for `idle_after` counts as a
   reading at the nudge point, so it is nudged and the time steps then interrupt and kill it; idle never
   lifts a target above the nudge, and a session whose last message is a tool call (a running tool, a
   subagent or a permission prompt) is never idle.
5. **Deadlines.** One supervision tick is bounded by its effective interval plus `grace.kill` plus 30 s.
   Every external call keeps its own deadline (tmux 10 s; `usage`, `submit`, `interrupt` and `stop
--signal` 15 s; a graceful stop `grace.kill` plus 15 s; a quota read 20 s).
6. **Idle is a duration, evaluated every supervision tick.** `idle_after` (per assistant) defaults to the
   larger of twice the assistant's `tick` and the supervision interval.
7. **Status is live to within a supervision tick and says how old each figure is.** The status file carries
   the context limit, the reading's time and failures, the session's readiness, the time the current rung
   fired, the exit-request time, the per-assistant supervision interval, why the last session ended and
   loop counters. `pg-assistants status` prints a state word per assistant (running, stopping, stopped
   with its next start, starting, held, disabled, orphan), labels the context denominator, shows the age of
   each reading, and, when the daemon's heartbeat is older than two minutes, says so on standard error and
   heads the state column `LAST SEEN` instead of `STATE`. A row whose loop has been silent past one bound
   reads `no update`. `schema_version` stays 1 and new fields are additive.
8. **Hints wait for the start timeout.** The control-mod hint and the no-context hint fire after the
   condition has held for `restart.start_timeout`.
9. **The ladder state persists, each message is handed to the control mod at least once, and the ladder
   resets on a new session id.** Per
   assistant the daemon keeps the ladder kind, rung, the time the rung fired, whether its message or signal
   was sent, the message's reason text and the `NudgeIgnored` and nudge-undelivered flags in
   `<state dir>/ladders/<id>.json`, written atomically. For every action (nudge, interrupt, kill signal,
   graceful stop, force kill) the daemon writes the file with the new rung and `sent=false` BEFORE acting
   and rewrites it with `sent=true` AFTER the call exits 0 (the operator's ruling: "ladder file
   should include if message was sent. update the file after the message is sent. better to have duplicate
   messages than 0"). For a message, `sent=true` means `pg-claude-control submit` wrote the line to the
   session's inbox while the control mod was reading it ("handed to the mod"); it does not prove the text
   reached the conversation, which can happen minutes later or, at a dialog, not at all. A rung with
   `sent=false` is re-sent, with the same text and kind of action and without
   resetting its time, on adopt and on every later pass (one attempt per pass) until a send succeeds or a
   higher rung supersedes it; the time steps stay authoritative, so an owed nudge is superseded by the
   interrupt at `grace.interrupt` and the interrupt's message carries the stop request. The higher rung's own
   message is then owed. After a restart an exit-ladder rung `kill` with `sent=false` re-issues the graceful
   stop, not a force kill; the force kill follows when `grace.kill` has passed since the rung fired or after
   two failed attempts, whichever comes first. A resent interrupt does not repeat the interrupt call once it
   has succeeded (it sends the stop text only). Orphan loops are outside this decision (they persist and
   re-send nothing). A duplicate is possible when the daemon dies between a send and the `sent=true` write;
   a message that was never handed to the mod is not marked sent. When every send fails until the time steps
   end the session, the session receives no message; `message_undelivered` and `degraded` report it. The
   file is removed when the session ends. When the daemon adopts a session it restores
   the file's state if the file is valid and its pane pid equals the session's pane pid, even while the usage
   meter is unreadable. An adopted session whose pane pid stays unreadable for `restart.start_timeout` is
   killed through tmux (no pid is needed) and its end counts as a crash, as for a start that never answered.
   An unreadable or mismatching file means a fresh ladder. When the usage reply's
   session id differs from the known one (a `/clear` starts a new conversation, also one that happened while
   the daemon was down), the ladder is reset and a `ladder_reset` event is logged; a fall in the context
   fraction alone never resets it. An exit ladder is never reset by a session id change, and a session on
   the disabled ladder whose id changes starts that ladder over (its nudge is sent again). Messages are
   idempotent: each says to ignore it if the step was already done.

```mermaid
flowchart TB
  subgraph perAssistant["one goroutine per assistant, one pass per supervision tick"]
    S["supervision tick"] --> T["consume the start tick when due (every pass, live session or not)"]
    T --> L["1 liveness, adopt (restore ladder by pane pid), end accounting"]
    L --> X["2 exit-request check"]
    X --> Q{"ladder uses the context meter?"}
    Q -->|"no: exit, disabled, rung at kill"| P["3 one ladder step, no read first"]
    Q -->|"yes: meter ladder"| M["4 context read (15 s bound), session-id check, stall check, ONE ladder step with all meters"]
    L -. "no session and this pass consumed a due start tick" .-> ST["start check: backoff, block hold, cwd, new-session"]
  end
  M --> R["5 quota read when due (after the step)"]
  P --> PUB["publish status, ask the heartbeat to flush"]
  R --> PUB
  ST --> PUB
```

## Consequences

- A reading past a higher point and an exit request are acted on within a minute of the assistant's own
  tick; `drain` costs one `usage` call a minute while a session runs, bounded at 15 s.
- Because meter promotions ignore the grace windows, the wrap-up window can be short: with drain's limit of
  222222 and points 0.80, 0.90 and 1.00 (0.8 x 222222 = 177777.6, so 177778 tokens; 0.9 x 222222 =
  199999.8, so 200000; 1.0 x 222222 = 222222), a nudge, an interrupt and a kill can fall a minute apart. The
  messages therefore state only an upper bound, as an absolute local time ("by 14:06, sooner if context
  keeps growing"; "by 14:07 at the latest, sooner if context stays at the limit"), and the behaviour wins
  over the figure. The operator kept the 5m `grace.interrupt` and moved the points instead ("no extra time,
  but can we change the percentages? warn at 80%, interupt at 90%, kill at 100%, but bump the limit to
  222222, which puts the 90% at around 200k.").
- **Some ordinary drain sessions will now be interrupted, and some may be killed.** The nudge fires within a
  minute of crossing 177778 tokens, usually while the session is working, and a session that has not exited
  `grace.interrupt` (5m) later, or that reaches 200000 first, is interrupted (its running turn is aborted)
  and is killed `grace.kill` (2m) after that unless it exits. Measured from the transcripts of the 7 drain
  sessions that started and ended on 2026-12-02: 2 passed 177778 tokens, 1 passed 200000, none reached
  222222 (the largest was 212169); of the 6 sessions the old daemon nudged that day, 2 took longer than 5m
  from the nudge to `pg-assistants exit` (8m25s and 11m33s), both nudged mid-turn. Under the old daemon
  every one of them exited on its own. The first day's count of drain `interrupt` and `kill` events is
  recorded after the deploy.
- A reading at or past the kill point from a session that has not been interrupted fires the interrupt
  first, with its stop message; the kill follows a pass later at the earliest. The stop message is owed until
  a send succeeds, so the kill is not the first thing the assistant receives unless a higher rung
  superseded an undelivered message. A fresh session that starts
  above its kill point is interrupted on its first pass and killed on a later one, so the context limit
  MUST leave headroom over the size a fresh session starts at (drain's limit moves to 222222 with its
  interrupt at 0.90; the two shortest drain sessions of 2026-12-02 peaked at 116843 and 124761 tokens, and
  124761 / 222222 = 0.561, below the 0.80 nudge; that change is on the deployment flake's main before this
  supervisor lands, since an apply ships the local main).
- A failing context meter leaves context growth unsupervised; `degraded` is the only response after 5
  minutes of failure (no fallback nudge). Time steps, the quota meter, block meters, idleness and exit
  requests keep working.
- The orphan sweep and orphan loops run at the supervision interval. `status --check` and `status` share
  one staleness bound for the file (2m). The status file's `written_at` proves the daemon process lives, not
  that a loop does: each row's `last_tick` carries that.
- A restored rung keeps its `At`, clamped to the restore time; after a long downtime the time step of a
  restored nudge or interrupt can fire on the first pass: a nudge sent hours before the restart is followed
  at once by the interrupt, and a restored interrupt older than `grace.kill` is followed on the first pass by
  the kill signal; an unsent message is re-sent first on the pass that restores it, and a time step that is
  already due supersedes it (the higher rung's own message is owed). A nudge whose send never succeeded
  still gets its interrupt at `At + grace.interrupt`; `status` then shows "nudge not delivered", not the
  permission-prompt hint.
- Each rung's message is handed to the control mod at least once, normally exactly once; "handed" is what
  `submit`'s exit 0 proves (the line was written to the session's inbox), not that the session read it. A
  crash between a send and the `sent=true` write can duplicate a message once per crash; a message is
  dropped without being handed over only by the stated supersession (a higher rung drops an undelivered
  lower one and owes its own message). A failing send is retried once per pass until the next time step
  supersedes it: an owed nudge has at most `grace.interrupt` divided by the supervision interval attempts
  (5m / 1m = five at the defaults) and is then superseded by the interrupt, whose message carries the stop
  request and is owed in turn. If the sends keep failing until the session ends, the session receives no
  message and the time steps end it; `degraded` is reported from the fifth failed attempt and clears on a
  successful send, on supersession or when the session ends. A ladder file left by a daemon that died is
  ignored unless its pane pid matches, and is removed by the first pass that finds no session.
- An exit request's age counts from the time its file records (`pg-assistants exit` writes it), so a daemon
  restart does not restart the settle wait.
- The permission-prompt hint ("did not exit after the nudge") is set when the interrupt time step fires,
  and every hint makes `status --check` report `degraded` (exit 5). With a 5m `grace.interrupt` this happens
  for each session that does not exit within 5m of its nudge and lasts until the session ends (at most
  `grace.kill`, 2m, plus one interval). No caller of `--check` exists today; the metrics follow-up revisits
  it.
- ADR 0128's Consequence that a never-nudged session stuck on a permission prompt or a question is not
  detected now holds for a permission prompt only: a session whose turn ended on a question is idle and is
  nudged by the idle rule (decision 4).
- While an exit request is pending the context reading ages (a session being stopped is not read).
- There are no metrics, dashboards or alert rules, as before; exposing OpenTelemetry metrics and alert
  rules over them is a separate later change. Two daemons on one state directory remain unsupported.

## What this ADR replaces

| ADR 0128 decision                                                                    | In this ADR                                                                                                                                                                 |
| ------------------------------------------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 5 ladder, including "a session that was never nudged is left alone while it is idle" | Replaced by decisions 4 (which states the idle rule) and 9                                                                                                                  |
| 6 each assistant reconciles at its own `tick`                                        | Replaced by decisions 1, 2 and 3: the start, crash backoff and `min_uptime` rules run on a start tick; adoption and the `start_timeout` check run on every supervision pass |
| 6, its last sentence ("adopted and its ladder starts over")                          | Replaced by decision 9 (the ladder is restored by pane pid)                                                                                                                 |
| 8 the one-tick bound                                                                 | Replaced by decision 5                                                                                                                                                      |
| 1 to 4, 7, 9 to 11, the rest of 8, Consequences                                      | Carried forward unchanged, except the Consequence on a never-nudged session, restated above                                                                                 |
