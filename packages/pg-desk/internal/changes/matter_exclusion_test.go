package changes

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/gather"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matter"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// meOldAt is long before every engine clock here: the matter is due for
// every age rule a walk applies.
const meOldAt = "2026-09-01T00:00:00Z"

// meSeedMatter stores open, never-hydrated matter 1 of repo o/r, including
// issue bd-1.
func meSeedMatter(t *testing.T, st *store.Store) {
	t.Helper()
	f := matter.Facts{
		Title: "ship ABC-9", Status: "open", CreatedAt: meOldAt, CreatedBy: "example-actor",
		Links: []matter.Link{{Relation: matter.RelIncludes, Target: matter.Target{Type: "issue", ID: "bd-1"}}},
	}
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	st.SeedMatterForTest(t, "o/r", 1, b, true, meOldAt, matter.LinkRows(f)...)
}

// meMatterRecords counts the change_log rows of type matter.
func meMatterRecords(t *testing.T, st *store.Store) int {
	t.Helper()
	rows, err := st.ListChangesAfter(context.Background(), store.EntityTypeMatter, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	return len(rows)
}

// INV-MATTER-23: an open, never-hydrated matter yields no entry in the
// change-flow observation (no type of its own, no active count, no due
// backlog) and leaves every other type's figures as they were.
func TestObserveSkipsMatter(t *testing.T) {
	st := seedObserve(t)
	before, err := Observe(context.Background(), st, observeNow, 6*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	meSeedMatter(t, st)
	after, err := Observe(context.Background(), st, observeNow, 6*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, tf := range after.Types {
		if tf.Type == store.EntityTypeMatter {
			t.Fatalf("Observe reported a matter type: %+v", tf)
		}
	}
	if !reflect.DeepEqual(before, after) {
		t.Errorf("Observe changed with a matter in the store:\nbefore %+v\nafter  %+v", before, after)
	}
}

// meWalk runs one walk over a fresh fixture, with or without the matter, and
// returns its output and effects as one comparable string.
type meWalk struct {
	name string
	run  func(t *testing.T, withMatter bool) string
}

// INV-MATTER-22: each walk of this package that reads the entity table gives
// the same output and effects with a matter in the store as without one.
// Where a walk takes an entity type, it is handed the type matter itself, the
// strongest case: even a walk asked for that type finds no matter row.
//
// Negative controls (fail without the listing default): diffListed, sweep,
// reconcileLocal, resetReplay. Regression guards (the walk type-filters to
// issue or skips a NULL backend before a matter could count): unflaggedInstance,
// recordListedUnflagged, OwningEntityIDs, OrphanEntities.
func TestWalksSkipMatter(t *testing.T) {
	walks := []meWalk{
		{"diffListed (the issue poll's listing diff)", func(t *testing.T, withMatter bool) string {
			e, st, _ := newListEngine(t, "open")
			if withMatter {
				meSeedMatter(t, st)
			}
			got, err := e.diffListed(context.Background(), store.EntityTypeMatter, []queryRun{{query: "open", res: listing("1=F1")}})
			var out []string
			for _, le := range got {
				out = append(out, le.id+"="+string(le.change))
			}
			return fmt.Sprintf("%v %v", out, err)
		}},
		{"sweep (the remote age sweep)", func(t *testing.T, withMatter bool) string {
			e, st, h := newListEngine(t, "open")
			if withMatter {
				meSeedMatter(t, st)
			}
			err := e.sweep(context.Background(), store.EntityTypeMatter, &pollState{hydrated: map[string]error{}}, &budget{left: 1000}, nil)
			return fmt.Sprintf("hydrated %v err %v matter records %d", h.calls, err, meMatterRecords(t, st)-btoi(withMatter))
		}},
		{"reconcileLocal (the local reconcile tier)", func(t *testing.T, withMatter bool) string {
			e, st, h := newListEngine(t, "open")
			if withMatter {
				meSeedMatter(t, st)
			}
			err := e.reconcileLocal(context.Background(), store.EntityTypeMatter, &pollState{hydrated: map[string]error{}})
			return fmt.Sprintf("hydrated %v err %v matter records %d", h.calls, err, meMatterRecords(t, st)-btoi(withMatter))
		}},
		{"resetReplay (the --reset replay)", func(t *testing.T, withMatter bool) string {
			e, st, h := newListEngine(t, "open")
			if withMatter {
				meSeedMatter(t, st)
			}
			err := e.resetReplay(context.Background(), store.EntityTypeMatter, &pollState{hydrated: map[string]error{}})
			return fmt.Sprintf("hydrated %v err %v", h.calls, err)
		}},
		{"unflaggedInstance (owning unflagged-member count)", func(t *testing.T, withMatter bool) string {
			m := &fakeMembers{lists: map[string]gather.MemberList{"mine": members("1", "bd-1")}}
			f := newUnflaggedFixture(t, m, "mine")
			if withMatter {
				meSeedMatter(t, f.st)
			}
			st := &pollState{hydrated: map[string]error{}, notes: map[string][]string{}}
			err := f.eng.unflaggedInstance(context.Background(), "issue", feedInst, st)
			rec, found := unflaggedCount(t, f.st, feedInst)
			return fmt.Sprintf("count %d found %v err %v side %v", rec.Count, found, err, st.side)
		}},
		{"recordListedUnflagged (listed unflagged-member count)", func(t *testing.T, withMatter bool) string {
			e, st := newListedUnflaggedEngine(t, "open")
			seedListedSet(t, st, "open", "1", "bd-1")
			if withMatter {
				meSeedMatter(t, st)
			}
			ps := recordListed(t, e, "open")
			rec, found := unflaggedCount(t, st, "beads-a")
			return fmt.Sprintf("count %d found %v side %v", rec.Count, found, ps.side)
		}},
		{"OwningEntityIDs (owning held and watched sets)", func(t *testing.T, withMatter bool) string {
			st := store.OpenNewSchemaForTest(t)
			seedHeld(t, st, "J-1", feedInst, boolp(true))
			if withMatter {
				meSeedMatter(t, st)
			}
			watched, all := OwningEntityIDs(context.Background(), st, store.EntityTypeMatter, map[string]bool{feedInst: true, "": true})
			w2, a2 := OwningEntityIDs(context.Background(), st, "issue", map[string]bool{feedInst: true})
			return fmt.Sprintf("%v %v %v %v", sortedKeys(watched), sortedKeys(all), sortedKeys(w2), sortedKeys(a2))
		}},
		{"OrphanEntities (orphan reads)", func(t *testing.T, withMatter bool) string {
			st := store.OpenNewSchemaForTest(t)
			cfg := &config.Config{Repos: []config.RepoConfig{{Remote: "o/r"}}}
			cfg.Watch.Issue.Queries = []string{"open"}
			seedHeld(t, st, "bd-9", "beads-a", boolp(true))
			if withMatter {
				meSeedMatter(t, st)
			}
			got, err := OrphanEntities(context.Background(), st, cfg)
			var ids []string
			for _, e := range got {
				ids = append(ids, e.EntityType+":"+e.EntityID)
			}
			return fmt.Sprintf("%v %v", ids, err)
		}},
	}
	for _, w := range walks {
		t.Run(w.name, func(t *testing.T) {
			without := w.run(t, false)
			with := w.run(t, true)
			if with != without {
				t.Errorf("with a matter in the store:\n  %s\nwithout:\n  %s", with, without)
			}
		})
	}
}

// btoi is 1 for true: the matter's own matter_created record, subtracted so
// only records a walk appended are compared.
func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
