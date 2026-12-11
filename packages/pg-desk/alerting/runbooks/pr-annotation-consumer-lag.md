# pg-desk pr annotation feed is lagging

## What it means

`pg_desk_consumer_lag` for type `pr` and consumer `annotations:pr-lane` has exceeded 50 for over 30 minutes (`pg-desk-pr-annotation-consumer-lag`, warning): annotation changes (hide, unhide, wip, annotate, suppress, feedback, force-review) are not reaching the pr-change role. The `desk-pr-annotations` query is failing or never runs. An empty poll counts as a success to the router source alerts, so this lag is the only signal of a stuck feed. It is suppressed while a router pause is active and after a producer backoff in the last 10 minutes.

## Where to check

- `pg_desk_consumer_lag{type="pr",consumer="annotations:pr-lane"}` over time.
- The pg-router run record for the `desk-pr-annotations` query.

## Possible causes

- The query fails (a pg-desk verb error) or its source is not bound.
- The feed verb stopped advancing its cursor.

## Resolution

Run the `desk-pr-annotations` query by hand and fix the error it shows. The alert resolves once the lag drops under 50.
