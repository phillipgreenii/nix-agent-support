# pg-router sensor pulls are failing (by sensor)

## What it means

more than 30 percent of a pg-router sensor pulls failed over 15 minutes.

The ratio of pg_router_sensor_pull_failures_total to pg_router_sensor_pull_total for the sensor in this alert's sensor label stayed above 0.3 over 15 minutes.

## Where to check

- `pg-router status` and the router log for the condition named above.

## Possible causes

- Break it down by reason (deadline, exit, malformed, rejected) with sum by (reason)(increase(pg_router_sensor_pull_failures_total[15m])) and run the sensor by hand with its --raw flag.

## Resolution

The rule only evaluates while the host is running: it is gated on sum_over_time(up{job="prometheus"}[5m]) >= 8, so a sleeping host or a closed lid does not alert.
