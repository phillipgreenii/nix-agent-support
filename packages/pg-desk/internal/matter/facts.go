package matter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Matter statuses.
const (
	StatusOpen   = "open"
	StatusClosed = "closed"
)

const maxTitleRunes = 200

var tagRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// ExternalRef points at something pg-desk does not store.
type ExternalRef struct {
	URL   string `json:"url"`
	Label string `json:"label"`
	Note
}

// Facts is a matter's facts document. It marshals under a top-level
// "matter" key.
type Facts struct {
	Title        string        `json:"title"`
	Description  string        `json:"description"`
	Status       string        `json:"status"`
	Tags         []string      `json:"tags"`
	ExternalRefs []ExternalRef `json:"external_refs"`
	Links        []Link        `json:"links"`
	CreatedAt    string        `json:"created_at"`
	CreatedBy    string        `json:"created_by"`
	ClosedAt     string        `json:"closed_at,omitempty"`
	ClosedBy     string        `json:"closed_by,omitempty"`
	CloseReason  string        `json:"close_reason,omitempty"`
}

// factsBody has no methods, so marshalling it does not recurse.
type factsBody Facts

type factsDoc struct {
	Matter *factsBody `json:"matter"`
}

// MarshalJSON writes {"matter": {...}} with empty lists as [].
func (f Facts) MarshalJSON() ([]byte, error) {
	if f.Tags == nil {
		f.Tags = []string{}
	}
	if f.ExternalRefs == nil {
		f.ExternalRefs = []ExternalRef{}
	}
	if f.Links == nil {
		f.Links = []Link{}
	}
	b := factsBody(f)
	return json.Marshal(factsDoc{Matter: &b})
}

// DecodeFacts reads a facts document, refusing unknown fields, a missing
// matter section and trailing data.
func DecodeFacts(b []byte) (Facts, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var doc factsDoc
	if err := dec.Decode(&doc); err != nil {
		return Facts{}, fmt.Errorf("matter facts: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return Facts{}, fmt.Errorf("matter facts: trailing data after the document")
	}
	if doc.Matter == nil {
		return Facts{}, fmt.Errorf(`matter facts: missing "matter" section`)
	}
	return Facts(*doc.Matter), nil
}

// ValidationError names the facts field that broke a rule.
type ValidationError struct{ Field, Msg string }

func (e *ValidationError) Error() string { return e.Field + ": " + e.Msg }

func bad(field, format string, a ...any) error {
	return &ValidationError{Field: field, Msg: fmt.Sprintf(format, a...)}
}

// NormalizeTag lowercases and checks one tag.
func NormalizeTag(s string) (string, error) {
	t := strings.ToLower(strings.TrimSpace(s))
	if !tagRE.MatchString(t) {
		return "", bad("tags", "tag %q must be 1 to 40 characters of a-z, 0-9 and -, starting with a letter or digit", s)
	}
	return t, nil
}

// Validate applies the per-line checks to the facts.
func (f Facts) Validate() error {
	if n := utf8.RuneCountInString(f.Title); n < 1 || n > maxTitleRunes {
		return bad("title", "must be 1 to %d characters, got %d", maxTitleRunes, n)
	}
	if strings.ContainsAny(f.Title, "\r\n") {
		return bad("title", "must be one line")
	}
	// created_at and created_by are required: a create sets both, and an
	// import line that lacks one would store an invented empty value and a
	// first_seen_at that is not created_at (INV-MATTER-4, INV-MATTER-7).
	if f.CreatedAt == "" {
		return bad("created_at", "is required")
	}
	if _, err := time.Parse(time.RFC3339, f.CreatedAt); err != nil {
		return bad("created_at", "%q is not an RFC 3339 time", f.CreatedAt)
	}
	if strings.TrimSpace(f.CreatedBy) == "" {
		return bad("created_by", "is required")
	}
	switch f.Status {
	case StatusOpen:
		if f.ClosedAt != "" || f.ClosedBy != "" || f.CloseReason != "" {
			return bad("status", "an open matter must not carry closed_at, closed_by or close_reason")
		}
	case StatusClosed:
		if f.ClosedAt == "" || f.ClosedBy == "" {
			return bad("status", "a closed matter must carry closed_at and closed_by")
		}
	default:
		return bad("status", "must be %q or %q, got %q", StatusOpen, StatusClosed, f.Status)
	}
	for i, t := range f.Tags {
		if !tagRE.MatchString(t) {
			return bad("tags", "tag %q must be 1 to 40 characters of a-z, 0-9 and -, starting with a letter or digit", t)
		}
		if i > 0 && f.Tags[i-1] >= t {
			return bad("tags", "tags must be unique and sorted; %q follows %q", t, f.Tags[i-1])
		}
	}
	seenURL := map[string]bool{}
	for _, r := range f.ExternalRefs {
		u, err := url.Parse(r.URL)
		if err != nil || !u.IsAbs() || u.Host == "" {
			return bad("external_refs", "%q is not an absolute URL with a scheme and a host", r.URL)
		}
		if seenURL[r.URL] {
			return bad("external_refs", "two refs share the URL %q", r.URL)
		}
		seenURL[r.URL] = true
		if err := validateNote("external_refs", r.Note); err != nil {
			return err
		}
	}
	parents := 0
	seenLink := map[LinkKey]bool{}
	for _, l := range f.Links {
		if err := validateLink(l); err != nil {
			return err
		}
		if err := validateNote("links", l.Note); err != nil {
			return err
		}
		if seenLink[l.Key()] {
			return bad("links", "%s %s appears twice", l.Relation, l.Target.Ref())
		}
		seenLink[l.Key()] = true
		if l.Relation == RelParent {
			parents++
		}
	}
	if parents > 1 {
		return bad("links", "a matter has at most one parent, got %d", parents)
	}
	return nil
}

func validateLink(l Link) error {
	switch l.Relation {
	case RelIncludes:
		switch l.Target.Type {
		case "pr", "issue", "thread":
		default:
			return bad("links", "includes takes a pr, issue or thread, got %q", l.Target.Type)
		}
	case RelParent, RelRelated:
		if l.Target.Type != EntityType {
			return bad("links", "%s takes a matter, got %q", l.Relation, l.Target.Type)
		}
	default:
		return bad("links", "unknown relation %q; use includes, parent or related", l.Relation)
	}
	if l.Target.ID == "" {
		return bad("links", "%s target has no id", l.Relation)
	}
	if l.Target.Type == EntityType {
		if n, err := ParseID(l.Target.ID); err != nil || n.String() != l.Target.ID {
			return bad("links", "matter target id %q is not a positive integer", l.Target.ID)
		}
	}
	return nil
}

// AddLink appends l unless present; it reports whether it changed anything.
func (f *Facts) AddLink(l Link) bool {
	for _, have := range f.Links {
		if have.Key() == l.Key() {
			return false
		}
	}
	f.Links = append(f.Links, l)
	return true
}

// RemoveLink removes l; it reports whether it was present.
func (f *Facts) RemoveLink(l Link) bool {
	for i, have := range f.Links {
		if have.Key() == l.Key() {
			f.Links = append(f.Links[:i:i], f.Links[i+1:]...)
			return true
		}
	}
	return false
}

// AddTag inserts an already-normalized tag, keeping the list sorted and
// unique; it reports whether it changed anything.
func (f *Facts) AddTag(t string) bool {
	i := sort.SearchStrings(f.Tags, t)
	if i < len(f.Tags) && f.Tags[i] == t {
		return false
	}
	f.Tags = append(f.Tags, "")
	copy(f.Tags[i+1:], f.Tags[i:])
	f.Tags[i] = t
	return true
}

// RemoveTag removes a tag; it reports whether it was present.
func (f *Facts) RemoveTag(t string) bool {
	i := sort.SearchStrings(f.Tags, t)
	if i >= len(f.Tags) || f.Tags[i] != t {
		return false
	}
	f.Tags = append(f.Tags[:i:i], f.Tags[i+1:]...)
	return true
}

// AddRef appends r unless a ref with its URL exists (the stored label is
// kept); it reports whether it changed anything.
func (f *Facts) AddRef(r ExternalRef) bool {
	for _, have := range f.ExternalRefs {
		if have.URL == r.URL {
			return false
		}
	}
	f.ExternalRefs = append(f.ExternalRefs, r)
	return true
}

// RemoveRef removes the ref with this URL; it reports whether it existed.
func (f *Facts) RemoveRef(u string) bool {
	for i, have := range f.ExternalRefs {
		if have.URL == u {
			f.ExternalRefs = append(f.ExternalRefs[:i:i], f.ExternalRefs[i+1:]...)
			return true
		}
	}
	return false
}
