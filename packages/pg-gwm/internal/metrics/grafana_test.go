package metrics

import (
	"bytes"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-gwm/internal/state"
	alertrules "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/alert-rules"
	"github.com/phillipgreenii/x/scrapesnap"
)

var metricToken = regexp.MustCompile(`pg_gwm_[a-z_]+`)

// exportedNames are the series names Render emits, with the histogram suffixes.
func exportedNames() map[string]bool {
	free, floor, preserved, age := uint64(1), uint64(1), 1, 1.0
	out := Render(Snapshot{
		ReaperLastSuccessAge: &age, ConfigValid: true, Unmanaged: &preserved,
		Repos: []Repo{{
			Label: "r-abcdef", HaveState: true, FreeBytes: &free, FloorBytes: &floor, Preserved: &preserved,
			LastReapAge: &age, IncompleteRuns: &preserved, Worktrees: map[string]int{}, Counters: &state.RepoCounters{},
		}},
	})
	// The exporter also writes the collector's freshness series after Render.
	var fresh bytes.Buffer
	_ = scrapesnap.WriteFreshness(&fresh, FreshnessNS, scrapesnap.Freshness{LastSuccess: time.Unix(1, 0)})
	out += fresh.String()
	names := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		names[metricToken.FindString(line)] = true
	}
	return names
}

// Every pg_gwm_* token in an alert expression or a dashboard panel is a series
// the exporter serves; a rename in Render without the rule files fails here.
func TestGrafanaFilesOnlyReadExportedSeries(t *testing.T) {
	names := exportedNames()
	// The native rule file is read through the shared rule reader; its expressions and annotation
	// text are what the old Grafana files carried.
	rules, err := alertrules.ReadFile("../../alerting/rules.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) != 7 {
		t.Fatalf("the rule file holds %d rules, want 7", len(rules))
	}
	var ruleText strings.Builder
	for _, r := range rules {
		ruleText.WriteString(r.UID + "\n" + r.Expr + "\n")
		for _, v := range r.Annotations {
			ruleText.WriteString(v + "\n")
		}
	}
	dash, err := os.ReadFile("../../grafana/pg-gwm.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range []struct{ name, text string }{
		{"alerting/rules.yaml", ruleText.String()}, {"grafana/pg-gwm.json", string(dash)},
	} {
		f := in.name
		toks := metricToken.FindAllString(in.text, -1)
		if len(toks) == 0 && strings.HasSuffix(f, ".json") {
			t.Fatalf("%s: no metric tokens found", f)
		}
		for _, tok := range toks {
			// "pg_gwm_" alone is prose.
			if tok == Prefix {
				continue
			}
			if !names[tok] {
				t.Errorf("%s reads %s, which Render does not export", f, tok)
			}
		}
	}
}

// The series list is not a wildcard: a token no one exports still fails.
func TestExportedNamesRejectsUnknownSeries(t *testing.T) {
	names := exportedNames()
	if !names["pg_gwm_collector_last_success_timestamp_seconds"] {
		t.Error("the collector freshness series are not counted as exported")
	}
	if names["pg_gwm_collector_not_a_series"] {
		t.Error("an unexported series counted as exported")
	}
}

// The dashboard's Current leases table colours every status the exporter
// knows, so a new status cannot show uncoloured.
func TestLeasesTableMapsEveryStatus(t *testing.T) {
	b, err := os.ReadFile("../../grafana/pg-gwm.json")
	if err != nil {
		t.Fatal(err)
	}
	var dash struct {
		Panels []struct {
			ID          int `json:"id"`
			FieldConfig struct {
				Overrides []struct {
					Matcher struct {
						Options string `json:"options"`
					} `json:"matcher"`
					Properties []struct {
						ID    string          `json:"id"`
						Value json.RawMessage `json:"value"`
					} `json:"properties"`
				} `json:"overrides"`
			} `json:"fieldConfig"`
		} `json:"panels"`
	}
	if err := json.Unmarshal(b, &dash); err != nil {
		t.Fatal(err)
	}
	mapped := map[string]bool{}
	for _, p := range dash.Panels {
		if p.ID != 12 {
			continue
		}
		for _, o := range p.FieldConfig.Overrides {
			if o.Matcher.Options != "Status" {
				continue
			}
			for _, prop := range o.Properties {
				if prop.ID != "mappings" {
					continue
				}
				var ms []struct {
					Options map[string]json.RawMessage `json:"options"`
				}
				if err := json.Unmarshal(prop.Value, &ms); err != nil {
					t.Fatal(err)
				}
				for _, m := range ms {
					for k := range m.Options {
						mapped[k] = true
					}
				}
			}
		}
	}
	for _, s := range Statuses {
		if !mapped[s] {
			t.Errorf("the Current leases table (panel 12) has no colour mapping for status %q", s)
		}
	}
	if len(mapped) != len(Statuses) {
		t.Errorf("panel 12 maps %d statuses, the exporter knows %d", len(mapped), len(Statuses))
	}
}
