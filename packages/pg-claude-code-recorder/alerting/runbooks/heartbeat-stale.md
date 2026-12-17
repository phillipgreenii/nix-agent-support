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

## Startup window

While the daemon starts, its metrics listener already answers, `up` is 1 and `last_sweep_timestamp_seconds` reads 0 until the first sweep completes after the start. The rule therefore excludes any evaluation where `startup_elapsed_seconds` is above 0 (it is the age of the start while it runs and 0 once the daemon serves), so a slow start (12 minutes or more) does not fire this alert. A start that never finishes is covered by `pg-ccrec-startup-stuck`; see its runbook. The heartbeat is still 0 for a short while between the end of the start and the first sweep; the 5 minute `for` absorbs that. If this alert fires right after a restart, check `startup_elapsed_seconds` and the first sweep before suspecting the sweep loop.
