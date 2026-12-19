package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/attentionactions"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
)

func testActionsRegistry() *attentionactions.Registry {
	return &attentionactions.Registry{
		SchemaVersion: 1,
		Actions: []attentionactions.Action{
			{ID: "dry", Label: "Dry run", Agent: "allowed", Argv: []string{"/nix/store/x/bin/t"}},
			{ID: "apply", Label: "Apply", Agent: "human_only", Destructive: true, Confirm: true},
			{ID: "look", Label: "Look", Agent: "allowed"},
			{ID: "bad", Label: "Bad", Agent: "robot"},
		},
		Rules: []attentionactions.Rule{
			{Source: "src-a", Type: "alert", MatchKeys: []string{"k1", "k2"}, ActionIDs: []string{"apply", "dry"}},
			{MatchKeys: []string{"k1"}, MinSeverity: "high", ActionIDs: []string{"look", "dry"}},
			{MatchKeys: []string{"k1"}, ActionIDs: []string{"ghost"}},
		},
	}
}

func offerIDsOf(m MergedAttentionItem) []string {
	ids := []string{}
	for _, o := range m.Actions {
		ids = append(ids, o.ID)
	}
	return ids
}

func TestAttentionActions_MatchingAndOrder(t *testing.T) {
	reg := testActionsRegistry()
	var diag bytes.Buffer
	perSource := map[string][]schema.AttentionItem{
		"src-a": {
			{Type: "alert", ID: "1", Severity: schema.SeverityCritical, MatchKey: "k1", ActionIDs: []string{"look", "bad"}},
			{Type: "alert", ID: "2", Severity: schema.SeverityLow, MatchKey: "k2"},
			{Type: "alert", ID: "3", Severity: schema.SeverityHigh, MatchKey: "other"},
			{Type: "pr", ID: "4", Severity: schema.SeverityHigh, MatchKey: "k1"},
			{Type: "alert", ID: "5", MatchKey: "k1"}, // no severity
		},
		"src-b": {
			{Type: "alert", ID: "6", Severity: schema.SeverityHigh, MatchKey: "k2"},
		},
	}
	got := mergeAttentionItemsWithActions(perSource, []string{"src-a", "src-b"}, reg, &diag)
	byID := map[string]MergedAttentionItem{}
	for _, m := range got {
		byID[m.ID] = m
	}
	cases := map[string][]string{
		// rule1 (apply,dry) + rule2 (look,dry) + producer (look,bad); dedupe
		// keeps first; destructive apply moves last; bad (unknown agent) dropped.
		"1": {"dry", "look", "apply"},
		// rule1 only: low severity fails rule2's floor (and k2 not in it anyway)
		"2": {"dry", "apply"},
		"3": {},
		// type pr: rule1 needs alert; rule2 matches (high >= high)
		"4": {"look", "dry"},
		// missing severity never satisfies min_severity; rule1 matches.
		"5": {"dry", "apply"},
		// src-b: rule1 is src-a only; no rule for k2 elsewhere
		"6": {},
	}
	for id, want := range cases {
		if g := offerIDsOf(byID[id]); !reflect.DeepEqual(g, want) {
			t.Errorf("item %s offers = %v, want %v", id, g, want)
		}
	}
	if !strings.Contains(diag.String(), `"ghost"`) || !strings.Contains(diag.String(), `"bad"`) && !strings.Contains(diag.String(), "unknown agent") {
		t.Errorf("diag missing unknown-id/agent lines: %q", diag.String())
	}
	if byID["3"].Actions != nil {
		t.Errorf("no-match item should have nil actions")
	}
}

func TestAttentionActions_PerContributorBeforeMerge(t *testing.T) {
	reg := testActionsRegistry()
	// src-a's contributor loses (low) but its match_key still adds offers;
	// src-b's winner has no match_key.
	perSource := map[string][]schema.AttentionItem{
		"src-a": {{Type: "alert", ID: "1", Severity: schema.SeverityLow, MatchKey: "k2"}},
		"src-b": {{Type: "alert", ID: "1", Severity: schema.SeverityCritical, ActionIDs: []string{"look"}}},
	}
	got := mergeAttentionItemsWithActions(perSource, []string{"src-a", "src-b"}, reg, nil)
	if len(got) != 1 {
		t.Fatalf("len = %d", len(got))
	}
	if got[0].Severity != schema.SeverityCritical {
		t.Fatalf("winner = %v", got[0].Severity)
	}
	if g, want := offerIDsOf(got[0]), []string{"dry", "look", "apply"}; !reflect.DeepEqual(g, want) {
		t.Errorf("offers = %v, want %v", g, want)
	}
}

func TestAttentionActions_NoRegistryItemsFlow(t *testing.T) {
	perSource := map[string][]schema.AttentionItem{
		"src-a": {{Type: "alert", ID: "1", Severity: schema.SeverityHigh, MatchKey: "k1", ActionIDs: []string{"dry"}}},
	}
	got := mergeAttentionItemsWithActions(perSource, []string{"src-a"}, nil, nil)
	if len(got) != 1 || got[0].Actions != nil || got[0].ActionIDs != nil || got[0].MatchKey != "k1" {
		t.Errorf("got %+v", got)
	}
}

func TestAttentionActions_WireHasNoArgvNorActionIDs(t *testing.T) {
	reg := testActionsRegistry()
	raw := json.RawMessage(`{"type":"alert","id":"1","severity":"high","match_key":"k1","action_ids":["look"],"actions":[{"id":"evil","argv":["rm"]}],"argv":["rm"]}`)
	item, _, err := schema.DecodeAttentionItem(raw)
	if err != nil {
		t.Fatal(err)
	}
	got := mergeAttentionItemsWithActions(map[string][]schema.AttentionItem{"src-a": {item}}, []string{"src-a"}, reg, nil)
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, bad := range []string{"argv", "action_ids", "evil", "/nix/store"} {
		if strings.Contains(s, bad) {
			t.Errorf("wire contains %q: %s", bad, s)
		}
	}
	if !strings.Contains(s, `"match_key":"k1"`) {
		t.Errorf("match_key not kept: %s", s)
	}
	for _, o := range got[0].Actions {
		if o.Agent != schema.AttentionAgentAllowed && o.Agent != schema.AttentionAgentHumanOnly {
			t.Errorf("offer %s agent = %q", o.ID, o.Agent)
		}
	}
}

func writeActionsFile(t *testing.T, dir, content string) string {
	t.Helper()
	p := filepath.Join(dir, "pg-attention-actions", "actions.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAttentionActions_RegistryPath(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if got, want := attentionActionsPath(env(map[string]string{"XDG_CONFIG_HOME": "/x", "HOME": "/h"})), "/x/pg-attention-actions/actions.json"; got != want {
		t.Errorf("xdg path = %q, want %q", got, want)
	}
	if got, want := attentionActionsPath(env(map[string]string{"HOME": "/h"})), "/h/.config/pg-attention-actions/actions.json"; got != want {
		t.Errorf("home path = %q, want %q", got, want)
	}
}

func TestAttentionActions_RegistryDegradation(t *testing.T) {
	cases := map[string]string{
		"malformed": `{not json`,
		"newer":     `{"schema_version": 2, "actions": [], "rules": []}`,
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			p := writeActionsFile(t, t.TempDir(), content)
			var diag bytes.Buffer
			if reg := loadAttentionRegistry(p, &diag); reg != nil {
				t.Fatalf("registry = %+v, want nil", reg)
			}
			if n := strings.Count(strings.TrimSpace(diag.String()), "\n") + 1; n != 1 {
				t.Errorf("diagnostic lines = %d: %q", n, diag.String())
			}
		})
	}
	var diag bytes.Buffer
	if reg := loadAttentionRegistry(filepath.Join(t.TempDir(), "nope.json"), &diag); reg != nil || diag.Len() == 0 {
		t.Errorf("missing file: reg=%v diag=%q", reg, diag.String())
	}
}

// Low disk: a suppressed alert never reaches the aggregator, so only the
// visible item carries the offers.
func TestAttentionActions_LowDiskFixture(t *testing.T) {
	reg := &attentionactions.Registry{
		SchemaVersion: 1,
		Actions: []attentionactions.Action{
			{ID: "disk-reclaim-dry-run", Label: "Reclaim disk (dry run)", Agent: "allowed"},
			{ID: "disk-reclaim-apply", Label: "Reclaim disk", Agent: "human_only", Destructive: true},
		},
		Rules: []attentionactions.Rule{{
			Source: "pg-connector-alert-alertmanager", Type: "alert",
			MatchKeys: []string{"host-disk-low", "host-disk-early-warning"},
			ActionIDs: []string{"disk-reclaim-dry-run", "disk-reclaim-apply"},
		}},
	}
	src := "pg-connector-alert-alertmanager"
	early := schema.AttentionItem{Type: "alert", ID: "early", Severity: schema.SeverityMedium, MatchKey: "host-disk-early-warning"}
	low := schema.AttentionItem{Type: "alert", ID: "low", Severity: schema.SeverityHigh, MatchKey: "host-disk-low"}
	want := []string{"disk-reclaim-dry-run", "disk-reclaim-apply"}
	for name, visible := range map[string]schema.AttentionItem{"early alone": early, "low alone (early suppressed)": low} {
		got := mergeAttentionItemsWithActions(map[string][]schema.AttentionItem{src: {visible}}, []string{src}, reg, nil)
		if len(got) != 1 || !reflect.DeepEqual(offerIDsOf(got[0]), want) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestAttentionActions_CLI_CapDoesNotChangeOffers(t *testing.T) {
	cfg := t.TempDir()
	writeActionsFile(t, cfg, `{"schema_version":1,"actions":[{"id":"dry","label":"Dry","agent":"allowed","argv":["/nix/store/x/bin/t"]}],"rules":[{"match_keys":["k1"],"action_ids":["dry"]}]}`)
	t.Setenv("XDG_CONFIG_HOME", cfg)
	writeFakeBackend(t, "backend-a", `{"protocolVersion":1,"schemaVersion":4,"result":[{"type":"alert","id":"1","summary":"a","severity":"high","match_key":"k1"},{"type":"alert","id":"2","summary":"b","severity":"low","match_key":"k1"}]}`)
	writeAttentionConfigFor(t, "backend-a")

	full, _, code := executePr(t, []string{"attention", "list"})
	if code != 0 {
		t.Fatalf("exit %d: %s", code, full)
	}
	capped, _, code := executePr(t, []string{"attention", "list", "--cap", "1"})
	if code != 0 {
		t.Fatalf("exit %d: %s", code, capped)
	}
	if strings.Count(full, `"id":"dry"`) != 2 || strings.Count(capped, `"id":"dry"`) != 1 {
		t.Errorf("offers: full=%s capped=%s", full, capped)
	}
	if strings.Contains(capped, "argv") {
		t.Errorf("argv on wire: %s", capped)
	}
}

// Running an action writes an audit line under XDG_STATE_HOME; attention
// output never reads it, so the golden is unchanged.
func TestAttentionActions_AuditLineDoesNotChangeOutput(t *testing.T) {
	reg := testActionsRegistry()
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	perSource := map[string][]schema.AttentionItem{
		"src-a": {{Type: "alert", ID: "1", Severity: schema.SeverityHigh, MatchKey: "k1"}},
	}
	render := func() string {
		b, _ := json.Marshal(mergeAttentionItemsWithActions(perSource, []string{"src-a"}, reg, nil))
		return string(b)
	}
	before := render()
	dir := filepath.Join(state, "pg-attention-actions")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "audit.jsonl"), []byte(`{"id":"dry","ok":true}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if after := render(); after != before {
		t.Errorf("output changed:\n%s\n%s", before, after)
	}
}
