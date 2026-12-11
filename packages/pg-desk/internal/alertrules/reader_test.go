package alertrules

import (
	"os"
	"strings"
	"testing"

	arules "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/alert-rules"
)

// alertsFilePath is the native Prometheus rule file alerting/rules.yaml seen from this package.
const alertsFilePath = "../../alerting/rules.yaml"

// readRule returns the rule with uid from the native rule file through the shared rule
// reader (packages/alert-rules).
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

// nativeExpr is the expr the native rule file carries for a modelled query: the Grafana query
// wrapped with its threshold, `(<query>) <op> <threshold>` (cmp is `<op> <threshold>`).
func nativeExpr(query, cmp string) string { return "(" + query + ") " + cmp }

// noDataStateOf is the noDataState the rule had in Grafana. Every pg-desk rule had OK, and a native
// Prometheus rule only alerts on a non-empty result, which is what OK meant (an empty result is
// Normal), so a native rule reads as OK; a Grafana-format rule reports its own value.
func noDataStateOf(t *testing.T, uid string) string {
	t.Helper()
	r := readRule(t, uid)
	if r.Engine == "grafana" {
		return r.NoDataState
	}
	return "OK"
}

// ruleBlockOf returns the text of the rule with uid in the native rule file: from its `- alert:`
// line to the next rule's, so the rule's own fields and the comment above the next rule.
func ruleBlockOf(t *testing.T, uid string) string {
	t.Helper()
	b, err := os.ReadFile(alertsFilePath)
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	i := strings.Index(src, "- alert: "+uid+"\n")
	if i < 0 {
		t.Fatalf("rule %s not found", uid)
	}
	rest := src[i+1:]
	if j := strings.Index(rest, "- alert:"); j >= 0 {
		rest = rest[:j]
	}
	return rest
}

// requireText fails for each needle the rule block lacks.
func requireText(t *testing.T, block string, needles ...string) {
	t.Helper()
	for _, need := range needles {
		if !strings.Contains(block, need) {
			t.Errorf("rule lost %q", need)
		}
	}
}
