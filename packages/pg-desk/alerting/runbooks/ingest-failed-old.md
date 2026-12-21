# pg-desk has a failed-ingest entry older than 30 minutes

## What it means

`pg_desk_ingest_failed_oldest_age_seconds` has read over 1800 seconds for a backend for over 10 minutes (`pg-desk-ingest-failed-old`, warning): the oldest feed row pg-desk could not hydrate is still failing every retry. The rule also fires when the series is missing while pg-desk is up, because the store then cannot answer. A held `issue-decider` level requirement in the last 30 minutes exempts it, since no retry ran.

## Where to check

- `pg-desk doctor` lists the failing entries and their last errors; `pg_desk_ingest_failed` counts them.
- The connector alerts of the backend named in the `backend` label.

## Possible causes

- The entity was deleted or became unreadable at the origin, so every hydration fails.
- The backend connector is down or unauthenticated.
- The store cannot be read (when the series is missing).

## Resolution

Fix the connector fault, or clear the entry once the entity is confirmed gone. The threshold is fixed at 1800 seconds; `hydration.ingest_failed_max_age` governs `doctor` only. The alert resolves once no entry is older than the bound.
