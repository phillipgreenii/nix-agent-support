package feed

import (
	"context"
	"maps"
	"time"
)

// lagKey identifies one cached lag figure: the rows a cursor at ackedSeq would
// be delivered depend on the view, the scope and the position alone (plus the
// scope's members, which the entry records).
type lagKey struct {
	view, scope string
	ackedSeq    int64
}

// lagEntry is the lag of a cursor over the log up to scannedTo, so the next
// Positions call scans only the rows appended since. It is valid only for the
// member set and the prune generation it was computed under.
type lagEntry struct {
	scannedTo int64
	pruneGen  uint64
	members   map[string]struct{}
	lagRows   int
	oldest    time.Time
}

// Position is the state of one stored cursor: its acknowledged sequence number,
// the head of the log, how many rows a poll would deliver after the position
// (LagRows), when the oldest of them was recorded (OldestUnacked, zero when
// none) and when the cursor was last seen.
type Position struct {
	Consumer, View, Scope string
	AckedSeq, Head        int64
	LagRows               int
	OldestUnacked, SeenAt time.Time
}

// Positions lists every stored cursor. LagRows counts, without running any
// query, the rows a poll of the cursor would deliver after its position,
// filtered by the scope's stored members; Head is 0 for an empty log. A cursor
// of a view that is no longer registered counts no lag.
//
// The lag of each cursor is kept between calls and extended with only the rows
// appended since, so the cost of a call does not grow with the retained log; a
// change of the scope's members or a prune of the log recomputes it in full.
func (f *Feed) Positions(ctx context.Context) ([]Position, error) {
	cursors, err := f.cfg.Store.ListConsumers(ctx)
	if err != nil {
		return nil, err
	}
	head, err := f.cfg.Store.ChangeHead(ctx)
	if err != nil {
		return nil, err
	}
	sets := map[string]memberSet{}
	f.lagMu.Lock()
	defer f.lagMu.Unlock()
	gen := f.pruneGen.Load()
	kept := make(map[lagKey]lagEntry, len(cursors))
	out := make([]Position, 0, len(cursors))
	for _, c := range cursors {
		p := Position{Consumer: c.Consumer, View: c.View, Scope: c.Scope, AckedSeq: c.AckedSeq, Head: head, SeenAt: c.SeenAt}
		view, verr := f.resolveView(c.View)
		if c.AckedSeq < head && verr == nil {
			set, ok := sets[c.Scope]
			if !ok {
				set = newMemberSet(nil, f.cfg.Spec.FoldRef)
				if f.cfg.Queries.Known(c.Scope) {
					m, err := f.cfg.Queries.Members(ctx, c.Scope)
					if err != nil {
						return nil, err
					}
					set = newMemberSet(m.Refs, f.cfg.Spec.FoldRef)
				}
				sets[c.Scope] = set
			}
			k := lagKey{view: c.View, scope: c.Scope, ackedSeq: c.AckedSeq}
			e, ok := f.lagCache[k]
			if !ok || e.pruneGen != gen || e.scannedTo > head || !maps.Equal(e.members, set.m) {
				e = lagEntry{scannedTo: c.AckedSeq, pruneGen: gen, members: maps.Clone(set.m)}
			}
			if e.scannedTo < head {
				rows, _, err := f.scan(ctx, view, c.Scope, e.scannedTo, head, 0, set)
				if err != nil {
					return nil, err
				}
				e.lagRows += len(rows)
				for _, r := range rows {
					if e.oldest.IsZero() || r.At.Before(e.oldest) {
						e.oldest = r.At
					}
				}
				e.scannedTo = head
			}
			kept[k] = e
			p.LagRows, p.OldestUnacked = e.lagRows, e.oldest
		}
		out = append(out, p)
	}
	f.lagCache = kept
	return out, nil
}
