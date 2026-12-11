# pg-desk PR lane leaves a plan residual after apply

## What it means

`pg_desk_pr_lane_residual_oldest_age_seconds{mode="apply"}` has exceeded 3600 for 15 minutes (`pg-desk-pr-residual-after-apply`, warning): at least one PR still has an action in its plan after the lane applied it (a missing anchor, or a missing review, fix-ci or conflict item). The rule reads `mode="apply"` only and is suppressed while a router pause is active.

## Where to check

- The run record names the PR; run the composed command in plan mode for it.
- `pg-desk pr show <id>` and `pg-desk pr history <id>`.

## Possible causes

- The lane applies the action but it does not take effect (a connector or permission error).
- The decider keeps planning an action the apply step cannot perform.

## Resolution

Fix what the plan-mode run shows for the PR. The alert resolves once no PR has a residual older than an hour.
