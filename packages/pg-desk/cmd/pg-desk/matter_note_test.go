package main

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matter"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// Tests of --note, --clear-note and --actor on add, relate and update, of the
// per-side related links and of add writing the matter's side for a bead that
// points at the matter (docs/behavior/pg-desk/matter.md, "Notes", "Links").
// They drive rootCmd and so run serially.

const (
	nLateAt = "2026-12-16T10:30:00Z"
	nURL    = "https://example.com/design"
)

// callChanges runs one matter call that must exit 0 and returns its changes
// as "<ref> <result>" in order.
func (f *matterFixture) callChanges(args ...string) []string {
	f.t.Helper()
	v := f.ok(args...)
	var out []string
	for _, c := range v.Changes {
		out = append(out, c.Ref+" "+c.Result)
	}
	return out
}

func includesKey(typ, id string) matter.LinkKey {
	return matter.LinkKey{Relation: matter.RelIncludes, Target: matter.Target{Type: typ, ID: id}}
}

func relKey(rel matter.Relation, id string) matter.LinkKey {
	return matter.LinkKey{Relation: rel, Target: matter.Target{Type: matter.EntityType, ID: id}}
}

// linkNote is the note on the link of matter id with key k; the link MUST be
// held.
func (f *matterFixture) linkNote(id int64, k matter.LinkKey) matter.Note {
	f.t.Helper()
	n, ok := f.facts(id).LinkNote(k)
	if !ok {
		f.t.Fatalf("matter %d holds no link %+v: %v", id, k, linkStrings(f.facts(id)))
	}
	return n
}

// INV-MATTER-61, INV-MATTER-62, INV-MATTER-67, INV-MATTER-68: --note on add
// creates the link and its note in one write (added, added), repeats are
// already_present and keep note_by and note_at, new text is updated,
// --clear-note removes it, and clearing an absent note exits 4 and writes
// nothing.
func TestMatterNoteSetReplaceClear(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one")
	k := includesKey("pr", "acme/api#123")

	got := f.callChanges("add", "1", "pr:123", "--note", "the fix")
	if want := []string{"pr:acme/api#123 added", "note:pr:acme/api#123 added"}; !eq(got, want) {
		t.Fatalf("first add: %v, want %v", got, want)
	}
	if f.version(1) != 2 || !eq(f.records(), []string{"1:matter_created", "1:matter_updated"}) {
		t.Errorf("version %d records %v", f.version(1), f.records())
	}
	if n := f.linkNote(1, k); n != (matter.Note{Text: "the fix", By: "example-actor", At: mwAt}) {
		t.Errorf("note = %+v", n)
	}

	matterNow = func() string { return nLateAt }
	got = f.callChanges("add", "1", "pr:123", "--note", "  the fix  ", "--actor", "example-other")
	if want := []string{"pr:acme/api#123 already_present", "note:pr:acme/api#123 already_present"}; !eq(got, want) {
		t.Errorf("repeat: %v, want %v", got, want)
	}
	if n := f.linkNote(1, k); n.By != "example-actor" || n.At != mwAt || f.version(1) != 2 {
		t.Errorf("repeat changed the note %+v or version %d", n, f.version(1))
	}

	got = f.callChanges("add", "1", "pr:123", "--note", "the real fix", "--actor", "example-other")
	if want := []string{"pr:acme/api#123 already_present", "note:pr:acme/api#123 updated"}; !eq(got, want) {
		t.Errorf("replace: %v, want %v", got, want)
	}
	if n := f.linkNote(1, k); n != (matter.Note{Text: "the real fix", By: "example-other", At: nLateAt}) || f.version(1) != 3 {
		t.Errorf("replaced note %+v version %d", n, f.version(1))
	}

	got = f.callChanges("add", "1", "pr:123", "--clear-note")
	if want := []string{"pr:acme/api#123 already_present", "note:pr:acme/api#123 removed"}; !eq(got, want) {
		t.Errorf("clear: %v, want %v", got, want)
	}
	if n := f.linkNote(1, k); n != (matter.Note{}) || f.version(1) != 4 {
		t.Errorf("cleared note %+v version %d", n, f.version(1))
	}
	if e, _ := f.entity(1); strings.Contains(e.Facts, "note") {
		t.Errorf("a cleared note left fields behind: %s", e.Facts)
	}

	n := len(f.records())
	if s := f.fails(4, "add", "1", "pr:123", "--clear-note"); !strings.Contains(s, "no note on pr:acme/api#123 in matter:1") {
		t.Errorf("second clear: %q", s)
	}
	if f.version(1) != 4 || len(f.records()) != n {
		t.Errorf("a refused clear wrote")
	}
}

// INV-MATTER-67, INV-MATTER-68: --note and --clear-note name exactly one
// target: relate and update report the link then the note; every
// multi-target or targetless shape exits 2 with the one-target message;
// create takes neither flag; --clear-note on a target the matter does not
// hold exits 4 and adds nothing.
func TestMatterNoteFlagShapes(t *testing.T) {
	f := newMatterFixture(t)
	for _, title := range []string{"one", "two", "three", "four", "five"} {
		f.ok("create", "--title", title)
	}
	const oneTarget = "applies to the one target this call adds"
	bad := [][]string{
		{"add", "1", "pr:1", "pr:2", "--note", "x"},
		{"relate", "1", "2", "3", "--note", "x"},
		{"update", "1", "--note", "x"},
		{"update", "1", "--title", "t", "--note", "x"},
		{"update", "1", "--no-parent", "--note", "x"},
		{"update", "1", "--add-ref", nURL + "/a", "--add-ref", nURL + "/b", "--note", "x"},
		{"update", "1", "--add-ref", nURL + "/a", "--parent", "4", "--note", "x"},
		{"update", "1", "--remove-ref", nURL + "/a", "--note", "x"},
		{"add", "1", "pr:1", "pr:2", "--clear-note"},
		{"relate", "1", "2", "3", "--clear-note"},
		{"update", "1", "--clear-note"},
		{"update", "1", "--no-parent", "--clear-note"},
		{"update", "1", "--remove-ref", nURL + "/a", "--clear-note"},
		{"update", "1", "--add-ref", nURL + "/a", "--parent", "4", "--clear-note"},
	}
	for _, args := range bad {
		s := f.fails(2, args...)
		if !strings.Contains(s, oneTarget) {
			t.Errorf("matter %v: %q does not say %q", args, s, oneTarget)
		}
		if want := "pg-desk matter " + args[0] + " <n>"; !strings.Contains(s, want) {
			t.Errorf("matter %v: %q has no example for the verb (%q)", args, s, want)
		}
	}
	if s := f.fails(2, "add", "1", "pr:1", "--note", "x", "--clear-note"); !strings.Contains(s, "--note and --clear-note cannot be used together") || strings.Contains(s, "matter:") {
		t.Errorf("note with clear-note: %q", s)
	}
	for _, args := range [][]string{
		{"add", "1", "pr:1", "--note", "x", "--clear-note"},
		{"relate", "1", "2", "--note", "x", "--clear-note"},
		{"update", "1", "--parent", "4", "--note", "x", "--clear-note"},
		{"create", "--title", "x", "--note", "x"},
		{"create", "--title", "x", "--clear-note"},
		{"add", "1", "pr:1", "--note", ""},
		{"add", "1", "pr:1", "--note", "a\nb"},
		{"add", "1", "pr:1", "--note", "~tilde"},
		{"add", "1", "pr:1", "--note", strings.Repeat("é", 121)},
	} {
		f.fails(2, args...)
	}
	if f.counter() != 5 || f.version(1) != 1 || len(f.records()) != 5 {
		t.Fatalf("a refused call wrote: version %d records %v", f.version(1), f.records())
	}

	if got := f.callChanges("relate", "1", "2", "--note", "x"); !eq(got, []string{"matter:2 added", "note:matter:2 added"}) {
		t.Errorf("relate --note: %v", got)
	}
	if got := f.callChanges("update", "1", "--add-ref", nURL, "--note", "x"); !eq(got, []string{"ref:" + nURL + " added", "note:ref:" + nURL + " added"}) {
		t.Errorf("update --add-ref --note: %v", got)
	}
	if got := f.callChanges("update", "1", "--parent", "4", "--note", "x"); !eq(got, []string{"parent added", "note:matter:4 added"}) {
		t.Errorf("update --parent --note: %v", got)
	}
	if n, _ := f.facts(1).RefNote(nURL); n.Text != "x" || n.By != "example-actor" {
		t.Errorf("ref note %+v", n)
	}

	v1, n := f.version(1), len(f.records())
	f.fails(4, "add", "1", "pr:999", "--clear-note")
	f.fails(4, "relate", "1", "3", "--clear-note")
	f.fails(4, "update", "1", "--add-ref", nURL+"/none", "--clear-note")
	f.fails(4, "update", "1", "--parent", "5", "--clear-note")
	if f.version(1) != v1 || len(f.records()) != n || len(f.facts(1).Links) != 2 {
		t.Errorf("a --clear-note on an absent target wrote: %v", linkStrings(f.facts(1)))
	}
}

// INV-MATTER-73: update runs the parent checks only when the parent changes,
// so a note can be set on an unchanged parent that has since closed, while a
// changed parent is still checked.
func TestMatterNoteExistingClosedParent(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "parent")
	f.ok("create", "--title", "child", "--parent", "1")
	f.ok("create", "--title", "other")
	f.ok("close", "1")
	f.ok("close", "3")
	if got := f.callChanges("update", "2", "--parent", "1", "--note", "x"); !eq(got, []string{"parent already_present", "note:matter:1 added"}) {
		t.Errorf("note on a closed parent: %v", got)
	}
	if n := f.linkNote(2, relKey(matter.RelParent, "1")); n.Text != "x" {
		t.Errorf("note = %+v", n)
	}
	if got := f.callChanges("update", "2", "--parent", "1"); !eq(got, []string{"parent already_present"}) {
		t.Errorf("unchanged closed parent: %v", got)
	}
	f.fails(11, "update", "2", "--parent", "3")
}

// INV-MATTER-70: note_by is --actor, else the configured actor, else exit 7
// for --note (and nothing is written); --clear-note needs no actor.
func TestMatterNoteActor(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one")
	f.ok("add", "1", "pr:1", "--note", "a")
	if n := f.linkNote(1, includesKey("pr", "acme/api#1")); n.By != "example-actor" {
		t.Errorf("configured actor: %+v", n)
	}
	f.ok("add", "1", "pr:2", "--note", "b", "--actor", "example-session")
	if n := f.linkNote(1, includesKey("pr", "acme/api#2")); n.By != "example-session" {
		t.Errorf("--actor: %+v", n)
	}
	f.cfg.Actor = ""
	v := f.version(1)
	const remedy = "set the actor in the pg-desk config or pass --actor"
	for _, args := range [][]string{
		{"add", "1", "pr:3", "--note", "c"},
		{"relate", "1", "2", "--note", "c"},
		{"update", "1", "--add-ref", nURL, "--note", "c"},
	} {
		if s := f.fails(7, args...); !strings.Contains(s, remedy) {
			t.Errorf("matter %v: %q", args, s)
		}
	}
	if f.version(1) != v {
		t.Errorf("a refused call wrote")
	}
	f.ok("add", "1", "pr:1", "--clear-note")
	f.ok("add", "1", "pr:4")
}

// INV-MATTER-67, INV-MATTER-70: --actor without --note is accepted and
// records nothing.
func TestMatterActorWithoutNoteIsInert(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one")
	f.ok("create", "--title", "two")
	f.ok("add", "1", "pr:123", "--actor", "example-session")
	f.ok("relate", "1", "2", "--actor", "example-session")
	f.ok("update", "1", "--title", "uno", "--actor", "example-session")
	e, _ := f.entity(1)
	if strings.Contains(e.Facts, "example-session") || strings.Contains(e.Facts, "note") {
		t.Errorf("--actor without --note left a trace: %s", e.Facts)
	}
}

// INV-MATTER-74: every spelling of one target reaches the one stored link or
// ref: a PR by number and by URL, an issue key in either case, a ref URL that
// holds = given with a trailing = or a label.
func TestMatterNoteTargetSpellingsAgree(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one")
	f.ok("add", "1", "pr:123", "--note", "first")
	got := f.callChanges("add", "1", "https://github.com/acme/api/pull/123", "--note", "second")
	if want := []string{"pr:acme/api#123 already_present", "note:pr:acme/api#123 updated"}; !eq(got, want) {
		t.Errorf("PR URL: %v, want %v", got, want)
	}
	got = f.callChanges("add", "1", "pr:acme/api#123", "--clear-note")
	if want := []string{"pr:acme/api#123 already_present", "note:pr:acme/api#123 removed"}; !eq(got, want) {
		t.Errorf("PR long form: %v, want %v", got, want)
	}

	f.ok("add", "1", "issue:abc-9", "--note", "lower")
	if got := f.callChanges("add", "1", "issue:ABC-9", "--note", "upper"); !eq(got, []string{"issue:ABC-9 already_present", "note:issue:ABC-9 updated"}) {
		t.Errorf("issue key: %v", got)
	}
	if got := f.callChanges("add", "1", "issue:abc-9", "--clear-note"); !eq(got, []string{"issue:ABC-9 already_present", "note:issue:ABC-9 removed"}) {
		t.Errorf("issue key clear: %v", got)
	}

	const q = "https://example.com/q?a=b"
	f.ok("update", "1", "--add-ref", q+"=", "--note", "trailing")
	if got := f.callChanges("update", "1", "--add-ref", q+"=a label", "--note", "labelled"); !eq(got, []string{"ref:" + q + " already_present", "note:ref:" + q + " updated"}) {
		t.Errorf("ref with a label: %v", got)
	}
	if got := f.callChanges("update", "1", "--add-ref", q+"=", "--clear-note"); !eq(got, []string{"ref:" + q + " already_present", "note:ref:" + q + " removed"}) {
		t.Errorf("ref clear: %v", got)
	}
	if fs := f.facts(1); len(fs.Links) != 2 || len(fs.ExternalRefs) != 1 {
		t.Errorf("a spelling made a second entry: %+v", fs)
	}
}

// INV-MATTER-74: a ref given twice to update counts as one target, so a note
// call naming it twice is accepted, as it is for add and relate.
func TestMatterNoteRepeatedAddRef(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one")
	if got := f.callChanges("update", "1", "--add-ref", nURL, "--add-ref", nURL, "--note", "twice"); !eq(got, []string{"ref:" + nURL + " added", "note:ref:" + nURL + " added"}) {
		t.Errorf("repeated ref: %v", got)
	}
}

// INV-MATTER-37, INV-MATTER-69: a call that changes only the note of a link
// or ref the closed matter holds succeeds, bumps the version, writes one
// matter_updated record and leaves the matter closed; anything else is 11,
// and a not-found problem raised by the mutation comes first.
func TestMatterNoteClosedMatter(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one", "--add", "pr:123", "--add-ref", nURL)
	f.ok("close", "1")
	k := includesKey("pr", "acme/api#123")

	v, n := f.version(1), len(f.records())
	if got := f.callChanges("add", "1", "pr:123", "--note", "x"); !eq(got, []string{"pr:acme/api#123 already_present", "note:pr:acme/api#123 added"}) {
		t.Errorf("note on a closed matter: %v", got)
	}
	if f.version(1) != v+1 || len(f.records()) != n+1 || f.records()[n] != "1:matter_updated" || f.facts(1).Status != matter.StatusClosed {
		t.Errorf("version %d records %v status %s", f.version(1), f.records(), f.facts(1).Status)
	}
	if e, _ := f.entity(1); !e.Inactive {
		t.Errorf("the matter is no longer inactive")
	}
	v, n = f.version(1), len(f.records())
	f.ok("add", "1", "pr:123", "--note", "x")
	if f.version(1) != v || len(f.records()) != n {
		t.Errorf("an unchanged note wrote")
	}
	f.ok("update", "1", "--add-ref", nURL, "--note", "r")
	if m, _ := f.facts(1).RefNote(nURL); m.Text != "r" {
		t.Errorf("ref note %+v", m)
	}
	f.ok("add", "1", "pr:123", "--clear-note")
	if m := f.linkNote(1, k); m != (matter.Note{}) || f.facts(1).Status != matter.StatusClosed {
		t.Errorf("clear on a closed matter: %+v", m)
	}

	f.ok("create", "--title", "two")
	v, n = f.version(1), len(f.records())
	for _, args := range [][]string{
		{"add", "1", "pr:999", "--note", "x"},
		{"add", "1", "pr:123"},
		{"update", "1", "--title", "t", "--add-ref", nURL, "--note", "x"},
		{"update", "1", "--add-ref", nURL + "/new", "--note", "x"},
		{"relate", "1", "2", "--note", "x"},
	} {
		if s := f.fails(11, args...); !strings.Contains(s, "matter:1 is closed") {
			t.Errorf("matter %v: %q", args, s)
		}
	}
	f.fails(4, "update", "1", "--parent", "99")
	f.fails(4, "add", "1", "pr:999", "--clear-note")
	if f.version(1) != v || len(f.records()) != n {
		t.Errorf("a refused call wrote: version %d records %v", f.version(1), f.records())
	}
}

// INV-MATTER-63, INV-MATTER-69: removing a link or ref (remove, --remove-ref,
// a changed parent, unrelate) removes its note, and unrelate leaves the other
// matter's link and note.
func TestMatterNoteGoesWithLink(t *testing.T) {
	f := newMatterFixture(t)
	for _, title := range []string{"one", "two", "three", "four"} {
		f.ok("create", "--title", title)
	}
	f.ok("add", "1", "pr:123", "--note", "a")
	f.ok("remove", "1", "pr:123")
	f.ok("add", "1", "pr:123")
	if n := f.linkNote(1, includesKey("pr", "acme/api#123")); n != (matter.Note{}) {
		t.Errorf("a removed link kept its note: %+v", n)
	}

	f.ok("update", "1", "--add-ref", nURL, "--note", "r")
	f.ok("update", "1", "--remove-ref", nURL)
	f.ok("update", "1", "--add-ref", nURL)
	if n, ok := f.facts(1).RefNote(nURL); !ok || n != (matter.Note{}) {
		t.Errorf("a removed ref kept its note: %+v", n)
	}

	f.ok("update", "1", "--parent", "2", "--note", "p")
	f.ok("update", "1", "--parent", "3")
	if n := f.linkNote(1, relKey(matter.RelParent, "3")); n != (matter.Note{}) {
		t.Errorf("a new parent carries a note: %+v", n)
	}
	if e, _ := f.entity(1); strings.Contains(e.Facts, "note") {
		t.Errorf("a note outlived its link: %s", e.Facts)
	}

	f.ok("relate", "3", "4", "--note", "from three")
	f.ok("relate", "4", "3", "--note", "from four")
	f.ok("unrelate", "3", "4")
	if len(f.facts(3).Links) != 0 {
		t.Errorf("unrelate kept 3's link: %v", linkStrings(f.facts(3)))
	}
	if n := f.linkNote(4, relKey(matter.RelRelated, "3")); n.Text != "from four" {
		t.Errorf("unrelate changed 4's link: %+v", n)
	}
}

// INV-MATTER-14, INV-MATTER-71: relate n m writes only n's link, so a pair
// can hold a link on each side; unrelate n m removes only n's; the pair is
// related while either side holds one; an unrelate of a pair whose only link
// is on m exits 4 naming the call that removes it there; m may be closed.
func TestMatterRelatePerSide(t *testing.T) {
	f := newMatterFixture(t)
	for _, title := range []string{"seventeen", "twentyone", "thirty", "forty"} {
		f.ok("create", "--title", title)
	}
	f.ok("close", "3")
	related := func(id int64) []int64 {
		var out []int64
		for _, r := range f.ok("show", strconv.FormatInt(id, 10)).Related {
			out = append(out, r.ID)
		}
		return out
	}

	if got := f.callChanges("relate", "1", "2"); !eq(got, []string{"matter:2 added"}) {
		t.Errorf("relate 1 2: %v", got)
	}
	if got := f.callChanges("relate", "2", "1"); !eq(got, []string{"matter:1 added"}) {
		t.Errorf("relate 2 1 after relate 1 2: %v", got)
	}
	if !eq(linkStrings(f.facts(1)), []string{"related matter:2"}) || !eq(linkStrings(f.facts(2)), []string{"related matter:1"}) {
		t.Errorf("sides: %v / %v", linkStrings(f.facts(1)), linkStrings(f.facts(2)))
	}
	if got := f.callChanges("relate", "2", "1", "--note", "x"); !eq(got, []string{"matter:1 already_present", "note:matter:1 added"}) {
		t.Errorf("relate 2 1 --note: %v", got)
	}
	if n := f.linkNote(2, relKey(matter.RelRelated, "1")); n.Text != "x" {
		t.Errorf("note on 2's link: %+v", n)
	}
	if n := f.linkNote(1, relKey(matter.RelRelated, "2")); n != (matter.Note{}) {
		t.Errorf("note on 1's link: %+v", n)
	}

	v1 := f.version(1)
	f.ok("unrelate", "2", "1")
	if len(f.facts(2).Links) != 0 || len(f.facts(1).Links) != 1 || f.version(1) != v1 {
		t.Errorf("unrelate 2 1 wrote more than 2: %v / %v", linkStrings(f.facts(1)), linkStrings(f.facts(2)))
	}
	if got, want := related(1), []int64{2}; !eqIDs(got, want) {
		t.Errorf("show 1 related = %v, want %v", got, want)
	}
	if got, want := related(2), []int64{1}; !eqIDs(got, want) {
		t.Errorf("show 2 related = %v, want %v", got, want)
	}
	v2 := f.version(2)
	if s := f.fails(4, "unrelate", "2", "1"); !strings.Contains(s, "pg-desk matter unrelate 1 2") {
		t.Errorf("unrelate of the other side's link: %q", s)
	}
	if f.version(2) != v2 {
		t.Errorf("a refused unrelate wrote")
	}

	v3 := f.version(3)
	f.ok("relate", "1", "3")
	if f.version(3) != v3 || len(f.facts(3).Links) != 0 {
		t.Errorf("relate wrote the closed matter 3")
	}
	if got, want := related(3), []int64{1}; !eqIDs(got, want) {
		t.Errorf("show 3 related = %v, want %v", got, want)
	}

	// The only link on the higher id: both sides read it.
	f.ok("relate", "4", "2")
	if got, want := related(2), []int64{1, 4}; !eqIDs(got, want) {
		t.Errorf("show 2 related = %v, want %v", got, want)
	}
	if got, want := related(4), []int64{2}; !eqIDs(got, want) {
		t.Errorf("show 4 related = %v, want %v", got, want)
	}
	f.ok("close", "4")
	if s := f.fails(4, "unrelate", "2", "4"); !strings.Contains(s, "pg-desk matter unrelate 4 2") || !strings.Contains(s, "pg-desk matter reopen 4") {
		t.Errorf("unrelate against a closed holder: %q", s)
	}
}

func eqIDs(a, b []int64) bool {
	sort.Slice(a, func(i, j int) bool { return a[i] < a[j] })
	sort.Slice(b, func(i, j int) bool { return b[i] < b[j] })
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// INV-MATTER-19, INV-MATTER-72: add of an issue whose metadata names the
// matter writes the matter's own link (added) so a note can sit on it; the
// link and note survive the metadata leaving; remove drops only the matter's
// side, and the bead stays a member through its metadata.
func TestMatterAddSourceBead(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one")
	f.source("bd-a1b", 1)
	hasMember := func() bool {
		for _, m := range f.ok("show", "1").Members {
			if m.ID == "bd-a1b" {
				return true
			}
		}
		return false
	}
	if !hasMember() {
		t.Fatal("the bead is no member through its source")
	}
	got := f.callChanges("add", "1", "issue:bd-a1b", "--note", "x")
	if want := []string{"issue:bd-a1b added", "note:issue:bd-a1b added"}; !eq(got, want) {
		t.Fatalf("add --note: %v, want %v", got, want)
	}
	k := includesKey("issue", "bd-a1b")
	if n := f.linkNote(1, k); n.Text != "x" {
		t.Errorf("note %+v", n)
	}

	if err := f.seed.ReplaceDerivedXrefs(context.Background(), mwRepo, "issue", "bd-a1b", []store.XrefLink{}); err != nil {
		t.Fatal(err)
	}
	if !hasMember() {
		t.Errorf("the bead left with its metadata although the matter holds its link")
	}
	if n := f.linkNote(1, k); n.Text != "x" {
		t.Errorf("the note did not survive the metadata: %+v", n)
	}
	f.ok("remove", "1", "issue:bd-a1b")
	if hasMember() || len(f.facts(1).Links) != 0 {
		t.Errorf("remove left the bead a member")
	}

	f.source("bd-a1b", 1)
	if !hasMember() {
		t.Fatal("the bead is no member with its metadata back")
	}
	if got := f.callChanges("add", "1", "issue:bd-a1b"); !eq(got, []string{"issue:bd-a1b added"}) {
		t.Errorf("add with the metadata back: %v", got)
	}
	if got := f.callChanges("remove", "1", "issue:bd-a1b"); !eq(got, []string{"issue:bd-a1b removed"}) {
		t.Errorf("remove while both sides hold a link: %v", got)
	}
	if !hasMember() {
		t.Errorf("the bead left although its own metadata still names the matter")
	}
	f.fails(11, "remove", "1", "issue:bd-a1b")
}

// INV-MATTER-46, INV-MATTER-71: an import with a related link on the higher
// id only, or on both sides, is accepted; a matter related to itself is still
// a usage problem.
func TestMatterImportRelatedPerSide(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lines func(t *testing.T) []string
		code  int
	}{
		{"higher id only", func(t *testing.T) []string {
			return []string{header(2), mline(t, 1, 1, mfacts("a")), mline(t, 2, 1, mfacts("b", relatedLink("1")))}
		}, 0},
		{"both sides", func(t *testing.T) []string {
			return []string{header(2), mline(t, 1, 1, mfacts("a", relatedLink("2"))), mline(t, 2, 1, mfacts("b", relatedLink("1")))}
		}, 0},
		{"itself", func(t *testing.T) []string {
			return []string{header(1), mline(t, 1, 1, mfacts("a", relatedLink("1")))}
		}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newMatterFixture(t)
			ans, errOut, code := f.importText(jsonl(tc.lines(t)...))
			if code != tc.code {
				t.Fatalf("exit %d (want %d), %+v, stderr %q", code, tc.code, ans, errOut)
			}
			if tc.code == 0 && len(ans.Inserted) != 2 {
				t.Errorf("inserted %v", ans.Inserted)
			}
		})
	}
}

// INV-MATTER-41, INV-MATTER-61: two writers noting the same link through two
// store handles are serialized by the lock; both exit 0, one reports the note
// added and the other updated, and the stored text is that of the writer that
// reported updated.
func TestApplyMatterWriteConcurrentNotes(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one")
	tg, err := parseMatterTarget(f.cfg, "pr:123")
	if err != nil {
		t.Fatal(err)
	}
	texts := []string{"first", "second"}
	var wg sync.WaitGroup
	got := make([]string, 2)
	errs := make([]error, 2)
	for i := range texts {
		st, err := f.open()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		wg.Add(1)
		go func(i int, st *store.Store) {
			defer wg.Done()
			nf := noteFlags{set: true, text: texts[i]}
			v, err := applyMatterWriteMode(context.Background(), st, f.cfg, 1, matterKindUpdated, true,
				matterIncludesMutation(f.cfg, 1, []matter.Target{tg}, true, nf, "example-actor"))
			if err != nil {
				errs[i] = err
				return
			}
			got[i] = results(*v)["note:pr:acme/api#123"]
		}(i, st)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	updated := -1
	for i, r := range got {
		if r == "updated" {
			updated = i
		}
	}
	if sorted := append([]string{}, got...); func() bool { sort.Strings(sorted); return !eq(sorted, []string{"added", "updated"}) }() {
		t.Fatalf("results = %v", got)
	}
	if n := f.linkNote(1, includesKey("pr", "acme/api#123")); n.Text != texts[updated] {
		t.Errorf("stored note %q, want the text of the writer that reported updated (%q)", n.Text, texts[updated])
	}
	if f.version(1) != 3 {
		t.Errorf("version %d, want 3 (the link, the note, the new note)", f.version(1))
	}
}
