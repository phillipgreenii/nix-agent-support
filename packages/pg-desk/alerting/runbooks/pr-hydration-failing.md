# pg-desk PR hydration keeps failing or degrading

## What it means

More than 5 PR hydrations failed or came back degraded in the last 30 minutes (`pg_desk_hydration_failures_total{type="pr"}`), or `pg_desk_repeated_degraded_entities{type="pr"}` is above 0, held for 15 minutes (`pg-desk-pr-hydration-failing`, warning). The rule is suppressed while a router pause is active and needs a dense Prometheus self-scrape over the last 30 minutes.

## Where to check

- `pg-desk pr refresh <id>` for a PR in the run record, then read its class line.
- The GitHub connector alerts (the `pg-conn-github-*` rules).

## Possible causes

- The GitHub connector is rate limited, unauthenticated or down.
- A PR whose data the hydrator cannot parse (repeated degraded hydration).

## Resolution

Fix the connector fault, or the PR the refresh shows as failing. The alert resolves once failures drop to 5 or fewer per 30 minutes and no entity is repeatedly degraded.
