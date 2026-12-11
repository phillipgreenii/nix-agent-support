package alertrules

import (
	"os"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	arules "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/alert-rules"
)

// retiredRuleUIDs are the alert rules retired from pg-desk: the four sync_error rules and the work-item
// lookup ceiling rule. Their uids must be in the delete-only file, because Grafana keeps a
// file-provisioned rule live after its file drops it.
var retiredRuleUIDs = []string{
	"pg-desk-sync-error-retrying",
	"pg-desk-sync-error-rows",
	"pg-desk-sync-errors",
	"pg-desk-unreconciled-anchor-age",
	"pg-desk-pr-lookup-ceiling",
}

// liveUIDs reads the rule uids of rule file content through the shared rule
// reader (it reads files, so the content goes through a temporary one).
func liveUIDs(content []byte) (map[string]bool, error) {
	f, err := os.CreateTemp("", "rules-*.yaml")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	if _, err := f.Write(content); err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	rules, err := arules.ReadFile(f.Name())
	if err != nil {
		return nil, err
	}
	live := map[string]bool{}
	for _, r := range rules {
		live[r.UID] = true
	}
	return live, nil
}

type deleteFile struct {
	APIVersion  int `yaml:"apiVersion"`
	Groups      any `yaml:"groups"`
	DeleteRules []struct {
		OrgID int    `yaml:"orgId"`
		UID   string `yaml:"uid"`
	} `yaml:"deleteRules"`
}

// problems returns one line per way the delete-only file is wrong against the native rule
// file: not apiVersion 1, a groups key, an entry without orgId 1, uids that are not exactly
// the retired uids plus the uids of the native rules (each once), or a retired uid still
// defined as a rule.
func problems(deleteYAML, rulesYAML []byte) []string {
	var out []string
	var d deleteFile
	if err := yaml.Unmarshal(deleteYAML, &d); err != nil {
		return []string{"delete file does not parse: " + err.Error()}
	}
	live, err := liveUIDs(rulesYAML)
	if err != nil {
		return []string{"rules file does not parse: " + err.Error()}
	}
	if d.APIVersion != 1 {
		out = append(out, "delete file is not apiVersion 1")
	}
	if d.Groups != nil {
		out = append(out, "delete file has a groups key")
	}
	var got []string
	for _, e := range d.DeleteRules {
		if e.OrgID != 1 {
			out = append(out, "deleteRules entry without orgId 1: "+e.UID)
		}
		got = append(got, e.UID)
	}
	sort.Strings(got)
	want := append([]string(nil), retiredRuleUIDs...)
	for u := range live {
		want = append(want, u)
	}
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		out = append(out, "deleteRules uids "+strings.Join(got, ",")+" are not exactly the retired uids and the native rule uids "+strings.Join(want, ","))
	}
	for _, u := range retiredRuleUIDs {
		if live[u] {
			out = append(out, "retired rule "+u+" is still defined in the rule groups")
		}
	}
	return out
}

const goodDelete = `apiVersion: 1
deleteRules:
  - orgId: 1
    uid: pg-desk-sync-error-retrying
  - orgId: 1
    uid: pg-desk-sync-error-rows
  - orgId: 1
    uid: pg-desk-sync-errors
  - orgId: 1
    uid: pg-desk-unreconciled-anchor-age
  - orgId: 1
    uid: pg-desk-pr-lookup-ceiling
  - orgId: 1
    uid: pg-desk-sync-stale
`

const goodRules = `groups:
  - name: g
    interval: 1m
    rules:
      - alert: pg-desk-sync-stale
        expr: vector(1)
        labels:
          rule_uid: pg-desk-sync-stale
`

func TestDeleteFileMatchesRetiredAndPortedRules(t *testing.T) {
	del, err := os.ReadFile("../../grafana/alerting/alerts-delete.yaml")
	if err != nil {
		t.Fatal(err)
	}
	rules, err := os.ReadFile(alertsFilePath)
	if err != nil {
		t.Fatal(err)
	}
	if p := problems(del, rules); len(p) != 0 {
		t.Fatalf("delete file is wrong: %v", p)
	}
}

func TestDeleteFileCheckRejectsDefects(t *testing.T) {
	if p := problems([]byte(goodDelete), []byte(goodRules)); len(p) != 0 {
		t.Fatalf("sound fixture rejected: %v", p)
	}
	cases := []struct {
		name, del, rules, want string
	}{
		{"dropped retired uid", strings.Replace(goodDelete, "  - orgId: 1\n    uid: pg-desk-sync-errors\n", "", 1), goodRules, "are not exactly the retired uids"},
		{"extra uid", goodDelete + "  - orgId: 1\n    uid: pg-desk-liveness-down\n", goodRules, "are not exactly the retired uids"},
		{"native rule without a delete entry", strings.Replace(goodDelete, "  - orgId: 1\n    uid: pg-desk-sync-stale\n", "", 1), goodRules, "are not exactly the retired uids"},
		{"wrong org", strings.Replace(goodDelete, "orgId: 1", "orgId: 2", 1), goodRules, "without orgId 1"},
		{"groups key", goodDelete + "groups: []\n", goodRules, "groups key"},
		{"retired rule still defined", goodDelete, goodRules + "      - alert: pg-desk-sync-error-rows\n        expr: vector(1)\n        labels:\n          rule_uid: pg-desk-sync-error-rows\n", "still defined"},
	}
	for _, c := range cases {
		p := problems([]byte(c.del), []byte(c.rules))
		if !strings.Contains(strings.Join(p, "\n"), c.want) {
			t.Errorf("%s: want a problem containing %q, got %v", c.name, c.want, p)
		}
	}
}
