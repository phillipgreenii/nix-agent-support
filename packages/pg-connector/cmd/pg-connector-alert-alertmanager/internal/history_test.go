package internal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

var histNow = time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC)

// mkSeries builds a series with samples at the given offsets (minutes) from
// base, each with value "1" (or the given values).
func mkSeries(metric map[string]string, base time.Time, minutes []int, values ...string) apiSeries {
	s := apiSeries{Metric: metric}
	for i, m := range minutes {
		v := "1"
		if i < len(values) {
			v = values[i]
		}
		ts := fmt.Sprintf("%d", base.Add(time.Duration(m)*time.Minute).Unix())
		s.Values = append(s.Values, [2]json.RawMessage{json.RawMessage(ts), json.RawMessage(`"` + v + `"`)})
	}
	return s
}

func histBackend(series ...apiSeries) (*Backend, *stubTransport) {
	st := &stubTransport{series: map[string][]apiSeries{firingQuery: series}}
	b := New(st)
	b.now = func() time.Time { return histNow }
	return b, st
}

var wide = struct{ since, until time.Time }{histNow.Add(-7 * 24 * time.Hour), histNow}

func firingMetric(extra map[string]string) map[string]string {
	m := map[string]string{"__name__": "ALERTS", "alertstate": "firing", "alertname": "DiskFull", "rule_uid": "disk-full", "severity": "critical", "host": "web-1"}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

func TestListHistory_OneInstantQueryAndEpisodeShape(t *testing.T) {
	base := histNow.Add(-10 * time.Hour)
	b, st := histBackend(mkSeries(firingMetric(nil), base, []int{0, 1, 2}))
	res, err := b.ListHistory(cfgCtx(t, nil), wide.since, wide.until, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{`ALERTS{alertstate="firing"}[7d]`}; !reflect.DeepEqual(st.queries, want) {
		t.Fatalf("queries = %v, want exactly one instant query %v", st.queries, want)
	}
	if len(res.Episodes) != 1 {
		t.Fatalf("episodes = %+v", res.Episodes)
	}
	ep := res.Episodes[0]
	if ep.RuleID != "disk-full" || ep.Title != "DiskFull" || ep.Severity != schema.SeverityCritical ||
		ep.StartedAt != base.Format(time.RFC3339) || ep.EndedAt != base.Add(2*time.Minute).Format(time.RFC3339) {
		t.Fatalf("episode = %+v", ep)
	}
	wantAttrs := map[string]string{"label.rule_uid": "disk-full", "label.severity": "critical", "label.host": "web-1"}
	if !reflect.DeepEqual(ep.Attributes, wantAttrs) {
		t.Fatalf("attributes = %v, want %v (no alertname/alertstate/__name__)", ep.Attributes, wantAttrs)
	}
}

func TestListHistory_GapMergeBoundary(t *testing.T) {
	base := histNow.Add(-10 * time.Hour)
	tests := []struct {
		name     string
		minutes  []int
		episodes int
	}{
		{"gap just under merge_gap merges", []int{0, 14}, 1},
		{"gap equal to merge_gap splits", []int{0, 15}, 2},
		{"gap over merge_gap splits", []int{0, 16}, 2},
		{"merge chains across many small gaps", []int{0, 10, 20, 30}, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b, _ := histBackend(mkSeries(firingMetric(nil), base, tc.minutes))
			res, err := b.ListHistory(cfgCtx(t, nil), wide.since, wide.until, nil)
			if err != nil || len(res.Episodes) != tc.episodes {
				t.Fatalf("episodes = %+v err = %v, want %d", res.Episodes, err, tc.episodes)
			}
		})
	}
}

func TestListHistory_EndedAtAbsentWhenLastSampleWithinMergeGapOfNow(t *testing.T) {
	cases := []struct {
		name      string
		lastAgo   time.Duration
		wantEnded bool
	}{
		{"last sample 1m ago is ongoing", time.Minute, false},
		{"last sample 14m ago is ongoing", 14 * time.Minute, false},
		{"last sample exactly merge_gap ago has ended", 15 * time.Minute, true},
		{"last sample long ago has ended", time.Hour, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			last := histNow.Add(-tc.lastAgo)
			b, _ := histBackend(mkSeries(firingMetric(nil), last.Add(-5*time.Minute), []int{0, 5}))
			res, err := b.ListHistory(cfgCtx(t, nil), wide.since, wide.until, nil)
			if err != nil || len(res.Episodes) != 1 {
				t.Fatalf("res = %+v err = %v", res, err)
			}
			if got := res.Episodes[0].EndedAt != ""; got != tc.wantEnded {
				t.Fatalf("ended_at = %q, wantEnded %v", res.Episodes[0].EndedAt, tc.wantEnded)
			}
		})
	}
}

func TestListHistory_MergeGapConfigurable(t *testing.T) {
	base := histNow.Add(-10 * time.Hour)
	b, _ := histBackend(mkSeries(firingMetric(nil), base, []int{0, 20}))
	res, err := b.ListHistory(cfgCtx(t, map[string]any{"merge_gap": "30m"}), wide.since, wide.until, nil)
	if err != nil || len(res.Episodes) != 1 {
		t.Fatalf("episodes = %+v err = %v", res.Episodes, err)
	}
}

func TestListHistory_RuleIDFallsBackToAlertnameAndSeriesStaySeparate(t *testing.T) {
	base := histNow.Add(-10 * time.Hour)
	noUID := firingMetric(nil)
	delete(noUID, "rule_uid")
	b, _ := histBackend(
		mkSeries(noUID, base, []int{0}),
		mkSeries(firingMetric(map[string]string{"host": "web-2"}), base.Add(time.Hour), []int{0}),
	)
	res, err := b.ListHistory(cfgCtx(t, nil), wide.since, wide.until, nil)
	if err != nil || len(res.Episodes) != 2 {
		t.Fatalf("episodes = %+v err = %v", res.Episodes, err)
	}
	if res.Episodes[0].RuleID != "DiskFull" || res.Episodes[1].RuleID != "disk-full" {
		t.Fatalf("rule ids = %q, %q", res.Episodes[0].RuleID, res.Episodes[1].RuleID)
	}
}

func TestListHistory_WindowAndQueryFilter(t *testing.T) {
	base := histNow.Add(-48 * time.Hour)
	b, _ := histBackend(
		mkSeries(firingMetric(nil), base, []int{0}),
		mkSeries(firingMetric(map[string]string{"host": "web-2", "severity": "warning"}), histNow.Add(-2*time.Hour), []int{0}),
	)
	res, err := b.ListHistory(cfgCtx(t, nil), histNow.Add(-24*time.Hour), histNow, nil)
	if err != nil || len(res.Episodes) != 1 || res.Episodes[0].Attributes["label.host"] != "web-2" {
		t.Fatalf("window: %+v err = %v", res.Episodes, err)
	}
	res, err = b.ListHistory(cfgCtx(t, nil), wide.since, wide.until, schema.QueryExpr{`{severity="critical"}`})
	if err != nil || len(res.Episodes) != 1 || res.Episodes[0].Attributes["label.host"] != "web-1" {
		t.Fatalf("query: %+v err = %v", res.Episodes, err)
	}
	res, err = b.ListHistory(cfgCtx(t, nil), wide.since, wide.until, schema.QueryExpr{`{alertname="DiskFull"}`})
	if err != nil || len(res.Episodes) != 2 {
		t.Fatalf("alertname query: %+v err = %v", res.Episodes, err)
	}
	if _, err := b.ListHistory(cfgCtx(t, nil), histNow, histNow.Add(-time.Hour), nil); !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Fatalf("until before since err = %v", err)
	}
	if _, err := b.ListHistory(cfgCtx(t, nil), wide.since, wide.until, schema.QueryExpr{`{bad`}); !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Fatalf("bad matcher err = %v", err)
	}
}

func TestListHistory_EpisodeCapKeepsNewestAndTruncates(t *testing.T) {
	var series []apiSeries
	base := histNow.Add(-6 * 24 * time.Hour)
	for i := 0; i < historyEpisodeCap+5; i++ {
		series = append(series, mkSeries(firingMetric(map[string]string{"host": fmt.Sprintf("h%04d", i)}), base.Add(time.Duration(i)*time.Minute), []int{0}))
	}
	b, _ := histBackend(series...)
	res, err := b.ListHistory(cfgCtx(t, nil), wide.since, wide.until, nil)
	if err != nil || len(res.Episodes) != historyEpisodeCap || !res.Truncated {
		t.Fatalf("len = %d truncated = %v err = %v", len(res.Episodes), res.Truncated, err)
	}
	if res.Episodes[0].Attributes["label.host"] != "h0005" {
		t.Fatalf("oldest kept = %q, want the oldest 5 dropped", res.Episodes[0].Attributes["label.host"])
	}
}

func TestListHistory_FailuresAreUnavailable(t *testing.T) {
	b, st := histBackend()
	st.queryErr = errors.New("down")
	if _, err := b.ListHistory(cfgCtx(t, nil), wide.since, wide.until, nil); !errors.Is(err, scriptout.ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	st.queryErr = nil
	st.series = map[string][]apiSeries{firingQuery: {{Metric: firingMetric(nil), Values: [][2]json.RawMessage{{json.RawMessage(`"x"`), json.RawMessage(`"1"`)}}}}}
	if _, err := b.ListHistory(cfgCtx(t, nil), wide.since, wide.until, nil); !errors.Is(err, scriptout.ErrUnavailable) {
		t.Fatalf("bad timestamp err = %v", err)
	}
	st.series = map[string][]apiSeries{firingQuery: {{Metric: firingMetric(nil), Values: [][2]json.RawMessage{{json.RawMessage(`1790816400`), json.RawMessage(`"nan?"`)}}}}}
	if _, err := b.ListHistory(cfgCtx(t, nil), wide.since, wide.until, nil); !errors.Is(err, scriptout.ErrUnavailable) {
		t.Fatalf("bad value err = %v", err)
	}
	res, err := histBackendEmpty().ListHistory(cfgCtx(t, nil), wide.since, wide.until, nil)
	if err != nil || res.Episodes == nil || len(res.Episodes) != 0 {
		t.Fatalf("empty = %+v err = %v", res, err)
	}
}

func histBackendEmpty() *Backend { b, _ := histBackend(); return b }

func TestListHistory_LokiFallback(t *testing.T) {
	base := histNow.Add(-10 * time.Hour)
	logSeries := mkSeries(map[string]string{"__name__": "log_rule:loki_err_rate", "severity": "warning", "job": "x"}, base, []int{0, 1, 2, 3, 4}, "0", "1", "2", "0", "1")
	st := &stubTransport{series: map[string][]apiSeries{
		firingQuery:  nil,
		logRuleQuery: {logSeries, {Metric: map[string]string{"__name__": "other_metric"}}},
	}}
	b := New(st)
	b.now = func() time.Time { return histNow }

	res, err := b.ListHistory(cfgCtx(t, nil), wide.since, wide.until, nil)
	if err != nil || len(res.Episodes) != 0 || !reflect.DeepEqual(st.queries, []string{firingQuery}) {
		t.Fatalf("fallback off: %+v err = %v queries = %v", res.Episodes, err, st.queries)
	}

	st.queries = nil
	res, err = b.ListHistory(cfgCtx(t, map[string]any{"loki_history_fallback": true}), wide.since, wide.until, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(st.queries, []string{firingQuery, logRuleQuery}) {
		t.Fatalf("queries = %v", st.queries)
	}
	// Samples 0 and 3 are zero (not firing): minutes 1,2 are one run (gap 1m), minute 4 a second run? gap 2m < 15m merges.
	if len(res.Episodes) != 1 {
		t.Fatalf("episodes = %+v", res.Episodes)
	}
	ep := res.Episodes[0]
	if ep.RuleID != "loki-err-rate" || ep.Title != "loki-err-rate" || ep.Severity != schema.SeverityMedium ||
		ep.StartedAt != base.Add(time.Minute).Format(time.RFC3339) || ep.EndedAt != base.Add(4*time.Minute).Format(time.RFC3339) {
		t.Fatalf("episode = %+v", ep)
	}
	if _, has := ep.Attributes["label.__name__"]; has || ep.Attributes["label.job"] != "x" {
		t.Fatalf("attributes = %v", ep.Attributes)
	}

	st.queryErr = errors.New("down")
	if _, err := b.ListHistory(cfgCtx(t, map[string]any{"loki_history_fallback": true}), wide.since, wide.until, nil); !errors.Is(err, scriptout.ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
}

func TestListHistory_LokiFallbackSecondQueryFailureIsUnavailable(t *testing.T) {
	st := &stubTransport{series: map[string][]apiSeries{firingQuery: nil}}
	b := New(&failSecond{stubTransport: st})
	b.now = func() time.Time { return histNow }
	if _, err := b.ListHistory(cfgCtx(t, map[string]any{"loki_history_fallback": true}), wide.since, wide.until, nil); !errors.Is(err, scriptout.ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
}

type failSecond struct{ *stubTransport }

func (f *failSecond) Query(ctx context.Context, u, q string, at time.Time) ([]apiSeries, error) {
	if q == logRuleQuery {
		return nil, errors.New("boom")
	}
	return f.stubTransport.Query(ctx, u, q, at)
}
