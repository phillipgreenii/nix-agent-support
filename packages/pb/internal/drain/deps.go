package drain

import (
	"github.com/phillipgreenii/pb/internal/run"
	"github.com/phillipgreenii/x/cmdrun"
)

// Deps holds the injectable seams of the newer verbs (start, show, renew, ...).
// Run is the one x/cmdrun Runner every external call goes through; nil means
// cmdrun.Exec. The reused helpers (bd.Client, gwmCall) take the run.Runner
// that run.FromCmdrun builds from it, so a verb hands ONE runner to both.
type Deps struct {
	Run cmdrun.Runner
}

// runner returns the run.Runner view of d.Run.
func (d Deps) runner() run.Runner { return run.FromCmdrun(d.Run) }

// cmdrunRunner returns d.Run, defaulting to cmdrun.Exec.
func (d Deps) cmdrunRunner() cmdrun.Runner {
	if d.Run == nil {
		return cmdrun.Exec
	}
	return d.Run
}
