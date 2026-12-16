package parknote

import (
	"context"
	"sort"
	"strings"

	"github.com/phillipgreenii/pg-router/internal/handlers/gitenv"
	"github.com/phillipgreenii/x/cmdrun"
)

// NoWork is the Head of a bead with no work branch or worktree to read.
const NoWork = "none"

// maxUnpushed bounds how many unpushed commits Handback names.
const maxUnpushed = 10

// HandbackState is what a worker left on a bead's work branch when it handed
// the bead back (INV-CCH-43).
type HandbackState struct {
	// Head is the commit id of the bead's work branch head: the heads of every
	// work location found, sorted and comma-joined, or NoWork. Two hand-backs
	// with the same Head made no progress on the branch between them.
	Head string
	// Unpushed names the commits on the work branch that no remote-tracking
	// ref contains, newest first, each as "patch-id <id>" (`git patch-id
	// --stable`; a commit id changes on a rebase and is never written).
	Unpushed []string
}

// Handback reads the head and the unpushed commits of the bead's work branch,
// with the same bounded, hermetic discovery Build uses. It never fails: what
// cannot be read is left out (Head NoWork when nothing was found).
func Handback(ctx context.Context, in Input) HandbackState {
	g := in.Git
	if g == nil {
		g = OSGit{}
	}
	dctx, cancel := context.WithTimeout(ctx, discoverTimeout)
	defer cancel()
	found, _, _, _ := discover(dctx, g, in.Run, in.Bead, in.Dirs)
	var heads, unpushed []string
	seen := map[string]bool{}
	for _, w := range found {
		dir, ref := w.Path, "HEAD"
		if dir == "" {
			if w.Branch == "" || w.Dir == "" {
				continue
			}
			dir, ref = w.Dir, "refs/heads/"+w.Branch
		}
		out, err := gitOut(dctx, g, dir, "rev-parse", ref)
		if err != nil {
			continue
		}
		head := strings.TrimSpace(out)
		if head == "" || seen[head] {
			continue
		}
		seen[head] = true
		heads = append(heads, head)
		out, err = gitOut(dctx, g, dir, "rev-list", "--max-count=10", ref, "--not", "--remotes")
		if err != nil {
			continue
		}
		for _, sha := range strings.Fields(out) {
			if len(unpushed) >= maxUnpushed {
				break
			}
			unpushed = append(unpushed, describeCommit(dctx, g, in.Run, dir, sha))
		}
	}
	if len(heads) == 0 {
		return HandbackState{Head: NoWork}
	}
	sort.Strings(heads)
	return HandbackState{Head: strings.Join(heads, ","), Unpushed: unpushed}
}

// describeCommit names one commit by its stable patch id, so the comment
// survives a rebase (a commit id does not).
func describeCommit(ctx context.Context, g Git, run cmdrun.Runner, dir, sha string) string {
	diff, err := gitOut(ctx, g, dir, "show", "--no-ext-diff", "--format=", sha)
	if err != nil {
		return "patch-id unknown"
	}
	if run == nil {
		run = cmdrun.Exec
	}
	call := gitenv.Call("", "patch-id", "--stable")
	call.Stdin = []byte(diff)
	call.Timeout = gitTimeout
	call.WaitDelay = gitWaitDelay
	res := run(ctx, call)
	if err := gitenv.ResultErr(res); err != nil {
		return "patch-id unknown"
	}
	f := strings.Fields(string(res.Stdout))
	if len(f) == 0 {
		return "patch-id none (empty diff)"
	}
	return "patch-id " + f[0]
}
