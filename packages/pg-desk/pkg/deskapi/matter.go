package deskapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// The matter contracts: the read (and every writing matter verb's answer) and
// the listing (docs/behavior/pg-desk/matter.md, "Reading a matter" and
// "Finding a matter"). Both are additive-only. The export and import
// contracts are below.
const (
	MatterContract     = "pg-desk.matter/v1"
	MatterListContract = "pg-desk.matter-list/v1"
)

// Via directions: the link runs from the direct member (out) or into it (in).
const (
	DirectionOut = "out"
	DirectionIn  = "in"
)

// Change results of a writing matter verb's changes[].
const (
	ChangeAdded          = "added"
	ChangeAlreadyPresent = "already_present"
	ChangeRemoved        = "removed"
	ChangeUpdated        = "updated"
)

// MatterView is the pg-desk.matter/v1 document: one matter, its members, the
// items related to them and the matters around it.
type MatterView struct {
	Contract string `json:"contract"`
	Verb     string `json:"verb"`
	// Version is the matter's version (after the write, for a writing verb).
	Version int64      `json:"version"`
	Matter  MatterHead `json:"matter"`
	// Parent is the parent matter, null when there is none.
	Parent   *MatterAround  `json:"parent"`
	Children []MatterAround `json:"children"`
	// Related are the matters linked by `related`, from either side.
	Related []MatterAround `json:"related"`
	// Members are the direct members, then the reached ones.
	Members []Member `json:"members"`
	// RelatedItems are the entities a direct member depends on or is blocked
	// by, and a direct member's parent, that are not members themselves.
	RelatedItems []Member `json:"related_items"`
	// NotStored lists every member the store holds no row for.
	NotStored []NotStored `json:"not_stored"`
	Counts    Counts      `json:"counts"`
	// AsOf is the oldest snapshot time among the stored members; absent when
	// no member is stored.
	AsOf string `json:"as_of,omitempty"`
	// Changes is a writing verb's report, one entry per ref or field the call
	// named; absent on a read.
	Changes []Change `json:"changes,omitempty"`
}

// MatterHead is the matter's own record. The closed fields are present only
// while the matter is closed.
type MatterHead struct {
	ID           int64         `json:"id"`
	Ref          string        `json:"ref"`
	Title        string        `json:"title"`
	Description  string        `json:"description"`
	Status       string        `json:"status"`
	Tags         []string      `json:"tags"`
	ExternalRefs []ExternalRef `json:"external_refs"`
	CreatedAt    string        `json:"created_at"`
	CreatedBy    string        `json:"created_by"`
	ClosedAt     string        `json:"closed_at,omitempty"`
	ClosedBy     string        `json:"closed_by,omitempty"`
	CloseReason  string        `json:"close_reason,omitempty"`
}

// The sources of a row's note: the note the matter wrote on its own link or
// ref, and the first meaningful line of the item's own text.
const (
	NoteSourceMatter = "matter"
	NoteSourceItem   = "item"
)

// NoteFields is the one-line hint a read row carries: Note is the matter's
// written note (NoteSource NoteSourceMatter, with NoteBy and NoteAt) or the
// fallback line of the item's own text (NoteSourceItem), and every field is
// absent when the row has neither.
type NoteFields struct {
	Note       string `json:"note,omitempty"`
	NoteSource string `json:"note_source,omitempty"`
	NoteBy     string `json:"note_by,omitempty"`
	NoteAt     string `json:"note_at,omitempty"`
}

// ExternalRef is a reference to something pg-desk does not store.
type ExternalRef struct {
	URL   string `json:"url"`
	Label string `json:"label"`
	NoteFields
}

// MatterRef is a matter named from another matter's read or a listing; its
// links are never expanded.
type MatterRef struct {
	ID     int64    `json:"id"`
	Ref    string   `json:"ref"`
	Title  string   `json:"title"`
	Status string   `json:"status"`
	Tags   []string `json:"tags"`
}

// MatterAround is a matter named from the read of another matter (its parent,
// a child or a related matter): the matter's ref fields and the row's note.
// A listing's item embeds MatterRef alone and so carries no note.
type MatterAround struct {
	MatterRef
	NoteFields
}

// Member is one member (or related item) of a matter.
type Member struct {
	Type  string `json:"type"`
	ID    string `json:"id"`
	Title string `json:"title"`
	// State is the stored state, "" when the snapshot has none or the
	// entity is not stored.
	State string `json:"state"`
	URL   string `json:"url"`
	// SnapshotAt is the stored snapshot's time, "" when not stored.
	SnapshotAt string `json:"snapshot_at"`
	Stale      bool   `json:"stale"`
	// Known is false when the store holds no row for the entity.
	Known bool `json:"known"`
	// Truncated flags a direct member that reached more than the hub cap by
	// some relation and so contributed none by it.
	Truncated bool `json:"truncated"`
	// Via is null for a direct member; else the one link that reached it
	// (for a related item, the link that relates it).
	Via *Via `json:"via"`
	// Backend is the registry backend instance that serves the entity, absent
	// when it is not stored or has none.
	Backend string `json:"backend,omitempty"`
	NoteFields
}

// Via is the link that reached a member: From is the direct member's ref
// ("<type>:<id>"), Direction is DirectionOut or DirectionIn.
type Via struct {
	From      string `json:"from"`
	Relation  string `json:"relation"`
	Direction string `json:"direction"`
}

// NotStored is a member with no stored row and the command that fetches it.
type NotStored struct {
	Type   string `json:"type"`
	ID     string `json:"id"`
	Remedy string `json:"remedy"`
}

// Counts are the sizes of the read's lists: direct and reached members,
// related items and members not stored.
type Counts struct {
	Direct    int `json:"direct"`
	Reached   int `json:"reached"`
	Related   int `json:"related"`
	NotStored int `json:"not_stored"`
}

// Change is one entry of a writing verb's changes[].
type Change struct {
	Ref    string `json:"ref"`
	Result string `json:"result"`
}

// MatterList is the pg-desk.matter-list/v1 document.
type MatterList struct {
	Contract string           `json:"contract"`
	Verb     string           `json:"verb"`
	Matters  []MatterListItem `json:"matters"`
}

// MatterListItem is one listed matter: its ref fields, its parent's id (null
// when none) and its direct member count.
type MatterListItem struct {
	MatterRef
	Parent  *int64 `json:"parent"`
	Members int    `json:"members"`
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func (r MatterRef) normalized() MatterRef {
	r.Tags = orEmpty(r.Tags)
	return r
}

func (a MatterAround) normalized() MatterAround {
	a.MatterRef = a.MatterRef.normalized()
	return a
}

func normalizeRefs(in []MatterAround) []MatterAround {
	out := make([]MatterAround, len(in))
	for i, r := range in {
		out[i] = r.normalized()
	}
	return out
}

// EncodeMatter encodes a matter document as the indented JSON pg-desk
// prints; every nil list is written as [].
func EncodeMatter(v MatterView) ([]byte, error) {
	v.Matter.Tags = orEmpty(v.Matter.Tags)
	v.Matter.ExternalRefs = orEmpty(v.Matter.ExternalRefs)
	if v.Parent != nil {
		p := v.Parent.normalized()
		v.Parent = &p
	}
	v.Children = normalizeRefs(v.Children)
	v.Related = normalizeRefs(v.Related)
	v.Members = orEmpty(v.Members)
	v.RelatedItems = orEmpty(v.RelatedItems)
	v.NotStored = orEmpty(v.NotStored)
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode matter: %w", err)
	}
	return b, nil
}

// DecodeMatter strictly decodes a matter document: an unknown member is an
// error.
func DecodeMatter(data []byte) (MatterView, error) {
	var v MatterView
	if err := decodeStrict(data, &v); err != nil {
		return MatterView{}, fmt.Errorf("decode matter: %w", err)
	}
	return v, nil
}

// EncodeMatterList encodes a matter listing as indented JSON; every nil list
// is written as [].
func EncodeMatterList(l MatterList) ([]byte, error) {
	items := make([]MatterListItem, len(l.Matters))
	for i, m := range l.Matters {
		m.MatterRef = m.normalized()
		items[i] = m
	}
	l.Matters = items
	b, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode matter list: %w", err)
	}
	return b, nil
}

// DecodeMatterList strictly decodes a matter listing.
func DecodeMatterList(data []byte) (MatterList, error) {
	var l MatterList
	if err := decodeStrict(data, &l); err != nil {
		return MatterList{}, fmt.Errorf("decode matter list: %w", err)
	}
	return l, nil
}

func decodeStrict(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// The export and import contracts (docs/behavior/pg-desk/matter.md, "Export
// and import"): the export file is JSON lines, a header then one line per
// matter; the import answer is one document. Both are additive-only.
const (
	MatterExportContract = "pg-desk.matter-export/v1"
	MatterImportContract = "pg-desk.matter-import/v1"
)

// The verb of the export header.
const MatterExportVerb = "export"

// Import outcomes.
const (
	ImportImported    = "imported"
	ImportNothingToDo = "nothing_to_do"
	ImportFailed      = "failed"
)

// MatterExportHeader is the first line of an export: its contract, its verb
// and the last matter id issued. It carries no timestamp, so two exports of
// one store are byte-identical.
type MatterExportHeader struct {
	Contract string `json:"contract"`
	Verb     string `json:"verb"`
	Counter  int64  `json:"counter"`
}

// MatterExportLine is one matter of an export: its id, its version and its
// facts document ({"matter": {...}}).
type MatterExportLine struct {
	ID      int64           `json:"id"`
	Version int64           `json:"version"`
	Facts   json.RawMessage `json:"facts"`
}

// EncodeMatterExport encodes an export: the header and each line as one
// compact JSON line, in the order given, each ending in a newline.
func EncodeMatterExport(h MatterExportHeader, lines []MatterExportLine) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(h); err != nil {
		return nil, fmt.Errorf("encode matter export: header: %w", err)
	}
	for _, l := range lines {
		if err := enc.Encode(l); err != nil {
			return nil, fmt.Errorf("encode matter export: matter %d: %w", l.ID, err)
		}
	}
	return b.Bytes(), nil
}

// DecodeMatterExportHeader strictly decodes an export header line: an unknown
// member or trailing data is an error. It does not check the contract.
func DecodeMatterExportHeader(line []byte) (MatterExportHeader, error) {
	var h MatterExportHeader
	if err := decodeStrictOne(line, &h); err != nil {
		return MatterExportHeader{}, fmt.Errorf("decode matter export header: %w", err)
	}
	return h, nil
}

// DecodeMatterExportLine strictly decodes one matter line of an export: an
// unknown member or trailing data is an error. It does not check the facts.
func DecodeMatterExportLine(line []byte) (MatterExportLine, error) {
	var l MatterExportLine
	if err := decodeStrictOne(line, &l); err != nil {
		return MatterExportLine{}, fmt.Errorf("decode matter export line: %w", err)
	}
	return l, nil
}

// MatterImport is the pg-desk.matter-import/v1 document: what an import did,
// or would do under --dry-run, and every problem it found.
type MatterImport struct {
	Contract string `json:"contract"`
	Verb     string `json:"verb"`
	DryRun   bool   `json:"dry_run"`
	// Outcome is ImportImported, ImportNothingToDo or ImportFailed.
	Outcome string `json:"outcome"`
	// Inserted are the ids written (or, under --dry-run, to be written);
	// Skipped are the ids whose stored facts are identical.
	Inserted []int64 `json:"inserted"`
	Skipped  []int64 `json:"skipped"`
	// Problems are every problem found; any one fails the whole import.
	Problems []ImportProblem `json:"problems"`
}

// ImportProblem is one problem of an import: the file line (1-based), the
// matter id when known (0 otherwise), the field it concerns ("" for the whole
// line), its exit code class (2, 4 or 11) and the message.
type ImportProblem struct {
	Line  int    `json:"line"`
	ID    int64  `json:"id"`
	Field string `json:"field"`
	Code  int    `json:"code"`
	Msg   string `json:"msg"`
}

// EncodeMatterImport encodes an import answer as indented JSON; every nil
// list is written as [].
func EncodeMatterImport(m MatterImport) ([]byte, error) {
	m.Inserted = orEmpty(m.Inserted)
	m.Skipped = orEmpty(m.Skipped)
	m.Problems = orEmpty(m.Problems)
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode matter import: %w", err)
	}
	return b, nil
}

// DecodeMatterImport strictly decodes an import answer.
func DecodeMatterImport(data []byte) (MatterImport, error) {
	var m MatterImport
	if err := decodeStrict(data, &m); err != nil {
		return MatterImport{}, fmt.Errorf("decode matter import: %w", err)
	}
	return m, nil
}

// decodeStrictOne is decodeStrict that also refuses trailing data.
func decodeStrictOne(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("trailing data after the JSON value")
	}
	return nil
}
