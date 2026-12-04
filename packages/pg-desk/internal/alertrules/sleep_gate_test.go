package alertrules

// sleepGateG5 is the awake gate the staleness rules carry (sleep_class: staleness, for under 30m):
// Prometheus's own self-scrape must have 8 samples in the last 5 minutes, so a sleeping host (no
// scrape) empties the result, which noDataState: OK maps to Normal. The modelled expression of
// each gated rule is wrapped as `(<model>) and on() (<gate>)`.
const sleepGateG5 = ` and on() (sum_over_time(up{job="prometheus"}[5m]) >= 8)`

func gated5(model string) string { return "(" + model + ")" + sleepGateG5 }
