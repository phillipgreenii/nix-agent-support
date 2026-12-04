package hygiene

import (
	"context"

	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
	"github.com/phillipgreenii/pg-router/internal/handlers/ccpool"
	"github.com/phillipgreenii/pg-router/internal/handlers/worktree"
)

// testPorts is the teardown ports a test uses by default: production behavior.
func testPorts() teardownPorts { return teardownPorts{} }

// The wrappers below let a test that needs no special port call a teardown
// pass without naming the ports; a test that substitutes one calls the method
// on its own teardownPorts value.

func closeSession(ctx context.Context, cc ccpool.Runner, open worktree.Opener, repoRoot string, s ccpool.Session) bool {
	return testPorts().closeSession(ctx, cc, open, repoRoot, s)
}

func closeSinglePhase(ctx context.Context, cc ccpool.Runner, s ccpool.Session) bool {
	return testPorts().closeSinglePhase(ctx, cc, s)
}

func finishPurge(ctx context.Context, cc ccpool.Runner, open worktree.Opener, repoRoot string, s ccpool.Session) bool {
	return testPorts().finishPurge(ctx, cc, open, repoRoot, s)
}

func reconcileClosedBeadSessions(ctx context.Context, cc ccpool.Runner, open worktree.Opener, br beads.Runner, prefix, repoRoot string, quiet quietCheck) int {
	return testPorts().reconcileClosedBeadSessions(ctx, cc, open, br, prefix, repoRoot, quiet)
}

func reconcileStaleDefaultPoolSessions(ctx context.Context, cc ccpool.Runner, open worktree.Opener, br beads.Runner, prefix, repoRoot string, quiet quietCheck, guard sessionGuard) int {
	return testPorts().reconcileStaleDefaultPoolSessions(ctx, cc, open, br, prefix, repoRoot, quiet, guard)
}
