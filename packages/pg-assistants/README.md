# pg-assistants

A minimal per-user supervisor for "permanent" Claude Code assistants. It keeps each configured
assistant running in its own tmux session (on a dedicated server, `tmux -L pg-assistants`) and
recycles a session through a nudge, interrupt, kill ladder driven by its context fill and the
account's usage blocks.

A permanent assistant is a chain of ordinary interactive Claude Code sessions in one working
directory: each session works, keeps its notes in that directory and exits before its context
fills, and the next session picks up from the notes. The assistant's identity and duties live in
that directory's `AGENTS.md` / `CLAUDE.md`; pg-assistants knows nothing about them. The decision
record is ADR 0134 (`docs/adr/0134-pg-assistants-supervises-on-a-short-cadence-and-reports-live-status.md`).

## Usage

The home-manager module `phillipgreenii.programs.pg-assistants` (`home/programs/pg-assistants`)
renders the configuration, checks it at build time, installs the command, marks every assistant's
directory trusted at activation and, on darwin, registers the daemon as the launchd agent
`com.phillipg.pg-assistants-daemon`. It needs `phillipgreenii.programs.pg-claude-control` enabled
with its plugin on (both asserted), and phillipgreenii-nix-personal's home module for the launchd
registry. Nothing in this repo enables it; a consuming flake does:

```nix
phillipgreenii.programs.pg-assistants = {
  enable = true;
  assistants.inbox-keeper = {
    name = "Inbox Keeper";
    model = "claude-sonnet-5-5";
    cwd = "/Users/example/assistants/inbox-keeper";
    prompt = "Resume your duties per AGENTS.md.";
    context.limit = 200000;
  };
};
```

Then put the `AGENTS.md` block below in the assistant's directory, deploy, and check it with
`pg-assistants status`.

### Status

```bash
pg-assistants status           # header (daemon pid, uptime, heartbeat age, block readings) and one row per assistant
pg-assistants status --json    # the status file as it is
pg-assistants status --check   # the health probe: exit 3 down, 5 degraded, 0 healthy
```

The daemon rewrites the status file at least every 15 seconds and after every supervision pass, so
every figure is at most about a minute old. The table is `ID STATE CONTEXT READ NOTE`:

- `STATE` is a short word and at most one qualifier (at most 28 characters). Times are local
  `HH:MM`, or `Mon D HH:MM` when the time is not today; the date then replaces the qualifier.
- `CONTEXT` is the fill and the limit it is a fraction of: `41% of 222k`.
- `READ` is the age of that reading (`45s`, `12m`, `5h03m`, `-` when there is none), followed by
  `(stale)` once it is older than three supervision intervals, except on a stopping row, whose
  session is no longer read.
- `NOTE` is the first of: the config error, the silent loop, an owed message, `IDLE <duration>`
  (see below), the hint (for example "control mod not answering (shell startup waiting? trust
  dialog? plugin disabled?)"), `usage failing for <duration> (<class>)`, the last error, then what
  the state needs said: the rung sent and why, the exit request, why a start is held, and the last
  exit (`last exit 14:02: killed, context 101% of 222k; ran 1h00m; next start in 12m`).

| STATE                         | Meaning                                                                                   |
| ----------------------------- | ----------------------------------------------------------------------------------------- |
| `running 41m`                 | the session answers, uptime 41 minutes                                                    |
| `starting 20s`                | the session is up but has not answered `usage` yet                                        |
| `starting up`                 | enabled, no session yet and no reason to wait                                             |
| `stopping (nudged 14:01)`     | the ladder reached a rung at that time: `nudged`, `interrupted` or `killed`               |
| `stopping (exit asked 14:02)` | the assistant asked to exit and the session is still up                                   |
| `stopping (disabled)`         | the disabled ladder is stopping the session                                               |
| `stopping (nudge owed)`       | a rung's message could not be handed to the session yet: `nudge`, `interrupt` or `exit`   |
| `stopped, next start 14:30`   | no session; `wait_reason` `scheduled`: the next start tick (`stopped, next Dec 13 14:30`) |
| `held until 20:00 (usage)`    | no session; an account usage block holds starts (`held until Dec 13 20:00`)               |
| `held until 14:09 (crash)`    | no session; crash backoff                                                                 |
| `held (no directory)`         | no session; the working directory is missing                                              |
| `held (orphan in directory)`  | no session; an orphan session still runs in the working directory                         |
| `disabled`                    | `enabled = false` and no session (`disabled, stopping` while the session still runs)      |
| `not supervised`              | the entry has a config error (`not supervised, session up` while its session runs)        |
| `orphan, will be stopped`     | a session on the tmux server that no valid config entry supervises                        |
| `no update 4m`                | the row's supervision loop has been silent past its bound; the last state is in `NOTE`    |

The status file's `wait_reason` is one of `scheduled` (`wait_until` is the next start), `backoff`,
`block_hold`, `missing_cwd` or `orphan_cwd` (an orphan session's pane runs in the assistant's directory,
as after a rename; the start is held until the orphan is gone or `grace.interrupt` + `grace.kill` + one
supervision interval have passed, `wait_until` being that bound). A row is silent past the bound `B` = its supervision interval +
`grace.kill` + 60s (240s at the defaults). When the heartbeat is more than 2 minutes old (exactly 2
minutes is not), the `STATE` column is headed `LAST SEEN`, the header line says when the file was
last written, every age is relative to that write, and `status` warns on stderr, naming
`launchctl print gui/<uid>/com.phillipg.pg-assistants-daemon` and the launchd stderr log,
`$XDG_STATE_HOME/pg-assistants-launchd/launchd-stderr.log`; a missing file warns the same way. A
session on the assistants' tmux server that no valid config entry supervises is listed as an orphan
and is stopped. The last output of a session that ended is in `<state dir>/last-exit/<id>.txt`.

`status --check` prints one line: `down: <path> is 3m old (limit 2m); ...` and exit 3 when the file
is missing, unreadable or over 2 minutes old; `degraded: ...` and exit 5 for a config error or
problem, a hint (the permission-prompt hint included: it lasts until the session that did not
exit after its nudge ends), a row silent past `B` (even with a fresh heartbeat), a crash backoff,
an orphan session, a message owed after five failed attempts (`drain: nudge owed since 14:01 (5
failed attempts)`) or a usage call failing for 5 minutes or more; `ok: ...` and exit 0 otherwise.

The status file's `schema_version` stays 1: a field is added, never removed or given another
meaning without a version bump, and a reader ignores fields it does not know.

### Idle sessions

A session that ended its turn (typically on a question nobody can answer, such as a declined
permission prompt) and then sits with no new user or assistant message in its transcript
(`$CLAUDE_CONFIG_DIR/projects/<cwd>/<session>.jsonl`, default `~/.claude`) for `idle_after` is idle.
The idle clock is the `timestamp` of the transcript's last user or assistant line, not the file's
modification time, because something other than a message can touch the file without adding one (a
file touched every two hours would otherwise never be idle); the file mtime is used only when that
line carries no timestamp. `status` shows `IDLE <duration>` in `NOTE` (the time since that last
message), and the
meter ladder treats the session as having reached its nudge point: it sends the nudge (reason
`idle for ...`), then interrupts after `grace.interrupt` and kills after `grace.kill` if it still
has not exited, and the next session starts from the notes. A session in the middle of a long tool
call or subagent is never idle, because its last transcript message is a tool call, not a
finished turn. `idle_after` (per assistant) defaults to the larger of twice the assistant's `tick` and
its supervision interval, and is checked every supervision interval; an explicit value below the
interval is a config problem.

### Supervision and the ladder

Each assistant has two cadences. Its `tick` (default the global `tick`) paces starts: whether a
session that is not running is started, the crash backoff, the block hold and the missing-directory
retry. The supervision interval (`[supervision] interval`, default 1m; an assistant whose `tick` is
shorter supervises at its `tick`) paces everything done to a session: tmux liveness, the exit
request, the ladder, idleness and the context reading. The quota is read every
`[supervision] quota_interval` (default 5m).

The ladder has three kinds: the meter ladder (context, quota, usage blocks, idleness), the disabled
ladder (an assistant that is not enabled) and the exit ladder (an exit request). Its rungs are
nudge, interrupt, kill and force kill, and it only moves up:

- A rung is decided once per session and its message is handed to the session once, normally; the
  nudge and interrupt carry a deadline ("by HH:MM at the latest").
- A reading at or past a higher rung moves the meter ladder straight to it, without the lower
  rungs' messages, except that it never moves to kill from none or nudge: a reading past the kill
  point first interrupts, and the kill follows on the next pass if the reading still stands, or at
  `grace.kill`. Without a reading that promotes it, the time steps apply: interrupt `grace.interrupt`
  after the nudge, kill `grace.kill` after the interrupt.
- An exit request is acted on once the session's turn has ended, or once the request has been on
  file one supervision interval, whichever is first; a graceful stop is the exit ladder's kill rung.
- A new session id (a `/clear`) resets the ladder, except an exit ladder.

The ladder is kept per assistant in `<state dir>/ladders/<id>.json` while its session is above rung
none: the kind, rung, the time it fired, the reason, and `sent`. The file is written with
`sent=false` before the action and rewritten with `sent=true` after the call succeeded; a rung
whose message is not sent is re-sent on every pass until a send succeeds or a higher rung supersedes
it (`STATE` `stopping (... owed)`), so a message may be duplicated and is never lost. A daemon that
adopts a running session restores the file when its pane pid matches, and removes it when the
session ends.

### Attaching

`pg-assistants attach <id>` attaches to the assistant's session on `tmux -L pg-assistants`; it
works from inside the operator's own tmux too. Detach with `C-b d`: the assistant keeps running.
Typing into the session is allowed (the session is an ordinary interactive claude), but the daemon
never does it.

### Removing an assistant

Set its `enabled = false`, deploy, wait until `pg-assistants status` shows it stopped, then delete
the entry and deploy again. Deleting the entry at once also works: the orphan sweep stops the
session that no entry supervises. Renaming an assistant's id is a removal plus an addition.

### Uninstalling

Turn the module off and deploy, then stop the sessions by hand:

```bash
tmux -L pg-assistants kill-server
```

`AbandonProcessGroup` keeps the sessions alive when the daemon stops, by design (a deploy or a
daemon restart MUST NOT kill the assistants), so nothing else stops them. The state directory
(`$XDG_STATE_HOME/pg-assistants`) and the launchd log directory
(`$XDG_STATE_HOME/pg-assistants-launchd`) may then be deleted.

### The assistant's `AGENTS.md`

Copy this block into each assistant's `AGENTS.md` (or `CLAUDE.md`), beside its own duties:

```markdown
## Running as a permanent assistant

This directory is a permanent assistant supervised by pg-assistants. Each session is one link in
a chain: it ends, and the next session starts from the notes left in this directory.

- Keep your notes in this directory: what you are doing, what is done, and what comes next. Read
  them first in every session.
- Nobody is attached to this session. Never wait for input and never end a turn on a question:
  decide, write any open question into your notes, and carry on.
- When pg-assistants nudges you to stop, or your work for now is done: finish the current step,
  write your notes, then run `pg-assistants exit` as a command on its own (never chained with
  `&&`, `;` or a `cd`) as your last action, and end your turn.
- If there is nothing to do, write your notes, run `pg-assistants exit` the same way, and end your
  turn: the next session starts on the next start tick (the assistant's `tick`).
```

An assistant that should poll less often (it finds nothing to do on most starts) gets a longer
`tick` in its config entry, rather than a wait inside the session.

## Commands

| Command                                         | What it does                                                                         |
| ----------------------------------------------- | ------------------------------------------------------------------------------------ |
| `daemon --config PATH [--shutdown-deadline 8s]` | Run the supervisor (launchd keeps it alive).                                         |
| `status [--json] [--check] [--config PATH]`     | Show each assistant's state; `--check` is the health probe.                          |
| `attach <id> [--config PATH]`                   | Attach to an assistant's session on `tmux -L pg-assistants` (detach with `C-b d`).   |
| `exit`                                          | Inside a session: ask the daemon to stop it (run it on its own, then end the turn).  |
| `trust --claude-json PATH <cwd>...`             | Mark directories trusted (by resolved path) in Claude's `.claude.json` (merge-only). |
| `config check --config PATH`                    | Validate a configuration file strictly, without changing a thing.                    |

`status` and `attach` read `--config`, by default `$XDG_CONFIG_HOME/pg-assistants/config.toml`.
Every command answers `--help`.

Exit codes (`x/exitcode`):

- `config check` exits 0 printing `ok: <n> assistants`, 7 printing each problem on its own line
  (`<field>: <message>`), and 2 on a usage error (including a missing `--config`).
- `daemon` exits 7 only when the file cannot be read or parsed or a `[paths]` entry is invalid
  (an assistant's problem or a bad global field is logged and the rest runs), 1 when the state
  dir, its `tmux.conf` or the events log cannot be created, 10 when a shutdown overran its
  deadline, and 2 on a usage error. It writes `<state dir>/status.json` and
  `<state dir>/events.jsonl` (10 MiB, one `.1` backup); its own events are `daemon_start` (pid,
  version, config path and hash, the effective `PG_CLAUDE_CONTROL_STATE_DIR` and
  `CLAUDE_CONFIG_DIR`), `config_problem` for each global problem, and `status_write_failed` when
  the final status write fails. `PG_ASSISTANTS_PPROF_ADDR` opens the opt-in pprof endpoint.
- `status` exits 0, warning on stderr (naming `launchctl print gui/<uid>/com.phillipg.pg-assistants-daemon`
  and `$XDG_STATE_HOME/pg-assistants-launchd/launchd-stderr.log`) when the file is missing or over
  2 minutes old. `status --check` prints one line and exits 3 when the file is missing, unreadable
  or over 2 minutes old, 5 when degraded (a config error or problem, a hint, a row silent past its
  bound, a crash backoff, an orphan session, a message owed after five failed attempts, or a usage
  call failing for 5 minutes), 0 otherwise.
- `attach` exits 4 when the server has no such session, 3 when no assistants' tmux server runs.
- `exit` exits 2 when `PG_ASSISTANT_ID` or `PG_ASSISTANTS_STATE_DIR` is missing or invalid.
- `trust` exits 1 printing the error when the file cannot be read or written.

## The launchd agent

On darwin the module registers `com.phillipg.pg-assistants-daemon` (keep-alive, run at load):

```text
exec <login shell> -l -c 'exec "$@"' <login shell> <pkg>/bin/pg-assistants daemon --config <rendered file> --shutdown-deadline 8s
```

The daemon runs through the operator's login shell so that it, and every `pg-claude-control`
call it makes, sees the operator's session variables. `AbandonProcessGroup` is set, so stopping or
restarting the daemon leaves the tmux server and the assistants running, and the next daemon adopts
them. `ExitTimeOut` is the 8 s shutdown deadline plus a 7 s margin. Its environment carries `HOME`,
`PG_ASSISTANTS_CONFIG_HASH` (so a config change restarts the daemon),
`PG_ASSISTANTS_SESSION_VARS_HASH` (a hash of `home.sessionVariables`, so a change of a session
variable restarts it too) and, with `pprof.enable`, `PG_ASSISTANTS_PPROF_ADDR`. The tmux server
keeps this environment and hands it to every session, so these names are in `blank_env`.
launchd's own stdout and stderr go to `$XDG_STATE_HOME/pg-assistants-launchd/`, outside the
daemon's 0700 state directory. Linux has no supervisor: the module registers nothing and warns.

The two config hashes never match. `PG_ASSISTANTS_CONFIG_HASH` in the job is a sha256 of the
unchecked config file's store path (computed at evaluation, without building anything), while the
hash that `status` shows and `daemon_start` logs is a sha256 of the file's content, read by the
daemon. Compare like with like: the job's value with the job's value, the status hash with
`sha256sum` of the file.

## Events

The daemon writes one JSON line per event to `<state dir>/events.jsonl`, shaped
`{ts, level, event, service, assistant, session_id, pid, reason, error, uptime_s, ...}`
(`service` is `pg-assistants`):

| Event                                                                                                        | When                                                                                                                            |
| ------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------- |
| `daemon_start`                                                                                               | the daemon started (pid, version, config path and hash, the effective control and Claude dirs)                                  |
| `start`, `start_failed`, `start_stalled`                                                                     | a session was started, could not be (`step` names why), or never answered `usage`                                               |
| `adopt`                                                                                                      | a session found running when the daemon's loop started was taken over (`ladder_restored`)                                       |
| `exited`                                                                                                     | a session ended (status, signal, uptime, whether it asked to exit; output in `last-exit/<id>.txt`)                              |
| `nudge`, `interrupt`, `kill`, `force_kill`, `graceful_stop`                                                  | a ladder action worked (`reason` names the meter or the ladder)                                                                 |
| `hint_raised`, `usage_failing`, `usage_recovered`, `usage_slow`, `context_sample`                            | a hint was raised once per session; `usage` failed for 5m, 30m and 2h running, recovered, or was slow; a banded context reading |
| `message_resend`, `message_dropped`, `message_undelivered`                                                   | an owed message was re-sent, dropped because a higher rung superseded it, or still owed after five attempts                     |
| `ladder_restored`, `ladder_reset`, `ladder_state_write_failed`                                               | a ladder file was restored on adoption, the ladder was reset by a new session id, a ladder file write failed                    |
| `supervise_overrun`, `loop_silent`                                                                           | a supervision pass overran its interval; a row's loop was silent past `B`                                                       |
| `action_failed`                                                                                              | an action failed; `action` names it (a ladder action, or `list_sessions` for the orphan sweep)                                  |
| `usage_failed`, `window_mismatch`                                                                            | `usage` failed; the engine's context window differs from the configured one                                                     |
| `config_problem`                                                                                             | a global field failed validation and fell back to its default                                                                   |
| `orphan`                                                                                                     | a session no valid config entry supervises was found                                                                            |
| `orphan_cwd_hold`, `orphan_cwd_hold_expired`                                                                 | a start was held because an orphan's pane shares the assistant's directory; the hold's bound passed and the start went ahead    |
| `loop_panic`                                                                                                 | a loop panicked (with the stack); it restarts after the crash backoff                                                           |
| `status_write_failed`                                                                                        | the status file could not be written                                                                                            |
| `shutdown_signal`, `shutdown_phase`, `shutdown_complete`, `shutdown_overrun`, `loop_started`, `loop_stopped` | `x/lifecycle`'s loop and shutdown events                                                                                        |

## Configuration

TOML, rendered by the home-manager module. Durations are Go duration strings (`"30s"`, `"5m"`)
and MUST be positive; points are fractions.

```toml
tick = "1m"                   # default 1m: paces starts; an assistant MAY override it
blank_env = ["__HM_SESS_VARS_SOURCED"]   # default none: set empty in every session

[grace]                       # time-based ladder steps, for every ladder
interrupt = "5m"              # default 5m: nudge -> interrupt
kill = "2m"                   # default 2m: interrupt -> kill

[blocks]                      # fractions of the account's 5-hour or 7-day block
nudge = 0.95                  # defaults 0.95 / 0.98 / 1.00
interrupt = 0.98
kill = 1.00
unknown_reset_hold = "1h"     # default 1h; also for a reset past the block's length + 1h

[supervision]                 # how often every session is looked at
interval = "1m"               # default 1m
quota_interval = "5m"         # default 5m; at least interval

[restart]
min_uptime = "1m"             # default 1m
backoff_initial = "1m"        # default 1m
backoff_max = "30m"           # default 30m
start_timeout = "5m"          # default 5m

[paths]                       # every entry is required and absolute
tmux = "/nix/store/.../bin/tmux"
claude = "/nix/store/.../bin/claude"
pg_claude_control = "/nix/store/.../bin/pg-claude-control"
shell = "/bin/zsh"
state_dir = "/Users/<user>/.local/state/pg-assistants"
claude_json = "/Users/<user>/.claude.json"

[[assistant]]
id = "example-a"              # unique; [a-z0-9-]+; the tmux session name
name = "Example A"            # claude --name
enabled = true                # default true
model = "claude-sonnet-5-5"   # claude --model
effort = "medium"             # low, medium, high, xhigh or max
cwd = "/abs/path"             # absolute; one assistant per directory
prompt = "Resume your duties per AGENTS.md."   # first message; MUST NOT start with "-"
tick = "30s"                  # optional override: paces this assistant's starts
idle_after = "10m"            # optional; default the larger of 2 x tick and the supervision interval
env = { EXAMPLE = "value" }   # optional extra session environment
allowed_tools = ["Read(//abs/path/**)"]   # optional extra --allowed-tools rules, after Bash(pg-assistants exit)

[assistant.context]
limit = 200000                # tokens, > 0
window = 1000000              # optional; required only for a model the table does not know
nudge = 0.80                  # 0 < nudge < interrupt <= kill
interrupt = 0.95
kill = 1.00                   # default 1.00; MAY exceed 1.0
```

An assistant MAY also carry a quota, spanning sessions, as one more meter on the same ladder:

```toml
[assistant.quota]
tokens = 5000000              # exactly one of tokens and dollars
# dollars = 5.00
window = "1h"                 # rolling window, a Go duration
nudge = 0.80                  # 0 < nudge < interrupt <= kill
interrupt = 0.95
kill = 1.00                   # default 1.00
```

The daemon runs one recorder query per `quota_interval` for an assistant with a quota: assistant records whose
`cwd` is the assistant's directory or below, in the window, summed per model and counted once per
`message.id`. `tokens` is the sum of the four usage counters (input, output, cache creation, cache
read); `dollars` prices each model's tokens with the price table in `internal/quota/pricing.go`, a
copy of pa-monitor's built-in table (keep them in step; an unknown model is priced at the dearest
tier). Records written after the assistant `cd`s outside its directory are not counted. The recorder
socket is found through `PG_CLAUDE_CODE_RECORDER_SOCKET`, else its default path. A failed or
degraded read skips the quota meter for that read and logs `quota_failed` once.

Rules beyond the comments above:

- `limit * kill` MUST be strictly below the model's context window: with auto-compact off, a kill
  point at or past the window never fires. The window comes from the table of exact model ids in
  `internal/config/windows.go` (no family fallback; a `[1m]` suffix on a known id selects 1M). An
  unknown model needs `context.window`, which is accepted for any model.
- An unknown key is a problem, so a misspelt key cannot silently run on a default.
- A value that reaches tmux as an argument (`name`, `model`, `cwd`, `prompt`, an `env` value, and
  `paths.shell`, `paths.claude`, `paths.state_dir`) MUST NOT end in `\;`. tmux reads an argument
  ending in `;` as the end of a command, so the daemon sends a trailing `;` as `\;`; a value that
  already ends in `\;` cannot be passed on intact. A `;` anywhere else, or a trailing `;`, is fine.
- `cwd` MUST NOT contain `#`: tmux expands a format in the start directory (`##`, `#{...}`), and a
  directory it then cannot find silently starts the session in `$HOME`.
- Whether `cwd` exists is NOT checked here (the build sandbox cannot see it). Two `cwd` values
  that resolve to the same existing directory through a symlink count as shared; folder trust is
  read and written under the resolved directory, the key Claude looks up.
- `blank_env` lists environment variable names (`[A-Za-z_][A-Za-z0-9_]*`) that every session
  starts with set and empty. The tmux server keeps the environment of the daemon that started it,
  and the daemon runs under the operator's login shell, which has already run the startup files and
  exported their run-once guards; every session starts from the server's environment, so without
  this its own login shell would skip those files and keep the `PATH` and session variables of the
  server's start. An empty guard runs the file again. It also blanks variables meant for the
  daemon alone. An assistant's own `env` wins over a name listed here, and the daemon's fixed
  entries (`DISABLE_AUTO_COMPACT`, `PG_ASSISTANT_ID`, `PG_ASSISTANTS_STATE_DIR`, the `CLAUDE*`
  markers) cannot be blanked. A variable removed from the startup files stays in the server's
  environment until the server restarts (`tmux -L pg-assistants kill-server`).

### Module options

Every key is rendered from an option under `phillipgreenii.programs.pg-assistants`; a null option
is omitted. The module renders only the keys above (an unknown key fails the build).

| Option                                                               | Key                                          | Default                                                                                       |
| -------------------------------------------------------------------- | -------------------------------------------- | --------------------------------------------------------------------------------------------- |
| `tick`, `grace.{interrupt,kill}`                                     | `tick`, `[grace]`                            | `1m`, `5m`, `2m`                                                                              |
| `supervision.{interval,quotaInterval}`                               | `[supervision]`                              | `1m`, `5m`                                                                                    |
| `sessionBlankEnv`                                                    | `blank_env`, then the daemon-only names      | `__HM_SESS_VARS_SOURCED`, `__HM_ZSH_SESS_VARS_SOURCED`, `__NIX_DARWIN_SET_ENVIRONMENT_DONE`   |
| `blocks.{nudge,interrupt,kill,unknownResetHold}`                     | `[blocks]`                                   | 0.95, 0.98, 1.00, `1h`                                                                        |
| `restart.{minUptime,backoffInitial,backoffMax,startTimeout}`         | `[restart]`                                  | `1m`, `1m`, `30m`, `5m`                                                                       |
| (none)                                                               | `paths.tmux`, `paths.pg_claude_control`      | the `tmux` package; the `pg-claude-control` module's package                                  |
| `claudePath`                                                         | `paths.claude`                               | the `claude` of `pkgs.llm-agentsPkgs.claude-code` (what `home/programs/claude-code` installs) |
| `loginShell`                                                         | `paths.shell`                                | `/bin/zsh` (MUST be absolute; asserted)                                                       |
| (none)                                                               | `paths.state_dir`                            | `$XDG_STATE_HOME/pg-assistants`, expanded at evaluation                                       |
| `claudeJson`                                                         | `paths.claude_json`                          | `$CLAUDE_CONFIG_DIR/.claude.json` when that session variable is set, else `~/.claude.json`    |
| `assistants.<id>.{name,enabled,model,effort,cwd,prompt,tick,env}`    | `[[assistant]]` (`id` is the attribute name) | `name` the id, `enabled` true, `effort` `medium`, `tick` and `env` omitted                    |
| `assistants.<id>.idleAfter`                                          | `idle_after`                                 | null: omitted (the daemon derives it)                                                         |
| `assistants.<id>.allowedReads` (absolute paths or globs)             | `allowed_tools` (each as `Read(//<path>)`)   | omitted                                                                                       |
| `assistants.<id>.context.{limit,window,nudge,interrupt,kill}`        | `[assistant.context]`                        | `limit` required, `window` omitted, 0.80, 0.95, 1.00                                          |
| `assistants.<id>.quota.{tokens,dollars,window,nudge,interrupt,kill}` | `[assistant.quota]`                          | omitted; `window` required with one of `tokens`/`dollars`, 0.80, 0.95, 1.00                   |
| `pprof.enable`                                                       | (the agent's `PG_ASSISTANTS_PPROF_ADDR`)     | true: `<state dir>/pprof.sock`                                                                |

`blank_env` is `sessionBlankEnv` followed by the variables the launchd agent sets for the daemon
alone (`PG_ASSISTANTS_CONFIG_HASH`, `PG_ASSISTANTS_PPROF_ADDR`, `PG_ASSISTANTS_SESSION_VARS_HASH`)
and launchd's `XPC_SERVICE_NAME`; replacing `sessionBlankEnv` keeps those. The default guards are
home-manager's (`hm-session-vars.sh` returns when `__HM_SESS_VARS_SOURCED` is non-empty, and
`~/.zshenv` skips its zsh session variables when `__HM_ZSH_SESS_VARS_SOURCED` is non-empty) and
nix-darwin's (`/etc/zshenv` sources `set-environment` only when
`__NIX_DARWIN_SET_ENVIRONMENT_DONE` is empty). `context.nudge` and `context.interrupt` defaults are
the module's: the file itself has none, so a hand-written file MUST set them. Every `[paths]` entry is a literal absolute path: a `$HOME` in
`CLAUDE_CONFIG_DIR` is expanded at evaluation, because the daemon reads the file where no shell
expands anything. `model`, `cwd` and `prompt` have no default.

Where the rules apply:

- `config check` (run at build time) is strict: any problem fails it.
- The daemon isolates problems per assistant: an assistant with a problem is not started and the
  others run. A failing global field falls back to its default and is reported. Only a file that
  cannot be read or parsed, or an invalid `[paths]` entry, stops the daemon.

## After landing

What the tests cannot show, to check on the machine after a deploy:

- `pg-assistants exit` writes `<state_dir>/exit-requests/<id>`, outside the session's `cwd`. If
  Claude's Bash sandbox is ever enabled for the sessions, it would block that write, so the
  assistant could not ask to stop. The session's `--allowed-tools 'Bash(pg-assistants exit)'`
  answers only Claude's own permission prompt (sessions also run `--permission-mode dontAsk --disallowed-tools AskUserQuestion`, so a prompt is denied, never waited on; ADR 0136): any tool-approval layer in front of it (a
  `PreToolUse` hook that approves or denies Bash commands) MUST also allow `pg-assistants exit`,
  or the request is refused and the session is stopped only by the ladder's time steps.

## Development

```bash
cd packages/pg-assistants
nice -n 10 go test -p 4 ./...      # the unit tier
./update-deps.sh                   # after a dependency change: go mod tidy + gomod2nix.toml
```

The whole-module test gate is `nix build .#checks.<system>.pg-assistants-go-tests`; `nix build
.#pg-assistants` only proves the binary compiles. `TestCallsBounded` guards that every
`cmdrun.Call` in the module sets a timeout.

The real-tool tests (a real tmux server; the real launch chain, through `/bin/sh` and a `zsh`
login shell to a stand-in `claude`; the real `pg-claude-control` against a temporary session
registry and an inbox the test answers) are `integration`-tagged and run on demand in
`nix build .#integration-checks.pg-assistants-integration-tests`, never in the unit tier. To run them
by hand, point `PG_ASSISTANTS_TEST_PG_CLAUDE_CONTROL` at a `pg-claude-control` built from this
repo (`go build -o <dir>/pg-claude-control ./cmd/pg-claude-control` in `packages/pg-claude-control`)
and set `PG_ASSISTANTS_REQUIRE_TOOLS=1` so a missing tool fails instead of skipping:

```bash
PG_ASSISTANTS_REQUIRE_TOOLS=1 PG_ASSISTANTS_TEST_PG_CLAUDE_CONTROL=<dir>/pg-claude-control \
  nice -n 10 go test -p 4 -tags integration ./...
```
