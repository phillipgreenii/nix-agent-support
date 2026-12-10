# Automatic Matrix Conduit and Hermes first-run init

Status: plan for operator review. Nothing in this document is implemented. Dated 2026-12-10.

## 1. Problem

After `pn workspace apply` deploys the local Matrix homeserver (Conduit) and the Hermes gateway,
three operator-run commands finish the setup, and nothing runs or reminds the operator to run them:

| Command                      | What it does                                                                                                                                                                 | Needs a person?                           |
| ---------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------- |
| `matrix-conduit-init`        | Registers `<admin>` (first, so server admin), `hermes`, `noone`. The admin password is printed once, never stored. The other passwords go to 0600 files.                     | Only to learn the admin password          |
| `hermes-matrix-init`         | Runs `matrix-conduit-init`, then writes the bot access-token, device-id and home-room files, creates `#hermes`, invites the operator and third member, restarts the gateway. | No                                        |
| `hermes-dashboard-init-auth` | Prompts twice for the dashboard password, writes the scrypt hash and session-secret files, never overwrites.                                                                 | Only because the password is human-chosen |

Observed 2026-12-10: Conduit was running with no accounts (its availability check reported the
admin username as available), so the operator could not log in and Hermes had no room.
`hermes-matrix-init --status` was never part of any check. The Hermes README documents the step
("Bootstrap, token rotation and the operator's Element steps"); nothing enforces it.

## 2. Verified facts (read in this worktree)

- `home/programs/matrix-conduit/matrix-conduit-init.sh`: registration is two-step with a
  registration token that exists only while the script runs; a leftover token or emergency-password
  file from a killed run is deleted at the next start and Conduit restarted. `--reset <user>` uses
  the `@conduit` emergency login and the admin room to reset a password, redacts the command and
  reply events, and prints the admin's new password once (it writes a file for non-admin users).
  The wrapper in `default.nix` bakes homeserver, server name, users, config dir and launchd label.
- `home/programs/hermes/hermes-matrix-init.sh`: runs `matrix-conduit-init` first, keeps the token
  while `whoami` accepts it with the same device, creates the room only when the alias is 404,
  restarts the gateway only when a derived file changed. `--status` is read-only, prints no values,
  and always exits 0. It does NOT check that the three accounts exist, which is exactly the
  2026-12-10 failure.
- `home/programs/hermes/gateway-start.sh`: with a missing token, device or room file it logs one
  line and starts the gateway WITHOUT Matrix; with missing dashboard files it logs one line and
  starts with a random per-start session token. So an unfinished init degrades silently.
- `home/programs/hermes/dashboard_auth_init.py`: refuses to overwrite; supports `--password-stdin`.
- `default.nix` of both modules register HM-scoped launchd agents through
  `phillipgreenii.programs.launchdServices.userAgents.<name>` with `runAtLoad`, `keepAlive`,
  `serviceConfig` (free-form launchd keys) and `manageLogs.files`. Hermes already has
  `home.activation.hermesHome`.
- `hermes-matrix-alerts.yaml` already has `hermes-matrix-platform-down` (metric
  `hermes_platform_up`) and `hermes-matrix-sync-stopped` (Loki, the adapter's auth-error line).
  Per `CLAUDE.md`, a rule uid becomes a bead only when also registered with `pg-router-probe` in the
  private deployment repo.
- The Hermes deny list blocks `matrix-conduit-init` and `hermes-matrix-init` as whole commands so
  the bot cannot reset the operator's password. A launchd job is not a Hermes tool call, so the deny
  list does not apply to it, but the job MUST NOT be invocable by Hermes (no new world-readable
  trigger, no Hermes-writable input).
- Constraint (workspace policy): agent sessions never run `pn workspace apply` or `update`, and
  never run an init command on their own initiative. This plan therefore avoids depending on apply
  as the trigger.

## 3. Recommendation in one paragraph

Run the init from a new HM-scoped launchd reconcile agent (RunAtLoad plus a 5 minute StartInterval)
that first does a cheap read-only health check and acts only when the check fails. Make the whole
Matrix half unattended by having the unattended run register the admin account with a generated
password that is immediately discarded (never printed, never stored), and give the operator the
login password on demand through the existing `matrix-conduit-init --reset <admin>`. That keeps the
"never stored" decision intact, removes the one-time capture race, and leaves exactly one human step
(running `--reset` when the operator first wants to log in), which is surfaced by a macOS
notification and a Grafana alert. Keep the dashboard password human-chosen and interactive, and
surface the pending prompt the same way. Detect any half-done state with a new machine-readable
`hermes-matrix-init --check` run by the same agent, whose failure is logged as a single stable line
that a new Grafana rule alerts on.

## 4. Question 1: which steps can be automated, and the admin password

Automatable without a person: account registration for `hermes` and `noone` (already file-based),
the bot token, device id, room creation, invites, third-member join, gateway restart. The only
person-bound item is the operator's knowledge of the admin password.

| Option                                                                 | Security trade-off against "printed once, never stored"                                                                                                                                                                                                                                                                  | Verdict             |
| ---------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ------------------- |
| (a1) Store the generated admin password in a 0600 file                 | Breaks the decision: a long-lived plaintext of the server admin's password on disk, readable by every process of the user, including Hermes (its sandbox does not exclude the config dir today). Defeats the deny-list rationale.                                                                                        | Rejected            |
| (a2) Store it in the macOS keychain                                    | Better than a file (ACL, not plaintext on disk) but still a stored copy; a non-interactive launchd job writing it needs a keychain ACL and a prompt-free item, and any same-user process can run `security find-generic-password`. Adds macOS-only code and an item that survives a Conduit DB rebuild stale.            | Rejected            |
| (b) Keep print-once, make the step an explicit surfaced prompt         | Keeps the decision, but an unattended run has nowhere safe to print: a launchd log is ingested by Loki and kept on disk, so printing there IS storing. Requires the operator to be at a terminal at the moment of first registration.                                                                                    | Rejected as primary |
| (c) Register unattended with a discarded password; `--reset` on demand | Keeps "never stored" exactly: no copy exists anywhere, and the only way to get a login password is an operator-run command that prints it once. Costs one operator command the first time they want to log in. `--reset` already exists, redacts its own events, and the emergency password file lives only for the run. | **Recommended**     |

Design of (c): add `--unattended` to `matrix-conduit-init`. Unattended means: the admin account is
registered with a generated password that is never printed or written (`pw=""` straight after
`register`), no other output change, and the script refuses to run on a TTY-less `--reset`
(an ADMIN reset prints a password, so it MUST fail when stdout is not a TTY unless `--allow-non-tty`
is given; a non-admin reset writes a 0600 file, prints nothing and has no TTY check). `hermes-matrix-init` passes `--unattended`
through when it is itself given `--unattended`.

Residual risk, stated plainly: between unattended registration and the operator's first `--reset`,
the admin account exists with a password nobody knows, which is strictly safer than a known one.
A later `--reset` rotates it, so no secret from the unattended run can ever be used. The operator
action is therefore recoverable at any time, which is why "forgot to capture it" stops being a
failure mode.

## 5. Question 2: what triggers automation

| Trigger                                           | Failure modes                                                                                                                                                                                                                                                                                                                                                                                                                                                                        | Verdict         |
| ------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | --------------- |
| Home-manager activation step                      | Conduit is not yet running (agents load after activation); activation would block on `wait_ready` or fail the whole apply; it would restart Conduit and the gateway mid-activation; runs only at apply, so a later DB rebuild or token loss is never repaired.                                                                                                                                                                                                                       | Rejected        |
| Hook in `pn workspace apply`                      | Lives outside this repo (pn tooling) and only fires at apply; agents cannot run apply to test it; does not heal drift.                                                                                                                                                                                                                                                                                                                                                               | Rejected        |
| The gateway's own start wrapper                   | Circular (init restarts the gateway; the wrapper would restart itself); puts Conduit admin flows inside the process that holds the bot token; widens what Hermes-adjacent code can do.                                                                                                                                                                                                                                                                                               | Rejected        |
| **launchd reconcile agent, RunAtLoad + interval** | Conduit not up yet: the agent retries on the next tick and the check reports "homeserver not answering", which is not an alert until a grace period passes. Restart races: a lock plus "check first, act only when unhealthy" means a healthy system never restarts anything. Idempotence on every tick: the check is read-only and cheap. User context: an HM user agent runs in the operator's own `gui/<uid>` domain, the same one that `launchctl kickstart -k` already targets. | **Recommended** |

Agent shape (new unit, in the hermes module, gated on `matrix.enable`):

- label `<label-prefix>.hermes-matrix-reconcile`, `runAtLoad = true`, `serviceConfig.StartInterval = 300`
  (not `keepAlive`: it is a periodic one-shot; launchd skips a tick while a run is alive),
  `ThrottleInterval` default, stdout and stderr to `${logDir}/matrix-reconcile.log`, registered in
  `manageLogs.files`.
- Script `hermes-matrix-reconcile.sh`: take a lock (`mkdir "$stateDir/reconcile.lock"`, stale after
  15 minutes by mtime; macOS has no `flock`), run `hermes-matrix-init --check`; exit 0 on healthy
  (nothing is logged for a healthy tick, so the log stays quiet); on
  "homeserver not answering" exit 0 without acting (Conduit is launchd's job; an alert covers a
  long outage); on any other failure run `hermes-matrix-init --unattended`, then re-run `--check`
  and write the state file and the stable log line (section 7).
- Backoff: after 3 consecutive failed `--unattended` runs the agent attempts at most once per hour
  (time-based, never a permanent stop, so a slow Conduit restart or a sleep and wake heals itself)
  while still logging `INCOMPLETE` on EVERY tick; a successful `--check` resets the counter. Exit
  mapping: only `--check` exit 3 acts; exit 0 does nothing; exit 4, 1 or any unknown code does
  nothing, so a flapping Conduit never triggers restarts.
- It runs the SAME wrapper binaries that the operator would, so there is one code path.

## 6. Question 3: detection of a missing or partial init

New `hermes-matrix-init --check` (read-only, no values printed, machine-readable exit codes):

| Exit | Meaning                                                                                                                                                                                                                               |
| ---- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 0    | Healthy: every configured account exists, three derived files present and the token is accepted by `whoami` with the recorded device, alias resolves, operator, bot and third joined or invited.                                      |
| 3    | Incomplete; one `reason=` line per cause on stdout (`account-missing:<name>`, `password-file-missing:<name>`, `token-invalid`, `derived-file-missing:<name>`, `room-missing`, `member-missing:<name>`, `leftover-registration-file`). |
| 4    | Homeserver not answering (not an init defect).                                                                                                                                                                                        |

`--status` keeps its human output and gains the account-exists lines it lacks today; `--check`
shares the same functions so the two cannot disagree.

Surfacing, in order of reliability:

1. Log line. The reconcile agent writes one line on EVERY tick while unhealthy:
   `hermes-matrix-reconcile: INCOMPLETE reasons=<comma list> since=<timestamp>`, and one
   `hermes-matrix-reconcile: OK` line on the transition back to healthy (nothing per healthy tick).
   The log is registered as a raw log source by adding an entry to the HM option
   `hermes.observability.logSources` in `home/programs/hermes/default.nix`, next to the existing
   `errors.log` and `agent.log` sources (`darwin/modules/hermes` only maps that option).
2. Grafana rule `hermes-matrix-init-incomplete` (Loki, in `hermes-matrix-alerts.yaml`): fires when
   an INCOMPLETE line is present in a window of 3 intervals (15 minutes, longer than the interval so
   a persisting state keeps the rule firing) whose `since` is older than a 15 minute grace period
   (so a cold boot does not alert). An alternative with the same effect is a gauge exported like
   `hermes_platform_up`; the plan picks the log line because the agent has no OTLP exporter. Severity warning; it has a `description`
   that names the exact recovery command. The existing `hermes-matrix-platform-down` rule stays as
   the downstream signal. Test: promtool plus logcli fixtures like the existing rules.
3. Probe registration. The new uid MUST be registered with `pg-router-probe` in the private
   deployment repo or it never becomes a bead (`CLAUDE.md`). That change is outside this repo and is
   a work packet of its own (section 12), filed against that repo.
4. macOS notification. When the state first becomes INCOMPLETE, or the admin-login or dashboard
   prompt is pending (section 8), the agent posts a user notification at most once per 24 hours per
   reason. The mechanism is the repo's existing notifier if `home/programs/hermes/notify.sh`
   fits a non-Hermes caller (to verify at implementation); otherwise `osascript -e 'display
notification'`. The notification text is fixed and carries no secret.
5. SwiftBar: out of scope for the first cut; the log line and state file make a later plugin
   trivial. Listed as an open question only if the operator wants it.

## 7. State file

`$XDG_STATE_HOME/hermes-matrix-reconcile/state.json` (0600): `status`, `reasons`, `since`,
`failures`, `operator_login_pending` (bool), `dashboard_pending` (bool). It holds no secret. A
future SwiftBar plugin or `--status` reads it; the alert does not depend on it.

`operator_login_pending` is set when the unattended run registered the admin and cleared by a
successful `matrix-conduit-init --reset <operator>` (the script touches a `operator-login-issued`
marker next to the config dir on a completed admin reset; the marker holds no value). It is not
auto-cleared by time.

## 8. Question 4: the dashboard password

`hermes-dashboard-init-auth` is the one step where a human-chosen password is the point: nothing else
depends on it, and the gateway already degrades safely without it (one log line, a random session
token). Options:

| Option                                                               | Trade-off                                                                                                                                                                       | Verdict                           |
| -------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------- |
| Generate like the bot's, discard, give a `--rotate` that prints once | Fully unattended; same on-demand pattern as the admin; but the dashboard is then locked until the operator rotates, and a generated random password is hard to type on a phone. | Alternative (see open question 2) |
| Keep it interactive, make the pending prompt impossible to miss      | One person step, once, of the operator's choice; nothing blocks on it.                                                                                                          | **Recommended**                   |
| Store a plaintext password for later                                 | Same objection as (a1).                                                                                                                                                         | Rejected                          |

Surfacing the pending prompt: the reconcile agent also checks the two dashboard credential files
(through a new `hermes-dashboard-init-auth --check`, exit 0 present, 3 missing) when
`dashboard.enable` is set; missing sets `dashboard_pending`, emits
`hermes-matrix-reconcile: DASHBOARD-PENDING`, and posts the once-a-day notification that names the
exact command. A low severity rule `hermes-dashboard-password-pending` fires after 24 hours. No
automatic prompt is attempted from launchd (no TTY). The reconcile agent MUST NOT ever run the
interactive command.

## 9. Question 5: behaviour on the three lifecycle cases

| Case                                         | What happens with the plan                                                                                                                                                                                                                                                                                                                                                          |
| -------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Fresh machine, fresh deploy                  | Apply installs both agents. Reconcile's first tick finds Conduit up (or retries), `--check` reports `account-missing:*`, `--unattended` registers all three (admin password discarded), mints the bot token, creates `#hermes`, invites, restarts the gateway. Operator gets one notification: run `--reset` to get the login password, then the Element steps (unchanged).         |
| Rebuilt or wiped Conduit database            | `--check` reports accounts missing plus `token-invalid`. `--unattended` re-registers; the bot's and third's password files exist from before so register reuses them (the script already does); the admin gets a new discarded password and `operator_login_pending` is set again. Derived files are rewritten, gateway restarted. History is lost (no backup, as the README says). |
| Rotated bot token (file deleted, or revoked) | `--check` reports `derived-file-missing:access-token` or `token-invalid`; `--unattended` logs in as the bot, rewrites both files, deletes other devices, restarts the gateway. No operator step. The existing `hermes-matrix-sync-stopped` alert still covers a token revoked while the gateway runs, and a revoked token is now healed within one tick plus the gateway restart.   |
| Operator reset the admin password manually   | Marker `operator-login-issued` set, `operator_login_pending` cleared, nothing else changes.                                                                                                                                                                                                                                                                                         |
| Registration files left by a killed run      | `--check` reports `leftover-registration-file`; the existing start-of-run cleanup deletes them and restarts Conduit.                                                                                                                                                                                                                                                                |

## 10. Failure-mode table

| Failure                                                 | Detection                                      | Behaviour                                                                                                                                              |
| ------------------------------------------------------- | ---------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Conduit down at agent load                              | `--check` exit 4                               | Do nothing, retry next tick; the reconcile agent logs nothing here (no absence rule is defined); a long outage is owned by the existing Conduit alerts |
| Two reconcile runs overlap (operator runs init by hand) | mkdir lock; init scripts' own leftover cleanup | The agent skips the tick; one lock, owned by the outermost entry only (section 17 item 2)                                                              |
| `--unattended` fails repeatedly                         | failure counter                                | After 3 failures retry at most once per hour (never a permanent stop), log INCOMPLETE every tick, alert fires                                          |
| Init restarts Conduit while the gateway is syncing      | n/a                                            | Existing behaviour; gateway reconnects. Reconcile only acts when unhealthy, so steady state restarts nothing                                           |
| Secret reaches a log                                    | argv test, log-grep test                       | `--unattended` prints no password; test asserts the log of a full run contains no password-like string from the run                                    |
| Hermes triggers the job                                 | deny list plus no new Hermes-visible trigger   | The agent takes no input from files Hermes can write; its binaries stay on the deny list                                                               |
| Keychain or sandbox differences                         | none used                                      | No keychain; nothing runs as another user                                                                                                              |
| Alert fires without a bead                              | probe registration                             | Section 12 packet in the deployment repo                                                                                                               |

## 11. Secret-handling analysis

- Admin password: generated, passed to Conduit on curl stdin as today, discarded in the same
  statement block; never printed or written in unattended mode. Interactive first-run (an operator
  running `matrix-conduit-init` by hand) keeps the print-once behaviour unchanged.
- New files: state file and markers hold no secret and are 0600 in a 0700 directory.
- Nothing new in argv, the nix store or the repository. `--unattended` adds a flag, not a value.
- The log MUST NOT contain the reset reply: `--reset` is not run unattended.
- The reconcile agent runs as the operator's user; the secrets it touches (bot password file, token)
  are the same ones `hermes-matrix-init` already reads when the operator runs it.
- The "never stored" decision and the deny-list rationale are preserved; the change is that an
  unattended run is allowed to register the admin with a password no one will ever see.

## 12. Module and script changes (exact)

Files in this repo, all under `home/programs/` unless noted:

1. `matrix-conduit/matrix-conduit-init.sh`: add `--unattended` (discard the admin password, suppress
   the "shown once" line), `--check` (exit 0 when every account exists and every non-admin password
   file exists, else 3 with `account-missing:` and `password-file-missing:` lines; no mutation),
   refuse an ADMIN `--reset` without a TTY unless `--allow-non-tty` (a non-admin reset has no TTY check), touch `operator-login-issued` after a
   completed admin `--reset`. Update the header usage block.
2. `hermes/hermes-matrix-init.sh`: add `--check` (calls the conduit `--check`, then derived files,
   `whoami`, alias, membership; exit 0, 3, 4), add `--unattended` (passes it to `--conduit-init`),
   extend `--status` with account-exists lines. Reuse existing functions; no duplicate logic.
3. `hermes/dashboard_auth_init.py`: add `--check` (exit 0 both files present, 3 otherwise; never asks).
4. `hermes/hermes-matrix-reconcile.sh` (new): the lock, check-then-act loop, backoff, state file,
   stable log lines and notification of section 5 to 8.
5. `hermes/default.nix`: new option `matrix.reconcile.enable` (default true when `matrix.enable`),
   `matrix.reconcile.intervalSeconds` (default 300), the wrapper `hermes-matrix-reconcile`, the
   launchd agent `hermes-matrix-reconcile` (unit name `hermes-matrix-reconcile`, label
   `<label-prefix>.hermes-matrix-reconcile`), and the `manageLogs` entry. The existing
   `matrixInit` wrapper bakes `--unattended` only into the reconcile wrapper, never the
   operator's, so the operator command keeps its print-once behaviour. Add the new wrapper names to
   the policy deny list (`matrixDeny`) so Hermes cannot run them either.
6. `matrix-conduit/default.nix`: expose the `--check` command through a read-only option
   (`checkCommand`) only if the hermes script needs a path; otherwise reuse `initCommand` with the
   flag.
7. `hermes/alerting/hermes-matrix-alerts.yaml`: rules `hermes-matrix-init-incomplete` and
   `hermes-dashboard-password-pending`; `hermes/alerting/rule-tests/` fixtures; log source
   registration: add the `matrix-reconcile.log` entry to the HM option
   `hermes.observability.logSources` in `home/programs/hermes/default.nix` (the darwin module only
   maps that option, so it needs no change).
8. `hermes/README.md`: replace "Run `hermes-matrix-init` after `pn workspace apply`" with the
   automatic flow, the one-time `--reset` step, and the pending-prompt surfacing; keep the Element
   steps. `CLAUDE.md` of this repo: one paragraph pointing at the new agent and rules.
9. Tests, see section 13.
10. Outside this repo (private deployment repo, not touched by this plan): register the two new
    rule uids with `pg-router-probe`. It is a packet to be filed against that repo's tracker after
    approval.

## 13. Test plan

Unit tier (no network, milliseconds, hermetic):

- bats, extending `tests/matrix-conduit-argv.bats` and `tests/hermes-matrix-init-argv.bats`: no
  secret in argv for `--unattended` and `--check`; `--unattended` stdout and stderr contain no
  password for an admin registration against a fake `curl`; `--reset` refuses a non-TTY.
- bats for `hermes-matrix-reconcile.sh` with fake `hermes-matrix-init`, `launchctl`, `osascript`:
  healthy run acts and logs nothing; exit 4 does nothing; exit 3 runs `--unattended` then
  re-checks; backoff after 3 failures; lock skips a fresh lock and recovers a stale one; the stable
  log line is written on state change only; the notification is rate-limited per reason.
- Python test for `dashboard_auth_init.py --check` beside `tests/hermes/dashboard_init_test.py`.
- Nix eval checks: extend `tests/hermes-hm-launchd.nix` and `tests/matrix-conduit-eval.nix` for the
  agent (label, `StartInterval`, log path, `RunAtLoad`, no `KeepAlive`), the option defaults, and
  the deny list entry.
- Alert rule tests: promtool/logcli fixtures through the existing `test-hermes-alert-rules`
  machinery, positive and negative for both new rules, including the grace period.

Integration tier (opt-in, outside `checks`, per the repo's integration-check convention): extend
`integration-checks.matrix-conduit-bootstrap` (`tests/matrix-conduit/bootstrap-integration.sh`)
against a throwaway real Conduit: run `--check` on an empty database (exit 3 with
`account-missing`), run `--unattended` and assert `--check` exits 0, assert the captured output of
the run contains no password, run `matrix-conduit-init --reset <operator>` on a TTY-less harness with
`--allow-non-tty` and assert a new password is printed and the marker file appears, wipe the database
and assert one more reconcile pass recovers, delete the access-token and assert recovery, and assert
a second healthy pass restarts nothing. The agent's launchd wiring is NOT exercised there.

Post-deploy verification (what a test cannot prove): after the operator runs `pn workspace apply`,
`launchctl list <label-prefix>.hermes-matrix-reconcile` shows the agent loaded; within two intervals
`hermes-matrix-init --status` shows all accounts present and the room joined; the state file shows
`OK`; the notification appeared once. A deployment bead gated on the apply carries those checks;
none of the logic is verified there.

## 14. Rejected alternatives (summary)

- HM activation step, `pn workspace apply` hook, gateway start wrapper as trigger: see section 5.
- Store the admin password (file or keychain): contradicts the "never stored" decision; see section 4.
- Printing the password to a launchd log: the log is shipped to Loki and kept, so it is storing.
- A permanent open registration or fixed registration token: widens the attack surface the
  script was written to avoid.
- A watcher with `KeepAlive` and a sleep loop: a StartInterval one-shot is simpler, skips overlap
  natively, and exits cleanly.

## 15. Open questions for the operator

1. Admin login model. Recommended: (c), unattended registration with a discarded admin password and
   an on-demand `matrix-conduit-init --reset <admin>`. Alternative: keep today's print-once and
   require the operator to run the first init interactively (rejected above because it recreates the
   forgotten step). Answer "c" or "keep print-once".
2. Dashboard password. Recommended: keep it interactive and surfaced. Alternative: generate, discard
   and give `hermes-dashboard-init-auth --rotate` (fully unattended but the dashboard is locked until
   rotated). Answer "interactive" or "generate".
3. Notification channel. Recommended: a macOS user notification at most once per 24 hours per reason
   plus the Grafana alert. Alternative: also a SwiftBar item. Answer "notification only" or "add
   SwiftBar".
4. Reconcile interval. Recommended 300 seconds. Answer a different number only if five minutes of
   delay after a rebuilt database is too long.

## 16. Implementation work packets

Sizes only (S, M, L); no durations.

| #   | Packet                                                                                                                                               | Size | Depends on            |
| --- | ---------------------------------------------------------------------------------------------------------------------------------------------------- | ---- | --------------------- |
| P1  | `matrix-conduit-init`: `--unattended`, `--check`, non-TTY refusal for `--reset`, operator-login marker, bats and integration additions               | M    | none                  |
| P2  | `hermes-matrix-init`: `--check`, `--unattended` passthrough, account lines in `--status`, bats and integration additions                             | M    | P1                    |
| P3  | `dashboard_auth_init.py --check` and test                                                                                                            | S    | none                  |
| P4  | `hermes-matrix-reconcile.sh` with lock, backoff, state file, stable log lines, notification, bats                                                    | L    | P2, P3                |
| P5  | `default.nix` wiring: options, wrapper, launchd agent, log registration, deny-list entry, eval checks                                                | M    | P4                    |
| P6  | Alert rules `hermes-matrix-init-incomplete` and `hermes-dashboard-password-pending`, fixtures, log-source registration in the HM `logSources` option | M    | P4                    |
| P7  | README and `CLAUDE.md` updates                                                                                                                       | S    | P5, P6                |
| P8  | Probe registration of the two new uids in the private deployment repo                                                                                | S    | P6 (separate tracker) |
| P9  | Post-deploy verification bead gated on the apply that ships P5 and P6                                                                                | S    | P5, P6                |

P1 to P3 are independent of the agent and already close the "forgot" gap for a manual run (a
`--check` operators can run); P4 to P6 deliver the automation and surfacing.

## 17. Review adjustments (normative; they supersede any earlier wording above)

An independent read-only review found the following; each is part of the plan.

1. Alert persistence: see section 6 (INCOMPLETE logged every tick, window longer than the interval,
   `since` in the line). The alert-rule fixtures MUST include the "state persisted longer than the
   window" case.
2. Manual-run race: a manual `matrix-conduit-init`, `--reset` or `hermes-matrix-init` legitimately
   has a registration-token or emergency-password file on disk. The agent MUST treat a leftover file
   as a defect only when its mtime is older than 10 minutes, and the operator wrappers and both
   scripts MUST NOT each take the lock (`hermes-matrix-init.sh` runs `"$conduit_init"` itself, so a
   nested take would refuse). Lock ownership: only the OUTERMOST entry takes the `mkdir` lock (the
   operator-facing wrappers, and `hermes-matrix-reconcile.sh` for the agent), and it exports
   `HERMES_MATRIX_LOCK_HELD=1` to everything it runs; the scripts treat that variable as "the lock
   is held by my caller" and never take it themselves, and a script run bare (no wrapper) takes
   it only when the variable is unset. The lock is non-blocking: a wrapper refuses with a clear
   message while the agent holds it, and the agent skips the tick while a manual run holds it. A
   bats case covers a nested call and a fresh leftover file.
3. `--check` ordering: in both scripts `--check` MUST branch before every mutating step (the
   `install -d`, `mktemp` state dir, leftover deletion and `restart_conduit` in
   `matrix-conduit-init.sh`; the leftover deletion in `hermes-matrix-init.sh`, placed like
   `--status`), and MUST NOT call the membership listing path that joins the room as a side effect;
   it reads membership with the bot's token only. A test asserts `--check` changes no file and
   restarts nothing.
4. TTY refusal: one flag name, `--allow-non-tty`, scoped to an ADMIN `--reset` only. The existing
   tests and the integration run call `--reset` without a TTY and MUST pass the flag.
5. Account exists but its password file is missing (`password-file-missing:<name>`): for a
   non-admin the agent runs `matrix-conduit-init --reset <name>` unattended (it prints nothing and
   writes the file); for the admin it is not a defect (the password is never stored).
6. Backoff: time-based, see section 5.
7. Membership: `leave` by the operator or the third member is healthy; the plan invites once (a
   room that already exists is never re-invited to a member who left). `member-missing` applies only
   to a member who was never invited or joined.
8. Marker lifecycle: `--unattended` deletes `operator-login-issued` whenever it registers the admin
   (also on a database rebuild); a completed admin `--reset` creates it. The agent reads the marker
   each tick to set `operator_login_pending`; it is the only consumer.
9. Notification: use `pg-osx-notify post --source ... --id <key>` (the channel `hermes-notify`
   already uses; replace-by-key and dedupe come with it), not bare `osascript`. Verify at
   implementation that it fires from a launchd user agent. The 24 hour limit needs per-reason
   timestamps (`notified_at` map) in the state file.
10. Wiring: `hermes-matrix-init` today calls the conduit init without a pass-through, so the
    `--unattended` pass-through (item 2 of section 12) is a required edit. The reconcile script
    passes `--unattended` explicitly; the operator `matrixInit` wrapper is unchanged. The launchd
    entry follows the `pg-router-probe` precedent: `runAtLoad = true`, `keepAlive = false`,
    `healthCheck = false`, a `backgroundBand` justification, `serviceConfig.StartInterval`; the
    stub tests (`tests/launchd-registry-stub-band.nix`) MUST pass. Add `hermes-matrix-reconcile`
    to `matrixDeny` (keyed on `mx.initCommand != null`, as the other two are).
11. Extra tests: bats for the manual-run race and the missing-password-file case; a log-grep test
    that scans the full reconcile log of an unattended run for the admin password (none present);
    the persisted-state alert fixture of item 1.

Failure-table additions: the agent runs while Conduit is mid-restart because of a manual `--reset`
(covered by item 2); `--check` exit 1 or an unknown code (does nothing, item 6).
