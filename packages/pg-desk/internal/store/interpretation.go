package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
)

// Interpretation is one row of the interpretation table: ownership,
// enrichment, urgency, category, dispositions, approvals, gate state, match
// reasons, panel, ready-to-promote and degraded for a single
// (repo, entity_type, entity_id), per the design doc's section 7.6.
type Interpretation struct {
	Repo       string
	EntityType string
	EntityID   string

	Ownership      string
	Enrichment     string // JSON
	Urgency        string // JSON
	Category       string
	Dispositions   string // JSON
	Approvals      string // JSON
	GateState      string
	MatchReasons   string // JSON
	Panel          string
	ReadyToPromote bool
	Degraded       bool
	AsOf           string // RFC3339 timestamp

	// InterpVersion is the stamp the row was written under (the interp_version
	// column). Readers fill it; "" means NULL, a row written before stamping
	// (or read from a store that does not have the column yet). It is never
	// written from this field: the writer stamps with the handle's stamp
	// (SetInterpStamp).
	InterpVersion string

	// CIState is the CI rollup state stored with the row (the ci_state
	// column). The writers store it ("" as NULL) and stamp ci_state_as_of
	// with AsOf; the readers fill it only while ci_state_as_of equals the
	// row's as_of, so "" means none, stale (the row was rewritten by a binary
	// that does not write the state), or a store without the columns.
	CIState string

	// WaitingOnSince is when approvals.waiting_on last took its current value
	// (the waiting_on_since column, RFC3339); "" is NULL: a row written before
	// the column existed or not yet interpreted, or a store without the
	// column. The seeding writer stores it as given; WriteInterpretation
	// computes it and ignores this field.
	WaitingOnSince string

	// ReviewRequestedAt is an input to WaitingOnSince, never stored: the time
	// (RFC3339) the operator's own login was last asked to review. The writer
	// uses it in place of as_of when the row's waiting-on reason is
	// review-requested; "" means no such time is known.
	ReviewRequestedAt string
}

// interpretationSelectList is the column list the readers select. It is
// guarded for the added columns: a store that has not had interp_version or
// the CI state columns added yet (a read-only or raw open that ran before any
// Open of the new binary) gets NULL in that position, so the readers work and
// the row reads as unstamped and without a CI state. The CI state is selected
// only while its as-of time equals the row's as_of (the as-of check lives
// here, in SQL).
func interpretationSelectList(cols interpColumns) string {
	stamp := "interp_version"
	if !cols.stamp {
		stamp = "NULL"
	}
	ciState := "CASE WHEN " + ciStateAsOfColumn + " = as_of THEN " + ciStateColumn + " END"
	if !cols.ciState {
		ciState = "NULL"
	}
	since := waitingOnSinceColumn
	if !cols.waitingSince {
		since = "NULL"
	}
	return `repo, entity_type, entity_id, ownership, enrichment, urgency, category,
		        dispositions, approvals, gate_state, match_reasons, panel,
		        ready_to_promote, degraded, as_of, ` + stamp + `, ` + ciState + `, ` + since
}

// selectListFor decides the guard from the table's current shape, before any
// query is issued (never while a result set is open).
func (s *Store) selectListFor(ctx context.Context) (string, error) {
	cols, err := s.interpretationColumns(ctx)
	if err != nil {
		return "", err
	}
	return interpretationSelectList(cols), nil
}

// UpsertInterpretation inserts or replaces the interpretation row keyed by
// (Repo, EntityType, EntityID). It is the seeding writer of tests (production
// code writes through WriteInterpretation) and runs one statement.
//
// It writes the handle's stamp (SetInterpStamp) into interp_version: a handle
// with no stamp writes NULL. On a store whose table has no interp_version
// column (a raw open that never ran the ensure step) the stamp is not written,
// and likewise the CI state on a store without its columns.
func (s *Store) UpsertInterpretation(ctx context.Context, i Interpretation) error {
	cols, err := s.interpretationColumns(ctx)
	if err == nil {
		err = upsertInterpretationNew(s.sql, i, cols, s.InterpStamp())
	}
	if err != nil {
		return fmt.Errorf("store: upsert interpretation (%s,%s,%s): %w", i.Repo, i.EntityType, i.EntityID, err)
	}
	return nil
}

// ListInterpretations returns every interpretation row, ordered by
// (repo, entity_type, entity_id) for a deterministic result — this
// docket's packet 7 (serve) routes rows into a fixed set of panel arrays
// and needs a stable order across calls, not incidental SQLite scan order.
func (s *Store) ListInterpretations(ctx context.Context) ([]Interpretation, error) {
	cols, err := s.selectListFor(ctx)
	if err != nil {
		return nil, fmt.Errorf("store: list interpretations: %w", err)
	}
	rows, err := s.sql.QueryContext(
		ctx,
		`SELECT `+cols+`
		 FROM interpretation ORDER BY repo, entity_type, entity_id`,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list interpretations: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Interpretation
	for rows.Next() {
		var interp Interpretation
		var stamp, ciState, since sql.NullString
		if err := rows.Scan(&interp.Repo, &interp.EntityType, &interp.EntityID, &interp.Ownership,
			&interp.Enrichment, &interp.Urgency, &interp.Category, &interp.Dispositions, &interp.Approvals,
			&interp.GateState, &interp.MatchReasons, &interp.Panel, &interp.ReadyToPromote, &interp.Degraded,
			&interp.AsOf, &stamp, &ciState, &since); err != nil {
			return nil, fmt.Errorf("store: scan interpretation row: %w", err)
		}
		interp.InterpVersion = stamp.String
		interp.CIState = ciState.String
		interp.WaitingOnSince = since.String
		out = append(out, interp)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list interpretations: %w", err)
	}
	return out, nil
}

// HasAnyInterpretation reports whether the interpretation table holds at
// least one row. This is the 503-until-first-interpretation gate this
// docket's packet 7 (serve) applies to every route (Binding decisions:
// "503 for every route until the interpretation table has ≥1 row").
func (s *Store) HasAnyInterpretation(ctx context.Context) (bool, error) {
	var exists int
	if err := s.sql.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM interpretation LIMIT 1)`).Scan(&exists); err != nil {
		return false, fmt.Errorf("store: has any interpretation: %w", err)
	}
	return exists != 0, nil
}

// GetInterpretation returns the interpretation row for
// (repo, entityType, entityID), or found=false if no such row exists.
func (s *Store) GetInterpretation(ctx context.Context, repo, entityType, entityID string) (interp Interpretation, found bool, err error) {
	cols, err := s.selectListFor(ctx)
	if err != nil {
		return Interpretation{}, false, fmt.Errorf("store: get interpretation (%s,%s,%s): %w", repo, entityType, entityID, err)
	}
	var stamp, ciState, since sql.NullString
	row := s.sql.QueryRowContext(
		ctx,
		`SELECT `+cols+`
		 FROM interpretation WHERE repo = ? AND entity_type = ? AND entity_id = ?`,
		repo, entityType, entityID,
	)
	if err := row.Scan(&interp.Repo, &interp.EntityType, &interp.EntityID, &interp.Ownership,
		&interp.Enrichment, &interp.Urgency, &interp.Category, &interp.Dispositions, &interp.Approvals,
		&interp.GateState, &interp.MatchReasons, &interp.Panel, &interp.ReadyToPromote, &interp.Degraded,
		&interp.AsOf, &stamp, &ciState, &since); err != nil {
		if err == sql.ErrNoRows {
			return Interpretation{}, false, nil
		}
		return Interpretation{}, false, fmt.Errorf("store: get interpretation (%s,%s,%s): %w", repo, entityType, entityID, err)
	}
	interp.InterpVersion = stamp.String
	interp.CIState = ciState.String
	interp.WaitingOnSince = since.String
	return interp, true, nil
}

// execer is the Exec half of *sql.DB and *sql.Tx.
type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

// upsertInterpretationNew is the ONE statement that writes an interpretation
// row. WriteInterpretation runs it inside its transaction; UpsertInterpretation
// (the seeding writer of tests, not called from production code) runs it on
// the handle.
// stamp is written into interp_version (NULL when empty) when cols.stamp, i.e.
// when the table has the column. When cols.ciState, i.CIState is written into
// ci_state (NULL when empty) and i.AsOf into ci_state_as_of, the as-of time
// the readers compare against.
func upsertInterpretationNew(ex execer, i Interpretation, cols interpColumns, stamp string) error {
	addedCols, addedVals, addedSet := "", "", ""
	var addedArgs []any
	if cols.stamp {
		addedCols, addedVals, addedSet = ", interp_version", ", ?", ", interp_version = excluded.interp_version"
		addedArgs = []any{nullableString(stamp)}
	}
	if cols.ciState {
		addedCols += ", " + ciStateColumn + ", " + ciStateAsOfColumn
		addedVals += ", ?, ?"
		addedSet += ", " + ciStateColumn + " = excluded." + ciStateColumn +
			", " + ciStateAsOfColumn + " = excluded." + ciStateAsOfColumn
		addedArgs = append(addedArgs, nullableString(i.CIState), i.AsOf)
	}
	if cols.waitingSince {
		addedCols += ", " + waitingOnSinceColumn
		addedVals += ", ?"
		addedSet += ", " + waitingOnSinceColumn + " = excluded." + waitingOnSinceColumn
		addedArgs = append(addedArgs, nullableString(i.WaitingOnSince))
	}
	_, err := ex.Exec(
		`INSERT INTO interpretation (
		   repo, entity_type, entity_id, ownership, enrichment, urgency, category,
		   dispositions, approvals, gate_state, match_reasons, panel,
		   ready_to_promote, degraded, as_of`+addedCols+`
		 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?`+addedVals+`)
		 ON CONFLICT (repo, entity_type, entity_id) DO UPDATE SET
		   ownership = excluded.ownership,
		   enrichment = excluded.enrichment,
		   urgency = excluded.urgency,
		   category = excluded.category,
		   dispositions = excluded.dispositions,
		   approvals = excluded.approvals,
		   gate_state = excluded.gate_state,
		   match_reasons = excluded.match_reasons,
		   panel = excluded.panel,
		   ready_to_promote = excluded.ready_to_promote,
		   degraded = excluded.degraded,
		   as_of = excluded.as_of`+addedSet,
		append([]any{
			i.Repo, i.EntityType, i.EntityID, i.Ownership, i.Enrichment, i.Urgency, i.Category,
			i.Dispositions, i.Approvals, i.GateState, i.MatchReasons, i.Panel,
			i.ReadyToPromote, i.Degraded, i.AsOf,
		}, addedArgs...)...,
	)
	return err
}

// Decision is the part of an interpretation an operator reads: who owes the
// next step, the panel the entity belongs in, and the reason.
type Decision struct {
	WaitingOn string
	Panel     string
	Reason    string
}

// Decision reads the decision out of the row's approvals blob and panel. A
// malformed blob reads as no decision.
func (i Interpretation) Decision() Decision {
	var a struct {
		WaitingOn string `json:"waiting_on"`
		Reason    string `json:"reason"`
	}
	_ = json.Unmarshal([]byte(i.Approvals), &a)
	return Decision{WaitingOn: a.WaitingOn, Panel: i.Panel, Reason: a.Reason}
}

// DecisionPairChanged reports whether the pair a change record is about
// (waiting_on, panel) differs between two rows.
func DecisionPairChanged(old, new Interpretation) bool {
	o, n := old.Decision(), new.Decision()
	return o.WaitingOn != n.WaitingOn || o.Panel != n.Panel
}
