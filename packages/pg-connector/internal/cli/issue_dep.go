// issue_dep.go: the "pg-connector issue dep add" and "issue dep remove" verbs,
// the CLI face of the optional dep_add and dep_remove issue ops. The wire args
// are {id, to, type} (id depends on to); the CLI defaults --type to "blocks",
// the one dependency type every backend that supports blocking maps to its own
// blocking type, while a wire caller MUST name a type.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/dispatch"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/registry"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
	"github.com/spf13/cobra"
)

// defaultDependencyType is the --type default: the portable name for "blocks".
const defaultDependencyType = "blocks"

func newIssueDepCmd() *cobra.Command {
	depCmd := &cobra.Command{
		Use:   "dep",
		Short: "Add or remove a typed dependency between two issues",
	}
	depCmd.AddCommand(newIssueDepWriteCmd("add", "dep_add"))
	depCmd.AddCommand(newIssueDepWriteCmd("remove", "dep_remove"))
	return depCmd
}

// newIssueDepWriteCmd builds "issue dep <verb> <id> --blocked-by <to> [--type T]".
// --blocked-by names the target of the default blocking type; --to is the same
// flag under the name that reads naturally with a non-blocking --type (for
// example --type related --to <id>). Exactly one of them is required.
func newIssueDepWriteCmd(verb, op string) *cobra.Command {
	var blockedBy, to, depType string
	short := "Record that an issue depends on another"
	if verb == "remove" {
		short = "Drop the dependency of one type from an issue to another"
	}
	cmd := &cobra.Command{
		Use:   verb + " <id>",
		Short: short,
		Long: short + ".\n\n<id> depends on the issue named by --blocked-by (or --to). --type defaults to " +
			"\"blocks\"; a backend declares the other types it accepts in capabilities.vocabulary.dependency_types. " +
			"Both issues must belong to the same backend and tracker.",
		Args: cobra.ExactArgs(1),
	}
	backendFlag := addBackendFlag(cmd, "pin to exactly this backend, skipping the multi-instance try-each resolution policy")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		humanize := func(raw json.RawMessage) (string, error) {
			var res schema.IssueDepWriteResult
			if err := scriptout.Decode(raw, &res); err != nil {
				return "", err
			}
			return humanizeDepWrite(op, res), nil
		}
		target, err := depTarget(blockedBy, to)
		if err != nil {
			return reportIssueTargetedOutcome(cmd, nil, scriptout.WrapError(scriptout.ErrInvalidArgument, err.Error()), humanize)
		}
		reg, err := registry.LoadRegistry()
		if err != nil {
			return reportIssueTargetedOutcome(cmd, nil, err, humanize)
		}
		resp, dispatchErr := dispatchDepWrite(cmd.Context(), reg, op, args[0], target, depType, *backendFlag)
		return reportIssueTargetedOutcome(cmd, resp, dispatchErr, humanize)
	}
	cmd.Flags().StringVar(&blockedBy, "blocked-by", "", "the issue <id> depends on (is blocked by, for the default type)")
	cmd.Flags().StringVar(&to, "to", "", "the issue <id> depends on; the same flag as --blocked-by, for a non-blocking --type")
	cmd.Flags().StringVar(&depType, "type", defaultDependencyType, "dependency type; a backend declares what it accepts")
	return cmd
}

// depTarget picks the dependency's target from the two flag spellings.
func depTarget(blockedBy, to string) (string, error) {
	switch {
	case blockedBy != "" && to != "" && blockedBy != to:
		return "", errors.New("--blocked-by and --to name different issues; pass one of them")
	case blockedBy != "":
		return blockedBy, nil
	case to != "":
		return to, nil
	}
	return "", errors.New("--blocked-by <issue> (or --to <issue>) is required")
}

func humanizeDepWrite(op string, res schema.IssueDepWriteResult) string {
	switch {
	case op == "dep_add" && res.Changed:
		return fmt.Sprintf("Issue %s now depends on %s (%s)", res.ID, res.To, res.Type)
	case op == "dep_add":
		return fmt.Sprintf("Issue %s already depends on %s (%s); nothing changed", res.ID, res.To, res.Type)
	case res.Changed:
		return fmt.Sprintf("Issue %s no longer depends on %s (%s)", res.ID, res.To, res.Type)
	}
	return fmt.Sprintf("Issue %s has no %s dependency on %s; nothing changed", res.ID, res.Type, res.To)
}

// dispatchDepWrite runs one dependency write. With more than one backend
// registered it first resolves which backend holds each end, because an edge
// across backends is invalid_argument and MUST write nothing: the id-keyed
// try-each policy would otherwise hand the write to the first backend that
// knows id, which would then answer not_found for an end it has never heard of.
// The write goes to the backend that holds id, pinned, and on success both
// ends' cached entries are dropped (the edge changes the cached detail of
// each).
func dispatchDepWrite(ctx context.Context, reg *registry.Registry, op, id, to, depType, pinned string) (*scriptout.Response, error) {
	owner := pinned
	backends, err := dispatch.ResolveBackends(reg, "issue")
	if err != nil {
		return nil, err
	}
	if len(backends) > 1 {
		idCandidates := backends
		if pinned != "" {
			b, pinErr := dispatch.PinBackend("issue", backends, pinned)
			if pinErr != nil {
				return nil, pinErr
			}
			idCandidates = []string{b}
		}
		if owner, err = issueOwner(ctx, reg, id, idCandidates); err != nil {
			return nil, err
		}
		toOwner, err := issueOwner(ctx, reg, to, backends)
		if err != nil {
			return nil, err
		}
		if toOwner != owner {
			return nil, scriptout.WrapError(scriptout.ErrInvalidArgument,
				fmt.Sprintf("%s: %s belongs to backend %s but %s belongs to backend %s; both ends of a dependency must belong to the same backend and tracker, so nothing was written",
					op, id, owner, to, toOwner))
		}
	}
	resp, err := dispatchWrite(ctx, reg, "issue", op, id, map[string]string{"id": id, "to": to, "type": depType}, owner)
	if err == nil {
		invalidateEntity(ctx, reg, "issue", to, owner)
	}
	return resp, err
}

// issueOwner returns the first of candidates whose tracker holds id, found with
// a live show (never the cache, which may name an issue a tracker no longer
// has). A backend answering not_found is skipped; any other error is returned
// as is, and an id no candidate holds is not_found.
func issueOwner(ctx context.Context, reg *registry.Registry, id string, candidates []string) (string, error) {
	for _, b := range candidates {
		_, err := dispatch.InvokeOne(ctx, reg, b, "show", map[string]string{"id": id})
		switch {
		case err == nil:
			return b, nil
		case errors.Is(err, scriptout.ErrNotFound):
			continue
		default:
			return "", err
		}
	}
	return "", scriptout.WrapError(scriptout.ErrNotFound, fmt.Sprintf("issue %s was not found in any registered issue backend", id))
}
