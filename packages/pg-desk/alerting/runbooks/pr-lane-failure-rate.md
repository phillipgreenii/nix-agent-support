# pg-desk PR lane runs keep failing

## What it means

More than 5 PR lane runs of one stage and class (other than `unauthenticated` and `decide_failed`) failed in the last hour, held for 15 minutes (`pg-desk-pr-lane-failure-rate`, warning). `transient` is the only signal that a delivery failed every router attempt; `not_found`, `degraded`, `unhydrated`, `hydrate_error` and `decide_partial` name what failed. The rule is suppressed while a router pause is active.

## Where to check

- `pr-change-runs.jsonl` in the pg-pr-change state directory names the PRs.
- The `stage` and `class` labels of the alert.

## Possible causes

- The connector or the router delivery fails intermittently (class `transient`).
- PRs were deleted or became unreadable (class `not_found`).
- A hydration or decider fault on specific PRs.

## Resolution

Run the composed command by hand in plan mode for a PR named in the run record and fix the failure it shows. The alert resolves once the failures fall to 5 or fewer per hour.
