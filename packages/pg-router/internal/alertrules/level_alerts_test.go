package alertrules

import (
	"os"
	"strings"
	"testing"
)

// unquoteExpr strips the quotes a YAML scalar carries when the expression needs
// them.
func unquoteExpr(s string) string {
	if len(s) >= 2 && (s[0] == '\'' || s[0] == '"') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

// awakeExpr is the self-scrape gate of the short-for rules: Prometheus's own up series has at least
// 8 of the 10 samples a 30 second scrape leaves in 5 minutes, which is false in a sleep or a DarkWake.
const awakeExpr = `(sum_over_time(up{job="prometheus"}[5m]) >= 8)`

// The seven level alerts. Each has a rule test in grafana/alerting/rule-tests named for its
// uid, a rule_uids entry in check-alert-rules.sh (TestLevelAlertsAreChecked) and static
// annotations (the probe copies them into beads).
var levelAlerts = []struct {
	uid, expr, forDur, noData string
}{
	{
		"pg-router-sensor-stale",
		`(max by (sensor)(pg_router_sensor_last_observed_age_seconds > bool 600) and on() ` + awakeExpr + `) or ((vector(1) unless on() (count(pg_router_sensor_last_observed_age_seconds) > 0)) and on() ` + awakeExpr + `) or vector(0)`,
		"for: 5m", "noDataState: OK",
	},
	{
		"pg-router-resource-held-nonbest",
		`max by (resource)(last_over_time(pg_router_resource_level{resource!~"aws_sso_zr|ram"}[10m]) > 0) unless on(resource) (max by (resource)(last_over_time(pg_router_resource_reading{resource=~"git_auth_.+",unit="s_left"}[30m])) < 7200)`,
		"for: 6h", "noDataState: OK",
	},
	{
		"pg-router-git-auth-expiring",
		`max by (resource)(last_over_time(pg_router_resource_reading{resource=~"git_auth_.+",unit="s_left"}[30m]) < bool 7200)`,
		"for: 5m", "noDataState: OK",
	},
	{
		"pg-router-role-paused-long",
		`max by (role)(last_over_time(pg_router_role_paused[10m]) > 0)`,
		"for: 4h", "noDataState: OK",
	},
	{
		"pg-router-sensor-pull-failing",
		`(sum by (sensor)(increase(pg_router_sensor_pull_failures_total[15m])) / sum by (sensor)(increase(pg_router_sensor_pull_total[15m])) > 0.3) and on() (min_over_time((sum(sum_over_time(up{job="prometheus"}[5m])) or vector(0))[15m:1m]) >= 8)`,
		"for: 5m", "noDataState: OK",
	},
	{
		"pg-router-override-left",
		`max by (resource)(pg_router_resource_level_override_active == 1) and on(resource) pg_router_resource_level_lease_remaining_seconds`,
		"for: 12h", "noDataState: OK",
	},
	{
		"pg-router-level-events-rejected",
		`sum by (reason)(increase(pg_router_level_events_rejected_total[15m])) > 0`,
		"for: 0s", "noDataState: OK",
	},
}

func TestLevelAlerts(t *testing.T) {
	for _, tc := range levelAlerts {
		r := ruleBlock(t, tc.uid)
		if got := unquoteExpr(ruleExpr(t, r)); got != tc.expr {
			t.Errorf("%s expr:\n got %q\nwant %q", tc.uid, got, tc.expr)
		}
		for _, need := range []string{tc.forDur, tc.noData, "execErrState: Error", "severity: warning", "condition: C", "params: [0]", "type: gt", "reducer: last", "from: 600"} {
			if tc.uid == "pg-router-git-auth-expiring" && need == "from: 600" {
				need = "from: 1800"
			}
			if !strings.Contains(r, need) {
				t.Errorf("%s lost %q", tc.uid, need)
			}
		}
		if tc.uid == "pg-router-git-auth-expiring" && !strings.Contains(r, "keepFiringFor: 10m") {
			t.Errorf("%s lost keepFiringFor: 10m", tc.uid)
		}
		i, j := strings.Index(r, "annotations:"), strings.Index(r, "data:")
		if i < 0 || j < i || strings.Contains(r[i:j], "{{") {
			t.Errorf("%s annotations must exist and be static", tc.uid)
		}
		if strings.Contains(r, "pg_router_gate") {
			t.Errorf("%s names a removed gate metric", tc.uid)
		}
	}
}

// A sleeping laptop must not page the sensor-stale rule: the expression returns a 0 sample while
// the host sleeps (an empty result would read as no data), and its sensor branch and its absence
// branch are each gated on the same self-scrape condition the liveness rule uses. The absence of
// every sensor series while the host is awake is the second branch (a constant 1), so the rule
// keeps noDataState: OK.
func TestSensorStaleIsGatedOnAwake(t *testing.T) {
	r := ruleBlock(t, "pg-router-sensor-stale")
	live := unquoteExpr(ruleExpr(t, ruleBlock(t, "pg-router-liveness-down")))
	if !strings.Contains(live, awakeExpr) {
		t.Fatalf("test bug: the liveness rule no longer carries the self-scrape gate %q", awakeExpr)
	}
	if got := strings.Count(unquoteExpr(ruleExpr(t, r)), awakeExpr); got != 2 {
		t.Errorf("sensor-stale carries the self-scrape gate %d times, want 2 (the sensor branch and the absence branch)", got)
	}
	if !strings.Contains(r, "noDataState: OK") {
		t.Error("sensor-stale keeps noDataState: OK: a gated rule's absence is written into the expression")
	}
}

// host-activity's host_power_last_wake_* gauges mean "user full wake", not "host running": an
// hourly Maintenance Sleep refreshes the last-sleep stamp while full wakes are rare, so a rule
// gated on them was muted for most awake time (451 of 7566 scraped minutes over 7 days). No rule
// may read them; the awake gate is Prometheus's own up{job="prometheus"} self-scrape.
func TestNoRuleGatesOnFullWakeGauges(t *testing.T) {
	data, err := os.ReadFile("../../grafana/alerting/alerts.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"host_power_last_wake", "host_power_last_sleep"} {
		if strings.Contains(string(data), name) {
			if i := strings.Index(string(data), name); i >= 0 {
				line := strings.Count(string(data[:i]), "\n") + 1
				t.Errorf("alerts.yaml line %d reads %s; gate on sum_over_time(up{job=\"prometheus\"}[5m]) >= 8 instead", line, name)
			}
		}
	}
}

// override-left excludes an until-cleared override: it joins on the lease series, which
// the metrics emit only for a level that has an expiry.
func TestOverrideLeftExcludesUntilCleared(t *testing.T) {
	got := unquoteExpr(ruleExpr(t, ruleBlock(t, "pg-router-override-left")))
	if !strings.Contains(got, "and on(resource) pg_router_resource_level_lease_remaining_seconds") {
		t.Errorf("override-left must join on the lease series: %q", got)
	}
}

// Every rule uid the Go tests pin is wrapped and tested by check-alert-rules.sh.
func TestLevelAlertsAreChecked(t *testing.T) {
	b := readFileT(t, "../../check-alert-rules.sh")
	for _, tc := range levelAlerts {
		if !strings.Contains(b, `"`+tc.uid+`"`) {
			t.Errorf("check-alert-rules.sh rule_uids lacks %s", tc.uid)
		}
		readFileT(t, "../../grafana/alerting/rule-tests/"+tc.uid+".test.yaml")
	}
}

func readFileT(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
