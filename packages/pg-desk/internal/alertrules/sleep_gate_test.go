package alertrules

// sleepGateG5 is the awake gate the staleness rules carry (sleep_class: staleness, for under 30m):
// Prometheus's own self-scrape must have 8 samples in the last 5 minutes, so a sleeping host (no
// scrape) empties the result, which noDataState: OK maps to Normal. The modelled expression of
// each gated rule is wrapped as `(<model>) and on() (<gate>)`.
const sleepGateG5 = ` and on() (sum_over_time(up{job="prometheus"}[5m]) >= 8)`

// sleepGateG30 is the stricter awake gate of the rules that wait on a router poll: the
// self-scrape must have been fully present for the whole last 30 minutes (a subquery minimum
// over 1m steps, a missing sum counting as 0). The modelled expression is wrapped like gated5.
const sleepGateG30 = ` and on() (min_over_time((sum(sum_over_time(up{job="prometheus"}[5m])) or vector(0))[30m:1m]) >= 8)`

// sleepGateG1h is the consumer-lag rule's gate: 60 self-scrape samples in the last hour.
const sleepGateG1h = ` and on() (sum_over_time(up{job="prometheus"}[1h]) >= 60)`

func gated30(model string) string { return "(" + model + ")" + sleepGateG30 }

func gated1h(model string) string { return "(" + model + ")" + sleepGateG1h }

func gated5(model string) string { return "(" + model + ")" + sleepGateG5 }
