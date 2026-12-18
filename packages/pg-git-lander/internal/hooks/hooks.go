// Package hooks runs the configured hook entries of a hook point, applies the
// exit-code contract and the effect a failure has at each point, and
// implements autofix and the retrying commit helper (design section 13).
package hooks

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/phillipgreenii/x/cmdrun"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-git-lander/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-git-lander/internal/gitexec"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-git-lander/internal/outcome"
)

// Hook points: post-rebase-fix runs only after a rebase and may change the
// tree (autofix commits); pre-merge-verify runs on every path that moves the
// branch and must not change it.
const (
	PointPostRebaseFix  = "post-rebase-fix"
	PointPreMergeVerify = "pre-merge-verify"
)

// VerifyModifiedDetail is the detail of a hook-failed stop whose
// pre-merge-verify entry changed tracked files or moved HEAD.
const VerifyModifiedDetail = "verify-modified-tree"

// Exit codes of the contract (design section 13.3).
const (
	ExitTempFail   = 75
	ExitNotExec    = 126
	ExitNotFound   = 127
	DefaultTimeout = 10 * time.Minute
)

// Tail sizes: the outcome's log_tail and a skipped hook's stderr.
const (
	LogTailLines     = 50
	SkippedTailLines = 10
)

// Per-command results.
const (
	ResultPass    = "pass"
	ResultSkipped = "skipped"
	ResultAutofix = "autofix"
	ResultFailed  = "failed"
)

// CommandRecord is one command run, for the operation log and events. It
// carries variable NAMES only, never values (design section 14.7).
type CommandRecord struct {
	Point    string        `json:"point"`
	Index    int           `json:"index"`
	Argv0    string        `json:"argv0"`
	Code     int           `json:"code"`
	Duration time.Duration `json:"duration"`
	TimedOut bool          `json:"timed_out"`
	Stdout   string        `json:"-"`
	Stderr   string        `json:"-"`
	// AddedVars are the names of the variables added to the base environment.
	AddedVars []string `json:"added_vars"`
	// Result is pass, skipped, autofix or failed.
	Result string `json:"result"`
}

// LogLine renders the record for a log; it never contains a variable value.
func (r CommandRecord) LogLine() string {
	return fmt.Sprintf("hook %s[%d] %s exit=%d result=%s duration=%s env=%s",
		r.Point, r.Index, r.Argv0, r.Code, r.Result, r.Duration.Round(time.Millisecond),
		strings.Join(r.AddedVars, ","))
}

// Skipped is a hook whose exit code is listed in skip_exit_codes.
type Skipped struct {
	Point      string `json:"point"`
	Index      int    `json:"index"`
	Code       int    `json:"code"`
	StderrTail string `json:"stderr_tail"`
}

// FailKind classifies a failure.
type FailKind int

// Failure kinds.
const (
	FailedExit FailKind = iota + 1 // any other non-zero (incl. 126, 127)
	Transient                      // exit 75
	TimedOut
	AutofixExhausted // autofix.attempts runs without a clean pass
	CommitRejected   // an autofix commit a git commit hook kept rejecting
	// VerifyModified: a pre-merge-verify entry exited cleanly (or was
	// skipped) but changed tracked files or moved HEAD.
	VerifyModified
	// GuardBlocked: the entry's retry_guard exited non-zero on a retry after a
	// timeout stop, so the entry did not run. The stop stays a timeout.
	GuardBlocked
	// HostBusy: the entry's host_gate still held after max_wait, so the entry
	// never started. The stop is the retryable host-busy.
	HostBusy
)

// GuardTimeout bounds one retry_guard run: it is a quick check, not a gate.
const GuardTimeout = time.Minute

// Failure is a hook failure; Effect says what the pipeline does with it.
type Failure struct {
	Kind       FailKind
	Point      string
	Index      int
	Code       int
	StderrTail string
	// LogTail is the last 50 lines of the failing run's output, without git's
	// hint: lines.
	LogTail string
	// Modified is set when a pre-merge-verify entry changed tracked files or
	// moved HEAD (alone, or on top of its own failure of Kind).
	Modified bool
}

// Effect is what a failure means at its point: always a stop.
type Effect struct {
	Stop *outcome.StopReason
}

// Effect applies design section 13.3. A tree change by a verify entry is
// hook-failed whatever else the entry did.
func (f *Failure) Effect() Effect {
	s := outcome.StopHookFailed
	if f.Modified {
		return Effect{Stop: &s}
	}
	switch f.Kind {
	case Transient:
		s = outcome.StopTransient
	case TimedOut, GuardBlocked:
		s = outcome.StopTimeout
	case HostBusy:
		s = outcome.StopHostBusy
	case CommitRejected:
		s = outcome.StopCommitRejected
	}
	return Effect{Stop: &s}
}

// PointResult is the result of running one hook point.
type PointResult struct {
	// Failure is nil when every hook passed or was skipped.
	Failure *Failure
	Skipped []Skipped
	Records []CommandRecord
	// Untracked lists untracked files a hook left in the work worktree; they
	// are never committed.
	Untracked []string
}

// Pass reports that no hook failed.
func (r PointResult) Pass() bool { return r.Failure == nil }

// Runner runs hook points.
type Runner struct {
	Git *gitexec.Git
	// AutofixAttempts is autofix.attempts (runs per hook, tries per commit).
	AutofixAttempts int
	// RunGitHooks is run_git_hooks: false passes --no-verify to the tool's own
	// commits.
	RunGitHooks bool
	// Host, Clock and GatePoll are the seams of a host_gate wait; nil and zero
	// mean the real host, the real clock and DefaultGatePoll.
	Host     HostReader
	Clock    Clock
	GatePoll time.Duration
}

// PointInput is one hook point to run.
type PointInput struct {
	Point string
	Hooks []config.Hook
	Facts Facts
	// AfterTimeout is true when this run resumes a `timeout` stop: an entry
	// that names a retry_guard runs the guard first and does not run when the
	// guard exits non-zero.
	AfterTimeout bool
}

// RunPoint runs the hooks of one point in list order and stops at the first
// failure.
func (r *Runner) RunPoint(ctx context.Context, in PointInput) (PointResult, error) {
	switch in.Point {
	case PointPostRebaseFix, PointPreMergeVerify:
	default:
		return PointResult{}, fmt.Errorf("hooks: unknown hook point %q", in.Point)
	}
	autofix := in.Point == PointPostRebaseFix
	var res PointResult
	for i, h := range in.Hooks {
		if err := r.runEntry(ctx, in, i, h, autofix, &res); err != nil {
			return res, err
		}
		if res.Failure != nil {
			return res, nil
		}
	}
	return res, nil
}

func (r *Runner) runEntry(ctx context.Context, in PointInput, idx int, h config.Hook, autofix bool, res *PointResult) error {
	if h.HostGate != nil {
		// The gate runs before the entry (and before its timeout starts): a
		// busy host after max_wait stops the run without running the entry.
		busy, err := r.hostGate(ctx, h.HostGate)
		if err != nil {
			return err
		}
		if busy != "" {
			res.Failure = &Failure{Kind: HostBusy, Point: in.Point, Index: idx, StderrTail: busy}
			return nil
		}
	}
	if in.AfterTimeout && len(h.RetryGuard) > 0 {
		blocked, err := r.guard(ctx, in, idx, h, res)
		if err != nil || blocked {
			return err
		}
	}
	if in.Point == PointPreMergeVerify {
		return r.runVerifyEntry(ctx, in, idx, h, res)
	}
	attempts := r.AutofixAttempts
	if attempts < 1 {
		attempts = 1
	}
	for run := 1; ; run++ {
		rec, fail := r.runOnce(ctx, in, idx, h)
		if rec.Result == ResultSkipped {
			res.Skipped = append(res.Skipped, Skipped{Point: in.Point, Index: idx, Code: rec.Code, StderrTail: Tail(rec.Stderr, SkippedTailLines)})
		}
		if ctx.Err() != nil {
			res.Records = append(res.Records, rec)
			return ctx.Err()
		}
		// Transient and timeout stop at once, whatever the tree holds.
		if fail != nil && (fail.Kind == Transient || fail.Kind == TimedOut) {
			res.Records = append(res.Records, rec)
			res.Failure = fail
			return nil
		}
		if !autofix {
			res.Records = append(res.Records, rec)
			res.Failure = fail
			return nil
		}
		changed, untracked, err := r.status(ctx, in.Facts.WorkWorktree, false)
		if err != nil {
			res.Records = append(res.Records, rec)
			return err
		}
		res.Untracked = appendUnique(res.Untracked, untracked)
		if !changed {
			res.Records = append(res.Records, rec)
			res.Failure = fail // nil on pass or skip; a failure that changed nothing stops at once
			return nil
		}
		rec.Result = ResultAutofix
		res.Records = append(res.Records, rec)
		msg := FixMessage(in.Point, in.Facts.Operation)
		if cr := r.Commit(ctx, CommitSpec{Dir: in.Facts.WorkWorktree, Message: msg, StageTracked: true}); cr.Err != nil || cr.Stop != nil {
			if cr.Err != nil {
				return cr.Err
			}
			res.Failure = r.failureFrom(rec, CommitRejected)
			res.Failure.LogTail = cr.LogTail
			return nil
		}
		if run >= attempts {
			f := r.failureFrom(rec, AutofixExhausted)
			res.Failure = f
			return nil
		}
	}
}

// guard runs the entry's retry_guard. It reports true (with res.Failure set)
// when the guard did not exit 0: the entry is then held back, and the stop
// stays a retryable timeout so the next --continue is guarded again. A guard
// that cannot start or times out also holds the entry back (fail closed).
func (r *Runner) guard(ctx context.Context, in PointInput, idx int, h config.Hook, res *PointResult) (bool, error) {
	g := config.Hook{Run: h.RetryGuard, Timeout: GuardTimeout, Cwd: h.Cwd, Env: h.Env}
	rec, _ := r.runOnce(ctx, in, idx, g)
	res.Records = append(res.Records, rec)
	if ctx.Err() != nil {
		return true, ctx.Err()
	}
	if rec.Result == ResultPass {
		return false, nil
	}
	f := r.failureFrom(rec, GuardBlocked)
	res.Failure = f
	return true, nil
}

func (r *Runner) failureFrom(rec CommandRecord, k FailKind) *Failure {
	return &Failure{
		Kind: k, Point: rec.Point, Index: rec.Index, Code: rec.Code,
		StderrTail: Tail(rec.Stderr, SkippedTailLines),
		LogTail:    LogTail(rec.Stdout, rec.Stderr),
	}
}

// FixMessage is the autofix commit message. It never carries --context
// values: commit messages are durable history.
func FixMessage(point, operation string) string {
	return fmt.Sprintf("style: apply %s fixes made during %s", point, operation)
}

// runVerifyEntry runs one pre-merge-verify entry. The point is read-only: after
// the entry, any change to a tracked file (staged or unstaged) or a moved HEAD
// is a failure, and the work worktree is put back at the tip it had before the
// entry so a resume re-enters clean. Untracked and ignored files are left
// alone (build outputs are normal).
func (r *Runner) runVerifyEntry(ctx context.Context, in PointInput, idx int, h config.Hook, res *PointResult) error {
	dir := in.Facts.WorkWorktree
	head := func() (string, error) {
		g := r.Git.Run(ctx, dir, "rev-parse", "HEAD")
		if !g.OK() {
			return "", fmt.Errorf("git rev-parse HEAD: exit %d: %s", g.Code, strings.TrimSpace(string(g.Stderr)))
		}
		return strings.TrimSpace(string(g.Stdout)), nil
	}
	before, err := head()
	if err != nil {
		return err
	}
	rec, fail := r.runOnce(ctx, in, idx, h)
	res.Records = append(res.Records, rec)
	if rec.Result == ResultSkipped {
		res.Skipped = append(res.Skipped, Skipped{Point: in.Point, Index: idx, Code: rec.Code, StderrTail: Tail(rec.Stderr, SkippedTailLines)})
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	changed, untracked, err := r.status(ctx, dir, false)
	if err != nil {
		return err
	}
	res.Untracked = appendUnique(res.Untracked, untracked)
	after, err := head()
	if err != nil {
		return err
	}
	if !changed && after == before {
		res.Failure = fail
		return nil
	}
	if fail == nil {
		fail = r.failureFrom(rec, VerifyModified)
	}
	fail.Modified = true
	if g := r.Git.Run(ctx, dir, "reset", "--hard", "-q", before); !g.OK() {
		return fmt.Errorf("git reset --hard %s: exit %d: %s", before, g.Code, strings.TrimSpace(string(g.Stderr)))
	}
	res.Failure = fail
	return nil
}

// runOnce runs the hook command once and classifies it.
func (r *Runner) runOnce(ctx context.Context, in PointInput, idx int, h config.Hook) (CommandRecord, *Failure) {
	rec := CommandRecord{Point: in.Point, Index: idx}
	if len(h.Run) == 0 {
		rec.Code, rec.Result = ExitNotFound, ResultFailed
		return rec, r.failureFrom(rec, FailedExit)
	}
	rec.Argv0 = h.Run[0]
	timeout := h.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	dir := in.Facts.WorkWorktree
	if h.Cwd == "repo" {
		dir = in.Facts.Repo
	}
	env, added := BuildEnv(r.Git.Env.Environ(), in.Facts.Vars(in.Point), h.Env)
	rec.AddedVars = added

	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	cr := r.Git.Runner(cctx, cmdrun.Call{
		Name: h.Run[0], Args: h.Run[1:], Dir: dir,
		Env: env, EnvMode: cmdrun.EnvExact, OwnProcGroup: true,
	})
	rec.Duration = time.Since(start)
	rec.Stdout, rec.Stderr = string(cr.Stdout), string(cr.Stderr)
	rec.Code = cr.Code
	if cr.StartErr != nil {
		rec.Code = startCode(cr.StartErr)
	}

	switch {
	case ctx.Err() == nil && errors.Is(cr.CtxErr, context.DeadlineExceeded):
		rec.TimedOut, rec.Result = true, ResultFailed
		return rec, r.failureFrom(rec, TimedOut)
	case rec.Code == 0 && cr.OK():
		rec.Result = ResultPass
		return rec, nil
	case containsInt(h.SkipExitCodes, rec.Code):
		rec.Result = ResultSkipped
		return rec, nil
	case rec.Code == ExitTempFail:
		rec.Result = ResultFailed
		return rec, r.failureFrom(rec, Transient)
	}
	rec.Result = ResultFailed
	return rec, r.failureFrom(rec, FailedExit)
}

// startCode maps a start error as a shell would: 126 for a command that could
// not be executed, 127 for one that could not be found.
func startCode(err error) int {
	if errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.ENOEXEC) {
		return ExitNotExec
	}
	var ee *exec.Error
	if errors.As(err, &ee) || errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOENT) {
		return ExitNotFound
	}
	return ExitNotExec
}

func containsInt(s []int, v int) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func appendUnique(dst, src []string) []string {
	for _, s := range src {
		if !containsStr(dst, s) {
			dst = append(dst, s)
		}
	}
	return dst
}

func containsStr(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// Tail returns the last n lines of s.
func Tail(s string, n int) string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// LogTail is the last 50 lines of a command's output (stdout then stderr),
// without the hint: lines git prints, which would send an agent to the wrong
// command.
func LogTail(stdout, stderr string) string {
	var kept []string
	for _, l := range strings.Split(stdout+stderr, "\n") {
		if strings.HasPrefix(l, "hint:") {
			continue
		}
		kept = append(kept, l)
	}
	return Tail(strings.Join(kept, "\n"), LogTailLines)
}

// status reports whether the work worktree has tracked changes and lists its
// untracked files.
// With unstagedOnly, only changes the index does not hold count.
func (r *Runner) status(ctx context.Context, dir string, unstagedOnly bool) (changed bool, untracked []string, err error) {
	g := r.Git.Run(ctx, dir, "status", "--porcelain")
	if !g.OK() {
		return false, nil, fmt.Errorf("git status: exit %d: %s", g.Code, strings.TrimSpace(string(g.Stderr)))
	}
	for _, l := range strings.Split(string(g.Stdout), "\n") {
		switch {
		case l == "":
		case strings.HasPrefix(l, "?? "):
			untracked = append(untracked, strings.TrimPrefix(l, "?? "))
		case strings.HasPrefix(l, "!! "):
		case unstagedOnly && (len(l) < 2 || l[1] == ' '):
		default:
			changed = true
		}
	}
	return changed, untracked, nil
}
