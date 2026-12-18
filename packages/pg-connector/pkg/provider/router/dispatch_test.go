package router

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

type fake struct {
	got Filter
	err error
}

func (f *fake) Dispatches(_ context.Context, fl Filter) (*schema.RouterDispatchesResult, error) {
	f.got = fl
	return &schema.RouterDispatchesResult{}, f.err
}

func (f *fake) Summary(_ context.Context, fl Filter) (*schema.RouterSummaryResult, error) {
	f.got = fl
	return &schema.RouterSummaryResult{}, f.err
}

func TestTableHasExactlyTheTwoReadOps(t *testing.T) {
	tbl := NewDispatchTable(&fake{})
	if !reflect.DeepEqual(tbl.Ops(), []string{"dispatches", "summary"}) {
		t.Fatalf("ops = %v", tbl.Ops())
	}
	for op, h := range tbl {
		if h.SchemaVersion != schema.RouterSchemaVersion {
			t.Errorf("%s schema version %d", op, h.SchemaVersion)
		}
	}
}

func TestFilterArgsReachTheProvider(t *testing.T) {
	for _, op := range []string{"dispatches", "summary"} {
		f := &fake{}
		_, err := NewDispatchTable(f)[op].Handle(context.Background(),
			json.RawMessage(`{"roles":["a","b"],"since":"2h","until":"2026-12-02T00:00:00Z","outcome":"failed"}`))
		if err != nil {
			t.Fatal(err)
		}
		want := Filter{Roles: []string{"a", "b"}, Since: "2h", Until: "2026-12-02T00:00:00Z", Outcome: "failed"}
		if !reflect.DeepEqual(f.got, want) {
			t.Errorf("%s: filter = %+v", op, f.got)
		}
	}
}

func TestErrorsPassThroughAndBadArgsAreInvalid(t *testing.T) {
	f := &fake{err: scriptout.WrapError(scriptout.ErrUnavailable, "down")}
	if _, err := NewDispatchTable(f)["summary"].Handle(context.Background(), json.RawMessage(`{}`)); !errors.Is(err, scriptout.ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if _, err := NewDispatchTable(&fake{})["dispatches"].Handle(context.Background(), json.RawMessage(`{"roles":`)); !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Fatalf("err = %v", err)
	}
}
