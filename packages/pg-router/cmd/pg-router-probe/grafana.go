// grafana.go: this binary's own small, read-only Grafana alerting HTTP
// client [design: "pg-router-probe run checks" item 1]. "Same Grafana
// access pattern lat-survey already uses" is a pattern-reuse citation
// only, not a code dependency: lat-survey lives in the separate
// phillipg-nix-ziprecruiter repo, and this repo's own CLAUDE.md forbids a
// dependency on another custom flake, so this client is implemented from
// scratch here [design: same item, Contract's "Grafana" bullet].
//
// Endpoint/response-shape choice (this packet's own implementation
// choice, no design citation beyond "read-only Grafana alerting API"):
// Grafana's Alertmanager-compatible API,
// GET {base}/api/alertmanager/grafana/api/v2/alerts, returns every
// current alert instance with its own labels (unified alerting stamps
// __alert_rule_uid__ onto every instance) and status.state ("active" for
// firing, "suppressed" otherwise) — filtering to the registered rule
// UIDs happens client-side here, after decode, rather than server-side
// via a query parameter, so this client's own correctness does not
// depend on Grafana's query-parameter support for that filter.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// grafanaAlert is the subset of one Grafana alert instance this probe
// needs.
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

// renderGrafanaValues renders the `__values__` annotation (Grafana encodes
// it as a JSON object string, e.g. {"B":0.5,"C":1}) as sorted "k=v" pairs.
// A value that is not a JSON object is returned trimmed and verbatim;
// absence yields "".
func renderGrafanaValues(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil || m == nil {
		return raw
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%v", k, m[k]))
	}
	return strings.Join(parts, ", ")
}

// grafanaAlertInstance is the wire shape one element of the Alertmanager
// v2 `/api/v2/alerts` response array decodes into — only the fields this
// probe reads.
type grafanaAlertInstance struct {
	Labels       map[string]string `json:"labels"`
	Annotations  map[string]string `json:"annotations"`
	StartsAt     string            `json:"startsAt"`
	GeneratorURL string            `json:"generatorURL"`
	Status       struct {
		State string `json:"state"`
	} `json:"status"`
}

// grafanaClient is this binary's own Grafana alerting client. httpClient
// MUST already carry an explicit timeout (set by its caller, run.go, via
// context.WithTimeout on every call below) — command-type roles get no
// watchdog at all in pg-router-handler-command, so a hang here is
// invisible to pg-router's own dispatch-failure tracking [Binding
// decisions: "every external call in run MUST carry an explicit
// timeout"].
type grafanaClient struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

func newGrafanaClient(baseURL, token string, httpClient *http.Client) *grafanaClient {
	return &grafanaClient{baseURL: baseURL, token: token, httpClient: httpClient}
}

// firingAlerts fetches every current alert instance and returns only
// those whose __alert_rule_uid__ label matches one of ruleUIDs and whose
// status is "active" (Grafana's Alertmanager-API term for firing) — the
// filtering to the registered rule UIDs this packet's own Contract
// requires [design: "pg-router-probe run checks" item 1].
func (c *grafanaClient) firingAlerts(ctx context.Context, ruleUIDs []string) ([]grafanaAlert, error) {
	url := c.baseURL + "/api/alertmanager/grafana/api/v2/alerts"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("grafana: build request: %w", err)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("grafana: request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("grafana: read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("grafana: unexpected status %d: %s", resp.StatusCode, string(body))
	}

	var instances []grafanaAlertInstance
	if err := json.Unmarshal(body, &instances); err != nil {
		return nil, fmt.Errorf("grafana: decode response: %w", err)
	}

	wanted := make(map[string]bool, len(ruleUIDs))
	for _, u := range ruleUIDs {
		wanted[u] = true
	}

	alerts := make([]grafanaAlert, 0, len(instances))
	for _, inst := range instances {
		if inst.Status.State != "active" {
			continue
		}
		ruleUID := inst.Labels["__alert_rule_uid__"]
		if !wanted[ruleUID] {
			continue
		}
		var startsAt time.Time
		if t, err := time.Parse(time.RFC3339, inst.StartsAt); err == nil {
			startsAt = t.UTC()
		}
		alerts = append(alerts, grafanaAlert{
			RuleUID:  ruleUID,
			Labels:   inst.Labels,
			State:    inst.Status.State,
			StartsAt: startsAt,
			Values:   renderGrafanaValues(inst.Annotations["__values__"]),

			AnnotationSummary:     strings.TrimSpace(inst.Annotations["summary"]),
			AnnotationDescription: strings.TrimSpace(inst.Annotations["description"]),
			Annotations:           publicAnnotations(inst.Annotations),
			DashboardURL:          dashboardURL(c.baseURL, ruleUID, inst.GeneratorURL, inst.Annotations),
		})
	}
	return alerts, nil
}
