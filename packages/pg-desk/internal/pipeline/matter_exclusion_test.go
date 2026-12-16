package pipeline

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/gather"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matter"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

const meAt = "2026-09-16T00:00:00Z"

// meSeedMatter stores open matter 1 of ecRepo including issueID.
func meSeedMatter(t *testing.T, st *store.Store, issueID string) {
	t.Helper()
	f := matter.Facts{
		Title: "ship ABC-9", Status: "open", CreatedAt: meAt, CreatedBy: "example-actor",
		Links: []matter.Link{{Relation: matter.RelIncludes, Target: matter.Target{Type: "issue", ID: issueID}}},
	}
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	st.SeedMatterForTest(t, ecRepo, 1, b, true, meAt, matter.LinkRows(f)...)
}

// meMatterRows is every change_log row of type matter.
func meMatterRows(t *testing.T, st *store.Store) []store.ChangeRecord {
	t.Helper()
	rows, err := st.ListChangesAfter(context.Background(), store.EntityTypeMatter, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func meAssertOnlyCreated(t *testing.T, st *store.Store, step string) {
	t.Helper()
	rows := meMatterRows(t, st)
	if len(rows) != 1 || len(rows[0].Kinds) != 1 || rows[0].Kinds[0] != "matter_created" {
		t.Errorf("%s: matter change_log rows = %+v, want only its own matter_created", step, rows)
	}
}

// INV-MATTER-25 and INV-MATTER-21: a change to a member through a hydration
// or a feed row, and a bead gaining or losing its source link to a matter,
// append no change_log row of type matter.
func TestPipelineAppendsNothingOnMatter(t *testing.T) {
	t.Run("member change through entity_change", func(t *testing.T) {
		var gerr error
		res := ecIssue(t, "open", "me", meAt, nil)
		p := ecPipeline(t, &res, &gerr)
		mustRun(t, p, "issue", "i-1", gather.ChangeAdded, EntityChangeOptions{})
		meSeedMatter(t, p.store, "i-1")

		res = ecIssue(t, "closed", "me", "2026-09-16T01:00:00Z", nil)
		r := mustRun(t, p, "issue", "i-1", gather.ChangeChanged, EntityChangeOptions{})
		if len(r.Kinds) == 0 {
			t.Fatalf("the member's change classified nothing: %+v", r)
		}
		meAssertOnlyCreated(t, p.store, "after the member's change")
	})

	t.Run("member change through feed_row", func(t *testing.T) {
		p, g := frPipeline(t)
		g.result = ecIssue(t, "open", "me", meAt, nil)
		frIngest(t, p, frRow(1, "i-1", "added"))
		meSeedMatter(t, p.store, "i-1")

		frIngest(t, p, frRow(2, "i-1", "title_changed"))
		meAssertOnlyCreated(t, p.store, "after the member's feed row")
	})

	t.Run("bead loses its source link", func(t *testing.T) {
		var gerr error
		res := ecIssue(t, "open", "me", meAt, nil)
		p := ecPipeline(t, &res, &gerr)
		mustRun(t, p, "issue", "i-1", gather.ChangeAdded, EntityChangeOptions{})
		meSeedMatter(t, p.store, "other")
		// The bead's derived set holds source -> matter:1, as a hydration of
		// metadata naming the matter writes it.
		if err := p.store.ReplaceDerivedXrefs(context.Background(), ecRepo, "issue", "i-1", []store.XrefLink{{
			Repo: ecRepo, FromType: "issue", FromID: "i-1", ToType: store.EntityTypeMatter, ToID: "1",
			Relation: "source", Origin: "derived:source-entity", Evidence: "metadata", FirstSeen: meAt, LastConfirmed: meAt,
		}}); err != nil {
			t.Fatal(err)
		}
		res = ecIssue(t, "open", "me", "2026-09-16T01:00:00Z", map[string]string{"note": "metadata changed"})
		r := mustRun(t, p, "issue", "i-1", gather.ChangeChanged, EntityChangeOptions{})
		if !contains(r.Kinds, "link_changed") {
			t.Fatalf("own kinds = %v, want the bead's link_changed", r.Kinds)
		}
		meAssertOnlyCreated(t, p.store, "after the bead lost its source link")
	})

	t.Run("bead gains a source link", func(t *testing.T) {
		var gerr error
		res := ecIssue(t, "open", "me", meAt, nil)
		p := ecPipeline(t, &res, &gerr)
		mustRun(t, p, "issue", "i-1", gather.ChangeAdded, EntityChangeOptions{})
		meSeedMatter(t, p.store, "other")
		res = ecIssue(t, "open", "me", "2026-09-16T01:00:00Z", map[string]string{"source_type": "matter", "source_id": "1"})
		mustRun(t, p, "issue", "i-1", gather.ChangeChanged, EntityChangeOptions{})
		meAssertOnlyCreated(t, p.store, "after the bead gained its source link")
	})
}

func contains(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}
