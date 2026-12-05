package apply

import (
	"context"
	"fmt"

	"github.com/phillipgreenii/pg-decider/internal/action"
	"github.com/phillipgreenii/pg-decider/internal/workitem"
)

// The claimed review item of a terminal PR. bd refuses to close a bead whose
// assignee is another actor, and pg-decider never passes --force, so a
// review-pr item still claimed by a session that died (or that is about to
// finish) would block all.closed for good. A merged or closed PR makes the
// review moot, so all.closed releases the claim first and then closes the
// item; a live reviewer loses at most one turn.
//
// The release is guarded on the holder just read and on the in_progress
// status, so it never clobbers a state change: a holder that changed or
// finished in between makes the tracker write nothing, and the item is read
// again. It never falls back to a forced close.

// releaseArgs builds the guarded release of a claim held by holder: back to
// open, assignee cleared, deferral cleared, only while holder still holds it.
func releaseArgs(env Env, id, holder string) []string {
	args := []string{"issue", "update", id, "--status", "open", "--clear-assignee", "--clear-defer", "--release-claim-from", holder}
	return append(args, backendFlag(env)...)
}

// isHeldReviewClose reports whether a is the terminal close of a review item,
// the one close that may release another actor's claim first.
func isHeldReviewClose(a action.Action) bool {
	return isTerminalClose(a) && a.Kind == string(workitem.KindReviewPR)
}

// releaseHeldClaim clears another actor's claim on id so the close that
// follows is accepted. It reports done=true when the item needs no close any
// more (it closed under us). An unreadable item, or one nobody holds, is left
// to the plain close; a refused release is re-read once, and only a state the
// close can proceed from (closed, or no longer held in_progress) is accepted.
func (r *runner) releaseHeldClaim(ctx context.Context, id string) (done bool, err error) {
	env := r.in.Env
	live, err := liveShow(ctx, env, id)
	if err != nil {
		fmt.Fprintf(env.stderr(), "pg-decider: all.closed: live read of %s failed, closing without releasing a claim: %v\n", id, err)
		return false, nil
	}
	if live.State != focusStatusProgress || live.Assignee == "" {
		return false, nil
	}
	_, relErr := call(ctx, env, releaseArgs(env, id, live.Assignee))
	if relErr == nil {
		fmt.Fprintf(env.stderr(), "pg-decider: all.closed: released the claim of %s held by %s (the PR is terminal)\n", id, live.Assignee)
		return false, nil
	}
	again, readErr := liveShow(ctx, env, id)
	if readErr != nil {
		return false, relErr
	}
	switch {
	case again.State == "closed":
		return true, nil
	case again.State != focusStatusProgress || again.Assignee == "":
		return false, nil
	}
	return false, relErr
}
