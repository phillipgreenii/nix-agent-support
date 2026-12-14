package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// These tests cover the CI rollup state stored with each interpretation
// (store-schema.md, the interpretation table): the writer stores ci_state and
// stamps ci_state_as_of with the row's as_of, the readers trust the state only
// while the two agree, and Open adds both columns to an older store.

const ciAsOf = "2026-09-16T00:00:00Z"

func ciRow(state string) Interpretation {
	r := wRow("1", "author", "theirs")
	r.AsOf = ciAsOf
	r.CIState = state
	return r
}

// ciReadBoth returns the CI state of row "1" through both readers.
func ciReadBoth(t *testing.T, s *Store) (get, list string) {
	t.Helper()
	get = wGet(t, s, "1").CIState
	rows, err := s.ListInterpretations(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("ListInterpretations returned %d rows, want 1", len(rows))
	}
	return get, rows[0].CIState
}

func ciRawColumns(t *testing.T, s *Store) (state, asOf sql.NullString) {
	t.Helper()
	if err := s.sql.QueryRowContext(
		context.Background(),
		`SELECT ci_state, ci_state_as_of FROM interpretation WHERE repo = ? AND entity_type = 'pr' AND entity_id = '1'`, wRepo,
	).Scan(&state, &asOf); err != nil {
		t.Fatal(err)
	}
	return state, asOf
}

func writeCIRow(t *testing.T, s *Store, row Interpretation) {
	t.Helper()
	res, err := s.WriteInterpretation(context.Background(), row, InterpretationWriteOptions{ExpectedHash: "h1"})
	if err != nil || !res.Written {
		t.Fatalf("WriteInterpretation = %+v, %v", res, err)
	}
}

func TestInterpretationCIState_RoundTrip(t *testing.T) {
	t.Run("a state is stored and read back by both readers", func(t *testing.T) {
		s := wStore(t, false)
		writeCIRow(t, s, ciRow("failure"))
		if get, list := ciReadBoth(t, s); get != "failure" || list != "failure" {
			t.Fatalf("CIState get=%q list=%q, want failure from both", get, list)
		}
		state, asOf := ciRawColumns(t, s)
		if state.String != "failure" || asOf.String != ciAsOf {
			t.Fatalf("stored ci_state=%v ci_state_as_of=%v, want failure at %s", state, asOf, ciAsOf)
		}
	})
	t.Run("an empty state stores NULL and reads empty", func(t *testing.T) {
		s := wStore(t, false)
		writeCIRow(t, s, ciRow(""))
		if get, list := ciReadBoth(t, s); get != "" || list != "" {
			t.Fatalf("CIState get=%q list=%q, want empty from both", get, list)
		}
		if state, _ := ciRawColumns(t, s); state.Valid {
			t.Fatalf("stored ci_state = %q, want NULL", state.String)
		}
	})
	t.Run("the transaction writer stores it too", func(t *testing.T) {
		s := wStore(t, false)
		tx, err := s.sql.BeginTx(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.WriteInterpretationTx(context.Background(), tx, ciRow("success"), InterpretationWriteOptions{ExpectedHash: "h1"}); err != nil {
			_ = tx.Rollback()
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		if get, list := ciReadBoth(t, s); get != "success" || list != "success" {
			t.Fatalf("CIState get=%q list=%q, want success from both", get, list)
		}
	})
	t.Run("a rewrite replaces the state", func(t *testing.T) {
		s := wStore(t, false)
		writeCIRow(t, s, ciRow("failure"))
		writeCIRow(t, s, ciRow(""))
		if get, list := ciReadBoth(t, s); get != "" || list != "" {
			t.Fatalf("CIState get=%q list=%q, want empty after a rewrite with no state", get, list)
		}
	})
}

// An older binary's named-column upsert rewrites as_of and the other columns
// but leaves ci_state and ci_state_as_of alone: the stale state is not trusted.
func TestInterpretationCIState_StaleWhenAsOfMoved(t *testing.T) {
	s := wStore(t, false)
	writeCIRow(t, s, ciRow("failure"))
	s.ExecForTest(t, `UPDATE interpretation SET as_of = ?, panel = 'mine', approvals = '{"waiting_on":"me"}'
		WHERE repo = ? AND entity_type = 'pr' AND entity_id = '1'`, "2026-09-17T00:00:00Z", wRepo)
	if get, list := ciReadBoth(t, s); get != "" || list != "" {
		t.Fatalf("CIState get=%q list=%q, want empty once as_of moved past ci_state_as_of", get, list)
	}
	if state, _ := ciRawColumns(t, s); state.String != "failure" {
		t.Fatalf("raw ci_state = %v; the fixture must leave it untouched", state)
	}
}

func hasCIStateColumns(t *testing.T, s *Store) (state, asOf bool) {
	t.Helper()
	cols, err := s.tableColumns(context.Background(), "interpretation")
	if err != nil {
		t.Fatal(err)
	}
	return cols["ci_state"], cols["ci_state_as_of"]
}

func dropCIStateColumns(t *testing.T, s *Store) {
	t.Helper()
	s.ExecForTest(t, `ALTER TABLE interpretation DROP COLUMN ci_state`)
	s.ExecForTest(t, `ALTER TABLE interpretation DROP COLUMN ci_state_as_of`)
	if a, b := hasCIStateColumns(t, s); a || b {
		t.Fatal("columns still present after drop")
	}
}

func TestEnsureInterpretationCIState_AddsColumnsToOldStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.SeedEntityForTest(t, wEntity("1", "h1"))
	s.SeedInterpretationForTest(t, ciRow("failure"))
	dropCIStateColumns(t, s)
	before := userVersion(t, s)

	// A store without the columns still reads (as no state) and writes.
	if get, list := ciReadBoth(t, s); get != "" || list != "" {
		t.Fatalf("CIState on a store without the columns get=%q list=%q, want empty", get, list)
	}
	writeCIRow(t, s, ciRow("failure"))
	if get, _ := ciReadBoth(t, s); get != "" {
		t.Fatalf("CIState = %q on a store without the columns, want empty", get)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s2.Close() }()
	if a, b := hasCIStateColumns(t, s2); !a || !b {
		t.Fatalf("Open did not add the columns: ci_state=%v ci_state_as_of=%v", a, b)
	}
	if got := userVersion(t, s2); got != before {
		t.Fatalf("user_version = %d, want %d: the ensure step must not touch it", got, before)
	}
	if get, list := ciReadBoth(t, s2); get != "" || list != "" {
		t.Fatalf("old row CIState get=%q list=%q, want empty", get, list)
	}
}

func TestEnsureInterpretationCIState_Branches(t *testing.T) {
	t.Run("idempotent on a current store", func(t *testing.T) {
		s := OpenForTest(t)
		if err := ensureInterpretationCIState(context.Background(), s); err != nil {
			t.Fatal(err)
		}
		if a, b := hasCIStateColumns(t, s); !a || !b {
			t.Fatal("columns missing")
		}
	})
	t.Run("no interpretation table is left alone", func(t *testing.T) {
		s, err := OpenRaw(filepath.Join(t.TempDir(), "raw.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		if err := ensureInterpretationCIState(context.Background(), s); err != nil {
			t.Fatal(err)
		}
		cols, err := s.tableColumns(context.Background(), "interpretation")
		if err != nil || len(cols) != 0 {
			t.Fatalf("cols=%v err=%v, want no table", cols, err)
		}
	})
	t.Run("one column missing gets added", func(t *testing.T) {
		s := OpenForTest(t)
		s.ExecForTest(t, `ALTER TABLE interpretation DROP COLUMN ci_state_as_of`)
		if err := ensureInterpretationCIState(context.Background(), s); err != nil {
			t.Fatal(err)
		}
		if a, b := hasCIStateColumns(t, s); !a || !b {
			t.Fatalf("ci_state=%v ci_state_as_of=%v, want both", a, b)
		}
	})
	t.Run("a failed ALTER with the column still absent is an error", func(t *testing.T) {
		s := OpenForTest(t)
		dropCIStateColumns(t, s)
		ro, err := OpenReadOnly(s.Path())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ro.Close() }()
		if err := ensureInterpretationCIState(context.Background(), ro); err == nil {
			t.Fatal("err = nil, want the add-column error")
		}
	})
	t.Run("a concurrent opener that added the columns first is success", func(t *testing.T) {
		s := OpenForTest(t)
		dropCIStateColumns(t, s)
		ro, err := OpenReadOnly(s.Path())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ro.Close() }()
		calls := 0
		ro.faultTableColumns = func(string) error {
			calls++
			if calls == 2 { // the ALTER failed (read-only); a peer has added both since
				s.ExecForTest(t, `ALTER TABLE interpretation ADD COLUMN ci_state TEXT`)
				s.ExecForTest(t, `ALTER TABLE interpretation ADD COLUMN ci_state_as_of TEXT`)
			}
			return nil
		}
		if err := ensureInterpretationCIState(context.Background(), ro); err != nil {
			t.Fatalf("err = %v, want success once the columns are present", err)
		}
	})
}
