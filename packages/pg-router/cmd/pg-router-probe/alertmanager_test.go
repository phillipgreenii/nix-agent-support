package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

// goldenVectorsPath is the ONE golden fingerprint vector file, owned by the
// pg-connector module and read here through a relative path (the pg-router
// module is separate; the file is in the member test fileset).
const goldenVectorsPath = "../../../pg-connector/testdata/alert-fingerprint-vectors.json"

type goldenFile struct {
	ExcludedLabels []string `json:"excluded_labels"`
	Cases          []struct {
		Name    string            `json:"name"`
		RuleUID string            `json:"rule_uid"`
		Labels  map[string]string `json:"labels"`
		Stored  string            `json:"stored"`
		Want    string            `json:"want"`
	} `json:"cases"`
}

func loadGolden(t *testing.T) goldenFile {
	t.Helper()
	b, err := os.ReadFile(goldenVectorsPath)
	if err != nil {
		t.Fatal(err)
	}
	var g goldenFile
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	if len(g.Cases) == 0 {
		t.Fatal("no golden cases")
	}
	return g
}

func TestGoldenVectorsExcludedListEqualsFile(t *testing.T) {
	want := append([]string{}, loadGolden(t).ExcludedLabels...)
	sort.Strings(want)
	if !reflect.DeepEqual(normalizedExcludedLabels, want) {
		t.Fatalf("normalizedExcludedLabels = %v, want the golden file's %v", normalizedExcludedLabels, want)
	}
}

func TestGoldenVectors(t *testing.T) {
	for _, c := range loadGolden(t).Cases {
		t.Run(c.Name, func(t *testing.T) {
			if got := normalizedAlertFingerprint(c.RuleUID, c.Labels); got != c.Want {
				t.Errorf("normalizedAlertFingerprint = %q, want %q", got, c.Want)
			}
			if got := normalizeFingerprint(c.Stored); got != c.Want {
				t.Errorf("normalizeFingerprint(stored) = %q, want %q", got, c.Want)
			}
			if got := normalizeFingerprint(c.Want); got != c.Want {
				t.Errorf("not idempotent: normalizeFingerprint(want) = %q, want %q", got, c.Want)
			}
			// Match-time comparison (both sides through matchKey)
			// agrees with the golden result for every case whose labels use
			// only the normalized set.
			if matchKey(c.Stored) != matchKey(c.Want) {
				t.Errorf("match-time key disagrees: %q vs %q", matchKey(c.Stored), matchKey(c.Want))
			}
		})
	}
}

func TestNormalizeFingerprintNoBarUnchanged(t *testing.T) {
	if got := normalizeFingerprint("binary-hash-mismatch"); got != "binary-hash-mismatch" {
		t.Fatalf("got %q", got)
	}
}

// A bead filed from the Grafana source (labels incl. __alert_rule_uid__,
// alertname, grafana_folder) is found by the normalized live fingerprint, and
// the reverse.
func TestMatchExistingAcrossSourcesByNormalization(t *testing.T) {
	stored := "pg-router-queue-stalled|__alert_rule_uid__=pg-router-queue-stalled,alertname=Q,grafana_folder=pg-router,queue=main"
	live := normalizedAlertFingerprint("pg-router-queue-stalled", map[string]string{
		"rule_uid": "pg-router-queue-stalled", "alertname": "Q", "origin": "observability-local", "queue": "main",
	})
	existing := []connectorIssue{{ID: "zr-1", Metadata: map[string]string{metaFingerprint: stored}}}
	if m := matchExisting(finding{Fingerprint: live}, existing); m == nil || m.ID != "zr-1" {
		t.Fatalf("normalized live did not match Grafana-era stored bead: %v", m)
	}
	existing = []connectorIssue{{ID: "zr-2", Metadata: map[string]string{metaFingerprint: "x|y=1", metaFingerprintAlias: "x|y=1;" + live}}}
	if m := matchExisting(finding{Fingerprint: stored}, existing); m == nil || m.ID != "zr-2" {
		t.Fatalf("Grafana-era live did not match normalized alias: %v", m)
	}
}

func TestAlertsFromInstances(t *testing.T) {
	mk := func(fp, uid, state string, inhibited ...string) alertmanagerInstance {
		var i alertmanagerInstance
		i.Fingerprint = fp
		i.Labels = map[string]string{"alertname": "A" + fp, "rule_uid": uid, "origin": "o", "queue": "main"}
		i.Annotations = map[string]string{"summary": " depth 9 ", "description": "d", "__values__": "x"}
		i.StartsAt = "2026-10-01T10:00:00Z"
		i.GeneratorURL = "http://prom.invalid/graph?" + fp
		i.Status.State = state
		i.Status.InhibitedBy = inhibited
		return i
	}
	fallback := mk("f3", "", "active")
	fallback.Labels = map[string]string{"__alert_rule_uid__": "pg-router-failure-rate"}
	instances := []alertmanagerInstance{
		mk("f1", "pg-router-liveness-down", "active"),
		mk("f2", "pg-router-queue-stalled", "suppressed", "f1", "gone"),
		fallback,
		mk("f4", "pg-router-liveness-down", "unprocessed"),
		mk("f5", "not-registered", "active"),
	}
	got := alertsFromInstances(instances, registeredRuleUIDs)
	if len(got) != 3 {
		t.Fatalf("got %d alerts: %+v", len(got), got)
	}
	a, s, fb := got[0], got[1], got[2]
	if a.RuleUID != "pg-router-liveness-down" || a.State != "active" || !a.Normalized ||
		a.Values != "depth 9" || a.DashboardURL != "http://prom.invalid/graph?f1" || a.StartsAt.IsZero() {
		t.Fatalf("active = %+v", a)
	}
	if _, has := a.Annotations["__values__"]; has {
		t.Fatalf("internal annotation leaked: %v", a.Annotations)
	}
	if s.State != "suppressed" || !reflect.DeepEqual(s.InhibitedBy, []string{"pg-router-liveness-down"}) ||
		!reflect.DeepEqual(s.InhibitedByUnresolved, []string{"gone"}) {
		t.Fatalf("suppressed = %+v", s)
	}
	if fb.RuleUID != "pg-router-failure-rate" {
		t.Fatalf("fallback rule uid = %q", fb.RuleUID)
	}
}

func TestSplitSuppressedSkipsAndNamesCause(t *testing.T) {
	active, notes := splitSuppressed([]grafanaAlert{
		{RuleUID: "a", State: "active"},
		{RuleUID: "b", State: "suppressed", InhibitedBy: []string{"a", "z"}},
		{RuleUID: "c", State: "suppressed", InhibitedByUnresolved: []string{"fp9"}},
		{RuleUID: "d", State: "suppressed"},
	})
	if len(active) != 1 || active[0].RuleUID != "a" {
		t.Fatalf("active = %+v", active)
	}
	want := []string{"inhibited by a, z", "unresolved fingerprint fp9", "(silenced)"}
	if len(notes) != 3 {
		t.Fatalf("notes = %v", notes)
	}
	for i, w := range want {
		if !strings.Contains(notes[i], w) {
			t.Errorf("note %d = %q, want it to contain %q", i, notes[i], w)
		}
	}
}

func TestCheckGrafanaAlertsNormalizedFingerprint(t *testing.T) {
	fs := checkGrafanaAlerts([]grafanaAlert{{
		RuleUID: "pg-router-liveness-down", State: "active", Normalized: true,
		Labels: map[string]string{"rule_uid": "pg-router-liveness-down", "alertname": "X", "origin": "o", "queue": "main"},
	}})
	if len(fs) != 1 || fs[0].Fingerprint != "pg-router-liveness-down|queue=main" || fs[0].Aliases[0] != fs[0].Fingerprint {
		t.Fatalf("findings = %+v", fs)
	}
}

// The probe files escalations for ACTIVE alerts only: a suppressed alert is
// skipped explicitly, its cause logged on stderr, and no bead is created.
func TestRunProbeAlertmanagerSkipsSuppressedLogsCauseFilesActive(t *testing.T) {
	cmd, stderr := testCmd()
	opts := baseOpts(t)
	opts.alertSource = alertSourceAlertmanager
	opts.alertmanagerURL = "http://example.invalid"
	spy := &spyDeps{fetchAlertsFn: func(ctx context.Context, o runOptions) ([]grafanaAlert, error) {
		return []grafanaAlert{
			{
				RuleUID: "pg-router-liveness-down", State: "active", Normalized: true, StartsAt: t0.Add(-time.Hour),
				Labels: map[string]string{"rule_uid": "pg-router-liveness-down"},
			},
			{
				RuleUID: "pg-router-queue-stalled", State: "suppressed", Normalized: true, StartsAt: t0.Add(-time.Hour),
				Labels: map[string]string{"rule_uid": "pg-router-queue-stalled"}, InhibitedBy: []string{"pg-router-liveness-down"},
			},
		}, nil
	}}
	if err := runProbe(cmd, opts, spy.toRunDeps(t0)); err != nil {
		t.Fatalf("runProbe: %v", err)
	}
	if len(spy.created) != 1 || !strings.Contains(spy.created[0].title, "pg-router-liveness-down") {
		t.Fatalf("created = %+v, want exactly the active alert's bead", spy.created)
	}
	if spy.created[0].metadata[metaFingerprint] != "pg-router-liveness-down|" {
		t.Fatalf("fingerprint = %q, want the normalized form", spy.created[0].metadata[metaFingerprint])
	}
	if !strings.Contains(stderr.String(), "skipping suppressed alert pg-router-queue-stalled (inhibited by pg-router-liveness-down)") {
		t.Fatalf("stderr = %q, want the skip and its cause", stderr.String())
	}
}

func TestAlertmanagerClientReadsV2Alerts(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`[
		 {"fingerprint":"c1","labels":{"rule_uid":"pg-router-liveness-down","alertname":"L"},"annotations":{"summary":"down"},"startsAt":"2026-10-01T10:00:00Z","generatorURL":"http://p/g","status":{"state":"active","inhibitedBy":[]}},
		 {"fingerprint":"s1","labels":{"rule_uid":"pg-router-queue-stalled"},"annotations":{},"startsAt":"2026-10-01T10:00:00Z","status":{"state":"suppressed","inhibitedBy":["c1"]}}]`))
	}))
	defer srv.Close()
	c := newAlertmanagerClient(srv.URL+"/", &http.Client{Timeout: time.Second})
	alerts, err := c.alerts(context.Background(), registeredRuleUIDs)
	if err != nil || len(alerts) != 2 || gotPath != "/api/v2/alerts" {
		t.Fatalf("alerts = %+v err = %v path = %q", alerts, err, gotPath)
	}
	if !reflect.DeepEqual(alerts[1].InhibitedBy, []string{"pg-router-liveness-down"}) {
		t.Fatalf("suppressed = %+v", alerts[1])
	}
}

func TestAlertmanagerClientFailures(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"http error": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) },
		"malformed":  func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{`)) },
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(h)
			defer srv.Close()
			if _, err := newAlertmanagerClient(srv.URL, &http.Client{Timeout: time.Second}).alerts(context.Background(), nil); err == nil {
				t.Fatal("want error")
			}
		})
	}
	if _, err := newAlertmanagerClient("http://127.0.0.1:1", &http.Client{Timeout: time.Second}).alerts(context.Background(), nil); err == nil {
		t.Fatal("unreachable: want error")
	}
	if _, err := newAlertmanagerClient("http://bad host", &http.Client{Timeout: time.Second}).alerts(context.Background(), nil); err == nil {
		t.Fatal("bad url: want error")
	}
}

func TestAlertSourceFlag(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"run", "--alert-source", "grafana", "--snapshot-path", t.TempDir() + "/s.json"}, &out, &errOut); code != 2 {
		t.Fatalf("--alert-source grafana: exit %d, want 2 (stderr=%q)", code, errOut.String())
	}
	errOut.Reset()
	if code := run([]string{"run", "--alert-source", "nope", "--snapshot-path", t.TempDir() + "/s.json"}, &out, &errOut); code != 2 {
		t.Fatalf("bad --alert-source: exit %d, want 2 (stderr=%q)", code, errOut.String())
	}
	errOut.Reset()
	if code := run([]string{"run", "--alert-source", "alertmanager", "--alertmanager-url", "", "--snapshot-path", t.TempDir() + "/s.json"}, &out, &errOut); code != 2 {
		t.Fatalf("empty --alertmanager-url: exit %d, want 2 (stderr=%q)", code, errOut.String())
	}
	if !(runOptions{alertSource: alertSourceAlertmanager, alertmanagerURL: "http://x"}).alertsConfigured() ||
		(runOptions{}).alertsConfigured() {
		t.Fatal("alertsConfigured mismatch")
	}
	cmd := newRunCmd()
	if f := cmd.Flags().Lookup("alert-source"); f == nil || f.DefValue != "alertmanager" {
		t.Fatalf("--alert-source default = %v", f)
	}
	if f := cmd.Flags().Lookup("alertmanager-url"); f == nil || f.DefValue != "http://127.0.0.1:9093" {
		t.Fatalf("--alertmanager-url default = %v", f)
	}
}
