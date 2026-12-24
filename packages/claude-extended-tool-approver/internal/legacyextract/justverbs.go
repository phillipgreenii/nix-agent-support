package legacyextract

import (
	"sort"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"
)

// legacyJustVerbs are the just recipes the legacy build-tools rule's own test
// configuration (internal/rules/buildtools/buildtools_test.go
// justBuildtoolsConfig) declared as verb-scoped approvals. The legacy rule
// approved them on the declaration alone.
var legacyJustVerbs = []string{
	"build", "check", "check-all", "check-quick", "coverage", "fmt", "lint",
	"lint-rules", "syntax-check", "test", "test-formulas", "test-rules",
	"typecheck", "validate",
	"help", "version", "status", "logs", "check-config", "check-synology",
}

// justUndeclaredRecipes are recipes the fixture justfile defines but the
// declaration does NOT list: the engine must keep refusing them because the
// operator did not declare them, not because the justfile lacks them.
var justUndeclaredRecipes = []string{
	"deploy", "deploy-remote", "undeploy", "terraform", "terraform-infra",
	"converge-synology", "pull-unseal-keys", "check-vault", "registry-login",
	"push", "query", "vault-apply", "bootstrap-synology", "bootstrap-auth",
}

// justTestFuncs names the legacy test functions that ran with
// justBuildtoolsConfig (the other just tests ran with an empty or a
// deploy/terraform config and keep their own fixture-less grading).
var justTestFuncs = []string{
	"TestBuildtools_JustVerbScoped_",
	"TestBuildtools_NonSensitiveVerb_NoDirsStillUniversal",
}

const justVerbFixtureNote = "Fixture: rules_config.build_tool_verbs declares the just verbs the legacy test's justBuildtoolsConfig declared, and cwd_path_state carries a git repo whose justfile defines those recipes (and the undeclared ones such as deploy and terraform). The legacy rule approved a declared verb on the declaration alone; the engine approves a declared verb only when the project's own justfile defines it, and never a verb nobody declared."

// legacyJustfile is the fixture justfile: one recipe header per declared and
// per undeclared recipe (the engine reads headers only, never bodies).
func legacyJustfile() string {
	var b strings.Builder
	for _, v := range append(append([]string{}, legacyJustVerbs...), justUndeclaredRecipes...) {
		b.WriteString(v + ":\n\t@true\n")
	}
	return b.String()
}

// justProjectDirs are the project subdirectories the legacy just tests name
// (a `cd <dir> && just ...` form or a `-f <dir>/justfile` flag); each gets the
// same justfile so the verb is vouched for wherever the command runs.
var justProjectDirs = []string{
	"media/management/calibre",
	"infrastructure/machines/monorepod",
	"infrastructure/machines/ansible",
	"infrastructure/k3s/prometheus-stack",
	"infrastructure/k3s/kinfra",
	"infrastructure/k3s/vault",
}

func legacyJustfiles() map[string]string {
	jf := legacyJustfile()
	files := map[string]string{"justfile": jf}
	for _, d := range justProjectDirs {
		files[d+"/justfile"] = jf
	}
	return files
}

// justFlagRegrade names the rows the fixture cannot rescue because the engine's
// just schema does not model a flag the legacy rule skipped, so the engine
// abstains on the flag rather than on any missing fixture.
var justFlagRegrade = map[string]string{
	"legacy_internal_rules_buildtools_buildtools_test_TestBuildtools_JustVerbScoped_AllowedFlagsStillApprove_row11": "Re-graded approve to not-approve: the legacy rule skipped --timestamp as a harmless output flag, but the engine's just schema does not model --timestamp (unknown flag) and abstains on any flag it does not model; approving it is a schema widening nobody ruled on. The same row without the flag, and with the modeled --dry-run, --quiet and --unstable flags, approves.",
}

func isJustVerbTestRow(row goldencorpus.Row) bool {
	if row.ToolInput.ToolName != "Bash" || !strings.Contains(row.Notes, "internal/rules/buildtools/buildtools_test.go:") {
		return false
	}
	for _, f := range justTestFuncs {
		if strings.Contains(row.Notes, "buildtools_test.go:"+f) {
			return true
		}
	}
	return false
}

// ApplyJustVerbFixture gives every row extracted from a justBuildtoolsConfig
// test the declaration and the project justfile that test's world had, so the
// row grades on its own policy content (flags, undeclared verbs) instead of on
// the missing fixture. Rows with a not-approve verdict get it too: they are
// the negative controls and must stay not-approve WITH the fixture.
func ApplyJustVerbFixture(rows []goldencorpus.Row) {
	for i := range rows {
		if !isJustVerbTestRow(rows[i]) {
			continue
		}
		rows[i].CWDPathState.GitRepo = true
		rows[i].CWDPathState.GitFiles = legacyJustfiles()
		rows[i].RulesConfig.BuildToolVerbs = justVerbDeclarations()
		rows[i].Notes += " " + justVerbFixtureNote
		if note, ok := justFlagRegrade[rows[i].Case]; ok {
			rows[i].ExpectedVerdict = goldencorpus.NotApprove
			rows[i].Notes += " " + note
		}
	}
}

func justVerbDeclarations() []goldencorpus.VerbScopedApproval {
	verbs := append([]string{}, legacyJustVerbs...)
	sort.Strings(verbs)
	out := make([]goldencorpus.VerbScopedApproval, len(verbs))
	for i, v := range verbs {
		out[i] = goldencorpus.VerbScopedApproval{Tool: "just", Verb: v}
	}
	return out
}

// engineBuildToolVerbs converts a row's declarations to the engine request's.
func engineBuildToolVerbs(in []goldencorpus.VerbScopedApproval) []evalcontract.VerbScopedApproval {
	if in == nil {
		return nil
	}
	out := make([]evalcontract.VerbScopedApproval, len(in))
	for i, v := range in {
		out[i] = evalcontract.VerbScopedApproval{Tool: v.Tool, Verb: v.Verb, Class: v.Class}
	}
	return out
}
