package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/recipehumanonly"
)

// TestRuleChain_RecipeHumanOnlySecond asserts the registration order: after
// pg-attention-actions and before config-rules, which approves argument-blind.
func TestRuleChain_RecipeHumanOnlySecond(t *testing.T) {
	chain := chainForErrorTests(t)
	if got := chain[1].Name(); got != recipehumanonly.RuleName {
		t.Errorf("second rule = %q, want %q", got, recipehumanonly.RuleName)
	}
	if got := chain[2].Name(); got != "config-rules" {
		t.Errorf("third rule = %q, want config-rules", got)
	}
}

// writeRules makes cfg the consumer's rules.json for this test.
func writeRules(t *testing.T, cfg string) {
	t.Helper()
	xdg := t.TempDir()
	dir := filepath.Join(xdg, "claude-extended-tool-approver")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rules.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", xdg)
}

const recipeRunnerRules = `{
	"approvedCommands": ["just"],
	"buildtools": {"recipeRunners": [{
		"tool": "just", "roots": ["/home/u/workspace"], "humanFlag": "--i-am-a-human",
		"displayArgs": [{
			"verbs": ["terraform"],
			"forms": [
				{"command": ["output"], "when": "any-arg"},
				{"command": ["show"], "when": "-json"},
				{"command": ["console"], "when": "always"},
				{"command": ["state", "pull"], "when": "always"}
			],
			"message": "this prints secret values"
		}]
	}]}
}`

// TestLiveHook_RecipeHumanOnly drives the real rule chain in every permission
// mode, with a consumer approvedCommands entry for the runner: the entry must not
// make a human-only or a secret-printing call approvable.
func TestLiveHook_RecipeHumanOnly(t *testing.T) {
	writeRules(t, recipeRunnerRules)
	cwd := t.TempDir()
	cases := []struct {
		command string
		want    hookio.Decision
		reason  string
	}{
		{"just remove-volume --i-am-a-human", hookio.Reject, recipehumanonly.ReasonHumanFlag},
		{"cd /tmp && env A=1 just remove-volume --i-am-a-human | tail", hookio.Reject, recipehumanonly.ReasonHumanFlag},
		{"echo $(just remove-volume --i-am-a-human)", hookio.Reject, recipehumanonly.ReasonHumanFlag},
		{"F=--i-am-a-human; echo $(just remove-volume ${F:-x})", hookio.Reject, recipehumanonly.ReasonHumanFlagExpansion},
		{"F=--i-am-a-human\nX=$(just remove-volume ${F:-x})", hookio.Reject, recipehumanonly.ReasonHumanFlagExpansion},
		{"bash -c 'just remove-volume --i-am-a-human'", hookio.Reject, recipehumanonly.ReasonHumanFlagEvaluator},
		{"cat <<'EOF' | bash\njust remove-volume --i-am-a-human\nEOF", hookio.Reject, recipehumanonly.ReasonHumanFlagEvaluator},
		{"cat <<EOF > notes\n$(just remove-volume --i-am-a-human)\nEOF", hookio.Reject, recipehumanonly.ReasonHumanFlag},
		{"F=--i-am-a-human; for x in $(just remove-volume ${F:-x}); do ls; done", hookio.Reject, recipehumanonly.ReasonHumanFlagExpansion},
		{"ssh host bash -s <<'EOF'\njust remove-volume --i-am-a-human\nEOF", hookio.Reject, recipehumanonly.ReasonHumanFlagEvaluator},
		{"just terraform output -json", hookio.Reject, recipehumanonly.ReasonDisplaySecret},
		{"just terraform state pull", hookio.Reject, recipehumanonly.ReasonDisplaySecret},
		{"just terraform output -json | jq .", hookio.NoOpinion, recipehumanonly.ReasonDisplayPipe},
		// Nothing for this rule to say: the approvedCommands entry decides.
		{"just terraform output", hookio.Approve, ""},
		{"just lint", hookio.Approve, ""},
		{"just terraform output -json > /dev/null 2>&1", hookio.Reject, recipehumanonly.ReasonDisplaySecret},
	}
	for _, mode := range []string{"default", "acceptEdits", "auto", "dontAsk", "bypassPermissions"} {
		for _, tc := range cases {
			t.Run(mode+"/"+tc.command, func(t *testing.T) {
				verdict, final := NewEngineForCWDLiveUnattended(cwd, nil).EvaluateHookBoth(attentionHook(cwd, "Bash", tc.command, mode))
				if verdict.Decision != tc.want || !strings.HasPrefix(verdict.Reason, tc.reason) {
					t.Errorf("verdict = %v (%s), want %v (%s)", verdict.Decision, verdict.Reason, tc.want, tc.reason)
				}
				if tc.want == hookio.Reject && final.Decision != hookio.Reject {
					t.Errorf("delivered = %v, want a deny in every mode", final.Decision)
				}
			})
		}
	}
}

// TestLiveHook_RecipeHumanOnlyUnconfigured checks that the rule is inert without
// a recipeRunners entry, also next to other buildtools data and with an entry
// that Load drops.
func TestLiveHook_RecipeHumanOnlyUnconfigured(t *testing.T) {
	for name, cfg := range map[string]string{
		"no entry":      `{"buildtools": {"verbScopedApprovals": [{"tool": "just", "verb": "lint"}]}}`,
		"invalid entry": `{"buildtools": {"recipeRunners": [{"tool": "just", "humanFlag": "--i-am-a-human"}]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			writeRules(t, cfg)
			cwd := t.TempDir()
			for _, command := range []string{"just remove-volume --i-am-a-human", "just terraform output -json"} {
				verdict, _ := NewEngineForCWDLiveUnattended(cwd, nil).EvaluateHookBoth(attentionHook(cwd, "Bash", command, "auto"))
				if verdict.Decision != hookio.NoOpinion || strings.Contains(verdict.Reason, recipehumanonly.ReasonPrefix) {
					t.Errorf("%s: verdict = %v (%s), want the unchanged NoOpinion", command, verdict.Decision, verdict.Reason)
				}
			}
		})
	}
}

// TestLiveHook_RecipeHumanOnlyDocumentedLimits asserts today's behaviour of a
// command the parser cannot read, so a change is noticed, and that the Monitor
// tool is judged like Bash.
func TestLiveHook_RecipeHumanOnlyDocumentedLimits(t *testing.T) {
	writeRules(t, recipeRunnerRules)
	cwd := t.TempDir()
	verdict, _ := NewEngineForCWDLiveUnattended(cwd, nil).EvaluateHookBoth(
		attentionHook(cwd, "Bash", "cat <<EOF\njust remove-volume --i-am-a-human", "auto"))
	if verdict.Decision != hookio.NoOpinion {
		t.Errorf("unterminated heredoc: verdict = %v (%s), want the NoOpinion floor", verdict.Decision, verdict.Reason)
	}
	verdict, _ = NewEngineForCWDLiveUnattended(cwd, nil).EvaluateHookBoth(
		attentionHook(cwd, "Monitor", "just remove-volume --i-am-a-human", "auto"))
	if verdict.Decision != hookio.Reject {
		t.Errorf("Monitor: verdict = %v (%s), want Reject", verdict.Decision, verdict.Reason)
	}
}
