# pg-git-lander

A lock-safe rebase and land tool. `pg-git-lander rebase` replays a branch onto a commit; `pg-git-lander land` rebases a
branch onto its target (by default the primary branch) and fast-forwards the target to the result. Both hold the
repository's locks, so concurrent runs wait (and report `busy`) instead of colliding, and both
leave every worktree the tool switched in its starting state.

## Synopsis

```text
pg-git-lander rebase BRANCH --onto REF [--source-worktree PATH] [--work-worktree PATH] [--no-verify]
                     [--wait DURATION] [--context KEY=VALUE]... [--json]
pg-git-lander land   BRANCH [--into TARGET] [--target-worktree PATH] [--source-worktree PATH] [--work-worktree PATH]
                     [--keep-source-worktree] [--keep-source-branch] [--no-verify]
                     [--wait DURATION] [--context KEY=VALUE]... [--json]
pg-git-lander rebase [BRANCH] --continue | --skip [--no-verify] [--wait DURATION] [--json]
pg-git-lander land   [BRANCH] --continue | --skip [--no-verify] [--wait DURATION] [--json]
pg-git-lander rebase|land [BRANCH] --abort | --quit [--wait DURATION] [--json]
pg-git-lander status [BRANCH] [--stale-after DURATION] [--json]
pg-git-lander log    OP_ID | BRANCH [--tail N]
pg-git-lander config check [--file PATH] [--json]
```

- Every form accepts `--repo PATH`: any path inside the clone or one of its worktrees. Without it, land and rebase use the clone that contains the worktrees named by `--target-worktree`, `--source-worktree` and `--work-worktree` (or `PGL_TARGET_WORKTREE`, `PGL_SOURCE_WORKTREE`, `PGL_WORK_WORKTREE`), so they work from a directory outside any repository; with no worktree flag the default is the current directory. Every named path (and `--repo`, and a current directory inside a repository) MUST be in ONE git clone, compared by git common directory: two repositories, or two clones of one repository, are a usage error naming each path and its clone, before any lock is taken. A nonexistent path, or one outside a repository, is a usage error naming it. The resume flags take no worktree flags, so they need `--repo` or a current directory inside the repository.
- BRANCH and TARGET are local branch names. BRANCH equal to TARGET is a usage error.
- `--onto REF` names the commit to replay BRANCH onto, like the argument of `git rebase REF` (git's `<upstream>`), not
  like git's own `--onto` option. It accepts any commit-ish and is resolved once.
- `--wait` overrides `lock.wait` for this invocation.
- With `--continue`, `--skip`, `--abort` or `--quit`, BRANCH MAY be omitted when the current directory is the stopped
  operation's work worktree. The operation word MUST match the stopped operation (refusal `operation-mismatch`). The
  context, worktree and keep flags are not accepted, and the `PGL_*` input variables are not read: a resumed operation
  keeps its original context, roles and flags.
- Every next-step command the tool prints repeats `--repo` when the invocation used it.
- The worktree flags fall back to the variables `PGL_TARGET_WORKTREE`, `PGL_SOURCE_WORKTREE` and `PGL_WORK_WORKTREE`.

## The end state and the keep flags

Every worktree the tool switched is restored to its starting state. The exception is the source worktree (SW), which is
where BRANCH lived: a typical `land` deletes BRANCH and removes the SW, but only a worktree that was on BRANCH when the
tool started is ever removed. A spare worktree named as the SW is restored and kept.

| Flags                                         | BRANCH              | Source worktree (if it was on BRANCH) |
| --------------------------------------------- | ------------------- | ------------------------------------- |
| none                                          | deleted             | removed                               |
| `--keep-source-worktree`                      | deleted             | parked on the placeholder branch      |
| `--keep-source-branch`                        | moved to the result | removed                               |
| `--keep-source-worktree --keep-source-branch` | moved to the result | left on BRANCH, clean, at the result  |
| `rebase` (the keep flags are a usage error)   | moved to the result | left on BRANCH, clean, at the result  |

The tool refuses up front (`cwd-would-be-removed`) when the current directory is the SW and it would be removed: run
from another path, pass `--source-worktree <path>` to confirm the removal, or pass `--keep-source-worktree`. The main
worktree is never removed (`main-worktree-removal`). The SW is removed with plain `git worktree remove`, never forced;
a failure is the warning `source-worktree-not-removed` and the outcome stays `landed`.

A SW that a pg-gwm lease holds (`pg-gwm info --path` reports it managed; pg-gwm locks it, so removal could only be
refused) is never removed: it is parked on the placeholder branch like `--keep-source-worktree`, its fate is `kept`
with a reason naming the lease, there is no warning, and BRANCH is deleted as usual. The lease owner releases it
afterwards (`pg-gwm release --name <lease>`, or `pb drain release`). Without pg-gwm the check reads false.

### The placeholder

After `--keep-source-worktree` the worktree sits on `pg-git-lander/idle/<name>`. It is a parking branch based on
TARGET: nobody works in it, and it MAY be deleted.

## Outcomes and exit codes

Every invocation ends with exactly one outcome. The codes 0, 1, 2, 7 and 9 are the shared values of `x/exitcode`; 21 and 22 are app-specific. With `--json` the tool prints one JSON object on stdout; otherwise one
line, plus the exact next commands after a stop or refusal. Progress goes to stderr.

| Exit | Outcomes                                                                                              | Meaning                                                                                                                                                      |
| ---- | ----------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| 0    | `landed`, `rebased`, `up-to-date`, `nothing-to-land`, `aborted`, `quit`, `status`, `log`, `config-ok` | Done. No record of this operation remains (after `quit` the worktree and work branch remain).                                                                |
| 1    | `internal-error`                                                                                      | Unexpected failure before any lock was taken. Exit 1 never carries a branchable meaning.                                                                     |
| 2    | `usage-error`                                                                                         | Bad arguments. No change.                                                                                                                                    |
| 7    | `config-error`, `config-unrunnable`                                                                   | The configuration is invalid, or `config check` found a hook or conflict command that is not on this process's PATH (or a missing absolute path). No change. |
| 9    | `busy`                                                                                                | A lock was not obtained within the wait. Nothing changed. Always retryable.                                                                                  |
| 21   | `stopped`                                                                                             | The operation stopped and its record is `stopped`; resume with the printed next commands.                                                                    |
| 22   | `refused`                                                                                             | A precondition failed. No ref, worktree or record changed, except for `holder-died`.                                                                         |

`up-to-date` is a `rebase` whose BRANCH already contains ONTO. `nothing-to-land` is a `land` where TARGET already holds
every change of BRANCH, by ancestry or because the rebase dropped every commit as already upstream.

## Configuration

The XDG file is `$XDG_CONFIG_HOME/pg-git-lander/config.toml` (default `~/.config/pg-git-lander/config.toml`); a repo
file `.pg-git-lander.toml` is read from the tip of the relevant ref. Validate either with `pg-git-lander config check`.

| Key                         | Where     | Default                             | Meaning                                                                                                                                                                                                                                                         |
| --------------------------- | --------- | ----------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `root`                      | XDG entry | required                            | Any path inside the clone.                                                                                                                                                                                                                                      |
| `trust_repo_config`         | XDG entry | `false`                             | Run commands named in the repo file.                                                                                                                                                                                                                            |
| `ignore_repo_config`        | XDG entry | `false`                             | Skip the repo file entirely.                                                                                                                                                                                                                                    |
| `primary`                   | XDG       | `origin/HEAD`'s branch, else `main` | The default TARGET.                                                                                                                                                                                                                                             |
| `lock.lease_ttl`            | XDG       | `30s`                               | Lease length; the holder renews every third of it.                                                                                                                                                                                                              |
| `lock.wait`                 | XDG       | `60s`                               | How long a waiter waits for a live holder before `busy`.                                                                                                                                                                                                        |
| `run_git_hooks`             | all       | `true`                              | The tool's own commits run git's commit hooks; `false` passes `--no-verify` to them (and `--no-verify` of the tool implies it for one run).                                                                                                                     |
| `max_race_retries`          | all       | `2`                                 | Returns to the rebase after TARGET moved.                                                                                                                                                                                                                       |
| `revalidate`                | all       | `full`                              | `none`, `paths` or `full`: what a land does when TARGET moved while its hooks ran. `paths` keeps the hook result when the moved range touches no file the branch changes and the rebase is clean; `none` keeps it on any clean rebase; `full` reruns the hooks. |
| `max_conflict_rounds`       | all       | `10`                                | Conflict stops allowed in one operation.                                                                                                                                                                                                                        |
| `autofix.attempts`          | all       | `2`                                 | Runs per hook before a stop; 2 means one fix commit and one more passing run.                                                                                                                                                                                   |
| `hooks.<operation>.<point>` | all       | empty                               | `<operation>` is `rebase` or `land`; `<point>` is listed below.                                                                                                                                                                                                 |
| `[[conflict]]`              | all       | none                                | Conflict rules: `glob`, `run_per`, `resolve`, `verify`, `timeout`.                                                                                                                                                                                              |
| `conflict_default`          | all       | none                                | A conflict rule without `glob`, for any path no rule matches.                                                                                                                                                                                                   |

A hook entry is `{ run = [argv], timeout = duration, skip_exit_codes = [int], cwd = "worktree" | "repo", env = { }, retry_guard = [argv], host_gate = { max_load1 = n, max_compressor_pct = n, max_wait = duration } }`.
`cwd` defaults to `worktree`. A missing `timeout` is 10 minutes.

`retry_guard` is optional. When `--continue` resumes a stop whose reason was `timeout`, the tool runs the guard before
each entry that names one (same `cwd` and `env`, a fixed 1 minute limit). A guard exit of 0 lets the entry run; any other
result (non-zero, cannot start, timed out) holds the entry back and ends the run in the same retryable `timeout` stop
(detail `retry-guard`), so the next `--continue` is guarded again. A first run and a resume after any other stop reason
are never guarded, and the entry's own `timeout` is unchanged. The guard only delays a retry; it never skips an entry.

`host_gate` is optional. Before the entry runs (on the first run and on every `--continue`), the tool samples the host
and, while it is busy, waits and samples again every 15 seconds. The host is busy when the 1-minute load average is above
`max_load1`, or when the memory compressor holds more than `max_compressor_pct` percent of RAM (macOS `vm_stat` and
`hw.memsize`; where that cannot be read, the condition never holds a run back, and neither does any reading that fails).
`max_wait` is required and at least one of the two limits is. The entry's own `timeout` starts only after the gate
passes, so waiting never uses it up. When `max_wait` passes with the host still busy, the entry is NOT started and the
run ends in the retryable `host-busy` stop (detail `host-busy`; the message names the last reading); `--continue` gates
again. A caller treats `host-busy` like `transient`: re-land later, never `--no-verify`. An entry without `host_gate`
behaves exactly as without the option. An older binary that does not know the key ignores it with the
`unknown-repo-config-key` warning (repo file) and runs the entry ungated.

### Hook points

The same two names exist under `hooks.land` and `hooks.rebase`. Names say when and what:

| Point              | Runs                                                                                                                                                          | May change the tree                                                                          | A non-zero exit    |
| ------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------- | ------------------ |
| `post-rebase-fix`  | Only after a rebase that replayed commits onto a moved base; never on the fast-forward way                                                                    | Yes: autofix commits (a failing entry that changed tracked files is committed and run again) | autofix, else stop |
| `pre-merge-verify` | Immediately before the branch ref moves, on every path that moves a ref: after a rebase, on the fast-forward way, on each race retry and on each `--continue` | No: read-only                                                                                | stop               |

Every `post-rebase-fix` entry runs before any `pre-merge-verify` entry. For `rebase` (which merges nothing)
`pre-merge-verify` runs immediately before BRANCH moves to the result.

`pre-merge-verify` is read-only, and the tool enforces it: after each entry it checks git status over tracked files
(staged or unstaged) and HEAD. A tracked change or a moved HEAD stops the operation with `hook-failed` and detail
`verify-modified-tree`; if the entry also failed, the stop is `hook-failed` and the detail names both facts (for
example `exit-1+verify-modified-tree`). Before stopping, the tool restores the tracked files of its own work worktree
(`git reset --hard` to the tip the entry started from), so `--continue` re-enters clean. Untracked and ignored files
are ignored: build outputs are normal.

The environment variable `PG_GIT_LANDER_HOOK` carries the point name, and an autofix commit message reads
`style: apply post-rebase-fix fixes made during <operation>`; both take the new names only. Stop records and `--json`
name the stage `post-rebase-fix` or `pre-merge-verify`; a record written by an older version (stages `after_rebase`,
`before_move`, `after`) still resumes (`after` as clean-up: the move had already happened), and `status` and `log`
still read old events and logs.

The former keys `before`, `after_rebase`, `before_move` and `after` are configuration errors in the repo file and in
the XDG file, naming the replacement (`after_rebase` is `post-rebase-fix`, `before_move` is `pre-merge-verify`) or the
removal (`before`, `after`), the file and the line; a table that sets an old key and its replacement is an error naming
both. There is no mapping and no deprecation window: `config check` shows the error, and a land in a repo whose file
still has an old key is refused as `repo-config-error`.

Hooks run in list order. A land takes only BRANCH and the source and work worktree locks while `post-rebase-fix`
and `pre-merge-verify` run; TARGET and the destination worktree (the main worktree) are locked afterwards,
for the few seconds of the fast-forward, so a long check does not hold up other landings onto TARGET. If TARGET is still
at the tip the work branch was rebased onto, the tool fast-forwards. If it moved, `revalidate` decides whether the hook
result is reused after a clean rebase under the lock or the rebase and hooks run again; the number of such returns is
bounded by `max_race_retries` (then `race`, without having held TARGET). A TARGET still locked by another landing after
`lock.wait` ends the operation with the retryable stop `target-busy` (`--continue` goes straight to the lock step).
The tool keeps no queue: queuing is the caller's. `op_end` events carry `target_lock_wait_ms` and `target_lock_held_ms` (recorded on every exit, lock-lost stops
included). The clean-up runs holding TARGET and the destination worktree. A reuse of the hook result emits `revalidate_reuse` (not
`race_retry`), and a waiter's decision about a stopped operation emits `settle`.

### Auditing from `events.jsonl`

`.git/pg-git-lander/events.jsonl` is enough to repeat the landing audit; the figures and the fields they read:

| Figure                               | Count                                                                                                                                                            |
| ------------------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Land jobs                            | `op_start` events plus `refused` events, with `operation` = `land` (a refusal at the lock step has no `op_start` and no `op_end`)                                |
| Refused stopped-pending              | `refused` events with `reason` = `stopped-pending` (also `target-stopped`, `holder-died`, `unreadable-lock`; a busy outcome, exit 20, writes no `refused` event) |
| Exit-75 stops                        | `op_end` events with `outcome` = `stopped` and `reason` = `transient` (the `hook` event of the run has `exit` = 75)                                              |
| Settle events                        | `settle` events; `action` is `wait`, `abort`, `finish`, `lost-to-concurrent`, `refuse` or `settle-failed`                                                        |
| First stop was lock-lost at clean-up | per `branch`, the earliest `op_end` has `reason` = `lock-lost` and `stage` = `cleanup`                                                                           |

`refused` carries `outcome`, `reason`, `exit`, `lock` and the holder (`holder_op_id`, `holder_branch`, `holder_stage`,
`holder_state`); `op_end` carries `exit`, the process exit code of the invocation, besides `outcome`, `reason`,
`retryable` and `stage`.

## `--no-verify`

`--no-verify` skips every `pre-merge-verify` entry, on every race retry and every `--continue` of the run, and, for
that run, the tool's own commits (autofix, conflict resolution) and its initial `git rebase` skip git's hooks too
(`git rebase --no-verify` skips only the pre-rebase hook). It does NOT skip `post-rebase-fix`, the conflict rules and
their `verify` commands, or the built-in preconditions and move verification. `git rebase --continue`, `--skip` and the
final `git merge --ff-only` cannot carry the flag and do not get it.

| Matter          | Behaviour                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| --------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Accepted with   | `land` and `rebase` BRANCH, `--continue` and `--skip`. `--abort` and `--quit` reject it (usage error). It is not a "fresh" flag: a stopped land (which refuses a plain re-run) accepts `--continue --no-verify`.                                                                                                                                                                                                                                                                   |
| Remembered      | In the BRANCH lock record (field `no_verify`) and the operation record; sticky: a later `--continue` without the flag keeps it, and only `--abort` ends it. The record's schema number is unchanged: an older tool ignores the field and runs verify, which fails safe.                                                                                                                                                                                                            |
| `run_git_hooks` | `--no-verify` implies `run_git_hooks = false` for that run. `pre-merge-verify` hooks are not "git hooks" and are skipped by the flag, not by `run_git_hooks`.                                                                                                                                                                                                                                                                                                                      |
| Recorded        | Every outcome of the run carries the warning `verify-skipped` (reason `no-verify`, detail `N pre-merge-verify entries skipped at <tip>`, also with N = 0), which the one human line prints. The JSON field `verify_skipped` lists `{point, index, run, tip}` for each skipped entry (`skipped_hooks` is a different thing: `skip_exit_codes` skips). The log and `events.jsonl` get a `verify_skipped` event for each pass over the point (each race retry and each `--continue`). |

An agent MUST NOT pass `--no-verify` unless the operator explicitly said to for that land, just as with `git`'s own
`--no-verify`. This is policy; the tool does not refuse agents.

## A stopped operation that holds the main worktree

A stopped land keeps its worktree records, and one stopped at or after the move keeps the main (destination)
worktree record. A waiter that finds such a record acts on it (design section 8.10); there is no queue and no setting:

- a young (under 2 minutes) retryable stop, `transient` or `lock-lost` at `cleanup`, with its owner on this host: the
  waiter waits, up to `--wait`, for the owner's `--continue` (it does not check that the owner is alive; the wait is
  bounded by "young" and `--wait`);
- a `holder-died` stop whose owner process is gone: the waiter aborts it when the target had not moved (including a
  stop at `moving` whose move did not happen: it never moves someone else's branch), or finishes its clean-up when the
  move had happened (taking the record back by compare-and-swap; a waiter that loses goes back to waiting), then
  takes the lock; if that finish or abort stops again the waiter says so (branch, op id, reason) and ends
  `target-busy`, leaving a non-retryable stop that later waiters refuse at once;
- anything else (conflict, hook failure, an old stop, an owner on another host): refused at once, naming the owner's
  operation, branch, stage and age and the commands that resolve it.

`busy` and the stopped refusals carry `holder.stage`, `holder.state` and `holder.age_s` (seconds since the holder
entered its stage, or since it stopped). An agent that stops a land and cannot resolve it promptly MUST record the
problem and run `--abort` so others can land.

## The outcome object

With `--json` every outcome has every field, `null` or empty when it does not apply, so a caller parses one shape. The
object carries `schema` (1), `outcome` and `exit`, the operation (`op_id`, `operation`, `branch`, `target`, `onto`),
for a stop or refusal `reason`, `detail`, `retryable`, `stage`, `next` and `hint`, for `busy` the `holder`, the worktree
records, `branch_fate`, `worktree_fate`, `tips`, `landed_commit`, `path_taken`, `stats`, `skipped_hooks`,
`verify_skipped`, `warnings` and `log_tail`.
`pg-git-lander log OP_ID` prints the full log.

## Git call economy

A land runs on the order of 90 git processes, so the path facts that cannot change while a directory exists are
remembered per `gitexec.Git` value: `CommonDir` (`rev-parse --git-common-dir`) and `GitDir` (`rev-parse --git-dir`)
each run git once per directory and then answer from memory. Only successes are remembered, so a directory that is not
yet a repository is asked again. The worktree selector's read-only layout questions (`core.worktree`,
`core.sparseCheckout`, `rev-parse --is-inside-work-tree`) are likewise remembered per query and directory through
`LayoutFact`, because it asks them again when it re-selects under the locks. State that does change during an operation (refs, `worktree list`, `status`, lock
records) is never cached; each call still reads real git, so every behavioural assertion keeps its strength. A
scenario that needs real subprocess concurrency belongs in the integration tier (`integration/`), not in the unit
packages.

### Unit-test wall time

The per-package unit time of `internal/locks`, `internal/conflict` and `internal/oprecord` is dominated by real git
processes (about 780, 580 and 780 per package run). The state those processes read or write changes during an
operation, so no call is cached or faked. Instead every test in these packages runs with `t.Parallel()`: each test
builds its own repository under its own `t.TempDir()`, uses a fake clock and a recording `Runner`, and shares no
package state, so the git processes of different tests overlap while each test still runs against real git with its
assertions unchanged. `go test -race` stays clean. A new test in these packages MUST call `t.Parallel()` first and
MUST NOT use `t.Setenv` or `t.Chdir`.

## Installed extras

The package installs bash and zsh completions and the tldr page `pg-git-lander` (under `share/tldr/pages.common`).
