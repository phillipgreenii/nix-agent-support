# Automatic Matrix Conduit and Hermes first-run init

Status: approved with amendments (operator rulings, Phillip, 2026-12-14, recorded verbatim in
section 15). Nothing in this document is implemented. Dated 2026-12-10, amended 2026-12-14. The
amendments replace the original periodic launchd reconcile (a 5 minute interval agent) with an
init that runs as part of `pn workspace apply`, non-blocking and only when something relevant
changed. No periodic or continuously running job remains in this plan.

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
  never run an init command on their own initiative. Agents therefore test the init through bats and
  the opt-in integration check, never by applying.
- Operator ruling (Q4, 2026-12-14): the init MAY and SHOULD run as part of an apply, MUST NOT stop
  the apply from completing, and SHOULD NOT run when nothing relevant changed. This reverses the
  earlier (now removed) assumption that apply could not be the trigger.

## 3. Recommendation in one paragraph

Run the init as part of `pn workspace apply`, but never inside it: a home-manager activation step
computes a hash of the Matrix and Hermes config inputs, compares it with the hash stored by the last
successful init, and only when they differ (or no successful init is recorded) kicks off a one-shot
launchd job (`launchctl kickstart`, no interval, no `KeepAlive`) and returns immediately. Apply
therefore completes even when Conduit is not yet up or the init fails. The job runs a check-then-act
runner: a read-only `hermes-matrix-init --check`, and only on failure `hermes-matrix-init
--unattended`, then a final `--check`, then it writes the state file (including the new input hash
only on success) and one stable result log line. Make the Matrix half unattended by registering the
admin account with a generated password that is immediately discarded (never printed, never
stored), and give the operator the login password on demand through the existing
`matrix-conduit-init --reset <admin>`. Make the dashboard password unattended too: generate a random
one at deploy, write it to a 0600 file whose location is reported, and resettable with one command
(`hermes-dashboard-init-auth --rotate`). Surface a failed or incomplete run with a macOS
notification and a Grafana alert that needs no periodic heartbeat, and document the manual recovery
commands in a "When Matrix or Hermes breaks" runbook in the Hermes README.

## 4. Question 1: which steps can be automated, and the admin password

Automatable without a person: account registration for `hermes` and `noone` (already file-based),
the bot token, device id, room creation, invites, third-member join, gateway restart. The only
person-bound item is the operator's knowledge of the admin password.

| Option                                                                 | Security trade-off against "printed once, never stored"                                                                                                                                                                                                                                                                  | Verdict             |
| ---------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ------------------- |
| (a1) Store the generated admin password in a 0600 file                 | Breaks the decision: a long-lived plaintext of the server admin's password on disk, readable by every process of the user, including Hermes (its sandbox does not exclude the config dir today). Defeats the deny-list rationale.                                                                                        | Rejected            |
| (a2) Store it in the macOS keychain                                    | Better than a file (ACL, not plaintext on disk) but still a stored copy; a non-interactive launchd job writing it needs a keychain ACL and a prompt-free item, and any same-user process can run `security find-generic-password`. Adds macOS-only code and an item that survives a Conduit DB rebuild stale.            | Rejected            |
| (b) Keep print-once, make the step an explicit surfaced prompt         | Keeps the decision, but an unattended run has nowhere safe to print: a launchd log is ingested by Loki and kept on disk, so printing there IS storing. Requires the operator to be at a terminal at the moment of first registration.                                                                                    | Rejected as primary |
| (c) Register unattended with a discarded password; `--reset` on demand | Keeps "never stored" exactly: no copy exists anywhere, and the only way to get a login password is an operator-run command that prints it once. Costs one operator command the first time they want to log in. `--reset` already exists, redacts its own events, and the emergency password file lives only for the run. | **Approved** (Q1)   |

Design of (c): add `--unattended` to `matrix-conduit-init`. Unattended means: the admin account is
registered with a generated password that is never printed or written (`pw=""` straight after
`register`), no other output change, and the script refuses an ADMIN `--reset` when stdout is not a
TTY unless `--allow-non-tty` is given (an ADMIN reset prints a password; a non-admin reset writes a
0600 file, prints nothing and has no TTY check). `hermes-matrix-init` passes `--unattended` through
when it is itself given `--unattended`.

Residual risk, stated plainly: between unattended registration and the operator's first `--reset`,
the admin account exists with a password nobody knows, which is strictly safer than a known one.
A later `--reset` rotates it, so no secret from the unattended run can ever be used. The operator
action is therefore recoverable at any time, which is why "forgot to capture it" stops being a
failure mode. The operator's ruling is to run the manual `--reset` once things are working.

## 5. Question 2: what triggers automation

Amended 2026-12-14: no periodic launchd reconcile. The trigger is the apply itself, run
non-blocking and only on change.

| Trigger                                                 | Failure modes                                                                                                                                                                                                                                                                                                                                            | Verdict               |
| ------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------- |
| Home-manager activation step that runs the init inline  | Conduit is not yet running (agents load after activation); activation would block on `wait_ready` or fail the whole apply; it would restart Conduit and the gateway mid-activation.                                                                                                                                                                      | Rejected              |
| Periodic launchd reconcile (RunAtLoad plus interval)    | Operator ruling 2026-12-14: no continuous job; also acts when nothing changed and needs a heartbeat for its alert.                                                                                                                                                                                                                                       | Rejected (operator)   |
| Hook in `pn workspace apply`                            | Lives outside this repo (pn tooling); cannot be tested by agents.                                                                                                                                                                                                                                                                                        | Rejected              |
| The gateway's own start wrapper                         | Circular (init restarts the gateway; the wrapper would restart itself); puts Conduit admin flows inside the process that holds the bot token; widens what Hermes-adjacent code can do.                                                                                                                                                                   | Rejected              |
| **Activation trigger, one-shot launchd job, on change** | Apply is never blocked: the activation step only compares hashes and runs `launchctl kickstart` (errors ignored). Conduit not up yet: the runner waits a bounded time for the homeserver, then records INCOMPLETE and exits; the next apply with a changed or unsuccessful state retries. Runs only when inputs changed or the last run did not succeed. | **Approved** (Q4, D8) |

Shape (new units in the hermes module, gated on `matrix.enable`):

- Inputs file `hermes-matrix-init-inputs.json` rendered by nix: homeserver URL, server name, user
  names, room alias, label prefix, `dashboard.enable`, and the store paths of the init scripts (so a
  script change also counts as a change). Its sha256 is the "input hash". No secret is in it.
- `home.activation.hermesMatrixInitTrigger` (after `writeBoundary`): read `inputs_hash` and
  `status` from the state file; when the stored `inputs_hash` equals the current hash and `status`
  is `OK`, do nothing. Otherwise `launchctl kickstart gui/<uid>/<label-prefix>.hermes-matrix-init-apply`
  and return. Every failure in this step (launchctl missing, agent not yet loaded on first apply,
  any error) is swallowed so apply always completes; a not-yet-loaded agent is covered by
  `runAtLoad = true` on the one-shot, which only runs once per load.
- launchd one-shot agent `hermes-matrix-init-apply` (label `<label-prefix>.hermes-matrix-init-apply`):
  `runAtLoad = true`, `keepAlive = false`, no `StartInterval`, `healthCheck = false`, a
  `backgroundBand` justification, stdout and stderr to `${logDir}/matrix-init-apply.log`, registered
  in `manageLogs.files`. Its entry follows the `pg-router-probe` precedent so the stub tests
  (`tests/launchd-registry-stub-band.nix`) pass. Because `runAtLoad` also fires on login, the runner
  itself repeats the hash comparison and exits silently when nothing changed and the last run
  succeeded, so a login or reboot never runs the init.
- Script `hermes-matrix-apply-init.sh`: take the lock (section 17 item 2), compare the hash again,
  wait up to 120 seconds for the homeserver, run `hermes-matrix-init --check`; exit 0 on healthy
  (record `OK` and the new hash); on "homeserver not answering" record INCOMPLETE with
  `reason=homeserver-not-answering` and exit; on exit 3 run `hermes-matrix-init --unattended`, run
  the dashboard step (section 8), re-run `--check`, then write the state file and the stable log
  line (section 6). Exit 1 or any unknown code records INCOMPLETE and acts on nothing. The runner
  never loops and never retries: a retry is the next apply, or the operator running the commands in
  the runbook (section 7a).
- It runs the SAME wrapper binaries that the operator would, so there is one code path.

## 6. Question 3: detection of a missing or partial init

New `hermes-matrix-init --check` (read-only, no values printed, machine-readable exit codes):

| Exit | Meaning                                                                                                                                                                                                                               |
| ---- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 0    | Healthy: every configured account exists, three derived files present and the token is accepted by `whoami` with the recorded device, alias resolves, operator, bot and third joined or invited.                                      |
| 3    | Incomplete; one `reason=` line per cause on stdout (`account-missing:<name>`, `password-file-missing:<name>`, `token-invalid`, `derived-file-missing:<name>`, `room-missing`, `member-missing:<name>`, `leftover-registration-file`). |
| 4    | Homeserver not answering (not an init defect).                                                                                                                                                                                        |

`--status` keeps its human output and gains the account-exists lines it lacks today; `--check`
shares the same functions so the two cannot disagree. The operator can run `--check` at any time
(section 7a); nothing runs it on a timer.

Surfacing (Q3 ruling: notification only, plus the Grafana alert), in order of reliability:

1. Log line, written once per run, at the end of the run, to `matrix-init-apply.log`:
   `hermes-matrix-init-apply: RESULT incomplete=<0|1> reasons=<comma list> inputs_hash=<hash>
at=<timestamp>`. There is no per-tick line and no heartbeat: a run happens only on a changed
   apply. The log is registered as a raw log source by adding an entry to the HM option
   `hermes.observability.logSources` in `home/programs/hermes/default.nix`, next to the existing
   `errors.log` and `agent.log` sources (`darwin/modules/hermes` only maps that option).
2. Grafana rule `hermes-matrix-init-incomplete` (Loki, in `hermes-matrix-alerts.yaml`). It must work
   without any 300 second line, so it keys on the LAST result line, not on the presence of repeated
   lines: a LogQL `last_over_time` over the unwrapped `incomplete` value of the RESULT line, with a
   long look-back (7 days), fires while the most recent result has `incomplete=1` and clears when a
   later run logs `incomplete=0`. A single incomplete line therefore keeps the alert firing until a
   later successful run, however long the gap. Severity warning; its `description` names the exact
   recovery commands (the runbook section of the README). Because the line is only written at apply,
   a `for:` duration is unnecessary; the in-run homeserver wait is the cold-boot grace. The existing
   `hermes-matrix-platform-down` rule stays as the downstream signal. Test: promtool plus logcli
   fixtures like the existing rules, with a positive case (last result incomplete, older than the
   evaluation window), a negative case (incomplete followed by a later ok) and a never-ran case.
3. Probe registration. The new uid MUST be registered with `pg-router-probe` in the private
   deployment repo or it never becomes a bead (`CLAUDE.md`). That change is outside this repo and is
   a work packet of its own (section 16), filed against that repo.
4. macOS notification. At the end of a run that is incomplete, or that registered the admin and so
   left an operator login pending (section 7), or that generated the dashboard password
   (section 8), the runner posts a notification with `pg-osx-notify` (section 17 item 9). The text
   is fixed, carries no secret, and names the next command. Deduplication is by notification key
   (replace-by-key), so a repeat of the same reason replaces rather than stacks.
5. SwiftBar: not added (Q3 ruling: notification only). The state file keeps a later plugin trivial.

## 7. State file

`$XDG_STATE_HOME/hermes-matrix-init/state.json` (0600, in a 0700 directory): `status` (`OK` or
`INCOMPLETE`), `reasons`, `inputs_hash` (the hash of the last SUCCESSFUL run only; never advanced on
a failed run, so a failed run is retried at the next apply even when the inputs did not change),
`at`, `operator_login_pending` (bool), `dashboard_password_file` (the path only). It holds no
secret. The activation trigger reads `inputs_hash` and `status`; the alert does not depend on it.

`operator_login_pending` is set when the unattended run registered the admin and cleared by a
successful `matrix-conduit-init --reset <operator>` (the script touches a `operator-login-issued`
marker next to the config dir on a completed admin reset; the marker holds no value). It is not
auto-cleared by time.

### 7a. Runbook: "When Matrix or Hermes breaks" (Hermes README)

Amendment 5: `home/programs/hermes/README.md` gains a section "When Matrix or Hermes breaks" that
lists, in this order, with one line on when to use each:

1. `hermes-matrix-init --check` to see why the init is incomplete (read-only, exit 0, 3 or 4).
2. `hermes-matrix-init` to repair: registers missing accounts, mints the bot token, creates the room,
   restarts the gateway. Prints the admin password once if it had to register the admin.
3. `matrix-conduit-init --reset <admin>` to get or reset the operator's login password (printed
   once; run it once things work after the first deploy).
4. Delete the access-token file, then run `hermes-matrix-init`, to rotate the bot token.
5. `hermes-dashboard-init-auth --rotate` to reset the dashboard password.

The runbook is the replacement for continuous reconciliation: the system runs nothing on a timer,
so recovery from drift that no apply caused (a wiped database without a config change, a revoked
token) is these commands, prompted by the Grafana alert and the existing `hermes-matrix-sync-stopped`
and `hermes-matrix-platform-down` alerts.

## 8. Question 4 (original numbering "dashboard password"): the dashboard password

`hermes-dashboard-init-auth` was the one step where a human-chosen password was the point. Operator
ruling (Q2, 2026-12-14): generate a random dashboard password at deploy, write it to a 0600 file
whose location is reported, resettable with one command (`hermes-dashboard-init-auth --rotate`),
no fixed default.

| Option                                                                  | Trade-off                                                                                                                                                                                                      | Verdict           |
| ----------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------- |
| Keep it interactive and surface the pending prompt                      | One person step; but the dashboard stays on a random per-start session token until the operator acts, which is the forgotten-step failure again.                                                               | Rejected (Q2)     |
| Fixed placeholder (for example `admin`)                                 | Works on deploy but is a known password on a reachable service.                                                                                                                                                | Rejected (Q2)     |
| **Random password at deploy, 0600 file, location reported, `--rotate`** | Fully unattended and recoverable. The password IS stored in plaintext in a 0600 file (a deliberate difference from the Matrix admin, which is never stored); readable by same-user processes including Hermes. | **Approved** (Q2) |

Design:

- `hermes-dashboard-init-auth` gains `--unattended` (generate a random password with a CSPRNG, write
  the scrypt hash and session-secret files as today, write the plaintext to a 0600
  `dashboard-password` file in the Hermes config dir, print only the file's path, never the value;
  it still never overwrites an existing credential), `--rotate` (generate a new password, replace the
  hash and plaintext files atomically, print the path, restart the gateway only when it is running),
  and `--check` (exit 0 when both credential files are present, 3 otherwise, never asks).
- The apply runner (section 5) runs `hermes-dashboard-init-auth --check` when `dashboard.enable` is
  set and, on exit 3, `hermes-dashboard-init-auth --unattended`, then records the file path in the
  state file and posts the notification of section 6 item 4 naming the path and the `--rotate`
  command. The interactive prompt stays available to an operator running the command by hand without
  flags.
- The deny list (section 12 item 5) blocks Hermes from invoking the command; the 0600 plaintext file
  is the accepted residual exposure and is named in section 11. There is no `hermes-dashboard-password-pending`
  rule any more: with a generated password nothing is pending.

## 9. Question 5: behaviour on the lifecycle cases

| Case                                         | What happens with the plan                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| -------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Fresh machine, fresh deploy                  | Apply completes; the activation trigger finds no stored hash and kicks off the one-shot job. It waits for Conduit, `--check` reports `account-missing:*`, `--unattended` registers all three (admin password discarded), mints the bot token, creates `#hermes`, invites, restarts the gateway, generates the dashboard password file. One notification: run `--reset <admin>` for the login password.                                                      |
| Config change (apply with changed inputs)    | The hash differs; the one-shot runs the check, finds nothing wrong, records the new hash and logs `incomplete=0`. Nothing restarts.                                                                                                                                                                                                                                                                                                                         |
| Apply with no relevant change                | The activation step compares equal hash and `OK`, and does nothing. No job, no log line.                                                                                                                                                                                                                                                                                                                                                                    |
| Previous run failed or Conduit was down      | `status` is `INCOMPLETE` and the stored hash was not advanced, so the next apply re-runs the init even if inputs are unchanged. The alert stays firing until a later run logs `incomplete=0`; the operator can also run the runbook commands immediately.                                                                                                                                                                                                   |
| Rebuilt or wiped Conduit database            | No config changed, so nothing runs by itself. The `hermes-matrix-sync-stopped` and `hermes-matrix-platform-down` alerts fire; the operator runs `hermes-matrix-init --check` then `hermes-matrix-init` (runbook), or simply applies (a config change or a script change triggers the check). History is lost (no backup, as the README says). The bot's and third's password files exist, so register reuses them; the admin gets a new discarded password. |
| Rotated bot token (file deleted, or revoked) | Runbook step 4: delete the access-token file and run `hermes-matrix-init`, which logs in as the bot, rewrites both files, deletes other devices, restarts the gateway. No automatic healing between applies; `hermes-matrix-sync-stopped` still alerts on a revoked token.                                                                                                                                                                                  |
| Operator reset the admin password manually   | Marker `operator-login-issued` set, `operator_login_pending` cleared, nothing else changes.                                                                                                                                                                                                                                                                                                                                                                 |
| Registration files left by a killed run      | `--check` reports `leftover-registration-file` (only when older than 10 minutes, section 17 item 2); the existing start-of-run cleanup deletes them and restarts Conduit.                                                                                                                                                                                                                                                                                   |

## 10. Failure-mode table

| Failure                                                | Detection                                      | Behaviour                                                                                                                                              |
| ------------------------------------------------------ | ---------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Conduit down when the one-shot runs                    | bounded wait, then `--check` exit 4            | Records INCOMPLETE `homeserver-not-answering`, notifies, exits; the next apply retries (hash not advanced); the existing Conduit alerts own the outage |
| Init fails, apply is running                           | n/a                                            | The activation step only kicks off the job and ignores its result; apply completes regardless                                                          |
| `launchctl kickstart` fails or the agent is not loaded | swallowed in activation                        | Apply completes; the stored hash is unchanged so the next apply tries again; `runAtLoad` covers a first load                                           |
| Two runs overlap (operator runs init by hand)          | mkdir lock; init scripts' own leftover cleanup | The runner skips and logs one line; one lock, owned by the outermost entry only (section 17 item 2)                                                    |
| Init restarts Conduit while the gateway is syncing     | n/a                                            | Existing behaviour; gateway reconnects. The runner acts only when `--check` finds a defect, so a healthy changed apply restarts nothing                |
| Secret reaches a log                                   | argv test, log-grep test                       | `--unattended` prints no password (the dashboard run prints only a path); a test asserts the log of a full run contains no password-like string        |
| Hermes triggers the job                                | deny list plus no new Hermes-visible trigger   | The runner takes no input from files Hermes can write; its binaries stay on the deny list                                                              |
| Keychain or sandbox differences                        | none used                                      | No keychain; nothing runs as another user                                                                                                              |
| Alert fires without a bead                             | probe registration                             | Section 16 packet in the deployment repo                                                                                                               |
| Drift that no apply caused                             | existing Matrix alerts                         | No automatic repair by design (operator ruling); the README runbook (section 7a) is the recovery path                                                  |

## 11. Secret-handling analysis

- Matrix admin password: generated, passed to Conduit on curl stdin as today, discarded in the same
  statement block; never printed or written in unattended mode. Interactive first-run (an operator
  running `matrix-conduit-init` by hand) keeps the print-once behaviour unchanged.
- Dashboard password (Q2 ruling): generated randomly, written ONLY to a 0600 file in the Hermes
  config dir, never printed, never in argv, never logged; only the file's path is reported. This is
  stored plaintext by operator decision, readable by same-user processes (including Hermes unless its
  sandbox later excludes the config dir); `hermes-dashboard-init-auth --rotate` replaces it.
- New files: the state file and markers hold no secret and are 0600 in a 0700 directory.
- Nothing new in argv, the nix store or the repository. `--unattended` adds a flag, not a value; the
  inputs file holds only non-secret config.
- The log MUST NOT contain the reset reply: `--reset` is not run unattended.
- The apply job runs as the operator's user; the secrets it touches (bot password file, token) are
  the same ones `hermes-matrix-init` already reads when the operator runs it.
- The Matrix "never stored" decision and the deny-list rationale are preserved; the change is that
  an unattended run is allowed to register the admin with a password no one will ever see.

## 12. Module and script changes (exact)

Files in this repo, all under `home/programs/` unless noted:

1. `matrix-conduit/matrix-conduit-init.sh`: add `--unattended` (discard the admin password, suppress
   the "shown once" line), `--check` (exit 0 when every account exists and every non-admin password
   file exists, else 3 with `account-missing:` and `password-file-missing:` lines; no mutation),
   refuse an ADMIN `--reset` without a TTY unless `--allow-non-tty` (a non-admin reset has no TTY
   check), touch `operator-login-issued` after a completed admin `--reset`. Update the header usage
   block.
2. `hermes/hermes-matrix-init.sh`: add `--check` (calls the conduit `--check`, then derived files,
   `whoami`, alias, membership; exit 0, 3, 4), add `--unattended` (passes it to `--conduit-init`),
   extend `--status` with account-exists lines. Reuse existing functions; no duplicate logic.
3. `hermes/dashboard_auth_init.py`: add `--check`, `--unattended` and `--rotate` (section 8); keep the
   interactive default and the no-overwrite rule for the non-rotate paths.
4. `hermes/hermes-matrix-apply-init.sh` (new): the lock, hash comparison, bounded homeserver wait,
   check-then-act, dashboard step, state file, the single RESULT log line and the notification of
   sections 5 to 8. It runs once and exits; it contains no loop, no interval and no backoff.
5. `hermes/default.nix`: the rendered inputs file, `home.activation.hermesMatrixInitTrigger` (hash
   compare, non-blocking `launchctl kickstart`, every error ignored), the wrapper
   `hermes-matrix-apply-init`, the one-shot launchd agent `hermes-matrix-init-apply` (unit name
   `hermes-matrix-init-apply`, label `<label-prefix>.hermes-matrix-init-apply`), and the `manageLogs`
   entry. Option `matrix.autoInit.enable` (default true when `matrix.enable`) gates the trigger and
   the agent; there is no interval option. The existing `matrixInit` wrapper bakes `--unattended`
   only into the apply-init wrapper, never the operator's, so the operator command keeps its
   print-once behaviour. Add the new wrapper names to the policy deny list (`matrixDeny`) so Hermes
   cannot run them either.
6. `matrix-conduit/default.nix`: expose the `--check` command through a read-only option
   (`checkCommand`) only if the hermes script needs a path; otherwise reuse `initCommand` with the
   flag.
7. `hermes/alerting/hermes-matrix-alerts.yaml`: rule `hermes-matrix-init-incomplete` (last-result
   semantics, section 6 item 2); `hermes/alerting/rule-tests/` fixtures; log source registration: add
   the `matrix-init-apply.log` entry to the HM option `hermes.observability.logSources` in
   `home/programs/hermes/default.nix` (the darwin module only maps that option, so it needs no
   change).
8. `hermes/README.md`: replace "Run `hermes-matrix-init` after `pn workspace apply`" with the
   apply-triggered flow, the one-time `--reset` step, the dashboard password file location and
   `--rotate`, and the "When Matrix or Hermes breaks" runbook of section 7a; keep the Element steps.
   `CLAUDE.md` of this repo: one paragraph pointing at the apply-triggered init and the rule.
9. Tests, see section 13.
10. Outside this repo (private deployment repo, not touched by this plan): register the new rule uid
    with `pg-router-probe`. It is a packet to be filed against that repo's tracker after approval.

## 13. Test plan

Unit tier (no network, milliseconds, hermetic):

- bats, extending `tests/matrix-conduit-argv.bats` and `tests/hermes-matrix-init-argv.bats`: no
  secret in argv for `--unattended` and `--check`; `--unattended` stdout and stderr contain no
  password for an admin registration against a fake `curl`; `--reset` refuses a non-TTY.
- bats for `hermes-matrix-apply-init.sh` with fake `hermes-matrix-init`, `hermes-dashboard-init-auth`,
  `launchctl`, `pg-osx-notify`: unchanged hash and `OK` exits silently with no action and no log
  line; a changed hash runs `--check` and, when healthy, records the new hash with `incomplete=0`;
  exit 4 records INCOMPLETE and does not advance the hash; exit 3 runs `--unattended` then re-checks;
  a failed run never advances the hash, so the next invocation runs again; the lock skips a fresh
  lock and recovers a stale one; exactly one RESULT line per run; the notification fires with the
  fixed text and a key.
- Activation trigger test (shell function or eval): an equal hash and `OK` never calls `launchctl`;
  a differing hash calls `launchctl kickstart` once; a failing `launchctl` still exits 0 (apply is
  never blocked).
- Python test for `dashboard_auth_init.py --check`, `--unattended` and `--rotate` beside
  `tests/hermes/dashboard_init_test.py`: files are 0600, only the path is printed, no overwrite
  without `--rotate`, rotate replaces hash and plaintext together.
- Nix eval checks: extend `tests/hermes-hm-launchd.nix` and `tests/matrix-conduit-eval.nix` for the
  one-shot agent (label, `RunAtLoad`, no `KeepAlive`, no `StartInterval`, log path), the activation
  entry, the option default, the inputs file, and the deny list entry.
- Alert rule tests: promtool/logcli fixtures through the existing `test-hermes-alert-rules`
  machinery for `hermes-matrix-init-incomplete`: last result incomplete (fires, even when the line is
  older than any short window), incomplete then ok (does not fire), no result line (does not fire).

Integration tier (opt-in, outside `checks`, per the repo's integration-check convention): extend
`integration-checks.matrix-conduit-bootstrap` (`tests/matrix-conduit/bootstrap-integration.sh`)
against a throwaway real Conduit: run `--check` on an empty database (exit 3 with
`account-missing`), run `--unattended` and assert `--check` exits 0, assert the captured output of
the run contains no password, run `matrix-conduit-init --reset <operator>` on a TTY-less harness with
`--allow-non-tty` and assert a new password is printed and the marker file appears, wipe the database
and run the apply runner once to assert it recovers, delete the access-token and assert recovery
through the runbook step, and assert a second run with an unchanged hash does nothing and restarts
nothing. The launchd and activation wiring is NOT exercised there.

Post-deploy verification (what a test cannot prove): after the operator runs `pn workspace apply`,
`launchctl list <label-prefix>.hermes-matrix-init-apply` shows the agent loaded; the apply returned
without waiting for it; within a few minutes `hermes-matrix-init --status` shows all accounts present
and the room joined; the state file shows `OK` with the new `inputs_hash`; `matrix-init-apply.log`
has one RESULT line with `incomplete=0`; the notification appeared once; a second apply with no
change adds no RESULT line. A deployment bead gated on the apply carries those checks; none of the
logic is verified there.

## 14. Rejected alternatives (summary)

- Inline HM activation step, `pn workspace apply` hook, gateway start wrapper as trigger: see
  section 5.
- A periodic launchd reconcile (interval or `KeepAlive` watcher): rejected by the operator
  (2026-12-14); nothing runs on a timer.
- Store the Matrix admin password (file or keychain): contradicts the "never stored" decision; see
  section 4.
- Printing a password to a launchd log: the log is shipped to Loki and kept, so it is storing.
- A permanent open registration or fixed registration token: widens the attack surface the
  script was written to avoid.
- A fixed or human-chosen-only dashboard password: rejected by the operator (Q2).

## 15. Operator questions: answered 2026-12-14

Operator rulings (Phillip, 2026-12-14), recorded verbatim.

Combined answer to the original questions 1 to 4: "Q1:yes, Q2: not sure why we need a password for
this, but if we do, then generate a value, like admin so things will work on deployment, but make it
possible to reset with a single manual command. the recommendation would be to run the manual step
once things are working. Q3: yes Q4: reconcile of what?"

1. Admin login model: ANSWERED, "Q1:yes", read as option (c): unattended registration with a
   discarded admin password and an on-demand `matrix-conduit-init --reset <admin>`, run once things
   are working. Applied in section 4.
2. Dashboard password: ANSWERED. The first reply is superseded by the final ruling, verbatim: "yes"
   to: generate a random dashboard password at deploy, write it to a 0600 file whose location is
   reported, resettable with one command (`hermes-dashboard-init-auth --rotate`), no fixed default.
   Applied in section 8.
3. Notification channel: ANSWERED, "Q3: yes": a macOS user notification plus the Grafana alert; no
   SwiftBar item. Applied in section 6.
4. Reconcile: ANSWERED. The operator asked "reconcile of what?" (the periodic launchd agent that
   re-ran the init check every 5 minutes); the final ruling, verbatim: "D8: D is fine with me, but we
   can also run as part of when an apply happens. it shouldnt' stop apply from completing and if
   possible, we shouldn't run it unless there is a change." Applied: there is no periodic reconcile
   anywhere in this plan; sections 3, 5, 6, 7, 9 and 10 describe the apply-triggered, non-blocking,
   change-gated init and the documented recovery commands (D8 is read as "run nothing continuously
   and document how to fix breakage", section 7a).

Amendments applied by this ruling:

1. No periodic launchd reconcile: the 300 second `StartInterval` agent is removed (sections 3, 5, 6,
   10, 12 and 16).
2. The check-then-act init runs as part of apply, non-blocking (sections 5 and 12 item 5).
3. It runs only when the hash of the Matrix and Hermes config inputs differs from the stored hash, or
   the last run did not succeed (sections 5 and 7).
4. The alert works without a 300 second heartbeat (section 6 item 2, last-result semantics).
5. The README gains a "When Matrix or Hermes breaks" runbook (section 7a, packet P7).

## 16. Implementation work packets

Sizes only (S, M, L); no durations.

| #   | Packet                                                                                                                                                                                 | Size | Depends on            |
| --- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ---- | --------------------- |
| P1  | `matrix-conduit-init`: `--unattended`, `--check`, non-TTY refusal for admin `--reset`, operator-login marker, bats and integration additions                                           | M    | none                  |
| P2  | `hermes-matrix-init`: `--check`, `--unattended` passthrough, account lines in `--status`, bats and integration additions                                                               | M    | P1                    |
| P3  | `dashboard_auth_init.py`: `--check`, `--unattended` (random password, 0600 file, path reported) and `--rotate`, with Python tests                                                      | M    | none                  |
| P4  | `hermes-matrix-apply-init.sh`: lock, input-hash gate, bounded wait, check-then-act, dashboard step, state file, single RESULT line, notification, bats                                 | L    | P2, P3                |
| P5  | `default.nix` wiring: rendered inputs file, non-blocking activation trigger, one-shot launchd agent, wrapper, log registration, `matrix.autoInit.enable`, deny-list entry, eval checks | M    | P4                    |
| P6  | Alert rule `hermes-matrix-init-incomplete` (last-result semantics), fixtures including the older-than-window case, log-source registration in the HM `logSources` option               | M    | P4                    |
| P7  | README (apply-triggered flow, dashboard password file, "When Matrix or Hermes breaks" runbook) and `CLAUDE.md` updates                                                                 | S    | P5, P6                |
| P8  | Probe registration of the new rule uid in the private deployment repo                                                                                                                  | S    | P6 (separate tracker) |
| P9  | Post-deploy verification bead gated on the apply that ships P5 and P6                                                                                                                  | S    | P5, P6                |

Repo and tracker per packet: P1 to P7 and P9 are filed in the `nix-agent-support` tracker (label
`agent-support`; the code lives in that repo). P8 is the one packet that lands elsewhere: the private
deployment repo that registers `pg-router-probe` rules, filed in that repo's own tracker with its own
repo label, ordered after P6 by a cross-tracker note rather than a dependency edge.

P1 to P3 are independent of the apply trigger and already close the "forgot" gap for a manual run (a
`--check` and a generated dashboard password operators can run); P4 to P6 deliver the apply-triggered
automation and surfacing.

## 17. Review adjustments (normative; they supersede any earlier wording above)

An independent read-only review found the following; each is part of the plan, as adapted to the
apply-triggered design.

1. Alert persistence: see section 6 item 2 (last-result semantics, long look-back, `incomplete`
   value in the RESULT line). The alert-rule fixtures MUST include the "last result incomplete and
   older than any short window" case.
2. Manual-run race: a manual `matrix-conduit-init`, `--reset` or `hermes-matrix-init` legitimately
   has a registration-token or emergency-password file on disk. The apply runner MUST treat a
   leftover file as a defect only when its mtime is older than 10 minutes, and the operator wrappers
   and both scripts MUST NOT each take the lock (`hermes-matrix-init.sh` runs `"$conduit_init"`
   itself, so a nested take would refuse). Lock ownership: only the OUTERMOST entry takes the `mkdir`
   lock (stale after 15 minutes by mtime; macOS has no `flock`): the operator-facing wrappers, and
   `hermes-matrix-apply-init.sh` for the apply job. It exports `HERMES_MATRIX_LOCK_HELD=1` to
   everything it runs; the scripts treat that variable as "the lock is held by my caller" and never
   take it themselves, and a script run bare (no wrapper) takes it only when the variable is unset.
   The lock is non-blocking: a wrapper refuses with a clear message while the apply job holds it, and
   the apply job skips (logging one line, not advancing the hash) while a manual run holds it. A bats
   case covers a nested call and a fresh leftover file.
3. `--check` ordering: in both scripts `--check` MUST branch before every mutating step (the
   `install -d`, `mktemp` state dir, leftover deletion and `restart_conduit` in
   `matrix-conduit-init.sh`; the leftover deletion in `hermes-matrix-init.sh`, placed like
   `--status`), and MUST NOT call the membership listing path that joins the room as a side effect;
   it reads membership with the bot's token only. A test asserts `--check` changes no file and
   restarts nothing.
4. TTY refusal: one flag name, `--allow-non-tty`, scoped to an ADMIN `--reset` only. The existing
   tests and the integration run call `--reset` without a TTY and MUST pass the flag.
5. Account exists but its password file is missing (`password-file-missing:<name>`): for a
   non-admin the apply runner runs `matrix-conduit-init --reset <name>` unattended (it prints nothing
   and writes the file); for the admin it is not a defect (the password is never stored).
6. Retry: there is no in-job backoff and no schedule. A failed run does not advance the stored input
   hash, so the next apply retries; between applies the runbook (section 7a) is the recovery path.
7. Membership: `leave` by the operator or the third member is healthy; the plan invites once (a
   room that already exists is never re-invited to a member who left). `member-missing` applies only
   to a member who was never invited or joined.
8. Marker lifecycle: `--unattended` deletes `operator-login-issued` whenever it registers the admin
   (also on a database rebuild); a completed admin `--reset` creates it. The apply runner reads the
   marker at the end of a run to set `operator_login_pending`; it is the only consumer.
9. Notification: use `pg-osx-notify post --source ... --id <key>` (the channel `hermes-notify`
   already uses; replace-by-key and dedupe come with it), not bare `osascript`. Verify at
   implementation that it fires from a launchd user agent kicked off by an activation step.
10. Wiring: `hermes-matrix-init` today calls the conduit init without a pass-through, so the
    `--unattended` pass-through (item 2 of section 12) is a required edit. The apply runner passes
    `--unattended` explicitly; the operator `matrixInit` wrapper is unchanged. The launchd entry
    follows the `pg-router-probe` precedent: `runAtLoad = true`, `keepAlive = false`,
    `healthCheck = false`, a `backgroundBand` justification; the stub tests
    (`tests/launchd-registry-stub-band.nix`) MUST pass. Add `hermes-matrix-apply-init` to
    `matrixDeny` (keyed on `mx.initCommand != null`, as the other two are).
11. Extra tests: bats for the manual-run race and the missing-password-file case; a log-grep test
    that scans the full apply-job log of an unattended run for the admin password and the dashboard
    password (none present); the last-result alert fixture of item 1; the activation-trigger
    non-blocking test of section 13.

Failure-table additions: the apply job runs while Conduit is mid-restart because of a manual
`--reset` (covered by item 2); `--check` exit 1 or an unknown code (records INCOMPLETE and acts on
nothing).
