package matter

import "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"

// SetParent makes p the matter's only parent, or removes the parent when p
// is nil; it reports whether the facts changed.
func (f *Facts) SetParent(p *ID) bool {
	var want *Link
	if p != nil {
		want = &Link{Relation: RelParent, Target: Target{Type: EntityType, ID: p.String()}}
	}
	changed := false
	kept := make([]Link, 0, len(f.Links)+1)
	have := false
	for _, l := range f.Links {
		if l.Relation != RelParent {
			kept = append(kept, l)
			continue
		}
		if want != nil && l.Key() == want.Key() {
			have = true
			kept = append(kept, l)
			continue
		}
		changed = true
	}
	if want != nil && !have {
		kept = append(kept, *want)
		changed = true
	}
	if changed {
		f.Links = kept
	}
	return changed
}

// CanonicalRelated returns the owner of a related pair, the lower id, and the
// other one.
func CanonicalRelated(a, b ID) (owner, other ID) {
	if b < a {
		return b, a
	}
	return a, b
}

// LinkRows returns one stub per link with only ToType, ToID, Relation and
// Evidence set; the store stamps the rest.
func LinkRows(f Facts) []store.XrefLink {
	rows := make([]store.XrefLink, 0, len(f.Links))
	for _, l := range f.Links {
		rows = append(rows, store.XrefLink{
			ToType:   l.Target.Type,
			ToID:     l.Target.ID,
			Relation: string(l.Relation),
			Evidence: "facts",
		})
	}
	return rows
}
