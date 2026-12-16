// Package cancel holds the two cascades that retire requests: Withdraw (a
// request and its own context requests) and CancelWork (a work bead and the
// requests only it needed). A re-run of either converges: it skips what is
// already closed.
package cancel

import (
	"context"
	"errors"
	"slices"

	"github.com/phillipgreenii/support-request/internal/filing"
	"github.com/phillipgreenii/support-request/internal/respond"
	"github.com/phillipgreenii/support-request/internal/tracker"
)

// DefaultReason is the close reason of a withdrawal that was given none.
const DefaultReason = "withdrawn"

// ErrBlocksOpenBead refuses a withdrawal of a request that still blocks an
// open bead.
var ErrBlocksOpenBead = errors.New("the request still blocks an open bead")

// Result is what a cascade did: the ids it closed, the ids it could not close,
// and (CancelWork only) the requests left open.
type Result struct {
	Closed   []string
	Stranded []string
	Kept     []string
	Forced   bool
}

// openDependents lists the beads that depend on id through blocks edges and
// are not closed (any other status, a deferred one included, counts as open),
// leaving out the ids in ignore.
func openDependents(ctx context.Context, c tracker.Client, id string, ignore ...string) ([]string, error) {
	deps, err := c.Dependents(ctx, id)
	if err != nil {
		return nil, err
	}
	var open []string
	for _, d := range deps {
		if d.Status != "closed" && !slices.Contains(ignore, d.ID) {
			open = append(open, d.ID)
		}
	}
	return open, nil
}

// Withdraw retires the open request: first, deepest first, its own open context
// requests that block no other open bead, then the request itself. Each gets
// resolution withdrawn and the responder, and reason (DefaultReason when empty)
// as its close reason. A request that still blocks an open bead other than
// those in ignore is refused with ErrBlocksOpenBead and nothing written. A
// context request that still blocks another open bead is left open.
func Withdraw(ctx context.Context, c tracker.Client, id, responder, reason string, ignore ...string) (Result, error) {
	if _, err := respond.Open(ctx, c, id); err != nil {
		return Result{}, err
	}
	open, err := openDependents(ctx, c, id, ignore...)
	if err != nil {
		return Result{}, &filing.StageError{Stage: respond.StageRead, Err: err}
	}
	if len(open) > 0 {
		return Result{}, ErrBlocksOpenBead
	}
	if reason == "" {
		reason = DefaultReason
	}
	var res Result
	seen := map[string]bool{}
	if err := retire(ctx, c, id, responder, reason, seen, &res); err != nil {
		return res, err
	}
	return res, nil
}

// retire closes id's own retirable context requests, deepest first, then id.
func retire(ctx context.Context, c tracker.Client, id, responder, reason string, seen map[string]bool, res *Result) error {
	seen[id] = true
	blockers, err := c.Blockers(ctx, id)
	if err != nil {
		return &filing.StageError{Stage: respond.StageRead, Err: err}
	}
	for _, b := range blockers {
		if b.Type != filing.RequestType || b.Status == "closed" || seen[b.ID] {
			continue
		}
		others, err := openDependents(ctx, c, b.ID, id)
		if err != nil {
			return &filing.StageError{Stage: respond.StageRead, Err: err}
		}
		if len(others) > 0 {
			continue
		}
		if err := retire(ctx, c, b.ID, responder, reason, seen, res); err != nil {
			return err
		}
	}
	if err := closeOne(ctx, c, id, responder, reason); err != nil {
		res.Stranded = append(res.Stranded, id)
		return nil
	}
	res.Closed = append(res.Closed, id)
	return nil
}

// closeOne writes resolution withdrawn and the responder, then closes.
func closeOne(ctx context.Context, c tracker.Client, id, responder, reason string) error {
	if err := c.Update(ctx, id, tracker.UpdateArgs{
		SetMetadata: [][2]string{{"resolution", "withdrawn"}, {"responder", responder}},
	}); err != nil {
		return err
	}
	return c.Close(ctx, id, reason)
}

// CancelWork closes the work bead with the reason after withdrawing each of its
// open support-request blockers that blocks no other open bead. A blocker that
// still blocks another open bead stays open and forces the close. A bead that is
// already closed is a no-op. The bead is not closed while a withdrawal left a
// request stranded.
func CancelWork(ctx context.Context, c tracker.Client, bead, responder, reason string) (Result, error) {
	b, err := c.ShowOne(ctx, bead)
	if err != nil {
		return Result{}, err
	}
	if b.Status == "closed" {
		return Result{}, nil
	}
	blockers, err := c.Blockers(ctx, bead)
	if err != nil {
		return Result{}, &filing.StageError{Stage: respond.StageRead, Err: err}
	}
	var res Result
	for _, bl := range blockers {
		if bl.Type != filing.RequestType || bl.Status == "closed" {
			continue
		}
		others, err := openDependents(ctx, c, bl.ID, bead)
		if err != nil {
			return res, &filing.StageError{Stage: respond.StageRead, Err: err}
		}
		if len(others) > 0 {
			res.Kept = append(res.Kept, bl.ID)
			continue
		}
		w, err := Withdraw(ctx, c, bl.ID, responder, reason, bead)
		res.Closed = append(res.Closed, w.Closed...)
		res.Stranded = append(res.Stranded, w.Stranded...)
		if err != nil && !errors.Is(err, respond.ErrClosed) {
			return res, err
		}
	}
	if len(res.Stranded) > 0 {
		return res, nil
	}
	res.Forced = len(res.Kept) > 0
	if err := c.CloseForce(ctx, bead, reason, res.Forced); err != nil {
		res.Stranded = append(res.Stranded, bead)
		res.Forced = false
	}
	return res, nil
}

// Complete reports whether nothing is stranded.
func (r Result) Complete() bool { return len(r.Stranded) == 0 }
