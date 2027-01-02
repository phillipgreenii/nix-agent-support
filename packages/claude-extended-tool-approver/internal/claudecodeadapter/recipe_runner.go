package claudecodeadapter

import (
	"encoding/json"
	"errors"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/effectpolicy"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/buildtools"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/configrules"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/recipehumanonly"
)

// The recipe runner behaviour of the effect engine (ADR 0144, decisions 1 to 3
// and 6; built on the same code as the rule chain so the verdicts cannot drift
// while both run): a configured runner call with the human-only flag, or one
// that prints a secret into the transcript, is Rejected in every permission
// mode; a display form into a pipe abstains; every other call is judged by the
// runner default alone, which approves it when its conditions hold and
// otherwise abstains with a reason of its own. A command without a runner call,
// and a config without runners, take the ordinary path untouched.

// evaluateBash is the Bash case of evaluateTool.
func evaluateBash(input *hookio.HookInput, cfg RequestConfig, reg cmddesc.Registry, policies []effectpolicy.Policy, graphPolicies []effectpolicy.GraphPolicy) (evalcontract.Response, error) {
	req, err := BuildBashRequest(input, cfg)
	if err != nil {
		return evalcontract.Response{}, err
	}
	runners := configrules.SanitizeRecipeRunners(cfg.Buildtools.RecipeRunners)
	if len(runners) == 0 {
		return effectpolicy.Evaluate(req, reg, policies, graphPolicies), nil
	}

	bt := cfg.Buildtools
	bt.RecipeRunners = runners
	pctx := effectpolicy.BuildPolicyContext(req)
	pctx.RecipeRunnerJudge = recipeRunnerJudge(req.Command, buildtools.New(nil, bt))
	resp := effectpolicy.EvaluateWithContext(req, reg, policies, graphPolicies, pctx)

	res, err := recipehumanonly.New(runners).Evaluate(input)
	// "Not applicable" and a refusal (the display-pipe abstain) travel as errors
	// that only say the chain goes on; the verdict, if any, is in res.
	if errors.Is(err, hookio.ErrNotApplicable) {
		err = nil
	}
	switch {
	case err != nil:
		// The reject rule could not read the command: never approve on its silence.
		if resp.Decision == evalcontract.Approve {
			resp.Decision, resp.Reason = evalcontract.Abstain, "recipe-runner: "+err.Error()
		}
	case res.Decision == hookio.Reject:
		resp.Decision, resp.Reason = evalcontract.Reject, res.Reason
	case res.Decision == hookio.NoOpinion && res.Reason != "" && resp.Decision == evalcontract.Approve:
		// display-pipe: the output of a display form goes into a pipe.
		resp.Decision, resp.Reason = evalcontract.Abstain, res.Reason
	}
	return resp, nil
}

// recipeRunnerJudge adapts the build-tools rule's runner default to the effect
// engine. The rule reads a leaf through a hookio.HookInput, so the judge builds
// the one the rule chain would have handed it: the whole command, and, when the
// directory already follows the `cd` commands before the call, the parsed
// command and the variables set before the leaf (the rule chain's engine mode).
func recipeRunnerJudge(command string, rule *buildtools.Rule) effectpolicy.RecipeRunnerJudge {
	raw, _ := json.Marshal(map[string]string{"command": command})
	root := cmdparse.ParseShell(command).Leaves
	return func(leaf cmdparse.ParsedCommand, dir string, followed bool) effectpolicy.RunnerVerdict {
		in := &hookio.HookInput{ToolName: "Bash", ToolInput: raw, CWD: dir, RootExpression: command}
		if followed {
			in.ParsedRoot = root
			in.InCommandVars = map[string]string{}
			// The same text can occur twice: the last one has every earlier assignment
			// in front of it, so a repeated call is judged by the strictest position.
			for i := range root {
				if root[i].Raw == leaf.Raw {
					in.InCommandVars = cmdparse.OverlayVars(nil, cmdparse.InCommandVars(root, i))
				}
			}
		}
		res, handled, err := rule.JudgeRunnerLeaf(in, []cmdparse.ParsedCommand{leaf}, 0, dir)
		if !handled {
			return effectpolicy.RunnerVerdict{}
		}
		if err != nil && !errors.Is(err, hookio.ErrNotApplicable) {
			return effectpolicy.RunnerVerdict{Handled: true, Reason: "recipe-runner: " + err.Error()}
		}
		return effectpolicy.RunnerVerdict{Handled: true, Approved: res.Decision == hookio.Approve, Reason: res.Reason}
	}
}
