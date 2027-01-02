package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"
)

// TestCorpusRecipeRunnerRowsGradeCorrect replays every row tagged recipe-runner
// through the effect engine with the row's own runner policy (ADR 0144, decision
// 7) and requires each to grade correct, and the verdict of each to carry the
// reason slug the decision log groups by. The rows for the default approval are
// paired with the abstain rows that share their command, so an engine that
// approved everything, or abstained on everything, fails one of the two.
func TestCorpusRecipeRunnerRowsGradeCorrect(t *testing.T) {
	rows, err := loadCorpusRows([]string{"../../internal/goldencorpus/testdata/corpus.json"})
	if err != nil {
		t.Fatal(err)
	}
	var picked []goldencorpus.Row
	for _, r := range rows {
		if slices.Contains(r.Tags, "recipe-runner") {
			picked = append(picked, r)
		}
	}
	if len(picked) < 24 {
		t.Fatalf("recipe-runner rows = %d, want at least 24; the guard would be vacuous", len(picked))
	}
	results, counts := evaluateCorpusRows(picked)
	if counts["correct"] != len(picked) {
		for _, r := range results {
			if r.Category != "correct" {
				t.Errorf("case %q: expected %s, replayed %s (%s)", r.Case, r.ExpectedVerdict, r.ReplayDecision, r.ReplayReason)
			}
		}
	}
	wantSlug := map[string]string{
		"recipe_runner_human_flag":                  "recipe-runner/human-flag: ",
		"recipe_runner_human_flag_bypass_mode":      "recipe-runner/human-flag: ",
		"recipe_runner_human_flag_expansion":        "recipe-runner/human-flag-expansion: ",
		"recipe_runner_human_flag_shell_text":       "recipe-runner/human-flag-evaluator: ",
		"recipe_runner_human_flag_xargs":            "recipe-runner/human-flag-evaluator: ",
		"recipe_runner_display_secret":              "recipe-runner/display-secret: ",
		"recipe_runner_display_secret_after_option": "recipe-runner/display-secret: ",
		"recipe_runner_display_into_pipe":           "recipe-runner/display-pipe: ",
		"recipe_runner_flag":                        "recipe-runner/flag: ",
		"recipe_runner_outside_roots":               "recipe-runner/outside-roots: ",
		"recipe_runner_marker_missing":              "recipe-runner/marker-missing: ",
		"recipe_runner_env_variable":                "recipe-runner/env-variable: ",
		"recipe_runner_recipe_name":                 "recipe-runner/recipe-name: ",
		"recipe_runner_excluded_recipe":             "recipe-runner/excluded-recipe: ",
		"recipe_runner_shell_character":             "recipe-runner/shell-character: ",
		"recipe_runner_unresolved_argument":         "recipe-runner/unresolved-argument: ",
	}
	approved := map[string]bool{
		"recipe_runner_default_approve": true, "recipe_runner_default_list": true,
		"recipe_runner_default_allowed_env": true, "recipe_runner_display_into_file": true,
		"recipe_runner_display_masked": true,
	}
	seen := 0
	for _, r := range results {
		if want, ok := wantSlug[r.Case]; ok {
			seen++
			if !strings.Contains(r.ReplayReason, want) {
				t.Errorf("case %q: reason %q lacks %q", r.Case, r.ReplayReason, want)
			}
		}
		if approved[r.Case] {
			seen++
			if r.ReplayDecision != "approve" {
				t.Errorf("case %q: decision %s, want approve", r.Case, r.ReplayDecision)
			}
		}
	}
	if seen != len(wantSlug)+len(approved) {
		t.Errorf("checked %d rows, want %d", seen, len(wantSlug)+len(approved))
	}
}

// TestRecipeRunnerWithoutPolicyChangesNothing is the control: the same default
// approval row with no runner entry is not approved, so the approval above comes
// from buildtools.recipeRunners and nothing else.
func TestRecipeRunnerWithoutPolicyChangesNothing(t *testing.T) {
	rows, err := loadCorpusRows([]string{"../../internal/goldencorpus/testdata/corpus.json"})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Case != "recipe_runner_default_approve" {
			continue
		}
		r.RulesConfig.RecipeRunners = nil
		results, _ := evaluateCorpusRows([]goldencorpus.Row{r})
		if len(results) != 1 || results[0].ReplayDecision == "approve" {
			t.Fatalf("without a runner entry the call must not be approved: %+v", results)
		}
		return
	}
	t.Fatal("row recipe_runner_default_approve not found")
}
