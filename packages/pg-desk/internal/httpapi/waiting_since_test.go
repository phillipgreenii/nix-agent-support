package httpapi

import (
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// A dashboard row carries waiting_on_since when the stored row has one and
// omits it otherwise.
func TestBuildRow_WaitingOnSince(t *testing.T) {
	base := store.Interpretation{Repo: "r", EntityType: "pr", EntityID: "1", AsOf: "2026-12-01T12:00:00Z"}

	with := base
	with.WaitingOnSince = "2026-12-01T10:00:00Z"
	if got := buildRow(with)["waiting_on_since"]; got != "2026-12-01T10:00:00Z" {
		t.Fatalf("waiting_on_since = %v, want the stored time", got)
	}
	if _, ok := buildRow(base)["waiting_on_since"]; ok {
		t.Fatal("waiting_on_since present for a row with none")
	}
}
