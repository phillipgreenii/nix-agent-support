package attention

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matter"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// meSeedMatter stores open matter 1 including the given pull requests.
func meSeedMatter(t *testing.T, st *store.Store, prs ...int) {
	t.Helper()
	f := matter.Facts{Title: "ship ABC-9", Status: "open", CreatedAt: "2026-10-01T00:00:00Z", CreatedBy: "example-actor"}
	for _, n := range prs {
		f.Links = append(f.Links, matter.Link{Relation: matter.RelIncludes, Target: matter.Target{Type: "pr", ID: pid(n)}})
	}
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	st.SeedMatterForTest(t, testRepo, 1, b, true, "2026-10-01T00:00:00Z", matter.LinkRows(f)...)
}

// INV-MATTER-24: the attention evaluator's projection yields no view, and so
// no trace, for a matter row.
func TestAttentionSkipsMatter(t *testing.T) {
	st := store.OpenNewSchemaForTest(t)
	teamPR(t, st, 1)
	meSeedMatter(t, st, 1)

	views, err := Project(context.Background(), st, testRepo, baseConfig())
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range views {
		if v.Type == store.EntityTypeMatter {
			t.Errorf("Project built a view for %s", v.Ref())
		}
	}
	res := evaluate(t, st, baseConfig())
	if _, ok := res.Traces[Ref(store.EntityTypeMatter, "1")]; ok {
		t.Errorf("Evaluate traced the matter: %+v", res.Traces)
	}
	for _, it := range res.Items {
		if it.Type == store.EntityTypeMatter {
			t.Errorf("Evaluate raised an item for the matter: %+v", it)
		}
	}
}

// INV-MATTER-22: attention grouping's read of the repository's link rows keys
// and joins no group through a link with a matter end: two PRs included by
// one matter, with their own Jira and work links, group exactly as with no
// matter in the store.
//
// Negative control through the projection (without the listing default the
// matter gets a trace); the grouping half is a regression guard, since a group
// key reads only jira and work links to an issue.
func TestWalksSkipMatter(t *testing.T) {
	run := func(withMatter bool) Result {
		st := store.OpenNewSchemaForTest(t)
		teamPR(t, st, 1)
		teamPR(t, st, 2)
		teamPR(t, st, 3)
		link(t, st, "pr", pid(1), "issue", "ABC-9", "jira")
		link(t, st, "issue", "bd-1", "pr", pid(2), "work")
		if withMatter {
			meSeedMatter(t, st, 1, 2, 3)
		}
		return evaluate(t, st, baseConfig())
	}
	without, with := run(false), run(true)
	if !reflect.DeepEqual(with.Groups, without.Groups) || !reflect.DeepEqual(with.Traces, without.Traces) {
		t.Errorf("grouping changed with a matter in the store:\nwith    %+v\nwithout %+v", with.Groups, without.Groups)
	}
}
