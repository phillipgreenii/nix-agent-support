# pg-gwm exporter is down

## What it means

Prometheus has not had a successful scrape of the pg-gwm exporter (`up{job="pg-gwm"}`) for over 10 minutes, or the series is missing altogether while Prometheus itself is scraping (`pg-gwm-exporter-down`, critical). Every other pg-gwm alert is blind while this one fires.

## Where to check

- The launchd log under `~/.local/state/pg-gwm-exporter/` for the agent `com.phillipg.pg-gwm-exporter`.
- `launchctl list com.phillipg.pg-gwm-exporter` for a process id and last exit status.
- The Prometheus targets page for the `pg-gwm` job (scrape error text).

## Possible causes

- The exporter (`pg-gwm serve`) crashed or was stopped and launchd is not restarting it.
- Its listener is not on the scraped port (a changed port or a port already in use).

## Not caused by

A sleeping host: the rule only counts while Prometheus's own self-scrape is dense.

## Resolution

Restart the agent (`launchctl kickstart -k gui/$(id -u)/com.phillipg.pg-gwm-exporter`) and read the log for the reason it stopped. The alert resolves after the next successful scrape.
