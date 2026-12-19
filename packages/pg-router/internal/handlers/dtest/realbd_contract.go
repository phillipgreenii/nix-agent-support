//go:build contract

package dtest

import (
	"context"
	"testing"

	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
)

// NewRealBD is the setup of the repo's real-bd contract suites (global rule
// V-3): a fresh private embedded bd store per test (see newRealBDStore), behind
// the `contract` tag like the suites themselves. The store registers no custom
// type, so a stop in these suites takes the support-request degraded mode.
func NewRealBD(t *testing.T, actor string) (context.Context, *beads.CLIRunner) {
	t.Helper()
	return newRealBDStore(t, actor)
}
