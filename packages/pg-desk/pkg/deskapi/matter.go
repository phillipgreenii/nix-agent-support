package deskapi

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// The matter contracts: the read (and every writing matter verb's answer) and
// the listing (docs/behavior/pg-desk/matter.md, "Reading a matter" and
// "Finding a matter"). Both are additive-only.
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
	Parent   *MatterRef  `json:"parent"`
	Children []MatterRef `json:"children"`
	// Related are the matters linked by `related`, from either side.
	Related []MatterRef `json:"related"`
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

// ExternalRef is a reference to something pg-desk does not store.
type ExternalRef struct {
	URL   string `json:"url"`
	Label string `json:"label"`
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

func normalizeRefs(in []MatterRef) []MatterRef {
	out := make([]MatterRef, len(in))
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
