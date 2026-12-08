# drain-one reference: ISOLATE detail (step 3)

Read in full when `pb drain isolate` exits non-zero, when a lease renewal reports `lease-lost`, or when you need the pg-gwm detail. `ID`, `<work-branch>` and the release policy are defined in `SKILL.md`; the exit-12 release steps are in `SKILL.md` itself.

## What the verb chose

`--isolation auto` (the default) takes the **pg-gwm path** when `pg-gwm config check` passes for the repo, the config names it and its worktree root is writable, else the **legacy path** (`.worktrees/<id>`). Never choose by hand: read `isolation=` in the output line. In the pg-gwm path pb LEASES the worktree (lease name and branch `drain/<id>`, owner `--actor`, TTL 4h, metadata `bead`, `session` and `role=drain`); the output adds `lease=<name> lease_id=<id>` and `worktree=` is the leased ABSOLUTE path, used exactly as `WT` in every brief. A redispatch of the same bead renews the lease instead of colliding with it. Nothing calls `wtdone` and nothing runs a `git worktree` removal there: pg-gwm owns the worktree. Subagents never renew, lease, release or expire.

## Refusals: read `outcome=refused reason=... next=...`

| Exit | `reason`      | `next`         | Do                                                                                                                                                                          |
| ---- | ------------- | -------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 12   | `max-reached` | `release-open` | TRANSIENT, never STUCK (pb already retried once with `--wait 10m`): run the exit-12 steps in `SKILL.md`; never remove another session's worktree to free a slot.            |
| 11   | `conflict`    | `stuck`        | The lease name is held by another owner, or the branch is checked out elsewhere (pb already passes `--or-renew`): force nothing, route to STUCK.                            |
| 1    | `git-timeout` | `retry`        | Machine-level fsmonitor or fseventsd contention; pb removed only what that call created. Retry once the load clears; do NOT kill processes by pattern or change git config. |
| 1    | `lease-lost`  | `reisolate`    | The lapse preserved the work on a `pg-gwm/dirty-reaped-*` branch. pb re-leases it under `drain/<id>` only when no commit would be dropped; else the bead goes to STUCK.     |
| 1    | `other`       | `none`         | Transient versus genuine per the rules: back off and retry transient infra failures, route a repeatable one to STUCK.                                                       |

A renew that reports `lease-lost` (`pb drain renew` exit 25, `next=isolate`) is handled like the `lease-lost` row: run `pb drain isolate` again.

A missing worktree path, or a `drain/<id>` branch with no commits where a report promised staged work, is the same lapse: re-run `pb drain isolate` (it re-leases the preserved branch), and MUST NOT write "lost" anywhere before running `pg-gwm preserved list` and matching on `name`. The manual recipe is in the `pg-gwm` skill, section "A missing worktree or an expired lease".

## Hooks and the stray `core.worktree`

`pb drain isolate` asks `pg-hooks status --porcelain` about the hooks and writes nothing into the worktree: git runs the hooks from the shared common dir. `precommit=` is `bundle` (hooks run and are current), `n/a` (`pg-hooks` does not apply to the clone: say nothing about hooks to the subagent and do not suggest a reinstall), or `stale`, `missing` or `broken` (`missing` also covers `pg-hooks` absent), meaning the commit's own hook run will NOT happen as the repo intends (the stubs print one `pg-hooks:` notice and exit 0): tell the implementer the commit gate is not in force rather than let it report hooks as passed.

A `pb: warning: core.worktree set in canonical config` line on stderr (exit still 0) means the canonical clone's `.git/config` carries a stray `core.worktree`: git will report a phantom dirty tree there and the lander will halt at FF-0a. Proceed with the work, do NOT clear the key (R-3), and report it to the operator.
