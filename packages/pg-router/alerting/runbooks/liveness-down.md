# pg-router liveness is down

## What it means

pg-router daemon liveness has been down for over 5 minutes.

pg_router_liveness has reported 0, or the pg-router scrape target has been down, for over 5 minutes while the host was running (Prometheus's own scrape was dense) -- the daemon's last tick has fallen outside its liveness window, or its /metrics endpoint is unreachable.

## Where to check

- Check `pg-router status` and the com.phillipg.pg-router-daemon LaunchAgent.

## Possible causes

- A sleeping host is deliberately not counted.
- This is exactly the condition observed live in a past incident that no alert previously covered.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding.
