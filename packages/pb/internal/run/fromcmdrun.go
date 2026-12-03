package run

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/phillipgreenii/x/cmdrun"
)

// ErrStart is wrapped by the error FromCmdrun returns when the process could not
// be started at all (typically the tool is not on PATH).
var ErrStart = errors.New("could not start the command")

// FromCmdrun adapts an x/cmdrun Runner to this package's Runner, so a verb that
// holds ONE cmdrun.Runner (nil means cmdrun.Exec) can hand it to the reused
// helpers (bd.Client, the pg-gwm calls, drain.Reclaim). Mapping:
//   - Options.Dir, Stdin map to Call.Dir, Call.Stdin; a non-nil Options.Env is the
//     whole environment (EnvExact), a nil one inherits (EnvAppend, no extras);
//   - Options.Timeout > 0 sets OwnProcGroup, Timeout and the 2 s WaitDelay, as
//     CLIRunner does;
//   - a non-zero Code becomes the CLIRunner's "<name> <args>: exit N: <detail>"
//     error with Result.ExitCode set; TimedOut wraps ErrTimeout; a StartErr
//     reads "(is <name> on PATH?)" and wraps ErrStart.
func FromCmdrun(r cmdrun.Runner) Runner {
	if r == nil {
		r = cmdrun.Exec
	}
	return cmdrunAdapter{r: r}
}

type cmdrunAdapter struct{ r cmdrun.Runner }

func (a cmdrunAdapter) Run(ctx context.Context, name string, args []string, opts Options) (Result, error) {
	c := cmdrun.Call{Name: name, Args: args, Dir: opts.Dir}
	if opts.Stdin != "" {
		c.Stdin = []byte(opts.Stdin)
	}
	if opts.Env != nil {
		c.Env = opts.Env
		c.EnvMode = cmdrun.EnvExact
	}
	if opts.Timeout > 0 {
		c.Timeout = opts.Timeout
		c.OwnProcGroup = true
		c.WaitDelay = waitDelay
	}
	cr := a.r(ctx, c)
	res := Result{Stdout: string(cr.Stdout), Stderr: string(cr.Stderr)}
	cmdline := name + " " + strings.Join(args, " ")
	switch {
	case cr.StartErr != nil:
		return res, fmt.Errorf("%s: %w: %w (is %s on PATH?)", cmdline, ErrStart, cr.StartErr, name)
	case cr.TimedOut:
		return res, fmt.Errorf("%s: %w after %s (process group killed)", cmdline, ErrTimeout, opts.Timeout)
	case cr.CtxErr != nil:
		return res, fmt.Errorf("%s: %w", cmdline, cr.CtxErr)
	case cr.Code != 0 || cr.Signal != "":
		res.ExitCode = cr.Code
		if cr.Signal != "" && cr.Code == 0 {
			return res, fmt.Errorf("%s: %w", cmdline, errors.New("killed by signal "+cr.Signal))
		}
		return res, fmt.Errorf("%s: exit %d: %s", cmdline, cr.Code, Detail(name, res))
	}
	return res, nil
}
