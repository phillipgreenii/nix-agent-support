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

// waitingOnSinceFor decides the value the writer stores: the old row's value
// while waiting_on is unchanged and the old value is known, else asOf. An
// empty waiting_on (a row not yet interpreted) has no since.
func waitingOnSinceFor(hadOld bool, oldWaitingOn, oldSince, newWaitingOn, asOf string) string {
	if newWaitingOn == "" {
		return ""
	}
	if hadOld && oldWaitingOn == newWaitingOn && oldSince != "" {
		return oldSince
	}
	return asOf
}
