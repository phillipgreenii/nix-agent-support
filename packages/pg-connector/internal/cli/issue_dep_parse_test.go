package cli

import (
	"errors"
	"reflect"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// TestParseCreateDeps_SplitsAtTheLastColon pins that --dep TYPE:ID splits at
// the last colon, so a tracker's own type name may contain one (no issue id of
// a backend does), and a slash in a type name is kept as is.
func TestParseCreateDeps_SplitsAtTheLastColon(t *testing.T) {
	got, err := parseCreateDeps([]string{"blocks:ABC-1", "Problem/Incident:ABC-2", "Phase: Next:ABC-3", " Relates : pg2-abc "})
	if err != nil {
		t.Fatalf("parseCreateDeps: %v", err)
	}
	want := []schema.IssueDependency{
		{ID: "ABC-1", Type: "blocks"},
		{ID: "ABC-2", Type: "Problem/Incident"},
		{ID: "ABC-3", Type: "Phase: Next"},
		{ID: "pg2-abc", Type: "Relates"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("deps = %+v, want %+v", got, want)
	}
	for _, bad := range []string{"blocks", ":ABC-1", "blocks:", "  :  "} {
		if _, err := parseCreateDeps([]string{bad}); !errors.Is(err, scriptout.ErrInvalidArgument) {
			t.Errorf("parseCreateDeps(%q) = %v, want invalid_argument", bad, err)
		}
	}
}
