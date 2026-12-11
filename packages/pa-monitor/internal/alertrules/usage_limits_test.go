// Package alertrules guards the pa-monitor alert rules shipped in
// packages/pa-monitor/alerting/rules.yaml (native Prometheus rules). The rules are read through the
// shared alert-rules reader, so these tests pin the load-bearing fields the promtool cases cannot
// (keep_firing_for, the group interval, the threshold and counter terms of the expression).
package alertrules

import (
	"os"
	"strings"
	"testing"

	alertrules "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/alert-rules"
	"gopkg.in/yaml.v3"
)

const rulesFile = "../../alerting/rules.yaml"

// usageRule returns the rule with the given uid from the native rule file.
func usageRule(t *testing.T, uid string) alertrules.Rule {
	t.Helper()
	rules, err := alertrules.ReadFile(rulesFile)
	if err != nil {
		t.Fatal(err)
	}
	rule, ok := alertrules.Find(rules, uid)
	if !ok {
		t.Fatalf("rule %s not found", uid)
	}
	return rule
}

// keepFiringFor reads keep_firing_for of the rule with the given uid; the shared reader does not
// expose it.
func keepFiringFor(t *testing.T, uid string) string {
	t.Helper()
	b, err := os.ReadFile(rulesFile)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Groups []struct {
			Rules []struct {
				Labels        map[string]string `yaml:"labels"`
				KeepFiringFor string            `yaml:"keep_firing_for"`
			} `yaml:"rules"`
		} `yaml:"groups"`
	}
	if err := yaml.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	for _, g := range doc.Groups {
		for _, r := range g.Rules {
			if r.Labels["rule_uid"] == uid {
				return r.KeepFiringFor
			}
		}
	}
	t.Fatalf("rule %s not found", uid)
	return ""
}

// The 5h rule and its notification are WANTED (operator ruling 2026-09-30). It must exist, stay at
// warning severity, fire immediately (for: 0m) and NOT carry keep_firing_for, which would delay the
// clear after the window resets.
func TestFiveHourUsageLimitRuleFiresAndClearsPromptly(t *testing.T) {
	rule := usageRule(t, "pa-monitor-5h-usage-limit-hit")

	if rule.Title != "pa-monitor 5h usage limit hit" {
		t.Errorf("5h rule title = %q", rule.Title)
	}
	if rule.Labels["severity"] != "warning" {
		t.Errorf("5h rule severity = %q, want warning", rule.Labels["severity"])
	}
	if rule.Labels["window"] != "5h" {
		t.Errorf("5h rule window = %q, want 5h", rule.Labels["window"])
	}
	if rule.For != "0m" {
		t.Errorf("5h rule must fire immediately with for: 0m, got %q", rule.For)
	}
	if got := keepFiringFor(t, "pa-monitor-5h-usage-limit-hit"); got != "" {
		t.Errorf("5h rule must not set keep_firing_for (it delays the clear after the window resets), got %q", got)
	}
}

// The 5h rule's condition must keep both triggers: the percentage gauge and the limit-hit counter.
func TestFiveHourUsageLimitRuleCondition(t *testing.T) {
	rule := usageRule(t, "pa-monitor-5h-usage-limit-hit")
	for _, need := range []string{
		"max(pa_monitor_block_usage_percentage) > 99",
		"sum(increase(pa_monitor_block_usage_limit_hits_total[5m])) or vector(0)",
	} {
		if !strings.Contains(rule.Expr, need) {
			t.Errorf("5h rule expr lost %q: %s", need, rule.Expr)
		}
	}
}

// The group must evaluate every minute: the evaluation interval is part of the documented
// worst-case detection delay in rules.yaml.
func TestUsageLimitsGroupInterval(t *testing.T) {
	for _, uid := range []string{"pa-monitor-5h-usage-limit-hit", "pa-monitor-weekly-usage-limit-hit"} {
		if got := usageRule(t, uid).Interval; got != "1m" {
			t.Errorf("%s group interval = %q, want 1m; update the worst-case detection delay comment in rules.yaml", uid, got)
		}
	}
}

// The sibling weekly rule keeps its 5m keep_firing_for hold.
func TestWeeklyUsageLimitRuleUnchanged(t *testing.T) {
	rule := usageRule(t, "pa-monitor-weekly-usage-limit-hit")
	if rule.For != "0m" {
		t.Errorf("weekly rule for = %q, want 0m", rule.For)
	}
	if got := keepFiringFor(t, "pa-monitor-weekly-usage-limit-hit"); got != "5m" {
		t.Errorf("weekly rule keep_firing_for = %q, want 5m", got)
	}
	if rule.Labels["severity"] != "warning" || rule.Labels["window"] != "weekly" {
		t.Errorf("weekly rule labels = %v", rule.Labels)
	}
	if !strings.Contains(rule.Expr, "max(pa_monitor_week_usage_percentage) > 99") {
		t.Errorf("weekly rule expr lost its percentage arm: %s", rule.Expr)
	}
}
