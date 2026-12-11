# pg-router sensor has not reported (by sensor)

## What it means

a pg-router sensor has not reported for over 10 minutes while the host was awake.

pg_router_sensor_last_observed_age_seconds has been above 600 for over 5 minutes for the sensor in this alerts sensor label, or no sensor series exists while the host is awake, so the levels that sensor reports are held on their last reading or have fallen back.

## Where to check

- pg_router_sensor_last_observed_age_seconds has been above 600 for over 5 minutes for the sensor in this alerts sensor label, or no sensor series exists while the host is awake, so the levels that sensor reports are held on their last reading or have fallen back.
- Check pg-router level list for the stale resources and pg-router level refresh to pull them again.

## Possible causes

- A sleeping host is not counted.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding.
