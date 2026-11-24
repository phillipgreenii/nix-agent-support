// alertmanager.go: this binary's read-only client for the standalone
// Alertmanager's v2 alerts API (--alert-source alertmanager). Differences from
// the Grafana client (grafana.go):
//
//   - identity is the rule_uid label, falling back to __alert_rule_uid__, and
//     the fingerprint is the NORMALIZED one (fingerprint.go);
//   - the alert's current value is the rule's summary annotation (Prometheus
//     alerts carry no __values__), and its link is the instance's generatorURL;
//   - suppressed (silenced or inhibited) instances are returned with
//     State "suppressed" and their inhibitedBy resolved to cause rule_uids, so
//     run.go can skip them explicitly and log the cause.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

const (
	alertStateActive     = "active"
	alertStateSuppressed = "suppressed"

	// ruleUIDLabel is the label carrying the rule's uid on a Prometheus-ruled
	// alert; __alert_rule_uid__ is the fallback a forwarded Grafana alert has.
	ruleUIDLabel         = "rule_uid"
	ruleUIDFallbackLabel = "__alert_rule_uid__"

	defaultAlertmanagerURL = "http://127.0.0.1:9093"
)

// alertmanagerInstance is the wire shape of one /api/v2/alerts element, only
// the fields this probe reads.
type alertmanagerInstance struct {
	Fingerprint  string            `json:"fingerprint"`
	Labels       map[string]string `json:"labels"`
	Annotations  map[string]string `json:"annotations"`
	StartsAt     string            `json:"startsAt"`
	GeneratorURL string            `json:"generatorURL"`
	Status       struct {
		State       string   `json:"state"`
		InhibitedBy []string `json:"inhibitedBy"`
	} `json:"status"`
}

// alertmanagerClient reads the standalone Alertmanager. httpClient MUST carry
// an explicit timeout (see grafanaClient).
type alertmanagerClient struct {
	baseURL    string
	httpClient *http.Client
}

func newAlertmanagerClient(baseURL string, httpClient *http.Client) *alertmanagerClient {
	return &alertmanagerClient{baseURL: strings.TrimRight(baseURL, "/"), httpClient: httpClient}
}

func ruleUIDOf(labels map[string]string) string {
	if v := labels[ruleUIDLabel]; v != "" {
		return v
	}
	return labels[ruleUIDFallbackLabel]
}

// alerts fetches every instance and returns the active and the suppressed ones
// whose rule uid is one of ruleUIDs (unprocessed instances are not firing yet
// and are dropped). A suppressed alert carries the rule_uids of its causes,
// resolved against the whole (unfiltered) instance list.
func (c *alertmanagerClient) alerts(ctx context.Context, ruleUIDs []string) ([]grafanaAlert, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/v2/alerts?active=true&silenced=true&inhibited=true&unprocessed=false", nil)
	if err != nil {
		return nil, fmt.Errorf("alertmanager: build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("alertmanager: request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("alertmanager: read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("alertmanager: unexpected status %d: %s", resp.StatusCode, string(body))
	}
	var instances []alertmanagerInstance
	if err := json.Unmarshal(body, &instances); err != nil {
		return nil, fmt.Errorf("alertmanager: decode response: %w", err)
	}
	return alertsFromInstances(instances, ruleUIDs), nil
}

func alertsFromInstances(instances []alertmanagerInstance, ruleUIDs []string) []grafanaAlert {
	wanted := make(map[string]bool, len(ruleUIDs))
	for _, u := range ruleUIDs {
		wanted[u] = true
	}
	causes := make(map[string]string, len(instances))
	for _, inst := range instances {
		if inst.Fingerprint != "" {
			causes[inst.Fingerprint] = ruleUIDOf(inst.Labels)
		}
	}
	out := make([]grafanaAlert, 0, len(instances))
	for _, inst := range instances {
		state := inst.Status.State
		if state != alertStateActive && state != alertStateSuppressed {
			continue
		}
		uid := ruleUIDOf(inst.Labels)
		if !wanted[uid] {
			continue
		}
		var startsAt time.Time
		if t, err := time.Parse(time.RFC3339, inst.StartsAt); err == nil {
			startsAt = t.UTC()
		}
		a := grafanaAlert{
			RuleUID:  uid,
			Labels:   inst.Labels,
			State:    state,
			StartsAt: startsAt,
			// Prometheus alerts have no __values__; the rule's summary is
			// rendered where the current value was.
			Values:                strings.TrimSpace(inst.Annotations["summary"]),
			AnnotationSummary:     strings.TrimSpace(inst.Annotations["summary"]),
			AnnotationDescription: strings.TrimSpace(inst.Annotations["description"]),
			Annotations:           publicAnnotations(inst.Annotations),
			DashboardURL:          inst.GeneratorURL,
			Normalized:            true,
		}
		causeSet := map[string]bool{}
		unresolved := map[string]bool{}
		for _, fp := range inst.Status.InhibitedBy {
			if cause := causes[fp]; cause != "" {
				causeSet[cause] = true
			} else {
				unresolved[fp] = true
			}
		}
		a.InhibitedBy = sortedSet(causeSet)
		a.InhibitedByUnresolved = sortedSet(unresolved)
		out = append(out, a)
	}
	return out
}

func sortedSet(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// splitSuppressed separates the alerts to file (everything not suppressed) from
// one human-readable note per skipped suppressed alert, naming its cause
// rule_uids (or the unresolvable inhibitedBy fingerprints, or that it is
// silenced). A suppressed alert means a source fires; its bead is the cause's.
func splitSuppressed(alerts []grafanaAlert) (active []grafanaAlert, notes []string) {
	for _, a := range alerts {
		if a.State != alertStateSuppressed {
			active = append(active, a)
			continue
		}
		cause := "silenced"
		switch {
		case len(a.InhibitedBy) > 0:
			cause = "inhibited by " + strings.Join(a.InhibitedBy, ", ")
		case len(a.InhibitedByUnresolved) > 0:
			cause = "inhibited by unresolved fingerprint " + strings.Join(a.InhibitedByUnresolved, ", ")
		}
		notes = append(notes, fmt.Sprintf("alertmanager: skipping suppressed alert %s (%s); no bead is filed for it", a.RuleUID, cause))
	}
	return active, notes
}
