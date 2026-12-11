# pg-desk has hidden PRs with an open anchor

## What it means

`pg_desk_pr_open_anchors_hidden_finished` has been above 0 for 30 minutes (`pg-desk-pr-hidden-open-anchor`, info): at least one merged or closed PR carrying the hidden annotation still has an open anchor. The decider runs the closure rule for a hidden PR once it is merged or closed, so the anchor should have closed. A hidden PR that is still open is not counted. The rule is suppressed while a router pause is active.

## Where to check

- The pg-decider lane's run record for a failure on that PR.
- `pg-desk pr show <id>` for the PR.

## Possible causes

- The closure rule failed for the hidden PR.
- The lane did not run since the PR finished.

## Resolution

Fix the failure the run record shows, or close the anchor by hand. The alert resolves once no hidden finished PR has an open anchor.
