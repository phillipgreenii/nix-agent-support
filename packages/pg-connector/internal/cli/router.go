// router.go: the "pg-connector router" CLI verb group (dispatches / summary)
// — the Facade over N router backends. The capability is read-only: it
// reports a work router's dispatch history and a per-role summary of it, and
// has no verb that changes a router.
//
// connector.router is list-valued like alert. Both verbs are fan-outs using the
// ordinary 0/5/3 exit scheme. There is no umbrella cache fallback (the data is
// a live read of the router's own log); a degraded backend is reported degraded
// in sources[] and its rows are absent, never guessed. The umbrella never
// interprets a record or a filter value (INV-CAP-1): --since and --until are
// passed to each backend as written.
package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/registry"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
	"github.com/spf13/cobra"
)

func newRouterCmd() *cobra.Command {
	routerCmd := &cobra.Command{
		Use:   "router",
		Short: "Router capability commands (read-only): dispatch history and a per-role summary",
	}
	routerCmd.AddCommand(newRouterDispatchesCmd())
	routerCmd.AddCommand(newRouterSummaryCmd())
	return routerCmd
}

// routerFilter is the filter flags shared by both verbs, in wire form.
type routerFilter struct {
	roles                 []string
	since, until, outcome string
}

func (f *routerFilter) add(cmd *cobra.Command) {
	cmd.Flags().StringArrayVar(&f.roles, "role", nil, "only this role (repeatable)")
	cmd.Flags().StringVar(&f.since, "since", "", "only records at or after this (a duration back from now such as 2h or 3d, or an RFC3339 time)")
	cmd.Flags().StringVar(&f.until, "until", "", "only records before this (a duration back from now, or an RFC3339 time)")
	cmd.Flags().StringVar(&f.outcome, "outcome", "", "only this outcome: ok, retried or failed")
}

func (f *routerFilter) args() map[string]any {
	roles := f.roles
	if roles == nil {
		roles = []string{}
	}
	return map[string]any{"roles": roles, "since": f.since, "until": f.until, "outcome": f.outcome}
}

// routerDispatchesOutcome is "router dispatches"'s wire response: every
// queried backend's records concatenated, one sources[] row per backend.
type routerDispatchesOutcome struct {
	Records []schema.RouterDispatch `json:"records"`
	Sources []SourceResult          `json:"sources"`
}

// routerSummaryOutcome is "router summary"'s wire response: every queried
// backend's role rows concatenated, one sources[] row per backend.
type routerSummaryOutcome struct {
	Roles   []schema.RouterRoleSummary `json:"roles"`
	Sources []SourceResult             `json:"sources"`
}

// fanOutRouter runs op on every backend and hands each decoded success to
// collect, which returns the row count; it builds the sources[] rows.
func fanOutRouter(ctx context.Context, reg *registry.Registry, backends []string, op string, args map[string]any, collect func(raw json.RawMessage) (int, error)) []SourceResult {
	sources := make([]SourceResult, 0, len(backends))
	calls := invokeAll(ctx, reg, backends, op, args, registryConfig(reg))
	for i, b := range backends {
		call := calls[i]
		switch {
		case call.cfgErr != nil:
			sources = append(sources, SourceResult{Source: b, Status: SourceDegraded, Reason: call.cfgErr.Error()})
		case call.err != nil:
			sources = append(sources, classifyListSource(b, call.err))
		default:
			n, err := collect(call.resp.Result)
			if err != nil {
				sources = append(sources, SourceResult{Source: b, Status: SourceDegraded, Reason: err.Error()})
				continue
			}
			sources = append(sources, SourceResult{Source: b, Status: SourceSucceeded, Count: n})
		}
	}
	return sources
}

func newRouterDispatchesCmd() *cobra.Command {
	var f routerFilter
	cmd := &cobra.Command{
		Use:   "dispatches",
		Short: "List a router's dispatch records, fanned out across every registered router backend unless --backend pins one",
		Args:  cobra.NoArgs,
	}
	backendFlag := addBackendFlag(cmd, "pin the fan-out to exactly this backend instead of every registered router backend")
	f.add(cmd)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		reg, err := registry.LoadRegistry()
		if err != nil {
			return writeTargetedResult(cmd, nil, err, humanizeRouterNoop)
		}
		backends, err := resolveListBackends(reg, "router", *backendFlag)
		if err != nil {
			return writeTargetedResult(cmd, nil, err, humanizeRouterNoop)
		}
		out := routerDispatchesOutcome{Records: make([]schema.RouterDispatch, 0)}
		out.Sources = fanOutRouter(cmd.Context(), reg, backends, "dispatches", f.args(), func(raw json.RawMessage) (int, error) {
			var res schema.RouterDispatchesResult
			if err := scriptout.Decode(raw, &res); err != nil {
				return 0, err
			}
			out.Records = append(out.Records, res.Records...)
			return len(res.Records), nil
		})
		return writeFanOutResult(cmd, out, listExitCode(out.Sources), func() string { return humanizeRouterDispatches(out) })
	}
	return cmd
}

func newRouterSummaryCmd() *cobra.Command {
	var f routerFilter
	cmd := &cobra.Command{
		Use:   "summary",
		Short: "Summarise a router's dispatches per role (dispatches, errors by failure class, retries, result verbs), fanned out across every registered router backend unless --backend pins one",
		Args:  cobra.NoArgs,
	}
	backendFlag := addBackendFlag(cmd, "pin the fan-out to exactly this backend instead of every registered router backend")
	f.add(cmd)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		reg, err := registry.LoadRegistry()
		if err != nil {
			return writeTargetedResult(cmd, nil, err, humanizeRouterNoop)
		}
		backends, err := resolveListBackends(reg, "router", *backendFlag)
		if err != nil {
			return writeTargetedResult(cmd, nil, err, humanizeRouterNoop)
		}
		out := routerSummaryOutcome{Roles: make([]schema.RouterRoleSummary, 0)}
		out.Sources = fanOutRouter(cmd.Context(), reg, backends, "summary", f.args(), func(raw json.RawMessage) (int, error) {
			var res schema.RouterSummaryResult
			if err := scriptout.Decode(raw, &res); err != nil {
				return 0, err
			}
			out.Roles = append(out.Roles, res.Roles...)
			return len(res.Roles), nil
		})
		return writeFanOutResult(cmd, out, listExitCode(out.Sources), func() string { return humanizeRouterSummary(out) })
	}
	return cmd
}

func humanizeRouterNoop(json.RawMessage) (string, error) { return "", nil }

func humanizeRouterDispatches(o routerDispatchesOutcome) string {
	var b strings.Builder
	if len(o.Records) == 0 {
		b.WriteString("dispatches: (none)\n")
	} else {
		fmt.Fprintf(&b, "dispatches (%d):\n", len(o.Records))
		for _, r := range o.Records {
			fmt.Fprintf(&b, "  %s role=%s bead=%s outcome=%s", r.Time, r.Role, r.Bead, r.Outcome)
			if r.FailureClass != "" {
				fmt.Fprintf(&b, " class=%s", r.FailureClass)
			}
			b.WriteString("\n")
		}
	}
	b.WriteString("sources:\n")
	b.WriteString(formatSourcesTable(o.Sources))
	return strings.TrimRight(b.String(), "\n")
}

func humanizeRouterSummary(o routerSummaryOutcome) string {
	var b strings.Builder
	if len(o.Roles) == 0 {
		b.WriteString("roles: (none)\n")
	} else {
		fmt.Fprintf(&b, "roles (%d):\n", len(o.Roles))
		for _, r := range o.Roles {
			fmt.Fprintf(&b, "  %s dispatches=%d errors=%d retries=%d\n", r.Role, r.Dispatches, r.ErrorCount, r.Retries)
		}
	}
	b.WriteString("sources:\n")
	b.WriteString(formatSourcesTable(o.Sources))
	return strings.TrimRight(b.String(), "\n")
}
