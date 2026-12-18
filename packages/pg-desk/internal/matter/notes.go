package matter

import (
	"strings"
	"time"
	"unicode/utf8"
)

// MaxNoteRunes is the longest note text, counted in runes as titles are.
const MaxNoteRunes = 120

// Note is the one-line note a matter keeps on a link or ref it holds. It is
// embedded in Link and ExternalRef, so the facts carry note, note_by and
// note_at on the entry they describe. The three fields are present exactly
// when the note is.
type Note struct {
	Text string `json:"note,omitempty"`
	By   string `json:"note_by,omitempty"`
	At   string `json:"note_at,omitempty"`
}

// LinkKey is the identity of a link: its relation and target, never its note.
type LinkKey struct {
	Relation Relation
	Target   Target
}

// Key returns the link's identity.
func (l Link) Key() LinkKey { return LinkKey{Relation: l.Relation, Target: l.Target} }

// NormalizeNoteText trims a note text and checks it: valid UTF-8, one line (no
// CR, LF, VT, FF, NEL, LS or PS), 1 to
// MaxNoteRunes runes after trimming, not starting with "~". field names the
// facts field of the error ("links" or "external_refs").
func NormalizeNoteText(s, field string) (string, error) {
	if !utf8.ValidString(s) {
		return "", bad(field, "a note must be valid UTF-8")
	}
	t := strings.TrimSpace(s)
	if strings.ContainsAny(t, "\r\n\v\f\u0085\u2028\u2029") {
		return "", bad(field, "a note must be one line")
	}
	if n := utf8.RuneCountInString(t); n < 1 || n > MaxNoteRunes {
		return "", bad(field, "a note must be 1 to %d characters after trimming, got %d", MaxNoteRunes, n)
	}
	if strings.HasPrefix(t, "~") {
		return "", bad(field, "a note must not start with ~")
	}
	return t, nil
}

func setNote(cur *Note, n Note) string {
	switch cur.Text {
	case "":
		*cur = n
		return "added"
	case n.Text:
		return "already_present"
	}
	*cur = n
	return "updated"
}

// SetLinkNote sets the note on the link with key k. The result is "added",
// "updated" or "already_present" (equal text keeps the stored By and At);
// found is false, and nothing changes, when the matter holds no such link.
func (f *Facts) SetLinkNote(k LinkKey, n Note) (result string, found bool) {
	for i := range f.Links {
		if f.Links[i].Key() == k {
			return setNote(&f.Links[i].Note, n), true
		}
	}
	return "", false
}

// SetRefNote sets the note on the ref with this URL, as SetLinkNote does.
func (f *Facts) SetRefNote(url string, n Note) (result string, found bool) {
	for i := range f.ExternalRefs {
		if f.ExternalRefs[i].URL == url {
			return setNote(&f.ExternalRefs[i].Note, n), true
		}
	}
	return "", false
}

// ClearLinkNote removes the note on the link with key k. cleared is false
// when the link carries none; found is false when there is no such link.
func (f *Facts) ClearLinkNote(k LinkKey) (cleared, found bool) {
	for i := range f.Links {
		if f.Links[i].Key() == k {
			cleared = f.Links[i].Note != (Note{})
			f.Links[i].Note = Note{}
			return cleared, true
		}
	}
	return false, false
}

// ClearRefNote removes the note on the ref with this URL, as ClearLinkNote
// does.
func (f *Facts) ClearRefNote(url string) (cleared, found bool) {
	for i := range f.ExternalRefs {
		if f.ExternalRefs[i].URL == url {
			cleared = f.ExternalRefs[i].Note != (Note{})
			f.ExternalRefs[i].Note = Note{}
			return cleared, true
		}
	}
	return false, false
}

// WithoutNotes returns a deep copy of the facts with every note zeroed. The
// closed check compares a before and an after copy through it; the caller
// takes the before copy ahead of the mutation, because SetLinkNote edits
// f.Links[i] in place.
func (f Facts) WithoutNotes() Facts {
	g := f
	if f.Tags != nil {
		g.Tags = append([]string{}, f.Tags...)
	}
	if f.Links != nil {
		g.Links = make([]Link, len(f.Links))
		for i, l := range f.Links {
			l.Note = Note{}
			g.Links[i] = l
		}
	}
	if f.ExternalRefs != nil {
		g.ExternalRefs = make([]ExternalRef, len(f.ExternalRefs))
		for i, r := range f.ExternalRefs {
			r.Note = Note{}
			g.ExternalRefs[i] = r
		}
	}
	return g
}

// LinkNote returns the note on the link with key k and whether the link
// exists.
func (f Facts) LinkNote(k LinkKey) (Note, bool) {
	for _, l := range f.Links {
		if l.Key() == k {
			return l.Note, true
		}
	}
	return Note{}, false
}

// RefNote returns the note on the ref with this URL and whether it exists.
func (f Facts) RefNote(url string) (Note, bool) {
	for _, r := range f.ExternalRefs {
		if r.URL == url {
			return r.Note, true
		}
	}
	return Note{}, false
}

// validateNote checks the note fields of one entry.
func validateNote(field string, n Note) error {
	if n == (Note{}) {
		return nil
	}
	if n.Text == "" {
		return bad(field, "note_by and note_at are present only with a note")
	}
	t, err := NormalizeNoteText(n.Text, field)
	if err != nil {
		return err
	}
	if t != n.Text {
		return bad(field, "a stored note must be trimmed")
	}
	if strings.TrimSpace(n.By) == "" || n.At == "" {
		return bad(field, "a note must carry note_by and note_at")
	}
	if _, err := time.Parse(time.RFC3339, n.At); err != nil {
		return bad(field, "note_at %q is not an RFC 3339 time", n.At)
	}
	return nil
}
