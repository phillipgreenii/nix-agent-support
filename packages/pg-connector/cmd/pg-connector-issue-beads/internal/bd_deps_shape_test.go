package internal

import (
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
)

// The fixtures are trimmed copies of real `bd list --json` and `bd show --json`
// output (bd 1.3.1): the two commands spell one dependency edge differently.
func decodeFixtureIssue(t *testing.T, name string) *schema.Issue {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	data, bdErr, err := decodeBDEnvelope(string(raw))
	if err != nil || bdErr != "" {
		t.Fatalf("envelope: %v %q", err, bdErr)
	}
	issues, err := bdIssuesFromArray(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 1 {
		t.Fatalf("want 1 issue, got %d", len(issues))
	}
	return toSchemaIssue(&issues[0], "", time.Unix(0, 0).UTC())
}

func TestDependencyShapes_ListAndShowDecodeToSameEdges(t *testing.T) {
	want := []schema.IssueDependency{
		{ID: "example-2", Type: "blocks"},
		{ID: "example-3", Type: "parent-child"},
	}
	for _, name := range []string{"bd_list_dependencies.json", "bd_show_dependencies.json"} {
		got := decodeFixtureIssue(t, name)
		if !reflect.DeepEqual(got.Deps, want) {
			t.Errorf("%s: deps = %+v, want %+v", name, got.Deps, want)
		}
		if got.CommentCount != 3 {
			t.Errorf("%s: comment count = %d, want 3", name, got.CommentCount)
		}
	}
}
