package settle

import (
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
)

// Check decision actions.
const (
	checkHold        = "hold"
	checkRegen       = "regen"
	checkSettleBytes = "settle-bytes"
	checkSettleClone = "settle-clone"
)

// CheckFacts are the inputs to decideAfterCheck: what settleLocked and hold
// know once the settle check has run. All fields are plain values.
type CheckFacts struct {
	// Row is the current stage row (nil when none); hold reads Stage, Reason,
	// Detail and SinceNS.
	Row *store.StageRow
	// Fails is the check's failures and FailsJSON its marshalled form.
	Fails     []Failure
	FailsJSON string
	// Regen is the files whose full hash differs from the original's (clone
	// mode).
	Regen []store.File
	// WasHeld says the check started from a held row.
	WasHeld bool
	// Clone is Copier.CloneMode().
	Clone bool
	// Newest is the shell's second newest read (settleLocked recomputes it for
	// the check's quiet argument); decideAfterCheck only carries it.
	Newest time.Time
	Now    time.Time
}

// CheckDecision is what settleLocked or hold must do after the check.
type CheckDecision struct {
	// Action is "hold", "regen", "settle-bytes" or "settle-clone".
	Action string
	// ClearFirst is "check_passed" when a held row now passes, else "".
	ClearFirst string
	// CommitHold is false for a no-op hold (same reason and detail as the row).
	CommitHold bool
	// Since is the hold's since: the old row's when it was already held, else
	// Now.
	Since time.Time
	// Reason is the first failure's reason, for the Outcome.
	Reason string
}

// decideAfterCheck is the decision table of settleLocked and hold over plain
// facts. It performs no read and no write.
func decideAfterCheck(f CheckFacts) CheckDecision {
	if len(f.Fails) > 0 {
		d := CheckDecision{Action: checkHold, CommitHold: true, Since: f.Now, Reason: f.Fails[0].Reason}
		if f.Row != nil && f.Row.Stage == StageHeld {
			d.Since = time.Unix(0, f.Row.SinceNS)
			if f.Row.Reason == d.Reason && f.Row.Detail == f.FailsJSON {
				d.CommitHold = false
			}
		}
		return d
	}
	if len(f.Regen) > 0 {
		return CheckDecision{Action: checkRegen}
	}
	d := CheckDecision{Action: checkSettleBytes}
	if f.Clone {
		d.Action = checkSettleClone
	}
	if f.WasHeld {
		d.ClearFirst = "check_passed"
	}
	return d
}
