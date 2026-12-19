package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const probeQuery = `count(last_over_time(up[5m]))`

// freshnessQuery is the age in seconds of the newest rule-group evaluation.
// It uses max across groups, not a per-group minimum, because some groups
// evaluate every minute. An absent metric yields an empty result.
const freshnessQuery = `time() - max(prometheus_rule_group_last_evaluation_timestamp_seconds)`

// queryScalar runs an instant query and returns the first sample value. Any
// failure (refused, timeout, non-200, empty, unparsable) returns ok=false.
func queryScalar(base, query string, timeout time.Duration) (float64, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	u := base + "/api/v1/query?query=" + url.QueryEscape(query)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return 0, false
	}
	var body struct {
		Data struct {
			Result []struct {
				Value []any `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if json.NewDecoder(resp.Body).Decode(&body) != nil {
		return 0, false
	}
	for _, r := range body.Data.Result {
		if len(r.Value) == 2 {
			if s, ok := r.Value[1].(string); ok {
				if v, err := strconv.ParseFloat(s, 64); err == nil {
					return v, true
				}
			}
		}
	}
	return 0, false
}

// promHasSamples asks Prometheus whether any job reported a sample in the last
// five minutes. Any failure means "no samples": that is the condition being
// detected.
func promHasSamples(base string, timeout time.Duration) bool {
	v, ok := queryScalar(base, probeQuery, timeout)
	return ok && v > 0
}

// promRulesFresh reports whether rule evaluation ran within bound. A wedged
// rule engine keeps answering the up probe while no alert can fire. Failure,
// an absent metric, or an age above bound all read as stale.
func promRulesFresh(base string, bound, timeout time.Duration) bool {
	age, ok := queryScalar(base, freshnessQuery, timeout)
	return ok && age <= bound.Seconds()
}
