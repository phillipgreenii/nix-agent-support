package effectpolicy

import (
	"path/filepath"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/effectgraph"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/pggwmconfig"
)

// PgGwmExceptionEnv is the worktree exception marker's name.
const PgGwmExceptionEnv = "PG_GWM_EXCEPTION"

// PgGwmWorktree forbids creating a git worktree outside pg-gwm in a repository
// pg-gwm manages, unless the caller states an exception reason (operator rule
// R-4: a single-repo worktree MUST be leased through the pg-gwm skill, and a raw
// worktree MUST carry a non-empty PG_GWM_EXCEPTION reason). It is keyed on the
// effect (the worktree-creating write to the repository's git dir,
// cmddesc.Effect.WorktreeCreating), never on a command name: `git worktree add`
// and a repository's `bin/worktree create` carry it from their specs, and the
// adapter states it for EnterWorktree and an Agent call with isolation
// "worktree" in a managed repository.
//
// The repository is the main checkout enclosing the git-dir write (resolved from
// the effective working directory, so `git -C dir` and `cd dir &&` count).
// ctx.PgGwmRepos lists the managed repositories with their standing exception
// globs; without any, or when the repository is not listed, the policy does not
// apply.
//
// The marker is an EffectEnv of PG_GWM_EXCEPTION on the same node: a command's
// own prefix assignment (PG_GWM_EXCEPTION='<reason>' git worktree add ...) or,
// for the tools that carry no environment, the session variable the adapter
// states. An empty or blank reason is a deny. A `git worktree add <path>` whose
// path matches a standing exception glob needs no marker. A honored marker
// steps aside (a Permitted finding, so the rest of the engine judges the call as
// before) and records a Note of kind exception-honored; the policy writes no
// file, the hook layer logs and counts from the note.
type PgGwmWorktree struct{}

// Name implements GraphPolicy.
func (PgGwmWorktree) Name() string { return "pg-gwm-worktree" }

// JudgeGraph implements GraphPolicy.
func (PgGwmWorktree) JudgeGraph(g *effectgraph.Graph, ctx PolicyContext) []GraphFinding {
	if len(ctx.PgGwmRepos) == 0 {
		return nil
	}
	var out []GraphFinding
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if n.Kind != effectgraph.NodeCommand {
			continue
		}
		if f, ok := judgeWorktreeNode(n, ctx); ok {
			out = append(out, f)
		}
	}
	return out
}

func judgeWorktreeNode(n *effectgraph.Node, ctx PolicyContext) (GraphFinding, bool) {
	var creating *cmddesc.Effect
	for i := range n.Effects {
		if e := &n.Effects[i]; e.Kind == cmddesc.EffectPath && e.WorktreeCreating && !e.Dynamic {
			creating = e
			break
		}
	}
	if creating == nil {
		return GraphFinding{}, false
	}
	dir := filepath.Dir(resolvePathAccessAbs(ctx.PathEval, creating.Path))
	tool := n.Label
	if n.Leaf != nil {
		tool = "bin/worktree create"
		if filepath.Base(n.Leaf.Executable) == "git" {
			tool = "git worktree add"
		}
	}
	main, ok := pggwmconfig.MainCheckout(dir)
	if !ok {
		return GraphFinding{}, false
	}
	globs, listed := ctx.PgGwmRepos[main]
	if !listed {
		return GraphFinding{}, false
	}
	// A worktree path a standing (reviewed) exception covers needs no marker and
	// is not recorded: the same source the weekly audit reads.
	for _, e := range n.Effects {
		if e.Kind != cmddesc.EffectPath || e.WorktreeCreating || e.Access != cmddesc.AccessCreate || e.Dynamic {
			continue
		}
		abs := resolvePathAccessAbs(ctx.PathEval, e.Path)
		for _, glob := range globs {
			if pggwmconfig.Match(glob, abs) {
				return GraphFinding{}, false
			}
		}
	}
	marked, reason := false, ""
	for _, e := range n.Effects {
		if e.Kind == cmddesc.EffectEnv && e.EnvSet && e.EnvName == PgGwmExceptionEnv {
			marked, reason = true, strings.TrimSpace(unquoteShell(e.EnvValue))
		}
	}
	if marked && reason != "" {
		return GraphFinding{
			NodeID:  n.ID,
			Verdict: Permitted,
			Reason:  "a " + PgGwmExceptionEnv + " reason is stated for " + tool + " in " + filepath.Base(main),
			Note:    &evalcontract.Note{Kind: evalcontract.NoteKindExceptionHonored, Tool: tool, Repo: main, Reason: reason},
		}, true
	}
	msg := "Denied: " + filepath.Base(main) + " is managed by pg-gwm. Run p=$(pg-gwm lease --name <name> -b <branch> --print=path) " +
		"and work in that path (skill pg-gwm:pg-gwm). If a raw worktree is truly required, "
	if n.Leaf == nil {
		msg += "set " + PgGwmExceptionEnv + "=<reason> in the session environment."
	} else {
		msg += "prefix the command with " + PgGwmExceptionEnv + "=<reason>."
	}
	if marked {
		msg += " (" + PgGwmExceptionEnv + " is set but its reason is empty; an empty reason is a deny.)"
	}
	return GraphFinding{NodeID: n.ID, Verdict: Forbidden, Reason: msg}, true
}

// unquoteShell strips one pair of surrounding shell quotes: cmdparse keeps an
// assignment's value as written (PG_GWM_EXCEPTION='a b' gives "'a b'").
func unquoteShell(v string) string {
	if len(v) >= 2 && (v[0] == '\'' || v[0] == '"') && v[len(v)-1] == v[0] {
		return v[1 : len(v)-1]
	}
	return v
}
