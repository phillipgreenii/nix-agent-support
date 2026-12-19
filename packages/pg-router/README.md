# pg-router

`pg-router` routes typed events from configured sources to configured handler
roles over a durable queue. `run-until-idle` boots the core, discovers once,
dispatches a session per configured role (in config order) up to each role's
cap, and drains the queue to idle before tearing every `pg-router-*` tmux
session down and exiting; `run` boots the same core as a long-running daemon
instead. Bare `pg-router` (no subcommand) requires an explicit subcommand.

> **Behavior:** how pg-router should behave as an **orchestrator** — the drain, roles &
> queries from config, and the agent-runner / query-source contracts — lives in the
> [behavior docs](docs/behavior/README.md). The **workflows** built on pg-router
> (reviewing PRs, shepherding changes, working a backlog) are defined by the
> deployment, not here. For how the code realizes a review flow today, see the
> downstream reference [`docs/pr-review-flow.md`](../../docs/pr-review-flow.md).

`pg-router-probe` clears a future deferral on a matched, non-human bead when its alert fires a new
episode; see [`docs/probe-undefer.md`](docs/probe-undefer.md).

## Folded members and the import boundary

`pg-router-heartbeat`, `pg-router-probe` and `pg-router-sensors` are built from this one Go module
(one `go.mod`, `go.sum`, `gomod2nix.toml` and `update-deps.sh`). Each keeps its own `packages/<name>`
directory holding only `default.nix`, its own flake attribute and its own `<name>-go-tests` check;
its sources live under `cmd/<binary>` and `internal/<member>` here (`internal/sensors/...` for the
sensors). `members.json` lists the members and the shared set (`api/...`, `conformance`, `procenv`, `schemas`);
both the nix filesets (`members.nix`) and the boundary test read it, so a member binary's `--version`
changes only when its own fileset changes, and a member-only edit leaves the router's unchanged.

Go's `internal/` rule no longer separates members inside one module, so `boundary_test.go` enforces
it: a member imports only the standard library, third-party modules, its own subtree and the shared
set; the router engine imports no member; nothing imports a `cmd/` package; the heartbeat imports the
standard library only; and each member binary's import closure stays inside its own fileset. Adding a
package to the shared set is a deliberate edit of `members.json`.

The handlers member (`pg-router-ccpool-handler`) is built from this module too: `cmd/pg-router-handler-ccpool`
and `cmd/pg-router-handler-command` with their sources under `internal/handlers/...`. Its flake
attribute and `pg-router-ccpool-handler-go-tests` check (which enforces a per-package statement-coverage
gate) are separate; a role names one of the two binaries as its `handler`.

## Health snapshot (`pg-router-health-snapshot`)

`pg-router-health-snapshot` (member `snapshot`, sources in `cmd/pg-router-health-snapshot`) writes the
raw state the weekly health review reads into ONE file and prints the file's path; the reviewer reads
that file and judges, and does not re-gather. It reads raw sources directly, never `pg-router status`.
It judges nothing, files no bead and grants nothing.

The file has six sections, each ending `status: ok` or `status: denied: <reason>`, so an unreadable source
is stated and never drops the others. Exit 0 on a partial snapshot; non-zero (1) only when the file cannot
be written; 2 on a usage error.

| Section     | Reads                                                                                                                                                                                                                                                                                |
| ----------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `core`      | `launchctl list com.phillipg.pg-router-daemon`, `ps`, `lsof` for the listening ports `9820` (metrics) and `4317` (OTLP), mtime, size and newest timestamp of `events.jsonl`, `queue.jsonl` and `launchd-stderr.log` in the state directory, WARN and ERROR counts grouped by message |
| `host`      | load1 against the producer backoff threshold (default 50, `DefaultLoadBackoffThreshold` in `internal/config/config.go`; the daemon skips ticks at `internal/daemon/daemon.go:1257`), disk free, count of `producer tick skipped` lines                                               |
| `listeners` | `pg_router_listener_pending{role}` and `pg_router_listener_oldest_pending_age_seconds{role}`, now and as a 24h `max_over_time`, from Prometheus. It never reads `pg_router_queue_depth` (see "Reading backlog in a health review" below)                                             |
| `ccpool`    | each registered pool's state directory, `ccpool list` and its `needs_input` sessions, the `ccpool_pool_capacity` gauge (the `pool-capacity.prom` writer is retired), counts of launch errors in the handler and router stderr logs                                                   |
| `beads`     | open P0 and P1 beads, open `human` beads matching `pg-router`, `ccpool` or `escalat`, open `escalated` beads naming `pg-router-probe` (probe alerts) with a count                                                                                                                    |
| `alerts`    | firing Grafana alerts, and the alert names Grafana reports compared with the `ALERTS` series in Prometheus (names in one and not the other)                                                                                                                                          |

Endpoints and paths are flags with environment fallbacks: `--prometheus-url` (default `http://127.0.0.1:9090`,
as `pg-router-heartbeat`), `--grafana-url` (default `http://127.0.0.1:3000`; token from
`PG_ROUTER_PROBE_GRAFANA_TOKEN`; path `/api/alertmanager/grafana/api/v2/alerts`), `--state-dir` (`PG_ROUTER_LOG_DIR`), `--handler-state-dir`,
`--ccpool-registry-dir`, `--load-threshold`, `--ports`, `--out`. `bd` and `ccpool` must be on `PATH`.
Tests run against a fixture state directory and fake Prometheus and Grafana servers.

## Subcommands

| Command                                                        | Description                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| -------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `run [--metrics-addr <host:port>] [--shutdown-deadline <dur>]` | boot the core and run indefinitely, producing + dispatching on a fixed poll interval, until SIGINT/SIGTERM requests shutdown (which stops new offers, lets in-flight dispatches finish for about 38 percent of the shutdown deadline (20s of the default 53s), then cancels any still running before the `preShutdown` sweep; a dispatch cancelled that way is handed back un-accepted, not counted as a failure, and the next router re-offers it). `--metrics-addr` opts into an OTel Prometheus `/metrics` endpoint (disabled by default) — see [Observability](#observability). `--shutdown-deadline` (also on `run-until-idle`; default 53s) is the ONE hard deadline for the whole shutdown: its phases (drain, `preShutdown` hooks, in-flight tail, flush) take shares of it, a shutdown still running when it passes logs `shutdown_overrun` naming the phase and exits 10, and a second signal kills at once. The nix module passes it and derives launchd's `ExitTimeOut` as deadline plus 7s |
| `run-until-idle`                                               | boot the core, discover once, drain the queue to idle, then exit                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| `run-query [--json] query:<name>`                              | smoke-test one named source's query once, read-only, and print the matches it would emit (text, or one JSON object with `--json`)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| `run-role [--json] <role> <json>`                              | dispatch one caller-supplied event through a role, then tear down (smoke test; `--json` reports the outcome as one JSON object). `<json>` is a full event blob, the same shape `push-inject <json>` takes — there is no bead-id shorthand any more                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| `config --print-defaults`                                      | print the built-in default `config.toml` (a copy-paste start)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| `config --show [--json]`                                       | print the resolved config path, role set (each role's command, survives_shutdown value and the `role` object it is sent), and worker dispatch scalars (permission-mode/allowed-tools/budget); text, or one JSON object with `--json`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| `push-inject <json>`                                           | inject one operator-supplied event into the **running** core (text, or JSON with `--json`)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| `status`                                                       | inspect the **running** core: resolved config, live deliveries, per-`type` queue depths, plus resource levels/mode/listeners/sources/unmatched bindings/recent activity (text, or JSON with `--json`)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| `tui [--socket <path>] [--token <tok>]`                        | continuous-interactive view: polls `status`'s activity ring and offers `pause`/`resume` from the same screen — never a third affordance. No `--json` (it is a terminal UI). **Never fails on "no running core"**: it renders a no-core screen and keeps polling instead (`ADR 0036`)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| `pause [--for D]`                                              | set the `router` resource to `PAUSED` on the **running** core (`INV-LIFE-2`) — see [below](#pause--resume--level--operator-level-control)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| `resume [--all]`                                               | clear the operator `router` override (or, with `--all`, every operator level override) — see [below](#pause--resume--level--operator-level-control)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| `level list\|set\|clear\|refresh`                              | read, override, clear or refresh **resource levels** on the running core — see [below](#pause--resume--level--operator-level-control)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| `version`                                                      | print the version and exit                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| `help`                                                         | print help and exit                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |

`<role>` is the role's configured `name`; `<name>` in `query:<name>` is a `[[query]]`'s configured
`name`.

### `push-inject` — operator event injection

```
pg-router push-inject [--json] [--socket <path>] [--token <tok>] '<event-json>'
```

`push-inject` is the **operator-facing front door to the push-ingest path**: it validates the
event against the `cli.push-inject` message schema, locates the running core, and performs the
**same core-side enqueue** as the `ingest-event` manager callback — durable via the queue,
delivered at-least-once and deduped (`INV-EVT-*`). It is **distinct from** `ingest-event` (a
manager→core callback) and from `run-role` (a smoke test that tears down). Primarily for
manual/test injection.

It locates the core via `--socket`/`--token`, else `PG_ROUTER_SOCKET`/`PG_ROUTER_TOKEN`, else the
discovery record under the log dir, and **forwards the event over that socket** — the core owns
the durable queue in another process, so nothing is enqueued locally. With **no core running it
fails** with a "no running core" error and **exit 3** (unavailable); it never starts one
([ADR 0036](../../docs/adr/0036-pg-router-cli-never-auto-starts-a-core.md)).

Exit codes are `0` accepted, `2` a **usage** error, `3` no running core, and `1` for everything
else — the shared workspace codes ([ADR 0127](../../docs/adr/0127-pg-router-exit-codes-are-the-shared-workspace-codes.md)),
because the common contract's pre-accept **busy** sits at `9` and no longer occupies `2`
([ADR 0042](../../docs/adr/0042-coarse-exit-code-convention-busy-is-not-2.md)). A malformed or
non-schema-valid **event** is not a usage error: it fails on the same path as a refused enqueue, so
it exits `1`.

The success report says the core **accepted** the event, never "enqueued": a still-retained
duplicate id is also accepted (`INV-EVT-3`) and the reply has no field that separates a fresh
append from an absorbed re-emit. The auth **token is never printed**, in either output mode.

### `status` — inspect a running core

```
pg-router status [--json] [--socket <path>] [--token <tok>]
```

`status` is the operator-facing INTF-CLI inspection verb: resolved configuration,
live deliveries, and per-`type` queue depths — the three inspection MUSTs
interfaces.md's "Inspecting a running core" declares — plus the current resource level
state, run mode, registered listeners/sources, unmatched bindings, and recent
dispatch-outcome activity (`internal/activity.Ring`, Task 3.4). It locates the
core the same way `push-inject` does (`--socket`/`--token`, else
`PG_ROUTER_SOCKET`/`PG_ROUTER_TOKEN`, else discovery under the log dir) and **never
starts one** ([ADR 0036](../../docs/adr/0036-pg-router-cli-never-auto-starts-a-core.md)).

The human-output form orders its sections for incident scanning — header
(core/socket/config/`queue log` size/levels/mode), then `QUEUES`, `DELIVERIES (live)`,
`ACTIVITY (last 10)`, `LISTENERS`, `SOURCES`, `UNMATCHED BINDINGS` — and never
omits a section silently: an empty one renders an explicit `(none)` marker
instead. `--json` emits the `cli.status-reply` wire schema verbatim, which now
also carries `activityDropped`: true iff a `since`-cursor request named a
cursor older than what the ring still retains, i.e. some activity entries in
that gap were already evicted (`internal/activity.Ring.Read`). This CLI's own
`status` call never sends `since` (see `runStatus`'s doc), so `activityDropped`
is always `false` through this subcommand today — the field exists for a
future since-cursor caller (Task 4.0's TUI).

Exit codes match every other operator subcommand: `0` ok, `2` usage, `3` no running core, `1`
everything else (`9` is reserved for the pre-accept busy decline, which this
read-only verb never returns).

### `pause` / `resume` / `level` — operator level control

```
pg-router pause [--for DURATION] [--owner WHO]
pg-router resume [--all] [--by WHO]
pg-router level list [--json]
pg-router level set RESOURCE LEVEL (--for DURATION | --until-cleared) [--owner WHO] [--json]
pg-router level clear (RESOURCE | --all) [--by WHO]
pg-router level refresh [RESOURCE...] [--json]
```

A **resource** is a measured or declared condition with an ordered scale (for example `disk` with
`PLENTY > OK > TIGHT > EXHAUSTED`, or a tracker resource `beads_<tracker>` with `UP > DOWN`'s two
levels), and a **level** is its current position on that scale. Sensors report levels; an operator
**override** is a level that wins while it is fresh. A registration (`[[role]]` or `[[query]]`)
declares `requires = [ "<resource> <op> <LEVEL>", ... ]`, an AND-only list of clauses; a resource it
does not name is one it does not care about. `==` and `!=` stay allowed on graded scales, but
prefer `>=` and `<=`. `pg-router explain <role>` prints the current decision and
`pg-router doctor --clauses` lists the clauses in force.

`pause` and `resume` are sugar for setting and clearing the `router` resource at level `PAUSED`
(owner: the operator). A bare `resume` clears **only** that override, so a level another system
owns is never cleared by accident (`resume --all` clears every operator override).

An override is capped: `--for` takes a duration of at most 24 hours (a longer value is refused, never
clamped), and `--until-cleared` holds until `level clear`. Levels are records in the event log
(`<LogDir>/queue.jsonl`, see "Queue log compaction" below), so they survive a restart. A level acts
on **participants, never on events**: while a registration's requirement is not met, each emitter
that requires it is not polled, each listener that requires it is not dispatched to (and its pull is
rejected naming the resource), pushed events are still accepted, acks and confirmations still
processed, and queued events stay queued; a listener whose requirement is met still receives them.
The built-in `type = "timer"` query (the timer emitter) is never blocked. A listener that is still
blocked when an event's final attempt falls due loses that event, so a long hold drops events
(counted in `pg_router_requirement_drops`).

**Operator convention: a tracker's server going down.** Before taking a shared issue-store server
down (for example a schema migration), the operator sets EACH tracker's level, with no lease:
`pg-router level set beads_<tracker> DOWN --until-cleared`. It needs a running core, so set it
BEFORE the router is stopped, and clear it last with `pg-router level clear beads_<tracker>`, once
the server is verified healthy. Registrations that never touch beads name no `beads_<tracker>`
clause and keep running; an emitter/listener pair that must stay live together MUST leave the
resource unmentioned on BOTH sides (a heartbeat emitter whose listener still requires it just queues
events). A long hold drops events whose TTL lapses. Before an upgrade that removes the old gate
mechanism, record any gates still set and re-apply each as a `level set`: gates are not translated,
and the startup log names every one that was dropped (`legacy_gate_dropped`). The full migration
procedure is `docs/beads-1-3-1-schema-migration.md` in the deployment repository that owns the
tracker names.

These commands are **socket clients**: they need a
running core and fail with `no running core` (exit `3`) otherwise — they never start one
([ADR 0036](../../docs/adr/0036-pg-router-cli-never-auto-starts-a-core.md)). See `MIGRATION.md`'s
"Gates: file-backed gates replaced by the Gate Registry" for what was removed from the original
file-backed gates, and "Levels replace gates" for the replacement of the gate registry itself.

### Manager → core callback subcommands

The core also carries the **manager→core callback** subcommands. These are **not** operator
commands: the core hands a registered participant one command string with `--socket` and `--token`
already baked in, and the participant appends its arguments and runs it (see the behavior docs'
`INTF-CLI`).

| Command        | Description                                                                                                                                                                                                                                                                                                                                                |
| -------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `ingest-event` | deliver one or more events to the **running** core: request JSON on stdin, reply JSON on stdout, coarse exit code (0 ok / 1 error / 2 usage / 3 no running core / 9 busy)                                                                                                                                                                                  |
| `self-status`  | push the caller's own status (healthy/degraded/unavailable) to the **running** core, naming the `participantId` it registered under: request JSON on stdin, reply JSON on stdout, coarse exit code (0 ok / 1 error / 2 usage / 3 no running core / 9 busy). Every registered participant kind gets this callback, unlike `ingest-event` (a source's alone) |

`ingest-event` locates the core via `--socket`/`--token`, else `PG_ROUTER_SOCKET`/`PG_ROUTER_TOKEN`,
else the discovery record under the log dir. With **no core running it fails** with a
"no running core" error and exit 3 — it never starts one
([ADR 0036](../../docs/adr/0036-pg-router-cli-never-auto-starts-a-core.md)).

`self-status` is not a way to ask the daemon how it is: it needs a JSON request object on stdin
(`schemaVersion`, `id`, `participantId`, `self`). Run with an empty stdin it exits 2 with a usage
message naming the required shape, instead of sending nothing to the core. To inspect the daemon use
`pg-router status`.

`pg-router doctor` reads the config at the path resolved from the **current directory**
(`.pg-router/config.toml`), not the running daemon's config. Run from a directory without that file
it therefore prints `warn config: no config file at <path>` (naming `PG_ROUTER_CONFIG`) and
`warn validate: nothing validated` even when the daemon runs from another (for example a store)
config; when it reaches a running core whose enabled roles differ from the loaded config's it also
prints `warn roles:`. These warnings do not change the exit code. This is intended: doctor validates the config a
`pg-router` started from that directory would use. Use `pg-router config --show` or
`pg-router status` for the daemon's own resolved config.

## Roles, prompts & queries (`config.toml`)

Roles, their prompts, and their discovery queries are configured in a repo-local
`<RepoRoot>/.pg-router/config.toml` (override the path with `PG_ROUTER_CONFIG`). When
no config file is present, pg-router uses the **built-in feedback, worker, and
review roles**. Run `pg-router config --print-defaults` to see the full
schema and the canonical defaults, then copy it and edit.

A query is a tagged union discriminated by a `type` field; a role is not:

- **role**: declared once, with the **adapter** that runs it (`handler`, an absolute path to a
  command the core invokes over the wire contract, `DEC-WIRE-1`), an opaque `[role.config]` table
  and an optional `survives_shutdown`; a role carries no `wrap`, because a command is opaque to
  pg-router. There is no role `type`: what kind of work a role does is its
  adapter's business, and a new kind of runner is a new adapter with no change to pg-router
  (`INV-ROLE-1`; the keys and the two dispatch paths are `DEC-ROLE-1`). For the command-style
  adapter, completion = exit code: a non-zero exit fails the
  dispatch; the error (and so the `dispatch result` WARN line) ends with
  `: stderr tail: <text>` — the handler's last ~2 KiB of stderr, redacted,
  collapsed to one line (lines joined by `|`), and prefixed `...` when cut.
  A successful run's stderr is never logged. A role MUST set `handler`: a role without it is an
  error naming the role (`DEC-ROLE-1`); see `MIGRATION.md`'s section on the handler split.
- **ccpool `onFailure`** (in the ccpool adapter's `[role.config.ccpool]` table): `unclaim` releases the
  bead, `support-request` files a support-request bead that blocks the work bead (in degraded mode it
  adds the `human` label instead), and `escalate` adds the `escalated` label (never `human`) so
  the escalation-triager, not a person, decides what happens next. For a session that died, the
  degraded `support-request` write and `escalate` both write a comment first (the session, worktree,
  branch and whether uncommitted work was left) and release the claim in the same single `bd update`.
  The former value `add-human` was removed: it fails validation and `pg-router doctor` with a message
  naming `support-request`, as does any unknown value (the message lists `unclaim, escalate,
support-request`).
- **query `type`**: `command` (run an executable that emits items as
  JSON/JSONL — an opaque token pg-router just invokes and never interprets, so
  this is how you wire pg-router to an issue-tracker CLI, a code-host CLI, or anything else) or
  `event` (an in-process correlated-event source for the aggregator/saga
  path). `beads-ready` / `beads-list` / `github-issues` / `jira-issues` were
  typed query sources here through pg2-n75tk; each one typed "how another
  tool is configured" into Core, which the config surface is not supposed to
  know, and `jira-issues` specifically was structurally unsatisfiable (its
  backing command exists only in a downstream flake this one cannot depend
  on). See `MIGRATION.md` for converting an old config using one of the four
  removed types to an equivalent `command` block, worked through for each.
  The built-in feedback/worker/review defaults (`pg-router config
--print-defaults`) are themselves the worked beads-ready -> command example:
  each is now printed as a `command` block shelling to an issue-tracker CLI piped through `jq`.
  `MIGRATION.md` also carries a worked example (not a migration) wiring a
  `command` source to `pg-connector`'s `ci` capability as a per-connector CI
  health probe (bead `pg2-h410q`) — it surfaces through the same Sources pane
  `failing ×N`/`stale <duration>` rendering every other source uses, no core
  or TUI change required.

A role's own behavior (its completion policy, failure actions, prompt or argv, budgets and
isolation) is **not** pg-router's: it lives in the role's `[role.config]` table, which pg-router
carries to the role's adapter on every request and never reads (`INV-ROLE-2`). Each adapter's own
behavior docs name its keys, so adding a key to a role never changes pg-router.

> **Monorepo config hygiene:** add `.pg-router/` to your monorepo's
> `.git/info/exclude` so a repo-local pg-router config (and its prompts) is never
> committed there. `pg-router run-until-idle` warns at pre-flight if
> `.pg-router/config.toml` is git-tracked.

### Scheduling with a calendar trigger

A `type = "timer"` query fires on a period by default. Give it `kind = "calendar"` to fire at a
wall-clock time of day, optionally on named weekdays, in a named zone. The query's own `metadata`
table (string values only, at most 16 keys) rides on every tick, so a role bound to the event can
tell which schedule fired:

```toml
[[query]]
name = "weekly-scan"
type = "timer"
emits = ["scan.due"]
metadata = { schedule_id = "weekly-scan", lens = "security", scope = "repo", window = "7d" }
[query.trigger]
kind = "calendar"
at = "03:30"                 # required, 24-hour HH:MM
days = ["sun"]               # optional: mon tue wed thu fri sat sun; omit for every day
tz = "America/Los_Angeles"   # optional IANA name; default: the host zone at process start
on_missed = "run-now"        # required: "run-now" | "next-slot"
expires_in = "6h"            # optional, > 0; default: until the next slot
```

A command role reads the metadata through the handler's argv templates, for example
`{{index .Item.Metadata "lens"}}` (a tick also carries `scheduled_for`, the slot in the trigger zone,
and `on_missed = "true"` on a catch-up tick only):

```toml
[[role]]
name = "scan"
binds = ["scan.due"]
handler = "/abs/path/to/pg-router-handler-command"
[role.config.command]
argv = ["/usr/local/bin/scan", "--lens", "{{index .Item.Metadata \"lens\"}}"]
```

Rules:

- **Daylight saving.** A wall time that does not exist (spring forward) fires at the transition
  instant, the first instant after the gap, and the log says `calendar slot moved by DST gap`. A wall
  time that occurs twice (fall back) fires at its first occurrence, once.
- **Expiry caveat.** The tick expires at the next slot (or `expires_in` after it fires). Expiry bounds
  retries; it is not a hard "never runs after": an event already expired at attempt time still gets
  one last attempt. The event id is derived from the query name and the slot, so one slot is one event
  while it is retained.
- **Why `on_missed` exists (laptop sleep).** A host that sleeps through a slot, or a router that was
  not running at the slot, did not fire it. `run-now` fires ONE catch-up tick (marked
  `on_missed = "true"`, however many slots were passed over; the log counts them in
  `calendar slots superseded`). `next-slot` skips it and waits for the following slot. A slot counts
  as missed only when the router was not running, or the host asleep, at the slot: a pass that is
  merely late (load back-off, a slow query) still fires on time, and the state file records
  `late by <d>`. The first start of a calendar query fires nothing.
- **Edits are not detected.** The remembered slot is an instant, so editing `at` or `tz` is not
  noticed: under `run-now` a just-passed new slot can look missed and fire once.
- **Host-zone default.** Without `tz` the schedule follows the host zone at process start, so the same
  config fires at different instants on different hosts. Set `tz`. `pg-router doctor` warns when `tz`
  is unset and the host zone is UTC.
- **Mistakes fail early.** `pg-router config check` rejects a bad calendar trigger (one line per
  problem) and `run` refuses to start; nothing fails at fire time.

Seeing it:

- `pg-router status` prints one line per calendar query under SOURCES, for example
  `weekly-scan  calendar 03:30 sun America/Los_Angeles  last: 2026-11-01T03:30-08:00 fired | next: 2026-11-08T03:30-08:00 | on_missed=run-now`,
  or `... last: 2026-11-01T03:30-08:00 SKIPPED (on_missed=next-slot, router not running) | next: ...`
  (the stored outcomes `fired`, `catch_up` and `skipped` render as `fired`, `catch-up` and `SKIPPED`;
  the reason is shown as stored). `status --json` carries the same data in `sources[].calendar`.
- `pg-router config check` prints each calendar query's resolved schedule and next fire.
- `pg-router run-query query:<name>` prints the smoke tick with its metadata, says its slot is now,
  and lists the next three fire times; it enqueues nothing and writes no state.
- State lives in `calendar-state.json` under the log directory. `doctor` gives one `warn` line when it
  is corrupt or cannot be written (a corrupt file is treated as no state).
- Logs: Info `calendar tick fired`, `calendar slot skipped`, `calendar slot moved by DST gap`,
  `calendar tick late by more than one poll interval`; Warn `calendar slots superseded`,
  `calendar slot skipped` (reason `enqueue failed`), `calendar clock clamp`,
  `calendar state write failed`, `calendar state unreadable`.

### Resetting a settle consumer (`ledger drop`)

A query that declares `settle` keeps a durable lane ledger (`<LogDir>/ack-ledger.json`). A consumer
reset (`--reset`) replays history, so the ledger of that query MUST be dropped first, or the core
would report tokens of the old history. The reset is an operator step; the adapter does not signal it.

`pg-router ledger drop <query>` deletes every lane of one query (lane lists, tokens, settled ids and,
with them, the lane retention of accepted ids); other queries are untouched. It is offline only: it
takes the queue log's lock and is refused with exit 9 (busy, nothing changed) while any daemon runs.
That is narrower than "refuse only while a settle is in flight": a running core holds the ledger in
memory and rewrites the file at its next poll, so an edit under it would be undone, and a stopped
router has no settle in flight by construction.

Order:

1. Stop the router (the `ledger drop` is refused while it runs). Pausing the query is not enough.
2. `pg-router ledger drop <query>`; it prints `dropped N lane(s) of query <query>` (N may be 0 when
   the query held no lane, which is also success).
3. Run the consumer reset: `pg-connector <type> changes --reset` with the consumer id.
4. Start the router.

Success: the first poll re-reads history and the ledger holds fresh tokens from that poll; no report
of a pre-reset token is sent (the first `settle` carries a token of the replayed history); the
redelivered events are absorbed as at-least-once duplicates. Check afterwards that
`pg_router_source_frontier_age_seconds{query}` restarts from zero (it counts from the first moment the
core sees an id on a lane) and that `pg_router_source_settle_failures_total{query}` does not climb.

### Re-running a transiently failed dispatch

A failed dispatch is normally accepted and never re-run (`INV-FAIL-1`: post-accept failures are the
handler's). A `[[role]]` MAY opt in with `max_dispatch_retries = N` (0 = off, the default; hard cap 3) for a handler that has no retry of its own, such as a command wrapper whose child was killed
under host overload. Only **transient** failures are re-run (`killed`, `deadline`, `unavailable`;
never a deterministic failure or a failure during shutdown), at most N times per event, at the
role's retry cadence (`[role.retry]` / `[pool].retry`), and never past the event's `expiresAt` — so
the event MUST carry a future `expiresAt` or its single attempt is also its last. Each re-run
increments `pg_router_dispatch_retries{role,class}`; the failed attempts still count as
`handler-error` and the hand-back as `declined` with reason `dispatch-retry` (`DEC-RETRY-2`).
The handler MUST be idempotent per event (delivery is already at-least-once).

A `[[role]]` MAY also opt in to a **redrive** of an event whose dispatch ended failed on a transient
class (retries spent or window closed), for an outage longer than one window (ADR 0121):

- `max_redrives = N` (0 = off, the default; hard cap 2, a larger or negative value fails config
  load). The router enqueues one fresh copy of the event: a new id (`<id>~r<generation>`), generation
  plus 1, a new `expiresAt` of its `notBefore` plus the original window, and a fresh retry count.
- `redrive_delay = "1h"` (a Go duration, default 1 hour, must be positive): the redrive is offered
  to no handler before `notBefore` = failure time plus this delay.
- Never redriven: a deterministic failure, a shutdown hand-back, a success, an event whose
  generation already equals `max_redrives`, or one whose entity (the id before `@`) has since had
  a later event accepted by the role. A redrive that cannot be enqueued counts as a normal terminal
  failure.
- Bound: one original event gets at most `(1 + max_redrives) x (1 + max_dispatch_retries)` attempts
  (12 at the hard caps), however often the daemon restarts, because the generation rides on the
  event and the retry count is in the queue log.
- Each redrive increments `pg_router_dispatch_redrives_total{role,class}`. Only the last
  generation's terminal failure counts toward `pg_router_dispatch_failed_total` and is recorded in
  `dead-letters`, so a recovered redrive is not a page.
- A redrive is a new event of the same type, so every role bound to that type is offered it
  (handlers MUST be idempotent per event, as above).

### Why a no-op role is dispatched again every poll

A pull source (a `[[query]]` with a `period` trigger) is a **level** report: each tick it lists every
item that is still in the state it selects (for example `fix-ci-ready`), and the core turns each one
into an event whose id is derived from the event type and the item id. The core does **not** remember
what a role did with an item. Three designed properties combine:

- The default event is born expired (`DEC-EVENT-1`): its one offer is also its last, and the
  retained-id set that de-duplicates re-emits lives only as long as the event does. So the next tick's
  re-emit of the same item is **not** absorbed; it is a new offer ("re-emission, not resurrection").
- The dispatch outcome is opaque to the core (`ADR 0065`, "Wire contract"): it relays `actions=[]`
  from the handler and never branches on it, and it keeps no per-offer history, so it has no input
  from which to decide "the last result was empty and nothing changed".
- Whether an item needs more work is the role's decision, and the source's list is how the role says
  "done": an item stays in the list until the role (or the world) changes its state.

So a role that exits with `actions=[]` while its item stays selected is dispatched again one poll
later, forever. That is what the `fix-ci-script` role (bound to `fix-ci.ready`, source
`fix-ci-source`, every 60s) does for a `fix-ci:` bead whose rerun was already requested and whose CI
has not changed: one `dispatch result ... actions=[]` line about every 68 seconds per bead (the 60s
period plus a dispatch) until CI turns green or the shim labels the item `script-gave-up`.

The router deliberately does not suppress these, because a router-side "skip after an empty result"
would need per-item outcome memory the core does not keep and would starve roles whose inputs live
outside the event (CI state, a clock, another bead). The fix for a noisy empty cycle belongs where the
state is known:

- the **source** SHOULD stop listing an item the role has nothing to do for (a label or status the
  role sets, then excluded by the source's selector), or
- the **role** SHOULD record its own "waiting on X" marker and exit before doing expensive work, and
- a source whose cadence is wrong for its work SHOULD lengthen its `period` trigger.

Cost to expect: one command-role process chain per listed item per period. Count `dispatch result` rows per
`role` and `bead` in `events.jsonl` before changing a cadence.

## Configuration (pool-wide env)

Pool-wide settings come from `PG_ROUTER_*` environment variables; roles are NOT
configured via env (use `config.toml`). See `internal/config` for the full set.

- `PG_ROUTER_REPO_ROOT` — monorepo root the drain operates in (default: cwd)
- `PG_ROUTER_BEADS_PREFIX` — expected bead prefix, asserted at precheck (default unset: the
  assertion is skipped; set it to enforce a prefix)
- `PG_ROUTER_CONFIG` — explicit `config.toml` path (default `<RepoRoot>/.pg-router/config.toml`)
- `PG_ROUTER_LOAD_BACKOFF_THRESHOLD` — host 1-minute load average above which the long-running
  producer tick skips polling sources (it still dispatches, expires and publishes; skipped sources
  stay due and are polled by the first tick at or below the threshold). 0 or less disables; an
  unreadable load never backs off (default 50). The Nix module option
  `phillipgreenii.programs.pg-router.daemon.loadBackoffThreshold` (number, default 50) sets this
  for the daemon only; a hand-run `pg-router run` and the `periodicDrain` oneshot keep 50
  A skipped tick sets the gauge `pg_router_producer_load_backoff` to 1 and counts on
  `pg_router_producer_ticks_skipped_total`; the `pg-router-producer-load-backoff` alert fires only
  for a sustained backoff (a skipped-tick average above 0.7 over 2h). A `[[query]]` with
  `load_backoff_exempt = true` (for a cheap read-only poll) is still polled on a skipped tick.
  A `[[query]]` with `latency_critical = true` (a cheap, period-triggered, non-level poll) is
  polled concurrently in a pass of its own, never in the serial pass of the ordinary sources, so a
  slow ordinary source cannot delay its period; the load backoff still applies to it unless it is
  also `load_backoff_exempt`.
- `PG_ROUTER_BUDGET_TOKENS` — per-worker token budget; 0 = unlimited (default 0)
- `PG_ROUTER_BUDGET_COST` — per-worker cost budget in cents; 0 = unlimited (default 0)
- `PG_ROUTER_BUDGET_TIME` — per-worker wall-clock budget in seconds (default 1500)
- `PG_ROUTER_MODEL` — model override forwarded to the session runner (default: the handler's own default)
- `PG_ROUTER_EFFORT` — effort value forwarded to the session runner (default `max`)
- `PG_ROUTER_PERMISSION_MODE` — permission mode forwarded to the session runner for workers (default `dontAsk`: deny-by-default; `bypassPermissions` is the opt-in escape)
- `PG_ROUTER_ALLOWED_TOOLS` — tool allowlist forwarded to the session runner for workers (default: a conservative set; `git push` excluded. Empty clears the flag)
- `PG_ROUTER_AUTONOMOUS` — block AskUserQuestion so human-less workers never stall on the picker (default `true`)
- `PG_ROUTER_LOG_DIR` — override the event-log directory (default: the standard path below)
- `PG_ROUTER_ACTIVITY_RING` — dispatch-outcome activity ring buffer capacity (`internal/activity.Ring`, Task 3.4); default 512
- `PG_ROUTER_LOG_DIR` — override the event-log/state directory: `queue.jsonl` (events and level overrides), `events.jsonl`, the discovery record (default: the standard path below)
- `PG_ROUTER_ACTIVITY_RING` — dispatch-outcome activity ring buffer capacity (`internal/activity.Ring`, Task 3.4); default 512
- `PG_ROUTER_COMPACT_THRESHOLD_BYTES` — `queue.jsonl` size above which the write-ahead log is compacted
  to live state in the background; default `8388608` (8 MiB); `0` disables runtime compaction (the
  startup compaction still runs). `[pool].compact_threshold_bytes` in `config.toml` overrides it. See
  "Queue log compaction" below.
- `PG_ROUTER_MAX_LOG_BYTES` — the HARD size limit of `queue.jsonl`: at or above it new events are
  rejected with a `log_full` reason; default `67108864` (64 MiB). Accepts a plain byte count or a
  unit (`64MiB`, `200MB`, `1 GiB`); an unparseable value, zero or a negative is an error (never
  silently the default). `[pool].max_log_bytes` in `config.toml` overrides it and takes the same
  grammar: an integer or a string (`max_log_bytes = "64MiB"`); so does `compact_threshold_bytes`. The derived soft
  threshold is 90% of it, and `compact_threshold_bytes < soft < max_log_bytes` is enforced at load.
  See "Queue log size limit" below.
- `PG_ROUTER_TUI_INTERVAL` — `tui`'s poll interval, floor-clamped to `250ms` (default `1s`). Precedence:
  a CLI flag (none exists yet) wins over this env var, which wins over the built-in default; a value
  that fails to parse as a duration is a usage error naming the bad value.
- `PG_ROUTER_TEST_MODE` — set to `1` by `run-role`/`run-query` for the duration of that one smoke
  test, so a participant it dispatches (or a command-backed source it shells out to) knows a test
  is in flight; advisory only. Not meant to be set by an operator directly.

Precedence for every scalar above that a `[pool]` key can also set: `[pool]` wins over `PG_ROUTER_*` env, which wins over the built-in default — matching
`internal/config`'s package doc and `config --print-defaults`'s header. The XDG-global config
(`$XDG_CONFIG_HOME/pg-router/config.toml`, else `~/.config/pg-router/config.toml`) contributes
`[pool].budget` only, beneath the repo-local file and above env.

**Removed** (now per-role in `config.toml`, not env): `PG_ROUTER_MAX_WORKER`,
`PG_ROUTER_MAX_FEEDBACK`, `PG_ROUTER_FEEDBACK_ENABLED`, `PG_ROUTER_WORKER_ENABLED`,
`PG_ROUTER_SKILL_MD`, `PG_ROUTER_WORKER_SKILL_MD`. Set `role.cap` / `role.enabled` /
the role's prompt in `config.toml` instead; pg-router warns if any are still set.

## Observability

### Metrics

`internal/metrics` builds the full OTel metric catalog (queue depth, failure rate,
unconsumed-expired, unknown-type-rejected, throughput, backlog, liveness, dispatch
latency (deprecated), queue wait and run time, oldest pending age, per-listener in-flight,
per-listener pending count and oldest pending age
(`pg_router_listener_pending`, `pg_router_listener_oldest_pending_age_seconds`; no alert reads them),
source failures, deduped; the level-threshold measurements
`pg_router_requirement_blocked_seconds_total{role,resource,sole,steps_below}` and
`pg_router_dispatch_at_level_total{role,resource,level,outcome}` with
`pg_router_dispatch_at_level_seconds_total{role,resource,level}`, see `DEC-OBS-14`) against an injected `metric.MeterProvider` — the
core stays unaware of any concrete monitoring backend. `run`'s own `--metrics-addr
<host:port>` flag (or `PG_ROUTER_METRICS_ADDR`; the flag wins) opts a **daemon-mode**
run into a real backend: `cmd/pg-router/metrics_http.go`'s `startMetricsServer` builds
an OTel `go.opentelemetry.io/otel/exporters/prometheus` bridge on its own
`prometheus.Registry` and serves it at `/metrics` on that address. Omitted (the
default), no listener opens and the package's own read-back `ManualReader` default
stands unchanged. `run-until-idle` defines no such flag — a drain-and-exit pass has
nothing long-lived to scrape.

### Reading backlog in a health review

A router health review MUST NOT read `pg_router_queue_depth{type}` as a backlog. That gauge counts
events the queue still **retains**: a handled (settled) event stays until its time to live ends, so on a
busy weekday it climbs while every listener is caught up (for `pr.changed` it is roughly the last six
hours of arrivals). The same holds for the `backlog` sum. Retention, not backlog.

The backlog signals are the per-listener gauges, one series per registered role:

- `pg_router_listener_pending{role}`: how many retained, matching events the listener has not yet
  settled and could be offered now (0 when caught up; a redrive still waiting out its delay is not counted). A normally busy listener shows 1 or 2.
- `pg_router_listener_oldest_pending_age_seconds{role}`: age in seconds of the oldest of those (0 when
  nothing is pending).

Example for the `pr-change` role (the listener of `pr.changed` events):

```promql
max_over_time(pg_router_listener_pending{role="pr-change"}[1h])
max_over_time(pg_router_listener_oldest_pending_age_seconds{role="pr-change"}[1h])
```

A high `queue_depth` with `listener_pending` at 0 is retention. A rising `listener_pending` together
with a growing oldest pending age is a real backlog (a saturated handler, a pause or another unmet level requirement, or
serialize occupancy). No alert reads the per-listener gauges. The decision and its consequences:
`DEC-OBS-12` in `docs/decisions/observability.md`; a worked example is
`docs/investigations/2026-11-04-pr-changed-queue-backlog.md` at the repository root.

### Measuring the ack-after-accept rollout

Design: `docs/superpowers/specs/2026-11-11-pg-router-source-ack-after-accept-design.md` (section 10). Metric names
below are the registered names in `internal/metrics/metrics.go`. Read each query before the opt-in
(`--deferred-ack` and settle on the cursor-feed queries) is deployed and again after it.

```promql
# Baseline, and after: events that expired while a listener matched them and never accepted them, per role
sum by (role) (increase(pg_router_listener_expired_pending_total{type="pr.changed"}[7d]))

# Loss signal after the change: events abandoned by the hold limit (the only loss left)
sum by (query, type) (increase(pg_router_source_ack_abandoned_total[7d]))

# Held cursor: age of the oldest unsettled event per query and lane
max by (query, lane) (pg_router_source_frontier_age_seconds)

# Cost: failed settle reports per query
sum by (query) (increase(pg_router_source_settle_failures_total[7d]))

# A held frontier shows as a growing oldest pending age per role
max by (role) (pg_router_listener_oldest_pending_age_seconds)
```

Success criterion: `pg_router_source_ack_abandoned_total` and `pg_router_listener_expired_pending_total{type="pr.changed"}`
both stay 0 over a 7 day window that contains at least one dispatcher outage shorter than `ack_hold_limit`. A lane-held
event is never retired at its expiry (the next poll re-opens its attempt window), and `expired_pending` counts only at
retirement, which for such an event happens only through hold-limit abandonment. A non-zero `expired_pending` is
therefore NOT expected after the change; it signals a loss.

#### Recorded baseline

- Read on 2026-11-21 (about 13:50 EST) from the local Prometheus at `127.0.0.1:9090` (retention 1 week, oldest
  `pg-router` sample about 2026-11-14).
- Query: `sum by (role) (increase(pg_router_listener_expired_pending_total{type="pr.changed"}[7d]))`.
- Result: empty. `count(pg_router_listener_expired_pending_total{type="pr.changed"})` is also empty: no
  `type="pr.changed"` series exists in the store, so no `pr.changed` event expired unaccepted in the retained window.
  The only series of the counter were `role="drain-pg2"` (`type="drain.pg2"`, value 37) and `role="repo-verify"`
  (`type="repo.tip"`, value 1), neither a pull `pr.changed` source.
- Reading: the 7 day baseline per role for `pr.changed` is 0 (series absent). After the change the same flat zero
  is the success reading; re-read the baseline immediately before the opt-in lands, since the store holds at most
  one week.

### Queue log compaction

`<LogDir>/queue.jsonl` is the append-only write-ahead log behind both the event queue and the
level overrides; an eviction is itself an appended record, so without compaction it grows for ever
and every start re-reads all of it. The queue therefore compacts it down to **live state**:
the retained events (FIFO order, resolved instants, accepts), the active level-override projection, and the
set of event types ever enqueued. `Replay(compact(L))` rebuilds exactly the state `Replay(L)` does
(property-tested); only history a replay already discards is dropped, **except** a bounded,
timestamped history of departed events (below). Delivery semantics (at-least-once,
INV-EVT-2) and level-override persistence are unchanged.

- **History kept across compaction** (bead `pg2-n7da9`, `DEC-OBS-9`). Accept records carry `at` and
  `startedAt` and evict records carry `at` and a `reason`; compaction folds each evicted event into one
  `archive` record (its type, enqueue instant, every accept's role and settle/start instants, eviction
  instant and reason). The newest 2048 are kept, additionally capped to one tenth of the soft log limit
  so history is dropped before it can keep the log over its limits. A replay ignores `archive` records, so
  state is unchanged; an older binary ignores the unknown kind.

- **When.** Once at startup, before the queue replays the log or accepts an event; and at runtime,
  from the `Expire` sweep, once the file exceeds `compact_threshold_bytes`
  (`[pool].compact_threshold_bytes` / `PG_ROUTER_COMPACT_THRESHOLD_BYTES`, default 8 MiB, `0` = no runtime
  compaction). After a compaction the trigger rises to twice the compacted size when that is larger, so
  a live set bigger than the threshold cannot make the queue compact on every sweep.
- **How it coexists with appends.** The runtime compaction does not hold the queue lock. It notes the
  log length `n`, folds the first `n` bytes into a temp file (`queue.jsonl.compact.tmp`) while appends keep
  landing after `n`, then — holding only the store's own mutex, briefly — copies the bytes appended in
  the meantime onto the temp file, fsyncs it, renames it over the log and fsyncs the directory. Nothing
  appended is lost or reordered.
- **One opener at a time.** `pg-router` takes an exclusive, non-blocking `flock` on
  `<LogDir>/queue.jsonl.lock` before it touches the log, and holds it until it exits (the kernel drops it
  if the process dies, so a crash never leaves a stale lock). A second opener — a double start, a
  `run-until-idle` beside the daemon — fails fast with a message naming the lock instead of compacting and
  renaming the log under a live writer (which would leave that writer appending to the unlinked file and
  silently losing every later record). The lock is a sibling file because compaction renames a new file over
  `queue.jsonl`; the empty `queue.jsonl.lock` is left in place.
- **Crash safety.** Until the rename the log path holds the complete old log; from it on, the complete
  new one. A leftover temp file is removed on the next start. A torn trailing line is tolerated as before
  and startup compaction drops it.
- **`pg-router log compact [--dry-run] [--json]`** (bead `pg2-maxn1`) compacts the log now instead of
  waiting for the startup or threshold trigger, and `--dry-run` reports what it WOULD do.
  - _Where it runs._ With a core running (found via `--socket`/`--token`, else `PG_ROUTER_SOCKET`/
    `PG_ROUTER_TOKEN`, else discovery under the log dir) the request goes over its socket and the
    compaction runs inside the daemon, which holds the log's lock; the reply says `"via": "daemon"`. With
    none running it compacts the file itself (`"via": "offline"`), taking the lock, and is **refused with
    exit 1** if another process holds it. A core named by `--socket` never falls back to offline.
  - _`--dry-run` changes nothing_ — no rename, no temp file, no lock kept or created, no counter. It prints
    bytes and records before/after, events kept vs dropped (evicted), level overrides kept, the percent of
    `max_log_bytes` afterwards, a warning for a torn tail, and whether a real run would be refused (the
    log is locked by another process) or would do nothing.
  - _A real run on a log that already holds live state only_ rewrites nothing and says "nothing to do"
    (exit 0); it does not count as a compaction.
  - _Output and exit codes._ A human summary, or with `--json` one object (the `cli.log-compact-reply`
    schema, identical online and offline apart from `via`). Exit `0` ok (including "nothing to do"), `1`
    refusal or failure (log locked, core unreachable or refusing, compaction failed), `2` usage.
  - It reclaims **dead history only** — a queued event is never discarded.
  - _In the TUI_ `c` opens a "Compact queue log" modal and runs the dry run at once, showing before/after,
    events kept vs dropped and the last compaction; nothing has changed yet. `y` there is the
    confirmation that runs the real compaction (it does nothing before the dry run is shown, or when a
    compaction would not shrink the log); `esc` cancels. The header's `log:` summary does not carry the
    last compaction (its line is already full); the modal and `pg-router status` do.
- **Observability.** The `pg_router_queue_log_bytes` gauge, one `eventqueue: queue log compacted` log
  line per compaction (trigger, bytes and records before/after, duration), a `queue log:` line in
  `pg-router status` followed by a `last compaction:` line (`queueLog` and `queueLog.lastCompaction` in
  `--json`: `at`, `trigger` = `startup`/`threshold`/`limit`/`manual`, bytes and records before/after,
  `durationMs`) and `log: <size>` in the TUI header. The size limit built on top of it is described in
  "Queue log size limit" below.

### Queue log size limit

`queue.jsonl` is also bounded (bead `pg2-5d3ui`). Compaction keeps it to live state (a few KB on the
real workload), so the limit is a backstop — against a backlog that is genuinely large, or a disk that
cannot be written — not something a healthy daemon approaches. One user-visible knob,
`max_log_bytes` (default 64 MiB, see `PG_ROUTER_MAX_LOG_BYTES` above), and two thresholds derived from
it:

| Log size                                    | State             | What happens                                                                                                                      |
| ------------------------------------------- | ----------------- | --------------------------------------------------------------------------------------------------------------------------------- |
| up to 90% (the **soft** threshold)          | `ok`              | Nothing.                                                                                                                          |
| above 90%, still after a compaction attempt | `emitters_halted` | **Polled command-source emitters are not polled.** Everything else keeps running (below).                                         |
| at `max_log_bytes` (the **hard** limit)     | `log_full`        | The above, **and** every new event is rejected with a `log_full:` reason — timer emitters and pushed events included.             |
| the log cannot be written (disk full, I/O)  | `log_unwritable`  | The same as `log_full`, with a `log_unwritable:` reason; the daemon re-probes every tick and resumes by itself once it can write. |

- **The soft step is not a level.** It is an in-memory `emittersHalted` flag on the queue, consulted
  by the producer next to the requirement check and re-derived every tick from the log size. It sets no resource
  level, does not appear in `pg-router level list` / `pg_router_resource_level`, and is
  **not** cleared by `level clear` or `resume --all`. **It does NOT stop timer emitters or pushed
  events** — only the hard limit does. Listener dispatch and the drain (including `run-until-idle`)
  keep running while halted, so space can be reclaimed and no listener loses an event.
- **The hard limit applies to enqueue admission only.** Accept, evict and level-override records still append
  above it. A still-retained duplicate id (a re-emit) is still accepted: it writes nothing.
- **A refusal is non-fatal.** A pull or timer source whose event is refused is recorded as a source
  error with a per-source reject count and the tick carries on (it still runs the limit controller,
  `Kick`, `Expire` and publishes the tick); `run-until-idle` drains before exiting `1`. A push caller
  sees the reason in `rejected[].reason` and exit `1`; `push-inject` prints it. The fixed prefix is
  the contract: `log_full: pg-router event log is at N of M bytes; the event was NOT queued; safe to
retry later ...` and `log_unwritable: ...`. Retrying is safe because delivery is idempotent.
- **Order at startup:** compaction first, then the limits are evaluated.
- **Seeing it.** `pg-router status` prints `queue log: bytes=... limit=... used=P% state=...` and,
  when not `ok`, a notice stating what is HALTED, what STILL RUNS, why, and the remedies
  (`queueLog` in `--json`: `limitBytes`, `softBytes`, `percent`, `state`, `emittersHalted`,
  `rejected.{logFull,logUnwritable}`, `detail`). The `tui` header shows `log: 58.0 MiB / 64.0 MiB
(91%)` colored by band — plain below 70%, yellow from 70%, red at 90% or whenever the state is not
  `ok` — and, when not `ok`, a notice zone with the same wording (also in the Problems modal, `!`).
  Metrics: `pg_router_queue_log_limit_bytes`, `pg_router_queue_log_percent` (0-100),
  `pg_router_emitters_halted` (0/1), `pg_router_log_rejecting{reason}` (0/1) and the counter
  `pg_router_enqueue_rejected{type,reason}` (push and pull together; the pull side is also broken out
  per source in the produce report). The Grafana rule `pg-router-log-limit` fires after 10 minutes of
  either `emitters_halted` or a rejection.
- **Remedies** (there is no CLI to purge queued events): wait for queued events to expire (the log is
  compacted automatically); run `pg-router log compact` (or restart pg-router, which compacts at startup)
  to reclaim dead history now — `pg-router log compact --dry-run` shows what it would reclaim first, and
  it never discards a queued event, so it only helps when the log is large because of churn, not backlog;
  raise `PG_ROUTER_MAX_LOG_BYTES` (or `[pool].max_log_bytes`) and restart; or stop the daemon and move
  `queue.jsonl` aside (this LOSES the queued events). `log_unwritable`: free disk space or fix
  permissions on the log directory. `events.jsonl` and `launchd-stderr.log` in the same state
  directory are unbounded and out of scope, but share the disk and can cause `log_unwritable`.
- **Not in scope:** per-type fairness — one noisy type can fill the file for all (accepted; event TTL
  still bounds how long any event waits).

### Logs

`main()` builds the OTLP log bridge with `otellog.New` from the sibling `x` module
(`otelsetup/otellog`) unconditionally for every subcommand, reading
`OTEL_EXPORTER_OTLP_ENDPOINT` and `OTEL_SERVICE_NAME` (default `pg-router`; a
`service.name` entry in `OTEL_RESOURCE_ATTRIBUTES` is the fallback) into its explicit
`Config`. It exports over OTLP/HTTP only, installs no global `LoggerProvider`, and is a
no-op when `OTEL_EXPORTER_OTLP_ENDPOINT` is unset (the common case for a one-shot
operator invocation); `run`/`run-until-idle`'s shared `prepareRun` then fans the default
`slog` logger out to both stderr (unchanged) and the bridge's handler, so every
`WARN`/`ERROR` operational line reaches Loki as `{service_name="pg-router"}` once the
daemon's OTLP endpoint is configured.

The budget watchdog ALSO writes a structured per-run event stream as JSONL (one JSON
object per line) conforming to the phillipgreenii JSONL logging standard: every
record carries `time` (RFC3339Nano, UTC), `level` (lowercase
`debug`/`info`/`warn`/`error`), and `msg`, plus an event-type `kind` field
(`reminder` → `info`, `cancel` → `warn`, `hard_stop` → `error`). This is
pg-router's own dispatch-outcome ledger, not the session runner's own transcript, and it is a
DIFFERENT signal from the OTLP operational logs above — see the relabel note below.

The log is written to the standard path
`${XDG_STATE_HOME}/pg-router/events.jsonl` (no `/log` subdirectory), which matches
the default `logSources` glob `${env:XDG_STATE_HOME}/pg-router/*.jsonl`.

A `dispatch` row (`msg` `dispatch result`) carries `role`, `bead` and `actions`, plus, since bead
`pg2-n7da9`, the dispatch's timeline: `event_type` (the full type, `pr.changed` vs `pr.reconcile`),
`change` (the event id, `<entity id>@<seq>` for a change-driven event), `enqueued_at`, `started_at`
(RFC 3339 UTC) and `duration_ms` (whole milliseconds of handler run). Queue wait is
`started_at - enqueued_at`; the fields are additive and omitted when unknown.

#### Reading the dispatch log (`pg-router dispatches`)

`pg-router dispatches [--role <r>]... [--since <t>] [--until <t>] [--outcome ok|retried|failed] [--json]`
lists the `dispatch` rows of `events.jsonl` and every retained rotation (`events.jsonl.N`, oldest
first), found through the same log directory as `dead-letters` (`PG_ROUTER_LOG_DIR`). It only reads
files: it takes no lock, opens no socket and never starts or contacts a core, so it answers the same
with the daemon running, stopped or absent. A missing log reads as no records; malformed lines and a
torn last line are skipped.

- `--role` is repeatable. `--since` is inclusive and `--until` exclusive; each is a duration back from
  now (`2h`, `3d`) or an RFC 3339 time. They filter on the row's `time` (when the attempt ended).
- Outcome: `ok` (no error), `retried` (the attempt failed and a re-run was scheduled, `will_retry`) or
  `failed` (the attempt failed with none left).
- A failure's class is derived from the row's `error` with the router's own classifier: `killed`,
  `deadline`, `unavailable`, `not-ingested`, else `deterministic`.
- `--json` prints `{"records":[{time, role, bead, eventType, eventId, attempt, willRetry, durationMs,
outcome, error, failureClass, actions:[{verb, refs}]}]}`.
- `--summary` prints per role `{role, dispatches, errorCount, errors:{class:n}, retries,
results:{verb:n}}` (`{"roles":[...]}` with `--json`). `dispatches` counts attempts, `retries` the
  attempts handed back for a re-run, and `results` counts each result verb in the rows' `actions`.
- Exit 0 ok (also with no records), 2 usage, 3 the log cannot be read.

#### Event-log retention (`events.jsonl` rotation)

`events.jsonl` (the observability ledger above) is size-and-age bounded; before this it grew without
limit (about 85 MB in the router's state directory and 145 MB for the ccpool handler's own
`pg-router-ccpool-handler/events.jsonl`). It is NOT the replayed log: `queue.jsonl` (events and
level overrides) is untouched here and keeps its own compaction (see "Queue log compaction"). Nothing in the
daemon reads `events.jsonl` back; its only consumers are the Loki/Alloy tail and operators.

- When a write finds the file at or over the size cap, the file is rotated: `events.jsonl` becomes
  `events.jsonl.1`, the old `.1` becomes `.2`, and so on; the generation past the keep count is
  deleted. A rotated generation older than the age bound is also deleted (checked at each rotation).
- Defaults: 25 MiB cap, 3 kept generations, 14 days. Worst case on disk is about 100 MiB per file.
- Overrides (environment of the daemon or handler process): `PG_ROUTER_EVENTS_MAX_BYTES` (bytes, `0`
  disables rotation), `PG_ROUTER_EVENTS_KEEP` (generations), `PG_ROUTER_EVENTS_MAX_AGE` (Go duration,
  for example `336h`, `0` disables the age bound). Unset or unparsable values use the defaults. The
  same variables bound the ccpool handler's `events.jsonl` and `origin-events.jsonl`.
- Several processes append to one file (the handler runs one process per dispatch), so rotation takes
  a `flock` on `events.jsonl.lock` and re-checks the size under it; every writer re-opens the live
  path when it notices it was rotated, so appends never land in a rotated generation.
- Readers: the Loki source tails the exact `events.jsonl` path (Alloy follows a rename-and-recreate
  rotation), and the rotated `.N` and `.lock` files do not match the `*.jsonl` glob. The daemon never reads it back; only the read-only `pg-router dispatches` verb does (next
  section). Rotation is best effort: a failed rotation never drops an event.
- The change takes effect when the daemon (and each handler process) restarts on the new binary; a
  file already over the cap rotates on its next write.
  Collection into Loki is pull-based: the darwin module
  `darwin/modules/pg-router/default.nix` registers
  `phillipgreenii.observability.logSources.pg-router-events` (`serviceName =
"pg-router-events"`; guarded on `obs.enable`, so it is a no-op on machines without the
  observability stack) — relabeled from the plain `pg-router` name so it no longer
  collides with the OTLP log push's own `service_name="pg-router"` (above). The glob and
  `events.jsonl` file are unchanged; only the Loki label moved. That same darwin module
  also calls `obs.mkEmitterEnv { serviceName = "pg-router"; protocol = "grpc"; }`
  (mirroring `pa-monitor`'s own darwin module) and merges the result into the daemon
  LaunchAgent's `EnvironmentVariables`, wiring `OTEL_EXPORTER_OTLP_ENDPOINT`/
  `OTEL_SERVICE_NAME` for the logs half above.

## Profiling

`pg-router run` (and no other subcommand) can expose Go's runtime profiler (`net/http/pprof`) for
diagnosing CPU or memory use. It is off unless `PG_ROUTER_PPROF_ADDR` is set; with it unset the
daemon opens no listener. The darwin launchd agent sets it by default
(`phillipgreenii.programs.pg-router.daemon.pprof.enable`, default `true`) to the unix socket
`$XDG_STATE_HOME/pg-router/pprof.sock` (resolved to the absolute path by the Nix module), created
with mode `0600`. This applies to the darwin launchd agent only; the Linux systemd daemon unit is
not wired. The implementation is the shared package `github.com/phillipgreenii/x/pprofserver`.

`go tool pprof` cannot dial a unix socket, so fetch the profile with `curl`, then read the file:

```bash
SOCK="$XDG_STATE_HOME/pg-router/pprof.sock"
curl --unix-socket "$SOCK" 'http://pprof/debug/pprof/profile?seconds=30' -o cpu.pb.gz
go tool pprof -top cpu.pb.gz
```

Do not send SIGQUIT to get a goroutine dump: this daemon traps only SIGINT and SIGTERM, so on
SIGQUIT the Go runtime dumps goroutines and exits. Fetch `http://pprof/debug/pprof/goroutine?debug=2`
over the socket instead.

The runbook `docs/go-daemon-profiling-runbook.md` in `phillipg-nix-repo-base` is the authoritative
home of how to capture and read a profile. The listener accepts only an absolute socket path or a
loopback `host:port`; any other value is refused with a line on stderr and the daemon keeps running.

## Deployment (`home/programs/pg-router`, `darwin/modules/pg-router`)

`phillipgreenii.programs.pg-router` (the home-manager module) exposes two **mutually exclusive**
turnkey deployment modes on top of the `package`/`enable` options — enabling both is a module
assertion failure, since they are independent pg-router cores that would race on the same
`PG_ROUTER_LOG_DIR` (`events.jsonl`, the discovery record, the push-ingest socket):

| Submodule       | systemd unit(s)                           | Runs                                                                        | Shape                                                         |
| --------------- | ----------------------------------------- | --------------------------------------------------------------------------- | ------------------------------------------------------------- |
| `periodicDrain` | `pg-router-drain` service + timer         | `pg-router run-until-idle` on a fixed `interval` (default `5m`), then exits | `enable`, `interval`, `repoRoot`, `beadsPrefix`, `configText` |
| `daemon`        | `pg-router-daemon` service (long-running) | `pg-router run`, until SIGINT/SIGTERM                                       | `enable`, `repoRoot`, `beadsPrefix`, `configText`             |

Both submodules render `configText` into the Nix store and point `PG_ROUTER_CONFIG` at it — fully
declarative, no machine-local `.pg-router/config.toml` bootstrap step. (The `daemon.gates.*` options
that used to set the gate-file paths were removed with the file-backed gates — the gates
themselves are replaced by resource levels; see `MIGRATION.md`.)

Each role names its own adapter in the role entry (`handler`), so the units carry no handler command or
per-role file directory (`DEC-ROLE-1`).

`systemd.user.services`/`systemd.user.timers` are a **darwin no-op** (darwin has no systemd), so
`darwin/modules/pg-router/default.nix` mirrors any home-manager user's `daemon.enable` into a
LaunchAgent via `phillipgreenii.system.launchdServices.userAgents.pg-router-daemon` (the same
helper/pattern as `pa-monitor`'s daemon LaunchAgent — see `phillipgreenii-nix-personal` ADR 0049,
amended by ADR 0051). `periodicDrain` has no darwin-side LaunchAgent
equivalent today — a darwin deployment wanting the timer-driven form needs its own launchd timer
wiring, or should use `daemon` instead.
