# pg-claude-code-recorder heartbeat is stale

## What it means

The recorder is scraped and the host has been awake, but `last_sweep_timestamp_seconds` is older than 2700 seconds (3 times the default `sweep.interval` of 15m): the watcher safety-net sweep is not completing, so a missed FSEvents batch would not be caught (`pg-ccrec-heartbeat-stale`, warning). The rule also fires when the Prometheus self-scrape series has been absent for 10 minutes (the no-data form).

## Where to check

- `pg-claude-code-recorder status` shows the loops and their last pass.
- A pprof goroutine dump through `pprof.sock` in the state directory.
- The recorder log: `launchd-stderr.log` in the launch agent log directory (in Loki: `{service_name="pg-claude-code-recorder"} | json`).

## Possible causes

- The sweep is stuck behind a long copy or a locked database.
- `sweep.interval` was raised without raising the literal 2700 in the rule and the Go test that pins it.
- The recorder is wedged but still serving metrics (a goroutine deadlock).
- Prometheus has no self-scrape data at all (the absence arm).

## Resolution

Take the goroutine dump first, then restart the daemon. If `sweep.interval` was changed on purpose, change the literal 2700 in `rules.yaml` and the Go test together.
