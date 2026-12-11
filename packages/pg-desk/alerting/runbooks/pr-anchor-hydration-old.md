# pg-desk has open anchors on PRs not hydrated for a week

## What it means

`pg_desk_pr_open_anchor_oldest_hydration_age_seconds` has exceeded 604800 for 30 minutes while the lane is in apply mode (`pg-desk-pr-anchor-hydration-old`, warning): a PR that has an open anchor, and that the store still shows as open, was last hydrated over 7 days ago. A lost or failed hydration of its merged or closed state leaves the store saying open. The 7 day threshold is provisional. The rule is suppressed while a router pause is active and needs a dense Prometheus self-scrape over the last hour.

## Where to check

- `pg-desk pr show <id>` for the oldest PRs and their last hydration time.

## Possible causes

- The hydration of the PR fails repeatedly (see the hydration alerts).
- The PR lane does not refresh PRs that stopped changing.

## Resolution

Run `pg-desk pr refresh <id>` for the oldest PRs. The alert resolves once every open-anchor PR has been hydrated inside the bound.
