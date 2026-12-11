# pg-desk watch query listing is degraded or failed

## What it means

At least one configured watch query has a persisted listing status of degraded or failed for over 30 minutes (`pg-desk-watch-listing-degraded`, warning), so the watch sets, and the focus candidate set built on them, may be incomplete. Only issue and thread queries count.

## Where to check

- `pg-desk focus show` prints the coverage header with the status per query.
- The connector alerts of the backend that serves the query.

## Possible causes

- The connector is down, rate limited or unauthenticated.
- The query is invalid at the origin or returns more rows than the connector pages.

## Resolution

Restore the connector or fix the query. The alert resolves once the next complete listing replaces the degraded status.
