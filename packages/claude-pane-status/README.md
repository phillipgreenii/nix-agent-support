# claude-pane-status

Prints a tmux-styled status label for the Claude Code sessions in one tmux window, so the tmux
window list can show which session needs the operator:

| State   | Registry `status`                     | Colour | Meaning                               |
| ------- | ------------------------------------- | ------ | ------------------------------------- |
| waiting | `waiting` (with `waitingFor`)         | red    | needs the operator now                |
| idle    | `idle`, and any value not listed here | yellow | finished or not started, needs a look |
| working | `busy`                                | green  | nothing for the operator to do        |

Priority inside one window is waiting, then idle, then working. An unknown status value is shown
as idle, never as working, so a value this code has not seen cannot look safe.

## Architecture

```mermaid
flowchart LR
    CC["Claude Code process"] -->|writes| REG["sessions/PID.json<br/>status, name, waitingFor, tmux binding"]
    subgraph CMD["claude-pane-status --window @N"]
        SRC["source (CPS_SOURCE_FN)"] --> LIVE["liveness guard<br/>/proc/PID/stat start time"]
        LIVE --> ROLL["roll-up reducer<br/>most urgent per window"]
        ROLL --> CACHE[("cache dir<br/>win-@N files + stamp")]
        CACHE --> READ["reader (expiry check)"]
    end
    REG --> SRC
    TMUX["tmux window list<br/>#(command #{window_id})"] --> READ
    READ -->|stdout| TMUX
```

| Part                  | Pattern                  | Notes                                                                                                                                                                                     |
| --------------------- | ------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `cps_source_registry` | Strategy (replaceable)   | Any function printing the rows (fields joined by the ASCII unit separator) can replace it through `CPS_SOURCE_FN`; a recorder-backed source can be added later without touching the rest. |
| `cps_alive`           | Guard                    | Drops files left by a crashed Claude and recycled pids.                                                                                                                                   |
| `cps_rollup`          | Reducer                  | Reduces rows to one label per window and publishes them.                                                                                                                                  |
| `cps_refresh_if_due`  | Shared scan under a lock | One scan per `CPS_TTL` seconds for all windows, elected by an `mkdir` lock.                                                                                                               |
| `cps_read_window`     | Reader                   | Prints nothing when the cache is older than `CPS_EXPIRE`.                                                                                                                                 |

The hot path (cache fresh) uses bash builtins only and starts no process; a unit test runs it with an
unusable `PATH` to prove that. A scan starts a handful of processes (`jq`, `mkdir`, `mv`, `rm`).

## Failure behaviour

The command is always safe to put in a tmux format. It never writes to tmux or to Claude's files.

| Situation                          | Result                                                                   |
| ---------------------------------- | ------------------------------------------------------------------------ |
| Claude not running, no registry    | empty output, the window entry looks as it did before                    |
| tmux not running                   | the command is never called                                              |
| window without a Claude session    | empty output                                                             |
| stale registry file (dead process) | ignored                                                                  |
| corrupt registry file              | skipped; the sessions in the other files are still shown                 |
| scanner keeps failing              | the label disappears after `CPS_EXPIRE` seconds instead of staying wrong |
| a scanner died holding the lock    | the lock is reclaimed after `CPS_LOCK_STALE` seconds                     |
| jq hangs                           | abandoned after `CPS_JQ_TIMEOUT` seconds; counts as a failed scan        |
| the source keeps failing           | retried once per `CPS_TTL`, not on every call (a separate attempt time)  |

## Settings

Flags and environment variables (a flag wins). All times are whole seconds.

| Setting                                  | Default                                                                   | Meaning                             |
| ---------------------------------------- | ------------------------------------------------------------------------- | ----------------------------------- |
| `--registry-dir`                         | `$CLAUDE_CONFIG_DIR/sessions` or `~/.claude/sessions`                     | Claude's per-process registry       |
| `--cache-dir`                            | `$XDG_RUNTIME_DIR/claude-pane-status`, else `~/.cache/claude-pane-status` | scan cache                          |
| `--ttl` / `CPS_TTL`                      | 5                                                                         | how long one scan stays fresh       |
| `--expire` / `CPS_EXPIRE`                | 30                                                                        | hide the cache when older than this |
| `CPS_LOCK_STALE`                         | 15                                                                        | reclaim a lock older than this      |
| `CPS_JQ_TIMEOUT`                         | 5                                                                         | abandon a jq run after this long    |
| `CPS_COLOR_WAITING`, `_IDLE`, `_WORKING` | `#f38ba8`, `#f9e2af`, `#a6e3a1`                                           | label colours                       |
| `CPS_GLYPH_WAITING`, `_IDLE`, `_WORKING` | `⏸`, `✓`, `⚙`                                                             | label glyphs                        |
| `CPS_DETAIL`                             | `glyph`                                                                   | `full` adds name and waiting reason |

Test seams (not for normal use): `CPS_NOW` replaces the clock, `CPS_PROC_ROOT` replaces `/proc`,
`CPS_SOURCE_FN` replaces the source.

## Tests

- **Unit** (`lib/tests`, `claude-pane-status/tests`; run by the nix checks and the commit hooks): fixture
  registry files, a fake `/proc` and an injected clock. They need no tmux and no Claude, and the
  expiry, TTL and lock-reclaim cases use a clock of a few fake seconds, so none of them waits.
- **Contract** (`contract-tests`): the real tmux and the real Claude registry on this machine. Run by hand
  with `bats packages/claude-pane-status/contract-tests/` after a tmux or Claude Code upgrade. Not part of
  any nix check, hook or land gate.

## tmux wiring

`home/programs/claude-pane-status` installs the command whenever Claude Code is enabled and, where the
tmux module declares `phillipgreenii.programs.tmux.windowStatusCommands` (in the personal flake), adds
the command to every window-list entry. Where that option does not exist nothing is wired and nothing
fails. Opt out with `phillipgreenii.programs.claude-pane-status.tmux.integrate = false` or turn the command off with
`phillipgreenii.programs.claude-pane-status.enable = false`.
