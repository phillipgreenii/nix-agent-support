package focus

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matter"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// meFixture is a focus fixture with a PR, a planable bead working it, and,
// when withMatter, open matter 1 including both.
func meFixture(t *testing.T, withMatter bool) (*fixture, Key, Key) {
	t.Helper()
	f := newFixture(t)
	pr := f.pr("7", prSpec{ownership: "mine"})
	bead := f.labelledBead("bd-1")
	f.link(bead, pr, relationWork)
	if withMatter {
		m := matter.Facts{Title: "ship ABC-9", Status: "open", CreatedAt: fixtureAt, CreatedBy: "example-actor", Links: []matter.Link{
			{Relation: matter.RelIncludes, Target: matter.Target{Type: pr.Type, ID: pr.ID}},
			{Relation: matter.RelIncludes, Target: matter.Target{Type: bead.Type, ID: bead.ID}},
		}}
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		f.st.SeedMatterForTest(t, testRepo, 1, b, true, fixtureAt, matter.LinkRows(m)...)
	}
	return f, pr, bead
}

// INV-MATTER-22: the focus rank's load (entities, interpretations,
// annotations and links) and `select --repair`'s candidate list are the same
// with a matter in the store as without one.
func TestWalksSkipMatter(t *testing.T) {
	walks := []struct {
		name string
		run  func(t *testing.T, withMatter bool) string
	}{
		{"Load (the focus rank's load)", func(t *testing.T, withMatter bool) string {
			f, _, _ := meFixture(t, withMatter)
			in := f.inputs()
			return meInputs(in) + fmt.Sprintf(" | %v", Candidates(in))
		}},
		{"LoadForHealth (the focus health load)", func(t *testing.T, withMatter bool) string {
			f, _, _ := meFixture(t, withMatter)
			_ = f.inputs() // flush the derived links
			in, err := LoadForHealth(context.Background(), f.st, f.cfg, testRepo, fixtureNow)
			if err != nil {
				t.Fatal(err)
			}
			return meInputs(in)
		}},
		{"Repair (focus select --repair)", func(t *testing.T, withMatter bool) string {
			f, pr, _ := meFixture(t, withMatter)
			lockRows(t, f, "2026-10-09", pr)
			res, err := Repair(context.Background(), lockDeps(t, f), true)
			return fmt.Sprintf("%+v %v", res, err)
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

// meInputs renders the store-derived parts of in (not the config pointer).
func meInputs(in Inputs) string {
	for k := range in.Entities {
		if k.Type == store.EntityTypeMatter {
			return "loaded a matter: " + k.ID
		}
	}
	return fmt.Sprintf("entities %+v interps %+v annotations %v links %+v plan %v absorbed %v",
		in.Entities, in.Interps, in.Annotations, in.Links, in.PlanKeys, in.Absorbed)
}
