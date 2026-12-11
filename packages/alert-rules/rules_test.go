package alertrules

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const grafanaFixture = `apiVersion: 1
groups:
  - orgId: 1
    name: g1
    folder: Host
    interval: 1m
    rules:
      - uid: demo-high
        title: Demo is high
        condition: C
        for: 5m
        noDataState: OK
        labels:
          severity: warning
        annotations:
          summary: high
        data:
          - refId: A
            model:
              refId: A
              expr: demo_value > 3
          - refId: B
            model:
              refId: B
              expr: demo_other
          - refId: C
            model:
              refId: C
              type: threshold
              conditions:
                - evaluator:
                    type: gt
                    params: [1.5]
      - uid: demo-second
        title: Second
        data:
          - refId: A
            model:
              expr: second_metric
`

const promFixture = `groups:
  - name: g1
    interval: 1m
    rules:
      - alert: DemoHigh
        expr: demo_value > 3
        for: 5m
        labels:
          severity: warning
          rule_uid: demo-high
        annotations:
          title: Demo is high
      - alert: Second
        expr: second_metric
        labels:
          rule_uid: demo-second
        annotations:
          title: Second
`

func write(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func uids(rs []Rule) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.UID)
	}
	return out
}

func TestGrafanaFormat(t *testing.T) {
	p := write(t, "a.yaml", grafanaFixture)
	rs, err := ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(uids(rs), []string{"demo-high", "demo-second"}) {
		t.Fatalf("uids in file order = %v", uids(rs))
	}
	r := rs[0]
	if r.Engine != EngineGrafana || r.Title != "Demo is high" || r.Group != "g1" || r.Folder != "Host" ||
		r.Interval != "1m" || r.For != "5m" || r.NoDataState != "OK" || r.Expr != "demo_value > 3" ||
		r.OtherExprs["B"] != "demo_other" || r.Labels["severity"] != "warning" ||
		r.Annotations["summary"] != "high" || r.SourceFile != p {
		t.Errorf("grafana mapping wrong: %+v", r)
	}
	if r.Threshold == nil || *r.Threshold != 1.5 {
		t.Errorf("threshold = %v, want 1.5", r.Threshold)
	}
	if rs[1].Threshold != nil {
		t.Errorf("a rule without a threshold has Threshold %v", *rs[1].Threshold)
	}
}

func TestNativeFormatAndEngines(t *testing.T) {
	p := write(t, "p.yaml", promFixture)
	rs, err := ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	r := rs[0]
	if r.Engine != EnginePrometheus || r.UID != "demo-high" || r.Title != "Demo is high" || r.Group != "g1" ||
		r.Interval != "1m" || r.For != "5m" || r.Expr != "demo_value > 3" || r.Threshold != nil ||
		r.NoDataState != "" || r.Folder != "" {
		t.Errorf("native mapping wrong: %+v", r)
	}
	loki, err := ReadFile(p, WithEngine("loki"))
	if err != nil {
		t.Fatal(err)
	}
	if loki[0].Engine != EngineLoki {
		t.Errorf("engine = %q, want loki", loki[0].Engine)
	}
}

// The same rule in both formats yields the same result.
func TestBothFormatsYieldTheSameRule(t *testing.T) {
	g, err := ReadFile(write(t, "g.yaml", grafanaFixture))
	if err != nil {
		t.Fatal(err)
	}
	n, err := ReadFile(write(t, "n.yaml", promFixture))
	if err != nil {
		t.Fatal(err)
	}
	if len(g) != len(n) {
		t.Fatalf("%d vs %d rules", len(g), len(n))
	}
	for i := range g {
		if !Equal(g[i], n[i]) {
			t.Errorf("rule %d: %q vs %q are not equal by uid", i, g[i].UID, n[i].UID)
		}
		if g[i].Expr != n[i].Expr || g[i].For != n[i].For || g[i].Title != n[i].Title {
			t.Errorf("rule %d differs in expr, for or title: %+v vs %+v", i, g[i], n[i])
		}
	}
	if Equal(g[0], n[1]) {
		t.Error("different uids compared equal")
	}
	if r, ok := Find(n, "demo-second"); !ok || r.Expr != "second_metric" {
		t.Errorf("Find = %+v %v", r, ok)
	}
	if _, ok := Find(n, "nope"); ok {
		t.Error("Find found a missing uid")
	}
}

func TestDeleteFile(t *testing.T) {
	p := write(t, "d.yaml", "apiVersion: 1\ndeleteRules:\n  - orgId: 1\n    uid: b\n  - orgId: 1\n    uid: a\n")
	got, err := ReadDeleteFile(p)
	if err != nil || !reflect.DeepEqual(got, []string{"b", "a"}) {
		t.Fatalf("ReadDeleteFile = %v, %v", got, err)
	}
	if _, err := ReadFile(p); err == nil || !strings.Contains(err.Error(), p) {
		t.Errorf("ReadFile on a delete file: err = %v, want one naming the file", err)
	}
}

// A rule file that also carries retirement entries is a rule file.
func TestRuleFileWithDeleteRules(t *testing.T) {
	p := write(t, "m.yaml", "apiVersion: 1\ndeleteRules:\n  - orgId: 1\n    uid: gone\n"+strings.TrimPrefix(grafanaFixture, "apiVersion: 1\n"))
	rs, err := ReadFile(p)
	if err != nil || len(rs) != 2 {
		t.Fatalf("ReadFile = %d rules, %v", len(rs), err)
	}
	got, err := ReadDeleteFile(p)
	if err != nil || !reflect.DeepEqual(got, []string{"gone"}) {
		t.Fatalf("ReadDeleteFile = %v, %v", got, err)
	}
}

func TestErrorsNameTheFile(t *testing.T) {
	bad := write(t, "bad.yaml", "groups: [unclosed\n")
	if _, err := ReadFile(bad); err == nil || !strings.Contains(err.Error(), bad) {
		t.Errorf("invalid YAML: err = %v", err)
	}
	nouid := write(t, "nouid.yaml", "groups:\n  - name: g\n    rules:\n      - alert: X\n        expr: y\n")
	if _, err := ReadFile(nouid); err == nil || !strings.Contains(err.Error(), nouid) {
		t.Errorf("native rule without rule_uid: err = %v", err)
	}
	nouid2 := write(t, "nouid2.yaml", "groups:\n  - name: g\n    rules:\n      - title: T\n")
	if _, err := ReadFile(nouid2); err == nil {
		t.Error("grafana rule without uid read cleanly")
	}
	if _, err := ReadFile(filepath.Join(t.TempDir(), "missing.yaml")); err == nil {
		t.Error("a missing file read cleanly")
	}
	if _, err := ReadDeleteFile(bad); err == nil {
		t.Error("ReadDeleteFile on invalid YAML read cleanly")
	}
}

func TestKeepFiringForReadsBothSpellings(t *testing.T) {
	native, err := ReadFile(write(t, "p.yaml", strings.Replace(promFixture, "        for: 5m\n", "        for: 5m\n        keep_firing_for: 10m\n", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if native[0].KeepFiringFor != "10m" || native[1].KeepFiringFor != "" {
		t.Errorf("native keep_firing_for = %q and %q, want 10m and empty", native[0].KeepFiringFor, native[1].KeepFiringFor)
	}
	grafana, err := ReadFile(write(t, "g.yaml", strings.Replace(grafanaFixture, "        for: 5m\n", "        for: 5m\n        keepFiringFor: 15m\n", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if grafana[0].KeepFiringFor != "15m" {
		t.Errorf("grafana keepFiringFor = %q, want 15m", grafana[0].KeepFiringFor)
	}
}
