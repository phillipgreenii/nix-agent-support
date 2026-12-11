# pg-desk issue hydration keeps failing or degrading

## What it means

More than 5 issue hydrations failed or came back degraded in the last 30 minutes (`pg_desk_hydration_failures_total{type="issue"}`), or `pg_desk_repeated_degraded_entities{type="issue"}` is above 0, held for 15 minutes (`pg-desk-issue-hydration-failing`, warning). The rule is suppressed while a router pause is active and needs a dense Prometheus self-scrape over the last 30 minutes.

## Where to check

- The Jira daemon alerts (the `pg-conn-jira-*` rules) and the daemon's config hash against the running pg-desk.
- The pg-desk poll log for the failing issue keys.

## Possible causes

- The Jira connector is rate limited, unauthenticated or down.
- The daemon runs a different configuration than the running pg-desk expects.
- An issue the hydrator cannot parse (repeated degraded hydration).

## Resolution

Fix the connector or configuration fault, or the issue the poll log names. The alert resolves once failures drop to 5 or fewer per 30 minutes and no entity is repeatedly degraded.
