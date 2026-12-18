package store

import (
	"context"
	"fmt"
)

// waitingOnSinceColumn holds when the row's waiting_on decision last took its
// current value (docs/behavior/pg-desk/store-schema.md, the interpretation
// table). WriteInterpretation sets it: it keeps the stored value while
// approvals.waiting_on is unchanged and takes the new row's as_of when the
// value changes or the row is new. It is persisted, never derived from the
// last evaluation, so a restart does not move it.
const waitingOnSinceColumn = "waiting_on_since"

// ensureInterpretationWaitingOnSince adds interpretation.waiting_on_since when
// absent. Like ensureInterpretationCIState it is an additive step run from
// Open, guarded by pragma table_info, idempotent, tolerant of a concurrent
// opener, and it NEVER touches user_version. A file with no interpretation
// table at all is left alone.
func ensureInterpretationWaitingOnSince(ctx context.Context, s *Store) error {
	have, err := s.tableColumns(ctx, "interpretation")
	if err != nil {
		return err
	}
	if len(have) == 0 || have[waitingOnSinceColumn] {
		return nil
	}
	if _, err := s.sql.ExecContext(ctx, `ALTER TABLE interpretation ADD COLUMN `+waitingOnSinceColumn+` TEXT`); err != nil {
		again, cerr := s.tableColumns(ctx, "interpretation")
		if cerr != nil || !again[waitingOnSinceColumn] {
			return fmt.Errorf("add interpretation.%s: %w", waitingOnSinceColumn, err)
		}
	}
	return nil
}

// reasonReviewRequested is the stored waiting-on reason for a review request
// naming the operator (interpret.ReasonReviewRequested).
const reasonReviewRequested = "review-requested"

// waitingOnSinceFor decides the value the writer stores. An empty waiting_on
// (a row not yet interpreted) has no since. While the reason is
// review-requested and the connector reported when the operator was asked,
// that request time is the value, so a PR first observed late reads from the
// request and a re-request restarts the wait. Otherwise it is the old row's
// value while waiting_on is unchanged and the old value is known, else asOf.
func waitingOnSinceFor(hadOld bool, oldWaitingOn, oldSince, newWaitingOn, asOf, newReason, requestedAt string) string {
	if newWaitingOn == "" {
		return ""
	}
	if newReason == reasonReviewRequested && requestedAt != "" {
		return requestedAt
	}
	if hadOld && oldWaitingOn == newWaitingOn && oldSince != "" {
		return oldSince
	}
	return asOf
}
