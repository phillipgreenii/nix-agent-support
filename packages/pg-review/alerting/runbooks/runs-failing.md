# pg-review schedule failing repeatedly

## What it means

`pg_review_consecutive_failed_runs` is 3 or more for the schedule on the alert, for 30 minutes (`pg-review-runs-failing`, warning): that many Failed runs since its last Filed run. A Filed run resets the count; a Skipped run neither adds nor resets it.

## Where to check

- Run `pg-review job status` for the schedule's state.
- Run `pg-review job show-run <id>` on the Failed runs for the failure reason.

## Possible causes

- The analyst run fails the same way each time (a provider fault, a bad configuration or a code bug).
- A dependency the run needs (the ccpool, the ledger tracker) is unavailable.

## Not caused by

A sleeping host: the rule is gated on Prometheus scraping itself.

## Resolution

Fix the failure the run reason names, then re-run the window with `pg-review job catch-up <lens> --scope <scope> --force`. The count resets when a run Filed, and the alert resolves with it.
