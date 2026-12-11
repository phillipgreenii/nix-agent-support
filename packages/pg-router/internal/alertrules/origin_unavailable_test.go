package alertrules

import (
	"regexp"
	"strings"
	"testing"
)

// originRule returns the YAML block of rule pg-router-origin-unavailable.
func originRule(t *testing.T) string {
	t.Helper()
	return ruleBlock(t, "pg-router-origin-unavailable")
}

func TestOriginUnavailableRule(t *testing.T) {
	rest := originRule(t)
	m := regexp.MustCompile(`(?m)^\s*expr: (.+)$`).FindStringSubmatch(rest)
	if m == nil {
		t.Fatal("no expr in rule")
	}
	const wantOriginExpr = `sum(rate(pg_router_failures_total{reason="origin-unavailable"}[10m]))`
	if m[1] != wantOriginExpr {
		t.Errorf("expr drifted:\n got %q\nwant %q", m[1], wantOriginExpr)
	}
	for _, need := range []string{"for: 15m", "severity: warning", "params: [0]"} {
		if !strings.Contains(rest, need) {
			t.Errorf("rule lost %q", need)
		}
	}
}

// The annotations MUST be the static per-class remediation map: no templated
// label/value interpolation (which could carry stderr or URLs) and every probe
// class present.
func TestOriginUnavailableAnnotationsAreStatic(t *testing.T) {
	rest := originRule(t)
	i := strings.Index(rest, "annotations:")
	j := strings.Index(rest, "\nexpr:")
	if i < 0 || j < i {
		t.Fatal("annotations block not found")
	}
	ann := rest[i:j]
	if strings.Contains(ann, "{{") {
		t.Errorf("annotations must not interpolate labels/values: %q", ann)
	}
	for _, need := range []string{
		"mount-missing: check that the checkout volume is mounted",
		"auth-unavailable: renew the step cert in an interactive shell",
		"network:", "timeout:", "unknown:",
		"browser has been opened to visit",
		"origin status", "origin ignore",
	} {
		if !strings.Contains(ann, need) {
			t.Errorf("annotations lost %q", need)
		}
	}
}

// pg2-x7ie2: only a person can clear an origin outage (auth-unavailable needs an
// interactive step cert renewal), so this rule -- and ONLY this rule -- asks
// pg-router-probe to file its bead straight to the operator.
func TestEscalationHumanLabelOnlyOnOriginUnavailable(t *testing.T) {
	var withLabel []string
	for _, r := range loadRules(t) {
		if r.Labels["escalation"] == "human" {
			withLabel = append(withLabel, r.UID)
		}
	}
	if len(withLabel) != 1 || withLabel[0] != "pg-router-origin-unavailable" {
		t.Fatalf("escalation: human must be on pg-router-origin-unavailable and no other rule, found on %v", withLabel)
	}
	if !strings.Contains(originRule(t), "escalation: human") {
		t.Error("origin-unavailable rule lost escalation: human")
	}
}
