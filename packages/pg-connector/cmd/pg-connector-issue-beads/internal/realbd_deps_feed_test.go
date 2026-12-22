//go:build contract

package internal

import (
	"encoding/json"
	"reflect"
	"sort"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/ledger"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
)

// listedState is what the list-and-diff path sees for one issue: the list
// entity's edges and the connector's list fingerprint (as the umbrella's
// `list --fingerprints` computes it), plus the one-level edges of `show`.
type listedState struct {
	listDeps []schema.IssueDependency
	showDeps []schema.IssueDependency
	fp       string
}

func sortedDeps(in []schema.IssueDependency) []schema.IssueDependency {
	out := append([]schema.IssueDependency{}, in...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].ID != out[j].ID {
			return out[i].ID < out[j].ID
		}
		return out[i].Type < out[j].Type
	})
	return out
}

func (f *depFixture) listedState(id string) listedState {
	f.t.Helper()
	res, err := f.b.List(f.ctx, schema.QueryExpr{"list --all"}, false, nil)
	if err != nil {
		f.t.Fatalf("List: %v", err)
	}
	for _, e := range res.Entities {
		if e.ID != id {
			continue
		}
		raw, err := json.Marshal(e)
		if err != nil {
			f.t.Fatal(err)
		}
		fp, err := ledger.CanonicalHashExcluding(raw, res.FingerprintExcludes)
		if err != nil {
			f.t.Fatal(err)
		}
		shown, err := f.b.Show(f.ctx, id)
		if err != nil {
			f.t.Fatalf("Show %s: %v", id, err)
		}
		return listedState{listDeps: sortedDeps(e.Deps), showDeps: sortedDeps(shown.Deps), fp: fp}
	}
	f.t.Fatalf("issue %s not in the list result", id)
	return listedState{}
}

// TestRealBD_DepEdgeChanges_MoveListFingerprintAndShowDeps pins, against a real
// bd, the two facts the pg-desk change feed rests on for a dependency edge
// change on the dependent issue: the issue's list fingerprint moves (so it is
// re-read), and the re-read `show` edges are the expected set (so the
// classifier sees a different (id, type) edge set and reports deps_changed).
// The four movements: an edge added, an edge removed, one blocker swapped for
// another, and an edge's type changed on the same pair. The list entity must
// carry the same edges as show, so the fingerprint reflects edge identity and
// not just the edge count.
func TestRealBD_DepEdgeChanges_MoveListFingerprintAndShowDeps(t *testing.T) {
	f := newDepFixture(t)
	dependent := f.newIssue("feed dependent")
	b1, b2 := f.newIssue("feed blocker 1"), f.newIssue("feed blocker 2")

	dep := func(id, typ string) schema.IssueDependency { return schema.IssueDependency{ID: id, Type: typ} }
	steps := []struct {
		name   string
		mutate func()
		want   []schema.IssueDependency
	}{
		{
			"edge added", func() { f.write("dep_add", dependent, b1, "blocks") },
			[]schema.IssueDependency{dep(b1, "blocks")},
		},
		{"blocker swapped", func() {
			f.write("dep_add", dependent, b2, "blocks")
			f.write("dep_remove", dependent, b1, "blocks")
		}, []schema.IssueDependency{dep(b2, "blocks")}},
		{"type changed", func() {
			// bd refuses a retype in place: remove the old type, then add.
			f.write("dep_remove", dependent, b2, "blocks")
			f.write("dep_add", dependent, b2, "related")
		}, []schema.IssueDependency{dep(b2, "related")}},
		{
			"edge removed", func() { f.write("dep_remove", dependent, b2, "related") },
			[]schema.IssueDependency{},
		},
	}

	prev := f.listedState(dependent)
	if len(prev.listDeps) != 0 || len(prev.showDeps) != 0 {
		t.Fatalf("fresh issue has edges: list %+v show %+v", prev.listDeps, prev.showDeps)
	}
	for _, s := range steps {
		s.mutate()
		cur := f.listedState(dependent)
		if cur.fp == prev.fp {
			t.Errorf("%s: list fingerprint did not move", s.name)
		}
		if !reflect.DeepEqual(cur.showDeps, s.want) {
			t.Errorf("%s: show deps = %+v, want %+v", s.name, cur.showDeps, s.want)
		}
		if !reflect.DeepEqual(cur.listDeps, s.want) {
			t.Errorf("%s: list deps = %+v, want %+v", s.name, cur.listDeps, s.want)
		}
		prev = cur
	}
}
