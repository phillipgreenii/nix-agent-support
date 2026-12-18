package matter

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// tl builds a link without a note.
func tl(rel Relation, typ, id string) Link {
	return Link{Relation: rel, Target: Target{Type: typ, ID: id}}
}

func openFacts() Facts {
	return Facts{
		Title:        "Ship the thing",
		Description:  "line one\nline two",
		Status:       StatusOpen,
		Tags:         []string{"ops", "q4"},
		ExternalRefs: []ExternalRef{{URL: "https://example.com/design", Label: "design"}},
		Links: []Link{
			{Relation: RelIncludes, Target: Target{Type: "pr", ID: "123"}},
			{Relation: RelParent, Target: Target{Type: "matter", ID: "4"}},
		},
		CreatedAt: "2026-12-16T10:00:00Z",
		CreatedBy: "example-actor",
	}
}

// INV-MATTER-4: facts sit under one `matter` section and round-trip; an
// unknown field is refused naming it.
func TestFactsRoundTrip(t *testing.T) {
	in := openFacts()
	b, err := in.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(b), `{"matter":{`) {
		t.Fatalf("not under matter key: %s", b)
	}
	out, err := DecodeFacts(b)
	if err != nil || !reflect.DeepEqual(in, out) {
		t.Fatalf("round trip: %v\n in=%+v\nout=%+v", err, in, out)
	}

	closed := openFacts()
	closed.Status = StatusClosed
	closed.ClosedAt, closed.ClosedBy, closed.CloseReason = "2026-12-17T10:00:00Z", "example-actor", "done"
	b, _ = closed.MarshalJSON()
	out, err = DecodeFacts(b)
	if err != nil || !reflect.DeepEqual(closed, out) {
		t.Fatalf("closed round trip: %v %+v", err, out)
	}

	_, err = DecodeFacts([]byte(`{"matter":{"title":"x","status":"open","bogus":1}}`))
	if err == nil || !strings.Contains(err.Error(), "bogus") {
		t.Fatalf("unknown field error = %v", err)
	}
	if _, err = DecodeFacts([]byte(`{"matter":{"title":"x"},"other":1}`)); err == nil {
		t.Fatal("unknown top-level section accepted")
	}
	if _, err = DecodeFacts([]byte(`{"title":"x"}`)); err == nil {
		t.Fatal("missing matter section accepted")
	}
	if _, err = DecodeFacts([]byte(`{"matter":{"title":"x"}} {}`)); err == nil {
		t.Fatal("trailing data accepted")
	}
}

func field(err error) string {
	var v *ValidationError
	if errors.As(err, &v) {
		return v.Field
	}
	return "<" + errString(err) + ">"
}

func errString(err error) string {
	if err == nil {
		return "nil"
	}
	return err.Error()
}

// INV-MATTER-4, INV-MATTER-5, INV-MATTER-6, INV-MATTER-11: each bad value is
// refused naming its field.
func TestFactsValidateEdges(t *testing.T) {
	if err := openFacts().Validate(); err != nil {
		t.Fatalf("valid facts refused: %v", err)
	}
	cases := []struct {
		name string
		mut  func(*Facts)
		want string // "" means valid
	}{
		{"newline title", func(f *Facts) { f.Title = "a\nb" }, "title"},
		{"cr title", func(f *Facts) { f.Title = "a\rb" }, "title"},
		{"empty title", func(f *Facts) { f.Title = "" }, "title"},
		{"201 runes", func(f *Facts) { f.Title = strings.Repeat("é", 201) }, "title"},
		{"200 runes", func(f *Facts) { f.Title = strings.Repeat("é", 200) }, ""},
		{"emoji tag", func(f *Facts) { f.Tags = []string{"🚀"} }, "tags"},
		{"upper tag", func(f *Facts) { f.Tags = []string{"Ops"} }, "tags"},
		{"dup tag", func(f *Facts) { f.Tags = []string{"ops", "ops"} }, "tags"},
		{"unsorted tags", func(f *Facts) { f.Tags = []string{"q4", "ops"} }, "tags"},
		{"two parents", func(f *Facts) {
			f.Links = []Link{tl(RelParent, "matter", "4"), tl(RelParent, "matter", "5")}
		}, "links"},
		{"relation blocks", func(f *Facts) { f.Links = []Link{tl("blocks", "pr", "1")} }, "links"},
		{"includes matter", func(f *Facts) { f.Links = []Link{tl(RelIncludes, "matter", "4")} }, "links"},
		{"parent of pr", func(f *Facts) { f.Links = []Link{tl(RelParent, "pr", "4")} }, "links"},
		{"related of issue", func(f *Facts) { f.Links = []Link{tl(RelRelated, "issue", "ABC-9")} }, "links"},
		{"unknown target type", func(f *Facts) { f.Links = []Link{tl(RelIncludes, "widget", "1")} }, "links"},
		{"empty target id", func(f *Facts) { f.Links = []Link{tl(RelIncludes, "pr", "")} }, "links"},
		{"bad matter target id", func(f *Facts) { f.Links = []Link{tl(RelRelated, "matter", "017")} }, "links"},
		{"dup link", func(f *Facts) {
			f.Links = []Link{tl(RelIncludes, "pr", "1"), tl(RelIncludes, "pr", "1")}
		}, "links"},
		{"status done", func(f *Facts) { f.Status = "done" }, "status"},
		{"empty status", func(f *Facts) { f.Status = "" }, "status"},
		{"closed fields while open", func(f *Facts) { f.ClosedAt = "2026-12-17T10:00:00Z" }, "status"},
		{"close reason while open", func(f *Facts) { f.CloseReason = "x" }, "status"},
		{"closed ok", func(f *Facts) {
			f.Status, f.ClosedAt, f.ClosedBy = StatusClosed, "2026-12-17T10:00:00Z", "example-actor"
		}, ""},
		// INV-MATTER-4: while closed, closed_at and closed_by are required
		// (close_reason may be empty).
		{"closed without closed_at", func(f *Facts) { f.Status, f.ClosedBy = StatusClosed, "example-actor" }, "status"},
		{"closed without closed_by", func(f *Facts) { f.Status, f.ClosedAt = StatusClosed, "2026-12-17T10:00:00Z" }, "status"},
		{"closed without either", func(f *Facts) { f.Status = StatusClosed }, "status"},
		{"ref relative", func(f *Facts) { f.ExternalRefs = []ExternalRef{{URL: "design"}} }, "external_refs"},
		{"ref no host", func(f *Facts) { f.ExternalRefs = []ExternalRef{{URL: "https://"}} }, "external_refs"},
		{"ref no scheme", func(f *Facts) { f.ExternalRefs = []ExternalRef{{URL: "example.com/x"}} }, "external_refs"},
		{"ref empty label ok", func(f *Facts) { f.ExternalRefs = []ExternalRef{{URL: "https://example.com/x"}} }, ""},
		{"dup ref url", func(f *Facts) {
			f.ExternalRefs = []ExternalRef{{URL: "https://example.com/x"}, {URL: "https://example.com/x", Label: "y"}}
		}, "external_refs"},
		{"multiline description ok", func(f *Facts) { f.Description = "a\nb\n" }, ""},
		// INV-MATTER-4, INV-MATTER-7: created_at (RFC 3339) and created_by are
		// required, so first_seen_at can be created_at.
		{"no created_at", func(f *Facts) { f.CreatedAt = "" }, "created_at"},
		{"created_at not RFC 3339", func(f *Facts) { f.CreatedAt = "yesterday" }, "created_at"},
		{"created_at a date only", func(f *Facts) { f.CreatedAt = "2026-12-01" }, "created_at"},
		{"no created_by", func(f *Facts) { f.CreatedBy = "" }, "created_by"},
		{"blank created_by", func(f *Facts) { f.CreatedBy = "  " }, "created_by"},
		{"created_at with an offset ok", func(f *Facts) { f.CreatedAt = "2026-12-01T10:00:00+01:00" }, ""},
	}
	for _, c := range cases {
		f := openFacts()
		c.mut(&f)
		err := f.Validate()
		if c.want == "" {
			if err != nil {
				t.Errorf("%s: unexpected %v", c.name, err)
			}
			continue
		}
		if got := field(err); got != c.want {
			t.Errorf("%s: field = %s (%v), want %s", c.name, got, err, c.want)
		}
	}
}

// INV-MATTER-5: tags are lowercased on input and bounded.
func TestNormalizeTag(t *testing.T) {
	for in, want := range map[string]string{"Ops": "ops", "q4-plan": "q4-plan", "9": "9", " ops ": "ops"} {
		if got, err := NormalizeTag(in); err != nil || got != want {
			t.Errorf("NormalizeTag(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"🚀", "", "-x", "a b", "a_b", strings.Repeat("a", 41)} {
		if got, err := NormalizeTag(in); err == nil {
			t.Errorf("NormalizeTag(%q) = %q, want error", in, got)
		}
	}
	if _, err := NormalizeTag(strings.Repeat("a", 40)); err != nil {
		t.Errorf("40 chars refused: %v", err)
	}
	var v *ValidationError
	if _, err := NormalizeTag("🚀"); !errors.As(err, &v) || v.Field != "tags" {
		t.Errorf("error = %v, want ValidationError on tags", err)
	}
}
