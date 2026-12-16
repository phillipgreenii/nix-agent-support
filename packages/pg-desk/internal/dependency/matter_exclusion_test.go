package dependency

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matter"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// meSeedMatter stores open matter 1 including every member given.
func meSeedMatter(t *testing.T, st *store.Store, members ...matter.Target) {
	t.Helper()
	f := matter.Facts{Title: "ship ABC-9", Status: "open", CreatedAt: "2026-10-01T00:00:00Z", CreatedBy: "example-actor"}
	for _, m := range members {
		f.Links = append(f.Links, matter.Link{Relation: matter.RelIncludes, Target: m})
	}
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	st.SeedMatterForTest(t, testRepo, 1, b, true, "2026-10-01T00:00:00Z", matter.LinkRows(f)...)
}

// INV-MATTER-22: the pull-request dependency index and the issue dependents
// index are the same with a matter in the store as without one.
//
// Both rows are regression guards: each index type-filters (pr, issue) before
// a matter could reach it.
func TestWalksSkipMatter(t *testing.T) {
	walks := []struct {
		name string
		run  func(t *testing.T, withMatter bool) string
	}{
		{"(*Context).index (the pull-request dependency index)", func(t *testing.T, withMatter bool) string {
			st := store.OpenNewSchemaForTest(t)
			putPR(t, st, "acme/api#1", "open", "a", "main", false)
			putPR(t, st, "acme/api#2", "open", "b", "a", false)
			if withMatter {
				meSeedMatter(t, st, matter.Target{Type: "pr", ID: "acme/api#1"}, matter.Target{Type: "pr", ID: "acme/api#2"})
			}
			c := &Context{Reader: st, Repo: testRepo}
			if err := c.index(context.Background()); err != nil {
				t.Fatal(err)
			}
			rows := map[string]prRow{}
			for id, p := range c.prs {
				rows[id] = *p
			}
			return fmt.Sprintf("%v base %d head %d", rows, len(c.byBase), len(c.byHead))
		}},
		{"NewIssueDependents (the issue dependents index)", func(t *testing.T, withMatter bool) string {
			st := store.OpenNewSchemaForTest(t)
			putIssue(t, st, "bd-1", "open", true, `[]`)
			putIssue(t, st, "bd-2", "open", true, "", [2]string{"bd-1", "blocks"})
			if withMatter {
				meSeedMatter(t, st, matter.Target{Type: "issue", ID: "bd-1"}, matter.Target{Type: "issue", ID: "bd-2"})
			}
			x := mustIndex(t, st, terminalByState)
			return fmt.Sprintf("%v %v %v", x.DependentsOf("bd-1"), x.Available("bd-1"), x.Available("1"))
		}},
	}
	for _, w := range walks {
		t.Run(w.name, func(t *testing.T) {
			without, with := w.run(t, false), w.run(t, true)
			if !reflect.DeepEqual(with, without) {
				t.Errorf("with a matter in the store:\n  %s\nwithout:\n  %s", with, without)
			}
		})
	}
}
