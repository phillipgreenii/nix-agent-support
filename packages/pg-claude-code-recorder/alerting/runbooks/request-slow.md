# pg-claude-code-recorder requests are slow

## What it means

Over 2 percent of the recorder requests took longer than 10 seconds in the last hour (with at least 50 requests): reads from the recorder client are slow (`pg-ccrec-request-slow`, warning).

## Where to check

- The query duration panels of the recorder dashboard (per op).
- The recorder log: `launchd-stderr.log` in the launch agent log directory (in Loki: `{service_name="pg-claude-code-recorder"} | json`).

## Possible causes

- A heavy scan across the copies (a substring search over a large archive).
- The daemon is busy with a rebuild or a settle pass.
- Host contention.

## Resolution

Find the slow op from the dashboard, narrow the requesting tool or query, and wait for a rebuild to finish. The share falls as the hour window moves on.
