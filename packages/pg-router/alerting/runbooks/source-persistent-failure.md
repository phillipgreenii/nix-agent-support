# pg-router event source has not succeeded recently (by source)

## What it means

pg-router source <source> has not succeeded for <duration> of awake time.

pg-router source <source> last succeeded <duration> of awake time ago (host sleep is not counted), longer than max(3 x its expected interval, 30m) -- it is persistently failing, not a transient blip.

## Where to check

- Inspect it with: pg-router status --json | jq '.sources[]|select(.name=="<source>")|.failure' and, in Prometheus, sum by (reason)(increase(pg_router_source_failures_total{source="<source>"}[1h])).

## Possible causes

- The condition above held for the rule's `for` window; the first check names the usual cause.

## Resolution

A pg-router pause, a log-limit halt or a host sleep does NOT trigger this rule (paused passes count as not-a-failure, and sleep is not awake time); a restart resets the clock, so a still-failing source re-alerts only after the threshold plus 5m of awake time following each restart.
