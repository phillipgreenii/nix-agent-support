package store

import (
	"context"
	"reflect"
	"testing"
)

// meSeed fills a store with one pull request, one issue whose derived source
// link names matter 1, and open matter 1, which includes both. It returns the
// store with the matter in place.
func meSeed(t *testing.T) *Store {
	t.Helper()
	s := OpenForTest(t)
	ctx := context.Background()
	for _, e := range []Entity{
		{Repo: mtRepo, EntityType: "pr", EntityID: "acme/api#5", Facts: `{"pr_show":{"title":"p"}}`, AsOf: mtAt, ContentHash: "h"},
		{Repo: mtRepo, EntityType: "issue", EntityID: "ABC-9", Facts: `{"issue_show":{"title":"i"}}`, AsOf: mtAt, ContentHash: "h"},
	} {
		if _, err := s.WriteEntityWithLog(ctx, e, 0, []string{"reconcile"}, "sync", mtAt); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ReplaceDerivedXrefs(ctx, mtRepo, "issue", "ABC-9", []XrefLink{{
		Repo: mtRepo, FromType: "issue", FromID: "ABC-9", ToType: EntityTypeMatter, ToID: "1",
		Relation: "source", Origin: "derived:source-entity", FirstSeen: mtAt, LastConfirmed: mtAt,
	}}); err != nil {
		t.Fatal(err)
	}
	s.SeedMatterForTest(
		t, mtRepo, 0, mtFacts("m"), true, mtAt,
		XrefLink{ToType: "pr", ToID: "acme/api#5", Relation: "includes"},
		XrefLink{ToType: "issue", ToID: "ABC-9", Relation: "includes"},
	)
	return s
}

func meKeys(es []Entity) []string {
	var out []string
	for _, e := range es {
		out = append(out, e.EntityType+":"+e.EntityID)
	}
	return out
}

// INV-MATTER-22: the store's listings of entity rows, which every all-entity
// walk reads, skip a matter row (so a walk added later inherits the skip), and
// the repository link listing skips a row with a matter end; CountEntities,
// behind status's entity count, still counts it, and the matter verbs' own
// reads still see it.
func TestListingsSkipMatter(t *testing.T) {
	ctx := context.Background()
	s := meSeed(t)
	want := []string{"issue:ABC-9", "pr:acme/api#5"}

	listings := map[string]func() ([]Entity, error){
		"ListEntities":         func() ([]Entity, error) { return s.ListEntities(ctx) },
		"ListEntityFlow":       func() ([]Entity, error) { return s.ListEntityFlow(ctx) },
		"ListEntitiesForFocus": func() ([]Entity, error) { return s.ListEntitiesForFocus(ctx) },
		"ListEntitiesForFocus fallback": func() ([]Entity, error) {
			// An older stored projection shape sends the read to ListEntities.
			if err := s.SetMeta(ctx, entityFocusShapeKey, "0"); err != nil {
				return nil, err
			}
			defer func() { _ = s.SetMeta(ctx, entityFocusShapeKey, "") }()
			return s.ListEntitiesForFocus(ctx)
		},
	}
	for name, list := range listings {
		t.Run(name, func(t *testing.T) {
			got, err := list()
			if err != nil {
				t.Fatal(err)
			}
			if keys := meKeys(got); !reflect.DeepEqual(keys, want) {
				t.Errorf("%s = %v, want %v (no matter)", name, keys, want)
			}
		})
	}

	t.Run("ListXrefLinksForRepo", func(t *testing.T) {
		links, err := s.ListXrefLinksForRepo(ctx, mtRepo)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range links {
			if l.FromType == EntityTypeMatter || l.ToType == EntityTypeMatter {
				t.Errorf("repository link listing returned a matter end: %+v", l)
			}
		}
	})

	t.Run("CountEntities counts the matter", func(t *testing.T) {
		n, err := s.CountEntities(ctx)
		if err != nil || n != 3 {
			t.Fatalf("CountEntities = %d, %v; want 3 (two items and the matter)", n, err)
		}
	})

	t.Run("matter reads still see it", func(t *testing.T) {
		ms, err := s.ListMatters(ctx, mtRepo)
		if err != nil || len(ms) != 1 {
			t.Fatalf("ListMatters = %v, %v", meKeys(ms), err)
		}
		if _, found, err := s.GetEntity(ctx, mtRepo, EntityTypeMatter, "1"); err != nil || !found {
			t.Fatalf("GetEntity(matter 1) found=%v err=%v", found, err)
		}
		if rows, err := s.ListXrefLinksFrom(ctx, mtRepo, EntityTypeMatter, "1"); err != nil || len(rows) != 2 {
			t.Errorf("matter rows = %+v, want its two includes", rows)
		}
		if to, err := s.ListXrefLinksTo(ctx, mtRepo, EntityTypeMatter, "1"); err != nil || len(to) != 1 {
			t.Errorf("links to the matter = %+v, %v; want the issue's source link", to, err)
		}
	})
}

// INV-MATTER-21: a matter write, a create and an update alike, appends no
// change-log record to the pull requests and issues it includes.
func TestMatterWriteAppendsNothingOnMembers(t *testing.T) {
	ctx := context.Background()
	s := meSeed(t)
	count := func(typ, id string) int {
		t.Helper()
		recs, err := s.ListEntityHistory(ctx, mtRepo, typ, id, 0)
		if err != nil {
			t.Fatal(err)
		}
		return len(recs)
	}
	// meSeed's create already ran: each member holds only its own seed record.
	if pr, is := count("pr", "acme/api#5"), count("issue", "ABC-9"); pr != 1 || is != 1 {
		t.Fatalf("after create: pr records %d, issue records %d; want 1 and 1", pr, is)
	}
	mtWrite(t, s, MatterWrite{
		ID: 1, ExpectedVersion: 1, Facts: mtFacts("renamed"), Kind: "matter_updated", Active: true, At: mtAt2,
		Links: []XrefLink{{ToType: "pr", ToID: "acme/api#5", Relation: "includes"}},
	})
	if pr, is := count("pr", "acme/api#5"), count("issue", "ABC-9"); pr != 1 || is != 1 {
		t.Errorf("after update: pr records %d, issue records %d; want 1 and 1", pr, is)
	}
	if got := len(mtHistory(t, s, "1")); got != 2 {
		t.Errorf("matter records = %d, want 2 (created, updated)", got)
	}
}
