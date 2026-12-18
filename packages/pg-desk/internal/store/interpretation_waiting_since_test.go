package store

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
)

// These tests cover waiting_on_since (store-schema.md, the interpretation
// table): the one writer keeps it while waiting_on is unchanged, moves it to
// the new as_of when waiting_on changes, and it survives a reopen.

func wsRow(waitingOn, asOf string) Interpretation {
	r := wRow("1", waitingOn, "mine")
	r.AsOf = asOf
	return r
}

func wsWrite(t *testing.T, s *Store, row Interpretation) {
	t.Helper()
	res, err := s.WriteInterpretation(context.Background(), row, InterpretationWriteOptions{ExpectedHash: "h1"})
	if err != nil || !res.Written {
		t.Fatalf("WriteInterpretation = %+v, %v", res, err)
	}
}

func TestWaitingOnSince_Transitions(t *testing.T) {
	const t1, t2, t3 = "2026-12-01T10:00:00Z", "2026-12-01T11:00:00Z", "2026-12-01T12:00:00Z"
	s := wStore(t, false)

	wsWrite(t, s, wsRow("me", t1))
	if got := wGet(t, s, "1").WaitingOnSince; got != t1 {
		t.Fatalf("new row since = %q, want %q", got, t1)
	}

	wsWrite(t, s, wsRow("me", t2)) // same waiting_on, later as_of
	if got := wGet(t, s, "1").WaitingOnSince; got != t1 {
		t.Fatalf("unchanged waiting_on since = %q, want %q kept", got, t1)
	}

	wsWrite(t, s, wsRow("others", t3))
	if got := wGet(t, s, "1").WaitingOnSince; got != t3 {
		t.Fatalf("changed waiting_on since = %q, want %q", got, t3)
	}
}

func TestWaitingOnSince_NullOldValueTakesAsOf(t *testing.T) {
	const t1 = "2026-12-01T10:00:00Z"
	s := wStore(t, true) // seeded row has no waiting_on_since (NULL)
	if got := wGet(t, s, "1").WaitingOnSince; got != "" {
		t.Fatalf("seeded since = %q, want empty", got)
	}
	wsWrite(t, s, wsRow("me", t1)) // waiting_on unchanged ("me"), old since NULL
	if got := wGet(t, s, "1").WaitingOnSince; got != t1 {
		t.Fatalf("since = %q, want %q", got, t1)
	}
}

func TestWaitingOnSince_EmptyWaitingOnHasNoSince(t *testing.T) {
	s := wStore(t, false)
	r := wsRow("", "2026-12-01T10:00:00Z")
	r.Approvals = "{}"
	wsWrite(t, s, r)
	if got := wGet(t, s, "1").WaitingOnSince; got != "" {
		t.Fatalf("since = %q, want empty", got)
	}
}

func TestWaitingOnSince_ListAndRestart(t *testing.T) {
	const t1, t2 = "2026-12-01T10:00:00Z", "2026-12-01T11:00:00Z"
	path := filepath.Join(t.TempDir(), "desk.db")
	s := openFileStoreForWaiting(t, path)
	wsWrite(t, s, wsRow("me", t1))
	_ = s.Close()

	s2 := openFileStoreForWaiting(t, path)
	rows, err := s2.ListInterpretations(context.Background())
	if err != nil || len(rows) != 1 || rows[0].WaitingOnSince != t1 {
		t.Fatalf("after reopen: rows=%+v err=%v, want one row with since %q", rows, err, t1)
	}
	wsWrite(t, s2, wsRow("me", t2))
	if got := wGet(t, s2, "1").WaitingOnSince; got != t1 {
		t.Fatalf("since after restart and same waiting_on = %q, want %q", got, t1)
	}
}

func TestWaitingOnSince_ColumnAddedToOlderStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "desk.db")
	s := openFileStoreForWaiting(t, path)
	s.ExecForTest(t, `ALTER TABLE interpretation DROP COLUMN waiting_on_since`)
	_ = s.Close()
	s2 := openFileStoreForWaiting(t, path)
	have, err := s2.tableColumns(context.Background(), "interpretation")
	if err != nil || !have[waitingOnSinceColumn] {
		t.Fatalf("columns after reopen = %v, err %v, want waiting_on_since added", have, err)
	}
}

// A waiting_on transition appends ONE record that names waiting_on_changed with
// the previous and new values; a panel-only change carries neither.
func TestWaitingOnChanged_RecordCarriesPreviousAndNew(t *testing.T) {
	s := wStore(t, true) // seeded: waiting_on "me", panel "mine"
	opts := InterpretationWriteOptions{ExpectedHash: "h1", RecordChange: true, At: "2026-12-01T10:00:00Z", Origin: "test"}

	if res, err := s.WriteInterpretation(context.Background(), wRow("1", "others", "mine"), opts); err != nil || !res.Recorded {
		t.Fatalf("write = %+v, %v", res, err)
	}
	if res, err := s.WriteInterpretation(context.Background(), wRow("1", "others", "theirs"), opts); err != nil || !res.Recorded {
		t.Fatalf("panel-only write = %+v, %v", res, err)
	}

	recs := wChanges(t, s, "pr")
	if len(recs) != 2 {
		t.Fatalf("records = %+v, want 2", recs)
	}
	want := []string{ChangeKindInterpretationChanged, ChangeKindWaitingOnChanged, "waiting_on_from:me", "waiting_on_to:others"}
	if !reflect.DeepEqual(recs[0].Kinds, want) || recs[0].At != "2026-12-01T10:00:00Z" {
		t.Fatalf("transition record = %+v, want kinds %v", recs[0], want)
	}
	if !reflect.DeepEqual(recs[1].Kinds, []string{ChangeKindInterpretationChanged}) {
		t.Fatalf("panel-only record kinds = %v, want only interpretation_changed", recs[1].Kinds)
	}
}

// openFileStoreForWaiting opens (creating on first use) a file store with the
// write stamp and the one pr entity (hash h1) the writes need.
func openFileStoreForWaiting(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	s.SetInterpStamp(wStamp)
	if _, found, err := s.GetEntity(context.Background(), wRepo, "pr", "1"); err != nil {
		t.Fatal(err)
	} else if !found {
		s.SeedEntityForTest(t, wEntity("1", "h1"))
	}
	return s
}

// The review-request event time (Interpretation.ReviewRequestedAt) replaces
// the as_of rule only while the stored reason is review-requested.

func wsReqRow(reason, asOf, requestedAt string) Interpretation {
	r := wsRow("me", asOf)
	r.Approvals = `{"waiting_on":"me","reason":"` + reason + `"}`
	r.ReviewRequestedAt = requestedAt
	return r
}

func TestWaitingOnSince_ReviewRequestTimeBeatsFirstObserved(t *testing.T) {
	const req, seen = "2026-11-01T09:00:00Z", "2026-12-01T10:00:00Z"
	s := wStore(t, false)
	wsWrite(t, s, wsReqRow("review-requested", seen, req))
	if got := wGet(t, s, "1").WaitingOnSince; got != req {
		t.Fatalf("since = %q, want request time %q", got, req)
	}
}

func TestWaitingOnSince_ReviewRequestTimeAbsentUsesAsOf(t *testing.T) {
	const seen = "2026-12-01T10:00:00Z"
	s := wStore(t, false)
	wsWrite(t, s, wsReqRow("review-requested", seen, ""))
	if got := wGet(t, s, "1").WaitingOnSince; got != seen {
		t.Fatalf("since = %q, want as_of %q", got, seen)
	}
}

func TestWaitingOnSince_ReviewRequestTimeIgnoredForOtherReasons(t *testing.T) {
	const req, seen = "2026-11-01T09:00:00Z", "2026-12-01T10:00:00Z"
	s := wStore(t, false)
	wsWrite(t, s, wsReqRow("stale-review", seen, req))
	if got := wGet(t, s, "1").WaitingOnSince; got != seen {
		t.Fatalf("since = %q, want as_of %q for a reason other than review-requested", got, seen)
	}
}

func TestWaitingOnSince_ReRequestRestartsTheWait(t *testing.T) {
	const req1, req2 = "2026-11-01T09:00:00Z", "2026-11-20T09:00:00Z"
	s := wStore(t, false)
	wsWrite(t, s, wsReqRow("review-requested", "2026-12-01T10:00:00Z", req1))
	wsWrite(t, s, wsReqRow("review-requested", "2026-12-01T11:00:00Z", req2))
	if got := wGet(t, s, "1").WaitingOnSince; got != req2 {
		t.Fatalf("since = %q, want re-request time %q", got, req2)
	}
}

func TestWaitingOnSince_ReviewRequestTimeRestartSafe(t *testing.T) {
	const req = "2026-11-01T09:00:00Z"
	path := filepath.Join(t.TempDir(), "desk.db")
	s := openFileStoreForWaiting(t, path)
	wsWrite(t, s, wsReqRow("review-requested", "2026-12-01T10:00:00Z", req))
	_ = s.Close()

	s2 := openFileStoreForWaiting(t, path)
	if got := wGet(t, s2, "1").WaitingOnSince; got != req {
		t.Fatalf("since after reopen = %q, want %q", got, req)
	}
	// A rewrite after the restart whose facts no longer carry the time keeps
	// the stored value while waiting_on is unchanged.
	wsWrite(t, s2, wsReqRow("review-requested", "2026-12-02T10:00:00Z", ""))
	if got := wGet(t, s2, "1").WaitingOnSince; got != req {
		t.Fatalf("since after rewrite without time = %q, want %q kept", got, req)
	}
}
