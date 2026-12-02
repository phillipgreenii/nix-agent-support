package changesource

import (
	"context"
	"errors"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/ledger"
)

// TestLedgerSourceIsFrozen pins the freeze: a feed-only call on the ledger
// Strategy returns the explicit "unsupported by this backend" error through
// the interface, and the ledger Strategy never answers it.
func TestLedgerSourceIsFrozen(t *testing.T) {
	var src ChangeSource = &LedgerSource{Key: ledger.Ref{Type: "pr", Backend: "b", Query: "q"}, Ledger: ledger.NewEmpty()}
	if src.Kind() != KindLedger {
		t.Fatalf("Kind = %q, want %q", src.Kind(), KindLedger)
	}
	resp, err := src.AckThrough(context.Background(), "consumer", "q", 7)
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("AckThrough error = %v, want ErrUnsupported", err)
	}
	if resp != nil {
		t.Fatalf("AckThrough response = %+v, want nil", resp)
	}
}

// TestLedgerSourceCommitAdvancesAndPersists checks the ledger Strategy's one
// real job: Commit moves the consumer's cursor on the saved file.
func TestLedgerSourceCommitAdvancesAndPersists(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	key := ledger.Ref{Type: "pr", Backend: "b", Query: "q"}
	l := ledger.NewEmpty()
	l.Version = 3
	if err := ledger.Save(key, l); err != nil {
		t.Fatal(err)
	}
	src := &LedgerSource{Key: key, Ledger: l}
	if err := src.Commit(context.Background(), "consumer"); err != nil {
		t.Fatal(err)
	}
	got, err := ledger.Load(key)
	if err != nil {
		t.Fatal(err)
	}
	if got.Consumers["consumer"].Cursor != 3 {
		t.Fatalf("cursor = %d, want 3", got.Consumers["consumer"].Cursor)
	}
}
