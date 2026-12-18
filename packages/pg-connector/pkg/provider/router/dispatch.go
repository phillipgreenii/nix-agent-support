// dispatch.go: builds the router capability's op-dispatch table, bound to a
// concrete Provider, in the same structure as pkg/provider/alert/dispatch.go.
// Both ops are read-only; every handler passes the provider's error straight
// through unwrapped.
package router

import (
	"context"
	"encoding/json"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

type filterArgs struct {
	Roles   []string `json:"roles"`
	Since   string   `json:"since"`
	Until   string   `json:"until"`
	Outcome string   `json:"outcome"`
}

func (a filterArgs) filter() Filter {
	return Filter(a)
}

// NewDispatchTable builds the router capability's op-dispatch table for p:
// "dispatches" and "summary".
func NewDispatchTable(p Provider) scriptout.DispatchTable {
	handle := func(name string, call func(context.Context, Filter) (any, error)) scriptout.OpHandler {
		return scriptout.OpHandler{
			SchemaVersion: schema.RouterSchemaVersion,
			Handle: func(ctx context.Context, args json.RawMessage) (any, error) {
				var a filterArgs
				if err := scriptout.Decode(args, &a); err != nil {
					return nil, scriptout.WrapError(scriptout.ErrInvalidArgument, "decode "+name+" args: "+err.Error())
				}
				return call(ctx, a.filter())
			},
		}
	}
	return scriptout.DispatchTable{
		"dispatches": handle("dispatches", func(ctx context.Context, f Filter) (any, error) { return p.Dispatches(ctx, f) }),
		"summary":    handle("summary", func(ctx context.Context, f Filter) (any, error) { return p.Summary(ctx, f) }),
	}
}
