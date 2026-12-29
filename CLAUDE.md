# phillipgreenii-nix-agent-support Repository Rules

## Repository Overview

Agent and AI tooling for macOS and Linux (nix-darwin + NixOS).

This is a self-contained, composable Nix configuration providing agent and AI tooling. It provides
modules designed to be imported by organization or machine-specific flakes.

## Key Architecture

- **Standalone**: Works completely independently without external dependencies
- **Composable**: Designed to be imported by other flakes (like your-private-flake)
- **Modular**: One program per module with options colocated with functionality
- **Declarative**: Programs declare their own dock presence and dependencies

## Public Repository — No Employer Disclosure

This repo (including its Go modules) is a standalone PUBLIC nix flake. NEVER hardcode or
disclose employer-specific details — repo names, project/service identifiers, CI workflow
names, tracker base URL/project keys, chat workspace/channel IDs, incident semantics, bot
identities — in code, tests, or docs. All employer-specific configuration lives in the private
work-deployment repo and is supplied at runtime via config; keep the tools here
generic and config-driven. (User constraint, 2026-06-24.)

Sharpened by operator ruling (Phillip, 2026-11-17): only the private work-deployment repo may
refer to employer-specific things, so an employer-specific role or definition found outside it
MUST be moved into it. Only the work-deployment repo MAY refer to employer-specific things (role
names, prefixes, hosts). Generic mechanisms MUST stay in this repo and MUST take employer values
as configuration.

Widened by operator ruling (Phillip, 2026-08-24): public repos MUST carry no
user identifier of any kind — real name, login, or handle — other than the operator's own
(`phillipgreenii`). No denylist of forbidden tokens (plaintext or
hashed) may be committed to this or any repo to enforce it; a short-lived denylist MAY live only
in this workspace's local, uncommitted `CLAUDE.md` (see its "Workspace Policies").

**Public-repo denylist check**: `scripts/check-public-repo-denylist.sh` reads a machine-local denylist
file (never committed) and reports each tracked file and line holding a listed token. It has two modes:
`--enforce` (the default, exit 1 on a hit) and `--warn` (also `PG_PUBLIC_REPO_MODE=warn`; prints the hits plus
a `warning: N hit(s)` line and exits 0). The `public-repo-denylist` hook runs it in enforce mode under
`pg-hooks run pre-land` only, so a hit blocks a land; where the denylist
file is absent it prints `skipped` (never `passed`). An rg failure during the scan exits 3, never a pass or a hit.
Regression guard: `tests/check-gate-names-gone.bats`.

**Mechanical guard**: ONE pre-commit hook, `identifier-allowlist` (`scripts/check-identifier-allowlist.sh`,
regression guard `tests/identifier-allowlist.bats`), runs at commit and under `pg-hooks run pre-land`; it replaced
six per-module Go copies of the guard. It inverts the check into a small, committable ALLOWLIST of known-safe
identifiers (the operator's own identity, named public bot/product accounts such as `policy-bot` and
`dependabot`, and each module's generic test placeholders) and flags any other username/login/handle-shaped
token found in a structured identity field (a JSON `login`/`author`/`reviewer`/`user` key, a
`name.name.TICKET-NNN`-shaped branch-name component, or a git `Author:`/`Committer:` trailer). Matching is
case-insensitive and ignores surrounding whitespace.

Per-module config lives in two places. The `MODULES` table in the script holds each module's root, scope
(`testdata`: every tracked file under a `testdata/` directory; `wide`: every `.go` file plus `testdata/` and
`docs/` files, which only `work-report` uses) and its liveness canaries (required files, a minimum file count,
per-subtree minimums such as `pg-desk`'s `internal/focus/testdata/`), so an empty or mis-scoped scan fails
loudly. Each module's allowlist is `scripts/identifier-allowlists/<module>.txt`, one identifier per line with a
`#` comment saying why it is safe. **To allow a new known-safe identifier, add one line to that module's file
only** (never a forbidden name, never a real third-party name); to guard a new Go module, add a `MODULES`
row and an allowlist file. The hook is handed the changed paths and scans only the modules they touch (all of
them when the script or an allowlist changes). Guarded scope is a RATCHET per module, widening as other
directories are scrubbed (`pg2-dssp6`, `pg2-n3gez`, `pg2-k23s6`). It does NOT catch a real name embedded in
free-text prose with no structural marker; that stays a manual-review responsibility. The hook only runs once
the hook bundle has been rebuilt (`nix run .#install-pre-commit-hooks`) after the hook was added or changed.

## Configuration Structure

- **Darwin Modules**: `darwin/` contains system-level macOS configuration
- **Home Manager Modules**: `home/` contains user-level configuration
  - `programs/` - One directory per program with its configuration and options

## Module Design Pattern

Each program module:

- Lives in its own directory under `home/programs/<program-name>/`
- Defines its own options using `phillipgreenii.*` namespace
- Contains all configuration for that program
- Respects shell enable flags (bash/zsh)

### HM-scoped launchd agents (pa-monitor)

A daemon whose enable flag and per-user config live in an HM module MAY register its LaunchAgent
right there via `phillipgreenii.programs.launchdServices.userAgents.<name>`
(`phillipgreenii-nix-personal` ADR 0055, amending ADR 0049) instead of the darwin module's
`phillipgreenii.system.launchdServices.userAgents`. `home/programs/pa-monitor` is the first
consumer; `darwin/modules/pa-monitor` keeps only the system-scope Grafana wiring. Rules:

- This flake has NO input on personal, so that option is **stubbed** in tests
  (`checks.<system>.test-pa-monitor-hm-launchd`) with the field names/types of personal's
  `lib/launchd-service-submodule.nix`; the real composition is exercised at the terminal flake.
  A terminal MUST NOT take this module without a personal revision that declares the option.
- Platform-gate the definition with `lib.optionalAttrs pkgs.stdenv.hostPlatform.isDarwin`, never
  `mkIf`: a definition of an undeclared option errors even under `mkIf false`, and a linux host may
  not import personal's home module. Gate the ENTRY on `daemon.enable` with `mkIf`.
- The stub also mirrors the registry's `backgroundBand` option (`{ serves; reason; decision; }`,
  personal ADR 0063). Its type comes from the base rule
  (`phillipgreenii-nix-base.lib.launchdBackgroundBand`), which the stub takes as a
  `launchdBackgroundBand` argument: a test that imports the stub is a function of
  `{ lib, pkgs, launchdBackgroundBand }` and the flake passes the rule in. A non-serving
  Background job declares `backgroundBand = { serves = false; reason = "..."; }`. When the
  importing module set declares `assertions`, the stub also enforces the rule: each violation is a
  failed `assertions` entry naming its rule id (LB1 to LB4), so a test that stubs `assertions` sees
  an unannotated Background entry fail (`test-launchd-registry-stub-band`).
- `execPath` is unsupported in the HM scope (asserted by the option). `manageLogs.enable` IS supported there,
  hourly-only (`phillipgreenii-nix-personal` ADR 0056): the shared rotator covers the PRIMARY user's
  HM entries; there is no startup-rotation preamble in an HM wrapper. `manageLogs.enable` now DEFAULTS
  to `true` for every launchd registration (pg2-27nja): a module opts out with
  `manageLogs.enable = false` plus a one-line justification only when the tool cannot tolerate
  copy-truncate rotation. None in this repo does (audit: personal ADR 0056 section 5).
- OTel settings come from `osConfig.phillipgreenii.observability` read null-safely (`osConfig ? null`),
  not from `home-manager.sharedModules`.

### pa-monitor SwiftBar plugin (`phillipgreenii.programs.pa-monitor.swiftbar`)

`swiftbar.enable` installs a generated SwiftBar plugin file via `home.file` (darwin only, requires
`pa-monitor.enable`). The wrapper is a FUNCTION (`packages/pa-monitor-swiftbar/plugin.nix`
`mkPluginWrapper`), not an overlay attr, because it bakes in the module's `cfg.package` and
`swiftbar.staleAfterS`; the renderer behind it is the internal `pa-monitor-swiftbar` package.
Because this module now writes `home.file`, any eval test that loads it against a stub option set
MUST also stub `home.file` (an undeclared option errors even under `mkIf false`):
`test-pa-monitor-config-gating`, `test-pa-monitor-hm-launchd` and
`test-pa-monitor-swiftbar-hm-render` do. Installing SwiftBar and setting its PluginDirectory is the
consuming flake's job. Design: `docs/superpowers/specs/2026-10-07-pa-monitor-swiftbar-design.md`.

**SwiftBar title width (`swiftbar-title-width`).** Every SwiftBar plugin in this repo
(`pa-monitor-swiftbar`, `pg-task-focus-swiftbar`) MUST offer a wide and a narrow title, switched by a
dropdown Title row, with the primary state only in the title and alerts and prompts in the dropdown.
The convention is `nix-repo-base` `docs/swiftbar-title-width.md` (ADR 0036 in that repo).
`pa-monitor-swiftbar` is the reference mechanism (`--set-title-width wide|narrow`, state file
`$XDG_STATE_HOME/<plugin>/title-width`); `pg-task-focus-swiftbar` conforms too (rework `pg2-incbn`,
closed). A third setting value `auto` (ADR 0039 in that repo) follows the primary display: the plugin
reads the machine-wide class file `<state base>/display-class/class` (written only by the
display-class helper; a missing, empty or unrecognised file reads wide) and the Title row cycles
wide, narrow, auto. `pg-task-focus-swiftbar` supports `auto` (bead `pg2-7qj1yd`) and, being a
streaming plugin, redraws on the RESOLVED width, not the setting word.

### pg-task-focus daemon (`phillipgreenii.programs.pg-task-focus`)

The second HM-scoped launchd agent (bead `pg2-t7me1.2`, ADR 0091): `home/programs/pg-task-focus`
renders the daemon's configuration (validated at build time by `pg-task-focus config check`) and
registers the agent through `phillipgreenii.programs.launchdServices.userAgents`, exactly as
pa-monitor does, so the same stubbing rules apply (`test-pg-task-focus-hm-launchd`). The four
observability registrations (`metricsTargets`, `logSources`, `dashboardProviders` and the rule options)
are system-scope options, so they live in `darwin/modules/pg-task-focus`, which follows the HM flag
across `home-manager.users` (`test-pg-task-focus-darwin-module`). The public URL's reverse-proxy
registration belongs to the consuming flake (see `packages/pg-task-focus/README.md`).
`connector.enable` (bead `pg2-t7me1.4`) registers the `pg-connector-calendar-task-focus` backend with
the pg-connector HM module, deriving its `base_url` from `listenPort`; the attribute is skipped, not
an error, when pg-connector's module is not imported (`test-pg-task-focus-hm-connector`).

The daemon's web UI (bead `pg2-t7me1.3`, ADR 0092) is dependency-free ES modules under
`packages/pg-task-focus/web/assets/`, embedded in the binary: NO npm, bundler, lock file or network
in the build, and a new view or control follows the rules in the package README ("The web UI"). Its
logic is tested with `node --test`: the three tests that spawn node or a real `serve` process are
`//go:build integration` and run in `integration-checks.pg-task-focus-integration-tests` (on demand;
it carries `nodejs` and `PG_TASK_FOCUS_REQUIRE_NODE=1`), not in `pg-task-focus-go-tests`.

`swiftbar.enable` (bead `pg2-t7me1.5`) installs the pg-task-focus SwiftBar plugin the same way
pa-monitor's does (darwin only, requires `enable`, wrapper is the FUNCTION
`packages/pg-task-focus-swiftbar/plugin.nix` `mkPluginWrapper`, renderer is the internal
`pg-task-focus-swiftbar` package), so `test-pg-task-focus-hm-launchd` stubs `home.file`
too. Unlike pa-monitor it is a STREAMING plugin (`swiftbar.type` = `streamable`, no refresh
interval in the filename): it keeps `pg-task-focus status --watch` open and ticks the timer locally,
every 5 s while a cycle runs, with a coarse clock (whole minutes, then 20 s buckets). Its title is the
active task only, in a wide or a narrow (one colour-coded glyph) form, or `auto` (follows the class file),
switched by the dropdown's Title row and persisted in `$XDG_STATE_HOME/pg-task-focus-swiftbar/title-width` (re-read on every frame, since
the process is long-lived; the SwiftBar title width convention, bead `pg2-incbn`). The wrapper exports
`PG_TASK_FOCUS_SWIFTBAR_SELF` (the renderer's store path) for that row. Read
`packages/pg-task-focus-swiftbar/README.md` before changing the title.
The frame-separator syntax is one seam (`STREAM_SEPARATOR` in the renderer), verified against the
SwiftBar 2.0.1 README but not against the live GUI (see the renderer's header comment). Its actions
run the CLI with `--client swiftbar` (the CLI's `--client` flag / `PG_TASK_FOCUS_CLIENT`), so the
daemon's per-client metrics see the plugin. Tests: `test-pg-task-focus-swiftbar` (bats),
`test-pg-task-focus-swiftbar-plugin` (wrapper) and `test-pg-task-focus-swiftbar-hm-render`.

### pg-connector-github daemon (`phillipgreenii.programs.pg-connector.github`)

The third HM-scoped launchd agent (docket `pg2-z5fax`, Phase 2): `home/programs/pg-connector`
registers `phillipgreenii.programs.launchdServices.userAgents.pg-connector-github-daemon` (label
`com.phillipg.pg-connector-github-daemon`, KeepAlive, RunAtLoad, default `manageLogs`) whose whole
command is `exec <pkg>/bin/pg-connector-github --config <rendered config store path> serve --shutdown-deadline 40s`, so a
changed binary or config changes the wrapper hash and restarts the agent. The module owns the shutdown deadline (40 s, passed to both daemons, which run under `x/lifecycle` through `pkg/connectord/rungroup`) and derives `ExitTimeOut` from it (deadline plus a 7 s margin; the two eval tests assert it). The same stubbing rules
apply; the stub is the shared `tests/launchd-registry-stub.nix`, and `test-pg-connector-github-hm-launchd`
(`tests/pg-connector-github-hm-launchd.nix`) checks the entry, the `supervisor = "none"` and non-darwin
cases (an assertion, not a silent no-op), then runs the rendered command under `env -i` against a fake
`gh`. Any eval test that loads the pg-connector module with `enable = true` MUST stub `assertions`,
`warnings` and `home.homeDirectory`. The attribute-level gate is the option's DECLARATION
(`options.phillipgreenii.programs ? launchdServices`, as pa-monitor and pg-task-focus do), not
`pkgs.stdenv.hostPlatform.isDarwin`: `pkgs` can be a `_module.args` value, and choosing attribute
names from it is infinite recursion; the platform gates the entry's VALUE (`mkIf`) and the assertion.

The daemon's alert rules are native Prometheus and Loki ruler rules
(`packages/pg-connector/alerting/github/rules.yaml` and `loki-rules.yaml`, runbooks in
`packages/pg-connector/alerting/runbooks/`), registered by `darwin/modules/pg-connector-github` ONLY while some
`home-manager.users.<u>` sets `github.enable`: the daemon-down rule alerts on a missing gauge, so registering it
without a deployed daemon fires critical forever. The module registers no Grafana rule file (`pg-connector-github-alerts-delete.yaml`, a `deleteRules:` file, stays in the package as the contract check evidence); the Grafana originals were removed from this repo. The contract checks `alert-contract-c1` to `-c8` run the promtool cases
and the Loki fixtures. The
log sources and dashboard follow `observability.enable` alone. Checks:
`test-pg-connector-github-darwin-module`. The tenth rule, `pg-conn-github-unavailable-ratio` (bead `pg2-4pfrkm`, a Loki ratio rule over `events.jsonl` with a 5 percent bar and a 50-request floor), is
tested by the contract check `alert-contract-c8` over its Loki fixtures; the retired legacy
`pg-conn-pr-github-*` rules were removed through a deleteRules file that Phase 6b has since deleted. A new rule is NOT
escalated to a bead unless its uid is also registered with `pg-router-probe`
(`docs/investigations/2026-10-19-pg-connector-github-daemon-down-alert.md`).

### pg-connector-issue-jira daemon (`phillipgreenii.programs.pg-connector.jira`)

The Jira daemon (docket `pg2-2qyyh.2`) is the sibling of the GitHub daemon above: a long-lived process that owns
the Jira store, the origin budget and the change feed, with the umbrella's backend entry becoming its thin client.
Its binary modes, op catalog, config keys and operational notes are in `packages/pg-connector/README.md` ("The
Jira daemon"). This phase has NO shadow harness and NO shadow run (operator ruling, 2026-10-24): the daemon was
built as the primary, replaces the old stateless Jira backend and is tested as primary after the deploy; the
fix is forward, there is no rollback path to look for.

**Options** (`home/programs/pg-connector/default.nix`, all under `phillipgreenii.programs.pg-connector.jira`):
`enable` (off), `package`, `supervisor` (`launchd` on darwin, else `none`), `allowUnsupervised` (false),
`pprof.enable` (true), `instance` (`pg-connector-issue-jira`), `pjiraPath` (REQUIRED absolute path, asserted: launchd
supplies no `PATH`), `pjiraEnvironment` (the ONLY environment every `pjira` process gets), `registry.rewrite` (false),
`tokenFile` (null; the opt-in keychain token handoff, see below), `keychainService` (`zr-jira`), `keychainAccount`
(REQUIRED when `tokenFile` is set, asserted), `settings` (daemon keys merged into the rendered file) and the read-only
`tokenFileDefault`, `configFile` and `configHash`. The rendered
file is the store file `pg-connector-issue-jira-config.json`; its queries are copied from
`backends.<instance>.queries`, so a query is declared once.

**Token handoff (opt-in).** `tokenFile` is the stable LINK path (rendered as `token_link`; the option name is kept, the
meaning is the link) and must lie inside the state directory, else evaluation fails; `tokenFileDefault` is the
conventional `<state dir>/jira-token`, so a consumer assigns `tokenFile = ...tokenFileDefault` and reads the SAME option
wherever the path is needed (the daemon-only `pjira` config must render the same string). Unset renders no
`token_link`, `keychain_service` or `keychain_account`: the daemon reads no keychain and writes no file. When set, the
daemon reads the keychain once at start, writes the token to an owner-only file in the per-user temp directory
(`TMPDIR`, not rendered by nix: it is unknown at evaluation time and the daemon discovers it at start), and points the
link at it; it removes both at shutdown. A degraded auth state from a 401 whose re-read token is unchanged
(`token_rejected`) is rechecked by the daemon, not latched: one authenticated probe 5 min, 15 min and 1 h after the
latch, then hourly, each re-reading the keychain first; a successful probe clears it without a restart.
`token_unavailable` and `token_file` keep their own retries and then wait for a restart. The mapping is covered by `test-pg-connector-home-rendering`.

**Launchd and state.** The entry is `pg-connector-issue-jira-daemon`, label `com.phillipg.pg-connector-issue-jira-daemon`,
KeepAlive and RunAtLoad, whose whole command is `exec <pkg>/bin/pg-connector-issue-jira --config <file> serve`. The state
directory is `~/.local/state/pg-connector-issue-jira-daemon` (it MUST differ from the old backend's
`pg-connector-issue-jira`, which keeps the old event log until the cleanup); it holds the store, the socket, the lock, the
three logs, the launchd stdout and stderr files and, while `pprof.enable`, `pprof.sock`.

**Logs.** Three exact-path JSONL files under the state directory, each with its own Loki `service_name`:
`events.jsonl` (`pg-connector-issue-jira-daemon`), `daemon.log.jsonl` (`pg-connector-issue-jira-daemon`) and
`client.log.jsonl` (`pg-connector-issue-jira-daemon-client`). `darwin/modules/pg-connector-issue-jira-daemon` registers
the three sources with `observability.enable`, with the generic `errorAlert` off on each. A glob over the directory MUST
NOT replace them: it would label the client log with the daemon's name.

**Alerts.** `packages/pg-connector/alerting/jira-daemon/rules.yaml` (eight Prometheus rules) and `loki-rules.yaml`
(four Loki ruler rules) hold twelve rules
(`pg-conn-jira-daemon-down`, `-query-stale`, `-consumer-stuck`, `-settle-holding`, `-tracked-over`, `-rows-no-kind`,
`-store-aside`, `-auth-failing`, `-unavailable`, `-rate-limited`, `-below-floor`, `-auth-degraded`) with promtool tests under `alerting/jira-daemon/tests/`
and Loki fixtures for the four Loki rules under `tests/loki/`. Its
`pg-connector-issue-jira-daemon-alerts-delete.yaml` is a `deleteRules:` file for exactly those twelve uids, kept as contract check evidence and registered by no module. The rule file
carries the daemon's default size (55) in `-tracked-over` (threshold, summary, description), and
`packages/pg-connector/grafana/render-jira-alerts.nix` renders it for the daemon's `tracked_set_alert_size`, which the
darwin module reads from `jira.settings` (default 55; two deployed users that disagree fail evaluation). The
native rules and runbooks are registered ONLY while some `home-manager.users.<u>` sets `jira.enable` (the daemon-down rule alerts on a missing gauge, so a
host without the daemon would fire forever). The first eleven uids are in the router probe's
built-in `registeredRuleUIDs` (`-auth-degraded` is added to a deployment's probe list by the private work-deployment wiring); a deployment that passes its own `--rule-uid` list REPLACES that list, so the deployment's
list MUST be extended with them (`-below-floor`, bead `pg2-doihln`, is the newest: a deployment's list that predates it
does not probe it). The old one-shot backend's rules are native too (`alerting/issue-jira/loki-rules.yaml`); the old darwin module
`darwin/modules/pg-connector-issue-jira` and the old log stay untouched until the cleanup.

**Registry rewrite.** `jira.registry.rewrite` is the deploy gate and is OFF by default: while it is false, enabling the
daemon changes nothing the umbrella reads (the rendered registry, the backends block and the agents stay byte-identical).
Setting it (with a supervisor, or `allowUnsupervised`) rewrites every registry list entry named `instance` to
`[pg-connector-issue-jira, --config, <configFile>, --instance, <instance>]` and stamps the umbrella block with the config
hash and path. A host MUST NOT set it before the cutover phase.

**Checks** (build one with `nix build --no-link .#checks.<system>.<name>`, in the background): `pg-connector-go-tests` (the module's unit
tier; the daemon, binary and Linux cross-compile tests are on demand in `integration-checks.pg-connector-integration-tests`), `test-pg-connector-issue-jira-hm-launchd`
(`tests/pg-connector-issue-jira-hm-launchd.nix`, which also runs the entry under `env -i` against a fake binary),
`test-pg-connector-home-rendering`, `test-pg-connector-issue-jira-daemon-capabilities`,
`test-pg-connector-issue-jira-daemon-darwin-module`, `test-pg-connector-issue-jira-alert-rules`,
`test-pg-connector-issue-jira-alert-structure` and `test-pg-connector-issue-jira-metrics-catalog`.

**Stubbing rules for its eval tests** (the GitHub daemon's, unchanged). Any eval test that loads the pg-connector module
with `enable = true` MUST stub `assertions`, `warnings` and `home.homeDirectory`, and MUST stub `home.file` where the
module writes it. The launchd registry is stubbed with the shared `tests/launchd-registry-stub.nix`. A test MUST present
the platform explicitly, and the attribute-level gate is the registry option's DECLARATION
(`options.phillipgreenii.programs ? launchdServices`), never `pkgs.stdenv.hostPlatform.isDarwin`: `pkgs` can be a
`_module.args` value, and choosing attribute names from it is infinite recursion. The platform gates the entry's VALUE
(`mkIf`) and the assertion.

### pg-keep-awake keeper (`phillipgreenii.programs.pg-keep-awake`)

The fourth HM-scoped launchd agent (docket `pg2-8bgxg.2`): `home/programs/pg-keep-awake` renders
`${XDG_CONFIG_HOME:-~/.config}/pg-keep-awake/config.toml` through `xdg.configFile` (validated at
build time by `pg-keep-awake config check`; `[otel]` only when the system observability option
supplies an endpoint), asserts `watchdog_timeout >= 6 * heartbeat_interval` and
`release_pct <= hold_pct`, and registers the keeper (`exec <pkg>/bin/pg-keep-awake keeper`, no config
flag) as a keep-alive agent with `AbandonProcessGroup = true`, so a keeper restart never group-kills
the `caffeinate` anchor. A hash of the rendered config rides in the job's `EnvironmentVariables`
(`PG_KEEP_AWAKE_CONFIG_HASH`), because nothing restarts an agent for a changed file it reads at
startup. The launchd log files live in `$XDG_STATE_HOME/pg-keep-awake-launchd`, never inside the keeper's
state directory (the keeper refuses a state directory that is not mode 0700). Same stubbing rules
as the agents above; the check is `test-pg-keep-awake-hm-launchd`
(`tests/pg-keep-awake-hm-launchd.nix`), whose `passthru.wrapper` is the rendered entry for a live run
(the sandbox cannot run `caffeinate`).

The module also installs the tool through the per-user profile (`home.packages`, so
`/etc/profiles/per-user/<user>/bin`, which a pool session's PATH lists before `/usr/bin`; a shim that
landed only in `~/.nix-profile` would be bypassed) and registers the package's tldr page through
`programs.tldr.customPages`. `shim.enable` (default true, darwin only, requires the module's `enable`)
adds `bin/caffeinate`, a symlink to `pg-caffeinate-shim` built as a tiny `runCommand` package; false
removes the symlink while live shim leases, the keeper and the anchor carry on. The `claude-fleet`
capability in `home/capabilities/default.nix` lists `pg-keep-awake`. The same check also builds the
per-user profile and runs `packages/pg-keep-awake/tests/test-pg-keep-awake-shim-wiring.bats` against it
(symlink target, PATH order, and, on macOS, a real `caffeinate -t` through the symlink writing and
removing a lease).

The keeper's three alert rules are native Prometheus rules (`packages/pg-keep-awake/alerting/rules.yaml`, runbooks
in `alerting/runbooks`, promtool cases in `alerting/tests`; the Grafana originals were removed from this repo). `darwin/modules/pg-keep-awake` registers ONLY the alert options
(`prometheusRuleFiles` and `alertRunbookDirs.pg-keep-awake`; the delete-only Grafana file
`grafana/alerting/alerts-delete.yaml` is no longer registered), gated on
`observability.enable` and on some `home-manager.users.<u>` enabling the keeper. There is no
`metricsTargets` (the keeper pushes OTel and listens on no port), no `logSources` (no jsonl event
log) and no `dashboardProviders` (none designed). Check: `test-pg-keep-awake-darwin-module`.

### pg-gwm (`phillipgreenii.programs.pg-gwm`)

One flag (ADR 0143): `enable` turns on the CLI and config file, the `pg-gwm` plugin (its `requires`),
the reaper and the weekly unmanaged-worktree audit, and, through `darwin/modules/pg-gwm-exporter`
(which follows the HM flag across `home-manager.users`, opt-out `followHomeFlag`), the metrics
exporter. The reaper and the audit are launchd agents on darwin (registry stub, as above) and
home-manager `systemd.user` services plus timers on Linux, both from the same command lines in
`home/programs/pg-gwm`. Enabling on darwin without the launchd registry is an assertion; an empty
`repos` is a warning. Any eval test that loads the module MUST stub `assertions`, `warnings` and
`systemd.user.services` and `.timers`. Checks: `test-pg-gwm-hm` (`tests/pg-gwm-hm.nix`) and
`test-pg-gwm-exporter-darwin-module`.

### pg-claude-code-recorder daemon (`phillipgreenii.programs.pg-claude-code-recorder`)

The fifth HM-scoped launchd agent (docket `pg2-v77tsx`, phase 7a): `home/programs/pg-claude-code-recorder`
renders `config.toml` (an option `a.b` is the key `b` in the table `[a]`; durations are Go strings with a `d`
suffix for days), checks it at build time by running the REAL binary (`status --json --config` offline: exit 3
means loaded, exit 2 means rejected; the phase-1d loader tolerates later-phase keys, so those are validated when
their phase lands) and registers `exec <pkg>/bin/pg-claude-code-recorder serve --config <file> [--pprof]`. `instance`
suffixes the label, agent name, log directory, config path and pprof socket for a second Claude directory.
`controlStateDir` defaults from `pg-claude-control.stateDir` when that module is declared AND enabled (gated on
`options.phillipgreenii.programs ? pg-claude-control`), with an assertion on a mismatch. Linux has no
supervisor: no entry, one warning (raise `fs.inotify.max_user_watches`). Check:
`test-pg-claude-code-recorder-hm-launchd` (`tests/pg-claude-code-recorder-hm-launchd.nix`), which also runs the
offline `status --json` under `env -i` with the rendered config and the rendered wrapper against a fake binary
(exit-code mapping, SIGTERM forwarding); it starts no daemon. On demand only,
`integration-checks.pg-claude-code-recorder-hm-live` runs the rendered command under `env -i` against throwaway
directories (the real daemon) and the real exit-20 and exit-21 refusals.

The module owns the shutdown deadline (8 s): it passes `--shutdown-deadline` to `serve` and derives `ExitTimeOut` from it (deadline plus a 7 s margin, asserted within launchd's 60 s clamp, and checked by the eval test); see the README "Shutdown" section.

### pg-assistants supervisor (`phillipgreenii.programs.pg-assistants`)

An HM-scoped launchd agent (ADR 0134, which supersedes ADR 0128; read `packages/pg-assistants/README.md` first):
`home/programs/pg-assistants` renders `config.toml` (only keys the loader knows, null options
omitted, assistants as `[[assistant]]` tables ordered by id, every `[paths]` entry a literal
absolute path with a `$HOME` in `CLAUDE_CONFIG_DIR` expanded at evaluation), checks it at build
time with the strict `pg-assistants config check`, installs the command through `home.packages`
(an assistant runs `pg-assistants exit`), registers its tldr page, runs `pg-assistants trust` for
every assistant `cwd` at activation (best effort), and registers `pg-assistants-daemon` (label
`com.phillipg.pg-assistants-daemon`, keep-alive, `AbandonProcessGroup = true` so a daemon restart
never kills the tmux sessions) whose command runs the daemon through the operator's login shell
(`exec <loginShell> -l -c 'exec "$@"' <loginShell> <pkg>/bin/pg-assistants daemon --config <file> --shutdown-deadline 8s`,
`ExitTimeOut` 15). `PG_ASSISTANTS_CONFIG_HASH`, `PG_ASSISTANTS_SESSION_VARS_HASH` (of
`home.sessionVariables`) and, with `pprof.enable`, `PG_ASSISTANTS_PPROF_ADDR` ride in its
environment; the tmux server keeps that environment, so the rendered `blank_env` (the
`sessionBlankEnv` startup-file guards plus those daemon-only names) is set empty in every session.
launchd's logs go to `$XDG_STATE_HOME/pg-assistants-launchd`, outside the 0700 state dir (`status`
names that stderr path). It asserts that `pg-claude-control` is
enabled and its plugin not overridden off (each gated on the option's declaration) and that every
`cwd` and `loginShell` is absolute; Linux gets no entry and one warning. No capability enables
it. Same stubbing rules as above (plus `home.activation` with `lib.hm.dag`); the check is
`test-pg-assistants-hm-launchd` (`tests/pg-assistants-hm-launchd.nix`), which also rejects bad
renderings with the real `config check`, runs the trust activation on a throwaway `.claude.json`
and runs the entry under `env -i` through a fake login shell.
`assistants.<id>.allowedReads` (absolute paths or globs) renders as `allowed_tools`
(`Read(//<path>)` each), which the daemon appends to the session's `--allowed-tools`: nobody is
attached to answer a Read prompt outside the operator's own allowed roots, so a declined prompt
stalls the session.

The daemon supervises on two cadences (ADR 0134): a loop wakes every supervision interval
(`[supervision] interval`, default 1m, or the assistant's `tick` when that is shorter) and takes one
ladder step per pass, while an assistant is only started or restarted on its own `tick` (a due start
tick is consumed on every pass, whether or not a session runs, so `wait_until` is always in the
future). An exit request is held by the exit settle gate until the turn has ended or one supervision
interval has passed since the time the request file records. The nudge and stop messages carry an
absolute deadline printed in the zone the daemon's command injects (`Deps.Location`); the supervisor
package never reads the process zone.

### Hermes gateway (`phillipgreenii.programs.hermes`)

`home/programs/hermes` registers `hermes gateway run` as the HM-scoped agent `hermes-gateway`
(label `com.phillipg.hermes-gateway`; never `hermes gateway install`). Its environment is
`HERMES_HOME` (option `hermesHome`, also the `WorkingDirectory` and the managed `terminal.cwd`),
`HERMES_MANAGED_DIR`, `CLAUDE_SUBSCRIPTION_DIRECTSDK_COMMAND` (option `claudePath`),
`HERMES_WRITE_SAFE_ROOT` (a path-separated list of roots the file tools may write in, here only
`HERMES_HOME`), and a `PATH` starting at the per-user profile; `extraEnvironment` is where a
deployment selects the Claude login. Activation (`activate.sh`) creates `HERMES_HOME`, seeds
`config.yaml` only when missing, copies the plugins (`plugins.<name>.src`, pinned sources the
deployment supplies) and takes `hermes backup --quick` when the package path changed; it never
touches the files the hermes-home repository tracks. Checks: `test-hermes-hm-launchd` (eval cases
on the shared registry stub, the entry under `env -i`, the activation script on a fixture home) and
`test-hermes-activation` (the real `hermes plugins list` and a stable `install_id`).

`dashboard.enable` adds a second agent, `hermes-dashboard` (label `com.phillipg.hermes-dashboard`):
`hermes dashboard` on 127.0.0.1 behind the bundled password login, with the hash and session secret
read at start from two 0600 files (option paths) and exported as the plugin's environment variables.
While a file is missing the wrapper (`dashboard-start.sh`) logs one line and exits 0, and its
`KeepAlive` is `{ SuccessfulExit = false }`, so it is not a restart loop. `hermes-dashboard-init-auth`
creates the files and never overwrites. The gateway process mounts the dashboard app too, so the managed
`dashboard.public_url` engages the login gate inside it; with the dashboard enabled the gateway agent
therefore runs through `gateway-start.sh`, which exports the same two credentials (or, while a file is
missing, logs one line and gives the gateway a random per-start session token), so the gateway stays up
either way. Read `home/programs/hermes/README.md`; checks:
`test-hermes-dashboard-init` and the opt-in `integration-checks.hermes-dashboard-login`,
`hermes-gateway-login-present` and `hermes-gateway-login-absent`.

`matrix.enable` wires the Matrix channel (`matrix.*` options, defaulting from the matrix-conduit module
when it is declared and enabled): the non-secret `MATRIX_*` settings go in the managed `.env`, and
`gateway-start.sh` (run whenever `dashboard.enable || matrix.enable`) exports the bot token, device id
and room id from their 0600 files, logging one line and starting without Matrix when a file is missing.
`policy.nix` pins `gateway.trust_env = false` and, with Matrix on, denies `matrix-conduit-init` and
`hermes-matrix-init` and `hermes-matrix-apply-init` as whole commands. Checks: `test-hermes-matrix`,
`test-hermes-matrix-deny`.

The first-run init is apply-triggered, never periodic (`matrix.autoInit.enable`, default on with
`matrix.enable`): an activation step compares the sha256 of the rendered, non-secret
`hermes-matrix-init-inputs.json` with the last successful run's and, when it differs or the last run
did not succeed, runs a non-blocking `launchctl kickstart` of the one-shot agent
`hermes-matrix-init-apply` (errors ignored; the apply never waits or fails). The agent runs
`hermes-matrix-apply-init` once: `hermes-matrix-init --check` (exit 0, 3 or 4), repair with
`--unattended`, the dashboard step, a state file (`hermes-matrix-init/state.json`) and one `RESULT`
line in `matrix-init-apply.log`, plus a `pg-osx-notify` post. `hermes-matrix-init --check` and
`--unattended`, and `hermes-dashboard-init-auth --check`, `--unattended` (random password in the
0600 `dashboard-password` file, path reported) and `--rotate`, are the flags it uses. The alert
`hermes-matrix-init-incomplete` reads the last `RESULT` line over 7 days (last-result semantics). Its
uid must be registered with `pg-router-probe` in the deployment repository. Recovery commands: the
README section "When Matrix or Hermes breaks".

Gateway cron jobs (`cron.jobs`, reconciled by name at activation through the real `hermes cron`
CLI): the old monitoring loop (six wake-gated checks, the egress check, the weekly self-review and
the 17:00 daily digest) is retired; the built-in list is the `usage-export` job, the `home-commit` job
(`cron/home-commit.sh`, hourly: commits changes under `skills`, `SOUL.md` and `memories` of `hermesHome`
with a message listing the files, never wakes the model, delivers `local`) and the `watch` job
(`cron/watch.sh`, every `cron.watch.intervalMinutes`, default 15: it reads pg-desk and pg-connector
read-only, diffs against a snapshot, prints stable change lines or the quiet gate, and delivers to
Matrix with a one-sentence prompt naming the `keep-on-task` skill; `cron.watch.marks` sets its daily
marks). `hermes-notify` stays, with no job running its `digest`. Checks:
`test-hermes-cron-eval`, `test-hermes-cron-scripts` (includes the watch bats suite), `test-hermes-cron-reconcile`,
`test-hermes-notify-eval` and `test-hermes-notify`.

Observability (`observability.logDir`, `observability.otlpEndpoint`): the managed scope carries the OTLP
export, the gateway-health export and a `post_tool_call` hook (`hermes-tool-call-log`); `hermes-decision-record`
and `hermes-usage-export` are on the user's PATH. All three write JSONL under `logDir/<source>/`, and
`darwin/modules/hermes` (which follows the HM flag like the pg-task-focus module) registers the same
paths as log sources, plus Hermes's own `errors.log` and `agent.log` raw (`hermes-errors`, and
`hermes-agent` at the exact file, never a glob, because Hermes rotates it), the native alert rules
(`home/programs/hermes/alerting/rules.yaml` and `loki-rules.yaml`, plus `matrix-rules.yaml` and
`matrix-loki-rules.yaml` while `matrix.enable` is set; series named as the collector's
UnderscoreEscapingWithoutSuffixes translation spells them; runbooks in `alerting/runbooks`, key
`hermes`; promtool cases and Loki fixtures in `alerting/tests`; the Grafana originals were removed from this
repo; `grafana/alerts-delete.yaml` is the `deleteRules` file kept as the alert contract's evidence (not registered); checks `alert-contract-c1` to `-c8` and `alert-host-sleep`) and the dashboard
`home/programs/hermes/grafana/hermes.json` (provider `hermes`, folder "Claude Agents"). Because both raw logs
leave the process, the managed scope pins `security.redact_secrets` and the managed `.env` pins
`HERMES_REDACT_SECRETS`. A new rule uid must also be classified in the deployment's probe registration.
Checks: `test-hermes-darwin-module`, `test-hermes-observability`, `test-hermes-alert-rules`,
`test-hermes-grafana-dashboard` and `test-grafana-dashboards-lint` (README section "Grafana dashboard
(observability)").

### Matrix Conduit (`phillipgreenii.programs.matrix-conduit`)

`home/programs/matrix-conduit` is the local Matrix homeserver as an HM-scoped agent
(`matrix-conduit`, label option `label`): loopback only, federation, update check, encryption and
registration off, config a store file through `CONDUIT_CONFIG`. `serverName`, `users` (ordered, the
first is the admin) and `wellKnownClient` have no site default. The start wrapper exports the
registration token and the emergency password only while their 0600 files exist; `matrix-conduit-init`
(accounts, `--reset <user>`, `--check` read-only exit 0 or 3, `--unattended` discards the admin
password, `--allow-non-tty` for an admin reset without a terminal) never puts a secret in argv. The first account registers WITHOUT
`inhibit_login` (Conduit grants admin only on a logging-in registration) and its session is logged
out at once. `darwin/modules/matrix-conduit` registers the raw log source (exact file) and the
errors rule, a native Loki rule (`alerting/loki-rules.yaml`, runbook in `alerting/runbooks`, key
`matrix-conduit`, fixtures in `alerting/tests/loki`, the Grafana original was removed from this
repo, `grafana/alerts-delete.yaml` the `deleteRules` file kept as the alert contract's evidence, not registered). Checks: `test-matrix-conduit-eval`, `test-matrix-conduit-argv`,
`test-matrix-conduit-alert-rules`; opt-in `integration-checks.matrix-conduit-bootstrap` (real Conduit).

### pg-repo-runner alerts and dashboard

`darwin/modules/pg-repo-runner` registers the native Prometheus rules `packages/pg-repo-runner/alerting/rules.yaml` (six rules over
the runner's `pg_repo_runner_*` gauges), their runbooks (`alerting/runbooks`, key `pg-repo-runner`) and the dashboard `packages/pg-repo-runner/grafana/pg-repo-runner.json`
(folder "Host"), gated on `observability.enable` and some `home-manager.users.<u>` enabling `pg-repo-runner`. The Grafana
originals were removed from this repo. Checks: the alert contract checks `alert-contract-c1` to `-c8` (promtool
cases in `alerting/tests/`) and `test-grafana-dashboards-lint`. Each rule uid
MUST also be registered with `pg-router-probe` in the deployment repo (see its "Probe Registration" section), or it
never escalates to a bead.

### pg-router alerts

The router's forty-one Prometheus rules (`packages/pg-router/alerting/rules.yaml`) and its one Loki rule, the Claude Code login
rule (`alerting/loki-rules.yaml`), are native rules with a runbook each (`alerting/runbooks`, key `pg-router`) and promtool
cases and Loki fixtures in `alerting/tests`. `darwin/modules/pg-router` registers the Prometheus rules, the runbooks
on `observability.enable`; `darwin/modules/pg-router-ccpool-handler` registers the
Loki rule and the same runbook directory. The Grafana delete files `grafana/alerting/alerts-delete.yaml` and `grafana/alerting/claude-login-alerts-delete.yaml` are registered by no module. The Grafana originals and their
tests were removed from this repo. The two data files the tests and the deployment read,
`queue-stalled-exempt-roles.json` and `listener-oldest-pending-overrides.json`, sit in `packages/pg-router/alerting/`. The Go tests in
`internal/alertrules` read the rule file through `packages/alert-rules`. Checks: `alert-contract-c1` to `-c8`, `alert-host-sleep` and
`pg-router-go-tests`. Each uid MUST also be registered with `pg-router-probe` in the deployment repo. `pg-router-source-frontier-age` watches a cursor-feed lane held by deferred acknowledgement (bar 43200 s, half the default `ack_hold_limit`); the two `consumer-stuck` rules of pg-connector exclude consumers named `pg-router-settle-*` (the same way as `pg-desk-freshness-*`), so a deployment MUST give the settle consumers of such queries that name prefix.

### work-report (`phillipgreenii.programs.work-report`)

Reports are rendered by external generators registered in config and selected through named
presets, not in the common executable (docket `pg2-6oop0`). Before changing `packages/work-report`
or `home/programs/work-report`, read `packages/work-report/README.md` (the generator and preset
model, the breaking changes, and the one-way schema version 2 store migration), the behavior docs
under `packages/work-report/docs/behavior/`, and ADR 0102 in `docs/adr/` (the process contract).
The `identifier-allowlist` hook covers its `.go` files, `docs/` and `testdata/`: use `example-*` names there.

## Status Line

The shell status line (the `claude-status-line` module and its part scripts) is retired. The
`statusLine` option of the claude-settings module is tri-state and defaults to `"remove"`, which
emits `del(.statusLine)`: Claude Code 2.1.318 reserves a blank footer row whenever the key is
defined, even as an empty command, so the key MUST be deleted, not blanked. An attribute set sets
the key, and `null` is a no-op that leaves whatever is in the file. The display mod
(`claude-marketplace/pgd`) draws the band and status row. See
`docs/guides/claude-code-mods.md` (F2) and the display layer design. Do not reintroduce part
scripts or a `status-line-parts` option.

The mod's switchable components (`phillipgreenii.programs.pgd.components.*`, registered by
`claude-marketplace/pgd/hooks/components.ts`) are `beads` (defaults from
`phillipgreenii.programs.beads.enable`), `assume`, `sessionMode`, `prStatus`, `sessionName`,
`links`, `modelEffort` and `focus`. The Info and Context modals and the Wrap up button have no
flag and follow `enable` alone. Another plugin MAY contribute rows through the `pgd` noun:
`$.pgd.put({ id, surface, priority, text, color?, ttlMs?, url? })` and `$.pgd.remove({ id })`
(`claude-marketplace/pgd/hooks/pgd-noun.ts`). `surface` is `alert` or `focus`; only a `focus`
contribution MAY carry a `url`; a put with the same `id` replaces the earlier one.

## Development Workflow

- **Format**: Use `nix fmt` for formatting Nix files
- **Test**: Build the targeted checks relevant to your change (`nix build --no-link .#checks.<system>.<name>`, in the background); a full `nix flake check` is NOT a per-change or land-time gate
- **Build**: Flake provides reusable modules, not direct machine configs
- **No import from derivation (IFD)**: evaluation MUST NOT build or fetch a derivation (no
  `import`/`readFile`/`builtins.path` of a derivation output), so the eval-only land check can run
  with `--no-ifd`. A module whose content depends on config hands consumers a path or computes the
  value at build time (see `home/programs/claude-hook-router`'s marketplace). Guards:
  `checks.<system>.test-claude-hook-router-no-ifd` (real `nix-instantiate` with
  `allow-import-from-derivation=false` over that module, plus an IFD negative control) and
  `scripts/check-no-ifd.sh` (all of `checks`, `packages`, `devShells` for one system; run it through
  `bgrun`, with the workspace `--override-input` siblings).
- **Go code MUST work under `-trimpath`**: a test helper MUST NOT derive a file path from
  `runtime.Caller`/`runtime.Callers`/`CallersFrames`/a frame's `File`, nor call `importer.Default()`
  without first setting `build.Default.GOROOT` from `go env GOROOT` (`-trimpath` rewrites recorded
  source paths and leaves the compiled-in GOROOT empty). Resolve a file from the working directory
  (`go test` runs a test binary in the directory of the package under test), `//go:embed` it, or
  build a binary by import path. The `trimpath-safe-go` pre-commit hook
  (`scripts/check-trimpath-safe-go.sh`, regression guard `tests/check-trimpath-safe-go.bats`)
  rejects those forms in every `.go` file unless the line ends with `// trimpath-ok: <reason>`.

## Beads Labels

Every bead filed against this repo MUST carry the repo label `agent-support`.

If the bead concerns one specific project, it MUST also carry that project's label. The project
label is the basename of the top-level directory — under `packages/` or `claude-marketplace/` —
that the bead's subject matter lives in (e.g. `packages/pa-monitor` → `pa-monitor`,
`claude-marketplace/pg-ccaudit` → `pg-ccaudit`). Run `ls packages claude-marketplace` for the
current valid set: that directory listing IS the source of truth, not an enumerated table here,
so it cannot go stale as projects are added, removed, or renamed.

A bead about repo-wide or cross-cutting concerns (flake-level, CI, docs shared across projects)
MUST carry only the repo label, no project label.

**Known exception**: `packages/integrate-branch-support` and `claude-marketplace/integrate-branch`
are the same project under two different basenames, so the path rule cannot resolve a single
label for it by name alone — use `integrate-branch-support` (the package name) until this is
reconciled (tracked: `pg2-vuqaf`). Audited 2026-08-19 (`pg2-vuqaf`): every other pair of
`packages/`/`claude-marketplace/` entries with matching basenames lines up exactly, and no other
tool/project is spelled or organized differently across the two roots — this is the only
cross-root split in this repo.

## Support-request helper and declared custom types

A stop on a work bead is filed as a `support-request` bead that blocks it (ADR 0139). Agents and
router code file, answer and fold requests through the `support-request` command
(`packages/support-request`), never with a bare `bd create` or `bd close`, and a skill omits
`--bd-dir` while a triager prompt passes it. The `bd-reconcile-types` command
(`packages/bd-reconcile-types`) registers the custom bead types declaratively; its runbook is
`docs/runbooks/beads-custom-issue-types.md`. Both commands run the machine's `bd` and MUST NOT start
a dolt server. The fold rule is written once, in the `beads-lifecycle` skill; other files point at
it.

## Versioning of Custom Packages

Full contract (per-source-digest versioning, the gomod2nix engine, the whole-module Go test gate)
moved to the `.claude/rules/package-versioning.md` path-rule (tc-ql0o Stage D, 2026-08-26) — it
rides in only while working under `packages/`.

## Key Principles

- **Self-Contained**: No external flake dependencies beyond declared inputs
- **Option Colocation**: Options defined in the module that uses them, not centrally
- **Shell Flexibility**: Bash enabled by default, zsh disabled by default
- **No Assumptions**: Consuming flakes override git email, zsh status, etc.

## Configuration Options Namespace

All options use the `phillipgreenii.*` namespace.

Per `phillipgreenii-nix-personal` ADR 0047's "Policy: wrap everything", all machine-flake-facing
options live under `phillipgreenii.*`. That ADR is in **another repo** — see
"Architecture Decision Records" → "Citation conventions" below for why the owning repo must always
be named.

## AI Agent Package Sourcing

When adding any AI agent, LLM tool, or coding assistant, use this lookup order:

1. **`github:numtide/llm-agents.nix`** — check first. Updated 4× daily, binary
   cache at `cache.numtide.com`. Browse packages at
   `https://github.com/numtide/llm-agents.nix/tree/main/packages`. Covers
   Claude Code, coding agents, usage analytics, and workflow tools.
2. **`pkgs.unstable`** — fall back if not in llm-agents and update frequency is
   not critical.
3. **Local derivation + update script** — last resort when absent from both.

## When Making Changes

1. Maintain standalone functionality - don't add dependencies on other custom flakes
2. Keep modules focused - one program per directory
3. Test with the targeted `nix build --no-link .#checks.<system>.<name>` checks relevant to the change (see "Before claiming any change is complete" below)
4. Follow the established option pattern (define in module that uses it)
5. Respect shell enable flags in all shell integrations
6. **MUST review and update relevant documentation after completing any task**:
   - Update `README.md` if module structure changes
   - Update this file if patterns change

**Before claiming any change is complete:**

- If the repo has pre-commit hooks (probe with `pg-hooks status --porcelain || true` and read its output — never `test -f .pre-commit-config.yaml`, which is false for a repo with a per-clone hook bundle whose hooks are live; `127`/no `state=` line means `pg-hooks` is not installed on this machine, so ask the operator to run `pn workspace apply` and fall back to the `test -f` probe): the pre-commit hooks MUST pass on the changed files. The `git commit` hook run (on staged files) is the gate; validate beforehand with `pg-hooks run pre-commit <changed files>` (`prek run --files <changed files>` only when `pg-hooks` is absent). In a bundle repo, `git add` then `pg-hooks fix` (or `pre-commit-fix`) autofixes the staged files. Do NOT rely on `--all-files` as the per-change gate — it duplicates the commit run, forces the slow bats/nix hooks on unrelated diffs, and can false-block on a pre-existing violation elsewhere; reserve it for a deliberate full-repo sweep. Run `pg-hooks status`; if its output says the hooks did NOT run, say so in the report using the tool's words; if it says pg-hooks does not apply, say nothing about hooks and validate with the repo's own documented tooling.
- If `flake.nix` exists: a full `nix flake check` is NOT a per-change or land-time gate (operator ruling, Phillip, 2026-10-01; this overrides any older rule telling an agent to run a full flake check at land). This repo has no CI, so its only automatic test runners are the commit-time `run-unit-tests` hook (`pg-test-runner`, touched projects) plus the repo's `post-rebase-fix` and `pre-merge-verify` land hooks that `ff-merge-to-main` runs through `pg-git-lander land` (`pg-hooks run pre-land` over the branch diff and the eval-only `pre-land-eval`, a separate gate that is not a full flake check; ruling 2026-10-23; the old per-clone `pgii-integrate-branch.preLandEval` key is retired) — an accepted interim risk; if it lets problems through, that is the signal to bring CI back. You MAY — and SHOULD when the change touched shared infrastructure (a builder, `flake.nix` wiring, a shared library) — build the targeted checks relevant to your change in the background, e.g. `nix build --no-link .#checks.aarch64-darwin.<name> -L`.

## File Locations

- **Darwin Config**: `darwin/` directory
- **Home Manager Config**: `home/` directory
- **Program Modules**: `home/programs/<program-name>/default.nix`
- **Documentation**:
  - `README.md` - Main documentation
  - `CLAUDE.md` - This file

---

## pg-router Development Rules

- **pg-pr is retired and removed** (operator ruling, Phillip, 2026-10-21: "pg-pr is dead"; removal
  beads `pg2-v8545`, `pg2-k9vmd`, `pg2-ijsep`; earlier freeze ruling 2026-10-03, verbatim: "no further
  changes are to be made to pg-pr, it is going away. we shoudl consider if the functionality
  should be added to pg-connector or pg-desk. if neither, the we should probably drop the
  bead."): the package, home module and plugin no longer exist. An agent MUST NOT reintroduce
  them. New functionality MUST be evaluated for pg-connector or pg-desk, and the bead MUST be
  dropped if it fits neither. The registry file pg-connector reads still lives at the historical
  path `$XDG_CONFIG_HOME/pg-pr/config.yaml` (env override `$PG_PR_CONFIG`); that name is a
  deployed contract owned by the pg-connector module, not a sign that pg-pr is present.
- **Behavior docs are the source of truth** (working principle, user 2026-07-09): changes to the
  pg-router system MUST flow through its living docs first (`packages/pg-router/docs/behavior`,
  `packages/pg-router-handlers/docs/behavior`, and the source adapters' sets under
  `packages/pg-router-source-*/docs/behavior`), then derive throwaway spec → design → plan →
  code. The docs are product-level and timeless (stories, journeys, invariants in RFC 2119
  language); code paths and tool internals stay out of the narrative. When review/workflow
  behavior changes, the relevant behavior doc in those sets MUST be edited in the SAME change.
  `docs/pr-review-flow.md` is a historical implementation reference (it describes the retired
  `pg-pr` code) — the behavior doc wins on disagreement.
- **Enrichment is compute-only** (user directive, 2026-06-24): PR enrichment
  (kind/languages/size/urgency) MUST be computed deterministically with NO LLMs; libraries are
  fine, perfection is not required. Any sub-signal genuinely requiring an LLM MUST be deferred to
  a separate LLM-gated bead, never implemented with an LLM. The same rule applies to diff-review's
  reviewer-picking inputs.
- **pg-router config testing trap**: a config.toml declaring `[[query]]` but NO `[[role]]` makes
  pg-router log "config present but defines no [[role]]; using built-in roles" and fall back to the
  BUILT-IN query set — your queries are silently discarded, so a smoke test can exit 0 having
  never evaluated the source type under test (hit 2026-08-13, `pg2-lmyts`). A test config MUST
  declare at least one role. Reliable recipe: `pg-router config --print-defaults > cfg.toml`, then
  retype ONE existing query to the type under test. A hand-rolled ccpool role names the ccpool adapter as
  its `handler` and carries a `[role.config.ccpool]` table with `actor` AND `promptBody` (or
  `skillMD`) AND `completion` AND `onFailure` AND `onDispatchFail` (enums: `completion` =
  close-only|close-or-handback|close-or-triage|close-or-split-triage|close-or-release; the failure
  fields: `onFailure` = unclaim|escalate|support-request (`add-human` was removed; the loader rejects it), `onDispatchFail` = unclaim|leave; `escalate` adds the `escalated` label, never `human`, and on a dead session writes a findings comment and releases the claim in one update). `pg-router doctor` calls the adapter's real `validate`, so run it on
  the hand-rolled config.
  To prove the backing-command check actually RAN, run the same config against the unwrapped
  binary `bin/.pg-router-wrapped` under `env -i PATH=/usr/bin:/bin` — it must exit 7 with
  `backing command "<cmd>" cannot be invoked`; without that negative control, an exit 0 through
  the nix wrapper is vacuous (the wrapper injects the tools onto PATH).

- **A role's whole invocation is in `config.toml`**, under its `[[role]]` table: `handler` (an absolute
  path to `pg-router-handler-ccpool` or `pg-router-handler-command`), the role's own `[role.config]`
  table and the `survives_shutdown` key. `pg-router config --show --json` prints it, so reading
  `config.toml`/`config --show` is enough; no per-role file is rendered. The role is declared once:
  the handler module's `phillipgreenii.programs.pg-router-ccpool-handler.roles.<name>` (its
  `handler`, `ccpool`/`command` settings, `sessionEnv`, `spec`) joins, by name, the
  pg-router module's `phillipgreenii.programs.pg-router.roles.<name>` (`binds`, `enabled`, and what
  the join fills in: `handler`, `config`, `survivesShutdown`). The adapter's own `validate` runs over
  the rendered config during the build (`roleValidation`), and `pg-router doctor` runs it again.

- **`nix build`/`nix flake check` passing proves the config EVALUATES, not that a wired
  dispatch produces its intended effect when actually triggered** (verified 2026-09-23,
  `pg2-93e5s`/`pg2-cjwfu`: a landed, evaluating, flake-check-clean role wiring passed `run` with
  zero of its three required flags, so every scheduled tick silently exited 3 — "total failure,
  writes nothing" — with no crash, no alert, and nothing to grep for; two real production ticks
  fired before anyone noticed). A NEW or CHANGED `[[query]]`/`[[role]]` pair, or a new/changed
  ccpool-handler role, MUST be exercised live at least once — `pg-router run-query`/`run-role`
  against a forced/realistic input, checked for an actual non-trivial OUTCOME, not just exit 0 —
  as part of THAT change's OWN validation, before it is considered done. Do not defer this to a
  separate, later review/smoke-test step: the gap between a silently-broken wiring landing and a
  deferred check catching it is exactly the window it runs live, unnoticed, in production.

## Claude Code Rule / Skill / Plugin Delivery

Verified against Claude Code 2.1.186:

- A plugin-root CLAUDE.md is NOT loaded (inert). A skill's BODY loads on-invoke; only its
  name+description are always-on.
- User/project CLAUDE.md (memory) IS loaded in `claude -p` headless mode (verified empirically).
  There is NO reliable interactive-vs-headless signal for hooks — do not assume a hook can scope
  rules to interactive-only.
- CONVENTION: always-on rules live in `home/programs/agent-rules/pgii-agent-rules.md` (delivered
  to `~/.claude/CLAUDE.md` via home.file); skills/plugins ship via the nix-managed marketplace.
  Rules CANNOT ride in a plugin, so "plugin owns its rules" is impossible.
- TRIPWIRE PATTERN (tc-ql0o Stage C, `claude-marketplace/beads-lifecycle`, 2026-08-26): a rule
  pack whose violation window has an OBSERVABLE in-session trigger (a `bd` verb, a
  park/release/accept action, a label mutation) MAY move its full body into a skill, provided
  `pgii-agent-rules.md` keeps a short MUST-invoke stub naming the skill and the trigger. A pack
  with NO such trigger (a bare prohibition, a conversation-time ruling) MUST stay always-on in
  `pgii-agent-rules.md` itself — the tripwire pattern does not relax that.
- PATH-SCOPED RULE PATTERN (tc-ql0o Stage D, 2026-08-26): file-keyed detail whose violation
  window is scoped to a file FAMILY (not a `bd`/git verb) MAY move into `.claude/rules/*.md` with
  `paths:` frontmatter instead — a repo-level example is this repo's own
  `package-versioning.md`/`markdown-conventions.md`; the user-level
  analogue (delivered by `home/programs/agent-rules`) is `nix-how-to.md`/`code-file-standards.md`
  under `~/.claude/rules/`. `paths:` (NOT `applies-to:`) is the recognized scoping key — confirmed
  empirically against deployed Claude Code 2.1.233 (tc-ql0o Stage B.1 spike): a rule scoped with
  `paths:` is absent at session start and injected only on a matching Read; an UNRECOGNIZED key
  like `applies-to:` is silently ignored, so the rule fails OPEN (always-loads) rather than
  erroring. That is why `workspace/.claude/rules/beads-remote-server.md` deliberately keeps
  `applies-to:` — it is meant to always-load regardless of which file is being read — rather than
  being "corrected" to `paths:`, which would newly scope it down to `.beads/**/*` reads only. A
  gate obligation that triggers on a REPO PROPERTY rather than a file read (pre-commit hooks
  exist; `flake.nix` exists) cannot be carried by a path-rule and MUST stay in the always-on core
  (the `pg2-3nb2t` class: a Go edit in a flake repo never reads a `.nix` file).
- Plugin `bin/` dirs put executables on the Bash-tool PATH only (not login shells),
  auto-discovered with no manifest entry — BUT the marketplace directory-source cache copy SKIPS
  symlinks pointing outside the plugin dir, so a `/nix/store` symlink would be silently dropped.
  The established pattern instead (bead `pg2-sikj3`): the plugin's skill/hook invokes a BARE
  command, and the binary rides `home.packages` co-gated on `claude.enable` (precedent:
  claude-extended-tool-approver). No workspace plugin uses `bin/`.
- **Default-Enabled Plugin ⇒ Default-Enabled Binary invariant** (observed broken 2026-10-05):
  a plugin's `defaultEnabled: true` in its `.claude-plugin/plugin.json`
  registers it — via `homeModules.default`'s unconditional `marketplaces.nixProvided` plus
  `home/programs/claude-marketplaces/default.nix`'s `enabledPlugins` resolution — on EVERY
  consumer that enables `phillipgreenii.programs.claude-code`, independent of the binary-installing
  program module's OWN `enable` option, which defaults to `false` (`lib.mkEnableOption`'s own
  default). Plugin registration and `home.packages` binary installation are therefore TWO
  SEPARATE axes that can drift silently: the plugin's hooks fire on every `claude-code` consumer,
  but the bare command they invoke is only on PATH where a human remembered to ALSO flip the
  matching program's `enable` flag. A default-enabled plugin whose `Stop` hook fired with the
  binary absent produced a silent per-turn "command not found" error on a machine that never set
  this flag (2026-10-05); `claude-extended-tool-approver` is exposed by the identical mechanism
  but does not break only because its consuming machine's config explicitly sets the flag — see
  the next bullet for that pattern.
- **The required fix shape is per-consumer, not per-module.** This repo's own binary-install
  gating (`home.packages` co-gated on `claude-code.enable && cfg.enable`, previous bullet) is
  already correct and is NOT what drifts — the gap is always in the CONSUMING machine/account
  config, which MUST explicitly enable the matching program wherever it enables `claude-code`.
  The precedent for doing this correctly is the `cetaCutover` block in `homelab`'s
  `infrastructure/machines/monorepod/home-module.nix` (the `claude-extended-tool-approver`
  cutover): one named, commented `let`-bound module — `enable = true;` plus any required config —
  imported into every consuming account, with a rollback note. A machine/account enabling
  `claude-code` for a plugin with `defaultEnabled: true` whose hooks/skills invoke a bare PATH
  command MUST add (or verify it already has) an equivalent named cutover block for that plugin's
  program, not a bare, uncommented `phillipgreenii.programs.<x>.enable = true`.
- **Fail-closed `requires`** (bead `tc-u7kqs`, epic `tc-ys2l8`): a plugin's plugin.json `requires`
  lists feature ids (`phillipgreenii.programs.<f>`) whose binaries it needs, and `uses` the soft
  ones; the marketplace builder exports both in passthru. `home/programs/claude-marketplaces`
  enables a plugin only when EVERY required feature is on (read as
  `config.phillipgreenii.programs.<f>.enable or false`, so an undeclared feature reads off) AND
  (override or `defaultEnabled`); an override cannot enable a plugin whose required feature is off.
  Effect on a machine that does not enable the feature (for example cb00): the pb, beads family,
  pg-ccaudit and ceta plugins turn off, as do plan-decompose and session-wrapup (both
  `requires` `beads`, tc-5urm4; they have no beads-free mode). A machine SHOULD enable the agent-support bundle
  (`phillipgreenii.bundles.agent-support.enable`) or the leaf capability; explicit feature enables
  (the `cetaCutover`-style block) are for features no bundle covers. Opt-out and cascade rules:
  veto beads with `phillipgreenii.capabilities.beads.enable = false` or
  `phillipgreenii.programs.beads.enable = false` (an explicit setting beats the bundle's
  `mkDefault`); either also turns off the pb plugin and pgd's beads component, and
  `claude-code.marketplaces.overrides` cannot turn those back on; turn off one plugin only with
  `claude-code.marketplaces.overrides."<plugin>" = false`. On a new machine beads stays off unless
  it is enabled. `test-bundle-beads-switch` covers the switch, the chain and the veto.
  Every command in the check's `binaryOwners` has a real owning feature; no owner `-` remains, so there is no
  documented exception. `pn`, `pg-hooks` and `pg-go-mutate` are owned by features declared in nix-repo-base
  (listed as `externalFeatures` in the check, exempt from the `home/programs/<f>` file requirement).
  The `pg-go-mutate` plugin `requires` `pg-go-mutate` (`test-pg-go-mutate-switch` covers the on/off and override
  cases); `pn`, `pg-hooks` and `pg-repo-runner` are `uses` only, because plugins mention them in prose and no
  hook or lspServer calls them. Nothing here turns `pg-go-mutate` on: a machine enables
  `phillipgreenii.programs.pg-go-mutate.enable` itself, or the plugin stays off. The `pn-workspace` capability is
  a plain `mkCapability` leaf for the `pn` feature.
- **bash-lsp requires `bash-language-server`.** `phillipgreenii.programs.bash-language-server.enable`
  (`home/programs/bash-language-server`, default `claude-code.enable`) installs the package, and the
  `bash-lsp` plugin `requires` it, so the plugin is never on while its binary is missing. Veto with
  `phillipgreenii.programs.bash-language-server.enable = false`, which also turns the plugin off. The
  nix-personal neovim `shell` language flag installs the same package into neovim's own wrapper only (not
  onto PATH); the two sources are independent. `test-bash-lsp-switch` covers the switch.
- **Worktree tools: one toggle, plugins require the exact tool.** `phillipgreenii.programs.worktree-tools.enable`
  (`home/programs/worktree-tools`, default `claude-code.enable`) turns on `wtnew`, `wtdone` and `wtaudit`
  at `lib.mkDefault true`; the `worktree-tools` capability leaf sets only that toggle. Opt out with
  `phillipgreenii.programs.worktree-tools.enable = false`, or set one tool's own flag
  (`programs.wtdone.enable = false`) to turn off just that tool. Plugins require the exact tool they
  call, not the toggle: `wtdone` for `pb`, `integrate-branch` and `session-wrapup`, and (in
  `phillipg-nix-repo-base`) `wtdone` and `wtaudit` for `pn-workspace-rules`. So turning a tool or the
  toggle off also turns off every plugin that requires it, and `wtaudit.enable = false` disables the
  WHOLE `pn-workspace-rules` plugin, not just `audit-worktrees`. The three tools are "hard" owners in
  `test-claude-plugin-binary-default-parity`: markdown that mentions one needs it in `requires`
  (`uses` is not enough). `test-worktree-tools-switch` covers the toggle, the leaf, the cascade and the bundle.
- **Mechanical check** (beads `tc-mxc0v`, `tc-u7kqs`): `checks.<system>.test-claude-plugin-binary-default-parity`
  in `flake.nix` fails when a plugin's hooks.json or `lspServers` invokes a bare command that is
  not in the closed `binaryOwners` list, when an owned command's feature is not in `requires`,
  when skill/command/agent markdown (a HEURISTIC word match) mentions an owned binary whose
  feature is in neither `requires` nor `uses`, or when a `requires` feature has no
  `home/programs/<f>/default.nix`. A new bare-command plugin MUST add its command to
  `binaryOwners` and annotate `requires`. The check carries its own negative fixtures. It cannot
  prove a consumer machine enabled the program: after `pn workspace apply`, still run
  `which <bare-command>`.

---

## Architecture Decision Records

ADRs live in `docs/adr/` (`index.md` lists them). Read relevant ADRs before changing the area they
cover; see `docs/adr/0000-use-architecture-decision-records.md` for the process.

### Citation conventions

Rules for writing a citation into code, comments, or docs in this repo (RFC 2119):

1. **A citation MUST name its owning repo unless the target is in this repo's `docs/adr/`.**
   ADR numbers are per-repo and they **COLLIDE across this pn-workspace**, so a bare `ADR-NNNN`
   written here is not a unique reference. Live examples of the same number meaning two different
   decisions:

   | Number | `phillipgreenii-nix-personal`                            | `<work-deployment-repo>`                                   |
   | ------ | -------------------------------------------------------- | ---------------------------------------------------------- |
   | `0047` | phillipgreenii option namespace and platform conventions | Preserve-by-default merge policy for `settings.local.json` |
   | `0049` | launchd stable-path indirection                          | `nix`: enforce `pn-workspace.toml` keys                    |

   This repo's own series grows over time (check `docs/adr/index.md` for the current tail), so
   whether a bare number resolves locally or collides cross-repo can FLIP as ADRs land — never
   reason from a remembered tail. Write `` `phillipgreenii-nix-personal` ADR 0047 `` (the
   style already used for `` `phillipg-nix-repo-base` ADR 0008 `` above), never a bare `ADR-0047`.

2. **A citation MUST name the target section by its PROSE heading, never by a section number or a
   section sign (`§`).** Write `ADR 0038's Context`, not `ADR 0038 §7`. Heading names survive
   edits; section numbers renumber silently.

3. **Code MUST NOT cite the ephemeral design specs under the pn-workspace root's
   `docs/superpowers/specs/`.** Those files are in **no repository**, are extraction sources used
   once and then abandoned, and are slated for deletion — so every reference to them is guaranteed
   to dangle. State the rule in the code itself, or cite a durable in-repo ADR.

Rule 3 is enforced **mechanically over the ccpool surface and the pg-connector module** (beads
`pg2-oxrha`, `pg2-qkk8n`, `pg2-hidkm`, collapsed into one hook by `pg2-2yayms`), which together
ban the section sign outright, by ONE pre-commit hook, `section-sign-citations`
(`scripts/check-section-sign-citations.sh`, regression guard `tests/section-sign-citations.bats`).
It runs at commit and under `pg-hooks run pre-land`, over `packages/ccpool/**`,
`home/programs/ccpool/`, `darwin/modules/ccpool/`, `nixos/modules/ccpool/` and
`packages/pg-connector/**` (every tracked file type, tests included, except `.db`, `.out` and
`.test`). The guarded scope is ONE table (`SURFACES`) in that script, with its liveness canaries
(a minimum file count and a required `default.nix` per surface, so an empty or mis-scoped scan
fails loudly): a new surface MUST be added as a row there. The hook only runs once the hook
bundle has been rebuilt (`nix run .#install-pre-commit-hooks`) after the hook was added or
changed.

The guarded scope is **deliberately those surfaces, not the repo**: repo-wide the section sign
appears 534 times across 146 files (ADR prose, historical `docs/superpowers/plans/`, other
packages' own in-repo citations), nearly all of it legitimate, so a repo-wide ban would need an
allowlist longer than the rule. Everywhere else rules 1-3 are convention, not a test.

---

## Go Daemons

The workspace-wide convention for Go daemons (the opt-in pprof endpoint standard) lives in
`docs/go-daemons.md` in `phillipg-nix-repo-base`. Read it before adding or changing a Go daemon in
this repo. Its operator runbook is `docs/go-daemon-profiling-runbook.md` in the same repo, and the
decision record is `docs/adr/0034-opt-in-pprof-endpoint-for-go-daemons.md` there.

The metrics (scrape) path rule, enforced here by the `pg-go-vet` hook and the `<module>-golangci` checks, is under "Metrics path requirements" in that same `docs/go-daemons.md`.

---

## Markdown Authoring Conventions

Full contract (the prettier-safe backtick-wrapping convention) moved to the
`.claude/rules/markdown-conventions.md` path-rule (tc-ql0o Stage D, 2026-08-26) — it rides in only
while editing a `*.md` file.

---

## Pre-commit Hook Installation

The hook definitions live in `hooks.nix` (a flake-parts module imported by `flake.nix`), with the helpers shared with the bats checks in `nix/hook-helpers.nix`. The bundle's staleness stamp hashes `flake.lock`, `hooks.nix` and the `stampPaths` listed there, NOT `flake.nix`, so every setting that changes what the hooks do MUST live in `hooks.nix` or in a `stampPaths` file (this includes the treefmt settings the bundle's treefmt fixer reads): a hook-affecting setting left in `flake.nix` changes the hooks without staling the bundle. When you modify the pre-commit hook configuration, you must re-install the hooks so the generated hook configuration is refreshed:

```bash
nix run .#install-pre-commit-hooks
```

Run this before committing to ensure the new/changed hooks are active. It builds a freshly rooted bundle generation under `<git-common-dir>/pg-hooks/` and writes nothing into the working tree. `state=stale` means the flake's hook inputs changed since the bundle was built. A rebuild is a nix build, so run it through `bgrun` and wait for it with `bgwait NAME --timeout 540` (Bash `timeout: 600000`; never poll with repeated `bgcheck`). Reference: `docs/hooks.md` in `phillipg-nix-repo-base`.
