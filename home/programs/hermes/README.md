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

Unattended and rotation modes (no prompt, the password is never printed):

- `hermes-dashboard-init-auth --check` reports which credential file is missing and exits 0 (both
  present) or 3; it changes nothing.
- `hermes-dashboard-init-auth --unattended` generates a random password, writes the hash, the
  session secret and the plaintext password to `dashboard-password` (mode 0600, next to the hash
  file), and prints only that file's path. It never overwrites: both files present is a no-op;
  partial state is refused.
- `hermes-dashboard-init-auth --rotate` replaces the password and the hash (atomically, 0600) and
  prints only the password file's path; restart the dashboard afterwards with the `kickstart` above.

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
modes; no overwrite; `--check`, `--unattended` and `--rotate`, including that no password reaches stdout or stderr). Opt-in, outside `checks`: `nix build --no-link .#integration-checks.hermes-dashboard-login`
boots the real dashboard with a non-loopback public URL and the login, and
`.#integration-checks.hermes-dashboard-chat-probe` additionally drives the Chat tab against a
scripted model and prints what it saw (it never fails).

## Matrix channel (`matrix.*`)

`matrix.enable` lets the operator and Hermes talk in one room on the local Matrix homeserver
(`phillipgreenii.programs.matrix-conduit`). The options `homeserverUrl`, `serverName`, `botUser`,
`operatorUser`, `thirdMember`, `hermesPasswordFile`, `noonePasswordFile` and `initCommand` default
from the matrix-conduit module when it is declared and enabled (the first account is the operator and
server admin, the second the bot, the third the silent member); otherwise they have no default and an
assertion fails evaluation while `matrix.enable` is set without them. The user options are BARE account
names (localparts); every rendered id is the full `@<name>:<serverName>`. `accessTokenFile`,
`deviceIdFile` and `homeRoomFile` are the three derived files `hermes-matrix-init` writes.

| Where                           | What                                                                                                                                                                                                                                    |
| ------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| managed `.env`                  | `MATRIX_HOMESERVER` (the loopback URL), `MATRIX_USER_ID` (the bot's full id), `MATRIX_ALLOWED_USERS` (the operator's full id), `MATRIX_E2EE_MODE=off`, `MATRIX_REQUIRE_MENTION=false`, `MATRIX_THREAD_REQUIRE_MENTION=false`; no secret |
| `gateway-start.sh` (from files) | `MATRIX_ACCESS_TOKEN`, `MATRIX_DEVICE_ID`, and the room id as `MATRIX_HOME_ROOM`, `MATRIX_ALLOWED_ROOMS` and `MATRIX_FREE_RESPONSE_ROOMS`                                                                                               |
| managed `config.yaml`           | `gateway.trust_env = false` (always), so the bot's bearer token never goes through a system or environment proxy                                                                                                                        |
| deny list                       | `matrix-conduit-init` and `hermes-matrix-init` as whole commands, so Hermes cannot run a reset to obtain the operator's password                                                                                                        |

The gateway runs through `gateway-start.sh` while `dashboard.enable` or `matrix.enable` is set (the
dashboard half is conditional inside it). If any of the three files is missing or empty the wrapper
logs one line and starts the gateway without Matrix. No secret is in the nix store, a launchd plist, a
repository, the managed `.env` or `HERMES_HOME/.env`: the plist carries paths only.

- **Do not configure Matrix from the dashboard.** `HERMES_HOME/.env` loads before the managed `.env`,
  which wins, and the dashboard and the adapter's own setup write `MATRIX_*` into `HERMES_HOME/.env`; a
  value set there is overridden (or, for the secret values, never read from there). All Matrix settings
  are managed by this module.
- **Messages sent while the gateway is down are never answered.** The adapter does not replay the
  backlog; this is accepted.
- The adapter's Python dependencies (`mautrix`, `asyncpg`, `aiosqlite`, `markdown`, `aiohttp-socks`;
  plain `mautrix`, no libolm, because encryption is off) are in `package.nix`, because runtime pip
  installs are off.

Checks: `test-hermes-matrix` (managed `.env` over a conflicting user `.env`, the proxy pin, and
`matrix_deps_present()` with the package's Python), `test-hermes-matrix-deny` (the real deny matcher),
and the Matrix cases of `test-hermes-hm-launchd`, `test-hermes-activation`, `test-hermes-policy-eval`
and `test-hermes-enforce-policy`.

### The apply-triggered init (`matrix.autoInit.enable`)

With `matrix.enable` the init runs by itself after `pn workspace apply`, only when something changed;
nothing runs on a timer. `matrix.autoInit.enable` (default: on with `matrix.enable`) gates it; off
renders neither piece below.

1. Home-manager activation renders `hermes-matrix-init-inputs.json` (homeserver URL, server name, user
   names, room alias, label prefix, `dashboard.enable` and the store paths of the init scripts; no
   secret) and hashes it. When the hash equals the one stored by the last successful run, and that run
   was OK, it does nothing. Otherwise it kicks the one-shot launchd agent `hermes-matrix-init-apply`
   with `launchctl kickstart` and returns. Every error in this step is ignored: the apply never waits
   for the init and never fails because of it.
2. The agent runs `hermes-matrix-apply-init` once (at login it exits silently when nothing changed).
   It waits up to 120 seconds for Conduit, runs `hermes-matrix-init --check`, and on an incomplete
   result repairs with `hermes-matrix-init --unattended` (and, for a non-admin account whose password
   file is missing, `matrix-conduit-init --reset <name>`). With `dashboard.enable` it also runs
   `hermes-dashboard-init-auth --check` and, when a credential file is missing, `--unattended`.
3. It records the outcome in `~/.local/state/hermes-matrix-init/state.json` (0600; no secret: `status`,
   `reasons`, the hash of the last successful run, `operator_login_pending`, the dashboard password
   file's path) and logs one line to `~/.local/state/hermes-launchd/matrix-init-apply.log`:
   `hermes-matrix-apply-init: RESULT incomplete=<0|1> reasons=... inputs_hash=... at=...`. A failed
   run does not advance the stored hash, so the next apply retries it.
4. It posts a macOS notification (fixed text, no secret, replaced by key) when the run is incomplete,
   when it registered the admin (the operator login is pending) or when it generated the dashboard
   password. The Grafana alert `hermes-matrix-init-incomplete` fires while the most recent RESULT line
   says `incomplete=1`, however old, and clears when a later run logs `incomplete=0`.

The unattended run registers the admin with a password it discards: nobody knows it until you run
`matrix-conduit-init --reset <operator>` (below). The dashboard password is the opposite: a random
password is written in plaintext to `dashboard-password` (mode 0600) next to the hash file, by default
`~/.config/hermes-dashboard/dashboard-password`, and only that path is ever printed or logged. Any
process of the same user, Hermes included, can read it; that is the accepted exposure. Hermes cannot
run the init commands (deny list).

### When Matrix or Hermes breaks

Nothing re-checks on a timer, so recovery from drift that no apply caused (a wiped Conduit database
without a config change, a revoked token) is these commands, in this order, prompted by the
`hermes-matrix-init-incomplete`, `hermes-matrix-sync-stopped` and `hermes-matrix-platform-down` alerts:

1. `hermes-matrix-init --check`: read-only; shows why the init is incomplete (one `reason=` line per
   cause). Exit 0 healthy, 3 incomplete, 4 the homeserver is not answering.
2. `hermes-matrix-init`: repairs. Registers missing accounts, mints the bot token, creates the room
   and restarts the gateway. It prints the admin password once if it had to register the admin.
3. `matrix-conduit-init --reset <admin>`: gets or resets the operator's login password (printed once;
   run it once after the first deploy, when everything works). It needs a terminal, or
   `--allow-non-tty`.
4. Delete the access-token file (`accessTokenFile`), then run `hermes-matrix-init`: rotates the bot
   token.
5. `hermes-dashboard-init-auth --rotate`: resets the dashboard password (a new random password in
   `dashboard-password`; the path is printed). It does not restart anything: run
   `launchctl kickstart -k gui/$(id -u)/com.phillipg.hermes-dashboard` afterwards.

Once the cause is fixed, run `pn workspace apply` so a later run logs `incomplete=0` and the alert
clears.

### Bootstrap, token rotation and the operator's Element steps

`hermes-matrix-init` runs `matrix-conduit-init` first (accounts) and continues only when that succeeds.
Both are safe to re-run. `pn workspace apply` runs the init for you (next section); run it by hand
only to repair (see "When Matrix or Hermes breaks"). It uses only the bot's credentials (and the
silent member's, once, to join): it keeps the access-token and device-id files while `whoami` accepts
the token and reports the same device; otherwise it logs in as the bot, rewrites both files, then
deletes the bot's other devices. It resolves `#hermes:<server name>`, creates the room when the alias is
missing (named Hermes, `m.federate` false, not direct, unencrypted, the operator at power level 100),
invites the operator and the silent member when either is neither joined nor invited, lets the silent
member join (login, join, logout of that one session), and rewrites the home-room file when it differs.
The gateway is restarted only when a derived file changed. At start it deletes any registration-token or
emergency-password file a killed run left behind (and restarts Conduit so registration is really closed).
The restart commands are options (`--conduit-restart-command`, `--gateway-restart-command`), defaulting to
`launchctl kickstart -k` of the Conduit and gateway agents; no secret goes in argv and logout is only
of the script's own session.

`hermes-matrix-init --status` is read-only and prints no values: the two password files and the three
derived files (present or missing), whether the alias resolves and who is joined or invited, any
leftover registration-token or emergency-password file, and the names of any `MATRIX_*` keys in
`HERMES_HOME/.env`.

**Rotating the bot's token:** delete the access-token file (`accessTokenFile`) and run
`hermes-matrix-init` again: it logs in, writes a new token, deletes the old device and restarts the
gateway.

**Operator steps in Element** (first setup, any new client, and after a database rebuild):

1. Log in as the operator account with the password `matrix-conduit-init` printed on first setup, or
   with one from `matrix-conduit-init --reset <operator>`; do not store it anywhere.
2. Accept the room invite if one is pending.
3. In Settings, Notifications: turn off "Messages containing my display name" and "Messages containing
   my username" (the username appears in routine text such as workspace paths), set the Hermes room to
   "Mentions and keywords", and enable desktop notifications for this session (`config.json` cannot set
   that). A real mention must use the full id; the settings live on the server, so they survive a
   client switch. Confirm the settings' current names in the installed Element version.
4. Allow Element in macOS Notifications and turn on "Start automatically after system login".

**New machine, fresh deploy or rebuilt database:** `pn workspace apply` runs the init (the inputs
changed, or the last run did not succeed); then run `matrix-conduit-init --reset <operator>` once for
the operator's login password and do the Element steps. History is not kept (no backup yet).

The opt-in `integration-checks.matrix-conduit-bootstrap` runs the real script against a throwaway
Conduit (two runs create one room, the invites and the join land, only the bot's device remains and the
second run restarts nothing; a wiped database re-registers and rewrites the derived files; a deleted
access-token gives a new login; `--status` writes nothing); `test-hermes-matrix-init-argv` checks that no
secret reaches argv.

## Bundled backends, plugins and residual risks

Hermes loads its bundled plugins by default: every image_gen, video_gen, web and browser backend
and every platform registers at start, and the 37 bundled model-provider plugins register through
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
live GitHub fetch: "A", the first. So no Hermes process talks to the vendor's hosts on its own.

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
exists here). No-egress is held by configuration (the pins above) and checked by hand; the egress
check that once watched connections was removed (operator ruling, Phillip, 2026-12-04: "drop it, if
we can't control it directly, the egress checker is hnot a good way to handle the problem.").

Checks: `test-hermes-enforce-policy` (each pin above, with a negative fixture that turns it on or
deletes it), `test-hermes-managed-scope` (the real config loader and dotenv layering keep every pin
over a user config and user `.env` that turn them on), `test-hermes-no-live-catalog` (calls the built
package's catalog functions with every network path refused and asserts no attempt; the unpatched
package is the negative control and must fail), `test-hermes-left-core-migration` (since 1.0.3 the
left-core migrator installs plugins that left core from the plugin catalog at agent and gateway
start and on `hermes send`; every one of those paths checks `security.allow_lazy_installs`, which
the managed scope pins off, before it installs or touches the network, and the check asserts that
with the value off and fails the same script with it on) and `test-hermes-policy-eval` (the policy
eval cases). The one migrator path that does not check it, `migrate_all_homes`, runs only from
`hermes update` of a source checkout, which a store package never does.

## Gateway cron jobs (`cron.*`)

A job's script may decide whether to wake the model: it prints `{"wakeAgent": false}` as its last
line when nothing needs attention (`cron/scheduler_prompt.py`), so a quiet run costs no tokens.
`--no-agent` is never used for a job that may wake the model (such a job can never wake it) and
neither is `hermes -z`.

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
`cron.jobs.<name>.enabled = false` to pause one, or change its `schedule`.

### Built-in jobs, their cadence and token floor

The old monitoring loop (six wake-gated checks, the weekly self-review and the 17:00 daily digest)
was retired: it duplicated pg-router and was costly and noisy. The built-in list is the token export,
the watch job and the home-commit job.

A minimal agent turn cost 9,694 tokens in the spike (9,255 main plus 439 title generation). A job's
token floor is **wakes per day x 9,694**, the cost when every run wakes the model; a job that wakes
every 15 minutes is 96 x 9,694 = 930,624 tokens a day. No limit is set.

| Job            | Schedule         | Wakes per day (worst case) | Token floor per day | Reads                                            |
| -------------- | ---------------- | -------------------------- | ------------------- | ------------------------------------------------ |
| `usage-export` | every 60 minutes | 0 (never wakes)            | 0                   | appends token and cache figures to the usage log |
| `watch`        | every 15 minutes | 96                         | 930,624             | pg-desk focus and attention, the calendar        |
| `home-commit`  | every 60 minutes | 0 (never wakes)            | 0                   | the git repository at `hermesHome`               |

- `usage-export`: `hermes-usage-export`, which appends the day's token and cache figures.
- `home-commit`: `cron/home-commit.sh` commits the changes under the tracked paths of the git
  repository at `hermesHome` (`cron.homeCommit.paths`, default `skills`, `SOUL.md` and `memories`;
  `cron.homeCommit.schedule`, default every 60 minutes) with a message that lists the changed
  files, so the repository's git history is the review trail for Hermes's own skill and `SOUL.md`
  edits. It never wakes the model, delivers `local`, and Hermes gets no git allowance: the operator
  reviews or reverts with ordinary git. Paths the repository's `.gitignore` excludes are never
  added, and nothing changed means no commit. The script is generic (it commits the directory it is
  given).
- `watch`: `cron/watch.sh` reads `pg-desk focus show --no-store --json`, `pg-desk attention list
--json` and `pg-connector calendar list` (all read-only), diffs them against a snapshot of
  stable keys in `HERMES_HOME/cron-state/watch`, and prints one line per change. It holds no
  judgment: when nothing changed it ends with `{"wakeAgent": false}`; otherwise it prints every
  line and wakes the model once, with a fixed one-sentence prompt that names the `keep-on-task`
  skill, which holds all the judgment. It delivers to the Matrix home room (`deliver = "matrix"`),
  each wake in its own thread (Hermes's default cron surface for Matrix, `cron_continuable_surface`,
  which this module leaves unset; `in_channel` would be the other value). The line kinds:

  | Line                                                  | Printed when                                                                                        |
  | ----------------------------------------------------- | --------------------------------------------------------------------------------------------------- |
  | `focus: plan locked (<n> items)`                      | `stored` became true; `<n>` is the number of plan rows                                              |
  | `focus: plan cleared`                                 | a stored plan went away                                                                             |
  | `focus: <key> <old state> -> <new state>`             | a plan row's state changed (`added (<state>)` and `removed` for a row that appeared or disappeared) |
  | `attention: new <type> <id> (<rule>)` / `cleared ...` | an attention item appeared or went away                                                             |
  | `meeting: <id> starts at <HH:MM> (<title>)`           | once per event, on the first run where it has not started and starts within `meetingLeadMinutes`    |
  | `mark: <name> plan=none\|locked\|unknown`             | the first run at or after the mark's time on a weekday, once that day (a missed day is not made up) |
  | `source: <name> unavailable`                          | a read failed (`focus`, `attention` or `calendar`); once, until it recovers                         |

  Lines carry only stable values (ids, states, names, the meeting's start time), so an unchanged
  world prints nothing. The first run with no snapshot of a source records it and prints no focus
  or attention line. Declined events (`self_status`) and events already started when first seen are
  never announced. Options: `cron.watch.intervalMinutes` (default 15; `wakesPerDay` is 1440 divided
  by it), `cron.watch.meetingLeadMinutes` (default 30, the edge inclusive) and `cron.watch.marks`
  (a list of `{ name, time }`, local `HH:MM`, weekdays only; default empty, a deployment sets them).
  "Today" and the weekday are the process's local time zone.

A command that fails to run is itself a finding (the thing watched cannot be read). Scripts take
every baked option from the environment too (`HERMES_CHECK_<NAME>`), which the checks use to point
them at fixtures.

### Checks

`test-hermes-cron-eval` (options, assertions, activation wiring, this page's cadence record),
`test-hermes-cron-scripts` (static rules over the built scripts, each with a negative fixture; the
token export against a fake command; the watch script's bats suite against stub `pg-desk` and
`pg-connector`; the home-commit bats suite against a throwaway git repository), `test-hermes-cron-reconcile` (the real `hermes cron` CLI
against a throwaway `HERMES_HOME`: create, idempotence, edit, removal, jobs Hermes created itself,
and the scheduler's own script containment check on the copied scripts).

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
- `hermes-notify digest` posts ONE passive notification linking the dashboard with the window's
  counts, beads filed (decision action `filed`), beads updated (`comment`), items moved forward
  (`handed_off`) and notifications sent (posted records, with the number suppressed), read from the
  decision records and the notification log; it is neither counted as a notification sent nor rate
  capped. No job runs it: the daily digest job (17:00) was removed and the end-of-day mark of the
  watch job replaces it.

Checks: `test-hermes-notify-eval` (options, no digest job, the log source, the README's rate-cap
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
  `daily-digest` (retired, but its run lines remain in older logs), which never wake the agent.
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
  skills (the agent's `skill_manage`, a job the deployment declares) are written under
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
