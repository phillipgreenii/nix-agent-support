# pg-connector-github consumer is stuck

## What it means

`pg-conn-github-consumer-stuck` (warning): The oldest unacknowledged change row of a consumer (labels consumer and query; an unscoped consumer, one that names no query, carries query=other) is older than 15 minutes, so that consumer is not reading or acknowledging. Check the consumer process, pg_connector_github_consumer_redeliveries for a poison row, and cursor_expired lines in daemon.log.jsonl. The rule is suppressed while Prometheus's own self-scrape is sparse (the host is asleep, and the age is wall-clock) and while a pg-router host-load backoff (pg_router_producer_load_backoff) was set in the last 10 minutes, because the skipped producer ticks neither poll nor acknowledge; if it fires, neither was in force. Consumers named pg-router-settle-\* (the deferred-acknowledgement consumers of a cursor-feed source, whose cursor is held on purpose and watched by pg-router-source-frontier-age) are excluded.

## Where to check

- The daemon's state directory `$XDG_STATE_HOME/pg-connector-github/` holds `daemon.log.jsonl`; the dashboard `pg-connector-github` shows the `pg_connector_github_*` series; `pg-connector pr inspect <id>` answers through the daemon.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/github/rules.yaml`.

## Possible causes

- The consumer process is not running or not acknowledging.
- A poison change row is redelivered forever.
- The consumer's cursor expired.

## Resolution

Restart or fix the consumer named in the labels; clear a poison row; read `cursor_expired` lines in the daemon log.
