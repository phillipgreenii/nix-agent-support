# pg-gwm unmanaged worktrees exist

## What it means

`pg_gwm_unmanaged_worktrees` is above 0 (`pg-gwm-unmanaged-worktrees`, warning): the last weekly audit found worktrees of a configured repository that are not locked by pg-gwm and not covered by a standing exception.

## Where to check

- `wtaudit unmanaged --repo <repo>` lists them.
- The audit log under `~/.local/state/pg-gwm-unmanaged-audit/`.
- `pg-gwm list --exceptions` shows the current exceptions.

## Possible causes

- A worktree created by hand (`git worktree add`) instead of through a pg-gwm lease.
- A repository whose exceptions list does not yet name a deliberate standing worktree.

## Resolution

Move each worktree into pg-gwm, or add an entry to the repository's exceptions in the pg-gwm config. The gauge holds its value between weekly audits, so it clears at the next audit.
