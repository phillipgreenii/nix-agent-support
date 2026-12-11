# pg-desk-serve liveness is down

## What it means

`pg_desk_liveness` has reported 0, or has gone missing from Prometheus entirely, for over 5 minutes (`pg-desk-liveness-down`, critical): `pg-desk serve` is not answering its `/metrics` endpoint, so the desk is unreachable. The rule only evaluates while Prometheus has been scraping itself densely (at least 8 of the last 5 minutes' 10 self-scrapes), so a sleeping host does not fire it.

## Where to check

- `launchctl list com.phillipg.pg-desk-serve` shows whether the LaunchAgent is loaded and its last exit status.
- `~/Library/Logs/pg-desk-serve.log` is serve's own log; `launchd-stderr.log` beside it holds a crash trace.
- `curl -s localhost:<port>/metrics` (the port of the pg-desk-serve scrape target) shows whether the endpoint answers.

## Possible causes

- The serve process crashed or was never started after an apply.
- The process is hung (a store lock or a stuck poll) and no longer answers scrapes.
- The scrape target or port changed and Prometheus scrapes the wrong address.

## Resolution

Read the serve log for the last error, then restart the agent with `launchctl kickstart -k gui/$(id -u)/com.phillipg.pg-desk-serve`. The alert resolves once `pg_desk_liveness` reads 1 again.
