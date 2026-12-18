package matterview

import (
	"fmt"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matter"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/pkg/deskapi"
)

const noteAt = "2026-12-17T10:00:00Z"

func note(text string) matter.Note { return matter.Note{Text: text, By: "example-actor", At: noteAt} }

// matterWith writes a matter with the given facts through the production
// transaction and returns its stored row.
func (f *fixture) matterWith(id int64, facts matter.Facts) store.Entity {
	f.t.Helper()
	facts.Status, facts.CreatedAt, facts.CreatedBy = matter.StatusOpen, at, "example-actor"
	if err := facts.Validate(); err != nil {
		f.t.Fatal(err)
	}
	b, err := facts.MarshalJSON()
	if err != nil {
		f.t.Fatal(err)
	}
	f.st.SeedMatterForTest(f.t, primary, id, b, true, at, matter.LinkRows(facts)...)
	return f.get(id)
}

func (f *fixture) prBody(n int, body string) string {
	f.t.Helper()
	id := prNum(primary, n)
	f.put(store.Entity{Repo: primary, EntityType: "pr", EntityID: id, Facts: fmt.Sprintf(
		`{"pr_show":{"title":"pr %d","state":"open","url":"https://example.com/acme/api/pull/%d","body":%q}}`, n, n, body,
	)})
	return id
}

func (f *fixture) issueDesc(id, desc string) {
	f.t.Helper()
	f.put(store.Entity{Repo: primary, EntityType: "issue", EntityID: id, Facts: fmt.Sprintf(
		`{"issue_show":{"id":%q,"title":"issue %s","state":"open","description":%q}}`, id, id, desc,
	)})
}

func link(rel, typ, id string, n matter.Note) matter.Link {
	return matter.Link{Relation: matter.Relation(rel), Target: matter.Target{Type: typ, ID: id}, Note: n}
}

// byRef finds a member by "<type>:<id>".
func byRef(t *testing.T, ms []deskapi.Member, ref string) deskapi.Member {
	t.Helper()
	for _, m := range ms {
		if m.Type+":"+m.ID == ref {
			return m
		}
	}
	t.Fatalf("no member %s in %v", ref, refs(ms))
	return deskapi.Member{}
}

func wantNote(t *testing.T, what string, got deskapi.NoteFields, want deskapi.NoteFields) {
	t.Helper()
	if got != want {
		t.Errorf("%s: note fields = %+v, want %+v", what, got, want)
	}
}

// INV-MATTER-75: a row the matter holds shows the written note on its own
// link or ref (note_source matter, with note_by and note_at); every other
// row shows the item's fallback line (note_source item) or neither.
func TestBuildNotes(t *testing.T) {
	f := newFixture(t)
	pr1 := f.prBody(1, "## Summary\n\nAdds the retry wrapper")
	f.issueDesc("ABC-9", "Original report; repro in the thread")
	f.thread("C1/1.5", "503s from api")
	f.issueDesc("bd-1", "Review the retry wrapper for error handling")
	f.source("bd-1", 17)
	pr7 := f.prBody(7, "Adds RETRY_MAX")
	f.link(primary, "pr", pr7, "issue", "ABC-9", "jira")
	pr8 := f.prBody(8, "Base client refactor")
	f.link(primary, "pr", pr1, "pr", pr8, "depends_on")

	f.matterWith(4, matter.Facts{Title: "API reliability", Description: "The umbrella"})
	f.matterWith(9, matter.Facts{Title: "Held related", Description: "Why nine"})
	f.matterWith(21, matter.Facts{Title: "Child", Description: "Adds the RETRY_MAX flag", Links: []matter.Link{link("parent", "matter", "17", matter.Note{})}})
	f.matterWith(30, matter.Facts{Title: "Holds the only link", Description: "Why thirty", Links: []matter.Link{link("related", "matter", "17", note("never shown here"))}})
	e := f.matterWith(17, matter.Facts{
		Title: "Retry flaky client calls",
		Links: []matter.Link{
			link("parent", "matter", "4", note("the umbrella; read for priorities")),
			link("related", "matter", "9", note("same incident")),
			link("includes", "pr", pr1, note("the fix; open for review feedback")),
			link("includes", "issue", "ABC-9", matter.Note{}),
			link("includes", "thread", "C1/1.5", matter.Note{}),
			link("includes", "issue", "ABC-77", matter.Note{}),
		},
		ExternalRefs: []matter.ExternalRef{
			{URL: "https://example.com/design", Label: "design", Note: note("read before changing the API")},
			{URL: "https://example.com/plain", Label: "plain"},
		},
	})
	v := f.build(e, 1)
	written := func(text string) deskapi.NoteFields {
		return deskapi.NoteFields{Note: text, NoteSource: "matter", NoteBy: "example-actor", NoteAt: noteAt}
	}
	item := func(text string) deskapi.NoteFields { return deskapi.NoteFields{Note: text, NoteSource: "item"} }

	// Written notes: an includes member, the parent, a related matter this
	// matter holds and a ref.
	wantNote(t, "pr member", byRef(t, v.Members, "pr:"+pr1).NoteFields, written("the fix; open for review feedback"))
	wantNote(t, "parent", v.Parent.NoteFields, written("the umbrella; read for priorities"))
	wantNote(t, "ref with a note", v.Matter.ExternalRefs[0].NoteFields, written("read before changing the API"))
	var held, onlyOther deskapi.MatterAround
	for _, r := range v.Related {
		switch r.ID {
		case 9:
			held = r
		case 30:
			onlyOther = r
		}
	}
	wantNote(t, "related matter this matter holds", held.NoteFields, written("same incident"))

	// The fallback: an includes member without a note, a bead joined only
	// through source, a child, a related matter that holds the only link, a
	// reached member and a related item.
	wantNote(t, "includes member without a note", byRef(t, v.Members, "issue:ABC-9").NoteFields, item("Original report; repro in the thread"))
	wantNote(t, "bead joined through source", byRef(t, v.Members, "issue:bd-1").NoteFields, item("Review the retry wrapper for error handling"))
	wantNote(t, "reached member", byRef(t, v.Members, "pr:"+pr7).NoteFields, item("Adds RETRY_MAX"))
	wantNote(t, "related item", byRef(t, v.RelatedItems, "pr:"+pr8).NoteFields, item("Base client refactor"))
	if len(v.Children) != 1 {
		t.Fatalf("children = %+v", v.Children)
	}
	wantNote(t, "child", v.Children[0].NoteFields, item("Adds the RETRY_MAX flag"))
	wantNote(t, "related matter that holds the only link", onlyOther.NoteFields, item("Why thirty"))

	// Neither: a thread, an unstored member and a ref without a note.
	wantNote(t, "thread", byRef(t, v.Members, "thread:C1/1.5").NoteFields, deskapi.NoteFields{})
	wantNote(t, "unstored member", byRef(t, v.Members, "issue:ABC-77").NoteFields, deskapi.NoteFields{})
	wantNote(t, "ref without a note", v.Matter.ExternalRefs[1].NoteFields, deskapi.NoteFields{})
}

// INV-MATTER-75: a written note on an includes link of a member the store
// does not hold still shows (the link is the matter's own), and a member
// reached at depth 1 never takes the note of another member.
func TestBuildNoteOnUnstoredMember(t *testing.T) {
	f := newFixture(t)
	e := f.matterWith(17, matter.Facts{Title: "m", Links: []matter.Link{link("includes", "issue", "ABC-77", note("fetch me first"))}})
	m := byRef(t, f.build(e, 1).Members, "issue:ABC-77")
	if m.Known || m.Note != "fetch me first" || m.NoteSource != "matter" {
		t.Errorf("unstored member with a note = %+v", m)
	}
}

// INV-MATTER-77: a stored bead and a stored ticket carry their backend; an
// unstored member carries none.
func TestBuildBackend(t *testing.T) {
	f := newFixture(t)
	f.issueDesc("bd-a1b", "a bead")
	f.issueDesc("ABC-9", "a ticket")
	f.thread("C1/1.5", "no backend")
	ctx := t.Context()
	if err := f.st.SetEntityBackendForTest(ctx, primary, "issue", "bd-a1b", "beads"); err != nil {
		t.Fatal(err)
	}
	if err := f.st.SetEntityBackendForTest(ctx, primary, "issue", "ABC-9", "jira"); err != nil {
		t.Fatal(err)
	}
	e := f.matterWith(17, matter.Facts{Title: "m", Links: []matter.Link{
		link("includes", "issue", "bd-a1b", matter.Note{}), link("includes", "issue", "ABC-9", matter.Note{}),
		link("includes", "issue", "ABC-77", matter.Note{}), link("includes", "thread", "C1/1.5", matter.Note{}),
	}})
	v := f.build(e, 1)
	for ref, want := range map[string]string{"issue:bd-a1b": "beads", "issue:ABC-9": "jira", "issue:ABC-77": "", "thread:C1/1.5": ""} {
		if got := byRef(t, v.Members, ref).Backend; got != want {
			t.Errorf("%s backend = %q, want %q", ref, got, want)
		}
	}
}
