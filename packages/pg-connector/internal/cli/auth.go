// auth.go: the "pg-connector auth status" Tier-1-only CLI verb.
//
// It fans out the existing auth_status op across every registered backend
// regardless of capability (rather than belonging to any one entity type)
// via the sources[] outcome envelope. A backend not implementing/answering
// auth_status is reported as disabled with reason "not applicable" rather
// than a forced/meaningless answer — recognized generically here by the
// wire-level unknown_op sentinel, since a capability's dispatch table
// simply omits an auth_status entry when its provider doesn't implement
// pkg/provider.AuthChecker.
package cli

import (
	"context"
	"errors"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/registry"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
	"github.com/spf13/cobra"
)

// FanOutAuthStatus fans the auth_status op out across every backend in
// backends in parallel (fanout.go), building the sources[] envelope in
// registration order. Sources starts as a non-nil
// empty slice so a zero-backend (misconfigured host) result still
// marshals its sources[] field as [] rather than null [bug A15] — a
// nil slice would make `jq '.sources[]'` exit 5 on exactly the host
// that's misconfigured.
// A backend that offers the optional status op also gets a health row
// directly after its own (backend_status.go); any other backend is unchanged.
func FanOutAuthStatus(ctx context.Context, reg *registry.Registry, backends []string) FanOutOutcome {
	out := FanOutOutcome{Sources: make([]SourceResult, 0, len(backends))}
	out.Sources = append(out.Sources, withHealthRows(ctx, reg, backends, func(ctx context.Context, b string) SourceResult {
		return authStatusOne(ctx, reg, b)
	})...)
	return out
}

// authStatusOne invokes auth_status against backend with no per-backend
// config attached (nil) — auth_status is outside this packet's own Files
// scope (bead pg2-2j5ac.28.1 wires backends.<binary> config attachment
// into pr/issue/ci/scm's own Tier-1 verbs only; see dispatch.go's
// dispatch.InvokeOne/ci.go's fanOutCIList), and no backend's auth_status handler
// has any use for it today.
func authStatusOne(ctx context.Context, reg *registry.Registry, backend string) SourceResult {
	resp, err := reg.Invoke(ctx, backend, scriptout.OpAuthStatus, nil, nil)
	if err != nil {
		if errors.Is(err, scriptout.ErrUnknownOp) {
			return SourceResult{Source: backend, Status: SourceDisabled, Count: 0, Reason: "not applicable"}
		}
		return SourceResult{Source: backend, Status: SourceDegraded, Count: 0, Reason: err.Error()}
	}

	var status scriptout.AuthStatus
	if err := scriptout.Decode(resp.Result, &status); err != nil {
		return SourceResult{Source: backend, Status: SourceDegraded, Count: 0, Reason: err.Error()}
	}
	if status.State == scriptout.AuthOK {
		return SourceResult{Source: backend, Status: SourceSucceeded, Count: 0}
	}
	reason := string(status.State)
	if status.Detail != "" {
		reason = reason + ": " + status.Detail
	}
	return SourceResult{Source: backend, Status: SourceDegraded, Count: 0, Reason: reason}
}

func newAuthCmd() *cobra.Command {
	authCmd := &cobra.Command{
		Use:   "auth",
		Short: "Auth-related commands",
	}
	authCmd.AddCommand(newAuthStatusCmd())
	return authCmd
}

func newAuthStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Fan auth_status out across every registered backend",
		RunE: func(cmd *cobra.Command, args []string) error {
			reg, err := registry.LoadRegistry()
			if err != nil {
				return err
			}
			backends, err := reg.AllBackends()
			if err != nil {
				return err
			}
			outcome := FanOutAuthStatus(cmd.Context(), reg, backends)
			return writeFanOutResult(cmd, outcome, outcome.ExitCode(), func() string {
				return "auth status:\n" + formatSourcesTable(outcome.Sources)
			})
		},
	}
}
