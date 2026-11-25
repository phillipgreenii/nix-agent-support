// Package gitexec is the one layer every git command of pg-git-lander goes
// through: pinned options, the scrubbed environment, its own process group
// and the fixed timeout.
package gitexec

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/phillipgreenii/x/cmdrun"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-git-lander/internal/seams"
)

// Timeout is the fixed per-command timeout in production.
const Timeout = 10 * time.Minute

// PinnedOptions are carried by every git command, whatever the user's
// configuration says.
var PinnedOptions = []string{
	"-c", "rerere.enabled=false", "-c", "rerere.autoUpdate=false",
	"-c", "rebase.backend=merge", "-c", "rebase.autoStash=false",
	"-c", "rebase.updateRefs=false", "-c", "rebase.autoSquash=false",
	"-c", "core.editor=true", "-c", "sequence.editor=true",
	"-c", "gc.auto=0", "-c", "maintenance.auto=false",
}

// Git runs git commands.
type Git struct {
	Runner seams.Runner
	Env    seams.GitEnv
	// Timeout overrides the production Timeout when positive (tests only).
	Timeout time.Duration

	// mu guards dirs, the per-process memo of the path facts that cannot
	// change while a directory exists (see CommonDir and GitDir).
	mu    sync.Mutex
	dirs  map[dirKey]string
	facts map[dirKey]Result
}

type dirKey struct{ kind, dir string }

// memo returns the remembered answer for (kind, dir), or runs fetch and
// remembers a successful answer. Failures are never remembered, so a
// directory that is not a repository yet is asked again.
func (g *Git) memo(kind, dir string, fetch func() (string, error)) (string, error) {
	k := dirKey{kind, dir}
	g.mu.Lock()
	v, ok := g.dirs[k]
	g.mu.Unlock()
	if ok {
		return v, nil
	}
	v, err := fetch()
	if err != nil {
		return "", err
	}
	g.mu.Lock()
	if g.dirs == nil {
		g.dirs = map[dirKey]string{}
	}
	g.dirs[k] = v
	g.mu.Unlock()
	return v, nil
}

// New returns a Git using the production Runner and environment.
func New() *Git {
	return &Git{Runner: seams.ProductionRunner(), Env: seams.ProductionGitEnv()}
}

// Result is one finished git command.
type Result struct {
	cmdrun.Result
	// TimedOut is true when the timeout ended the command and its process
	// group was killed.
	TimedOut bool
}

// Run runs git with args in dir.
func (g *Git) Run(ctx context.Context, dir string, args ...string) Result {
	return g.RunInput(ctx, dir, nil, args...)
}

// RunInput is Run with stdin fed to the command (git hash-object --stdin).
func (g *Git) RunInput(ctx context.Context, dir string, stdin []byte, args ...string) Result {
	d := g.Timeout
	if d <= 0 {
		d = Timeout
	}
	cctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()

	full := append(append([]string{}, PinnedOptions...), args...)
	res := g.Runner(cctx, cmdrun.Call{
		Name:         "git",
		Args:         full,
		Dir:          dir,
		Stdin:        stdin,
		Env:          g.Env.Environ(),
		EnvMode:      cmdrun.EnvExact,
		OwnProcGroup: true,
	})
	timedOut := ctx.Err() == nil && errors.Is(res.CtxErr, context.DeadlineExceeded)
	return Result{Result: res, TimedOut: timedOut}
}

// ErrTimeout is returned by the helpers when a command timed out.
var ErrTimeout = errors.New("git command timed out")

func (g *Git) must(ctx context.Context, dir string, args ...string) (string, error) {
	r := g.Run(ctx, dir, args...)
	switch {
	case r.TimedOut:
		return "", fmt.Errorf("git %s: %w", args[0], ErrTimeout)
	case !r.OK():
		return "", fmt.Errorf("git %s: exit %d: %s%v", args[0], r.Code, strings.TrimSpace(string(r.Stderr)), r.StartErr)
	}
	return string(r.Stdout), nil
}

// CommonDir returns the absolute git common dir of the repository at dir.
// The answer is remembered per Git value and dir: a repository's common dir
// does not change while the directory exists.
func (g *Git) CommonDir(ctx context.Context, dir string) (string, error) {
	return g.memo("common", dir, func() (string, error) {
		out, err := g.must(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
		return strings.TrimSpace(out), err
	})
}

// GitDir returns the absolute git dir of the worktree at dir, remembered like
// CommonDir.
func (g *Git) GitDir(ctx context.Context, dir string) (string, error) {
	return g.memo("gitdir", dir, func() (string, error) {
		out, err := g.must(ctx, dir, "rev-parse", "--path-format=absolute", "--git-dir")
		return strings.TrimSpace(out), err
	})
}

// LayoutFact runs the git read-only layout query args in dir (config reads,
// rev-parse --is-inside-work-tree) and remembers the finished Result per
// (query, dir) for this Git value. These answers describe the clone's layout,
// which does not change during one operation; the pipeline asks the same
// question again when it re-selects worktrees under the locks. A timed-out
// or failed-to-start command is never remembered.
func (g *Git) LayoutFact(ctx context.Context, dir string, args ...string) Result {
	k := dirKey{strings.Join(args, "\x00"), dir}
	g.mu.Lock()
	r, ok := g.facts[k]
	g.mu.Unlock()
	if ok {
		return r
	}
	res := g.Run(ctx, dir, args...)
	if res.TimedOut || res.StartErr != nil || res.CtxErr != nil {
		return res
	}
	g.mu.Lock()
	if g.facts == nil {
		g.facts = map[dirKey]Result{}
	}
	g.facts[k] = res
	g.mu.Unlock()
	return res
}

// Worktree is one entry of git worktree list --porcelain.
type Worktree struct {
	Path     string
	Head     string
	Branch   string // full ref, empty when detached
	Detached bool
	Bare     bool
	Locked   bool
	Prunable bool
}

// Worktrees lists the worktrees of the repository at dir.
func (g *Git) Worktrees(ctx context.Context, dir string) ([]Worktree, error) {
	out, err := g.must(ctx, dir, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	return ParseWorktrees(out), nil
}

// ParseWorktrees parses git worktree list --porcelain output.
func ParseWorktrees(out string) []Worktree {
	var wts []Worktree
	var cur *Worktree
	for _, line := range strings.Split(out, "\n") {
		key, val, _ := strings.Cut(line, " ")
		switch key {
		case "worktree":
			wts = append(wts, Worktree{Path: val})
			cur = &wts[len(wts)-1]
		case "HEAD":
			if cur != nil {
				cur.Head = val
			}
		case "branch":
			if cur != nil {
				cur.Branch = val
			}
		case "detached":
			if cur != nil {
				cur.Detached = true
			}
		case "bare":
			if cur != nil {
				cur.Bare = true
			}
		case "locked":
			if cur != nil {
				cur.Locked = true
			}
		case "prunable":
			if cur != nil {
				cur.Prunable = true
			}
		}
	}
	return wts
}
