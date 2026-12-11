package alertrules

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"testing"

	alertrules "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/alert-rules"
)

// rulesPath is the router's native Prometheus rule file seen from this package's directory. The
// module's go-tests check already carries the packages/pg-router fileset.
const rulesPath = "../../alerting/rules.yaml"

// loadRules reads every rule of the native rule file through the shared alert rule reader.
func loadRules(t *testing.T) []alertrules.Rule {
	t.Helper()
	rules, err := alertrules.ReadFile(rulesPath)
	if err != nil {
		t.Fatal(err)
	}
	return rules
}

// wrapped matches the native form of a ported rule: the Grafana query A wrapped with the threshold of
// its refId C, `(<A>) <op> <threshold>`.
var wrapped = regexp.MustCompile(`(?s)^\((.*)\) (>|<) ([0-9.]+)$`)

// splitWrapped returns the bare query A, the threshold operator name (gt or lt) and the threshold.
func splitWrapped(t *testing.T, uid, expr string) (a, op, threshold string) {
	t.Helper()
	m := wrapped.FindStringSubmatch(strings.TrimSpace(expr))
	if m == nil {
		t.Fatalf("rule %s: expr is not `(<query>) <op> <threshold>`: %q", uid, expr)
	}
	op = "gt"
	if m[2] == "<" {
		op = "lt"
	}
	return m[1], op, m[3]
}

// ruleBlock returns a text rendering of one native rule that the assertions of this package search with
// strings.Contains: its uid, title, `for`, `keepFiringFor`, every label as `name: value`, every
// annotation as `name: value`, and the bare query as `expr:` with the threshold as `type:` and `params:`.
func ruleBlock(t *testing.T, uid string) string {
	t.Helper()
	r, ok := alertrules.Find(loadRules(t), uid)
	if !ok {
		t.Fatalf("rule %s not found", uid)
	}
	return renderBlock(t, r)
}

func renderBlock(t *testing.T, r alertrules.Rule) string {
	t.Helper()
	a, op, thr := splitWrapped(t, r.UID, r.Expr)
	var b strings.Builder
	fmt.Fprintf(&b, "uid: %s\ntitle: %s\nfor: %s\n", r.UID, r.Title, r.For)
	if r.KeepFiringFor != "" {
		fmt.Fprintf(&b, "keepFiringFor: %s\n", r.KeepFiringFor)
	}
	b.WriteString("labels:\n")
	for _, k := range sortedKeys(r.Labels) {
		fmt.Fprintf(&b, "  %s: %s\n", k, r.Labels[k])
	}
	b.WriteString("annotations:\n")
	for _, k := range sortedKeys(r.Annotations) {
		fmt.Fprintf(&b, "  %s: %s\n", k, r.Annotations[k])
	}
	fmt.Fprintf(&b, "expr: %s\ntype: %s\nparams: [%s]\n", a, op, thr)
	return b.String()
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ruleExpr returns the bare query of a block made by ruleBlock.
func ruleExpr(t *testing.T, block string) string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^\s*expr: (.+)$`).FindStringSubmatch(block)
	if m == nil {
		t.Fatal("no expr in rule")
	}
	return m[1]
}

// renderAll returns the rendering of every rule, joined, for assertions that scan all rules.
func renderAll(t *testing.T) []byte {
	t.Helper()
	var b strings.Builder
	for _, r := range loadRules(t) {
		b.WriteString(renderBlock(t, r))
	}
	return []byte(b.String())
}

// deleteFilePath is the Grafana deleteRules file that removes the rules provisioned before the port.
const deleteFilePath = "../../grafana/alerting/alerts-delete.yaml"
