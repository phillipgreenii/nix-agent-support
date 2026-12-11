# pg-desk PR lane run failed hard

## What it means

`pg_desk_pr_lane_runs_total` with class `unauthenticated` or `decide_failed` increased in the last 10 minutes, or first appeared already above 0 (`pg-desk-pr-lane-hard-failure`, warning; there is no `for` hold). `unauthenticated` means the connector has no valid credentials, so nothing hydrates; `decide_failed` means the decider itself failed on a PR. The rule is suppressed while a router pause is active.

## Where to check

- `pr-change-runs.jsonl` in the pg-pr-change state directory names the PRs and classes.
- The `stage` and `class` labels of the alert.

## Possible causes

- The GitHub credentials expired or were revoked (class `unauthenticated`).
- A decider bug or a malformed PR record (class `decide_failed`).

## Resolution

Renew the credentials, or run the composed command by hand in plan mode for the PR in the run record and fix the failure it shows. The alert resolves once no hard-failure run occurs for 10 minutes.
