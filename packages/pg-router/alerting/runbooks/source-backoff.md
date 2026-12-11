# pg-router event source is backing off at its reserve guard (by source)

## What it means

pg-router source <source> keeps being refused by its backend's reserve guard.

Source <source> was deliberately refused at least 3 times over the last hour (sustained 30 minutes) because its backend's API budget is below the configured reserve.

## Where to check

- Check the backend's budget (for example pg-connector-github status) and what is spending it.

## Possible causes

- This is a deliberate back-off, not a producer failure, so pg-router-source-failure-rate does not count it.
- Count = increase(pg_router_source_backoff_total[1h]).

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding.
