package deskapi_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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
	var sawNoChanges, sawChanges, sawVia, sawUnknown, sawTruncated, sawRelated, sawNote, sawItem, sawBackend bool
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
			sawBackend = sawBackend || m.Backend != ""
			sawNote = sawNote || (m.NoteSource == deskapi.NoteSourceMatter && m.NoteBy != "" && m.NoteAt != "")
			sawItem = sawItem || (m.NoteSource == deskapi.NoteSourceItem && m.NoteBy == "" && m.NoteAt == "")
		}
		sawRelated = sawRelated || len(v.RelatedItems) > 0
	}
	for name, ok := range map[string]bool{
		"a show without changes": sawNoChanges, "a write with changes": sawChanges, "a reached member": sawVia,
		"an unknown member": sawUnknown, "a truncated member": sawTruncated, "a related item": sawRelated,
		"a written note": sawNote, "an item fallback": sawItem, "a backend": sawBackend,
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

// TestEncodeMatterOmitsEmptyNotes pins that a view with no note and no
// backend encodes exactly as before notes existed: no note key, note_source,
// note_by, note_at or backend on any row, ref, parent, child or related
// matter. INV-MATTER-34, INV-MATTER-75.
func TestEncodeMatterOmitsEmptyNotes(t *testing.T) {
	around := deskapi.MatterAround{MatterRef: deskapi.MatterRef{ID: 4, Ref: "matter:4", Title: "t", Status: "open"}}
	enc, err := deskapi.EncodeMatter(deskapi.MatterView{
		Contract: deskapi.MatterContract, Verb: "show",
		Matter:       deskapi.MatterHead{ID: 1, Ref: "matter:1", Title: "t", Status: "open", ExternalRefs: []deskapi.ExternalRef{{URL: "https://example.com/d", Label: "d"}}},
		Parent:       &around,
		Children:     []deskapi.MatterAround{around},
		Related:      []deskapi.MatterAround{around},
		Members:      []deskapi.Member{{Type: "pr", ID: "acme/api#1", Known: true}},
		RelatedItems: []deskapi.Member{{Type: "pr", ID: "acme/api#2"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"note`, `"backend"`} {
		if strings.Contains(string(enc), key) {
			t.Errorf("a view with no note carries %s:\n%s", key, enc)
		}
	}
	validateJSON(t, loadSchema(t, "matter.schema.json"), enc)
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

// exportSchemaDef returns one of the export schema's line definitions.
func exportSchemaDef(t *testing.T, name string) map[string]any {
	t.Helper()
	defs, _ := loadSchema(t, "matter-export.schema.json")["$defs"].(map[string]any)
	def, ok := defs[name].(map[string]any)
	if !ok {
		t.Fatalf("matter-export.schema.json has no $defs.%s", name)
	}
	return def
}

// TestMatterExportGolden decodes the export golden strictly, line by line,
// checks the header against $defs.header and each matter line against
// $defs.line, and re-encodes it byte for byte. INV-MATTER-43 (a header with
// contract, verb and counter and no timestamp, then {id, version, facts}
// lines in a fixed key order).
func TestMatterExportGolden(t *testing.T) {
	for _, f := range golden(t, "matter-export_*.jsonl") {
		t.Run(filepath.Base(f), func(t *testing.T) {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
			h, err := deskapi.DecodeMatterExportHeader([]byte(lines[0]))
			if err != nil {
				t.Fatal(err)
			}
			if h.Contract != deskapi.MatterExportContract || h.Verb != deskapi.MatterExportVerb {
				t.Errorf("header = %+v", h)
			}
			validateJSON(t, exportSchemaDef(t, "header"), []byte(lines[0]))
			var ms []deskapi.MatterExportLine
			for _, l := range lines[1:] {
				m, err := deskapi.DecodeMatterExportLine([]byte(l))
				if err != nil {
					t.Fatal(err)
				}
				validateJSON(t, exportSchemaDef(t, "line"), []byte(l))
				ms = append(ms, m)
			}
			enc, err := deskapi.EncodeMatterExport(h, ms)
			if err != nil {
				t.Fatal(err)
			}
			if string(enc) != string(raw) {
				t.Errorf("round trip drifted:\n got: %s\nwant: %s", enc, raw)
			}
		})
	}
}

// TestMatterImportGoldens runs the encoder and the strict decoder over every
// import answer golden and checks the schema; between them the goldens hold
// an imported answer with inserted and skipped ids and a failed one with
// problems of each class. INV-MATTER-48, INV-MATTER-49.
func TestMatterImportGoldens(t *testing.T) {
	schema := loadSchema(t, "matter-import.schema.json")
	outcomes := map[string]bool{}
	codes := map[int]bool{}
	for _, f := range golden(t, "matter-import_*.json") {
		t.Run(filepath.Base(f), func(t *testing.T) {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			v, err := deskapi.DecodeMatterImport(raw)
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			if v.Contract != deskapi.MatterImportContract {
				t.Errorf("contract = %q", v.Contract)
			}
			enc, err := deskapi.EncodeMatterImport(v)
			if err != nil {
				t.Fatal(err)
			}
			if compact(t, enc) != compact(t, raw) {
				t.Errorf("round trip drifted:\n got: %s\nwant: %s", compact(t, enc), compact(t, raw))
			}
			validateJSON(t, schema, enc)
			outcomes[v.Outcome] = true
			for _, p := range v.Problems {
				codes[p.Code] = true
			}
		})
	}
	if !outcomes[deskapi.ImportImported] || !outcomes[deskapi.ImportFailed] || !codes[2] || !codes[4] {
		t.Errorf("import goldens cover outcomes %v and problem codes %v; want imported, failed, 2 and 4", outcomes, codes)
	}
}

// TestMatterExportImportRejects is the negative control of the export and
// import contracts: the strict line decoders refuse an unknown member and
// trailing data, an empty answer encodes its lists as [], and the schemas
// refuse an unknown member and a bad outcome.
func TestMatterExportImportRejects(t *testing.T) {
	if _, err := deskapi.DecodeMatterExportLine([]byte(`{"id":1,"version":1,"facts":{},"extra":1}`)); err == nil {
		t.Error("line: unknown member accepted")
	}
	if _, err := deskapi.DecodeMatterExportLine([]byte(`{"id":1,"version":1,"facts":{}} {}`)); err == nil {
		t.Error("line: trailing data accepted")
	}
	if _, err := deskapi.DecodeMatterExportHeader([]byte(`{"contract":"pg-desk.matter-export/v1","verb":"export","counter":1,"at":"x"}`)); err == nil {
		t.Error("header: unknown member (a timestamp) accepted")
	}
	if _, err := deskapi.DecodeMatterImport([]byte(`{"contract":"pg-desk.matter-import/v1","bogus":1}`)); err == nil {
		t.Error("import: unknown member accepted")
	}
	enc, err := deskapi.EncodeMatterImport(deskapi.MatterImport{Contract: deskapi.MatterImportContract, Verb: "import", Outcome: deskapi.ImportNothingToDo})
	if err != nil {
		t.Fatal(err)
	}
	if compact(t, enc) != `{"contract":"pg-desk.matter-import/v1","verb":"import","dry_run":false,"outcome":"nothing_to_do","inserted":[],"skipped":[],"problems":[]}` {
		t.Errorf("empty answer = %s", enc)
	}
	var v any
	if err := json.Unmarshal([]byte(`{"contract":"pg-desk.matter-import/v1","verb":"import","dry_run":false,"outcome":"maybe","inserted":[],"skipped":[],"problems":[{"line":1,"id":0,"field":"","code":3,"msg":"x","extra":1}]}`), &v); err != nil {
		t.Fatal(err)
	}
	if errs := validate(loadSchema(t, "matter-import.schema.json"), v, "$"); len(errs) != 3 {
		t.Errorf("expected 3 schema errors (outcome, code, extra), got %v", errs)
	}
	if err := json.Unmarshal([]byte(`{"id":1,"version":1,"facts":{"matter":{"title":"t","description":"","status":"open","tags":[],"external_refs":[],"links":[{"relation":"blocks","target":{"type":"pr","id":"x"}}],"created_at":"a","created_by":"b","owner":"x"}}}`), &v); err != nil {
		t.Fatal(err)
	}
	if errs := validate(exportSchemaDef(t, "line"), v, "$"); len(errs) != 2 {
		t.Errorf("expected 2 schema errors (relation, owner), got %v", errs)
	}
}
