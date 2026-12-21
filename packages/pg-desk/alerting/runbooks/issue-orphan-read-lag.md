# pg-desk has not read an orphaned watched issue for over 30 minutes

## What it means

`pg_desk_oldest_orphan_read_age_seconds` has read over 1800 seconds for a backend for over 10 minutes (`pg-desk-issue-orphan-read-lag`, warning): a watched issue that no watched query holds any more (an orphan) has had no successful read for 30 minutes, or the series is missing while pg-desk is up. A held `issue-decider` level requirement in the last 30 minutes exempts the rule, because no poll ran.

## Where to check

- `pg-desk doctor` lists the orphans with their last read time and error.
- The connector alerts of the backend named in the `backend` label.

## Possible causes

- The reads of the orphan fail (the issue was deleted or access was lost).
- `hydration.orphan_max_per_poll` is too small for the number of orphans, so some wait longer than 30 minutes.
- The store cannot be read (when the series is missing).

## Resolution

Fix the failing reads, or raise `hydration.orphan_max_per_poll`. The alert resolves once every orphan has been read inside the bound.
