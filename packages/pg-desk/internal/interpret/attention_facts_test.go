package interpret

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/gather"
)

func TestDerivePRAttentionFacts(t *testing.T) {
	failedRun := `{"id":"1","name":"build","status":"completed","conclusion":"failure","head_sha":"h1","attempt":1,"jobs":[{"id":"j","name":"lint","status":"completed","conclusion":"failure"}]}`
	facts := func(show, ci string) string {
		s := `{"pr_show":` + show
		if ci != "" {
			s += `,"ci":{"runs":[` + ci + `]}`
		}
		return s + `}`
	}
	open := `{"state":"open","head_sha":"h1"}`

	t.Run("open non-draft failing CI", func(t *testing.T) {
		f, err := DerivePRAttentionFacts(facts(open, failedRun), nil)
		if err != nil {
			t.Fatal(err)
		}
		if !f.Open || f.Draft || f.CIState != "failure" {
			t.Errorf("facts = %+v", f)
		}
	})
	t.Run("review_exempt_checks never softens the display state", func(t *testing.T) {
		f, err := DerivePRAttentionFacts(facts(open, failedRun), &config.Config{ReviewExemptChecks: []string{"lint"}})
		if err != nil {
			t.Fatal(err)
		}
		if f.CIState != "failure" {
			t.Errorf("CIState=%s, want failure (never softened by review_exempt_checks)", f.CIState)
		}
	})
	t.Run("check_interpreters exclusions apply to both", func(t *testing.T) {
		cfg := &config.Config{CheckInterpreters: []config.CheckInterpreterConfig{{Type: "x", Patterns: []string{"^build$"}}}}
		f, err := DerivePRAttentionFacts(facts(open, failedRun), cfg)
		if err != nil {
			t.Fatal(err)
		}
		if f.CIState != "none" {
			t.Errorf("CIState = %s, want none after the exclusion", f.CIState)
		}
	})
	t.Run("draft", func(t *testing.T) {
		f, err := DerivePRAttentionFacts(facts(`{"state":"open","draft":true}`, ""), nil)
		if err != nil || !f.Draft || f.CIState != "none" {
			t.Errorf("facts = %+v err=%v", f, err)
		}
	})
	t.Run("closed", func(t *testing.T) {
		f, err := DerivePRAttentionFacts(facts(`{"state":"closed"}`, ""), nil)
		if err != nil || f.Open {
			t.Errorf("facts = %+v err=%v", f, err)
		}
	})
	t.Run("missing or malformed facts are an error", func(t *testing.T) {
		for _, bad := range []string{`{}`, `not json`, `{"pr_show":"x"}`} {
			if _, err := DerivePRAttentionFacts(bad, nil); err == nil || !strings.Contains(err.Error(), "interpret:") {
				t.Errorf("%q: err = %v, want an error", bad, err)
			}
		}
	})
}

// The CI rollup state Interpret stores with the interpretation is the value
// the attention CI rule would derive from the same facts and config: computed
// after the check_interpreters exclusions and never softened by
// review_exempt_checks (interpret.md, "CI rollup state").
func TestInterpret_CIStateMatchesAttentionFacts(t *testing.T) {
	head := map[string]any{"head_sha": "new"}
	excludeBuild := wiringConfig()
	excludeBuild.CheckInterpreters = []config.CheckInterpreterConfig{{Type: "x", Patterns: []string{"^build$"}}}
	exemptFailing := wiringConfig()
	exemptFailing.ReviewExemptChecks = []string{exemptJob}

	deterministic := factsFor(t, map[string]any{"author": "me", "title": "fix: nil", "state": "open"})
	deterministic.CI, _ = json.Marshal(map[string]any{"runs": []map[string]any{{"name": "build", "status": "completed", "conclusion": "success"}}})

	cases := []struct {
		name  string
		facts gather.Facts
		cfg   *config.Config
		want  string
	}{
		{"no CI data", factsFor(t, map[string]any{"author": "me", "state": "open"}), wiringConfig(), "none"},
		{"green run", deterministic, wiringConfig(), "success"},
		{"in-flight run", teamPRFacts(t, head, []map[string]any{inFlightRun("build", "1")}), wiringConfig(), "pending"},
		{"failing check", teamPRFacts(t, head, []map[string]any{ciRun("build", "failure", "new", "1", 1)}), wiringConfig(), "failure"},
		{"failing check excluded by check_interpreters", teamPRFacts(t, head, []map[string]any{ciRun("build", "failure", "new", "1", 1)}), excludeBuild, "none"},
		{"failing check covered by review_exempt_checks", teamPRFacts(t, head, []map[string]any{failedRunWithJobs("ci", "1", job(exemptJob, "failure"))}), exemptFailing, "failure"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			interp, err := Interpret(tc.facts, wiringClock, tc.cfg)
			if err != nil {
				t.Fatalf("Interpret: %v", err)
			}
			derived, err := DerivePRAttentionFacts(mustFactsJSON(t, tc.facts), tc.cfg)
			if err != nil {
				t.Fatalf("DerivePRAttentionFacts: %v", err)
			}
			if interp.CIState != derived.CIState {
				t.Fatalf("Interpret CIState = %q, DerivePRAttentionFacts CIState = %q; they must agree", interp.CIState, derived.CIState)
			}
			if interp.CIState != tc.want {
				t.Fatalf("CIState = %q, want %q", interp.CIState, tc.want)
			}
		})
	}
	t.Run("no pr_show stores no state", func(t *testing.T) {
		interp, err := Interpret(gather.Facts{RemovedState: "not_found"}, wiringClock, wiringConfig())
		if err != nil {
			t.Fatal(err)
		}
		if interp.CIState != "" {
			t.Fatalf("CIState = %q, want empty for an interpretation with no pr_show", interp.CIState)
		}
	})
}
