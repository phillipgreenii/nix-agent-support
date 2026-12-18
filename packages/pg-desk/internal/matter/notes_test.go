package matter

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

const goldenNoNoteFacts = `{"matter":{"title":"Ship the thing","description":"line one\nline two","status":"open","tags":["ops","q4"],"external_refs":[{"url":"https://example.com/design","label":"design"}],"links":[{"relation":"includes","target":{"type":"pr","id":"123"}},{"relation":"parent","target":{"type":"matter","id":"4"}}],"created_at":"2026-12-16T10:00:00Z","created_by":"example-actor"}}`

var (
	prKey     = LinkKey{Relation: RelIncludes, Target: Target{Type: "pr", ID: "123"}}
	parentKey = LinkKey{Relation: RelParent, Target: Target{Type: "matter", ID: "4"}}
	refURL    = "https://example.com/design"
)

func note(text string) Note {
	return Note{Text: text, By: "example-actor", At: "2026-12-17T10:00:00Z"}
}

// INV-MATTER-60: a note text is trimmed, one line, 1 to 120 runes and does
// not start with "~".
func TestNormalizeNoteText(t *testing.T) {
	got, err := NormalizeNoteText("  read first  ", "links")
	if err != nil || got != "read first" {
		t.Fatalf("trim: %q, %v", got, err)
	}
	bad := map[string]string{
		"newline":         "a\nb",
		"carriage":        "a\rb",
		"vertical tab":    "a\vb",
		"form feed":       "a\fb",
		"next line":       "a\u0085b",
		"line separator":  "a\u2028b",
		"para separator":  "a\u2029b",
		"invalid utf8":    "a\xffb",
		"empty":           "",
		"spaces":          "   ",
		"tilde":           "~x",
		"121 runes":       strings.Repeat("é", 121),
		"121 emoji runes": strings.Repeat("😀", 121),
	}
	for name, in := range bad {
		_, err := NormalizeNoteText(in, "external_refs")
		var ve *ValidationError
		if !errors.As(err, &ve) || ve.Field != "external_refs" {
			t.Errorf("%s: want a ValidationError on external_refs, got %v", name, err)
		}
	}
	if _, err := NormalizeNoteText(strings.Repeat("😀", 120), "links"); err != nil {
		t.Errorf("120 emoji runes refused: %v", err)
	}
}

// INV-MATTER-61: setting a note reports added, updated or already_present;
// equal text keeps the stored note_by and note_at; a missing link changes
// nothing.
func TestSetLinkNoteResults(t *testing.T) {
	f := openFacts()
	first := note("the fix")
	if r, found := f.SetLinkNote(prKey, first); r != "added" || !found {
		t.Fatalf("first set = %q %v", r, found)
	}
	later := Note{Text: "the fix", By: "other", At: "2026-12-18T10:00:00Z"}
	if r, found := f.SetLinkNote(prKey, later); r != "already_present" || !found {
		t.Fatalf("same text = %q %v", r, found)
	}
	if n, _ := f.LinkNote(prKey); n != first {
		t.Fatalf("same text replaced by/at: %+v", n)
	}
	changed := Note{Text: "other text", By: "other", At: "2026-12-18T10:00:00Z"}
	if r, found := f.SetLinkNote(prKey, changed); r != "updated" || !found {
		t.Fatalf("other text = %q %v", r, found)
	}
	if n, _ := f.LinkNote(prKey); n != changed {
		t.Fatalf("updated note = %+v", n)
	}
	before := f
	before.Links = append([]Link(nil), f.Links...)
	missing := LinkKey{Relation: RelIncludes, Target: Target{Type: "pr", ID: "999"}}
	if r, found := f.SetLinkNote(missing, first); found || r != "" {
		t.Fatalf("missing link = %q %v", r, found)
	}
	if !reflect.DeepEqual(before, f) {
		t.Fatal("a missing link changed the facts")
	}

	if r, found := f.SetRefNote(refURL, first); r != "added" || !found {
		t.Fatalf("ref first set = %q %v", r, found)
	}
	if r, _ := f.SetRefNote(refURL, later); r != "already_present" {
		t.Fatalf("ref same text = %q", r)
	}
	if n, _ := f.RefNote(refURL); n != first {
		t.Fatalf("ref note = %+v", n)
	}
	if r, _ := f.SetRefNote(refURL, changed); r != "updated" {
		t.Fatalf("ref other text = %q", r)
	}
	if r, found := f.SetRefNote("https://example.com/none", first); found || r != "" {
		t.Fatalf("missing ref = %q %v", r, found)
	}
}

// INV-MATTER-62: clearing a present note removes it; an absent note reports
// cleared false; a missing link or ref reports found false.
func TestClearNotes(t *testing.T) {
	f := openFacts()
	f.SetLinkNote(prKey, note("x"))
	f.SetRefNote(refURL, note("y"))
	if c, found := f.ClearLinkNote(prKey); !c || !found {
		t.Fatalf("clear present = %v %v", c, found)
	}
	if c, found := f.ClearLinkNote(prKey); c || !found {
		t.Fatalf("clear absent = %v %v", c, found)
	}
	if c, found := f.ClearLinkNote(LinkKey{Relation: RelRelated, Target: Target{Type: "matter", ID: "9"}}); c || found {
		t.Fatalf("clear missing link = %v %v", c, found)
	}
	if c, found := f.ClearRefNote(refURL); !c || !found {
		t.Fatalf("clear ref present = %v %v", c, found)
	}
	if c, found := f.ClearRefNote(refURL); c || !found {
		t.Fatalf("clear ref absent = %v %v", c, found)
	}
	if c, found := f.ClearRefNote("https://example.com/none"); c || found {
		t.Fatalf("clear missing ref = %v %v", c, found)
	}
}

// INV-MATTER-63: a link is identified by its relation and target, never by
// its note.
func TestLinkOpsCompareKeys(t *testing.T) {
	f := openFacts()
	f.SetLinkNote(prKey, note("keep me"))
	bare := Link{Relation: prKey.Relation, Target: prKey.Target}
	if f.AddLink(bare) {
		t.Fatal("AddLink of a link whose stored copy carries a note reported a change")
	}
	if n, _ := f.LinkNote(prKey); n != note("keep me") {
		t.Fatalf("AddLink lost the note: %+v", n)
	}
	if !f.RemoveLink(bare) {
		t.Fatal("RemoveLink of the bare key found nothing")
	}
	if _, found := f.LinkNote(prKey); found {
		t.Fatal("link still present after RemoveLink")
	}

	f.SetLinkNote(parentKey, note("parent note"))
	p4 := ID(4)
	if f.SetParent(&p4) {
		t.Fatal("SetParent with an unchanged parent reported a change")
	}
	if n, _ := f.LinkNote(parentKey); n != note("parent note") {
		t.Fatalf("unchanged parent lost its note: %+v", n)
	}
	p5 := ID(5)
	if !f.SetParent(&p5) {
		t.Fatal("changing the parent reported no change")
	}
	if n, found := f.LinkNote(LinkKey{Relation: RelParent, Target: Target{Type: "matter", ID: "5"}}); !found || n != (Note{}) {
		t.Fatalf("new parent = %+v %v", n, found)
	}
	if _, found := f.LinkNote(parentKey); found {
		t.Fatal("old parent link kept")
	}
}

// INV-MATTER-4, INV-MATTER-64: a matter with no note marshals exactly as a store that
// predates notes; a note adds note, note_by and note_at to its entry and
// round-trips.
func TestFactsNotesOmitEmpty(t *testing.T) {
	b, err := openFacts().MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != goldenNoNoteFacts {
		t.Fatalf("no-note facts changed:\n got %s\nwant %s", b, goldenNoNoteFacts)
	}

	f := openFacts()
	f.SetLinkNote(prKey, note("the fix"))
	f.SetRefNote(refURL, note("the design"))
	b, err = f.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`{"relation":"includes","target":{"type":"pr","id":"123"},"note":"the fix","note_by":"example-actor","note_at":"2026-12-17T10:00:00Z"}`,
		`{"url":"https://example.com/design","label":"design","note":"the design","note_by":"example-actor","note_at":"2026-12-17T10:00:00Z"}`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("missing %s in %s", want, b)
		}
	}
	out, err := DecodeFacts(b)
	if err != nil || !reflect.DeepEqual(f, out) {
		t.Fatalf("round trip: %v\n in=%+v\nout=%+v", err, f, out)
	}
	plain, err := DecodeFacts([]byte(goldenNoNoteFacts))
	if err != nil || !reflect.DeepEqual(openFacts(), plain) {
		t.Fatalf("decode of a no-note document: %v %+v", err, plain)
	}
}

// INV-MATTER-65: facts with a note that breaks the note rules, or two links
// with one key, are refused naming the field.
func TestFactsValidateNotes(t *testing.T) {
	good := note("ok")
	cases := []struct {
		name  string
		mut   func(f *Facts)
		field string
	}{
		{"bad text", func(f *Facts) { f.Links[0].Note = Note{Text: "a\nb", By: good.By, At: good.At} }, "links"},
		{"tilde text", func(f *Facts) { f.Links[0].Note = Note{Text: "~a", By: good.By, At: good.At} }, "links"},
		{"untrimmed", func(f *Facts) { f.Links[0].Note = Note{Text: " a", By: good.By, At: good.At} }, "links"},
		{"note without by", func(f *Facts) { f.Links[0].Note = Note{Text: "a", At: good.At} }, "links"},
		{"note without at", func(f *Facts) { f.Links[0].Note = Note{Text: "a", By: good.By} }, "links"},
		{"by without note", func(f *Facts) { f.Links[0].Note = Note{By: good.By} }, "links"},
		{"at without note", func(f *Facts) { f.Links[0].Note = Note{At: good.At} }, "links"},
		{"at not RFC 3339", func(f *Facts) { f.Links[0].Note = Note{Text: "a", By: good.By, At: "yesterday"} }, "links"},
		{"same key, different notes", func(f *Facts) {
			f.Links = []Link{
				{Relation: RelIncludes, Target: Target{Type: "pr", ID: "1"}, Note: note("a")},
				{Relation: RelIncludes, Target: Target{Type: "pr", ID: "1"}, Note: note("b")},
			}
		}, "links"},
		{"ref bad text", func(f *Facts) { f.ExternalRefs[0].Note = Note{Text: "", By: good.By, At: good.At} }, "external_refs"},
		{"ref note without by", func(f *Facts) { f.ExternalRefs[0].Note = Note{Text: "a", At: good.At} }, "external_refs"},
		{"ref at not RFC 3339", func(f *Facts) { f.ExternalRefs[0].Note = Note{Text: "a", By: good.By, At: "x"} }, "external_refs"},
		{"ref note ok", func(f *Facts) { f.ExternalRefs[0].Note = good }, ""},
		{"link note ok", func(f *Facts) { f.Links[0].Note = good }, ""},
	}
	for _, c := range cases {
		f := openFacts()
		c.mut(&f)
		err := f.Validate()
		if c.field == "" {
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
			continue
		}
		var ve *ValidationError
		if !errors.As(err, &ve) || ve.Field != c.field {
			t.Errorf("%s: want ValidationError on %s, got %v", c.name, c.field, err)
		}
	}
}

// INV-MATTER-66: WithoutNotes is a deep copy with every note zeroed and
// leaves the original's notes alone.
func TestWithoutNotes(t *testing.T) {
	a, b := openFacts(), openFacts()
	a.SetLinkNote(prKey, note("a"))
	a.SetRefNote(refURL, note("a"))
	b.SetLinkNote(prKey, note("b"))
	if reflect.DeepEqual(a, b) {
		t.Fatal("fixtures should differ before WithoutNotes")
	}
	wa, wb := a.WithoutNotes(), b.WithoutNotes()
	if !reflect.DeepEqual(wa, wb) {
		t.Fatalf("facts that differ only in notes differ after WithoutNotes:\n%+v\n%+v", wa, wb)
	}
	if n, _ := a.LinkNote(prKey); n != note("a") {
		t.Fatal("original link note lost")
	}
	if n, _ := a.RefNote(refURL); n != note("a") {
		t.Fatal("original ref note lost")
	}
	wa.Links[0].Target.ID = "changed"
	if a.Links[0].Target.ID == "changed" {
		t.Fatal("WithoutNotes shares the Links slice")
	}
}
