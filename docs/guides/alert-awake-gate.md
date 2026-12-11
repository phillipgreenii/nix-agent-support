# Gating an alert rule on the host running

A Grafana alert rule that must stay quiet while the Mac sleeps MUST gate on Prometheus's own
self-scrape of `up{job="prometheus"}`. It MUST NOT gate on the host-activity gauges
`host_power_last_wake_timestamp_seconds` or `host_power_last_sleep_timestamp_seconds`.

## Why the host-activity gauges are not an awake gate

`host_power_last_wake_timestamp_seconds{kind="full"}` means "the last user full wake". The host takes
an hourly Maintenance Sleep on AC power, which refreshes the last-sleep stamp, while full wakes are
rare. A gate of the form "last full wake is newer than last sleep" therefore read asleep for most
awake time: over 7 days it read awake for 451 of the 7566 minutes in which Prometheus scraped
normally, and for about 94 hours in a row while the host ran. Every rule that used it was muted for
most of the time the host was running.

Prometheus is suspended with the host, so its own scrape density is a direct measure of "the host is
running". A sleep or a DarkWake leaves a handful of `up{job="prometheus"}` samples, never 8 in 5
minutes.

## The gate, matched to the rule's `for`

Prometheus scrapes itself every 30 seconds, so a running host has 10 samples in 5 minutes.

| Rule shape                                        | Gate                                                                                                 |
| ------------------------------------------------- | ---------------------------------------------------------------------------------------------------- |
| `for` of minutes                                  | `and on() (sum_over_time(up{job="prometheus"}[5m]) >= 8)`                                            |
| `for` of an hour                                  | `and on() (sum_over_time(up{job="prometheus"}[1h]) >= 60)`                                           |
| windowed `increase(...[30m])`, or a settling time | `and on() (min_over_time((sum(sum_over_time(up{job="prometheus"}[5m])) or vector(0))[30m:1m]) >= 8)` |

Consequences a rule author MUST allow for:

- The gate opens about 4 minutes after a wake (8 samples at 30 seconds), so a `for` is measured
  from there.
- A rule that must read as a value rather than NoData while asleep appends
  `or (vector(0) unless on() <gate>)`, as `pg-router-sensor-stale` does.
- promtool tests for these gates MUST use `interval: 30s`; at `1m`, `sum_over_time(up[5m])` cannot
  reach 8. Each rule needs cases for asleep (self-scrape gone or sparse), awake and failing (fires)
  and wake (fires only after the gate opens and the `for` passes).

## Enforcement

Each package's alert check fails when any rule expression reads `host_power_last_wake` or
`host_power_last_sleep`: `packages/pg-router/check-alert-rules.sh` (and the Go test
`TestNoRuleGatesOnFullWakeGauges` in `packages/pg-router/internal/alertrules`),
the `alert-host-sleep` check over `packages/pg-gwm/alerting/rules.yaml` and the pg-connector structure checks
`check-alert-structure.sh` and `check-jira-alert-structure.sh` (rule S5).
