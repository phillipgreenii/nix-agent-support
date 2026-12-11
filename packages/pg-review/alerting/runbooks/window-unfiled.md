# pg-review scheduled window not filed

## What it means

For the lens, scope and schedule on the alert, the latest scheduled window ended more than an eighth of its length ago with no Filed run, for 30 minutes (`pg-review-window-unfiled`, warning). The run was Skipped (ccpool capacity, a usage limit or a busy pool) or Failed. Catch-up retries a skipped window hourly until the next slot.

## Where to check

- Run `pg-review job status` and `pg-review job show-run <run id>` to read the cause.

## Possible causes

- The ccpool had no capacity, hit a usage limit or was busy for the whole retry period.
- The run Failed (a Failed run is not retried by catch-up).

## Not caused by

A sleeping host: the rule is gated on Prometheus scraping itself.

## Resolution

Re-run exactly that window with `pg-review job catch-up <lens> --scope <scope> --force`; a plain `pg-review job run` does not clear this alert. It resolves once a run Filed the window.
