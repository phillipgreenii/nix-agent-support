// Package router declares the router capability's provider interface: a
// small, capability-scoped Go interface (never named after a backend or a
// system, INV-CAP-1) that a Tier-2 router backend implements. The capability
// is read-only: it reports a work router's dispatch history and a per-role
// summary of it, and no method that changes the router may be added.
package router

import (
	"context"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
)

// Filter narrows the dispatch records read. Zero fields select everything.
// Since and Until are passed to the backend as the caller wrote them (a
// duration back from now, or an RFC3339 instant); the backend's router
// interprets them.
type Filter struct {
	Roles        []string
	Since, Until string
	// Outcome is "", "ok", "retried" or "failed".
	Outcome string
}

// Provider is the router capability's provider interface.
type Provider interface {
	// Dispatches returns the dispatch records matching f, oldest first.
	Dispatches(ctx context.Context, f Filter) (*schema.RouterDispatchesResult, error)
	// Summary returns the per-role counts of the records matching f.
	Summary(ctx context.Context, f Filter) (*schema.RouterSummaryResult, error)
}
