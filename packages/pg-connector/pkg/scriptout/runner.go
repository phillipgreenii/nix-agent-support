// runner.go: the one process-spawn seam for backend invocations. Production
// runs every backend through x/cmdrun.Exec (own process group, SIGTERM grace
// before SIGKILL, per-call Timeout), so a cancelled or timed-out umbrella call
// ends the backend's whole process tree rather than leaving its gh/bd/pjira/
// claude children running to their own deadline. The seam is the Run field of
// ExecInvoker (exec.go), not a package variable; tests answer it in process
// (cmdruntest.Fake or a cmdrun.Runner closure) instead of re-executing the
// test binary (a race-built child sleeps 1 s at exit).
package scriptout

import "github.com/phillipgreenii/x/cmdrun"

// ChildTimeout is the backstop Timeout every backend-side child Call carries
// (a backend's own gh/git/bd/pjira/claude exec). The handler's context
// already carries the op's real deadline (30s to a configured 300s), so the
// per-call bound never fires before it; it only ends a child that a context
// without a deadline would otherwise leave running forever. It is the largest
// configurable op budget, so it can never cut a call shorter than its op's own
// deadline.
const ChildTimeout = MaxConfiguredTimeout

// BoundChild fills the process-ending fields every backend-side child Call
// needs besides Timeout: DefaultWaitDelay for a grandchild that holds a pipe
// open, and its own process group with a SIGTERM grace before SIGKILL so the
// child's whole tree ends with it. Timeout stays a literal field of the
// caller's Call (set to ChildTimeout) because the bounded-call guard scans for
// it. Callers set Name, Args, Dir, Env and Stdin.
func BoundChild(c cmdrun.Call) cmdrun.Call {
	c.WaitDelay = DefaultWaitDelay
	c.OwnProcGroup = true
	c.TermGrace = DefaultTermGrace
	return c
}
