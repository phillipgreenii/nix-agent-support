# pa-monitor

Per-user daemon + TUI for monitoring active Claude Code sessions. Renders context usage, 5h-block + weekly-limit usage, burn rate, subagents, and shells. Emits OpenTelemetry metrics + events when the workspace observability stack is enabled.

## Architecture

Two cooperating processes per OS user:

- **`pa-monitor daemon`** — long-running, owns all state. Polls sessions, tracks 5h blocks and the weekly limit, manages caffeinate, dispatches nudges, emits OTel. Started by a LaunchAgent at login on macOS (`darwin/modules/pa-monitor`), or by a `systemd --user` service on NixOS (`nixos/modules/pa-monitor`, gated on the same `phillipgreenii.programs.pa-monitor.daemon.enable` HM option).
- **Clients** (TUI, CLI, cmux-bridge) — talk to the daemon over a Unix domain socket (gRPC). Stateless beyond per-process render caches. When the daemon is unreachable, clients (the CLIs and the TUI) say the recorder is not available, and the CLIs fail with a message naming the recorder and its socket, rather than fabricating data from disk.

## Quick start

```bash
# Run the daemon (or let the LaunchAgent run it at login).
pa-monitor daemon

# Interactive TUI (always daemon-backed)
pa-monitor tui

# Dump daemon state
pa-monitor status

# Block-style "is any agent actively running a turn right now?"
# (NOT "is any work pending" — see Busy/idle gate below)
# (exit 0 = busy, 20 = all idle, 3 = daemon unreachable; 1 is a generic error)
if pa-monitor agents-busy-check; then echo "busy"; fi

# Toggle caffeinate (persists across daemon restarts)
pa-monitor caffeinate on
pa-monitor caffeinate off
pa-monitor caffeinate toggle

# Send a nudge to a session, path, or cmux workspace
pa-monitor nudge session:abc-def --text="continue"
pa-monitor nudge path:/Users/me/project
pa-monitor nudge cmux:ws-1234

# Print details
pa-monitor info session:abc-def
pa-monitor info path:/Users/me/project

# Show the loaded config
pa-monitor config show
```

## Subcommands

| Subcommand                                           | Purpose                                                                                                                                                 |
| ---------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `daemon`                                             | Run the long-running daemon (RPC server + tick loop).                                                                                                   |
| `tui`                                                | Interactive TUI (always daemon-backed).                                                                                                                 |
| `status [--json]`                                    | One-shot dump of daemon state (`--json`: see below).                                                                                                    |
| `caffeinate on\|off\|toggle`                         | Drive the caffeinate manager.                                                                                                                           |
| `auto-resume on\|off\|toggle`                        | Drive the auto-resume setting (the TUI's `[R]` key).                                                                                                    |
| `nudge <selector> [--text=...]`                      | Signal a session via the daemon.                                                                                                                        |
| `info <selector>`                                    | Print session or directory details.                                                                                                                     |
| `agents-busy-check [--consider-daemon-down-as-busy]` | Exit 0 iff busy; 20 all idle; 3 daemon down (see caveat).                                                                                               |
| `cmux-bridge`                                        | Long-running process inside a cmux pane; drives the sidebar. Takes no flags; `-h`/`--help` prints usage and starts nothing, any other argument exits 2. |
| `config show`                                        | Print loaded config (read-only).                                                                                                                        |

`<selector>` accepts `session:<id>`, `path:<workspace-path>`, `cmux:<workspace-id>`, or a bare value (slash → path, otherwise session).

### `status --json`: the `rate_limits`, `caffeinate` and `auto_resume` keys

`status --json` prints one JSON document: `sessions`, `active_block`, `active_week`, `caffeinate`,
`auto_resume`, and — when the daemon holds an authoritative status-line reading (ADR 0021) —
`rate_limits`:

```json
{
  "rate_limits": {
    "five_hour": { "used_pct": 100, "resets_at": "2026-10-06T17:00:00Z" },
    "seven_day": { "used_pct": 42.5 },
    "captured_at": "2026-10-06T14:02:11Z"
  }
}
```

Every field is independently optional: an absent `used_pct` or `resets_at` means unknown, never `0`
and never 1970, and the whole `rate_limits` key is omitted when neither window is known. This is the
contract `ccpool`'s usage gate binds (it refuses work while a window is at its limit and its reset is
still in the future), so a field rename here is a breaking change for it.

`rate_limits` is served whenever the daemon holds a reading, independent of `active_block`. The
5-hour cost block is hour-floored (for example 03:00-08:00Z) while the server's window is anchored
at the account's own instant (reset 08:30Z), and an account at its limit cannot spend to start the
next block, so for the last part of a limited window there is no `active_block` yet `rate_limits`
MUST still report the window. Dropping it there makes ccpool's gate fail open (bead `pg2-ip6r5`).

#### Light call: `status --rate-limits`

`pa-monitor status --rate-limits` prints only the `rate_limits` key (`{}` when the daemon holds no
reading) and asks the daemon for the light answer (`GetStateRequest.rate_limits_only`): every
account-global field and no directories or sessions, so the reply size does not depend on how many
sessions the daemon holds. Pollers that want one reading (ccpool's usage gate, a pg-router sensor)
SHOULD use it instead of `status --json`. `status --json` itself asks the daemon to drop sessions
without a live pid (`live_sessions_only`) and skips the per-session detail calls; the client's gRPC
receive cap is raised from 4 MiB to 256 MiB, so neither fails on a state with thousands of stale
sessions.

#### Light call: `status --counts`

`pa-monitor status --counts` prints the session tally by status and nothing else, for pollers that
only need "how many agents are active" (pg-router's agents watchdog):

```json
{
  "session_counts": {
    "working": 2,
    "blocked": 1,
    "idle": 15,
    "live": 18,
    "stale": 498,
    "total": 516
  }
}
```

`working`, `blocked` and `idle` count live sessions (a running pid); `stale` counts sessions with no
pid (dead sessions, stale fixtures), reported separately; `live + stale == total`. The tally covers
every session, interactive and router-launched alike, because nothing on a session separates the
two (join with `ccpool capacity --json` for the router-launched count). The command asks the daemon
for `GetStateRequest.session_counts_only`: no directories or sessions, so the reply is a few dozen
bytes however many stale sessions the daemon holds and it cannot hit the gRPC message cap. The same
tally is `DaemonState.session_counts` on every GetState answer. A daemon too old to report it makes
the command fail rather than print zeros. A single reading is noisy (a session can flip from working
to blocked within a minute), so a watchdog SHOULD smooth over several polls. The bound is under 1
second at p99, asserted by `TestGetState_SessionCountsOnly` in `internal/daemon`.

`caffeinate` and `auto_resume` carry the two operator toggles (additive keys; no existing key
changed):

```json
{
  "caffeinate": { "mode": true, "process": "holding", "grace_remaining_s": 42 },
  "auto_resume": false
}
```

- `caffeinate.mode` is the operator's intent; `caffeinate.process` is what the daemon is actually
  doing, exactly one of `off`, `holding`, `grace`, `error`, or `unknown` (a value this client does
  not recognise, e.g. from a newer daemon). `mode` on with `process` `off` is the "armed but not
  holding" case.
- `caffeinate.grace_remaining_s` is emitted only while `process` is `grace` and is omitted when 0, so
  a consumer MUST read a missing value during `grace` as 0.
- `caffeinate.battery` reports the [low-battery rule](#low-battery-keep-awake-rule): `gate` is one of
  `disabled`, `ok`, `no_spawn`, `released`, or `unknown`; `on_battery` is the last power-source
  reading; `percent` is the last charge and is omitted when none was read (a real `0` is emitted).
  The key is omitted when the daemon does not report it (an older daemon, or before its first
  tick), so a consumer MUST read a missing key as "unknown", never as `ok`:

  ```json
  {
    "caffeinate": {
      "mode": true,
      "process": "off",
      "battery": { "gate": "released", "on_battery": true, "percent": 15 }
    }
  }
  ```

- `auto_resume` is always present; `false` is a meaningful value, not "unknown".
- A pa-monitor client with this change ALWAYS emits both keys, so key **absence** means "an older
  pa-monitor client" and a consumer SHOULD hide the toggles. A new client talking to an OLD daemon
  cannot tell unknown from off (proto3 zero values) and will report both as off; this is accepted.

### Low-battery keep-awake rule

> **Moved to pg-keep-awake.** pa-monitor no longer starts its own `caffeinate` or evaluates this rule.
> It keeps the mode toggle, the busy detection and the grace period, and calls the `pg-keep-awake` CLI:
> `acquire --owner pa-monitor --pid <daemon pid>` when it wants the Mac awake (repeated about once a
> minute while it does) and `release --owner pa-monitor` when it does not. The keeper applies the
> battery rule below with its own `[battery]` settings; pa-monitor reads `status --json` back for the
> held state and gate. `pa_monitor.caffeinate.active` is the keeper's `assertion.held`;
> `pa_monitor.keep_awake.keeper_up` (Prometheus `pa_monitor_keep_awake_keeper_up`) is 0 when
> `pg-keep-awake status --check` exits 3 and 1 for exit 0 or 5; a failed `acquire` or a degraded keeper
> (exit 5) shows as `process=error`; and `pa_monitor.caffeinate.battery_releases_total` is no longer
> emitted (use `pg_keep_awake.battery.releases_total`). The executable is located through the
> `keep_awake_bin` config key (an absolute path, so lookup never depends on launchd's `PATH`), falling
> back to `PATH` when it is unset. The `caffeinate_battery_*_pct` keys are deprecated and ignored. The
> rest of this section describes the rule as the keeper now applies it.

While any session is working (or a nudgeable error has had no attempt yet) the daemon holds the Mac
awake with a `caffeinate` subprocess. On 2026-10-09 and 2026-10-10 the Mac lost AC power, kept that
assertion under agent load, and ran its battery down to 1% to 3%, which stalled the host for about
45 minutes each time (bead `pg2-bqcqi`). The daemon therefore reads the power source and the charge
(`pmset -g batt`, read-only) every tick and applies this rule, in addition to the normal one
(ADR 0095):

| Condition                                        | Effect                                                                              |
| ------------------------------------------------ | ----------------------------------------------------------------------------------- |
| On battery, charge at or below the HOLD value    | No new `caffeinate` subprocess is started, whatever the toggle says.                |
| On battery, charge at or below the RELEASE value | A running `caffeinate` subprocess is stopped at the next tick.                      |
| On AC, or charge above HOLD plus hysteresis      | The normal rule resumes at the next tick.                                           |
| The battery cannot be read                       | The normal rule applies (fail open): an unreadable battery never releases the hold. |
| Not macOS, or a Mac with no battery              | The rule is off (a no-op reader reports AC).                                        |

The defaults are HOLD 30%, RELEASE 20% and 5 points of hysteresis, so a charge hovering at 30% does
not flap the assertion. Between RELEASE and HOLD a running subprocess is kept but a new one is not
started. No session is killed or nudged: sessions simply stop being protected from idle sleep, so
the Mac can sleep with its state intact. The rule does not force the Mac to sleep, and other
processes' assertions (audio output, a browser playing sound, another `caffeinate`) still keep it
awake.

Observability: `pa_monitor.caffeinate.battery_releases_total{reason}` counts each release
(`release_threshold`: a running subprocess was stopped; `spawn_blocked`: a subprocess the Mac was due
to hold was withheld, counted once per episode, not once per tick), with a matching
`caffeinate.battery_release` log event; the `pa_monitor.caffeinate.active` gauge reads 0 while the
rule is withholding the assertion even though the toggle is on (the toggle itself is still reported
as `caffeinate.mode`); and `status --json` carries `caffeinate.battery`
([above](#status---json-the-rate_limits-caffeinate-and-auto_resume-keys)).

Configure it with the Home-Manager options `phillipgreenii.programs.pg-keep-awake.battery.holdPct`,
`releasePct` and `hysteresisPct`: the keeper owns the rule now. The pa-monitor options
`phillipgreenii.programs.pa-monitor.caffeinate.batteryHoldPercent` (default 30) and
`batteryReleasePercent` (default 20; asserted not to exceed the hold value) are DEPRECATED: they still
evaluate and still render the `caffeinate_battery_*_pct` keys under [Other keys](#other-keys), but
pa-monitor ignores the keys, and setting either option emits a warning naming its replacement. The
module also renders `keep_awake_bin` (the absolute path of `pg-keep-awake`, from
`phillipgreenii.programs.pa-monitor.keepAwake.package`, which follows the pg-keep-awake module's
package when that module is imported). Config is read at daemon start (ADR 0028), so a change applies
when the daemon restarts.

### Busy/idle gate: a blocked session counts as idle

`agents-busy-check` answers **"is any session actively progressing right now?"** — not "is all work
finished?". Per `docs/adr/0024-pa-monitor-session-status-blocker-model.md` R3, the daemon's
`IsAnyBusy` sums only sessions with `status == working`. A **`blocked`** session — including
`blocker = usage_limit`, i.e. a session that still has work but is waiting out the 5h/weekly usage
window — is **not** counted as busy and is indistinguishable from `idle` at this gate.

The exit-code contract follows the shared exit codes (`x/exitcode`) and the workspace Exit Codes
rule: **1 is the generic/unplanned error and carries no branchable meaning**, 2 is a usage error,
3 and 4 are shared codes, and the one app-specific code lives in the range 20 to 63. Callers MUST
NOT branch on exit 1. Exit 4 was previously retired here (it was the timeout of the removed
`wait-until-agents-finished` subcommand); it is now the shared `NotFound` code.

| Exit | `agents-busy-check`                                                            |
| ---- | ------------------------------------------------------------------------------ |
| 0    | daemon up and ≥1 session `working`                                             |
| 1    | generic/unplanned error (do not branch on it)                                  |
| 2    | usage error                                                                    |
| 3    | daemon unreachable or the RPC failed (0 with `--consider-daemon-down-as-busy`) |
| 20   | daemon up and no session `working` (prints `all idle`)                         |

Exit 3 changed meaning: it used to be "all idle" and is now the shared `Unavailable` code, and the
old daemon-unreachable code 6 is gone. "All idle" is exit 20, an answer rather than a failure.

The other daemon-bound subcommands share the same codes: exit 3 when the daemon is unreachable or an
RPC fails, exit 2 for a usage error, and (for `info`) exit 4 when the selector matches nothing
(previously 5).

Callers MUST read these codes as statements about **activity**, not about **completion**:

- `agents-busy-check` exit 20 (`all idle`) MUST NOT be read as "no work is pending". It is reported
  while sessions are blocked on a usage window with work still queued.
- A caller that MUST NOT proceed until pending work is genuinely done MUST NOT rely on this gate
  alone. It SHOULD additionally check for `blocked` sessions — `pa-monitor status` prints a
  `sessions: N working, N blocked, N idle` line — and re-wait after the window resets.

This is declared intent, not a defect: ADR 0024 R3 deliberately defines `busy` as `status == working`
only, because a `blocked` session is not "actively progressing". It stands until a superseding
decision; whether a `usage_limit`-blocked session SHOULD hold this gate open is an open question
for pa-monitor's behavior docs, not something to change here.

## Nudge delivery

Nudges are delivered through the control mod only: the daemon runs `pg-claude-control submit
pid:N`, which queues the text in the control mod's inbox for that session. The daemon never
injects keystrokes into a terminal and never invokes `tmux send-keys` or `cmux send`, for any
terminal host. The `cmux-bridge` (one per cmux workspace, a cmux descendant) still opens a
bidirectional `BridgeChannel` gRPC stream to the daemon, but only to receive `DaemonState`
snapshots for the cmux sidebar and to register itself: the daemon keeps a per-server bridge
registry, maintained by a periodic reaper (dead bridges pruned) and keyed by workspace id, where a stream that ends marks its bridge disconnected only if no newer stream of the same bridge has re-registered, so the poller can label a
session's terminal host as `cmux`, `cmux (no bridge)` or `cmux (bridge disconnected)`. The
daemon resolves the owning cmux **server PID** via ancestry from one shared ids-only
`ps -ax -o pid=,ppid=,lstart=` snapshot per tick (bounded reuse of the previous snapshot when
it fails, unknown rather than invented past that bound — socket-free). The
`pa_monitor.nudge.dropped_no_bridge_total` counter stays registered but nothing increments it
any more.

`PA_MONITOR_NO_NUDGE=1` (the old opt-out ccpool set on pool sessions) is no longer read by
pa-monitor: its only reader was the tmux send path, which is gone, and the control delivery path
never read it.

### AutoSessionWrapUp: nudging idle-but-live sessions before the cache expires

`AutoSessionWrapUpProducer` (bead tc-m08w3) nudges a session that has been **Idle** for at least
`auto_session_wrap_up.idle_threshold_minutes` (config default 45m, safely under the ~1h prompt-cache
TTL) to invoke `session-wrapup:wrap-up-session` with `auto-trigger`, so pending work is committed and
handed off before the cache expires while the user is away (a meeting, lunch) but the session is
still alive in its terminal. **Off by default** (`auto_session_wrap_up.enable = false`) — see
[Configuration](#configuration).

- Per ADR 0024's `{Working, Blocked, Idle}` status model, a **Blocked** session (including a
  permission-prompt-parked one) never fires — only `Idle` does.
- **Once per idle episode, never escalates or retries** (a firm, deliberate requirement): the
  episode's start is the session's own `TranscriptMTime` (the instant the transcript last changed,
  i.e. when idleness began); a persisted watermark (`LastAutoSessionWrapUpNudgedFor` in
  `runtime.json`, alongside the other nudger watermarks — see [Storage](#storage-xdg)) records which
  episode was last nudged, so a daemon restart mid-episode cannot re-fire it. A missed nudge costs
  nothing extra; a duplicate one burns tokens for no benefit, so the producer is biased toward
  under-firing.
- Delivery goes through the control mod like every other nudge source (see
  [Nudge delivery](#nudge-delivery) above) — no terminal special-casing at the producer layer. The
  directive text is a small template file
  (`internal/daemon/nudger/auto_session_wrap_up_directive.txt`) opening with a provenance tag
  (`[auto-nudge: pa-monitor, idle Nm]`) so a later reader can tell it was injected, not typed by the
  user — the control mod submits it as an ordinary user turn in the session's own transcript.

## OpenTelemetry

OTel is configured via the `[otel]` block in `~/.config/pa-monitor/config.toml` (see
[Configuration](#configuration)) and is read by the daemon, cmux-bridge, and TUI alike — a single
source of truth. When no endpoint is configured the OTel SDK is never initialised and every emit is
a nil-receiver no-op.

The daemon emits:

- **Metrics**
  - Observable gauges: `pa_monitor.sessions.count` (by `state` + workspace/agent/model labels), `pa_monitor.sessions.errored` (by `kind`), `pa_monitor.caffeinate.active`, `pa_monitor.auto_resume.enabled`, `pa_monitor.block.cost.usd`, `pa_monitor.week.cost.usd`, and per-active-session `pa_monitor.session.info` / `pa_monitor.session.tokens` / `pa_monitor.session.cost.usd` (keyed by `session_id`, one row per non-Dormant session).
  - Counters: `pa_monitor.block.usage.limit_hits_total`, `pa_monitor.week.usage.limit_hits_total`, `pa_monitor.caffeinate.rounds_total`, `pa_monitor.caffeinate.grace_expirations_total`, `pa_monitor.caffeinate.battery_releases_total` (by `reason`), `pa_monitor.signal.sends_total`, `pa_monitor.nudge.queued_total`, `pa_monitor.nudge.suppressed_total`, `pa_monitor.session.api_error.observed_total`, `pa_monitor.session.context.limit_hits_total` (context-window-exceeded / "prompt is too long" hits, by `model`).
- **Logs** — structured event records: `block.usage.limit_hit`, `week.usage.limit_hit`, `caffeinate.start`, `caffeinate.grace_expired`, `caffeinate.battery_release`, `nudge.queued`, `nudge.sent`, `nudge.suppressed`, `session.api_error.observed`, `session.context.limit_hit`.

- **`pa_monitor.scan.last_success_timestamp`** (Prometheus `pa_monitor_scan_last_success_timestamp`, no unit suffix because the collector uses `UnderscoreEscapingWithoutSuffixes`) —
  gauge, epoch seconds of the daemon's last successful corpus scan, 0 until the first. A failed scan
  (for example the recorder query hitting its deadline) keeps serving the last good session tree
  instead of zeroing it, so the session gauges stay present but age; this stamp is the staleness
  signal. A native Prometheus alert (`alerting/rules.yaml`, uid
  `pa-monitor-scan-stale`, registered with the router probe) fires when
  `time() - max(pa_monitor_scan_last_success_timestamp) > 900` for 5m while Prometheus is scraping itself
  densely (an empty result is quiet). Tests: `alerting/tests/`, run by the contract check C8
  (`alert-contract-c8`); runbook: `alerting/runbooks/scan-stale.md`.
- **`pa_monitor.scan.dirty_files`** (Prometheus `pa_monitor_scan_dirty_files`) — gauge, the number of
  transcript files still waiting for a read after each scan's fold. Non-zero means a recorder read
  failed or timed out and the cost totals may be undercounted until a later scan converges; 0 means
  the fold is complete. Absent until the first scan.

- **`pa_monitor.scan.held_files`** (Prometheus `pa_monitor_scan_held_files`) and
  **`pa_monitor.scan.sessions`** (`pa_monitor_scan_sessions`) — gauges, the transcript and status files
  the corpus monitor holds and the sessions it resolved after each scan. Absent until the first scan.

- **`pa_monitor.session.appear_lag`** (Prometheus `pa_monitor_session_appear_lag`, unit seconds) and
  **`pa_monitor.session.leave_lag`** (`pa_monitor_session_leave_lag`) — histograms, buckets 1, 2, 5, 10,
  15, 30, 60, 120, 300, 600 s. Appear lag is the clock at the first discovery that lists a session
  alive minus the Process start time the recorder reports (second resolution), for a new pid only (a
  resume that changes the session id on a known pid is not an appearance); it includes the scan cycle
  still to come before a viewer sees the session. Leave lag is the clock at the discovery that stops
  listing a session alive minus the moment the local `kill -0` probe first found its pid dead; it is a
  lower bound, and a session the probe never saw dead (the probe only runs on a scan whose registry
  feed was quiet) records none. Neither records for the first discovery after start or after a
  recorder outage.
- **`pa_monitor.discovery.forced_total`** (`pa_monitor_discovery_forced_total`, label
  `reason="gone"|"empty"`) — counter, discoveries the gate ran only because of the local probe: a pid
  dead locally while the recorder still lists it alive (`gone`), or an alive Process with no session id
  yet (`empty`). A registry change or the heartbeat is not counted.
- **`pa_monitor.discovery.budget_exhausted_total`** (`pa_monitor_discovery_budget_exhausted_total`,
  label `kind="gone"|"empty"`) — counter, once per pid that wanted another forced discovery after
  using its whole budget (`maxGoneTries` = 4, `maxEmptyTries` = 6). A rise means the gate stopped
  chasing a pid and the next heartbeat (60 s) is the bound.

- **`pa_monitor.poll.phase.duration`** (Prometheus `pa_monitor_poll_phase_duration`, label `phase`) —
  per-phase duration histogram. Producer phases: `discover`, `pricer`, `limits`, `weekly`, and
  `assemble`, the whole producer cycle. `assemble` is split into sub-phases that name the slow part
  (the existing names are unchanged; the sub-phases are additive and run back to back, so they sum to
  about `assemble` minus the time of `pricer`, `limits` and `weekly`):
  `assemble_scan` (the Monitor's scan: discovery, fold, resolution), of which `assemble_fold` is the
  recorder sync and per-file line fold and `assemble_resolve` is transcript resolution, observer
  feeding and pruning, itself split into `assemble_resolve_sessions` (per-session resolve and
  subagents), `assemble_resolve_keep` (keep/cutoff loop over held files), `assemble_resolve_set_records`
  (feeding the pricing and limits observers) and `assemble_resolve_prune` (path and observer pruning),
  with `assemble_resolve` kept as the enclosing total; `assemble_providers` (per-session subshell, git branch, terminal host);
  `assemble_pr` (PR lookups); `assemble_reconcile` (repo labels and provider-cache reconcile).
  Mean per scan: `rate(pa_monitor_poll_phase_duration_sum{phase="assemble_fold"}[5m]) / rate(pa_monitor_poll_phase_duration_count{phase="assemble_fold"}[5m])`.
  The pricing record set is no longer copied per refreshed file and the sorted concatenation Block
  and Weekly share is built once per change instead of twice per scan.

The cmux-bridge and TUI additionally emit:

- **`pa_monitor.daemon.connected{component="cmux-bridge"|"tui"}`** — gauge, 1 = connected, 0 =
  disconnected. A native Prometheus alert (`pa-monitor-daemon-connection-lost` in `alerting/rules.yaml`) fires when
  `min by (component)(pa_monitor_daemon_connected) < 1` for more than 5m and holds for 15m (an empty result is quiet).
- **`pa_monitor.client.reexec{component,attempt,outcome}`** — counter, incremented once per
  client self-restart decision (see [Client self-restart](#client-self-restart-on-version-mismatch)).
  `outcome` is `attempt` (a re-exec is about to run), `exhausted` (the attempt budget was spent), or
  `exec_failed` (the exec itself failed). The `exhausted`/`exec_failed` increments make the give-up
  state alertable — a persistent condition, not a one-shot log. Each increment carries a companion
  `client.reexec` log event for trace context.

### cmux-bridge pane output

The cmux-bridge pane shows only timestamped (`2006-01-02 15:04:05`), prefix-less, operator-facing
lines: startup banner, a `⚠ daemon version differs from this bridge — restart this bridge …` warning
(emitted on each (re)connect when the running daemon's build differs from the bridge's own; with
client self-restart enabled this is replaced by a `↻ restarting …` notice or a persistent
`⚠ bridge could not auto-restart …` give-up line — see
[Client self-restart](#client-self-restart-on-version-mismatch)), caffeinate/auto-nudge
state changes, session roster events (`+/-<pid>`), and `Lost connection to daemon` /
`Connection to daemon restored` (shown once per episode). Low-level
RPC/transport/retry detail goes to `~/.cache/pa-monitor/cmux-bridge.log` and to OTel logs — never
the pane.

### Client self-restart on version mismatch

When a `darwin-rebuild` restarts the launchd **daemon** on a new build, any long-running
`cmux-bridge` / `tui` keeps executing the **old** client binary against the newer daemon. With
`auto_restart_on_version_mismatch = true` (default off — see [Configuration](#configuration)), on a
wire-version mismatch the client re-executes itself in place via `execve(2)` (same PID and
controlling TTY, so cmux keeps tracking the same pane) to pick up the new build. The exec target is
resolved via `PATH` (the `darwin-rebuild`-flipped profile symlink), not the running build's
`/nix/store` path. Restarts are bounded (a small fixed cap with a short backoff so the attempts span
the activation window); if the mismatch does not clear within the budget the client **gives up**,
reverts to the disabled warn-only behavior, and surfaces a persistent "restart this client manually"
error. Config is read once at startup, so a client already running when the flag is first enabled
only warns on the first upgrade — restart it once manually; every later upgrade auto-restarts. See
`docs/adr/0027-pa-monitor-client-self-restart-on-version-mismatch.md` and `internal/reexec`.

All pa-monitor alert rules (authentication failure, daemon connection lost, stale scan and the 5h and
weekly usage limits) are native Prometheus rules in `alerting/rules.yaml` with runbooks in
`alerting/runbooks/` and promtool tests in `alerting/tests/`. Their former Grafana definitions are kept
verbatim, unregistered, in `alerting/grafana-baseline/pa-monitor/` at the repository root, and
`grafana/alerting/alerts-delete.yaml` removes the rules Grafana provisioned before the port.

A Grafana dashboard ships at `grafana/pa-monitor-overview.json` and is registered via
`phillipgreenii.observability.dashboardProviders.pa-monitor` when observability is enabled.
A full-width **usage-limit banner** sits at the very top: each row appears only while that
window's authoritative `used_percentage` is at the cap (the 5h or weekly limit is hit) and shows
a live countdown to the window reset (`resets_at - now`); the banner is blank when no limit is
active.

## SwiftBar menu bar plugin

An optional macOS menu bar indicator (a [SwiftBar](https://swiftbar.app) plugin) shows, at a glance,
the current 5-hour Claude usage window and lets you flip the two pa-monitor toggles without opening
the TUI:

- **Title** (two widths and a third setting, `auto`; a `Title:` row at the end of the dropdown
  cycles wide, then narrow, then auto, then wide: `Title: wide (click for narrow)`,
  `Title: narrow (click for auto)`, `Title: auto, narrow now (click for wide)`. The choice is
  remembered in `$XDG_STATE_HOME/pa-monitor-swiftbar/title-width`, default `~/.local/state`, holding
  `wide`, `narrow` or `auto`; a missing, empty or unrecognised value reads as **wide**. `auto`
  renders as wide or narrow, whichever the display-class helper's class file names:
  `<state base>/display-class/class`, holding `wide` or `narrow`, where the state base is
  `$XDG_STATE_HOME` if it is non-empty and absolute, else `~/.local/state`. The plugin only reads
  that file, and a missing, empty or unrecognised one reads as **wide**, even on a notched display.
  A plugin older than `auto` reads an `auto` setting as wide. `pa-monitor-swiftbar --set-title-width
wide|narrow|auto` writes the setting and exits 2 on anything else). Colors are the same in both widths: green / yellow / red with the same thresholds
  as the cmux 5h accent (red at 80% and above, yellow when usage runs ahead of the time elapsed in
  the window, green otherwise; dimmed when the reading is stale).
  - **wide** (the default): the text title, `5h 63% · 1h 52m` while capacity remains (the time part
    is omitted when the reset is unknown); `⛔ LIMIT · resets 23:10 (24m)` (`⛔ 7d LIMIT · …` for the
    weekly window) when a 5h or 7d window is at 100% with a known future reset; `5h –` for an
    expired reading, `5h ?` for no data, and `5h ⚠` for a missing binary or unreachable daemon.
  - **narrow**: ONE character, so it fits a crowded menu bar. A pie glyph shows how much of the 5h
    window is used (`○` 0-12%, `◔` 13-37%, `◑` 38-62%, `◕` 63-87%, `●` 88% and above), or a red
    `⛔` for a limit hit; gray `?`, `–` and `⚠` mean no data, an expired reading, and a missing
    binary or unreachable daemon respectively.
- **Dropdown**: in wide mode it starts at the usage bar (the title already says it all) and the
  window row reads `resets 23:10 · 1h 52m left`. In narrow mode the first row carries the detail
  the title omits, in the same color: `5h 63% · 1h 52m left`,
  `⛔ 5h LIMIT · resets 23:10 (24m)` (or `⛔ 7d LIMIT · …`), `5h reading expired`, or
  `5h usage unknown`, and the window row keeps only `resets 23:10`. Then, in both modes: a usage
  bar, the seven-day line, the reset time, session counts, a data-age row when the reading is
  stale, and `Caffeinate` / `Auto-resume` toggle rows. A click runs an explicit
  `pa-monitor caffeinate|auto-resume on|off` relative to the state it rendered (never `toggle`), so
  a stale display cannot invert what you saw. The `Title:` row sits just above `Refresh` in every
  state, including the message-only ones.

The toggle rows need the `caffeinate` and `auto_resume` keys of `status --json` (above) and are
hidden when talking to an older client. The plugin refreshes every 30 seconds.

Enable it from Home-Manager (darwin only; requires `enable = true`):

```nix
{
  phillipgreenii.programs.pa-monitor = {
    enable = true;
    swiftbar.enable = true;
    # swiftbar.pluginDir   = "Library/Application Support/SwiftBar/Plugins"; # home-relative (default)
    # swiftbar.staleAfterS = 600; # default: settings.stale_after_s, else 600
  };
}
```

This only installs the generated plugin file (`pa-monitor.30s.sh`, with the pa-monitor binary baked
in so the client matches the daemon) at `~/<pluginDir>`. Installing SwiftBar and setting its
PluginDirectory is the consuming flake's job, and MUST use the same string as `swiftbar.pluginDir`.
The renderer itself is the internal `pa-monitor-swiftbar` package (`packages/pa-monitor-swiftbar`).

## Labels

Generic label keys (the contract) populated by built-in detectors and shell-out decorators:

`workspace.terminal`, `workspace.scope`, `workspace.project`, `workspace.repo`, `agent.kind`, `agent.role`, `agent.mode`, `model`, `plan_tier`, `block.id`, `week.id`.

Consumer-specific values (e.g. `workspace.scope=zr`) come from external shell-out decorators registered via the nix module. Decorators must reside under `/nix/store/` — the binary path is `filepath.Clean`-canonicalised and prefix-checked.

A decorator's `command` is a shell-words string: the first word is the `/nix/store/` binary and any remaining words are passed as arguments, and an optional `[decorator.env]` table forwards extra environment variables to the child (merged onto the minimal base env of `PA_MONITOR_DECORATE=1` + a fixed `PATH`). This lets a **generic** decorator be configured with flags and env directly from `config.toml` — no per-consumer `writeShellScriptBin` wrapper is required:

```toml
[[decorator]]
name = "scope"
command = "/nix/store/…-pa-monitor-decorator/bin/decorator -rule scope"
timeout_ms = 1500

[decorator.env]
PA_MONITOR_SCOPE_RULES = "acme:~/acme"
```

A single-path `command` with no arguments and no `[decorator.env]` behaves exactly as before.

## Storage (XDG)

| Purpose                           | Path                                                                                                 |
| --------------------------------- | ---------------------------------------------------------------------------------------------------- |
| Config                            | `$XDG_CONFIG_HOME/pa-monitor/config.toml`                                                            |
| Unix socket                       | `$XDG_RUNTIME_DIR/pa-monitor/daemon.sock` (Linux) / `$XDG_STATE_HOME/pa-monitor/daemon.sock` (macOS) |
| PID lock                          | same directory as the socket, file `daemon.pid`                                                      |
| Runtime state (caffeinate toggle) | `$XDG_STATE_HOME/pa-monitor/runtime.json`                                                            |
| Daemon stderr (LaunchAgent)       | `$XDG_STATE_HOME/pa-monitor/launchd-stderr.log`                                                      |
| `sessions` summary cache          | `$XDG_CACHE_HOME/pa-monitor/sessions-<hash>.cache` (`~/.cache` when `XDG_CACHE_HOME` is unset)       |

`pa-monitor sessions` keeps one summary per transcript file in that cache (claude-transcript's
`SessionsWithOptions`), so a call re-reads only the transcripts whose size or modification time
changed; every transcript still takes part in the resume/fork merge, so the output is the same as
an uncached scan. A cold call checkpoints the cache every few seconds, so a call killed by a
caller's deadline keeps most of what it read. The cache is disposable: deleting it only costs one
full re-read, and a corrupt or outdated file is ignored and rebuilt. `sessions --stats` prints one
line to stderr with the files listed, parsed and reused, the cache writes and the cache size.

`pa-monitor sessions` and `pa-monitor search [--substring] <query>` look back at most 7 days, because
pa-monitor only shows recent sessions. With no `--since` the window is the last 7 days (for `sessions`
the document then carries `"defaulted_since": "<RFC3339>"` and stderr says so). `--since` may narrow
the window, never widen it: a `--since` older than 7 days before now is a usage error (exit 2), not a
silent clamp, and there is no `--all`. History older than 7 days is searched with
`pg-claude-code-recorder search` or `query` directly. `sessions` lists sessions whose first record
falls in `[--since, --before)`; `search` takes `--session <id>`, `--since` and `--before` the same way.
The recorder's substring scan (`search --substring`) walks records newest first from the time index and
always runs inside the window. If a query still hits the recorder's 30 s deadline, the error says to
narrow it with `--since` (or `--session` for `search`) or to use the recorder directly.

## Profiling (pprof)

The daemon can expose Go's runtime profiler (`net/http/pprof`) for diagnosing CPU or memory use.
It is off unless `PA_MONITOR_PPROF_ADDR` is set. The Home-Manager module sets it by default
(`phillipgreenii.programs.pa-monitor.pprof.enable`) to the unix socket
`$XDG_STATE_HOME/pa-monitor/pprof.sock`, created with mode `0600`.

The implementation is the shared package `github.com/phillipgreenii/x/pprofserver`.

The runbook `docs/go-daemon-profiling-runbook.md` in the `nix-repo-base` repository is the
authoritative home of how to capture and read a profile. Its "Capture a CPU profile with curl over a
unix socket" section holds the fetch recipe (`go tool pprof` cannot dial a unix socket), and its "Do
not use SIGQUIT for a goroutine dump" section explains why a signal is the wrong way to get a dump
from this daemon. Use `$XDG_STATE_HOME/pa-monitor/pprof.sock` as the socket in those recipes.

The listener accepts only an absolute socket path or a loopback `host:port`; any other value is
refused with a line on stderr and the daemon keeps running.

## Configuration

`config.toml` (`~/.config/pa-monitor/config.toml`) is nix-rendered; see `internal/config/config.go`
for all keys. Defaults work for most users.

### `[otel]` block

Controls OpenTelemetry export for the daemon, cmux-bridge, and TUI. There is no `protocol` key —
the exporters are gRPC-only; the endpoint URL scheme selects transport (`http://` = insecure gRPC).

```toml
[otel]
endpoint = "http://127.0.0.1:4317"

[otel.resource_attributes]
# Optional extra resource attributes attached to every export.
# "deployment.environment" = "dev"
```

| Key                          | Type       | Description                                    |
| ---------------------------- | ---------- | ---------------------------------------------- |
| `otel.endpoint`              | string     | OTLP gRPC endpoint. Omit to disable OTel.      |
| `otel.resource_attributes.*` | string map | Extra resource attributes (key = value pairs). |

### Other keys

| Key                                           | Type | Default | Description                                                                                                                                                     |
| --------------------------------------------- | ---- | ------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `auto_restart_on_version_mismatch`            | bool | `false` | Opt the `cmux-bridge` and `tui` into re-executing themselves on a daemon-version upgrade — see [Client self-restart](#client-self-restart-on-version-mismatch). |
| `auto_session_wrap_up.enable`                 | bool | `false` | Opt in to the AutoSessionWrapUp nudge — see [AutoSessionWrapUp](#autosessionwrapup-nudging-idle-but-live-sessions-before-the-cache-expires).                    |
| `auto_session_wrap_up.idle_threshold_minutes` | int  | `45`    | Minutes a session must be Idle before the nudge fires.                                                                                                          |
| `caffeinate_battery_hold_pct`                 | int  | `30`    | On battery at or below this charge, start no new `caffeinate` — see [Low-battery rule](#low-battery-keep-awake-rule). `0` disables the rule.                    |
| `caffeinate_battery_release_pct`              | int  | `20`    | On battery at or below this charge, stop a running `caffeinate`. Capped at the hold value.                                                                      |
| `caffeinate_battery_hysteresis_pct`           | int  | `5`     | Charge must exceed hold plus this before the normal rule resumes on battery.                                                                                    |

## TUI symbols

Status glyph shown next to each session (see `internal/render/modals.go` for the in-app legend):

| Glyph | Status   | Meaning                                 |
| ----- | -------- | --------------------------------------- |
| `●`   | working  | actively producing output               |
| `○`   | idle     | waiting for input                       |
| `◐`   | blocked  | has work but can't proceed (see status) |
| `⏸`   | paused   | blocked on a usage/rate limit           |
| `?`   | awaiting | blocked on human input                  |
| `☾`   | dormant  | idle 20m+ (resumable)                   |
| `⊘`   | auth     | authentication failure — run `/login`   |
| `⚠`   | error    | retryable error (auto-resuming)         |
| `✗`   | error    | non-retryable error                     |

## Keybindings (TUI)

| Key                  | Action                              |
| -------------------- | ----------------------------------- |
| `up`/`down`, `j`/`k` | Move cursor                         |
| `enter`              | Open session details                |
| `esc`                | Close session details               |
| `t`                  | Toggle tokens vs. cost display      |
| `a`                  | Toggle active-only vs. all sessions |
| `n`                  | Toggle name vs. id display          |
| `C`                  | Toggle caffeinate                   |
| `q`/`ctrl+c`         | Quit                                |
