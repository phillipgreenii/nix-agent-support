package deskapi_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/pkg/deskapi"
)

// TestMatterContractGoldens runs the producer's encoder and the strict decoder
// over every matter and matter-list golden and checks each against its
// schema, as TestGoldenView does for the view. INV-MATTER-34 (the
// pg-desk.matter/v1 document, with version and changes[] on a write) and
// INV-MATTER-35 (the pg-desk.matter-list/v1 document).
func TestMatterContractGoldens(t *testing.T) {
	t.Run("matter", func(t *testing.T) {
		schema := loadSchema(t, "matter.schema.json")
		for _, f := range golden(t, "matter_*.json") {
			t.Run(filepath.Base(f), func(t *testing.T) {
				raw, err := os.ReadFile(f)
				if err != nil {
					t.Fatal(err)
				}
				v, err := deskapi.DecodeMatter(raw)
				if err != nil {
					t.Fatalf("decode: %v", err)
				}
				if v.Contract != deskapi.MatterContract {
					t.Errorf("contract = %q, want %q", v.Contract, deskapi.MatterContract)
				}
				enc, err := deskapi.EncodeMatter(v)
				if err != nil {
					t.Fatal(err)
				}
				if compact(t, enc) != compact(t, raw) {
					t.Errorf("round trip drifted:\n got: %s\nwant: %s", compact(t, enc), compact(t, raw))
				}
				validateJSON(t, schema, enc)
			})
		}
	})
	t.Run("matter-list", func(t *testing.T) {
		schema := loadSchema(t, "matter-list.schema.json")
		for _, f := range golden(t, "matter-list_*.json") {
			t.Run(filepath.Base(f), func(t *testing.T) {
				raw, err := os.ReadFile(f)
				if err != nil {
					t.Fatal(err)
				}
				v, err := deskapi.DecodeMatterList(raw)
				if err != nil {
					t.Fatalf("decode: %v", err)
				}
				if v.Contract != deskapi.MatterListContract {
					t.Errorf("contract = %q, want %q", v.Contract, deskapi.MatterListContract)
				}
				enc, err := deskapi.EncodeMatterList(v)
				if err != nil {
					t.Fatal(err)
				}
				if compact(t, enc) != compact(t, raw) {
					t.Errorf("round trip drifted:\n got: %s\nwant: %s", compact(t, enc), compact(t, raw))
				}
				validateJSON(t, schema, enc)
			})
		}
	})
}

// TestMatterGoldensCoverTheShapes pins that the goldens exercise what the
// contract allows: a show with no changes (the key absent), a write with
// changes, a reached member with via, an unknown member listed in
// not_stored, a truncated hub, a related item, and a list entry with and
// without a parent. INV-MATTER-33, INV-MATTER-34.
func TestMatterGoldensCoverTheShapes(t *testing.T) {
	var sawNoChanges, sawChanges, sawVia, sawUnknown, sawTruncated, sawRelated bool
	for _, f := range golden(t, "matter_*.json") {
		raw, _ := os.ReadFile(f)
		var probe map[string]json.RawMessage
		if err := json.Unmarshal(raw, &probe); err != nil {
			t.Fatal(err)
		}
		v, err := deskapi.DecodeMatter(raw)
		if err != nil {
			t.Fatal(err)
		}
		if _, has := probe["changes"]; has {
			sawChanges = true
		} else {
			sawNoChanges = true
		}
		for _, m := range v.Members {
			sawVia = sawVia || m.Via != nil
			sawUnknown = sawUnknown || !m.Known
			sawTruncated = sawTruncated || m.Truncated
		}
		sawRelated = sawRelated || len(v.RelatedItems) > 0
	}
	for name, ok := range map[string]bool{
		"a show without changes": sawNoChanges, "a write with changes": sawChanges, "a reached member": sawVia,
		"an unknown member": sawUnknown, "a truncated member": sawTruncated, "a related item": sawRelated,
	} {
		if !ok {
			t.Errorf("no matter golden carries %s", name)
		}
	}
	var withParent, withoutParent bool
	for _, f := range golden(t, "matter-list_*.json") {
		raw, _ := os.ReadFile(f)
		l, err := deskapi.DecodeMatterList(raw)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range l.Matters {
			withParent = withParent || m.Parent != nil
			withoutParent = withoutParent || m.Parent == nil
		}
	}
	if !withParent || !withoutParent {
		t.Errorf("matter-list goldens: with parent %v, without %v; want both", withParent, withoutParent)
	}
}

// TestMatterDecodeRejectsUnknownMembers pins the strict decoders.
func TestMatterDecodeRejectsUnknownMembers(t *testing.T) {
	if _, err := deskapi.DecodeMatter([]byte(`{"contract":"pg-desk.matter/v1","bogus":1}`)); err == nil {
		t.Error("matter: unknown member accepted")
	}
	if _, err := deskapi.DecodeMatterList([]byte(`{"contract":"pg-desk.matter-list/v1","bogus":1}`)); err == nil {
		t.Error("matter-list: unknown member accepted")
	}
}

// TestMatterEncodeEmptyLists pins that a zero view encodes its lists as []
// (never null) and omits changes, so a reader can rely on the arrays.
func TestMatterEncodeEmptyLists(t *testing.T) {
	enc, err := deskapi.EncodeMatter(deskapi.MatterView{
		Contract: deskapi.MatterContract, Verb: "show",
		Matter: deskapi.MatterHead{ID: 1, Ref: "matter:1", Title: "t", Status: "open"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(enc, &got); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"children", "related", "members", "related_items", "not_stored"} {
		if string(got[k]) != "[]" {
			t.Errorf("%s = %s, want []", k, got[k])
		}
	}
	if _, has := got["changes"]; has {
		t.Error("changes present on a view with none")
	}
	if _, has := got["as_of"]; has {
		t.Error("as_of present on a view with no stored member")
	}
	if string(got["parent"]) != "null" {
		t.Errorf("parent = %s, want null", got["parent"])
	}
	validateJSON(t, loadSchema(t, "matter.schema.json"), enc)
	enc, err = deskapi.EncodeMatterList(deskapi.MatterList{Contract: deskapi.MatterListContract, Verb: "list"})
	if err != nil {
		t.Fatal(err)
	}
	if compact(t, enc) != `{"contract":"pg-desk.matter-list/v1","verb":"list","matters":[]}` {
		t.Errorf("empty list = %s", enc)
	}
}

// TestMatterSchemaRejectsBadDocuments is the negative control of the matter
// schemas: an unknown member, a bad via direction, a bad change result and a
// non-integer list parent each fail.
func TestMatterSchemaRejectsBadDocuments(t *testing.T) {
	schema := loadSchema(t, "matter.schema.json")
	bad := `{"contract":"pg-desk.matter/v1","verb":"show","version":1,
	"matter":{"id":1,"ref":"matter:1","title":"t","description":"","status":"open","tags":[],"external_refs":[],"created_at":"a","created_by":"b"},
	"parent":null,"children":[],"related":[],
	"members":[{"type":"pr","id":"x","title":"","state":"","url":"","snapshot_at":"","stale":false,"known":true,"truncated":false,"via":{"from":"pr:y","relation":"jira","direction":"sideways"},"extra":1}],
	"related_items":[],"not_stored":[],"counts":{"direct":0,"reached":1,"related":0,"not_stored":0},
	"changes":[{"ref":"pr:x","result":"maybe"}]}`
	var v any
	if err := json.Unmarshal([]byte(bad), &v); err != nil {
		t.Fatal(err)
	}
	if errs := validate(schema, v, "$"); len(errs) < 3 {
		t.Errorf("expected at least 3 schema errors, got %v", errs)
	}
	list := loadSchema(t, "matter-list.schema.json")
	if err := json.Unmarshal([]byte(`{"contract":"pg-desk.matter-list/v1","verb":"list","matters":[{"id":1,"ref":"matter:1","title":"t","status":"open","tags":[],"parent":"4","members":0}]}`), &v); err != nil {
		t.Fatal(err)
	}
	if errs := validate(list, v, "$"); len(errs) != 1 {
		t.Errorf("expected 1 schema error (parent), got %v", errs)
	}
}
