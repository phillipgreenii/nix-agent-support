# pg-desk has open anchors on merged or closed PRs

## What it means

`pg_desk_pr_stale_anchor_oldest_age_seconds` has exceeded 3600 for 10 minutes while the lane is in apply mode (`pg-desk-pr-stale-anchor`, warning): at least one open anchor belongs to a PR that the store shows as merged or closed, so the lane did not close it. The rule is suppressed while a router pause is active.

## Where to check

- `pg-desk pr show <id>` for the PR; `pg_desk_pr_stale_anchors` is the count.
- Run the composed command in plan mode to see what the decider would do.

## Possible causes

- The closure step failed for the anchor (a bead or tracker error).
- The lane did not run since the PR finished.

## Resolution

Fix the failure the plan-mode run shows, or close the anchor by hand. The alert resolves once no anchor stays open on a finished PR.
