package store

import (
	"context"
	"database/sql"
	"fmt"
)

// The CI rollup state stored with each interpretation (docs/behavior/pg-desk/
// store-schema.md, the interpretation table; interpret.md, "CI rollup
// state"): ci_state holds the state and ci_state_as_of the as_of it was
// computed for. A reader trusts ci_state only while ci_state_as_of equals the
// row's as_of, so a row rewritten by an older binary (whose named-column
// upsert moves as_of and leaves both columns alone) reads as having no state.
const (
	ciStateColumn     = "ci_state"
	ciStateAsOfColumn = "ci_state_as_of"
)

// ensureInterpretationCIState adds interpretation.ci_state and
// interpretation.ci_state_as_of when either is absent. Like
// ensureInterpretationStamp it is an additive step run from Open, guarded by
// pragma table_info, idempotent, tolerant of a concurrent opener, and it
// NEVER touches user_version. A file with no interpretation table at all is
// left alone.
func ensureInterpretationCIState(ctx context.Context, s *Store) error {
	have, err := s.tableColumns(ctx, "interpretation")
	if err != nil {
		return err
	}
	if len(have) == 0 {
		return nil
	}
	for _, col := range []string{ciStateColumn, ciStateAsOfColumn} {
		if have[col] {
			continue
		}
		if _, err := s.sql.ExecContext(ctx, `ALTER TABLE interpretation ADD COLUMN `+col+` TEXT`); err != nil {
			// A second process may have added it between the check and the
			// ALTER; the column being present now is success.
			again, cerr := s.tableColumns(ctx, "interpretation")
			if cerr != nil || !again[col] {
				return fmt.Errorf("add interpretation.%s: %w", col, err)
			}
			have = again
		}
	}
	return nil
}

// interpColumns is which of the interpretation table's added columns exist:
// a store a read-only or raw open reached before any Open of the binary that
// adds them lacks them, and the readers and writers then leave them out.
type interpColumns struct {
	stamp   bool // interp_version
	ciState bool // ci_state and ci_state_as_of, both

	waitingSince bool // waiting_on_since
}

func interpColumnsFrom(have map[string]bool) interpColumns {
	return interpColumns{
		stamp:   have[interpStampColumn],
		ciState: have[ciStateColumn] && have[ciStateAsOfColumn],

		waitingSince: have[waitingOnSinceColumn],
	}
}

// interpretationColumns reads the table's current shape. Called before a
// query is issued, never while a result set is open.
func (s *Store) interpretationColumns(ctx context.Context) (interpColumns, error) {
	have, err := s.tableColumns(ctx, "interpretation")
	if err != nil {
		return interpColumns{}, err
	}
	return interpColumnsFrom(have), nil
}

// interpretationColumnsTx is interpretationColumns inside tx, for a writer
// that must not use the pool (which holds one connection).
func interpretationColumnsTx(ctx context.Context, tx *sql.Tx) (interpColumns, error) {
	rows, err := tx.QueryContext(ctx, `SELECT name FROM pragma_table_info('interpretation')`)
	if err != nil {
		return interpColumns{}, err
	}
	defer func() { _ = rows.Close() }()
	have := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return interpColumns{}, err
		}
		have[name] = true
	}
	if err := rows.Err(); err != nil {
		return interpColumns{}, err
	}
	return interpColumnsFrom(have), nil
}
