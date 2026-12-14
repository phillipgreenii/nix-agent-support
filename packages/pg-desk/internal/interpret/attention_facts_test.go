package interpret

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/gather"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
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
	for _, tc := range ciStateCases(t) {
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

type ciStateCase struct {
	name  string
	facts gather.Facts
	cfg   *config.Config
	want  string
}

// ciStateCases is the CI-state fixture table shared by the stored-state
// agreement tests.
func ciStateCases(t *testing.T) []ciStateCase {
	t.Helper()
	head := map[string]any{"head_sha": "new"}
	excludeBuild := wiringConfig()
	excludeBuild.CheckInterpreters = []config.CheckInterpreterConfig{{Type: "x", Patterns: []string{"^build$"}}}
	exemptFailing := wiringConfig()
	exemptFailing.ReviewExemptChecks = []string{exemptJob}

	deterministic := factsFor(t, map[string]any{"author": "me", "title": "fix: nil", "state": "open"})
	deterministic.CI, _ = json.Marshal(map[string]any{"runs": []map[string]any{{"name": "build", "status": "completed", "conclusion": "success"}}})

	return []ciStateCase{
		{"no CI data", factsFor(t, map[string]any{"author": "me", "state": "open"}), wiringConfig(), "none"},
		{"green run", deterministic, wiringConfig(), "success"},
		{"in-flight run", teamPRFacts(t, head, []map[string]any{inFlightRun("build", "1")}), wiringConfig(), "pending"},
		{"failing check", teamPRFacts(t, head, []map[string]any{ciRun("build", "failure", "new", "1", 1)}), wiringConfig(), "failure"},
		{"failing check excluded by check_interpreters", teamPRFacts(t, head, []map[string]any{ciRun("build", "failure", "new", "1", 1)}), excludeBuild, "none"},
		{"failing check covered by review_exempt_checks", teamPRFacts(t, head, []map[string]any{failedRunWithJobs("ci", "1", job(exemptJob, "failure"))}), exemptFailing, "failure"},
	}
}

// projectedFacts writes factsJSON as a PR entity of a real store and reads its
// narrow projection back, so a test sees exactly what attention reads.
func projectedFacts(t *testing.T, factsJSON string) string {
	t.Helper()
	st := store.OpenNewSchemaForTest(t)
	ctx := context.Background()
	if err := st.UpsertEntityForTest(ctx, store.Entity{Repo: "example/repo", EntityType: "pr", EntityID: "example/repo#1", Facts: factsJSON, AsOf: "2026-10-06T11:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	ents, err := st.ListEntitiesForFocus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != 1 {
		t.Fatalf("entities = %d, want 1", len(ents))
	}
	if ents[0].Facts == factsJSON {
		t.Fatal("ListEntitiesForFocus returned the full facts, want the narrow projection")
	}
	return ents[0].Facts
}

// The facts attention builds from the narrow projection and the stored CI
// state equal the facts derived from the full facts, for every CI fixture.
func TestPRAttentionFactsFromStored_MatchesDerive(t *testing.T) {
	for _, tc := range ciStateCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			full := mustFactsJSON(t, tc.facts)
			interp, err := Interpret(tc.facts, wiringClock, tc.cfg)
			if err != nil {
				t.Fatalf("Interpret: %v", err)
			}
			got, err := PRAttentionFactsFromStored(projectedFacts(t, full), interp.CIState)
			if err != nil {
				t.Fatalf("PRAttentionFactsFromStored: %v", err)
			}
			want, err := DerivePRAttentionFacts(full, tc.cfg)
			if err != nil {
				t.Fatalf("DerivePRAttentionFacts: %v", err)
			}
			if got != want {
				t.Fatalf("from stored = %+v, derived = %+v; they must agree", got, want)
			}
		})
	}
	t.Run("draft and closed decode like the full facts", func(t *testing.T) {
		for _, show := range []string{`{"state":"open","draft":true}`, `{"state":"closed"}`, `{"state":"merged","merged":true}`} {
			full := `{"pr_show":` + show + `}`
			got, err := PRAttentionFactsFromStored(projectedFacts(t, full), "none")
			if err != nil {
				t.Fatalf("%s: %v", show, err)
			}
			want, err := DerivePRAttentionFacts(full, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("%s: from stored = %+v, derived = %+v", show, got, want)
			}
		}
	})
	t.Run("a projection of facts with no pr_show is the missing-section error", func(t *testing.T) {
		_, err := PRAttentionFactsFromStored(projectedFacts(t, `{"issue_show":{"state":"open"}}`), "failure")
		if err == nil || !strings.Contains(err.Error(), "carry no pr_show") {
			t.Fatalf("err = %v, want the no pr_show error", err)
		}
	})
	t.Run("absent, null and undecodable sections are errors", func(t *testing.T) {
		for _, bad := range []string{`{}`, `{"pr_show":null}`, `{"pr_show":{"state":null,"draft":null}}`, `not json`, `{"pr_show":"x"}`, ``} {
			if _, err := PRAttentionFactsFromStored(bad, "success"); err == nil || !strings.Contains(err.Error(), "interpret:") {
				t.Errorf("%q: err = %v, want an error", bad, err)
			}
		}
	})
}
