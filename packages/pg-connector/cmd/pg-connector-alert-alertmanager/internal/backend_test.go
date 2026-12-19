package internal

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// stubTransport is a Transport double.
type stubTransport struct {
	alerts    []apiAlert
	alertsErr error
	series    map[string][]apiSeries // by query
	queryErr  error
	queries   []string
	urls      []string
}

func (s *stubTransport) Alerts(_ context.Context, baseURL string) ([]apiAlert, error) {
	s.urls = append(s.urls, baseURL)
	return s.alerts, s.alertsErr
}

func (s *stubTransport) Query(_ context.Context, baseURL, q string, _ time.Time) ([]apiSeries, error) {
	s.queries = append(s.queries, q)
	s.urls = append(s.urls, baseURL)
	if s.queryErr != nil {
		return nil, s.queryErr
	}
	return s.series[q], nil
}

func mkAlert(fp, uid, name, severity, state string, inhibitedBy ...string) apiAlert {
	a := apiAlert{
		Fingerprint:  fp,
		StartsAt:     "2026-10-01T10:00:00Z",
		GeneratorURL: "http://prom.invalid/graph?" + fp,
		Labels:       map[string]string{"alertname": name, "rule_uid": uid, "origin": "observability-local"},
		Annotations:  map[string]string{"summary": "sum " + name},
	}
	if severity != "" {
		a.Labels["severity"] = severity
	}
	a.Status.State = state
	a.Status.InhibitedBy = inhibitedBy
	return a
}

func cfgCtx(t *testing.T, cfg map[string]any) context.Context {
	t.Helper()
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return scriptout.WithConfig(context.Background(), raw)
}

func ext(t *testing.T, a schema.Alert) alertmanagerExtension {
	t.Helper()
	var e alertmanagerExtension
	if err := json.Unmarshal(a.Extensions[providerName], &e); err != nil {
		t.Fatal(err)
	}
	return e
}

func newBackend(st *stubTransport) *Backend {
	b := New(st)
	b.now = func() time.Time { return time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC) }
	return b
}

func TestList_IncludesSuppressedWithCauseRuleUIDs(t *testing.T) {
	st := &stubTransport{alerts: []apiAlert{
		mkAlert("fpcause", "cause-rule", "Cause", "critical", "active"),
		mkAlert("fpsym", "symptom-rule", "Symptom", "warning", "suppressed", "fpcause", "fpgone"),
		mkAlert("fpun", "unproc", "Unprocessed", "info", "unprocessed"),
	}}
	res, err := newBackend(st).List(cfgCtx(t, nil), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"alertmanager:fpcause", "alertmanager:fpsym"}; !reflect.DeepEqual(res.PresentIDs, want) {
		t.Fatalf("ids = %v, want %v (unprocessed excluded)", res.PresentIDs, want)
	}
	cause, sym := res.Entities[0], res.Entities[1]
	if cause.Attributes["detail.state"] != "active" || sym.Attributes["detail.state"] != "suppressed" {
		t.Fatalf("states = %q, %q", cause.Attributes["detail.state"], sym.Attributes["detail.state"])
	}
	e := ext(t, sym)
	if e.State != "suppressed" || e.RuleUID != "symptom-rule" ||
		!reflect.DeepEqual(e.InhibitedBy, []string{"cause-rule"}) ||
		!reflect.DeepEqual(e.InhibitedByUnresolved, []string{"fpgone"}) ||
		e.GeneratorURL != "http://prom.invalid/graph?fpsym" {
		t.Fatalf("extension = %+v", e)
	}
	ce := ext(t, cause)
	if ce.InhibitedBy == nil || len(ce.InhibitedBy) != 0 || ce.InhibitedByUnresolved == nil {
		t.Fatalf("active extension arrays must be non-nil empty: %+v", ce)
	}
	if sym.Provider != "alertmanager" || sym.URL != "http://prom.invalid/graph?fpsym" || sym.Severity != schema.SeverityMedium {
		t.Fatalf("alert = %+v", sym)
	}
}

func TestList_CauseOutsideQueryStillResolves(t *testing.T) {
	st := &stubTransport{alerts: []apiAlert{
		mkAlert("fpcause", "cause-rule", "Cause", "critical", "active"),
		mkAlert("fpsym", "symptom-rule", "Symptom", "warning", "suppressed", "fpcause"),
	}}
	cfg := map[string]any{}
	res, err := newBackend(st).List(cfgCtx(t, cfg), schema.QueryExpr{`{severity="warning"}`}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Entities) != 1 || !reflect.DeepEqual(ext(t, res.Entities[0]).InhibitedBy, []string{"cause-rule"}) {
		t.Fatalf("entities = %+v", res.Entities)
	}
}

func TestList_InhibitedByDedupedSortedAndFallbackRuleUID(t *testing.T) {
	cause := mkAlert("fpa", "", "A", "", "active")
	cause.Labels = map[string]string{"alertname": "A", "__alert_rule_uid__": "zeta"}
	cause2 := mkAlert("fpb", "alpha", "B", "", "active")
	cause3 := mkAlert("fpc", "alpha", "C", "", "active")
	sym := mkAlert("fps", "s", "S", "", "suppressed", "fpa", "fpb", "fpc")
	st := &stubTransport{alerts: []apiAlert{cause, cause2, cause3, sym}}
	res, err := newBackend(st).List(cfgCtx(t, nil), schema.QueryExpr{`{alertname="S"}`}, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := ext(t, res.Entities[0]).InhibitedBy; !reflect.DeepEqual(got, []string{"alpha", "zeta"}) {
		t.Fatalf("inhibited_by = %v", got)
	}
}

func TestList_IDsOnlyUnionAndErrors(t *testing.T) {
	st := &stubTransport{alerts: []apiAlert{
		mkAlert("f1", "u1", "One", "critical", "active"),
		mkAlert("f2", "u2", "Two", "warning", "active"),
	}}
	res, err := newBackend(st).List(cfgCtx(t, nil), schema.QueryExpr{`{alertname="One"}`, `{severity=~"critical|warning"}`}, true)
	if err != nil || res.Entities != nil || len(res.PresentIDs) != 2 {
		t.Fatalf("res = %+v err = %v", res, err)
	}
	if _, err := newBackend(st).List(cfgCtx(t, nil), schema.QueryExpr{`{bad`}, false); !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Fatalf("bad matcher err = %v", err)
	}
	st.alertsErr = errors.New("down")
	if _, err := newBackend(st).List(cfgCtx(t, nil), nil, false); !errors.Is(err, scriptout.ErrUnavailable) {
		t.Fatalf("transport err = %v", err)
	}
}

func TestList_ReachableAndEmptyIsSuccess(t *testing.T) {
	res, err := newBackend(&stubTransport{}).List(cfgCtx(t, nil), nil, false)
	if err != nil || res.Entities == nil || len(res.Entities) != 0 || res.PresentIDs == nil {
		t.Fatalf("res = %+v err = %v", res, err)
	}
}

func TestList_MalformedAlertIsUnavailable(t *testing.T) {
	bad := mkAlert("f1", "u", "N", "", "active")
	bad.StartsAt = "nope"
	noFP := mkAlert("", "u", "N", "", "active")
	for _, a := range []apiAlert{bad, noFP} {
		_, err := newBackend(&stubTransport{alerts: []apiAlert{a}}).List(cfgCtx(t, nil), nil, false)
		if !errors.Is(err, scriptout.ErrUnavailable) {
			t.Fatalf("err = %v", err)
		}
	}
}

func TestConfig_DefaultsAndValidation(t *testing.T) {
	st := &stubTransport{}
	if _, err := newBackend(st).List(cfgCtx(t, nil), nil, false); err != nil {
		t.Fatal(err)
	}
	if st.urls[0] != "http://127.0.0.1:9093" {
		t.Fatalf("default base_url = %q", st.urls[0])
	}
	cfg, err := decodeConfig(cfgCtx(t, nil))
	if err != nil || cfg.PrometheusURL != "http://127.0.0.1:9090" || cfg.mergeGap != 15*time.Minute || cfg.LokiHistoryFallback {
		t.Fatalf("defaults = %+v err = %v", cfg, err)
	}
	cfg, err = decodeConfig(cfgCtx(t, map[string]any{"base_url": "https://am.example.localhost/", "merge_gap": "5m", "loki_history_fallback": true}))
	if err != nil || cfg.BaseURL != "https://am.example.localhost" || cfg.mergeGap != 5*time.Minute || !cfg.LokiHistoryFallback {
		t.Fatalf("cfg = %+v err = %v", cfg, err)
	}
	for _, bad := range []map[string]any{
		{"base_url": "ftp://x"}, {"prometheus_url": "nope"}, {"merge_gap": "soon"}, {"merge_gap": "-1m"},
	} {
		if _, err := decodeConfig(cfgCtx(t, bad)); !errors.Is(err, scriptout.ErrInvalidArgument) {
			t.Fatalf("%v: err = %v", bad, err)
		}
	}
	if _, err := decodeConfig(scriptout.WithConfig(context.Background(), json.RawMessage(`[1]`))); !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Fatalf("non-object config err = %v", err)
	}
}

func TestShow(t *testing.T) {
	st := &stubTransport{alerts: []apiAlert{
		mkAlert("f1", "u1", "One", "critical", "suppressed"),
	}}
	b := newBackend(st)
	got, err := b.Show(cfgCtx(t, nil), "alertmanager:f1")
	if err != nil || got.ID != "alertmanager:f1" {
		t.Fatalf("got = %+v err = %v", got, err)
	}
	for _, id := range []string{"alertmanager:nope", "grafana:f1", "alertmanager:", ""} {
		if _, err := b.Show(cfgCtx(t, nil), id); !errors.Is(err, scriptout.ErrNotFound) {
			t.Fatalf("%q: err = %v", id, err)
		}
	}
	st.alertsErr = errors.New("down")
	if _, err := b.Show(cfgCtx(t, nil), "alertmanager:f1"); !errors.Is(err, scriptout.ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
}

func TestListAttention_DropsSuppressedAndAppliesQuery(t *testing.T) {
	st := &stubTransport{alerts: []apiAlert{
		mkAlert("f1", "u1", "Crit", "critical", "active"),
		mkAlert("f2", "u2", "Sym", "warning", "suppressed", "f1"),
		mkAlert("f3", "u3", "Low", "info", "active"),
	}}
	cfg := map[string]any{
		"attention_query": "attention",
		"queries":         map[string]any{"attention": []string{`{severity=~"critical|warning"}`}},
	}
	items, err := newBackend(st).ListAttention(cfgCtx(t, cfg))
	if err != nil {
		t.Fatal(err)
	}
	want := []schema.AttentionItem{{Type: "alert", ID: "alertmanager:f1", Summary: "Crit", Severity: schema.SeverityCritical, URL: "http://prom.invalid/graph?f1", MatchKey: "u1"}}
	if !reflect.DeepEqual(items, want) {
		t.Fatalf("items = %+v, want %+v", items, want)
	}
}

func TestListAttention_EdgeCases(t *testing.T) {
	items, err := newBackend(&stubTransport{}).ListAttention(cfgCtx(t, nil))
	if err != nil || items == nil || len(items) != 0 {
		t.Fatalf("items = %#v err = %v", items, err)
	}
	if _, err := newBackend(&stubTransport{}).ListAttention(cfgCtx(t, map[string]any{"attention_query": "missing"})); !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Fatalf("undefined query err = %v", err)
	}
	if _, err := newBackend(&stubTransport{alertsErr: errors.New("x")}).ListAttention(cfgCtx(t, nil)); !errors.Is(err, scriptout.ErrUnavailable) {
		t.Fatalf("transport err = %v", err)
	}
}

func TestSeverityAndAcknowledgedLowering(t *testing.T) {
	for in, want := range map[string]schema.Severity{
		"critical": schema.SeverityCritical, "ERROR": schema.SeverityHigh, " warning ": schema.SeverityMedium,
		"info": schema.SeverityLow, "high": "", "": "",
	} {
		if got := severityFromLabel(in); got != want {
			t.Errorf("severityFromLabel(%q) = %q, want %q", in, got, want)
		}
	}
	yes := true
	for sev, want := range map[schema.Severity]schema.Severity{
		schema.SeverityCritical: schema.SeverityHigh, schema.SeverityHigh: schema.SeverityMedium,
		schema.SeverityMedium: schema.SeverityLow, schema.SeverityLow: schema.SeverityLow, "": "",
	} {
		it := toAttentionItem(schema.Alert{ID: "x", Title: "T", Severity: sev, Acknowledged: &yes})
		if it.Severity != want || it.Summary != "T (acknowledged)" {
			t.Errorf("ack %q -> %+v", sev, it)
		}
	}
}

func TestListAttention_MatchKeyFromRuleUID(t *testing.T) {
	fallback := mkAlert("f2", "", "Fallback", "warning", "active")
	delete(fallback.Labels, "rule_uid")
	fallback.Labels["__alert_rule_uid__"] = "uid-fallback"
	none := mkAlert("f3", "", "None", "warning", "active")
	delete(none.Labels, "rule_uid")
	st := &stubTransport{alerts: []apiAlert{
		mkAlert("f1", "uid-label", "Label", "warning", "active"),
		fallback,
		none,
	}}
	items, err := newBackend(st).ListAttention(cfgCtx(t, nil))
	if err != nil || len(items) != 3 {
		t.Fatalf("items = %+v err = %v", items, err)
	}
	for i, want := range []string{"uid-label", "uid-fallback", ""} {
		if items[i].MatchKey != want {
			t.Errorf("item %d MatchKey = %q, want %q", i, items[i].MatchKey, want)
		}
		if len(items[i].ActionIDs) != 0 {
			t.Errorf("item %d ActionIDs = %v, want none", i, items[i].ActionIDs)
		}
	}
	raw, err := json.Marshal(items[2])
	if err != nil || strings.Contains(string(raw), "match_key") || strings.Contains(string(raw), "action") {
		t.Fatalf("no-uid item json = %s err = %v", raw, err)
	}
}

func TestListAttention_EarlyWarningWinsOverSuppressedLow(t *testing.T) {
	st := &stubTransport{alerts: []apiAlert{
		mkAlert("fw", "disk-early-warning", "Disk early warning", "warning", "active"),
		mkAlert("fl", "disk-low", "Disk low", "critical", "suppressed", "fw"),
	}}
	items, err := newBackend(st).ListAttention(cfgCtx(t, nil))
	if err != nil || len(items) != 1 || items[0].MatchKey != "disk-early-warning" {
		t.Fatalf("items = %+v err = %v", items, err)
	}
}
