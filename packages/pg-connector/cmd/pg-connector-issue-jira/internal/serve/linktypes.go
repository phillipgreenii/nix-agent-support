package serve

import (
	"context"
	"errors"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-issue-jira/internal/origin"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/connectord/governor"
)

// The cadence of the link-types refresh: one live read LinkTypesStartDelay
// after start (so it never competes with the reads a restart's first callers
// make inside the small request-rate cap) and then every LinkTypesInterval, or
// LinkTypesBackoff after a failed round.
const (
	LinkTypesStartDelay = time.Minute
	LinkTypesInterval   = 24 * time.Hour
	LinkTypesBackoff    = time.Hour
)

// The daemon log's change names for a refresh round.
const (
	changeLinkTypesRefreshed = "link_types_refreshed"
	changeLinkTypesFailed    = "link_types_refresh_failed"
	changeLinkTypesSkipped   = "link_types_refresh_skipped"
)

// linkTypesCall is what the refresh's origin call is for: background work, so a
// pause or the background share holds it back rather than an interactive read.
func linkTypesCall(ctx context.Context) context.Context {
	return origin.WithCall(ctx, origin.Call{Class: governor.ClassKeepAlive, Purpose: governor.PurposeRefresh, BatchSize: 1})
}

// runLinkTypesRefresh keeps the link-types cache file current, so capabilities
// declares the instance's types on a host that never makes a dependency write.
// It runs one round after startDelay and then waits LinkTypesInterval after a
// success or LinkTypesBackoff after a failure, until ctx ends. refresh rewrites the file
// only on success, so a failed round (a degraded credential guard's refusal,
// which is counted as a skipped round, an origin tool without the verb, link
// types disabled on the instance, an outage) leaves the last good list in
// place. A round's outcome is logged and passed to onRound (nil ignores it); it
// never stops the daemon, and readiness never waits on it.
func runLinkTypesRefresh(ctx context.Context, startDelay time.Duration, refresh func(context.Context) error, logf func(change string, kv ...any), onRound func(error)) {
	if !sleepCtx(ctx, startDelay) {
		return
	}
	for {
		err := refresh(linkTypesCall(ctx))
		if ctx.Err() != nil {
			return
		}
		wait := LinkTypesInterval
		switch {
		case err == nil:
			logf(changeLinkTypesRefreshed)
		case errors.Is(err, origin.ErrTokenDegraded):
			wait = LinkTypesBackoff
			logf(changeLinkTypesSkipped, "error", err.Error(), "retry_in", wait.String())
		default:
			wait = LinkTypesBackoff
			logf(changeLinkTypesFailed, "error", err.Error(), "retry_in", wait.String())
		}
		if onRound != nil {
			onRound(err)
		}
		if !sleepCtx(ctx, wait) {
			return
		}
	}
}

// sleepCtx waits d, or until ctx ends; it reports whether the wait ran out.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
