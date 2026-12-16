# pg-gwm — state, concurrency, failures and operations

This doc owns where the manager keeps its state, how concurrent commands stay consistent, what happens
when an operation dies part-way or a worktree is damaged, how git is bounded, the scheduled reaper, and
the metrics and event log. The command is in [`lease-interface.md`](lease-interface.md); the worktree's
life is in [`worktree-lifecycle.md`](worktree-lifecycle.md).

## Stories

- **`STORY-GWM-CONCURRENT`** <!-- uuid: 2727d3bb-d400-4a54-b019-9b05e4c78d51 --> — As several
  requesters leasing, renewing and releasing in one repository at once, I want every command to see
  a consistent state and no two of us to get the same worktree or name. _(→ `JOURNEY-GWM-RACE`;
  `INV-GWM-28`, `INV-GWM-29`.)_
- **`STORY-GWM-SELF-HEAL`** <!-- uuid: 6ca6ec42-d9c2-449d-86e6-a630a57640dc --> — As the operator, I
  want an operation killed part-way, or a worktree someone deleted by hand, to be found and handled by
  the next reap without my deleting anything. _(→ `JOURNEY-GWM-BROKEN`; `INV-GWM-30`, `INV-GWM-31`.)_
- **`STORY-GWM-UNATTENDED`** <!-- uuid: e0cb4633-047b-4f0e-b3ba-e6d91e8c3dc2 --> — As the operator, I
  want expired and released worktrees reclaimed, and standby worktrees topped up, on a schedule, so
  idle repositories do not accumulate them. _(→ `JOURNEY-GWM-REAP`; `INV-GWM-32`.)_
- **`STORY-GWM-OBSERVE`** <!-- uuid: 30157244-bc0b-4c59-9ec1-66e7255998f8 --> — As the operator, I
  want metrics and an event log that show leases, reclaims, preserved work, worktrees held without an
  expiry, and broken worktrees, so I learn of a problem before a requester does. _(→
  `JOURNEY-GWM-BROKEN`; `INV-GWM-33`, `INV-GWM-34`, `INV-GWM-35`.)_

## Journeys

### `JOURNEY-GWM-RACE` — two requesters lease at once <!-- uuid: 655c8cd8-bbcd-4271-8f73-9bc1fc2e36f5 -->

**Primary actor:** `ACTOR-REQUESTER`. _Requires:_ `INV-GWM-5`, `INV-GWM-28`, `INV-GWM-29`. _Includes:_ none.

1. Two `pg-gwm lease --name potato` commands start together in one repository.
2. Each takes the repository's lock in turn (`INV-GWM-29`). The first records the lease, status
   `preparing`, which holds the name; the second sees `potato` held and fails with `name-held`
   (`INV-GWM-5`).
3. The first's slow git work (a creation or a switch) runs without holding the repository's
   lock, so a third requester's `renew` is not delayed by it (`INV-GWM-29`).

Extensions:

- 2a. The lock is not taken within `lock-wait`. The command fails with `busy` and changes nothing.
- 3a. A `renew` arrives for a lease whose worktree reap has marked `reclaiming`. It fails with
  `lease-lost` (`INV-GWM-29`, `INV-GWM-7`).

### `JOURNEY-GWM-BROKEN` — an operation died part-way <!-- uuid: 634e5a9a-5ed7-49f4-bcf6-dbacda55fd6b -->

**Primary actor:** `ACTOR-REAPER`. **Other actors:** `ACTOR-OPERATOR`, `ACTOR-HOST`. _Requires:_
`INV-GWM-30`, `INV-GWM-31`, `INV-GWM-33`. _Includes:_ none.

1. A lease was killed while creating its worktree; the worktree is `preparing` and no command is
   working on it (`INV-GWM-30`).
2. Reap marks it `broken`, retries the creation's cleanup once, and on success removes it; on failure
   it stays `broken` with its directory kept, and the broken-worktree metric rises (`INV-GWM-30`,
   `INV-GWM-33`).

Extensions:

- 1a. A person deleted a managed worktree's directory. Reap finds the registration without a
  directory, unlocks and prunes the registration, and drops the record; its branch stays (`INV-GWM-30`).
- 1b. The volume holding `worktree-root` is not mounted. Reap touches nothing in that repository and
  warns (`INV-GWM-30`).
- 2a. The worktree holds unsaved work. It is preserved first (`INV-GWM-24`).

## Invariants

- **`INV-GWM-28`** <!-- uuid: 4f5f5f42-9a50-41fc-9071-b86d8358fcd6 --> — The manager's state for a
  repository MUST live under the repository's common git directory (`<git-common-dir>/pg-gwm/`), so the
  main checkout and every worktree find the same state with no configuration. A test MUST prove that a
  command run from the main checkout, from a managed worktree and from an unmanaged worktree reads and
  writes the same state, and that the state survives `git gc` and `git worktree prune`; if git or
  another tool proves that location unsafe, the location MAY move, and this invariant with it.
  _(Operator ruling, Phillip, 2026-11-14.)_
- **`INV-GWM-29`** <!-- uuid: 40dfbc2c-78ca-4a98-a2a2-3e65aa3bb19c --> — Every change to a
  repository's state MUST happen under one exclusive per-repository lock, taken with a bounded wait
  (`lock-wait`, default 10 seconds; `busy` on timeout). Slow repository operations (creating,
  switching, cleaning, preserving, removing) MUST NOT run while that lock is held: the worktree is first
  marked `preparing`, `creating` or `reclaiming` under the lock, the operation runs outside it, and its
  outcome is recorded under the lock again. A worktree so marked MUST NOT be chosen by any other lease
  or reap. `info` and `list` MUST report it as it is. A `renew` or `release` of a lease whose worktree is
  `reclaiming` MUST fail with `lease-lost`; of a lease that is `preparing`, `renew` MUST succeed and
  `release` MUST fail with `busy`. `expire` of a `preparing` lease MUST fail with `busy` only while a
  command still works on it; once its creator is gone (`INV-GWM-30`) `expire` MUST succeed by marking
  the record `broken` and dropping the lease, so the lease can always be ended and its name freed.
- **`INV-GWM-30`** <!-- uuid: a1ee5da0-76bd-4058-8557-4ac6a2e1c8a3 --> — A worktree left `preparing`,
  `creating` or `reclaiming` with no command still working on it, or whose directory is missing while
  git still registers it, MUST be marked `broken`. "No command still working on it" MUST be decided by a
  hold that the working command keeps on that worktree for the operation's duration and that the
  operating system drops when the command dies; this is the manager's own bookkeeping and never a
  lease's liveness (`INV-GWM-11`). Reap MUST retry a `broken` worktree once (preserving unsaved work
  first, except for a worktree no lease has ever taken, which has no work to protect) and remove it on
  success, or leave it `broken` with its directory intact. A git timeout in that retry (host load, not
  damage) MUST leave the record `broken` with its directory and reason unchanged, report a warning
  and record a retry event with outcome `timeout`, never a new `broken` event, so a later reap tries again. When git no longer knows the directory (it
  holds no `.git` link, or the repository does not list it as a worktree), nothing is left for git to
  preserve and every git command inside it fails, so the retry MUST delete the leftover directory,
  prune the registration and drop the record, without running git inside it; the directory's untracked
  files are not preserved. A removal that got as far as unlocking the worktree may be killed partway (the
  reap deadline) and leave it unlocked with tracked files deleted; the manager MUST record that the
  removal started, even when the failure was a git timeout, and the next retry MUST NOT preserve such a
  worktree (any unsaved work was preserved before that removal began) but go straight to removal, so the
  deleted files are never saved as a branch of deletions and no preserved branch appears. A record that lacks that flag (written by an older build) MUST be
  treated the same way when its worktree is no longer locked and its only changes are deleted tracked
  files, with no modified, staged or untracked file, no unreachable commit and no operation in progress;
  a worktree with any real unsaved work is still preserved. The retry of a worktree whose removal
  started MUST NOT run `git worktree remove` on it, which on a large tree takes longer than the reap's
  per-item bound: it MUST unlock the worktree, stop its file-system monitor, rename its directory (an
  O(1) rename on the same volume) into the `.trash` directory under `worktree-root`, prune the
  registration and drop the record, all within one reap, so the worktree leaves the pool and stops
  counting as `broken` at once. The same rename replaces deleting the leftover directory of a worktree
  git no longer knows. A reap MUST delete the trees in `.trash` as its last step, bounded by the reap
  deadline and not by `reap-item-timeout`; a tree not finished stays for the next reap, and nothing
  else waits on it. A removal that has not started (a reclaim, or a retry of a worktree whose removal
  never started) MUST still preserve unsaved work first and then remove with git, as before. When
  several worktrees are `broken`, the retry step MUST try the one retried least recently first (one
  never retried before any that was), and MUST record each attempt, including one cut off as slow git,
  so one slow removal cannot take every reap's share of the retry step and starve the others. A missing directory
  MUST be handled by unlocking, pruning its registration and dropping its record, never by deleting a
  branch. When `worktree-root` itself is missing, reap MUST change nothing in that repository and warn.
- **`INV-GWM-31`** <!-- uuid: 890a6355-fead-4a95-9821-dbaf85814f3b --> — Every repository operation
  MUST run under a timeout (`git-timeout`, default 2 minutes; `create-git-timeout`, default 10 minutes,
  for the git call of a creation alone, so a creation blocked on a daemon fails well before
  `create-timeout`, default 30 minutes, which bounds a clean or a removal and holds the creation slot, which on a large tree outlast `git-timeout` and, killed, leave a
  half-deleted tree), in an environment that ignores any inherited variable redirecting git to
  another repository, and MUST be cancelled with SIGTERM, then SIGKILL only if git has not exited after
  a 30-second grace, because a killed git leaves a lock behind: after a SIGKILL the manager MUST remove the
  index and HEAD lock files of the worktree it holds that did not exist when that git started, MUST NOT
  remove any lock in the main checkout's git directory, and MUST count every git timeout and every
  SIGKILL per repository and record each SIGKILL as an event; a git that had to be killed leaves
  its worktree broken. A zero-byte git index lock older than `index-lock-stale-after` (default 10 minutes)
  MUST be removed before any check of that worktree for unsaved work that can change it (a dry run
  changes nothing and removes no lock), and only while the manager holds that worktree; a younger or
  non-empty lock MUST be left alone and the check retried later. A record in a creation status or broken
  that no command holds has a dead creator: it MUST NOT count toward `max`, and reap MUST stop any
  git still creating that worktree (a lease client killed with SIGKILL cannot) before removing the
  record. A lease MUST NOT start a creation while `max-concurrent-creates` (default 2: one running, one queued, since creations run one at a time) worktrees are already being prepared or created by a live command; it MUST fail with `busy` and record nothing, so a burst of requesters queues behind the pool instead of starting one checkout each. A retry of a name already being prepared is not a new creation. A removal in a reap is bounded by `reap-item-timeout` (default 5 minutes); one that
  outlasts it is left for the next reap while the reap moves on. This holds for a reap's reclaim
  removal as it does for a retry removal.
- **`INV-GWM-32`** <!-- uuid: 715fb890-c503-4988-9e55-0a239bbdfa41 --> — A scheduled job MUST run
  `pg-gwm reap --all-repos` every reaper interval (the reaper's own setting, `reaper.intervalSeconds`, default 600 seconds; it is not a per-repository key), over every repository in the
  user configuration and every repository in which a lease has been made (the manager MUST record each
  such repository in a user-level registry), single-flight per repository and bounded by a deadline,
  and MUST record each run. The deadline MUST bind git that is already running: a creation, the wait
  for the creation hold, a retry removal and a reclaim removal MUST end when the deadline passes. A
  reclaim removal that the deadline or `reap-item-timeout` ends MUST be left for a later reap and the
  run MUST move on: a timeout before the removal began returns the worktree to its prior status with a
  `reclaim-retry` event, and one after it marks the worktree `broken` with the removal recorded as
  started, for the retry step to finish; the reap MUST warn, and a reclaim ended by the deadline ends
  the repository's reap as `deadline`. The reclaim step MUST NOT have a share of the deadline as the
  retry step does: each removal is bounded by `reap-item-timeout` and every removal is progress that
  later reaps converge on, whereas a stuck retry makes none. The retry step of a reap MUST use
  at most half of the time left to the deadline when the step began: it MUST end a retry that outlasts that
  share (left for the next reap as slow git, not as a late reap) and start no further retry after it, so one stuck
  retry cannot starve the create step (the worktree being
  created is then recorded `broken` and retried by the next run, and the repository's outcome is
  `deadline`), so that one slow repository cannot delay the records of the others or its own next
  record past the stale-reaper alert's threshold. The deadline plus the reaper interval plus git's
  stop grace MUST stay under that threshold. The lease's own one-candidate reclaim (`INV-GWM-19`) complements it and MUST
  NOT replace it. A reap MUST NOT start a standby creation when less of its deadline remains than the
  create floor (default 2 minutes), because the deadline would kill it and leave a `broken` worktree;
  it MUST warn once, naming the seconds left and the floor, and leave the creation to the next reap,
  which has a fresh deadline. A reclaim (a reap's or a lease's) whose git times out before the removal
  begins, including the unsaved-work check, MUST NOT mark the worktree `broken`: it MUST return the
  worktree to the status it was reclaimed from, record a `reclaim-retry` event, and leave it for a later
  reclaim; a timeout after the removal began still marks it `broken` with the removal recorded as
  started. _(Operator ruling, Phillip, 2026-11-14: "yes".)_
- **`INV-GWM-33`** <!-- uuid: 9d1cadda-27a6-4acc-9c9e-76a1d62a15c9 --> — The manager MUST emit, per
  repository: managed worktrees by status; the age of the oldest `lease-expired` lease; the age of the
  oldest lease with no expiry; worktrees removed and kept by reap; git calls ended by a timeout or by the caller's context, and git
  calls that had to be killed; preserved branches; `broken`
  worktrees; refusals by error name; the time a lease takes (split into wait, creation and switch); the
  number of consecutive reaps of the repository that ended without completing; and
  the age of the last reaper run. It MUST have alerts for `broken` worktrees persisting, a reaper run
  older than three reaper intervals, a repository whose last 12 reaps ended without completing, and `max-reached` refusals above a configured rate. The rate is a
  literal in the alert rule file (5 an hour); the rule file is the configuration, and changing the rate is
  a one-line edit of that file. _(Plan decision 12; the operator may overrule.)_ Each alert rule MUST be
  registered with the deployment's probe, as the deployment's alert convention requires. A reap that found the
  repository unreachable counts as one that did not complete; a reap that skipped it neither counts nor
  resets the count; one run counts once however many times its entry is written.
- **`INV-GWM-34`** <!-- uuid: a867aa28-7d57-4838-a7a2-e840e583e823 --> — Every lease, renew, release,
  reclaim, preservation, creation, removal and `broken` transition MUST be recorded in an append-only
  event log under the repository's state, naming the worktree id, lease id, name, owner and outcome.
  The log MUST be rotated to a bounded size, keeping at least `tombstone-retention` of history.

## The reaper and operations interfaces

- **`INTF-GWM-REAP`** <!-- uuid: bfa8dacd-cf57-42d4-b17e-99e82a9d9879 --> — the scheduled pass. What
  crosses in: the registry of repositories and the deadline. What crosses out: per repository, the
  worktrees removed, kept, preserved and marked `broken`, and the run record. What MUST hold:
  `INV-GWM-23`, `INV-GWM-24`, `INV-GWM-30`, `INV-GWM-32`. The counterparty is `ACTOR-REAPER`.
- **`INTF-GWM-OPS`** <!-- uuid: 66e0b90f-5c51-4526-8896-90703917cd55 --> — what the operator reads:
  `list`, `preserved list`, the event log, the metrics and alerts of `INV-GWM-33` (served by the
  exporter, `pg-gwm serve`, on a loopback port at `/metrics`), the current leases of every registered
  repository (served by the same exporter at `/leases`, `INV-GWM-35`) and the reaper record
  `reaper.json` (the last run's start, end and worst outcome, and each repository's entry; the age of
  its last success feeds the stale-reaper alert). The exporter MUST answer inside the scraper's
  timeout under host load: it collects in the background, once a minute, and both routes answer from
  the last completed collection, so a request never waits on git or a state file. A collection pass
  is bounded (50 seconds, of which git-derived values such as preserved branches may use 40); a pass
  that outlives its bound is abandoned and the previous collection keeps being served, and the
  exporter's own last-success time shows how old it is. The stale-reaper alert MUST NOT fire on a
  missed scrape alone: it reads each age over the last 5 minutes, so it fires only when an age is
  over 1800 seconds or no sample exists in that whole window. What MUST
  hold: `INV-GWM-33`, `INV-GWM-34`, `INV-GWM-35`. The counterparty is `ACTOR-OPERATOR`.
