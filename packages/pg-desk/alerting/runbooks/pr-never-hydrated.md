# pg-desk has PRs that were never hydrated

## What it means

`pg_desk_pr_unhydrated` (open, not hidden, not inactive, version 0) has been above 0 for over 30 minutes, or has no series while pg-desk is up (`pg-desk-pr-never-hydrated`, warning). The PR lane is not running or not hydrating. When the series is missing the store cannot answer: it is not migrated to schema 2, or the read failed. The rule is suppressed while a router pause is active.

## Where to check

- The pr lane line of `pg-desk status` and `pg-desk doctor`.
- `pg_desk_pr_unhydrated_oldest_age_seconds` shows how long the oldest PR has waited.

## Possible causes

- The PR lane role is not dispatched or fails before hydrating.
- The connector cannot read the PR (credentials or rate limit).
- The store is not migrated to schema 2.

## Resolution

Fix the lane or connector fault the status line names, or migrate the store. The alert resolves once every open PR has been hydrated.
