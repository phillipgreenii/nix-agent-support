# pg-desk has not observed a watched source for over a day

## What it means

`pg_desk_watched_source_observed_age_seconds` has read over 86400 seconds for a backend for over 10 minutes (`pg-desk-watched-source-not-observed`, warning): the oldest watched query of that backend has had no successful feed observation, complete listing or orphan read for a day, or the series is missing while pg-desk is up. A watched open issue of that backend may differ from the tracker.

## Where to check

- `pg-desk focus show` shows the coverage header per watch query.
- The connector alerts of the backend named in the `backend` label.
- `pg_desk_watch_listing_status` shows whether listings are degraded or failed.

## Possible causes

- The connector of that backend is down, rate limited or unauthenticated.
- The watch query is invalid at the origin, so every listing fails.
- The Jira connector reports degraded auth (the rule then answers 0 instead of firing).

## Resolution

Restore the connector or fix the watch query. The alert resolves once a feed observation, complete listing or orphan read succeeds for the backend.
