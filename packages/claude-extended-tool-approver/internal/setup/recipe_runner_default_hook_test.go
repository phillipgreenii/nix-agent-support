package setup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/x/gitfixture"
	"github.com/phillipgreenii/x/gittest"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/recipehumanonly"
)

// TestLiveHook_RecipeRunnerDefault drives the real rule chain in every
// permission mode with a runner entry and no approvedCommands entry: the
// default approves a call in a trusted justfile, judges a `cd` the way the
// engine follows it, and leaves a secret-printing call to the reject rule.
func TestLiveHook_RecipeRunnerDefault(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	repo, err := filepath.EvalSymlinks(gittest.New(t, gitfixture.RepoOptions{}).Dir)
	if err != nil {
		t.Fatal(err)
	}
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		filepath.Join(repo, "justfile"):             "build:\n",
		filepath.Join(repo, "sub", "keep"):          "",
		filepath.Join(repo, "common", "just"):       "",
		filepath.Join(repo, "scripts", "marker.sh"): "",
		filepath.Join(outside, "justfile"):          "build:\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rules := map[string]any{"buildtools": map[string]any{
		"valueFlags":   map[string]any{"just": []string{"-f", "-d"}},
		"allowedFlags": map[string]any{"just": []string{"--quiet"}},
		"recipeRunners": []any{map[string]any{
			"tool": "just", "roots": []string{repo}, "humanFlag": "--i-am-a-human",
			"requires":   []any{map[string]any{"ifExists": "common/just", "exists": "scripts/marker.sh"}},
			"allowedEnv": []string{"CLUSTER"},
			"displayArgs": []any{map[string]any{
				"verbs":   []string{"terraform"},
				"forms":   []any{map[string]any{"command": []string{"output"}, "when": "any-arg"}},
				"message": "this prints secret values",
			}},
		}},
	}}
	raw, _ := json.Marshal(rules)
	writeRules(t, string(raw))

	cases := []struct {
		command string
		cwd     string
		want    hookio.Decision
		reason  string
	}{
		{"just build", repo, hookio.Approve, "recipe-runner/approved: "},
		{"just --quiet build test", repo, hookio.Approve, "recipe-runner/approved: "},
		// Credited to the rule that closes the chain, which is not this one.
		{"cd sub && just build", repo, hookio.Approve, ""},
		{"just -f " + repo + "/justfile build", outside, hookio.Approve, "recipe-runner/approved: "},
		{"export CLUSTER=a; just build", repo, hookio.Approve, ""},
		{"just --list", repo, hookio.Approve, "recipe-runner/approved: "},
		// Redirect, pipe and bare: the same secret-printing call.
		{"just terraform output x > out.txt", repo, hookio.Approve, "recipe-runner/approved: "},
		{"just terraform output x | cat", repo, hookio.NoOpinion, recipehumanonly.ReasonDisplayPipe},
		{"just terraform output x", repo, hookio.Reject, recipehumanonly.ReasonDisplaySecret},
		// Refusals.
		{"just build", outside, hookio.NoOpinion, "recipe-runner/outside-roots: "},
		{"cd " + outside + " && just build", repo, hookio.NoOpinion, "recipe-runner/outside-roots: "},
		{"cd $WT && just build", repo, hookio.NoOpinion, "recipe-runner/target-unknown: "},
		{"cd .. && cd - && just build", repo, hookio.NoOpinion, "recipe-runner/target-unknown: "},
		{"(cd " + outside + ") && just build", repo, hookio.NoOpinion, "recipe-runner/target-unknown: "},
		{"cd sub | cat; just build", repo, hookio.NoOpinion, "recipe-runner/target-unknown: "},
		// Two pipelines after a cd in one subshell: the cd is in neither.
		{"(cd sub && just build | cat; just test | cat)", repo, hookio.Approve, ""},
		{"env -C " + outside + " just build", repo, hookio.NoOpinion, "recipe-runner/target-unknown: "},
		{"JUST_JUSTFILE=" + outside + "/justfile just build", repo, hookio.NoOpinion, "recipe-runner/env-variable: "},
		// The second of two equal calls is judged with what stands before it.
		{"just build; export JUST_JUSTFILE=" + outside + "/justfile; just build", repo, hookio.NoOpinion, "recipe-runner/env-variable: "},
		{"X=--command; just $X rm -r sub", repo, hookio.NoOpinion, "recipe-runner/flag: "},
		{"just build dev_run 'a;b'", repo, hookio.NoOpinion, "recipe-runner/shell-character: "},
		{"just build $FOO", repo, hookio.NoOpinion, "recipe-runner/unresolved-argument: "},
		{"just remove --i-am-a-human", repo, hookio.Reject, recipehumanonly.ReasonHumanFlag},
	}
	for _, mode := range []string{"default", "acceptEdits", "auto", "dontAsk", "bypassPermissions"} {
		for _, tc := range cases {
			t.Run(mode+"/"+tc.command, func(t *testing.T) {
				verdict, _ := NewEngineForCWDLiveUnattended(tc.cwd, nil).EvaluateHookBoth(attentionHook(tc.cwd, "Bash", tc.command, mode))
				if verdict.Decision != tc.want || !strings.HasPrefix(verdict.Reason, tc.reason) {
					t.Errorf("verdict = %v (%s), want %v (%s)", verdict.Decision, verdict.Reason, tc.want, tc.reason)
				}
			})
		}
	}
}
