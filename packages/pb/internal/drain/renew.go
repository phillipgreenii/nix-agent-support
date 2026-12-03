package drain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/phillipgreenii/pb/internal/run"
)

// Outcomes of Renew.
const (
	RenewRenewed     = "renewed"
	RenewNone        = "none"
	RenewLeaseLost   = "lease-lost"
	RenewUnavailable = "unavailable"
	RenewBusy        = "busy"
)

// Errors of Renew; each maps to a distinct CLI exit code.
var (
	ErrRenewLeaseLost   = errors.New("pg-gwm lease lost")         // exit 25
	ErrRenewUnavailable = errors.New("pg-gwm unavailable")        // exit 3
	ErrRenewBusy        = errors.New("pg-gwm busy, retry")        // exit 9
	ErrRenewBroken      = errors.New("pg-gwm worktree is broken") // exit 1
)

// RenewParams configures Renew.
type RenewParams struct {
	BeadID string
	Repo   string // absolute canonical clone
	// Isolation is the value `isolate` printed: "" or legacy, or pg-gwm.
	Isolation string
}

// RenewResult is the outcome of Renew.
type RenewResult struct {
	Outcome   string `json:"outcome"`
	Lease     string `json:"lease"`
	Isolation string `json:"isolation"`
	TTL       string `json:"ttl,omitempty"`
	Next      string `json:"next,omitempty"` // isolate | retry
}

// Renew runs `pg-gwm renew --name drain/<bead>`. No lease (not-found,
// lease-released) is the legacy path (outcome=none, nil error). pg-gwm absent
// from PATH is the legacy path too, UNLESS the caller says a lease exists
// (Isolation pg-gwm): then a renewal that did not happen is "unavailable".
func Renew(ctx context.Context, d Deps, p RenewParams) (RenewResult, error) {
	name := "drain/" + p.BeadID
	res := RenewResult{Lease: name, Isolation: IsolationLegacy}
	out, err := gwmCall(ctx, d.runner(), p.Repo, DefaultGitTimeout, "renew", "--name", name)
	if err == nil {
		var l gwmLease
		if json.Unmarshal([]byte(out), &l) != nil {
			return res, fmt.Errorf("pg-gwm renew: cannot read the lease record: %q", out)
		}
		res.Outcome, res.Isolation, res.TTL = RenewRenewed, IsolationGwm, l.LeaseTTL
		return res, nil
	}
	var ge *gwmError
	switch {
	case errors.As(err, &ge):
		kind := ge.name
		switch ge.code { // the code is the fallback when the envelope has no name
		case 4:
			kind = "not-found"
		case 24:
			kind = "lease-released"
		case 25:
			kind = "lease-lost"
		case 9:
			kind = "busy"
		}
		switch kind {
		case "not-found", "lease-released":
			res.Outcome = RenewNone
			return res, nil
		case "lease-lost":
			res.Outcome, res.Isolation, res.Next = RenewLeaseLost, IsolationGwm, "isolate"
			return res, fmt.Errorf("%w: %v", ErrRenewLeaseLost, ge)
		case "busy":
			res.Outcome, res.Isolation, res.Next = RenewBusy, IsolationGwm, "retry"
			return res, fmt.Errorf("%w: %v", ErrRenewBusy, ge)
		}
		return res, fmt.Errorf("%w: %v", ErrRenewBroken, ge)
	case errors.Is(err, run.ErrStart):
		if p.Isolation == IsolationGwm {
			res.Outcome, res.Isolation = RenewUnavailable, IsolationGwm
			return res, fmt.Errorf("%w: %v", ErrRenewUnavailable, err)
		}
		res.Outcome = RenewNone
		return res, nil
	}
	return res, err
}
