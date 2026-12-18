package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// newAlertServer serves body as the Alertmanager v2 alerts response.
func newAlertServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
}

func TestGrafanaAlertFingerprint(t *testing.T) {
	got := grafanaAlertFingerprint("pg-router-liveness-down", map[string]string{
		"instance": "host-a",
		"type":     "pr.changed",
	})
	want := "pg-router-liveness-down|instance=host-a,type=pr.changed"
	if got != want {
		t.Fatalf("grafanaAlertFingerprint: got %q, want %q", got, want)
	}
}

func TestGrafanaAlertFingerprintOrderIndependent(t *testing.T) {
	a := grafanaAlertFingerprint("rule", map[string]string{"b": "2", "a": "1"})
	b := grafanaAlertFingerprint("rule", map[string]string{"a": "1", "b": "2"})
	if a != b {
		t.Fatalf("fingerprint must be independent of map iteration order: %q vs %q", a, b)
	}
}

func TestGrafanaAlertFingerprintEmptyLabels(t *testing.T) {
	got := grafanaAlertFingerprint("rule-uid", map[string]string{})
	if got != "rule-uid|" {
		t.Fatalf("got %q, want %q", got, "rule-uid|")
	}
}

// TestGrafanaAlertFingerprintDistinguishesTypeLabel is pg2-0gn0u's own
// acceptance case: pg-router-queue-depth-growing fires separately for
// type=pr.reconcile and type=pr.changed, and each SHOULD get its own
// fingerprint (so a matching bead's episode_count increments per-type
// instead of every type colliding on one bead), while two firings of the
// SAME rule+type must still produce the SAME fingerprint (so a genuine
// repeat is recognized as "nothing new" rather than filed again).
// grafanaAlertFingerprint already hashes every label it is given -- this
// test locks that in; the actual bug pg2-0gn0u fixes is downstream, in
// how a multi-label fingerprint value survives the pg-connector CLI
// boundary (see connector.go's metadataArgs and
// connector_test.go's TestMetadataArgsRoundTripsThroughPflagStringToString).
func TestGrafanaAlertFingerprintDistinguishesTypeLabel(t *testing.T) {
	labelsFor := func(typ string) map[string]string {
		return map[string]string{
			"__alert_rule_uid__": "pg-router-queue-depth-growing",
			"alertname":          "pg-router queue depth is growing (by type)",
			"severity":           "warning",
			"type":               typ,
		}
	}

	reconcile := grafanaAlertFingerprint("pg-router-queue-depth-growing", labelsFor("pr.reconcile"))
	changed := grafanaAlertFingerprint("pg-router-queue-depth-growing", labelsFor("pr.changed"))
	if reconcile == changed {
		t.Fatalf("different type labels must not collapse to the same fingerprint, got %q for both", reconcile)
	}

	reconcileAgain := grafanaAlertFingerprint("pg-router-queue-depth-growing", labelsFor("pr.reconcile"))
	if reconcile != reconcileAgain {
		t.Fatalf("two firings of the same rule+type must produce the same fingerprint: %q vs %q", reconcile, reconcileAgain)
	}
}

func TestBinaryHashMismatchFingerprintIsFixed(t *testing.T) {
	if binaryHashMismatchFingerprint != "binary-hash-mismatch" {
		t.Fatalf("got %q", binaryHashMismatchFingerprint)
	}
}

// pg2-x7ie2: the `escalation` label is routing metadata, not identity.
func TestGrafanaAlertFingerprintExcludesEscalationLabel(t *testing.T) {
	base := map[string]string{"__alert_rule_uid__": "r", "severity": "warning"}
	with := map[string]string{"__alert_rule_uid__": "r", "severity": "warning", "escalation": "human"}
	a, b := grafanaAlertFingerprint("r", base), grafanaAlertFingerprint("r", with)
	if a != b {
		t.Fatalf("escalation label changed the fingerprint: %q vs %q", a, b)
	}
	if strings.Contains(b, "escalation") {
		t.Fatalf("fingerprint %q must not mention escalation", b)
	}
}

// Annotations (summary/description) never reach the fingerprint.
func TestFingerprintIgnoresAnnotations(t *testing.T) {
	fp := func(summary string) string {
		alerts := []grafanaAlert{{
			RuleUID:           "pg-router-failure-rate",
			Labels:            map[string]string{"__alert_rule_uid__": "pg-router-failure-rate", "escalation": "human"},
			State:             "active",
			AnnotationSummary: summary, AnnotationDescription: "d",
		}}
		return checkGrafanaAlerts(alerts)[0].Fingerprint
	}
	if a, b := fp("one"), fp("two"); a != b {
		t.Fatalf("annotations changed the fingerprint: %q vs %q", a, b)
	}
}

// A folder move must not change the alert's identity.
func TestGrafanaAlertFingerprintExcludesGrafanaFolder(t *testing.T) {
	a := grafanaAlertFingerprint("r", map[string]string{"severity": "warning", "type": "pr.changed", "grafana_folder": "pg-router"})
	b := grafanaAlertFingerprint("r", map[string]string{"severity": "warning", "type": "pr.changed", "grafana_folder": "Work"})
	if a != b {
		t.Fatalf("grafana_folder changed the fingerprint: %q vs %q", a, b)
	}
	if strings.Contains(a, "grafana_folder") {
		t.Fatalf("fingerprint %q must not mention grafana_folder", a)
	}
}

func TestStripGrafanaFolder(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"r|grafana_folder=pg-router,severity=warning,type=x", "r|severity=warning,type=x"},
		{"r|severity=warning,type=x", "r|severity=warning,type=x"},
		{"r|grafana_folder=a,b,severity=w", "r|severity=w"},
		{"r|severity=w,type=x", "r|severity=w,type=x"},
		{"binary-hash-mismatch", "binary-hash-mismatch"},
	} {
		if got := stripExcludedLabels(tc.in); got != tc.want {
			t.Errorf("stripExcludedLabels(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// A rebuild of the emitter (new Go toolchain, SDK, scope) must not change
// the alert's identity.
func TestGrafanaAlertFingerprintExcludesVolatileResourceLabels(t *testing.T) {
	base := map[string]string{"severity": "warning", "type": "pr.changed"}
	want := grafanaAlertFingerprint("r", base)
	for k := range volatileResourceLabels {
		withOld := map[string]string{"severity": "warning", "type": "pr.changed", k: "old"}
		withNew := map[string]string{"severity": "warning", "type": "pr.changed", k: "new"}
		if a, b := grafanaAlertFingerprint("r", withOld), grafanaAlertFingerprint("r", withNew); a != b || a != want {
			t.Errorf("%s changed the fingerprint: %q vs %q (want %q)", k, a, b, want)
		}
	}
	a := grafanaAlertFingerprint("r", map[string]string{"type": "x", "process_runtime_version": "go1.26.8"})
	b := grafanaAlertFingerprint("r", map[string]string{"type": "x", "process_runtime_version": "go1.26.10"})
	if a != b || strings.Contains(a, "process_runtime_version") {
		t.Fatalf("process_runtime_version leaked: %q vs %q", a, b)
	}
}

func TestStripExcludedLabelsVolatile(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"r|process_runtime_version=go1.26.8,severity=w,type=x", "r|severity=w,type=x"},
		{"r|otel_scope_name=a,process_runtime_name=go,process_runtime_version=go1.26.8,severity=w", "r|severity=w"},
		{"r|grafana_folder=a,b,process_runtime_version=go1.26.8,severity=w", "r|severity=w"},
		{"r|severity=w,telemetry_sdk_version=1.2.3", "r|severity=w"},
	} {
		if got := stripExcludedLabels(tc.in); got != tc.want {
			t.Errorf("stripExcludedLabels(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// Label-set churn must map to the same bead: dropping every runtime and
// resource label (as the live series did) yields the same fingerprint as
// the series that carried them, and a stored fingerprint that still holds
// them matches the current one at match time, as primary or as alias.
func TestResourceLabelChurnMapsToSameBead(t *testing.T) {
	identity := map[string]string{"repo": "r1", "role": "tip"}
	with := map[string]string{
		"repo": "r1", "role": "tip",
		"process_runtime_name": "go", "process_runtime_version": "go1.26.8",
		"otel_scope_name": "x", "service_name": "pg-repo-runner", "job": "pg-repo-runner",
		"host_name": "h", "os_type": "darwin", "escalation": "human", "grafana_folder": "F",
	}
	fpBare := grafanaAlertFingerprint("rule", identity)
	if fpWith := grafanaAlertFingerprint("rule", with); fpWith != fpBare {
		t.Fatalf("resource labels changed the fingerprint: %q vs %q", fpWith, fpBare)
	}
	const stored = "rule|host_name=h,job=j,os_type=darwin,process_runtime_version=go1.26.8,repo=r1,role=tip,service_name=s"
	for _, md := range []map[string]string{
		{metaFingerprint: stored},
		{metaFingerprint: "other", metaFingerprintAlias: "x;" + stored},
	} {
		existing := []connectorIssue{{ID: "b1", Metadata: md}}
		m := matchExisting(finding{Fingerprint: fpBare}, existing)
		if m == nil || m.ID != "b1" {
			t.Fatalf("stored %v did not match %q", md, fpBare)
		}
	}
	// Identity labels still discriminate.
	if grafanaAlertFingerprint("rule", map[string]string{"repo": "r2", "role": "tip"}) == fpBare {
		t.Fatal("repo label must stay part of identity")
	}
}
