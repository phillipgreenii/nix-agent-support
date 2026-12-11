# pg-gwm refuses leases at max

## What it means

More than 5 lease requests in an hour were refused with `max-reached` for a repository (`pg-gwm-max-reached-rate`, warning): requesters are waiting on a full set of worktrees.

## Where to check

- `pg-gwm list` to see who holds the worktrees and their status.

## Possible causes

- Real load: more concurrent work than the configured `max`.
- Released or expired worktrees that have not been reclaimed yet.

## Not caused by

A sleeping host: the rule is gated on Prometheus's own self-scrape covering the whole hour.

## Resolution

Run `pg-gwm reap` to reclaim expired and released worktrees, and raise `max` in the pg-gwm config if the load is real.
