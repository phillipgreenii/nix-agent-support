# Hermes Agent (`phillipgreenii.programs.hermes`)

The package, its managed-scope policy, the gateway agent and the optional dashboard agent. The
design lives with the deployment; this page covers what an operator of the module needs.

## Dashboard (`dashboard.*`)

`dashboard.enable` registers a second launchd agent, `com.phillipg.hermes-dashboard`, that runs
`hermes dashboard --host 127.0.0.1 --port <dashboard.port> --no-open` with the gateway agent's
environment. `dashboard.publicUrl` (required while enabled; supplied by the deployment) is rendered
as `dashboard.public_url` in the managed scope. A non-loopback public URL engages the dashboard's
login gate, and the dashboard refuses to start without a login provider, so the module configures
the bundled password login: `dashboard.basic_auth.username` comes from `dashboard.username`, and the
password hash and the session secret come from two files, never from the store or a repository.

| Option                        | Default                                     | Meaning                                          |
| ----------------------------- | ------------------------------------------- | ------------------------------------------------ |
| `dashboard.port`              | `9119`                                      | loopback port                                    |
| `dashboard.username`          | `hermes`                                    | login name                                       |
| `dashboard.passwordHashFile`  | `~/.config/hermes-dashboard/password-hash`  | scrypt hash, mode 0600, read at agent start      |
| `dashboard.sessionSecretFile` | `~/.config/hermes-dashboard/session-secret` | session signing secret, mode 0600, read at start |

### One-time setup

`hermes-dashboard-init-auth` is installed with the module. It asks for the password twice (or reads
one line from stdin with `--password-stdin`), computes the hash with the dashboard plugin's own
`hash_password`, and creates both files with mode 0600 (their directory 0700). It never overwrites:
if either file exists it stops before asking anything.

```sh
hermes-dashboard-init-auth
launchctl kickstart gui/$(id -u)/com.phillipg.hermes-dashboard
```

To rotate, remove both files yourself and run the command again.

### While the files are missing

The agent logs one line (in `~/.local/state/hermes-launchd/dashboard-stderr.log`) naming the missing
file and the create command, then exits 0. Its `KeepAlive` is `{ SuccessfulExit = false }`, so
launchd does not restart that exit: no restart loop. Start it again with the `kickstart` above after
creating the files. A real crash (non-zero exit) is restarted.

### Tabs and the Chat page

`memory-wiki` is in `plugins.enabled` (managed scope) and is listed as a dashboard tab. The Chat tab
runs the Hermes terminal UI over a PTY (`/api/pty`) attached to the dashboard's own gateway, so it
is a chat and an approval surface under the same managed policy; its approval panel offers allow
once, allow for the session, always allow, deny, and deny with instructions.

### Checks

`test-hermes-hm-launchd` (eval cases and the wrapper under `env -i` with files absent, one present
and both present), `test-hermes-dashboard-init` (the real plugin verifier accepts the password;
modes; no overwrite). Opt-in, outside `checks`: `nix build --no-link .#integration-checks.hermes-dashboard-login`
boots the real dashboard with a non-loopback public URL and the login, and
`.#integration-checks.hermes-dashboard-chat-probe` additionally drives the Chat tab against a
scripted model and prints what it saw (it never fails).

## Bundled backends, plugins and residual risks

Hermes loads its bundled plugins by default: every image_gen, video_gen, web and browser backend
and every platform registers at start, and the 39 bundled model-provider plugins register through
their own path. The toolsets (the image, video and browser toolsets are off) and the missing
credentials keep them unused, but a key typed into the dashboard Env tab would turn a provider on
with no policy objection, so the managed scope narrows the surface:

- `kanban.dispatch_in_gateway`, `kanban.notify_in_gateway` and `kanban.review_dispatch` are false
  (and both agents export `HERMES_KANBAN_DISPATCH_IN_GATEWAY=0`). The dispatcher would otherwise
  run in the gateway and spawn a worker with the terminal on the subscription whatever the
  toolsets say. `kanban.db` and its lock files that an earlier start created stay in `HERMES_HOME`;
  disabling does not remove them.
- `plugins.disabled` names the bundled `kanban` and `hermes-achievements` dashboard plugins
  (their API mounts report "explicitly disabled") and, by the loader's own keys
  (`<category>/<dir>`, e.g. `image_gen/openrouter`), every bundled browser, image_gen, video_gen and
  web backend except `web/searxng`. `dashboard.hidden_plugins` names the two dashboard tabs.
  Bare names are never used: `openrouter`, `fal`, `xai` and `deepinfra` each name an image_gen and
  a video_gen plugin.
- The module never disables `web/searxng`, `delegation/default`, any `dashboard_auth/*` (the
  dashboard refuses to start when `basic` is disabled while `dashboard.basic_auth` is set, and
  `gateway-start.sh` relies on the bundled session-token provider), `memory/*`, `cron_providers/*`,
  `config_backends/*`, `context_engine/*`, `platforms/*`, the DirectSDK provider or `memory-wiki`.
  A name must never be in both `plugins.enabled` and `plugins.disabled` (the loader logs a warning
  and the disable wins).

`test-hermes-plugins` runs the real loader against a user config that tries to undo all of it, and
compares the full set of bundled plugin directories (and the 39 model-provider directories) with
`tests/hermes/expected_plugins.json` plus the module's disabled list, so a Hermes upgrade that adds
a bundled plugin fails until its key is reviewed. `tests/hermes/dump_plugin_keys.py` prints the
loader's keys for that review; the disabled list is generated from its output, never typed.

MCP. `mcp_servers` cannot be pinned empty: the config merge recurses into mappings, so an empty
managed mapping leaves a user-scope server intact. Every `platform_toolsets.<surface>` list instead
ends in Hermes's own `no_mcp` sentinel (lists replace the user's, so it is immutable), and no MCP
server's tools reach any surface (`test-hermes-toolsets`, with a control that shows the server
would reach `cli` without the sentinel). Residual, shown by the opt-in probe
`nix build --no-link .#integration-checks.hermes-mcp-probe`: discovery ignores the sentinel, so a
user-scope server's PROCESS is still started at gateway start (`gateway.run._discover_gateway_mcp_tools`)
and at every cron tick (`cron.scheduler._init_cron_mcp_tools`), without its tools reaching the
model. A user can still add such a server through the dashboard MCP tab (`POST /api/mcp/servers`
writes the user-scope `config.yaml`; `POST /api/mcp/servers/<name>/test` starts it at once). The
managed scope does not prevent that; the login in front of the dashboard is the control.

Model providers. The managed scope pins `model.provider`, `delegation.provider` and an empty
`fallback_providers` to the DirectSDK provider. The `auxiliary.<task>.provider` keys stay at their
default `auto`, which resolves to the main provider and, with a main provider selected, refuses to
guess another logged-in provider (`_discovery_chain_allowed`, asserted in `test-hermes-managed-scope`);
they are not pinned because an explicit plugin id would take the generic registry route instead of
the main-provider route, which cannot be exercised here without the (separately installed) plugin.
Hermes has no global provider allowlist.

Residual risk, stated plainly: `plugins.disabled` does NOT reach model-provider plugins (the
providers package has no disabled handling, and `gate_manifest` returns a placeholder for them);
Hermes has no global provider allowlist (only per-plugin `allowed_providers` settings). Provider
keys can still be entered in the dashboard Env tab, and the user-scope config can select another
provider wherever the managed scope does not set the key. The credentials are the control: none exists on
this machine.

## Vendor egress: telemetry and catalogs

Operator rulings (Phillip, 2026-12-03): "hermes telemetry must not leave this box, it is acceptable
to pull information about the catalog ." and then, choosing between turning both remote catalogs
off (using the snapshots shipped in the package), pinning each catalog as its own nix source, or a
live GitHub fetch: "A", the first. So no Hermes process talks to the vendor's hosts on its own, and
`cron.checks.egress.expectedHosts` names no vendor host: the vendor's docs host shares its addresses
with its telemetry and inference hosts, so allowing it would hide those too.

Every telemetry or analytics switch in the 0.23.0 package, and how it is pinned:

| Switch                                                        | Read from                    | Upstream default            | Pinned                   |
| ------------------------------------------------------------- | ---------------------------- | --------------------------- | ------------------------ |
| `telemetry.shared_metrics.enabled` / `.send`                  | config                       | false / false               | false / false            |
| `telemetry.shared_metrics.endpoint`                           | config (never env)           | the vendor's ingest URL     | `http://127.0.0.1:9/...` |
| `computer_use.cua_telemetry` (cua-driver's PostHog telemetry) | config                       | false                       | false                    |
| `plugins.entries.<DirectSDK>.claude_code_telemetry`           | config                       | the plugin's own default    | false                    |
| `PHOTON_TELEMETRY` (Photon platform's Spectrum SDK sidecar)   | environment (managed `.env`) | off unless truthy           | `false`                  |
| `ANONYMIZED_TELEMETRY` (browser-use)                          | environment (managed `.env`) | Hermes sets `false` default | `false`                  |
| `updates.check`, `plugins.auto_update_check_hours`            | config                       | on                          | false, 0                 |

The loopback endpoint means even a flipped `enabled`/`send` pair could only post to the discard
port on this machine. Hermes accepts plain http only for a loopback host, so the value is valid. The
local OTLP export to the 127.0.0.1 collector is not telemetry leaving the machine.

The catalogs:

- Model catalog: `model_catalog.enabled = false`. The `/model` picker uses the snapshot shipped in
  the package, and the gateway's 20-minute refresh (`refresh_catalogs`, which also refreshes the
  OpenRouter list) returns at once.
- Plugin catalog: no key, variable or flag controls it; the dashboard fetches it on every plugins
  page build. `package.nix` patches `hermes_cli/plugin_catalog.py` so `fetch_live_catalog` returns
  `None` before it reads the cache or the network, and `--replace-fail` fails the build when a
  package bump changes the function. The nix package ships no `plugin-catalog/` directory, so the
  fallback catalog and removed-plugin list are empty. That was already the effective state: the
  published catalog (about 5.7 MB) exceeds the package's 2 MiB payload cap, so every live fetch was
  discarded.

Not covered, because each runs only when a person asks for it: the skills hub search
(`tools/skills_hub_search.py`, the vendor's skills index), `hermes debug share` (uploads redacted
logs to a paste service) and the Nous Portal recommendations (only for a Nous account, and none
exists here). Each would be flagged by `check-egress`.

Checks: `test-hermes-enforce-policy` (each pin above, with a negative fixture that turns it on or
deletes it), `test-hermes-managed-scope` (the real config loader and dotenv layering keep every pin
over a user config and user `.env` that turn them on), `test-hermes-no-live-catalog` (calls the built
package's catalog functions with every network path refused and asserts no attempt; the unpatched
package is the negative control and must fail) and `test-hermes-policy-eval` (`expectedHosts` is
the default pair and names no vendor or GitHub host, with a negative control on the predicate).

## Gateway cron jobs (`cron.*`)

Checks run as gateway cron jobs whose script decides whether to wake the model. A script runs
read-only commands and prints `{"wakeAgent": false}` as its last line when nothing needs attention
(`cron/scheduler_prompt.py`), so a quiet check costs no tokens. `--no-agent` is never used for a
check (such a job can never wake the model) and neither is `hermes -z`.

The prompt of every built-in job that wakes the model (the checks and the self-review) ends by
telling Hermes to RUN `hermes-decision-record` with its terminal tool, giving the four flags, the
action list from `observability.nix`, `--bead` defined as the bead that owned the finding before
acting (or `none`), and one example invocation. A prompt that only named the command got a prose
"Decision record" paragraph and no record. `test-hermes-cron-decision-record-prompts` asserts this
for each woken job and rejects the old wording.

Jobs are declared in `cron.jobs.<name>` (`schedule`, `script`, `prompt`, `enabled`, `deliver`,
`wakesPerDay`) and reconciled at activation by `cron-reconcile.sh` through the `hermes cron` CLI,
idempotently by name:

- a second activation changes nothing; a changed declaration edits that job; a dropped declaration
  removes only that job and its script copy;
- jobs Hermes creates itself (its cronjob tool) are never edited, paused or removed: only the names
  recorded in `~/.local/state/hermes/cron-managed` (the last reconcile) and the names declared now
  are touched;
- `jobs.json` is read (to find a job's id) and never written; a manual pause survives an unchanged
  declaration;
- scripts are copied, not linked, into `HERMES_HOME/scripts` (the scheduler refuses a script whose
  path resolves outside that directory, which a link into the store does).

A deployment adds its own job (a weekly note, say) in the same place:

```nix
phillipgreenii.programs.hermes.cron.jobs.weekly-note = {
  schedule = "0 18 * * 5";
  script = ./note.sh; # optional; a script that prints {"wakeAgent": false} keeps the model asleep
  prompt = "Summarize what you did this week.";
  wakesPerDay = 1;
};
```

`cron.builtin.enable` (default true) declares the built-in jobs below; set
`cron.jobs.<name>.enabled = false` to pause one, or change its `schedule` (the check intervals are
`cron.checks.intervalMinutes.<job>`).

### Built-in jobs, their cadence and token floor

A minimal agent turn cost 9,694 tokens in the spike (9,255 main plus 439 title generation). A job's
token floor is **wakes per day x 9,694**, the cost when every run wakes the model; a job that wakes
every 15 minutes is 96 x 9,694 = 930,624 tokens a day. No limit is set. In practice a check wakes
far less: findings identical to the previous wake's do not wake the model again for
`cron.checks.repeatHours` (default 4).

| Job              | Schedule         | Wakes per day (worst case) | Token floor per day  | Reads                                                                                   |
| ---------------- | ---------------- | -------------------------- | -------------------- | --------------------------------------------------------------------------------------- |
| `check-fleet`    | every 15 minutes | 96                         | 96 x 9,694 = 930,624 | pg-router, ccpool, pg-assistants, pa-monitor                                            |
| `check-operator` | every 15 minutes | 96                         | 96 x 9,694 = 930,624 | pg-desk (open, attention, focus), pg-connector (calendar, attention)                    |
| `check-system`   | every 30 minutes | 48                         | 48 x 9,694 = 465,312 | disk, pg-connector alerts, otel-stack doctor, host-activity                             |
| `check-watchers` | every 30 minutes | 48                         | 48 x 9,694 = 465,312 | launchd agents of the probe and router, oldest escalated bead, beads with a human label |
| `check-backlog`  | every 60 minutes | 24                         | 24 x 9,694 = 232,656 | escalated and human-labelled beads, repo runner, workspace                              |
| `check-egress`   | every 60 minutes | 24                         | 24 x 9,694 = 232,656 | non-loopback connections of the Hermes processes                                        |
| `daily-digest`   | 17:00 daily      | 0 (never wakes)            | 0                    | the decision records and the notification log; posts the digest itself                  |
| `self-review`    | Monday 09:00     | 1/7 = 0.143                | 1/7 x 9,694 = 1,385  | the week's terminal calls (tool-call log), `hermes insights`                            |
| `usage-export`   | every 60 minutes | 0 (never wakes)            | 0                    | appends token and cache figures to the usage log                                        |

The six checks together wake at most 96 + 96 + 48 + 48 + 24 + 24 = 336 times a day, so their floor
is 336 x 9,694 = 3,257,184 tokens a day if every run of every check woke the model.

Checks and what they read (all read-only; the commands are the design's appendix):

- `check-fleet`: `pg-router status --json`, `pg-router level list --json`, `ccpool capacity --json`,
  `ccpool list --json`, `pg-assistants status --json`, `pa-monitor status --json`.
- `check-system`: free space of `cron.checks.diskPath`, `pg-disk-reclaimer list`, `otel-stack doctor`,
  `pg-connector alert list`, and `host-activity status --json` by the absolute path in
  `cron.checks.hostActivityPath` (it is not on the user `PATH`; null skips it).
- `check-backlog`: `bd -C <cron.checks.trackerRoot> list --label <l> --json` for `escalated` and each
  of `cron.checks.humanLabels` (`human`, `attention`, `human-focus`, `human-focus-required`),
  `pg-repo-runner status --json`, and in `cron.checks.workspaceRoot` `pn workspace info --json` and
  `wtaudit scan --json`. Never the ready subcommand of `bd` (it changes state).
- `check-watchers` (watching the watchers): `launchctl list <label>` for each of
  `cron.checks.watchedAgents` (the router and probe agents), the age of the oldest `escalated` bead
  and of beads carrying any human label against `cron.checks.staleHours`. Escalated beads parked
  behind an open blocker (`bd -C <cron.checks.trackerRoot> blocked --label escalated --json`) are
  not counted, because the triager never receives them; a failed `bd blocked` call is itself a finding.
- `check-operator`: `pg-desk open --json`, `pg-desk attention list --json`,
  `pg-desk focus show --no-store --json` (`pg-desk` without `--json` opens a browser),
  `pg-connector calendar list`, `pg-connector attention list`.
- `check-egress`: `ps` and `lsof` through `cron/egress_classify.py`, which flags a non-loopback
  connection of a `hermes gateway`/`hermes dashboard` process or one of its descendants (the `claude`
  children) whose address is not one of `cron.checks.egress.expectedHosts` (default
  `api.anthropic.com`, `models.dev`), by forward resolution of the expected names or by the address's
  reverse name. No vendor host belongs in that list (see "Vendor egress: telemetry and catalogs").
- `self-review`: reviews the terminal calls of the last week and `hermes insights --days 7` and
  writes or patches skills only under `HERMES_HOME/skills`.
- `usage-export`: `hermes-usage-export`, which appends the day's token and cache figures.

A command that fails to run is itself a finding (the thing watched cannot be read). Scripts take
every baked option from the environment too (`HERMES_CHECK_<NAME>`), which the checks use to point
them at fixtures.

### Checks

`test-hermes-cron-eval` (options, assertions, activation wiring, this page's cadence record),
`test-hermes-cron-scripts` (static rules over the built scripts, each with a negative fixture; the
wake-gate scripts against fixture command outputs, quiet and needs-attention; the egress
classifier), `test-hermes-cron-reconcile` (the real `hermes cron` CLI against a throwaway
`HERMES_HOME`: create, idempotence, edit, removal, jobs Hermes created itself, and the scheduler's
own script containment check on the copied scripts).

## Notifications (`notify.*`)

The agent reaches the operator through `hermes-notify` (design 7.7), which posts with
`pg-osx-notify post --source hermes --group hermes --id <finding key>`.

```text
hermes-notify post --key KEY --title TITLE [--subtitle S] [--body B] [--bead ID] [--person-blocker] [--time-sensitive]
hermes-notify digest [--window-seconds N]
```

- The finding key is required; a call without one is refused (exit 2). A persisting condition keeps
  its key, so a changed finding replaces its banner (same `--id`) instead of stacking.
- `--level active` only with `--person-blocker` or `--time-sensitive`; everything else is `passive`.
- `--url` is the bead's link (`notify.beadUrlTemplate`, `{id}` replaced) when `--bead` is given and
  the template is set, otherwise `notify.dashboardUrl` (null links nothing).
- Owner skip: a key matching a glob in `notify.owners` (a tool that already notifies for it) is never
  posted.
- Dedupe: the same key with unchanged content posts nothing inside `notify.dedupeSeconds` (default
  21600, six hours).
- Rate cap: `notify.rateCap.max` posts per `notify.rateCap.windowSeconds`. The default is 6 notifications per 3600 seconds.
  Active notifications are exempt (`notify.rateCap.exemptActive`, default true): neither capped nor counted.
  A suppressed post is recorded, not queued.
- Every post, suppression (`duplicate`, `owner`, `rate_cap`) and failure is one JSONL record in
  `observability.logDir`/`hermes-notifications/notifications.jsonl`, a registered log source.
- `daily-digest` (`notify.digest.*`, declared through `cron.jobs`; follows `cron.builtin.enable`) runs
  `hermes-notify digest` at 17:00: ONE passive notification linking the dashboard with the day's
  counts, beads filed (decision action `filed`), beads updated (`comment`), items moved forward
  (`handed_off`) and notifications sent (posted records, with the number suppressed), read from the
  decision records and the notification log. The script never wakes the model, so it costs no tokens;
  the digest itself is neither counted as a notification sent nor rate capped.

Checks: `test-hermes-notify-eval` (options, the digest job, the log source, the README's rate-cap
statement) and `test-hermes-notify` (the installed command against a `pg-osx-notify` stub that records
its argv: flags, refusal without a key, dedupe, owner skip, rate cap, records, digest counts from
fixture records).

## Grafana dashboard (observability)

`darwin/modules/hermes` registers `grafana/hermes.json` (uid `hermes`, title `Hermes`) as the
dashboard provider `hermes` in the folder "Claude Agents", under the same gate as the log sources
and the alert rules: the observability stack is on and exactly one `home-manager.users.<u>` enables
Hermes. Grafana shows it only while the observability UI is on. There are no template variables
(one Hermes per machine), the default range is the last 7 days, and a link opens the alert rules
filtered by `hermes`.

| Row                         | Reads                                                | Shows                                                                                         |
| --------------------------- | ---------------------------------------------------- | --------------------------------------------------------------------------------------------- |
| Status and alerts           | the alert rules, `hermes_gateway_*`, `hermes_cron_*` | the rules whose title contains `hermes`, gateway up and state, overdue jobs, heartbeat, store |
| Gateway (Prometheus)        | `hermes_gateway_*`                                   | agents and background work, restart requested, status and load over time                      |
| Cron scheduler (Prometheus) | `hermes_cron_*`                                      | jobs enabled and running, catch-ups, store-skipped runs, heartbeat and job counts over time   |
| Cron runs (Loki)            | `hermes-agent` (agent.log)                           | woken and quiet runs, the wake rate of the checks, runs per day by job, the recent run lines  |
| Tokens and cache (Loki)     | `hermes-usage`                                       | the newest rolling 24 h window's tokens, cache hit rate, sessions and API calls               |
| Tool calls (Loki)           | `hermes-tool-calls`                                  | calls by tool, per day, p95 duration of the tool itself, recent terminal commands             |
| Decisions and notifications | `hermes-decisions`, `hermes-notifications`           | decision records by action, duplicates avoided, notifications sent and suppressed             |
| Errors and approvals (Loki) | `hermes-errors` (errors.log)                         | warnings and errors per hour and by logger, approval blocks and their lines                   |

- A woken run is the scheduler's `Running job '<name>'` line and a quiet one is its
  `wakeAgent=false, skipping agent run` line. Loki can count them only from agent.log (they are
  also in the `cron/output` files and the Tempo `hermes.cron_execution` spans, which the dashboard
  does not read). The `hermes_cron_store_skipped_runs` gauge counts runs skipped while the cron
  store was unwritable, which is NOT the quiet count. The wake rate leaves out `usage-export` and
  `daily-digest`, which never wake the agent.
- The usage lines are hourly, each a rolling 24 h window, so the token panels read the newest line
  (`last_over_time ... by (service_name)`) and never sum lines. They are lower bounds.
- "Duplicates avoided" counts decision records whose `--bead` is not `none` and whose action is not
  `filed`. `--bead` is the owning bead found BEFORE acting (the decision-record writer's own
  definition), so such a record is a finding that already had an owner.
- The decision panels stay empty until Hermes records its decisions with `hermes-decision-record`
  (empty means no records, not no wakes: the cron runs row counts wakes). Approval prompts answered
  in the UI are not logged, so the approval panels show only deny-rule, hardline, sudo-guard and
  fail-closed blocks.

agent.log is the raw source `hermes-agent`, registered at the exact `HERMES_HOME/logs/agent.log`
with the generic error-rate alert off. A raw source starts at the end of the file, so the cron-run
counts start when the source is registered. Hermes rotates agent.log at 5 MB into `agent.log.1..3`;
a glob would ingest each rotated file again, so the exact path is registered, and the lines written
between the collector's last read and the rename can be lost (about twice a day). WARNING and ERROR
lines appear in both raw streams (`hermes-errors` and `hermes-agent`). Because both logs leave the
Hermes process, the managed scope pins secret redaction on twice: `security.redact_secrets = true`
in the managed config and `HERMES_REDACT_SECRETS=true` in the managed `.env`, which loads last with
override and so beats a user `HERMES_HOME/.env` (Hermes copies the config key into the variable
only while the variable is unset).

Checks: `test-hermes-grafana-dashboard` (structure; the Loki streams read are exactly the registered
ones; every `hermes_*` series is a gauge Hermes exports and every gauge but the per-platform two is
read; every field a JSONL panel filters, groups, unwraps or prints is one its writer emits; every
query parses under promtool and logcli; the raw-log pipelines against the fixture lines in
`tests/hermes/grafana-fixtures/`; the alert list's filter is in every rule title),
`test-grafana-dashboards-lint`, `test-hermes-darwin-module` (the provider and the `hermes-agent`
source under the gate, and neither outside it) and `test-hermes-managed-scope` (the redaction pin
beats a user `config.yaml` and a user `.env`).

## Skills (`externalSkillDirs`)

`externalSkillDirs` lists directories of external skills (each `<name>/SKILL.md`, the same format
Claude uses) Hermes loads beside its own. It is empty by default; the deployment supplies the
curated set (for example the workspace's beads lifecycle, beads and bead-grooming skills).

- Every entry MUST be a nix store path (an assertion fails evaluation otherwise), so the skills
  are read-only to Hermes: it refuses to edit, delete or curate a skill that lives in an external
  directory.
- The list is rendered into the managed scope as `skills.external_dirs`. Hermes's skill search
  (`agent.skill_utils.get_external_skills_dirs`) reads the USER `config.yaml` only and never the
  managed overlay, so the same list is also written into the seeded user config
  (`seedConfig`). The seed is written once, when the user config is missing: an existing
  `HERMES_HOME/config.yaml` MUST carry `skills.external_dirs` itself (the deployment's
  hermes-home repository owns that file). `test-hermes-skills-path` pins this behavior and
  fails when a Hermes upgrade starts honoring the managed key, at which point the seed can go.
- The resolved search path is `HERMES_HOME/skills` first, then each external directory. Hermes's own
  skills (the agent's `skill_manage`, the weekly `self-review` job) are written under
  `HERMES_HOME/skills`, never into an external directory.

Checks: `test-hermes-skills-eval` (option, assertion, rendering) and `test-hermes-skills-path` (the
real package's resolved search path and write target). Opt-in, outside `checks`:
`nix build --no-link .#integration-checks.hermes-skills-external` starts the real gateway with a
fixture skill in an external directory and a scripted local OpenAI-compatible model; the gateway
lists the skill and the scripted model follows it end to end (reads it with `skill_view` and runs
the command it prescribes, shown by a marker file). The real-model run belongs to the deployment's
own verification.

## The `SOUL.md` contract

`SOUL.md` lives in the deployment's hermes-home repository, which this module never creates or
overwrites. The hermes-home's `SOUL.md` MUST state each of the following (the wording is the
deployment's):

1. **Front-desk role.** Hermes is the operator's front desk: it watches, triages and routes.
2. **Nudge, do not fix.** It acts only through beads and the tools' own workflows, and MUST NOT fix
   a problem directly.
3. **Involve the operator only when necessary.** Only a genuine person-blocker reaches the operator,
   through the beads lifecycle's hand-off path plus a notification.
4. **Use the terminal only when necessary, and prefer a skill.** A skill that prescribes the command
   comes before an improvised one.
5. **Never `hermes -z`.** A one-shot prompt is not how the agent runs itself.
6. **Actor ids.** Every bead claim and write passes `--actor hermes-<session id>[-<role>]`: never the
   operator's name, never a bare constant, so liveness checks and dead-claim sweeps can attribute it.
7. **Search before filing.** Before filing a bead it searches for an existing bead on the same
   finding, whoever filed it, and updates that one instead.
8. **Groomed beads for agent work.** Work an agent can do is filed with acceptance criteria and the
   `has-acceptance-criteria` label, so the drains pick it up without the operator.
9. **Escalate undefined problems.** A problem an agent cannot yet define is filed `escalated` for the
   triager, not `human`.
10. **Review human-labelled beads first.** Before notifying, it reviews beads carrying any human
    label (`human`, `attention`, `human-focus`, `human-focus-required`) and moves forward what the
    lifecycle allows (convert a `human` bead whose blockers are other beads into dependencies, add
    missing context, file the agent work it needs).
11. **Keep output short.**
12. **The known traps**, recorded where it reads them:
    - `bd ready` changes state (it un-defers beads), so it is not a read-only listing.
    - `pg-desk` without `--json` opens a browser.
    - `pg-desk`'s `safe-verbs.txt` is not a read-only list.
13. **It writes `bd -C <tracker-root>`** as the lifecycle requires (the managed deny list's two-form
    globs cover that form).

The beads knowledge itself (lifecycle, grooming, the per-repo label table) reaches Hermes as the
external skills above, not as text in `SOUL.md`.
