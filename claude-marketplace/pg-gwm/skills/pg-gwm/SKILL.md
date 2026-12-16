---
name: pg-gwm
description: Use when you need an isolated worktree for a change in ONE repository (not a multi-repo workforest set) and pg-gwm is configured for that repository; leases the worktree from pg-gwm, renews it while working, and releases it when done. Do NOT use for a coordinated multi-repo workforest set, or in a repository whose pg-gwm config check shows no worktree-root inside your writable paths; follow the existing worktree rules there.
---

# Leasing a worktree from pg-gwm

pg-gwm hands out git worktrees under a lease, so concurrent sessions never collide on a path or a
branch and abandoned worktrees are reclaimed safely. Use it for a single-repo worktree outside a
workforest set.

## When to use it

- Use it only in a repository whose `pg-gwm config check` shows a configured worktree-root that is
  inside your session's writable paths. Writable paths are the session's working directory plus
  `permissions.additionalDirectories` from the user settings.
- Otherwise (no configuration, root outside your writable paths, or a multi-repo change) follow the
  existing worktree rules. Do not work around the check. When you decline, say which condition failed
  (no configuration for this repository, or the worktree-root is outside your writable paths and
  which path) instead of silently falling back to another worktree mechanism.

## Lease

Choose a unique task name and use your session id as the owner:

```bash
p=$(pg-gwm lease --name <unique task name> --owner <session id> -b <branch> --ttl 4h --print=path) || stop and report
```

If the command fails, stop and report the refusal and which condition failed (quote its message); do not create a worktree by hand.

A `cd` does not carry between tool calls, so in every later command use absolute paths under `"$p"`
or `git -C "$p"`. Keep the path in your notes, because shell variables do not persist either.

## Renew

While working, renew at least every hour so the lease does not expire:

```bash
pg-gwm renew --name <task name>
```

## Finish

Commit your work, or discard it, then release:

```bash
pg-gwm release --name <task name>
```

If release refuses with `dirty`, it lists the unsaved work and the commands that resolve it. Save that
work (commit it, or discard what you do not need), then release again.

Release keeps your branch by default (`--keep-landed-branch` says so explicitly). When your work has
landed on the primary branch and you no longer need the branch, add `--remove-landed-branch`:

```bash
pg-gwm release --name <task name> --remove-landed-branch
```

The branch is deleted only if it is landed (an ancestor of the primary branch, or patch-equivalent to
it) and still at the commit pg-gwm checked. Otherwise it is kept and release still succeeds. The output
reports `branch_removed` and, when false, `branch_kept_reason`: `flag-not-given`, `not-landed`,
`checked-out-elsewhere`, `tip-moved` or `no-branch`.

Release also frees a branch it keeps: the worktree is detached at its current commit (no file changes,
no hook), so the branch can be checked out anywhere else. The output reports `branch_freed`; when it is
`false` the detach failed, the lease still ended, and the next reap frees the branch. Leasing the same
branch again takes the same worktree back and attaches the branch to it.

## Refusals

- `max-reached`: every worktree is in use. Retry once with `--wait 10m` added to the lease command; if
  it still refuses, report and stop.
- `name-held`: the name is already leased. If the lease is yours (your own earlier session), run the
  lease again with `--or-renew` (it ignores branch arguments and warns naming the current branch).
  Otherwise choose another name.
- `lease-lost`: the lease expired and the manager reclaimed the worktree. The work is not lost; follow
  "A missing worktree or an expired lease" below.

## A missing worktree or an expired lease

When a leased worktree's path is missing or its lease expired, the work is not lost. The manager
removes the worktree but keeps unsaved work on a branch named
`pg-gwm/dirty-reaped-<UTC timestamp>-<branch>-<lease name or lease id>` (the leased branch with unsafe
characters made safe, `detached` when there is none). The branch holds one commit with the subject
`adding dirty WIP` (hooks skipped, untracked files included, ignored files excluded). Checking only your
own branch or the old worktree path shows nothing and is not evidence of loss.

Operator ruling (Phillip, 2026-12-08, verbatim): "when pg-gwm reclaims, it creates a branch for the
contents, so nothing should be lost".

Lease the same branch again (`pg-gwm lease --name <task name> <branch>`, or `-b`/`-B` when you create
or reset it). When the branch still points at the commit the saved work was built on, and the saved
work is the one `adding dirty WIP` commit, the lease puts the changes back in the new worktree as
staged changes (the state `git reset --soft HEAD~1` would leave) and deletes the preserved branch and
its record. The lease output says so: JSON field `restored` (`branch`, `removed`), and a `restored:`
line in text. Several preserved branches with the same parent and tree are all removed by one restore.
A fresh lease always starts from a clean checkout, so the restore never merges with other changes.

When the branch has moved since the reap, or the preserved branch carries more than one extra commit,
nothing is restored and the preserved branch is left alone. The lease output lists each such branch in
the JSON field `preserved_unrestored` (text: `saved:` lines) with `branch`, `name`, `at`, `commits`
(extra commits), `ahead` and `behind` (how your branch compares with the commit the work was built on,
null when unknown) and `files` (the paths it touches). Resolve it by hand:

1. Run `pg-gwm preserved list`. Each entry has `branch`, `name`, `lease_id` and `at`; match on `name`,
   never by parsing the branch string.
2. Lease the preserved branch under a branch of your own:
   `pg-gwm lease --name <task name> -b <your branch> <preserved branch>`.
3. In the new worktree, check that `git log -1 --format=%s` reads `adding dirty WIP`, then run
   `git reset --soft HEAD~1` to turn the commit back into staged changes.
4. Delete the preserved branch once its work is merged in (`pg-gwm preserved prune` also deletes a
   preserved branch whose changes the primary branch already holds by patch).

Cautions:

- Never lease the preserved branch under its own name or with `-B`: lease refuses to create a
  `pg-gwm/` branch, and `pg-gwm preserved prune` will not delete a branch from under a requester.
- Run the subject check before the reset. A clean tree with unreachable commits gets a preserved
  branch with no WIP commit, and the reset would drop a real commit.
- Preservation fails, and the worktree goes `broken`, for a merge or rebase in progress or for
  submodule changes; resolve those before the lease can lapse.

## Never

Never delete, unlock or prune a pg-gwm worktree yourself (`git worktree remove`, `git worktree
unlock`, `git worktree prune`, `rm -rf`). Release it and let the manager reclaim it.
