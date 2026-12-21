# pg-desk focus issue consumer is lagging

## What it means

The lag of the pg-router issue change-log consumer (highest issue change sequence minus the consumer cursor) has exceeded 500 for over 30 minutes (`pg-desk-focus-consumer-lag`, warning), so the focus decider is not keeping up with issue changes. The 500 threshold is provisional. A held `issue-decider` level requirement in the last 30 minutes exempts the rule, because the feed was not polled.

## Where to check

- `pg_desk_consumer_lag{type="issue",consumer="pg-router"}` over time.
- The pg-router role alerts and run record for the focus role.

## Possible causes

- The decider is slower than the rate of issue changes.
- The role fails on a change and does not advance its cursor.
- A burst of issue changes (a bulk edit at the origin).

## Resolution

Find and fix the failing change, or give the role more capacity. The alert resolves once the lag stays under the bound.
