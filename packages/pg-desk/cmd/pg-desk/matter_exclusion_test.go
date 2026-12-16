package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matter"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

const meAt = "2026-09-01T00:00:00Z"

// meSeedMatter stores open, never-hydrated matter 1 of repo including the
// given members.
func meSeedMatter(t *testing.T, st *store.Store, repo string, members ...matter.Target) {
	t.Helper()
	f := matter.Facts{Title: "ship ABC-9", Status: "open", CreatedAt: meAt, CreatedBy: "example-actor"}
	for _, m := range members {
		f.Links = append(f.Links, matter.Link{Relation: matter.RelIncludes, Target: m})
	}
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	st.SeedMatterForTest(t, repo, 1, b, true, meAt, matter.LinkRows(f)...)
}

// meSeedItems stores issue bd-1, Jira issue ABC-9 and pr o/r#5 of repo o/r,
// each with one record.
func meSeedItems(t *testing.T, st *store.Store) {
	t.Helper()
	for _, e := range []store.Entity{
		{Repo: "o/r", EntityType: "issue", EntityID: "ABC-9", Facts: `{"issue_show":{"id":"ABC-9","title":"jira","state":"open"}}`},
		{Repo: "o/r", EntityType: "issue", EntityID: "bd-1", Facts: `{"issue_show":{"id":"bd-1","title":"bead","state":"open"}}`},
		{Repo: "o/r", EntityType: "pr", EntityID: "o/r#5", Facts: `{"pr_show":{"title":"p","state":"open"}}`},
	} {
		e.AsOf, e.ContentHash = meAt, "h"
		if _, err := st.WriteEntityStateWithLog(context.Background(), e, 0, meAt, true, []string{"reconcile"}, "sync", meAt); err != nil {
			t.Fatal(err)
		}
	}
}

var meMembers = []matter.Target{{Type: "issue", ID: "bd-1"}, {Type: "issue", ID: "ABC-9"}, {Type: "pr", ID: "o/r#5"}}

// INV-MATTER-22: each walk of the command layer that reads the entity table
// gives the same output and effects with a matter in the store as without
// one. A walk that takes an entity type is handed the type matter too.
//
// Negative controls: typedOpenList with type matter, focusProbeEntity. The
// other rows are regression guards (each type-filters to issue or pr, or reads
// interpretations only, before a matter could reach it).
func TestWalksSkipMatter(t *testing.T) {
	ctx := context.Background()
	cfg := openTestConfig("o/r")
	cfg.TicketPatterns = []string{`[A-Z]+-\d+`}
	cfg.Watch.Issue.Queries = []string{"open"}
	walks := []struct {
		name string
		run  func(t *testing.T, st *store.Store) string
		// prOnly keeps only the pull request of the seeded items, so the
		// matter would be the first stored entity.
		prOnly bool
	}{
		{"typedOpenList (the typed open list), type matter", func(t *testing.T, st *store.Store) string {
			rows, err := typedOpenList(ctx, st, cfg, store.EntityTypeMatter, openFlags{})
			return fmt.Sprintf("%+v %v", rows, err)
		}, false},
		{"typedOpenList (the typed open list), type issue", func(t *testing.T, st *store.Store) string {
			rows, err := typedOpenList(ctx, st, cfg, entityTypeIssue, openFlags{})
			return fmt.Sprintf("%+v %v", rows, err)
		}, false},
		{"buildOpenRows (the bare open)", func(t *testing.T, st *store.Store) string {
			mine, team, err := buildOpenRows(ctx, st, cfg)
			return fmt.Sprintf("%+v %+v %v", mine, team, err)
		}, false},
		{"backfillBackend (issue backfill-backend)", func(t *testing.T, st *store.Store) string {
			bcfg := *cfg
			bcfg.AgentTrackerBackend = "beads-a"
			var out, errw bytes.Buffer
			res, err := backfillBackend(ctx, &bcfg, st, nil, &out, &errw)
			return fmt.Sprintf("%+v %v %q %q", res, err, out.String(), errw.String())
		}, false},
		{"doctorIssueStatusCategory (Jira status-category count)", func(t *testing.T, st *store.Store) string {
			var w bytes.Buffer
			doctorIssueStatusCategory(ctx, &w, st, cfg)
			return w.String()
		}, false},
		{"doctorIssueGates (issue change-flow gates and reports)", func(t *testing.T, st *store.Store) string {
			var w bytes.Buffer
			var failures []string
			doctorIssueGates(ctx, &w, st, cfg, time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC), &failures)
			return fmt.Sprintf("%s %v", w.String(), failures)
		}, false},
		{"baselineOpenMembers (members keeping a baseline open)", func(t *testing.T, st *store.Store) string {
			if err := st.SetMeta(ctx, "change_flow.watchset.issue.open", `["1","bd-1","bd-9"]`); err != nil {
				t.Fatal(err)
			}
			return baselineOpenMembers(ctx, st, "open")
		}, false},
		{"focusProbeEntity (the focus view-contract probe's entity)", func(t *testing.T, st *store.Store) string {
			typ, id, found, err := focusProbeEntity(ctx, st, "o/r")
			return fmt.Sprintf("%s:%s %v %v", typ, id, found, err)
		}, true},
	}
	for _, w := range walks {
		t.Run(w.name, func(t *testing.T) {
			run := func(withMatter bool) string {
				st := store.OpenNewSchemaForTest(t)
				meSeedItems(t, st)
				if w.prOnly {
					st.ExecForTest(t, `DELETE FROM entity WHERE entity_type = 'issue'`)
				}
				if withMatter {
					meSeedMatter(t, st, "o/r", meMembers...)
				}
				return w.run(t, st)
			}
			without, with := run(false), run(true)
			if with != without {
				t.Errorf("with a matter in the store:\n  %s\nwithout:\n  %s", with, without)
			}
		})
	}
}

// INV-MATTER-25: `issue show --refresh` refreshes every stored linked entity
// but a matter end: no connector call and no hydration for the matter that
// includes the issue.
func TestShowRefreshSkipsMatter(t *testing.T) {
	f := newRefreshFixture(t)
	f.showIssue("bd-1", "2026-09-30T00:00:00Z")
	if _, err := f.seed.WriteEntityWithLog(context.Background(), store.Entity{Repo: "o/r", EntityType: "issue", EntityID: "bd-1", Facts: `{}`, AsOf: meAt},
		0, []string{"created"}, "sync", meAt); err != nil {
		t.Fatal(err)
	}
	meSeedMatter(t, f.seed, "o/r", matter.Target{Type: "issue", ID: "bd-1"})

	_, stderr, err := runTypedShowCmd(t, "issue", "bd-1", "--refresh", "--json")
	if err != nil {
		t.Fatalf("show --refresh: %v (stderr %q)", err, stderr)
	}
	if strings.Contains(stderr, store.EntityTypeMatter) {
		t.Errorf("show --refresh tried the matter: stderr %q", stderr)
	}
	calls, _ := os.ReadFile(filepath.Join(f.dir, "calls.log"))
	if strings.Contains(string(calls), store.EntityTypeMatter) || !strings.Contains(string(calls), "issue show bd-1") {
		t.Errorf("pg-connector calls:\n%s", calls)
	}
	m, found, err := f.seed.GetEntity(context.Background(), "o/r", store.EntityTypeMatter, "1")
	if err != nil || !found || m.HydratedAt != "" || m.Version != 1 {
		t.Errorf("matter after refresh = %+v found=%v err=%v; want version 1, never hydrated", m, found, err)
	}
}
