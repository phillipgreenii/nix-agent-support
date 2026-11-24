// history.go: the list_history op. History comes from ONE Prometheus instant
// query returning the raw range vector ALERTS{alertstate="firing"}[7d] (a
// 7-day range query at a 30s step would exceed Prometheus' 11,000-points-
// per-series limit), never a range query and never one request per rule.
//
// Episodes: each series is one episode identity (its labels). Consecutive
// firing samples whose gap is strictly less than merge_gap (default 15m) are
// one episode, so a sleep gap does not split it; a gap of merge_gap or more
// starts a new one. started_at is the timestamp of the first sample of the run
// and ended_at that of its last sample, absent when that sample is within
// merge_gap of now (the episode is still firing). The backend keeps no state
// between calls. History can be shorter than 7 days when Prometheus' size cap
// bites.
//
// When loki_history_fallback is set, a second instant query reads
// {__name__=~"log_rule:.+"}[7d] (recording rules emitted for Loki alert rules
// whose ALERTS series are not remote-written); samples greater than 0 count as
// firing and the series name maps back to the rule_uid (log_rule: removed, _
// replaced by -).
package internal

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// historyEpisodeCap caps the episodes returned; more mark the result truncated
// and the oldest are dropped.
const historyEpisodeCap = 1000

const (
	firingQuery   = `ALERTS{alertstate="firing"}[7d]`
	logRuleQuery  = `{__name__=~"log_rule:.+"}[7d]`
	logRulePrefix = "log_rule:"
)

// ListHistory implements alert.Provider.ListHistory.
func (b *Backend) ListHistory(ctx context.Context, since, until time.Time, query schema.QueryExpr) (*schema.AlertHistoryResult, error) {
	cfg, err := decodeConfig(ctx)
	if err != nil {
		return nil, err
	}
	if until.Before(since) {
		return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "alert-alertmanager: until is before since")
	}
	sets := make([][]labelMatcher, 0, len(query))
	for _, el := range query {
		set, err := parseMatcherSet(el)
		if err != nil {
			return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "alert-alertmanager: "+err.Error())
		}
		sets = append(sets, set)
	}

	now := b.now()
	series, err := b.transport.Query(ctx, cfg.PrometheusURL, firingQuery, now)
	if err != nil {
		return nil, scriptout.WrapError(scriptout.ErrUnavailable, "alert-alertmanager: "+err.Error())
	}
	var episodes []schema.AlertEpisode
	for _, s := range series {
		samples, err := decodeSamples(s, false)
		if err != nil {
			return nil, scriptout.WrapError(scriptout.ErrUnavailable, "alert-alertmanager: "+err.Error())
		}
		ruleID := ruleUIDOf(s.Metric)
		if ruleID == "" {
			ruleID = s.Metric["alertname"]
		}
		episodes = append(episodes, episodesFromSamples(s.Metric, ruleID, samples, cfg.mergeGap, now)...)
	}
	if cfg.LokiHistoryFallback {
		logSeries, err := b.transport.Query(ctx, cfg.PrometheusURL, logRuleQuery, now)
		if err != nil {
			return nil, scriptout.WrapError(scriptout.ErrUnavailable, "alert-alertmanager: "+err.Error())
		}
		for _, s := range logSeries {
			name, ok := strings.CutPrefix(s.Metric["__name__"], logRulePrefix)
			if !ok {
				continue
			}
			samples, err := decodeSamples(s, true)
			if err != nil {
				return nil, scriptout.WrapError(scriptout.ErrUnavailable, "alert-alertmanager: "+err.Error())
			}
			ruleID := strings.ReplaceAll(name, "_", "-")
			episodes = append(episodes, episodesFromSamples(s.Metric, ruleID, samples, cfg.mergeGap, now)...)
		}
	}

	res := &schema.AlertHistoryResult{Episodes: []schema.AlertEpisode{}}
	for _, ep := range episodes {
		if !overlaps(ep, since, until) || !matchesAnyEpisode(sets, ep) {
			continue
		}
		res.Episodes = append(res.Episodes, ep)
	}
	sort.SliceStable(res.Episodes, func(i, j int) bool {
		return res.Episodes[i].StartedAt < res.Episodes[j].StartedAt
	})
	if len(res.Episodes) > historyEpisodeCap {
		res.Episodes = res.Episodes[len(res.Episodes)-historyEpisodeCap:]
		res.Truncated = true
	}
	return res, nil
}

// overlaps reports whether the episode intersects [since, until]; an episode
// with no ended_at is still firing.
func overlaps(ep schema.AlertEpisode, since, until time.Time) bool {
	start, err := time.Parse(time.RFC3339, ep.StartedAt)
	if err != nil || start.After(until) {
		return false
	}
	if ep.EndedAt == "" {
		return true
	}
	end, err := time.Parse(time.RFC3339, ep.EndedAt)
	return err == nil && !end.Before(since)
}

// matchesAnyEpisode applies the query to the episode's label view
// (attributes without the "label." prefix) plus its rule_uid.
func matchesAnyEpisode(sets [][]labelMatcher, ep schema.AlertEpisode) bool {
	labels := make(map[string]string, len(ep.Attributes)+2)
	for k, v := range ep.Attributes {
		if name, ok := strings.CutPrefix(k, "label."); ok {
			labels[name] = v
		}
	}
	if _, ok := labels["alertname"]; !ok {
		labels["alertname"] = ep.Title
	}
	return labelsMatchAny(sets, labels)
}

type sample struct{ at time.Time }

// decodeSamples decodes a series' [ts, "value"] pairs into the sample times
// that count as firing: every sample for ALERTS (value 1), only value > 0
// when positiveOnly. A structurally wrong pair is an error.
func decodeSamples(s apiSeries, positiveOnly bool) ([]sample, error) {
	out := make([]sample, 0, len(s.Values))
	for _, v := range s.Values {
		ts, err := strconv.ParseFloat(strings.TrimSpace(string(v[0])), 64)
		if err != nil {
			return nil, fmt.Errorf("malformed prometheus sample timestamp %q", string(v[0]))
		}
		valText := strings.Trim(strings.TrimSpace(string(v[1])), `"`)
		val, err := strconv.ParseFloat(valText, 64)
		if err != nil {
			return nil, fmt.Errorf("malformed prometheus sample value %q", valText)
		}
		if positiveOnly && !(val > 0) {
			continue
		}
		sec := int64(ts)
		out = append(out, sample{at: time.Unix(sec, int64((ts-float64(sec))*1e9)).UTC()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].at.Before(out[j].at) })
	return out, nil
}

// episodesFromSamples turns one series' firing samples into episodes.
func episodesFromSamples(metric map[string]string, ruleID string, samples []sample, mergeGap time.Duration, now time.Time) []schema.AlertEpisode {
	if len(samples) == 0 {
		return nil
	}
	attrs := make(map[string]string, len(metric))
	for k, v := range metric {
		if k == "alertname" || k == "alertstate" || k == "__name__" {
			continue
		}
		attrs["label."+k] = v
	}
	title := metric["alertname"]
	if title == "" {
		title = ruleID
	}
	build := func(first, last time.Time) schema.AlertEpisode {
		ep := schema.AlertEpisode{
			RuleID:     ruleID,
			Title:      title,
			StartedAt:  first.UTC().Format(time.RFC3339),
			Severity:   severityFromLabel(metric["severity"]),
			Attributes: attrs,
		}
		if now.Sub(last) >= mergeGap {
			ep.EndedAt = last.UTC().Format(time.RFC3339)
		}
		return ep
	}
	var out []schema.AlertEpisode
	first, last := samples[0].at, samples[0].at
	for _, s := range samples[1:] {
		if s.at.Sub(last) < mergeGap {
			last = s.at
			continue
		}
		out = append(out, build(first, last))
		first, last = s.at, s.at
	}
	return append(out, build(first, last))
}
