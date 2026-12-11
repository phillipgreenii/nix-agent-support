# pg-connector-github interactive work is falling behind

## What it means

`pg-conn-github-interactive-slow` (warning): The oldest overdue interactive request has been waiting more than 30 seconds for over 5 minutes, so interactive pg-connector calls are slow. Check pg_connector_github_governor_paused (a budget pause starves the queue), pg_connector_github_queue_depth and request duration, and daemon.log.jsonl.

## Where to check

- The daemon's state directory `$XDG_STATE_HOME/pg-connector-github/` holds `daemon.log.jsonl`; the dashboard `pg-connector-github` shows the `pg_connector_github_*` series; `pg-connector pr inspect <id>` answers through the daemon.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/github/rules.yaml`.

## Possible causes

- A budget pause starves the interactive queue.
- A deep queue or slow GitHub responses delay interactive calls.

## Resolution

Check the governor pause state, queue depth and request duration; clear the pause cause.
