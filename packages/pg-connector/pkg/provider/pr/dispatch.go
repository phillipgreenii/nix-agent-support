// dispatch.go: builds the pr capability's own op-dispatch table, bound to a
// concrete Provider. The Tier-1 core's generic serve-loop entry point
// (pkg/scriptout.ServeLoop) is capability-agnostic; the sibling
// "pg-connector-pr-github" backend's own main() calls NewDispatchTable and
// hands the result to ServeLoop — this package builds no binary of its own
// (INV-WIRE-1).
package pr

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// NewDispatchTable builds the pr capability's op-dispatch table for p:
// show, list, files, and commits always; auth_status only when p also
// implements pkg/provider.AuthChecker, and review_submit, review_publish, review_pending and
// show_many only when p implements the matching optional interface, asserted via a type-check rather
// than folded into the Provider interface (INV-AUTH-1). Every handler
// passes p's returned error straight through unwrapped — a well-behaved
// Provider implementation (built by the Tier-2 backend packet) is
// responsible for wrapping its own errors with the matching
// pkg/scriptout.Err* sentinel (e.g. ErrNotFound); this table does no
// sentinel translation of its own.
func NewDispatchTable(p Provider) scriptout.DispatchTable {
	table := scriptout.DispatchTable{
		"show": {
			SchemaVersion: schema.PRSchemaVersion,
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
		// list resolves args.query against the request's own config.queries
		// block (via scriptout.ConfigFromContext) CENTRALLY, here, rather
		// than inside every backend's own p.List — so query_not_recognized
		// is reported identically by every pr backend, with
		// no duplicated resolution logic across them [freedom boundary].
		// cursor is decoded off the wire as an opaque JSON blob
		// (json.RawMessage, not a bare string — design: section 4.2, a
		// per-backend-opaque cursor, e.g. a Jira cursor carrying a
		// structured "updated >= " bound) and passed straight through to
		// p.List UNVALIDATED (bead pg2-2j5ac.30.6, widening the prior
		// "cursor MUST always be null in this packet" phase-7 binding now
		// that phase 8's changes/ledger refresh path needs to send a real
		// one): this table does no shape validation of its own, since a
		// cursor's shape is entirely Provider-specific — a Provider that
		// does not support incremental listing MUST simply ignore
		// whatever it is handed (pr.Provider.List's own doc comment).
		"list": {
			SchemaVersion: schema.PRSchemaVersion,
			Handle: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					Query   string          `json:"query"`
					Cursor  json.RawMessage `json:"cursor"`
					IDsOnly bool            `json:"ids_only"`
				}
				if err := scriptout.Decode(args, &a); err != nil {
					return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "decode list args: "+err.Error())
				}
				expr, ok := schema.ResolveQuery(scriptout.ConfigFromContext(ctx), a.Query)
				if !ok {
					return nil, scriptout.WrapError(scriptout.ErrQueryNotRecognized,
						fmt.Sprintf("query %q is not defined in this backend's config.queries", a.Query))
				}
				return p.List(ctx, expr, a.IDsOnly, a.Cursor)
			},
		},
		// files/commits are targeted ops (bead pg2-2j5ac.28.2), matching
		// show's existing convention (id-keyed, resolved to the one owning
		// backend) rather than list's fan-out scheme.
		"files": {
			SchemaVersion: schema.PRSchemaVersion,
			Handle: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					ID string `json:"id"`
				}
				if err := scriptout.Decode(args, &a); err != nil {
					return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "decode files args: "+err.Error())
				}
				return p.Files(ctx, a.ID)
			},
		},
		"commits": {
			SchemaVersion: schema.PRSchemaVersion,
			Handle: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a struct {
					ID string `json:"id"`
				}
				if err := scriptout.Decode(args, &a); err != nil {
					return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "decode commits args: "+err.Error())
				}
				return p.Commits(ctx, a.ID)
			},
		},
	}

	// A provider not implementing AuthChecker is not treated as a
	// forced/meaningless answer: the auth_status entry is simply omitted,
	// which pg-connector's own fan-out (cmd/pg-connector/auth.go) already
	// recognizes generically via the wire-level unknown_op sentinel and
	// reports as "disabled: not applicable" (INV-AUTH-1).
	if ac, ok := p.(provider.AuthChecker); ok {
		table[scriptout.OpAuthStatus] = scriptout.OpHandler{
			SchemaVersion: schema.PRSchemaVersion,
			Handle: func(ctx context.Context, _ json.RawMessage) (any, error) {
				// auth_status always answers with a well-formed result
				// (never a wire-level error) — the AuthStatus.State field
				// itself carries success/failure, matching pg-connector's
				// existing fan-out convention (cmd/pg-connector/auth.go).
				// A freedom-boundary choice: this pr-capability table
				// cannot distinguish CheckAuth's failure kinds without a
				// pr-specific auth-invalid sentinel taxonomy, so any
				// CheckAuth error is reported as the generic AuthMissing
				// state with the underlying error folded into Detail.
				if err := ac.CheckAuth(ctx); err != nil {
					return scriptout.AuthStatus{State: scriptout.AuthMissing, Detail: err.Error()}, nil
				}
				return scriptout.AuthStatus{State: scriptout.AuthOK}, nil
			},
		}
	}

	// review_submit is an optional capability (same type-assert pattern):
	// registered, and so listed in capabilities.ops, only for a provider
	// implementing ReviewSubmitter.
	if rs, ok := p.(ReviewSubmitter); ok {
		table["review_submit"] = scriptout.OpHandler{
			SchemaVersion: schema.PRSchemaVersion,
			Handle: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a ReviewSubmitRequest
				if err := scriptout.Decode(args, &a); err != nil {
					return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "decode review_submit args: "+err.Error())
				}
				return rs.SubmitReview(ctx, a)
			},
		}
	}

	// review_publish is an optional capability (same type-assert pattern):
	// registered, and so listed in capabilities.ops, only for a provider
	// implementing ReviewPublisher.
	if rp, ok := p.(ReviewPublisher); ok {
		table["review_publish"] = scriptout.OpHandler{
			SchemaVersion: schema.PRSchemaVersion,
			Handle: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a ReviewPublishRequest
				if err := scriptout.Decode(args, &a); err != nil {
					return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "decode review_publish args: "+err.Error())
				}
				return rp.PublishReview(ctx, a)
			},
		}
	}

	// reply is an optional capability (same type-assert pattern): registered,
	// and so listed in capabilities.ops, only for a provider implementing
	// Replier.
	if rp, ok := p.(Replier); ok {
		table["reply"] = scriptout.OpHandler{
			SchemaVersion: schema.PRSchemaVersion,
			Handle: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a ReplyRequest
				if err := scriptout.Decode(args, &a); err != nil {
					return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "decode reply args: "+err.Error())
				}
				return rp.Reply(ctx, a)
			},
		}
	}

	// review_pending is an optional capability (same type-assert pattern):
	// registered, and so listed in capabilities.ops, only for a provider
	// implementing PendingReviewReader.
	if rp, ok := p.(PendingReviewReader); ok {
		table["review_pending"] = scriptout.OpHandler{
			SchemaVersion: schema.PRSchemaVersion,
			Handle: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a PendingReviewRequest
				if err := scriptout.Decode(args, &a); err != nil {
					return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "decode review_pending args: "+err.Error())
				}
				return rp.PendingReview(ctx, a)
			},
		}
	}

	// show_many is an optional capability (same type-assert pattern):
	// registered, and so listed in capabilities.ops, only for a provider
	// implementing ShowManyReader. It is the batched, summary-level fetch by
	// id the umbrella's changes refresher prefers over one show per id.
	if sm, ok := p.(ShowManyReader); ok {
		table["show_many"] = scriptout.OpHandler{
			SchemaVersion: schema.PRSchemaVersion,
			Handle: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a ShowManyRequest
				if err := scriptout.Decode(args, &a); err != nil {
					return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "decode show_many args: "+err.Error())
				}
				return sm.ShowMany(ctx, a)
			},
		}
	}

	return table
}
