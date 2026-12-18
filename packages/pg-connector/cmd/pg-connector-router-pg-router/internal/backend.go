// Package internal holds pg-connector-router-pg-router's Backend: the router
// capability's read-only provider over a pg-router binary. Each op runs
// `pg-router dispatches --json [filters]` (with --summary for the summary op)
// and decodes its one JSON object. pg-router reads its own log files for these
// verbs and never starts or contacts a core, so this backend neither does nor
// needs anything beyond that one subprocess.
//
// Binding decisions:
//
//   - The backend passes the caller's filters through verbatim (--role,
//     --since, --until, --outcome); pg-router owns their meaning.
//   - Failure mapping follows pg-router's exit codes: 2 (usage: a filter it
//     rejected) is invalid_argument; anything else (3 unreadable log, another
//     code, a missing binary, a timeout, malformed output) is unavailable.
//   - Stale is always false: there is no cache fallback.
//   - No AuthChecker: reading a local log needs no credential.
//   - Config (backends.<name>): `command`, the pg-router binary name or
//     absolute path (default "pg-router"). The command is never built from a
//     request argument.
package internal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/router"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
	"github.com/phillipgreenii/x/cmdrun"
)

const (
	defaultCommand = "pg-router"
	// callTimeout bounds one pg-router run; a log read takes milliseconds.
	callTimeout = 20 * time.Second
	// exitUsage is pg-router's usage exit code.
	exitUsage = 2
)

type backendConfig struct {
	Command string `json:"command"`
}

// Backend is pg-connector-router-pg-router's concrete provider.
type Backend struct {
	run cmdrun.Runner
	now func() time.Time
}

// New returns a Backend over run. Production passes cmdrun.Exec.
func New(run cmdrun.Runner) *Backend { return &Backend{run: run, now: time.Now} }

var _ router.Provider = (*Backend)(nil)

func command(ctx context.Context) (string, error) {
	var cfg backendConfig
	if raw := scriptout.ConfigFromContext(ctx); len(raw) > 0 {
		if err := scriptout.Decode(raw, &cfg); err != nil {
			return "", scriptout.WrapError(scriptout.ErrInvalidArgument, "router-pg-router: decode config: "+err.Error())
		}
	}
	if strings.TrimSpace(cfg.Command) == "" {
		return defaultCommand, nil
	}
	return cfg.Command, nil
}

func filterArgs(f router.Filter) []string {
	args := []string{"dispatches", "--json"}
	for _, r := range f.Roles {
		args = append(args, "--role", r)
	}
	if f.Since != "" {
		args = append(args, "--since", f.Since)
	}
	if f.Until != "" {
		args = append(args, "--until", f.Until)
	}
	if f.Outcome != "" {
		args = append(args, "--outcome", f.Outcome)
	}
	return args
}

func (b *Backend) exec(ctx context.Context, args []string) ([]byte, error) {
	name, err := command(ctx)
	if err != nil {
		return nil, err
	}
	//cmdrun:config pg-connector-registry the pg-router binary is named by the backend's own config
	r := b.run(ctx, cmdrun.Call{Name: name, Args: args, Timeout: callTimeout})
	if runErr := scriptout.ResultErr(r); runErr != nil {
		msg := fmt.Sprintf("pg-router %s: %v", strings.Join(args, " "), runErr)
		if txt := scriptout.TruncateForFold(r.Stderr); txt != "" {
			msg += ": " + txt
		}
		var exit *scriptout.ExitStatusError
		if errors.As(runErr, &exit) && exit.Code == exitUsage {
			return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, msg)
		}
		return nil, scriptout.WrapError(scriptout.ErrUnavailable, msg)
	}
	return r.Stdout, nil
}

func (b *Backend) asOf() string { return b.now().UTC().Format(time.RFC3339) }

// Dispatches implements router.Provider.
func (b *Backend) Dispatches(ctx context.Context, f router.Filter) (*schema.RouterDispatchesResult, error) {
	out, err := b.exec(ctx, filterArgs(f))
	if err != nil {
		return nil, err
	}
	var res schema.RouterDispatchesResult
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, scriptout.WrapError(scriptout.ErrUnavailable, "malformed pg-router dispatches output: "+err.Error())
	}
	if res.Records == nil {
		res.Records = []schema.RouterDispatch{}
	}
	res.AsOf, res.Stale = b.asOf(), false
	return &res, nil
}

// Summary implements router.Provider.
func (b *Backend) Summary(ctx context.Context, f router.Filter) (*schema.RouterSummaryResult, error) {
	out, err := b.exec(ctx, append(filterArgs(f), "--summary"))
	if err != nil {
		return nil, err
	}
	var res schema.RouterSummaryResult
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, scriptout.WrapError(scriptout.ErrUnavailable, "malformed pg-router dispatches output: "+err.Error())
	}
	if res.Roles == nil {
		res.Roles = []schema.RouterRoleSummary{}
	}
	res.AsOf, res.Stale = b.asOf(), false
	return &res, nil
}
