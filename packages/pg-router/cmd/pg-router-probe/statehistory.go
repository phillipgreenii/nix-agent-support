// statehistory.go: the last few alert episodes of a rule, read from
// Grafana's state history API, for the bead body's Context section.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

const (
	// historyEpisodes is how many episodes the body lists.
	historyEpisodes = 3
	// historyFetchLimit is how many state transitions are requested.
	historyFetchLimit = 200
)

// stateEpisode is one Alerting stretch of a rule: Until is zero while it is
// still ongoing.
type stateEpisode struct {
	State string
	Since time.Time
	Until time.Time
}

func (e stateEpisode) String() string {
	until := "ongoing"
	if !e.Until.IsZero() {
		until = e.Until.UTC().Format(time.RFC3339)
	}
	return fmt.Sprintf("state=%s since=%s until=%s", e.State, e.Since.UTC().Format(time.RFC3339), until)
}

type historyTransition struct {
	at      time.Time
	current string
}

// ruleHistory fetches GET /api/v1/rules/history for ruleUID and returns the
// newest historyEpisodes episodes, newest first.
func (c *grafanaClient) ruleHistory(ctx context.Context, ruleUID string) ([]stateEpisode, error) {
	q := url.Values{}
	q.Set("ruleUID", ruleUID)
	q.Set("limit", fmt.Sprint(historyFetchLimit))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		strings.TrimRight(c.baseURL, "/")+"/api/v1/rules/history?"+q.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("grafana history: build request: %w", err)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("grafana history: request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("grafana history: read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("grafana history: unexpected status %d: %s", resp.StatusCode, string(body))
	}
	return parseRuleHistory(body)
}

// parseRuleHistory decodes the state-history data frame (values[0] are
// millisecond timestamps, values[1] the transition lines) into episodes.
func parseRuleHistory(body []byte) ([]stateEpisode, error) {
	var parsed struct {
		Data struct {
			Values [][]json.RawMessage `json:"values"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("grafana history: decode response: %w", err)
	}
	if len(parsed.Data.Values) < 2 {
		return nil, nil
	}
	times, lines := parsed.Data.Values[0], parsed.Data.Values[1]
	var ts []historyTransition
	for i := 0; i < len(times) && i < len(lines); i++ {
		var ms float64
		var line struct {
			Current string `json:"current"`
		}
		if json.Unmarshal(times[i], &ms) != nil || json.Unmarshal(lines[i], &line) != nil {
			continue
		}
		ts = append(ts, historyTransition{at: time.UnixMilli(int64(ms)).UTC(), current: line.Current})
	}
	return episodesFromTransitions(ts), nil
}

func episodesFromTransitions(ts []historyTransition) []stateEpisode {
	sort.SliceStable(ts, func(i, j int) bool { return ts[i].at.Before(ts[j].at) })
	var eps []stateEpisode
	open := false
	for _, t := range ts {
		alerting := strings.HasPrefix(t.current, "Alerting")
		switch {
		case alerting && !open:
			eps = append(eps, stateEpisode{State: t.current, Since: t.at})
			open = true
		case !alerting && open:
			eps[len(eps)-1].Until = t.at
			open = false
		}
	}
	// newest first, capped
	for i, j := 0, len(eps)-1; i < j; i, j = i+1, j-1 {
		eps[i], eps[j] = eps[j], eps[i]
	}
	if len(eps) > historyEpisodes {
		eps = eps[:historyEpisodes]
	}
	return eps
}
