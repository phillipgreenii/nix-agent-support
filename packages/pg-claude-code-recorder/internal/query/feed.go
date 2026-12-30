package query

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/wire"
)

// The feed's sequence space. A record's sequence is twice its id; a reset
// entry (a parse_resets row) sorts just before the first record id its
// re-parse or new generation inserted, at twice next_rec minus one. A cursor is
// "<epoch>:<sequence>", opaque to clients and totally ordered within an epoch.

// RecSeq is the sequence of record id.
func RecSeq(id int64) int64 { return 2 * id }

// ResetSeq is the sequence of a reset whose first following record id is next.
func ResetSeq(next int64) int64 { return 2*next - 1 }

// Cursor formats a cursor.
func Cursor(epoch, seq int64) string { return fmt.Sprintf("%d:%d", epoch, seq) }

// ParseCursor parses "<epoch>:<sequence>".
func ParseCursor(s string) (epoch, seq int64, ok bool) {
	e, q, found := strings.Cut(s, ":")
	if !found {
		return 0, 0, false
	}
	var err1, err2 error
	epoch, err1 = strconv.ParseInt(e, 10, 64)
	seq, err2 = strconv.ParseInt(q, 10, 64)
	return epoch, seq, err1 == nil && err2 == nil && epoch >= 0 && seq >= 0
}

// Head reads, in one transaction, the epoch, the head sequence (the greatest
// sequence committed) and the greatest record id. A failed statement (the
// request context ending, the query deadline) is returned, never read as zero:
// a zero epoch or head would make a cursor look expired.
func Head(tx store.Querier) (epoch, head, maxRec int64, err error) {
	var s string
	switch err := tx.QueryRow(`SELECT value FROM meta WHERE key='epoch'`).Scan(&s); {
	case err == nil:
		epoch, _ = strconv.ParseInt(s, 10, 64)
	case !errors.Is(err, sql.ErrNoRows):
		return 0, 0, 0, err
	}
	if err := tx.QueryRow(`SELECT COALESCE((SELECT seq FROM sqlite_sequence WHERE name='records'),0)`).Scan(&maxRec); err != nil {
		return 0, 0, 0, err
	}
	head = RecSeq(maxRec)
	var next int64
	if err := tx.QueryRow(`SELECT COALESCE(MAX(next_rec),0) FROM parse_resets`).Scan(&next); err != nil {
		return 0, 0, 0, err
	}
	if next > 0 && ResetSeq(next) > head {
		head = ResetSeq(next)
	}
	return epoch, head, maxRec, nil
}

// Selection is a bounded read of records by id for the feed and the snapshot.
type Selection struct {
	Where   *Filter
	Project []string
	// AfterID and UpToID bound the record ids (exclusive, inclusive).
	AfterID, UpToID int64
	Limit           int
	// CurGenOnly keeps only records of each file's current generation (the
	// snapshot); the feed delivers every generation it committed.
	CurGenOnly bool
	// typePin, when set, adds r.type=? so the (source, type) index delivers the
	// page in id order with no sort (see Engine.selectByType).
	typePin *string
	// srcPin is the pinned source, set with typePin: the statement then names
	// both columns and reads records through records_source_type.
	srcPin string
}

// Selected is one record read for the feed.
type Selected struct {
	ID     int64
	Ref    RecordRef
	Fields map[string]any
}

// LimitOf applies the default (1,000) and maximum (10,000) page size.
func LimitOf(n int) int { return limitOf(n) }

// selectQuery compiles a Selection into its statement, arguments, field names
// and columns.
func (e *Engine) selectQuery(sel Selection) (string, []any, []string, []colSpec, *wire.Error) {
	b := e.builder()
	b.idWalk = true
	b.sourceIdx = sel.typePin != nil
	names := sel.Project
	if len(names) == 0 {
		names = []string{"type", "session", "time"}
	}
	cols := make([]colSpec, len(names))
	for i, n := range names {
		c, err := b.col(n)
		if err != nil {
			return "", nil, nil, nil, err
		}
		cols[i] = c
	}
	wsql, wargs, err := b.where(sel.Where)
	if err != nil {
		return "", nil, nil, nil, err
	}
	e.noteFilter("feed", b)
	selects := []string{"r.id", "r.file_id", "r.gen", "r.off", "r.item"}
	for _, c := range cols {
		selects = append(selects, c.expr)
	}
	from := base(!sel.CurGenOnly)
	if sel.typePin != nil {
		from = strings.Replace(from, "FROM records r", "FROM records r INDEXED BY records_source_type", 1)
	}
	q := "SELECT " + strings.Join(selects, ",") + from + " " + strings.Join(b.joins, " ") +
		" WHERE r.id>? AND r.id<=? AND (" + wsql + ")"
	// Statement text order: the field joins, the id bounds, the filter, the type pin, the limit.
	args := append(append([]any{}, b.joinArgs...), sel.AfterID, sel.UpToID)
	args = append(args, wargs...)
	if sel.typePin != nil {
		q += " AND r.source=? AND r.type=?"
		args = append(args, sel.srcPin, *sel.typePin)
	}
	q += " ORDER BY r.id LIMIT ?"
	args = append(args, limitOf(sel.Limit)+1)
	return q, args, names, cols, nil
}

// Select reads up to Limit+1 records in id order (the caller trims and sets
// more). The filter's source, type and item tests never pick an index, so the
// statement walks the id range and stops at its limit instead of reading every
// matching row of the table and sorting them.
//
// A filter that tests nothing but a pinned source and the type is read through
// records_source_type, one read per type it can match (see typesToRead). Any other
// filter walks the ids; the caller bounds that walk with ScanTo.
//
// Every statement issued here MUST name the type when it bounds the id on that
// index. The index is ordered by source, type, id, so without the type the id
// bounds seek nothing: the read visits every entry of the source up to the range,
// which costs most on the last pages of a snapshot.
func (e *Engine) Select(tx store.Querier, sel Selection) ([]Selected, *wire.Error) {
	if !e.narrowRange(sel) {
		if src, types, ok := e.typesToRead(tx, sel.Where); ok {
			if len(types) == 0 {
				// No record can match, but a bad field must still be an error.
				_, _, _, _, werr := e.selectQuery(sel)
				return nil, werr
			}
			return e.selectByType(tx, sel, src, types)
		}
	}
	return e.selectRows(tx, sel)
}

// typesToRead returns the pinned source of a filter and the types selectByType
// reads for it. It reports false when the page must walk the ids instead: the
// filter pins no source, tests something else, or matches too many types.
func (e *Engine) typesToRead(tx store.Querier, where *Filter) (string, []string, bool) {
	src, ok := pinnedSource(where)
	if !ok || !testsOnlySourceAndType(where) {
		return "", nil, false
	}
	types, ok := e.sourceTypes(tx, src)
	if !ok {
		return "", nil, false
	}
	types = matchingTypes(where, src, types)
	return src, types, len(types) <= readTypesMax
}

// defaultWalkMax is Engine.WalkMax when it is zero. A page may look up several
// stored fields for each record it passes, at random places of a store too large for
// the page cache: 20,000 records took up to 19 s of the 25 s query deadline on a
// store of 3 million records.
const defaultWalkMax = 5000

func (e *Engine) walkMax() int64 {
	if e.WalkMax > 0 {
		return e.WalkMax
	}
	return defaultWalkMax
}

// ScanTo returns the last id one page may read of the range (after, upTo]: upTo,
// or an earlier id when Select would walk the ids for a filter that pins a source.
// Such a page could pass any number of records before it finds its limit of matches
// (a long stretch with no failed tool call), hit the query deadline and hit it again
// on every retry. The caller answers a page cut here with fewer entries, or none,
// and more set.
//
// A filter that pins a session is not cut: the session index serves it.
func (e *Engine) ScanTo(tx store.Querier, where *Filter, after, upTo int64) int64 {
	if _, ok := pinnedSource(where); !ok || pinsSession(where) || upTo-after <= e.walkMax() {
		return upTo
	}
	if _, _, ok := e.typesToRead(tx, where); ok {
		return upTo
	}
	return after + e.walkMax()
}

// sourceTypesMax is the most distinct record types sourceTypes lists. readTypesMax
// is the most of them selectByType reads for one page; it applies to the types the
// filter can match, so a filter naming one type of a source with many is still read
// through the index.
const (
	sourceTypesMax = 256
	readTypesMax   = 32
)

// sourceTypes lists the record types of src with one index seek per type (a
// loose scan of records_source_type, so its cost does not grow with the rows of
// the source). It reports false when the source has too many types or a seek
// fails.
func (e *Engine) sourceTypes(tx store.Querier, src string) ([]string, bool) {
	var types []string
	last, after := "", ">=" // the first seek includes an empty type
	for len(types) <= sourceTypesMax {
		var t string
		err := tx.QueryRow(`SELECT type FROM records INDEXED BY records_source_type WHERE source=? AND type`+after+`? ORDER BY type LIMIT 1`, src, last).Scan(&t)
		if errors.Is(err, sql.ErrNoRows) {
			return types, len(types) > 0
		}
		if err != nil {
			return nil, false
		}
		types = append(types, t)
		last, after = t, ">"
	}
	return nil, false
}

// selectByType reads a page type by type: for each type, the (source, type) index delivers
// that type's rows in id order, so the first Limit+1 of each are read without
// sorting or walking the id range, and the merged rows are cut to Limit+1. The
// cost is bounded by the types times the page, not by the rows of the source.
func (e *Engine) selectByType(tx store.Querier, sel Selection, src string, types []string) ([]Selected, *wire.Error) {
	var out []Selected
	for i := range types {
		s := sel
		s.typePin, s.srcPin = &types[i], src
		rows, werr := e.selectRows(tx, s)
		if werr != nil {
			return nil, werr
		}
		out = append(out, rows...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if n := limitOf(sel.Limit) + 1; len(out) > n {
		out = out[:n]
	}
	return out, nil
}

// selectRows runs the page statement of sel.
func (e *Engine) selectRows(tx store.Querier, sel Selection) ([]Selected, *wire.Error) {
	q, args, names, cols, werr := e.selectQuery(sel)
	if werr != nil {
		return nil, werr
	}
	rs, qerr := tx.Query(q, args...)
	if qerr != nil {
		return nil, wire.FromErr(qerr)
	}
	defer func() { _ = rs.Close() }()
	var out []Selected
	for rs.Next() {
		var h Selected
		var fid int64
		var item int
		dest := []any{&h.ID, &fid, &h.Ref.Gen, &h.Ref.Offset, &item}
		vals := make([]any, len(cols))
		for i := range vals {
			dest = append(dest, &vals[i])
		}
		if err := rs.Scan(dest...); err != nil {
			return nil, rowsErr(rs, err)
		}
		h.Ref.File, h.Ref.Item = FileRef(fid), item
		h.Fields = make(map[string]any, len(cols))
		for i, c := range cols {
			h.Fields[names[i]] = present(c.kind, vals[i])
		}
		out = append(out, h)
	}
	if err := rs.Err(); err != nil {
		return nil, wire.FromErr(err)
	}
	return out, nil
}

// rowsErr is the error of a failed Scan. A deadline closes the rows under the
// loop, and Scan then says only that they are closed; rs.Err has the cause.
//
// Every loop over rs.Next MUST also check rs.Err after it: Next returns false for
// the end of the rows and for a deadline alike, and a page cut short by a deadline
// would read as the last page.
func rowsErr(rs *sql.Rows, err error) *wire.Error {
	if cause := rs.Err(); cause != nil {
		err = cause
	}
	return wire.FromErr(err)
}

// testsOnlySourceAndType reports whether every leaf of the filter compares the
// source or the type with named values. selectByType's bound (types times the page)
// holds only for such a filter: with any other test, a type that never satisfies it
// (no tool_use record has item -1) is read to its last row to find nothing, whatever
// the page size. The other operators count as another test, because matchingTypes
// cannot tell which types they rule out.
func testsOnlySourceAndType(f *Filter) bool {
	if f == nil {
		return true
	}
	if f.Not != nil {
		return false
	}
	for _, l := range [][]Filter{f.All, f.Any} {
		for i := range l {
			if !testsOnlySourceAndType(&l[i]) {
				return false
			}
		}
	}
	if f.Field == "" {
		return true
	}
	return (f.Field == "source" || f.Field == "type") && (f.Eq != nil || f.In != nil) &&
		f.Exists == nil && f.Match == "" && f.Contains == "" && f.Range == nil && f.Under == ""
}

// matchingTypes keeps the types a record of src could have and still satisfy the
// filter, so selectByType does not read a type the filter rules out.
func matchingTypes(f *Filter, src string, types []string) []string {
	var out []string
	for _, t := range types {
		if CouldMatch(f, src, map[string]bool{t: true}) {
			out = append(out, t)
		}
	}
	return out
}

// narrowRange reports whether the selection's id range holds at most walkMax ids.
// A caught-up feed cursor polls such a range every few seconds, and walking its few
// ids costs less than one read per type.
func (e *Engine) narrowRange(sel Selection) bool {
	return sel.UpToID > sel.AfterID && sel.UpToID-sel.AfterID <= e.walkMax()
}

// pinnedSource returns the source a filter requires of every match: a source
// equality leaf, or an all holding one.
func pinnedSource(f *Filter) (string, bool) {
	if f == nil {
		return "", false
	}
	if f.Field == "source" && f.Eq != nil {
		var v string
		if jsonString(f.Eq, &v) {
			return v, true
		}
		return "", false
	}
	for i := range f.All {
		if v, ok := pinnedSource(&f.All[i]); ok {
			return v, true
		}
	}
	return "", false
}

// CouldMatch reports whether a filter could match some record of a file whose
// source is src and whose record types are types (empty: unknown). It answers
// from the source and type leaves only and is true wherever it cannot tell, so a
// reset reaches every feed that could hold a record of the file.
func CouldMatch(f *Filter, src string, types map[string]bool) bool {
	if f == nil {
		return true
	}
	switch {
	case len(f.All) > 0:
		for i := range f.All {
			if !CouldMatch(&f.All[i], src, types) {
				return false
			}
		}
		return true
	case len(f.Any) > 0:
		for i := range f.Any {
			if CouldMatch(&f.Any[i], src, types) {
				return true
			}
		}
		return false
	case f.Not != nil, f.Exists != nil, f.Match != "":
		// exists and match are compiled before eq and in, which are then ignored.
		return true
	}
	var want []string
	switch {
	case f.Eq != nil:
		var v string
		if jsonString(f.Eq, &v) {
			want = []string{v}
		} else {
			return true
		}
	case f.In != nil:
		for _, v := range f.In {
			if s, ok := v.(string); ok {
				want = append(want, s)
			} else {
				return true
			}
		}
	default:
		return true
	}
	switch f.Field {
	case "source":
		return contains(want, src)
	case "type":
		if len(types) == 0 {
			return true
		}
		for _, w := range want {
			if types[w] {
				return true
			}
		}
		return false
	}
	return true
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func jsonString(raw []byte, v *string) bool {
	return len(raw) > 1 && raw[0] == '"' && json.Unmarshal(raw, v) == nil
}

// ParseFileRef parses a file id as answers show it (f_12).
func ParseFileRef(s string) (int64, bool) {
	if !strings.HasPrefix(s, "f_") {
		return 0, false
	}
	n, err := strconv.ParseInt(s[2:], 10, 64)
	return n, err == nil && n > 0
}
