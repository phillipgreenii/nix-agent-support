package hygiene

import (
	"context"
	"time"

	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
)

// typeCheckTimeout bounds the registered-types read of one tracker.
const typeCheckTimeout = 30 * time.Second

// warnMissingRequestType writes one support_request_type_missing record (fields
// role, tracker) for each distinct tracker the run's roles work that has not
// registered the support-request type (INV-CCH-46: a stop in such a tracker
// falls back to the label write). The warning lives in the janitor run, not in
// the adapter's validate, which also runs in the build sandbox where no tracker
// exists. A tracker whose types cannot be read is not warned about: the stop
// itself takes degraded mode with reason file-failed. It returns the trackers it
// warned about.
func warnMissingRequestType(ctx context.Context, log beads.EventLog, jroles []janitorRole) []string {
	if log == nil {
		return nil
	}
	seen := map[string]bool{}
	var warned []string
	for _, jr := range jroles {
		if jr.deps.BD == nil {
			continue
		}
		tracker := jr.role.CCPool.BeadsDir
		if tracker == "" {
			tracker = jr.cfg.RepoRoot
		}
		if seen[tracker] {
			continue
		}
		seen[tracker] = true
		cctx, cancel := context.WithTimeout(ctx, typeCheckTimeout)
		ok, err := beads.TypeRegistered(cctx, jr.deps.BD)
		cancel()
		if err != nil || ok {
			continue
		}
		warned = append(warned, tracker)
		_ = log.Emit("warn", beads.EventTypeMissing,
			"the tracker has not registered the support-request type; code-written stops fall back to labels",
			map[string]any{"role": jr.role.Name, "tracker": tracker})
	}
	return warned
}
