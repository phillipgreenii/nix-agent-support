package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/phillipgreenii/ccpool/internal/clock"
	"github.com/phillipgreenii/ccpool/internal/eventlog"
)

// A Transition must be recorded to the wired event log, using the store's
// injected clock so the timestamp is deterministic under the fake clock.
func TestTransition_logsToEventLog(t *testing.T) {
	ctx := context.Background()
	events := filepath.Join(t.TempDir(), "events.jsonl")
	el, err := eventlog.Open(events)
	if err != nil {
		t.Fatalf("eventlog.Open: %v", err)
	}
	// Fixed clock at Unix 1000 (UTC) so the logged ts is predictable.
	st, err := Open(":memory:", &clock.Fake{T: time.Unix(1000, 0).UTC()}, WithEventLog(el))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	mustInsert(t, st, "a", "csid-a") // Starting, generation 1
	if _, err := st.Transition(ctx, "a", Ready, "csid-a", "/p/a.jsonl"); err != nil {
		t.Fatalf("Transition: %v", err)
	}

	evs, err := eventlog.Read(events)
	if err != nil {
		t.Fatalf("eventlog.Read: %v", err)
	}
	if len(evs) != 1 {
		t.Fatalf("logged %d events, want 1: %+v", len(evs), evs)
	}
	e := evs[0]
	if e.Kind != "transition" || e.Name != "a" ||
		e.From != string(Starting) || e.To != string(Ready) ||
		e.UUID != "csid-a" || e.LineRef != "/p/a.jsonl" {
		t.Errorf("logged event = %+v", e)
	}
	if e.Ts != time.Unix(1000, 0).UTC().Format(time.RFC3339Nano) {
		t.Errorf("logged ts = %q, want store clock's now", e.Ts)
	}
}

// With no event log wired, Transition still succeeds (nil-safe optional).
func TestTransition_noEventLog_isNoOp(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	mustInsert(t, st, "a", "csid-a")
	if _, err := st.Transition(ctx, "a", Ready, "csid-a", ""); err != nil {
		t.Fatalf("Transition without event log: %v", err)
	}
}

// An errored transition stores its reason on the row and carries it on the
// event; the next transition clears the row's reason.
func TestTransitionWithError_storesAndLogsReason(t *testing.T) {
	ctx := context.Background()
	events := filepath.Join(t.TempDir(), "events.jsonl")
	el, err := eventlog.Open(events)
	if err != nil {
		t.Fatalf("eventlog.Open: %v", err)
	}
	st, err := Open(":memory:", &clock.Fake{T: time.Unix(1000, 0).UTC()}, WithEventLog(el))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mustInsert(t, st, "a", "csid-a")

	const why = "authentication_failed: Login reached its time limit"
	if _, err := st.TransitionWithError(ctx, "a", Errored, "csid-a", "/p/a.jsonl", why); err != nil {
		t.Fatalf("TransitionWithError: %v", err)
	}
	row, _, _ := st.GetByExternalID(ctx, "a")
	if row.State != Errored || row.ErrorReason != why {
		t.Errorf("row = %+v, want errored with reason %q", row, why)
	}
	evs, _ := eventlog.Read(events)
	if len(evs) != 1 || evs[0].Error != why {
		t.Errorf("events = %+v, want one carrying error %q", evs, why)
	}

	if _, err := st.Transition(ctx, "a", Working, "", ""); err != nil {
		t.Fatal(err)
	}
	row, _, _ = st.GetByExternalID(ctx, "a")
	if row.ErrorReason != "" {
		t.Errorf("reason %q survived the next transition", row.ErrorReason)
	}
}
