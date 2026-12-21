# pg-desk has stale sources

## What it means

`pg_desk_sources_stale` has reported at least 1 for over 10 minutes (`pg-desk-sources-stale`, warning): a source has no successful origin fetch within its stale-after bound, or has never succeeded. Retired and abandoned ghost rows are not counted, and a Jira source whose connector reports degraded auth is excluded from the count.

## Where to check

- `pg-desk freshness` prints the per-source report.
- `pg_desk_source_age_seconds{source}` gives each source's age (a never-succeeded source has no series).
- The connector alerts of the named source (the `pg-conn-*` rules) and the router's producer alerts.

## Possible causes

- The connector of that source is down, rate limited or unauthenticated.
- The router is not polling the source (a paused router or a held issue-decider requirement suppresses this rule, so a firing alert means neither was in force).
- The source was added and never fetched.

## Resolution

Restore the connector or its credentials, or retire the source if it is gone. The alert resolves once every counted source has a fetch inside its bound.
