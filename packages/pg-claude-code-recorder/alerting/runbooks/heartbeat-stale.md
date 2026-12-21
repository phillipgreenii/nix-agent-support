# pg-claude-code-recorder heartbeat is stale

## What it means

The recorder is scraped and the host has been awake, but `last_sweep_timestamp_seconds` is older than 2700 seconds (3 times the default `sweep.interval` of 15m): the watcher safety-net sweep is not completing, so a missed FSEvents batch would not be caught (`pg-ccrec-heartbeat-stale`, warning). The rule also fires when the recorder's own `last_sweep_timestamp_seconds` series has been absent for 10 minutes while the host is awake (the no-data form, gated by the same dense self-scrape check).

## Wake behaviour

On a sleeping host Prometheus evaluates rules only during brief wakes, and the first evaluation after a sleep longer than 10 minutes runs before the first post-wake self-scrape, so every series (including the recorder's) is absent at that instant. The rule is gated on a dense Prometheus self-scrape (8 of the last 5 minutes' 10 samples), which is empty at such an instant, so a wake evaluation never fires or advances this alert. With no data at all (no self-scrape either) the rule stays quiet.

Prometheus self-absence is not alerted by this rule. It is alerted by `prometheus-self-liveness` (in the nix-support-apps observability signals alerting rules) and by the `pg-router-heartbeat` rule-evaluation freshness probe.

## Where to check

- `pg-claude-code-recorder status` shows the loops and their last pass.
- A pprof goroutine dump through `pprof.sock` in the state directory.
- The recorder log: `launchd-stderr.log` in the launch agent log directory (in Loki: `{service_name="pg-claude-code-recorder"} | json`).

## Possible causes

- The sweep is stuck behind a long copy or a locked database.
- `sweep.interval` was raised without raising the literal 2700 in the rule and the Go test that pins it.
- The recorder is wedged but still serving metrics (a goroutine deadlock).
- The recorder's sweep series is absent while the host is awake and Prometheus is scraping itself densely (the absence arm): the daemon is up but not exporting the metric, or its target is gone.

## Resolution

Take the goroutine dump first, then restart the daemon. If `sweep.interval` was changed on purpose, change the literal 2700 in `rules.yaml` and the Go test together.

## Startup window

While the daemon starts, its metrics listener already answers, `up` is 1 and `last_sweep_timestamp_seconds` reads 0 until the first sweep completes after the start. The rule therefore excludes any evaluation where `startup_elapsed_seconds` is above 0 (it is the age of the start while it runs and 0 once the daemon serves), so a slow start (12 minutes or more) does not fire this alert. A start that never finishes is covered by `pg-ccrec-startup-stuck`; see its runbook. The heartbeat is still 0 for a short while between the end of the start and the first sweep; the 5 minute `for` absorbs that. If this alert fires right after a restart, check `startup_elapsed_seconds` and the first sweep before suspecting the sweep loop.
