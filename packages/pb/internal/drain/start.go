package drain

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/phillipgreenii/pb/internal/actor"
	"github.com/phillipgreenii/pb/internal/bd"
	"github.com/phillipgreenii/x/cmdrun"
)

// Session-mode outcomes of Start.
const (
	ModeSet     = "set"
	ModeSkipped = "skipped"
	ModeFailed  = "failed"
)

// ErrScratchpad is a scratchpad that fails the shape check (CLI exit 2).
var ErrScratchpad = errors.New("bad --scratchpad")

// ErrBDUnavailable: a bd query failed twice (CLI exit 3).
var ErrBDUnavailable = errors.New("bd unavailable")

var detailRe = regexp.MustCompile(`^[A-Za-z0-9._,:=+-]{1,24}$`)

// ValidDetail reports whether s is an acceptable --detail token.
func ValidDetail(s string) bool { return detailRe.MatchString(s) }

// StartParams configures Start.
type StartParams struct {
	Scratchpad string // absolute session directory (required)
	Detail     string // session-mode detail token ("" omits --detail)
	Prime      bool   // also run `bd prime` and return its output
	Dir        string // `bd -C` target
	Getenv     func(string) string
}

// ResumeBead is one in-progress bead of the actor that start recovered.
type ResumeBead struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Priority int    `json:"priority"`
	Title    string `json:"title"`
}

// StartResult is the outcome of Start.
type StartResult struct {
	Actor        string       `json:"actor"`
	Source       string       `json:"source"`
	Mode         string       `json:"mode"`
	Resume       string       `json:"resume"` // first remaining bead, or "none"
	ReleasedEpic string       `json:"released_epic,omitempty"`
	Beads        []ResumeBead `json:"beads,omitempty"`
	Prime        string       `json:"prime,omitempty"`
}

// CheckScratchpad validates a scratchpad directory (4.0 of the design): it
// MUST be absolute, exist as a real directory (not a symlink), and carry the
// session id as a whole path component: the environment session id when one is
// set, otherwise a UUID component.
func CheckScratchpad(path string, getenv func(string) string) error {
	const shape = "$CLAUDE_CODE_TMPDIR/claude-<uid>/<project>/<session-id>/drain"
	if !filepath.IsAbs(path) {
		return fmt.Errorf("%w: %q must be absolute, shaped like %s", ErrScratchpad, path, shape)
	}
	st, err := os.Lstat(path)
	switch {
	case err != nil:
		return fmt.Errorf("%w: %v (the directory must exist, shaped like %s)", ErrScratchpad, err, shape)
	case st.Mode()&os.ModeSymlink != 0:
		return fmt.Errorf("%w: %q is a symlink; pass the real directory, shaped like %s", ErrScratchpad, path, shape)
	case !st.IsDir():
		return fmt.Errorf("%w: %q is not a directory", ErrScratchpad, path)
	}
	return checkSessionComponent(path, getenv)
}

// checkSessionComponent requires the session id (environment, else a UUID
// component) as a whole component of path.
func checkSessionComponent(path string, getenv func(string) string) error {
	const shape = "$CLAUDE_CODE_TMPDIR/claude-<uid>/<project>/<session-id>/drain"
	sid := ""
	for _, n := range actor.EnvNames {
		if v := strings.TrimSpace(getenv(n)); v != "" {
			sid = v
			break
		}
	}
	comps := strings.Split(filepath.ToSlash(filepath.Clean(path)), "/")
	if sid != "" {
		for _, c := range comps {
			if c == sid {
				return nil
			}
		}
		return fmt.Errorf("%w: %q lacks the session id %q as a path component; want %s", ErrScratchpad, path, sid, shape)
	}
	if _, err := actor.Derive(actor.Params{Role: "drain", Scratchpad: path, Getenv: func(string) string { return "" }, Rand: failingReader{}}); err != nil {
		return fmt.Errorf("%w: %q has no session id (no environment session id and no UUID component); want %s", ErrScratchpad, path, shape)
	}
	return nil
}

// EnsureScratchpad creates a missing scratchpad directory (mkdir -p, 0700) so
// the caller needs no separate mkdir, but only when the path is absolute and
// already carries the session id; an existing path is left to CheckScratchpad.
func EnsureScratchpad(path string, getenv func(string) string) error {
	if !filepath.IsAbs(path) {
		return nil
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err := checkSessionComponent(path, getenv); err != nil {
		return err
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		return fmt.Errorf("%w: create: %v", ErrScratchpad, err)
	}
	return nil
}

// failingReader makes Derive's random branch an error, so a scratchpad without
// a UUID is detected instead of getting a random id.
type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("no entropy wanted") }

// Start replaces the four startup calls: derive the actor (environment session
// id first, else the UUID in the scratchpad path, then "-drain"), start the
// session mode (best effort), optionally run `bd prime`, and list the actor's
// in-progress beads, releasing an epic that has a resumed descendant (it is a
// container, never implemented).
func Start(ctx context.Context, d Deps, p StartParams) (StartResult, error) {
	getenv := p.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	if err := EnsureScratchpad(p.Scratchpad, getenv); err != nil {
		return StartResult{}, err
	}
	if err := CheckScratchpad(p.Scratchpad, getenv); err != nil {
		return StartResult{}, err
	}
	if p.Detail != "" && !ValidDetail(p.Detail) {
		return StartResult{}, fmt.Errorf("--detail %q: want one token matching %s", p.Detail, detailRe)
	}
	ar, err := actor.Derive(actor.Params{Role: "drain", Scratchpad: p.Scratchpad, Getenv: getenv, Rand: failingReader{}})
	if err != nil {
		return StartResult{}, fmt.Errorf("%w: %v", ErrScratchpad, err)
	}
	res := StartResult{Actor: ar.Actor, Source: string(ar.Source), Resume: "none"}

	// A record only; never read back to choose the id (two sessions sharing a
	// directory must not adopt one actor id). Best effort.
	_ = writeAtomic(filepath.Join(p.Scratchpad, "drain-actor."+ar.Actor), []byte(ar.Actor+"\n"))

	run := d.cmdrunRunner()
	res.Mode = startSessionMode(ctx, run, p.Detail)

	if p.Prime {
		out := run(ctx, cmdrun.Call{Name: "bd", Args: []string{"prime"}, Timeout: DefaultGitTimeout})
		if out.StartErr == nil && out.Code == 0 {
			res.Prime = string(out.Stdout)
		}
	}

	c := bd.Client{R: d.runner()}
	var rows []bd.ClaimedRef
	var lerr error
	for attempt := 0; attempt < 2; attempt++ {
		if rows, lerr = c.ListClaimed(ctx, p.Dir, ar.Actor, ""); lerr == nil {
			break
		}
	}
	if lerr != nil {
		return res, fmt.Errorf("%w: %v", ErrBDUnavailable, lerr)
	}
	for _, r := range rows {
		if r.IssueType == "epic" {
			kids, err := c.ListClaimed(ctx, p.Dir, ar.Actor, r.ID)
			if err != nil {
				return res, fmt.Errorf("%w: %v", ErrBDUnavailable, err)
			}
			if len(kids) > 0 {
				err := c.Update(ctx, p.Dir, r.ID, bd.UpdateOpts{
					Status: "open", ClearAssignee: true, IfAssignee: ar.Actor, IfAssigneeSet: true, Actor: ar.Actor,
				})
				switch {
				case err == nil:
					res.ReleasedEpic = r.ID
					continue
				case errors.Is(err, bd.ErrPrecondition):
					continue // no longer ours; not a resume candidate either
				default:
					return res, err
				}
			}
		}
		res.Beads = append(res.Beads, ResumeBead{ID: r.ID, Type: r.IssueType, Priority: r.Priority, Title: r.Title})
	}
	if len(res.Beads) > 0 {
		res.Resume = res.Beads[0].ID
	}
	return res, nil
}

// startSessionMode runs `session-mode start drain-beads --force [--detail T]`.
// A tool that is not installed is "skipped"; any failure is "failed"; neither
// fails the verb.
func startSessionMode(ctx context.Context, run cmdrun.Runner, detail string) string {
	args := []string{"start", "drain-beads", "--force"}
	if detail != "" {
		args = append(args, "--detail", detail)
	}
	r := run(ctx, cmdrun.Call{Name: "session-mode", Args: args, Timeout: DefaultGitTimeout})
	switch {
	case r.StartErr != nil:
		return ModeSkipped
	case r.Code != 0 || r.TimedOut:
		return ModeFailed
	}
	return ModeSet
}

// writeAtomic writes data to path through a temp file in the same directory.
func writeAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-"+filepath.Base(path)+"-")
	if err != nil {
		return err
	}
	name := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}
