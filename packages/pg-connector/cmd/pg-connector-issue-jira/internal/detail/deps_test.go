package detail

import (
	"context"
	"reflect"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-issue-jira/internal"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
)

// TestContent_DepsAreTheEdgesTheIssueDependsOn pins that the stored detail
// carries the direct dependency edges read from the issue's links (so show can
// answer them from the store and a change to them is a deps_changed row): the
// links the issue depends on, not the ones that depend on it.
func TestContent_DepsAreTheEdgesTheIssueDependsOn(t *testing.T) {
	iss, err := internal.DecodeIssue(`{"key":"A-1","summary":"s","status":"To Do","links":[
		{"id":"1","type":"Blocks","direction":"inward","key":"A-3"},
		{"id":"2","type":"Blocks","direction":"outward","key":"A-4"},
		{"id":"3","type":"Relates","direction":"outward","key":"A-2"}],"parent":"A-9"}`)
	if err != nil {
		t.Fatal(err)
	}
	got := (&Fetcher{}).Content(context.Background(), iss).Deps
	want := []schema.IssueDependency{{ID: "A-2", Type: "Relates"}, {ID: "A-3", Type: "blocks"}, {ID: "A-9", Type: "parent-child"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("deps = %+v, want %+v", got, want)
	}
}
