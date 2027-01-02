package effectpolicy

import (
	"path/filepath"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/effectgraph"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/patheval"
)

// RunnerVerdict is a RecipeRunnerJudge's answer for one call. Handled is false
// for a command that is no configured recipe runner; every other field is then
// meaningless. Approved is the default approval (ADR 0144, decision 1); when it
// is false Reason names the condition that failed, prefixed "recipe-runner/<slug>: ".
type RunnerVerdict struct {
	Handled  bool
	Approved bool
	Reason   string
}

// RecipeRunnerJudge judges one call of a configured recipe runner (ADR 0144,
// decision 1): the runner default, whose conditions read the filesystem (the
// recipe file, the repository guard) and the command text around the call.
// dir is the absolute directory the call runs in. followed says dir already
// follows the `cd` commands before the call (the graph builder tracked them);
// when it is false the judge must refuse a call that comes after a `cd`.
//
// The function is data on PolicyContext, like the operator configuration next
// to it: the policy package does not read configuration or the filesystem for
// it. The hook adapter supplies it from buildtools.recipeRunners; nil means no
// runner is configured and nothing changes.
type RecipeRunnerJudge func(leaf cmdparse.ParsedCommand, dir string, followed bool) RunnerVerdict

// runnerPre runs before judgeNode on a command node. For a call of a configured
// runner it asks the judge once per directory the call may run in, stamps the
// verdict on the node's build-tool Exec effect (judgeBuildToolVerb reads it),
// and clears the builder's own insufficiency: the runner default alone judges
// such a call (an option before the recipe is checked by the judge's strict flag
// check, not by the schema). It reports the verdict, or Handled=false when the
// node is left as it was: no judge, not a runner, or a directory that cannot be
// told (the node then abstains as before).
func runnerPre(n *effectgraph.Node, pctx PolicyContext) RunnerVerdict {
	if pctx.RecipeRunnerJudge == nil || n.Leaf == nil {
		return RunnerVerdict{}
	}
	var dirs []string
	followed := false
	for _, e := range n.Effects {
		if e.Kind != cmddesc.EffectExec || e.Family == "" {
			continue
		}
		if e.CWDUnknown {
			return RunnerVerdict{}
		}
		dirs, followed = e.CWDList(), len(e.CWDList()) > 0
		break
	}
	if len(dirs) == 0 {
		dirs, followed = []string{pctx.CWD}, false
	}
	verdict := RunnerVerdict{Approved: true}
	for _, dir := range dirs {
		dir = runnerDir(dir, pctx)
		if dir == "" {
			return RunnerVerdict{}
		}
		v := pctx.RecipeRunnerJudge(*n.Leaf, dir, followed)
		if !v.Handled {
			return RunnerVerdict{}
		}
		verdict.Handled = true
		if !v.Approved && verdict.Approved {
			verdict.Approved, verdict.Reason = false, v.Reason
		}
		if verdict.Approved && verdict.Reason == "" {
			verdict.Reason = v.Reason
		}
	}
	for i := range n.Effects {
		e := &n.Effects[i]
		switch {
		case e.Kind == cmddesc.EffectExec && e.Family != "":
			e.RunnerJudged, e.RunnerApproved, e.RunnerReason = true, verdict.Approved, verdict.Reason
		case e.Kind == cmddesc.EffectEnv && e.EnvSet && !e.EnvPersistent:
			// A variable set for this call only: the judge checked it against allowedEnv.
			e.RunnerJudged, e.RunnerApproved = true, verdict.Approved
		}
	}
	if n.Mark == effectgraph.MarkInsufficient {
		n.Mark, n.MarkReason = effectgraph.MarkUnjudged, ""
	}
	return verdict
}

// runnerPost applies a runner verdict after judgeNode: a refused call is at best
// insufficient, whatever the node's other effects say; a Forbidden mark stays.
func runnerPost(n *effectgraph.Node, v RunnerVerdict) {
	if !v.Handled || v.Approved || n.Mark == effectgraph.MarkForbidden {
		return
	}
	n.Mark, n.MarkReason = effectgraph.MarkInsufficient, v.Reason
}

// runnerDir resolves a tracked working directory the way judgeExecDir does: a
// `~` path through the path evaluator, symlinks resolved. "" means the
// directory cannot be told.
func runnerDir(dir string, pctx PolicyContext) string {
	if dir == "" || strings.ContainsAny(dir, "$`") {
		return ""
	}
	if strings.HasPrefix(dir, "~") {
		if pctx.PathEval == nil {
			return ""
		}
		dir = pctx.PathEval.CleanPath(dir)
	}
	if !filepath.IsAbs(dir) {
		return ""
	}
	return patheval.ResolveRealPath(dir)
}

// judgeRunnerEffect is judgeBuildToolVerb's answer for an Exec effect that
// runnerPre stamped.
func judgeRunnerEffect(e cmddesc.Effect) Finding {
	if e.RunnerApproved {
		return Finding{Verdict: Permitted, Reason: e.RunnerReason}
	}
	return Finding{Verdict: Unknown, Reason: e.RunnerReason}
}
