package classify

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// depEdge is one issue_show.deps entry: the issue depends on ID with Type.
type depEdge struct{ ID, Type string }

func depsSnapshot(edges ...depEdge) Snapshot {
	parts := make([]string, 0, len(edges))
	for _, e := range edges {
		parts = append(parts, fmt.Sprintf(`{"id":%q,"type":%q}`, e.ID, e.Type))
	}
	payload := fmt.Sprintf(`{"issue_show":{"id":"iss-1","state":"open","title":"t","deps":[%s]}}`, strings.Join(parts, ","))
	return Snapshot{Type: "issue", ID: "iss-1", Exists: true, Active: true, Payload: json.RawMessage(payload)}
}

// Every kind of typed-edge movement on the dependent issue surfaces as exactly
// one deps_changed row (and no fields_changed residue): an edge added, an edge
// removed, one blocker swapped for another, and an edge type changed on the
// same pair.
func TestIssueDepsEdgeMovementsYieldDepsChanged(t *testing.T) {
	blocks := func(id string) depEdge { return depEdge{id, "blocks"} }
	cases := []struct {
		name     string
		old, new []depEdge
		want     []Kind
	}{
		{"edge added", nil, []depEdge{blocks("b-1")}, []Kind{KindDepsChanged}},
		{"edge removed", []depEdge{blocks("b-1")}, nil, []Kind{KindDepsChanged}},
		{"blocker swapped", []depEdge{blocks("b-1")}, []depEdge{blocks("b-2")}, []Kind{KindDepsChanged}},
		{"type changed", []depEdge{blocks("b-1")}, []depEdge{{"b-1", "related"}}, []Kind{KindDepsChanged}},
		{"unchanged", []depEdge{blocks("b-1")}, []depEdge{blocks("b-1")}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := issueKinds(depsSnapshot(tc.old...), depsSnapshot(tc.new...))
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("kinds = %v, want %v", got, tc.want)
			}
		})
	}
}
