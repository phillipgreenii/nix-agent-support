package matter

import (
	"reflect"
	"testing"
)

// INV-MATTER-15: adding what is present reports no change; INV-MATTER-16:
// removing what is absent reports no change; INV-MATTER-5, INV-MATTER-6:
// tags sorted and unique, refs unique by URL.
func TestLinkSetOps(t *testing.T) {
	var f Facts
	l := Link{Relation: RelIncludes, Target: Target{Type: "pr", ID: "123"}}
	if !f.AddLink(l) || f.AddLink(l) {
		t.Fatal("AddLink: want true then false")
	}
	if f.RemoveLink(Link{Relation: RelIncludes, Target: Target{Type: "pr", ID: "9"}}) {
		t.Fatal("RemoveLink of absent returned true")
	}
	if !f.RemoveLink(l) || f.RemoveLink(l) || len(f.Links) != 0 {
		t.Fatal("RemoveLink: want true then false")
	}

	for _, tag := range []string{"q4", "ops", "ops", "a"} {
		f.AddTag(tag)
	}
	if !reflect.DeepEqual(f.Tags, []string{"a", "ops", "q4"}) {
		t.Fatalf("tags = %v", f.Tags)
	}
	if f.AddTag("ops") || f.RemoveTag("zzz") || !f.RemoveTag("ops") || f.RemoveTag("ops") {
		t.Fatal("tag change flags wrong")
	}

	r := ExternalRef{URL: "https://example.com/x", Label: "x"}
	if !f.AddRef(r) || f.AddRef(ExternalRef{URL: r.URL, Label: "other"}) {
		t.Fatal("AddRef: want true then false")
	}
	if f.ExternalRefs[0].Label != "x" {
		t.Fatal("stored label not kept")
	}
	if f.RemoveRef("https://example.com/none") || !f.RemoveRef(r.URL) || len(f.ExternalRefs) != 0 {
		t.Fatal("RemoveRef flags wrong")
	}
}

// INV-MATTER-11, INV-MATTER-15, INV-MATTER-16: at most one parent; setting
// the same one changes nothing; nil removes.
func TestSetParent(t *testing.T) {
	var f Facts
	p4, p5 := ID(4), ID(5)
	if f.SetParent(nil) {
		t.Fatal("clearing absent parent reported change")
	}
	if !f.SetParent(&p4) || f.SetParent(&p4) {
		t.Fatal("SetParent same value: want true then false")
	}
	if !f.SetParent(&p5) {
		t.Fatal("changing parent reported no change")
	}
	var parents []Link
	for _, l := range f.Links {
		if l.Relation == RelParent {
			parents = append(parents, l)
		}
	}
	if len(parents) != 1 || parents[0].Target != (Target{"matter", "5"}) {
		t.Fatalf("parents = %v", parents)
	}
	f.AddLink(Link{Relation: RelIncludes, Target: Target{Type: "pr", ID: "1"}})
	if !f.SetParent(nil) || len(f.Links) != 1 || f.Links[0].Relation != RelIncludes {
		t.Fatalf("after clear: %v", f.Links)
	}
}

// INV-MATTER-14: a related pair is owned by the lower id.
func TestCanonicalRelated(t *testing.T) {
	for _, c := range [][2]ID{{9, 4}, {4, 9}} {
		o, other := CanonicalRelated(c[0], c[1])
		if o != 4 || other != 9 {
			t.Errorf("CanonicalRelated(%v,%v) = %v,%v", c[0], c[1], o, other)
		}
	}
}

// INV-MATTER-12: derived rows are one stub per link.
func TestLinkRows(t *testing.T) {
	f := openFacts()
	rows := LinkRows(f)
	if len(rows) != len(f.Links) {
		t.Fatalf("rows = %d", len(rows))
	}
	for i, r := range rows {
		l := f.Links[i]
		if r.ToType != l.Target.Type || r.ToID != l.Target.ID || r.Relation != string(l.Relation) || r.Evidence != "facts" {
			t.Errorf("row %d = %+v", i, r)
		}
		if r.Repo != "" || r.FromID != "" || r.FromType != "" || r.Origin != "" {
			t.Errorf("row %d carries store fields: %+v", i, r)
		}
	}
	if len(LinkRows(Facts{})) != 0 {
		t.Fatal("rows for no links")
	}
}
