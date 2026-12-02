package main

import (
	"context"
	"testing"

	"github.com/phillipgreenii/x/exitcode"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/changesource"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/ledger"
)

// TestUnsupportedFeedCallOnLedgerStrategyExitsUnsupported covers the freeze
// end to end at the umbrella: a feed-only call on the ledger Strategy fails
// with the explicit unsupported error, and the umbrella maps it to the shared
// exitcode.Unsupported (never a literal).
func TestUnsupportedFeedCallOnLedgerStrategyExitsUnsupported(t *testing.T) {
	var src changesource.ChangeSource = &changesource.LedgerSource{
		Key:    ledger.Ref{Type: "pr", Backend: "b", Query: "q"},
		Ledger: ledger.NewEmpty(),
	}
	_, err := src.AckThrough(context.Background(), "consumer", "q", 1)
	if err == nil {
		t.Fatal("AckThrough on the ledger Strategy succeeded, want an unsupported error")
	}
	if got := TargetedExitCode(err); got != exitcode.Unsupported {
		t.Fatalf("TargetedExitCode = %d, want exitcode.Unsupported (%d)", got, exitcode.Unsupported)
	}
}
