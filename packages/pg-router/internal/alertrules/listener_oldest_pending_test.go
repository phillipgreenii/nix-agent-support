package alertrules

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

const listenerOverridesFile = "../../alerting/listener-oldest-pending-overrides.json"

type listenerOverride struct {
	Role             string   `json:"role"`
	ThresholdSeconds int      `json:"thresholdSeconds"`
	Reason           string   `json:"reason"`
	CoveredBy        []string `json:"coveredBy"`
}

type listenerOverrides struct {
	Rule                    string             `json:"rule"`
	Doc                     string             `json:"doc"`
	DefaultThresholdSeconds int                `json:"defaultThresholdSeconds"`
	Overrides               []listenerOverride `json:"overrides"`
}

// The override file names every role with its own bar; the rule expression is
// exactly the default clause (excluding those roles) plus one clause per override,
// and every coveredBy uid is a rule in alerts.yaml.
func TestListenerOldestPendingOverridesPinned(t *testing.T) {
	b, err := os.ReadFile(listenerOverridesFile)
	if err != nil {
		t.Fatal(err)
	}
	var l listenerOverrides
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&l); err != nil {
		t.Fatalf("%s: %v", listenerOverridesFile, err)
	}
	if l.Rule != "pg-router-listener-oldest-pending" || l.DefaultThresholdSeconds != 14400 {
		t.Errorf("rule/default = %q/%d, want pg-router-listener-oldest-pending/14400", l.Rule, l.DefaultThresholdSeconds)
	}
	if len(l.Overrides) != 1 || l.Overrides[0].Role != "repo-verify" || l.Overrides[0].ThresholdSeconds != 36000 {
		t.Fatalf("overrides = %+v, want exactly repo-verify at 36000", l.Overrides)
	}
	var excluded []string
	clauses := ""
	for _, o := range l.Overrides {
		if o.Reason == "" || len(o.CoveredBy) == 0 {
			t.Errorf("override %q needs a reason and the rules that still watch it", o.Role)
		}
		for _, uid := range o.CoveredBy {
			ruleBlock(t, uid) // fails the test when the uid is not in alerts.yaml
		}
		excluded = append(excluded, o.Role)
		clauses += fmt.Sprintf(` or max by (role) (pg_router_listener_oldest_pending_age_seconds{role=%q}) > %d`, o.Role, o.ThresholdSeconds)
	}
	want := fmt.Sprintf(`max by (role) (pg_router_listener_oldest_pending_age_seconds{role!~%q}) > %d`, strings.Join(excluded, "|"), l.DefaultThresholdSeconds)
	want = strings.Replace(want, `role!~"repo-verify"`, `role!="repo-verify"`, 1) + clauses
	// The `or` of the arms carries the 1h self-scrape gate (G60) once, on the left of the
	// exemption's `unless`: a wall-clock age grows through a sleep.
	const gate = ` and on() (sum_over_time(up{job="prometheus"}[1h]) >= 60)`
	want = "(" + strings.Replace(want, " or ", ") or (", 1) + ")"
	want = "(" + want + ")" + gate
	// A role held by an unmet level requirement keeps its pending event by design.
	want = "(" + want + ") unless on(role) " + issueDeciderHoldExemption
	if got := ruleExpr(t, ruleBlock(t, "pg-router-listener-oldest-pending")); got != want {
		t.Errorf("rule expr does not match the override file:\n got %q\nwant %q", got, want)
	}
}

// pg-router-listener-oldest-pending: the oldest pending age of a role's listener above
// 4 h (14400 s); repo-verify alone has the bar 36000 s (10 h), named in
// alerting/listener-oldest-pending-overrides.json. The PromQL behaviour is covered by
// rule-tests/pg-router-listener-oldest-pending.test.yaml; this pins the Grafana-only
// fields promtool cannot run. The derivation of 14400 is in the alerts.yaml comment above
// the rule. Raise it there and here together. The per-listener pending count gauge has no
// alert by operator ruling (Phillip, 2026-11-02).
const wantListenerOldestPendingExpr = `(((max by (role) (pg_router_listener_oldest_pending_age_seconds{role!="repo-verify"}) > 14400) or (max by (role) (pg_router_listener_oldest_pending_age_seconds{role="repo-verify"}) > 36000)) and on() (sum_over_time(up{job="prometheus"}[1h]) >= 60)) unless on(role) ` + issueDeciderHoldExemption

// issueDeciderHoldExemption drops the issue-decider series while the role accrued
// requirement-blocked seconds in the last 30 minutes: a held listener keeps its
// already-enqueued event pending by design (the hold is reported by
// pg-router-gate-held), and the event is not stuck.
const issueDeciderHoldExemption = `(sum by (role) (increase(pg_router_requirement_blocked_seconds_total{role="issue-decider"}[30m])) > 0)`

func TestListenerOldestPendingRule(t *testing.T) {
	r := ruleBlock(t, "pg-router-listener-oldest-pending")
	if got := ruleExpr(t, r); got != wantListenerOldestPendingExpr {
		t.Errorf("listener-oldest-pending expr:\n got %q\nwant %q", got, wantListenerOldestPendingExpr)
	}
	for _, need := range []string{
		"for: 30m",

		"severity: warning",

		"params: [0]",
		"type: gt",
	} {
		if !strings.Contains(r, need) {
			t.Errorf("listener-oldest-pending rule lost %q", need)
		}
	}
	if strings.Contains(r, "pg_router_listener_pending{") || strings.Contains(r, "(pg_router_listener_pending") {
		t.Error("listener-oldest-pending must not alert on the per-listener pending count")
	}
}

func TestListenerOldestPendingNoEscalationAndStaticAnnotations(t *testing.T) {
	r := ruleBlock(t, "pg-router-listener-oldest-pending")
	if strings.Contains(r, "severity: critical") || strings.Contains(r, "escalation:") {
		t.Error("listener-oldest-pending must stay a plain warning without an operator ruling")
	}
	i := strings.Index(r, "annotations:")
	j := strings.Index(r, "\nexpr:")
	if i < 0 || j < i {
		t.Fatal("annotations block not found")
	}
	if ann := r[i:j]; strings.Contains(ann, "{{") {
		t.Errorf("annotations must not interpolate labels/values: %q", ann)
	}
}
