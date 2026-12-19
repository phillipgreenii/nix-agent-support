//go:build integration

package dtest

import (
	"context"
	"testing"

	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
)

// NewRealBDWithRequestType is the setup of the handler's real-bd integration
// tests of the code-written stops: the private embedded store of newRealBDStore
// with the support-request issue type registered in that store's own config, so
// a stop files a request instead of taking degraded mode. The registration
// writes only the throwaway store; nothing shared is touched.
func NewRealBDWithRequestType(t *testing.T, actor string) (context.Context, *beads.CLIRunner) {
	t.Helper()
	ctx, r := newRealBDStore(t, actor)
	if out, err := r.Run(ctx, "config", "set", "types.custom", beads.RequestType); err != nil {
		t.Fatalf("register the %s type: %v\n%s", beads.RequestType, err, out)
	}
	return ctx, r
}
