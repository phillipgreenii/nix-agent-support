// dispatch.go: builds the issue capability's own op-dispatch table, bound
// to a concrete Provider. The Tier-1 core's generic serve-loop entry point
// (pkg/scriptout.ServeLoop) is capability-agnostic; a sibling Tier-2 issue
// backend's own main() calls NewDispatchTable and hands the result to
// ServeLoop — this package builds no binary of its own, mirroring
// pkg/provider/pr/dispatch.go's identical structure.
package issue

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// NewDispatchTable builds the issue capability's op-dispatch table for p:
// show, create, comment, transition, list, update, close, and deps
// always; auth_status only when p
// also implements pkg/provider.AuthChecker, and children only when p
// implements ChildrenLister (iface.go), and dep_add and dep_remove only when p
// implements DependencyWriter (iface.go), each asserted via a type-check
// rather than folded into the Provider interface. Every handler passes p's
// returned error straight through unwrapped — a well-behaved Provider
// implementation (built by a Tier-2 issue backend packet) is responsible
// for wrapping its own errors with the matching pkg/scriptout.Err*
// sentinel (e.g. ErrNotFound); this table does no sentinel translation of
// its own.
//
// comment and transition report no result value of their own (Provider's
// Comment/Transition methods return only error) — a successful call's wire
// response therefore carries a null result, which is still a well-formed
// response for the targeted-op exit-code scheme's purposes.
func NewDispatchTable(p Provider) scriptout.DispatchTable {
	table := scriptout.DispatchTable{
		"show": {
			SchemaVersion: schema.IssueSchemaVersion,
			Handle: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					ID string `json:"id"`
				}
				if err := scriptout.Decode(args, &a); err != nil {
					return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "decode show args: "+err.Error())
				}
				return p.Show(ctx, a.ID)
			},
		},
		"create": {
			SchemaVersion: schema.IssueSchemaVersion,
			Handle: func(ctx context.Context, args json.RawMessage) (any, error) {
				var input IssueInput
				if err := scriptout.Decode(args, &input); err != nil {
					return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "decode create args: "+err.Error())
				}
				if err := checkCreateDeps(ctx, p, input.Deps); err != nil {
					return nil, err
				}
				return p.Create(ctx, input)
			},
		},
		"comment": {
			SchemaVersion: schema.IssueSchemaVersion,
			Handle: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					ID   string `json:"id"`
					Body string `json:"body"`
				}
				if err := scriptout.Decode(args, &a); err != nil {
					return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "decode comment args: "+err.Error())
				}
				if err := p.Comment(ctx, a.ID, a.Body); err != nil {
					return nil, err
				}
				return nil, nil
			},
		},
		"transition": {
			SchemaVersion: schema.IssueSchemaVersion,
			Handle: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					ID          string `json:"id"`
					TargetState string `json:"target_state"`
				}
				if err := scriptout.Decode(args, &a); err != nil {
					return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "decode transition args: "+err.Error())
				}
				if err := p.Transition(ctx, a.ID, a.TargetState); err != nil {
					return nil, err
				}
				return nil, nil
			},
		},
		// list mirrors pkg/provider/pr/dispatch.go's identical "list"
		// entry — see its own comment for why query-name resolution
		// (query_not_recognized) lives centrally here rather
		// than inside every backend's own p.List. cursor is decoded off
		// the wire as an opaque JSON blob (json.RawMessage, not a bare
		// string — design: section 4.2, a per-backend-opaque cursor, e.g.
		// a Jira cursor carrying a structured "updated >= " bound) and
		// passed straight through to p.List UNVALIDATED (the 2026-09-18
		// operator decision on this docket's Jira cursor packet, widening
		// this table's prior "decode Cursor *string then drop it" shape to
		// mirror pkg/provider/pr/dispatch.go's own identical
		// bead-pg2-2j5ac.30.6 precedent exactly): this table does no shape
		// validation of its own, since a cursor's shape is entirely
		// Provider-specific.
		"list": {
			SchemaVersion: schema.IssueSchemaVersion,
			Handle: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					Query   string          `json:"query"`
					Cursor  json.RawMessage `json:"cursor"`
					IDsOnly bool            `json:"ids_only"`
					// Params are the VALUES of the query's declared parameters
					// (bead pg2-eclw3j.3); names, patterns and expressions come
					// from the backend's config only.
					Params map[string]string `json:"params"`
				}
				if err := scriptout.Decode(args, &a); err != nil {
					return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "decode list args: "+err.Error())
				}
				def, ok := schema.ResolveQueryDef(scriptout.ConfigFromContext(ctx), a.Query)
				if !ok {
					return nil, scriptout.WrapError(scriptout.ErrQueryNotRecognized,
						fmt.Sprintf("query %q is not defined in this backend's config.queries", a.Query))
				}
				if len(def.Params) > 0 || len(a.Params) > 0 {
					// A provider that does not substitute would run the {name}
					// placeholders literally, so a parameterized query is
					// refused unless the provider opts in.
					if sp, ok := p.(QueryParamsSupporter); !ok || !sp.SupportsQueryParams() {
						return nil, scriptout.WrapError(scriptout.ErrInvalidArgument,
							fmt.Sprintf("query %q: this backend does not support query params", a.Query))
					}
					if err := def.CheckParams(a.Params); err != nil {
						return nil, scriptout.WrapError(scriptout.ErrInvalidArgument,
							fmt.Sprintf("query %q: %v", a.Query, err))
					}
					ctx = schema.WithQueryParams(ctx, schema.QueryParams{Def: def, Values: a.Params})
				}
				return p.List(ctx, def.Expr, a.IDsOnly, a.Cursor)
			},
		},
		// update/close/deps were added by bead pg2-2j5ac.28.3 (this
		// docket's own "issue schema v4 + capability widening" packet).
		"update": {
			SchemaVersion: schema.IssueSchemaVersion,
			Handle: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					ID     string            `json:"id"`
					Fields IssueUpdateFields `json:"fields"`
				}
				if err := scriptout.Decode(args, &a); err != nil {
					return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "decode update args: "+err.Error())
				}
				return p.Update(ctx, a.ID, a.Fields)
			},
		},
		"close": {
			SchemaVersion: schema.IssueSchemaVersion,
			Handle: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					ID     string `json:"id"`
					Reason string `json:"reason"`
					Force  bool   `json:"force"`
				}
				if err := scriptout.Decode(args, &a); err != nil {
					return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "decode close args: "+err.Error())
				}
				closeFn := p.Close
				if fc, ok := p.(ForceCloser); ok && a.Force {
					closeFn = fc.CloseForce
				}
				if err := closeFn(ctx, a.ID, a.Reason); err != nil {
					return nil, err
				}
				return nil, nil
			},
		},
		"deps": {
			SchemaVersion: schema.IssueSchemaVersion,
			Handle: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					ID        string   `json:"id"`
					Full      bool     `json:"full"`
					Type      []string `json:"type"`
					Direction string   `json:"direction"`
					Depth     string   `json:"depth"`
				}
				if err := scriptout.Decode(args, &a); err != nil {
					return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "decode deps args: "+err.Error())
				}
				q, err := DepsQuery{Full: a.Full, Types: a.Type, Direction: a.Direction, Depth: a.Depth}.Normalized()
				if err != nil {
					return nil, err
				}
				// An explicit type filter is validated against the backend's
				// declared vocabulary. A backend declaring none keeps today's
				// read (existence check, then an empty answer).
				if len(a.Type) > 0 {
					if dw, ok := p.(DependencyWriter); ok {
						accepted, terr := acceptedDependencyTypes(ctx, dw, q.Types)
						if terr != nil {
							return nil, terr
						}
						for _, t := range q.Types {
							if !slices.Contains(accepted, t) {
								return nil, scriptout.WrapError(scriptout.ErrInvalidArgument,
									fmt.Sprintf("deps: type %q is not accepted by this backend (accepted types: %s)", t, strings.Join(accepted, ", ")))
							}
						}
					}
				}
				return p.Deps(ctx, a.ID, q)
			},
		},
	}

	// A provider not implementing AuthChecker is not treated as a
	// forced/meaningless answer: the auth_status entry is simply omitted,
	// which pg-connector's own fan-out (cmd/pg-connector/auth.go) already
	// recognizes generically via the wire-level unknown_op sentinel and
	// reports as "disabled: not applicable".
	if ac, ok := p.(provider.AuthChecker); ok {
		table[scriptout.OpAuthStatus] = scriptout.OpHandler{
			SchemaVersion: schema.IssueSchemaVersion,
			Handle: func(ctx context.Context, _ json.RawMessage) (any, error) {
				// auth_status always answers with a well-formed result
				// (never a wire-level error) — the AuthStatus.State field
				// itself carries success/failure, matching pg-connector's
				// existing fan-out convention (cmd/pg-connector/auth.go).
				if err := ac.CheckAuth(ctx); err != nil {
					return scriptout.AuthStatus{State: scriptout.AuthMissing, Detail: err.Error()}, nil
				}
				return scriptout.AuthStatus{State: scriptout.AuthOK}, nil
			},
		}
	}

	// children (bead pg2-nd60k) is optional the same way: a provider not
	// implementing ChildrenLister leaves the op out of the table, so it is
	// absent from capabilities.ops and a call answers unknown_op.
	if cl, ok := p.(ChildrenLister); ok {
		table["children"] = scriptout.OpHandler{
			SchemaVersion: schema.IssueSchemaVersion,
			Handle: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					ID string `json:"id"`
				}
				if err := scriptout.Decode(args, &a); err != nil {
					return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "decode children args: "+err.Error())
				}
				return cl.Children(ctx, a.ID)
			},
		}
	}

	// dep_add and dep_remove are optional the same way: a provider not
	// implementing DependencyWriter leaves both ops out of the table.
	if dw, ok := p.(DependencyWriter); ok {
		table["dep_add"] = depWriteHandler(dw, "dep_add", dw.AddDependency)
		table["dep_remove"] = depWriteHandler(dw, "dep_remove", dw.RemoveDependency)
	}

	return table
}

// depWriteHandler builds the dep_add / dep_remove entry: it decodes
// {id, to, type}, rejects what no backend could accept (a missing id, to or
// type, a self-edge, the parent-child type, a type the provider does not
// declare) with invalid_argument before the provider is called, then answers
// {id, to, type, changed}.
func depWriteHandler(dw DependencyWriter, op string, write func(ctx context.Context, id, to, depType string) (bool, error)) scriptout.OpHandler {
	return scriptout.OpHandler{
		SchemaVersion: schema.IssueSchemaVersion,
		Handle: func(ctx context.Context, args json.RawMessage) (any, error) {
			var a struct {
				ID   string `json:"id"`
				To   string `json:"to"`
				Type string `json:"type"`
			}
			if err := scriptout.Decode(args, &a); err != nil {
				return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "decode "+op+" args: "+err.Error())
			}
			if a.ID == "" || a.To == "" {
				return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, op+": id and to are required")
			}
			if a.Type == "" {
				return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, op+": type is required")
			}
			if a.ID == a.To {
				return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, op+": an issue cannot depend on itself")
			}
			if a.Type == ParentChildDependencyType {
				return nil, scriptout.WrapError(scriptout.ErrInvalidArgument,
					op+": type parent-child is not a dependency type; set an issue's parent with issue create --parent")
			}
			accepted, err := acceptedDependencyTypes(ctx, dw, []string{a.Type})
			if err != nil {
				return nil, err
			}
			if !slices.Contains(accepted, a.Type) {
				return nil, scriptout.WrapError(scriptout.ErrInvalidArgument,
					fmt.Sprintf("%s: type %q is not accepted by this backend (accepted types: %s)", op, a.Type, strings.Join(accepted, ", ")))
			}
			changed, err := write(ctx, a.ID, a.To, a.Type)
			if err != nil {
				return nil, err
			}
			return schema.IssueDepWriteResult{ID: a.ID, To: a.To, Type: a.Type, Changed: changed}, nil
		},
	}
}

// checkCreateDeps validates the typed dependencies of a create before any
// backend call is made, so a refusal never leaves a half-created issue. A
// create without dependencies passes untouched. A backend that does not
// implement DependencyWriter (it declares no dependency_types) refuses any
// create that carries a dependency; otherwise every edge must name an id and
// a type the backend declares, and never parent-child (set with --parent).
func checkCreateDeps(ctx context.Context, p Provider, deps []schema.IssueDependency) error {
	if len(deps) == 0 {
		return nil
	}
	dw, ok := p.(DependencyWriter)
	if !ok {
		return scriptout.WrapError(scriptout.ErrInvalidArgument,
			"create: this backend declares no dependency_types, so it cannot create an issue with dependencies; nothing was created")
	}
	requested := make([]string, 0, len(deps))
	for _, d := range deps {
		if strings.TrimSpace(d.ID) == "" || strings.TrimSpace(d.Type) == "" {
			return scriptout.WrapError(scriptout.ErrInvalidArgument, "create: each dependency needs an id and a type")
		}
		if d.Type == ParentChildDependencyType {
			return scriptout.WrapError(scriptout.ErrInvalidArgument,
				"create: type parent-child is not a dependency type; set an issue's parent with issue create --parent")
		}
		requested = append(requested, d.Type)
	}
	accepted, err := acceptedDependencyTypes(ctx, dw, requested)
	if err != nil {
		return err
	}
	for _, d := range deps {
		if !slices.Contains(accepted, d.Type) {
			return scriptout.WrapError(scriptout.ErrInvalidArgument,
				fmt.Sprintf("create: dependency type %q is not accepted by this backend (accepted types: %s)", d.Type, strings.Join(accepted, ", ")))
		}
	}
	return nil
}

// acceptedDependencyTypes is the backend's accepted list for a request naming
// requested: DependencyTypesFor when the backend implements
// DependencyTypeResolver (it may refresh a cached copy once for a missing
// type), DependencyTypes otherwise.
func acceptedDependencyTypes(ctx context.Context, dw DependencyWriter, requested []string) ([]string, error) {
	if r, ok := dw.(DependencyTypeResolver); ok {
		return r.DependencyTypesFor(ctx, requested)
	}
	return dw.DependencyTypes(ctx)
}
