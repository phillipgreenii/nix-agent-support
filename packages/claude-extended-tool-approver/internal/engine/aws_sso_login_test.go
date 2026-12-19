package engine_test

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

// TestAwsSsoLoginDirectCallAbstains pins that a direct agent call to
// `aws sso login` is never auto-approved: the login is an interactive browser
// flow the operator performs, so the engine must end at NoOpinion (abstain).
func TestAwsSsoLoginDirectCallAbstains(t *testing.T) {
	home := "/Users/testuser"
	t.Setenv("HOME", home)
	t.Setenv("WORKSPACE_ROOT", home+"/workspace")
	projectRoot := home + "/workspace/my-project"
	eng := buildFullEngine(projectRoot, projectRoot)

	for _, command := range []string{
		"aws sso login --sso-session zip",
		"aws sso login",
	} {
		t.Run(command, func(t *testing.T) {
			in := &hookio.HookInput{ToolName: "Bash", CWD: projectRoot, ToolInput: makeBashJSON(command)}
			got := eng.EvaluateHook(in)
			if got.Decision != hookio.NoOpinion {
				t.Errorf("%q got %s (%s: %s) want %s", command, got.Decision, got.Module, got.Reason, hookio.NoOpinion)
			}
		})
	}
}
