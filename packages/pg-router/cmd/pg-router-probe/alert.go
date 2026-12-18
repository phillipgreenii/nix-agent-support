// alert.go: the alert instance shape the alerts sub-check works on (read
// from the standalone Alertmanager by alertmanager.go) and its evidence
// rendering.
package main

import (
	"fmt"
	"time"
)

// grafanaAlert is the subset of one alert instance this probe needs.
//
// StartsAt and Values are deliberately NOT part of Labels: Labels feeds
// grafanaAlertFingerprint, and an alert whose identity changed with every
// new episode (startsAt) or every new reading (__values__) could never be
// matched to its previous bead (pg2-3tt2e). StartsAt is the zero time when
// the response carried none (or an unparseable one); Values is the
// rendered `__values__` annotation ("" when absent).
type grafanaAlert struct {
	RuleUID  string
	Labels   map[string]string
	State    string
	StartsAt time.Time
	Values   string
	// AnnotationSummary/AnnotationDescription are the rule's static
	// annotations.summary/description (pg2-x7ie2). They feed only the
	// body's Remediation: section, never Labels or the fingerprint.
	AnnotationSummary     string
	AnnotationDescription string
	// Annotations are the rule's annotations verbatim minus Grafana's
	// internal "__" keys; DashboardURL is the link to its dashboard/rule.
	Annotations  map[string]string
	DashboardURL string

	// Normalized marks an alert read from the standalone Alertmanager: its
	// fingerprint is the normalized one (normalizedAlertFingerprint).
	Normalized bool
	// InhibitedBy are the cause rule_uids of a suppressed alert and
	// InhibitedByUnresolved the Alertmanager fingerprints that name no listed
	// alert; both are only logged (a suppressed alert is skipped).
	InhibitedBy           []string
	InhibitedByUnresolved []string
}

// grafanaAlertEvidence renders one alert's raw evidence block for the bd
// body template's "Evidence:" section [design: "Body template" code
// block].
func grafanaAlertEvidence(a grafanaAlert) string {
	return fmt.Sprintf("rule_uid=%s\nstate=%s\nstarts_at=%s\nlabels=%v", a.RuleUID, a.State, formatStartsAt(a.StartsAt), a.Labels)
}

// formatStartsAt renders a start time as RFC3339 UTC, or "unknown" for the
// zero time.
func formatStartsAt(t time.Time) string {
	if t.IsZero() {
		return "unknown"
	}
	return t.UTC().Format(time.RFC3339)
}
