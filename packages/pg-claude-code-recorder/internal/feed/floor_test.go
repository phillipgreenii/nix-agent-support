package feed

import (
	"context"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/clock"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/testkit"
)

// A floor read that fails (the request ended) is an error, not a zero floor.
func TestFloorReturnsReadError(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC))
	k := testkit.NewWithClock(t, clk)
	e := &Engine{Q: k.Engine, Store: k.Store, Clock: clk, Obs: k.Obs}
	dbtx, err := k.Engine.DB.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dbtx.Rollback() }()
	if _, err := e.floor(store.BindCtx(context.Background(), dbtx)); err != nil {
		t.Fatalf("live read: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := e.floor(store.BindCtx(ctx, dbtx)); err == nil {
		t.Fatal("floor through a cancelled context returned no error")
	}
}
