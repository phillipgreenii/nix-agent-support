package main

import (
	"context"
	"reflect"
	"slices"
	"testing"

	internal "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-router-pg-router/internal"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
	"github.com/phillipgreenii/x/cmdruntest"
)

func TestTableIsTheTwoReadOpsWithoutAuthAndDeclaresVersions(t *testing.T) {
	table := newDispatchTable(internal.New(cmdruntest.New(t).Runner()))
	res, err := table["capabilities"].Handle(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	caps := res.(scriptout.CapabilitiesResponse)
	if want := []string{"capabilities", "dispatches", "summary"}; !reflect.DeepEqual(caps.Ops, want) {
		t.Fatalf("Ops = %v, want %v", caps.Ops, want)
	}
	if slices.Contains(caps.Ops, scriptout.OpAuthStatus) {
		t.Fatal("must not advertise auth_status")
	}
	if caps.SchemaVersions["router"] != schema.RouterSchemaVersion || caps.Version != Version || Version == "" {
		t.Fatalf("caps = %+v", caps)
	}
}
