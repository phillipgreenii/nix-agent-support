package hygiene

import (
	"context"
	"log/slog"
	"strings"
)

// The build_info gauges (INV-CCH-41). The janitor is a scheduled one-shot; they
// are emitted after the pass outcome, the heartbeat and the other gauges are
// settled, so they can never flip the outcome.
const (
	gaugeBuildInfo = "ccpool_build_info"

	// buildInfoComponentHandler and buildInfoComponentCCPool are the component
	// label values of the two ccpool_build_info series.
	buildInfoComponentHandler = "pg-router-handler-ccpool"
	buildInfoComponentCCPool  = "ccpool"
)

// emitBuildInfo publishes the two ccpool_build_info series (value 1). An
// unstamped handler reports dev; a ccpool whose version cannot be read reports
// unknown. Never an error: it must not fail the pass.
func emitBuildInfo(ctx context.Context, passes janitorPasses) {
	hv := strings.TrimSpace(passes.handlerVersion)
	if hv == "" {
		hv = "dev"
	}
	cv := "unknown"
	if passes.ccpoolVersion != nil {
		if v, err := passes.ccpoolVersion(ctx); err != nil {
			slog.Warn("janitor: ccpool version failed", "err", err)
		} else if v = strings.TrimSpace(v); v != "" {
			cv = v
		}
	}
	for comp, v := range map[string]string{buildInfoComponentHandler: hv, buildInfoComponentCCPool: cv} {
		if err := passes.emit(ctx, gaugeBuildInfo, 1, map[string]string{"component": comp, "version": v}); err != nil {
			slog.Warn("janitor: gauge emit failed", "gauge", gaugeBuildInfo, "err", err)
		}
	}
}
