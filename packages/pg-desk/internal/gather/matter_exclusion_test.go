package gather

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matter"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// INV-MATTER-22: the stack parents a pull request's gather looks up in the
// store are the same with a matter in the store as without one, here a matter
// that includes both the parent and the gathered PR.
//
// Regression guard: the walk type-filters to pr before a matter could reach it.
func TestWalksSkipMatter(t *testing.T) {
	const repo = "acme/api"
	run := func(withMatter bool) Facts {
		st := store.OpenNewSchemaForTest(t)
		parent := stackRow(repo, "acme/api#2", "open", "b", "main", "DIRTY")
		parent.AsOf, parent.ContentHash = "2026-10-01T00:00:00Z", "h"
		if _, err := st.WriteEntityWithLog(context.Background(), parent, 0, []string{"reconcile"}, "sync", "2026-10-01T00:00:00Z"); err != nil {
			t.Fatal(err)
		}
		if withMatter {
			f := matter.Facts{Title: "ship ABC-9", Status: "open", CreatedAt: "2026-10-01T00:00:00Z", CreatedBy: "example-actor", Links: []matter.Link{
				{Relation: matter.RelIncludes, Target: matter.Target{Type: "pr", ID: "acme/api#2"}},
				{Relation: matter.RelIncludes, Target: matter.Target{Type: "pr", ID: "acme/api#3"}},
			}}
			b, err := json.Marshal(f)
			if err != nil {
				t.Fatal(err)
			}
			st.SeedMatterForTest(t, repo, 1, b, true, "2026-10-01T00:00:00Z", matter.LinkRows(f)...)
		}
		g := NewGatherer(nil, st)
		var f Facts
		g.gatherStackParents(context.Background(), repo, "acme/api#3", "b", &f)
		return f
	}
	without, with := run(false), run(true)
	if len(without.StackParents) != 1 {
		t.Fatalf("baseline parents = %+v, want the one open parent", without.StackParents)
	}
	if !reflect.DeepEqual(with, without) {
		t.Errorf("stack parents changed with a matter in the store:\nwith    %+v\nwithout %+v", with, without)
	}
}
