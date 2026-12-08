package main

import (
	"strings"
	"testing"
	"time"
)

func TestRenderBodyShape(t *testing.T) {
	f := finding{Fingerprint: "fp1", Summary: "something happened", Evidence: "raw=1"}
	when := time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)
	body := renderBody(f, when, "", "")

	want := "Pg-Router-Escalation-Fingerprint: fp1\n\n" +
		"Source: pg-router-probe\n" +
		"Finding: something happened\n" +
		"Since: 2026-09-22T12:00:00Z\n" +
		"Evidence:\n" +
		"raw=1\n" +
		"\nContext:\n" +
		"No Grafana rule stands behind this finding (kind ), so there is no dashboard, rule annotations, logs or state history to list.\n" +
		"The Evidence above is the full detail the probe has.\n"
	if body != want {
		t.Fatalf("got:\n%q\nwant:\n%q", body, want)
	}
}

func TestRenderBodyAppendsSkippedNote(t *testing.T) {
	f := finding{Fingerprint: "fp1", Summary: "s", Evidence: "e"}
	body := renderBody(f, time.Now(), "binary-hash: not configured", "")
	if !strings.Contains(body, "Note: this run's other sub-check(s) were skipped/degraded: binary-hash: not configured") {
		t.Fatalf("got %q", body)
	}
}

func TestRenderBodyNoNoteWhenNothingSkipped(t *testing.T) {
	f := finding{Fingerprint: "fp1", Summary: "s", Evidence: "e"}
	body := renderBody(f, time.Now(), "", "")
	if strings.Contains(body, "Note:") {
		t.Fatalf("did not expect a Note: line, got %q", body)
	}
}

func TestRenderBodyReferencesClosedPredecessor(t *testing.T) {
	f := finding{Fingerprint: "fp1", Summary: "s", Evidence: "e"}
	body := renderBody(f, time.Now(), "", "pg2-pqw1u")
	if !strings.Contains(body, "Predecessor: pg2-pqw1u (closed") {
		t.Fatalf("got %q", body)
	}
	if strings.Contains(renderBody(f, time.Now(), "", ""), "Predecessor:") {
		t.Fatalf("no Predecessor line expected without a closed match")
	}
}

func TestRenderBodyRemediationForEscalationHuman(t *testing.T) {
	f := finding{
		Fingerprint: "fp1", Summary: "s", Evidence: "e", Escalation: escalationHuman,
		AlertSummary: "origin down", AlertDescription: "renew the cert",
	}
	body := renderBody(f, time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC), "", "")
	want := "\nRemediation:\norigin down\nrenew the cert\n" +
		"pg-router-probe never closes beads. Close contract: closing this alert bead needs alert_close_verdict metadata (fixed | alert-tuned | superseded | quiet-window | remediated | by-design-ruled); 'alert inactive now' is not a verdict.\n"
	if !strings.Contains(body, want+"\nContext:\n") {
		t.Fatalf("body = %q, want Remediation then Context %q", body, want)
	}
	if strings.Contains(body, "once the alert clears") {
		t.Fatalf("body still carries the old close text: %q", body)
	}
}

func TestRenderBodyNoRemediationByDefault(t *testing.T) {
	f := finding{Fingerprint: "fp1", Summary: "s", Evidence: "e", AlertSummary: "x", AlertDescription: "y"}
	if body := renderBody(f, time.Now(), "", ""); strings.Contains(body, "Remediation") {
		t.Fatalf("default body must not render annotations: %q", body)
	}
}
