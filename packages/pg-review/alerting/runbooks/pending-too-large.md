# pg-review pending items above the cap

## What it means

The sum of `pg_review_pending_items` has been above 12 (the pending cap, the default `items_max_pending`) for over an hour (`pg-review-pending-too-large`, warning). Reviews are filing faster than they are ruled on, and the cap pauses filing, so new findings are waiting.

## Where to check

- Run `pg-review human pending` to list the items awaiting a ruling.
- Run `pg-review job status` to see held lenses and the pending count per lens and scope.

## Possible causes

- Findings were filed in a burst and nobody has ruled on them yet.
- The configured cap (`items_max_pending`) is low for the current review load.

## Resolution

Rule on the pending items with `pg-review human pending`. The alert resolves once the sum is at or below 12, and stays resolved for the `keep_firing_for` window. Filing resumes when the cap clears.
