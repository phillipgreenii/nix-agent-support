package alertrules

import (
	"testing"

	arules "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/alert-rules"
)

// alertsFilePath is grafana/alerting/alerts.yaml seen from this package.
const alertsFilePath = "../../grafana/alerting/alerts.yaml"

// readRule returns the rule with uid from alerts.yaml through the shared rule
// reader (packages/alert-rules), so these tests keep working when the rule moves
// to a native Prometheus rule file.
func readRule(t *testing.T, uid string) arules.Rule {
	t.Helper()
	rules, err := arules.ReadFile(alertsFilePath)
	if err != nil {
		t.Fatal(err)
	}
	r, ok := arules.Find(rules, uid)
	if !ok {
		t.Fatalf("rule %s not found", uid)
	}
	return r
}
