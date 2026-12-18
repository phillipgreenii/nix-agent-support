package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	mtRepo = "acme/api"
	mtAt   = "2026-12-16T10:00:00Z"
	mtAt2  = "2026-12-16T11:00:00Z"
)

func mtFacts(title string) json.RawMessage {
	return json.RawMessage(`{"matter":{"title":"` + title + `","status":"open","created_at":"` + mtAt + `","created_by":"example-actor"}}`)
}

// mtWrite runs one MatterTx holding a single Write and returns its result.
func mtWrite(t *testing.T, s *Store, w MatterWrite) (int64, int64) {
	t.Helper()
	var id, version int64
	if err := s.MatterTx(context.Background(), mtRepo, func(tx *MatterTxn) error {
		var err error
		id, version, err = tx.Write(w)
		return err
	}); err != nil {
		t.Fatalf("MatterTx write: %v", err)
	}
	return id, version
}

func mtCreate(t *testing.T, s *Store, title string, links ...XrefLink) int64 {
	t.Helper()
	id, _ := mtWrite(t, s, MatterWrite{Facts: mtFacts(title), Kind: "matter_created", Active: true, Links: links, At: mtAt})
	return id
}

func mtCounter(t *testing.T, s *Store) int64 {
	t.Helper()
	n, err := s.MatterCounter(context.Background())
	if err != nil {
		t.Fatalf("MatterCounter: %v", err)
	}
	return n
}

func mtHistory(t *testing.T, s *Store, id string) []ChangeRecord {
	t.Helper()
	recs, err := s.ListEntityHistory(context.Background(), mtRepo, EntityTypeMatter, id, 0)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	return recs
}

func mtRows(t *testing.T, s *Store, id string) []XrefLink {
	t.Helper()
	links, err := s.ListXrefLinksFrom(context.Background(), mtRepo, EntityTypeMatter, id)
	if err != nil {
		t.Fatalf("list rows: %v", err)
	}
	return links
}

// INV-MATTER-1: ids are positive, assigned in order, never reused, and a
// failed create uses no id.
func TestMatterWriteAllocatesIDs(t *testing.T) {
	s := OpenForTest(t)
	for want := int64(1); want <= 3; want++ {
		if got := mtCreate(t, s, "m"); got != want {
			t.Fatalf("create %d: id = %d", want, got)
		}
	}
	errBoom := errors.New("boom")
	err := s.MatterTx(context.Background(), mtRepo, func(tx *MatterTxn) error {
		id, _, err := tx.Write(MatterWrite{Facts: mtFacts("fourth"), Kind: "matter_created", Active: true, At: mtAt})
		if err != nil {
			return err
		}
		if id != 4 {
			t.Errorf("in-tx id = %d, want 4", id)
		}
		return errBoom
	})
	if !errors.Is(err, errBoom) {
		t.Fatalf("MatterTx err = %v, want boom", err)
	}
	if got := mtCounter(t, s); got != 3 {
		t.Fatalf("counter after failed create = %d, want 3", got)
	}
	if got := mtCreate(t, s, "m"); got != 4 {
		t.Fatalf("next create id = %d, want 4", got)
	}
}

// INV-MATTER-1: an allocation past the highest id a matter may take
// (2^53-1, so every JSON reader reads it exactly) is refused, as is an
// explicit id above it: the counter can never wrap to a negative id, and the
// refused write leaves no row and no counter change.
func TestMatterWriteRefusesIDOverflow(t *testing.T) {
	const maxID = int64(1)<<53 - 1
	for _, last := range []int64{maxID, maxID + 1, math.MaxInt64} {
		s := OpenForTest(t)
		if err := s.MatterTx(context.Background(), mtRepo, func(tx *MatterTxn) error { return tx.RaiseCounter(last) }); err != nil {
			t.Fatal(err)
		}
		err := s.MatterTx(context.Background(), mtRepo, func(tx *MatterTxn) error {
			_, _, err := tx.Write(MatterWrite{Facts: mtFacts("next"), Kind: "matter_created", Active: true, At: mtAt})
			return err
		})
		if err == nil {
			t.Errorf("counter %d: the next create was written", last)
		}
		if ms, err := s.ListMatters(context.Background(), mtRepo); err != nil || len(ms) != 0 {
			t.Errorf("counter %d: rows after a refused create = %v, %v", last, ms, err)
		}
		if got := mtCounter(t, s); got != last {
			t.Errorf("counter %d: counter after a refused create = %d", last, got)
		}
	}
	s := OpenForTest(t)
	err := s.MatterTx(context.Background(), mtRepo, func(tx *MatterTxn) error {
		_, _, err := tx.Write(MatterWrite{ID: maxID + 1, Facts: mtFacts("explicit"), Kind: "matter_imported", ImportVersion: 1, Active: true, At: mtAt})
		return err
	})
	if err == nil {
		t.Error("an explicit id above 2^53-1 was written")
	}
	if id, _ := mtWrite(t, s, MatterWrite{ID: maxID, Facts: mtFacts("at the bound"), Kind: "matter_imported", ImportVersion: 1, Active: true, At: mtAt}); id != maxID {
		t.Errorf("explicit id %d at the bound: id = %d", maxID, id)
	}
}

// INV-MATTER-1: an explicit id above the counter raises it, so a later
// create never takes an id that is already stored.
func TestMatterWriteExplicitIDRaisesCounter(t *testing.T) {
	s := OpenForTest(t)
	mtWrite(t, s, MatterWrite{ID: 5, Facts: mtFacts("five"), ImportVersion: 2, Kind: "matter_imported", Active: true, At: mtAt})
	if got := mtCounter(t, s); got != 5 {
		t.Fatalf("counter = %d, want 5", got)
	}
	if got := mtCreate(t, s, "next"); got != 6 {
		t.Fatalf("next create id = %d, want 6", got)
	}
}

// INV-MATTER-1: RaiseCounter only raises; Counter reads it in the
// transaction.
func TestMatterRaiseCounter(t *testing.T) {
	s := OpenForTest(t)
	err := s.MatterTx(context.Background(), mtRepo, func(tx *MatterTxn) error {
		if n, err := tx.Counter(); err != nil || n != 0 {
			t.Errorf("fresh counter = (%d, %v), want 0", n, err)
		}
		if err := tx.RaiseCounter(9); err != nil {
			return err
		}
		if err := tx.RaiseCounter(4); err != nil {
			return err
		}
		if n, err := tx.Counter(); err != nil || n != 9 {
			t.Errorf("counter = (%d, %v), want 9", n, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := mtCounter(t, s); got != 9 {
		t.Fatalf("committed counter = %d, want 9", got)
	}
}

// INV-MATTER-7, INV-MATTER-8: a create writes every column as listed, at
// version 1, with one record of the given kind and origin pg-desk.
func TestMatterWriteColumns(t *testing.T) {
	s := OpenForTest(t)
	facts := mtFacts("columns")
	id, version := mtWrite(t, s, MatterWrite{Facts: facts, Kind: "matter_created", Active: true, At: mtAt})
	if id != 1 || version != 1 {
		t.Fatalf("(id, version) = (%d, %d), want (1, 1)", id, version)
	}
	var (
		facts2, asOf, hash, firstSeen string
		stale, active, ver            int64
		nulls                         int64
	)
	if err := s.sql.QueryRowContext(
		context.Background(),
		`SELECT facts, as_of, content_hash, first_seen_at, stale, active, version,
		   (head_sha IS NULL) + (hydrated_at IS NULL) + (backend IS NULL) + (watched IS NULL) +
		   (list_fp IS NULL) + (read_attempt_at IS NULL) + (read_ok_at IS NULL)
		 FROM entity WHERE repo = ? AND entity_type = 'matter' AND entity_id = '1'`, mtRepo,
	).Scan(&facts2, &asOf, &hash, &firstSeen, &stale, &active, &ver, &nulls); err != nil {
		t.Fatalf("read row: %v", err)
	}
	sum := sha256.Sum256(facts)
	if facts2 != string(facts) || asOf != mtAt || hash != hex.EncodeToString(sum[:]) || firstSeen != mtAt ||
		stale != 0 || active != 1 || ver != 1 || nulls != 7 {
		t.Fatalf("row = facts %q as_of %q hash %q first_seen %q stale %d active %d version %d nulls %d",
			facts2, asOf, hash, firstSeen, stale, active, ver, nulls)
	}
	recs := mtHistory(t, s, "1")
	if len(recs) != 1 || recs[0].Version != 1 || !slices.Equal(recs[0].Kinds, []string{"matter_created"}) ||
		recs[0].Origin != "pg-desk" || recs[0].At != mtAt {
		t.Fatalf("records = %+v", recs)
	}

	// A closed matter is inactive.
	_, _ = mtWrite(t, s, MatterWrite{ID: 1, ExpectedVersion: 1, Facts: mtFacts("columns"), Kind: "matter_closed", Active: false, At: mtAt2})
	err := s.MatterTx(context.Background(), mtRepo, func(tx *MatterTxn) error {
		e, found, err := tx.Get(1)
		if err != nil || !found {
			t.Errorf("Get = (%v, %v)", found, err)
		}
		if !e.Inactive || e.Version != 2 || e.AsOf != mtAt2 || e.FirstSeenAt != mtAt {
			t.Errorf("closed row = %+v", e)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// INV-MATTER-8: each verb kind appends one record and bumps the version; a
// stale expected version is a conflict that writes nothing.
func TestMatterWriteKinds(t *testing.T) {
	s := OpenForTest(t)
	mtCreate(t, s, "kinds")
	version := int64(1)
	for _, kind := range []string{"matter_updated", "matter_closed", "matter_reopened"} {
		_, v := mtWrite(t, s, MatterWrite{ID: 1, ExpectedVersion: version, Facts: mtFacts(kind), Kind: kind, Active: kind != "matter_closed", At: mtAt2})
		if v != version+1 {
			t.Fatalf("%s: version = %d, want %d", kind, v, version+1)
		}
		version = v
		recs := mtHistory(t, s, "1")
		if recs[0].Version != v || !slices.Equal(recs[0].Kinds, []string{kind}) {
			t.Fatalf("%s: newest record = %+v", kind, recs[0])
		}
	}
	if n := len(mtHistory(t, s, "1")); n != 4 {
		t.Fatalf("records = %d, want 4", n)
	}

	// Kind empty is refused and writes nothing: no row, no version bump, no
	// rows, no record (a no-change write bumps nothing; ReplaceRows is the
	// rows-only path). Both an update and a create are refused.
	before, _, err := s.GetEntity(context.Background(), mtRepo, EntityTypeMatter, "1")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []MatterWrite{
		{
			ID: 1, ExpectedVersion: version, Facts: mtFacts("quiet"), Active: true, At: mtAt2,
			Links: []XrefLink{{ToType: "issue", ToID: "ABC-9", Relation: "includes"}},
		},
		{Facts: mtFacts("quiet-create"), Active: true, At: mtAt2},
	} {
		err := s.MatterTx(context.Background(), mtRepo, func(tx *MatterTxn) error {
			_, _, err := tx.Write(w)
			return err
		})
		if err == nil {
			t.Fatalf("kind-empty write (id %d): no error", w.ID)
		}
	}
	after, _, err := s.GetEntity(context.Background(), mtRepo, EntityTypeMatter, "1")
	if err != nil || after.Version != version || after.Facts != before.Facts || after.AsOf != before.AsOf {
		t.Fatalf("row after refused kind-empty write = %+v (%v), want unchanged %+v", after, err, before)
	}
	if n := len(mtHistory(t, s, "1")); n != 4 {
		t.Fatalf("records after kind-empty write = %d, want 4", n)
	}
	if rows := mtRows(t, s, "1"); len(rows) != 0 {
		t.Fatalf("rows after kind-empty write = %+v, want none", rows)
	}
	if got := mtCounter(t, s); got != 1 {
		t.Fatalf("counter after kind-empty create = %d, want 1", got)
	}

	err = s.MatterTx(context.Background(), mtRepo, func(tx *MatterTxn) error {
		_, _, err := tx.Write(MatterWrite{ID: 1, ExpectedVersion: 1, Facts: mtFacts("stale"), Kind: "matter_updated", Active: true, At: mtAt2})
		return err
	})
	if !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale write err = %v, want ErrVersionConflict", err)
	}
	if n := len(mtHistory(t, s, "1")); n != 4 {
		t.Fatalf("records after conflict = %d, want 4", n)
	}
}

// INV-MATTER-49 (store half), INV-MATTER-8: an import write lands at the
// exported version and first_seen_at, with one matter_imported record there.
func TestMatterWriteImportVersion(t *testing.T) {
	s := OpenForTest(t)
	const created = "2026-01-02T03:04:05Z"
	id, version := mtWrite(t, s, MatterWrite{ID: 3, Facts: mtFacts("imported"), ImportVersion: 7, FirstSeenAt: created, Kind: "matter_imported", Active: true, At: mtAt})
	if id != 3 || version != 7 {
		t.Fatalf("(id, version) = (%d, %d), want (3, 7)", id, version)
	}
	e, found, err := s.GetEntity(context.Background(), mtRepo, EntityTypeMatter, "3")
	if err != nil || !found {
		t.Fatalf("GetEntity = (%v, %v)", found, err)
	}
	if e.Version != 7 || e.FirstSeenAt != created || e.AsOf != mtAt {
		t.Fatalf("row = %+v", e)
	}
	recs := mtHistory(t, s, "3")
	if len(recs) != 1 || recs[0].Version != 7 || !slices.Equal(recs[0].Kinds, []string{"matter_imported"}) || recs[0].Origin != "pg-desk" {
		t.Fatalf("records = %+v", recs)
	}
}

// INV-MATTER-12: the write stamps each link and replaces the matter's
// derived:matter rows so they equal links[]; other entities' rows stay.
func TestMatterWriteStampsLinks(t *testing.T) {
	s := OpenForTest(t)
	ctx := context.Background()
	other := XrefLink{
		Repo: mtRepo, FromType: "pr", FromID: "acme/api#5", ToType: "issue", ToID: "ABC-9",
		Relation: "references", Origin: "derived:body", FirstSeen: mtAt, LastConfirmed: mtAt,
	}
	if err := s.ReplaceDerivedXrefs(ctx, mtRepo, "pr", "acme/api#5", []XrefLink{other}); err != nil {
		t.Fatal(err)
	}
	pr := XrefLink{ToType: "pr", ToID: "acme/api#123", Relation: "includes"}
	issue := XrefLink{ToType: "issue", ToID: "ABC-9", Relation: "includes"}
	id := mtCreate(t, s, "links", pr, issue)
	if id != 1 {
		t.Fatalf("id = %d", id)
	}
	rows := mtRows(t, s, "1")
	if len(rows) != 2 {
		t.Fatalf("rows = %+v", rows)
	}
	for _, r := range rows {
		if r.Repo != mtRepo || r.FromType != EntityTypeMatter || r.FromID != "1" || r.Origin != "derived:matter" ||
			r.Relation != "includes" || r.FirstSeen != mtAt || r.LastConfirmed != mtAt {
			t.Fatalf("row = %+v", r)
		}
	}

	mtWrite(t, s, MatterWrite{ID: 1, ExpectedVersion: 1, Facts: mtFacts("links"), Kind: "matter_updated", Active: true, Links: []XrefLink{issue}, At: mtAt2})
	rows = mtRows(t, s, "1")
	if len(rows) != 1 || rows[0].ToType != "issue" || rows[0].ToID != "ABC-9" || rows[0].FirstSeen != mtAt || rows[0].LastConfirmed != mtAt2 {
		t.Fatalf("rows after second write = %+v", rows)
	}
	others, err := s.ListXrefLinksFrom(ctx, mtRepo, "pr", "acme/api#5")
	if err != nil || len(others) != 1 || others[0].Origin != "derived:body" {
		t.Fatalf("other entity rows = %+v (%v)", others, err)
	}

	// LinksTo sees every row arriving at a target, inside the transaction.
	if err := s.MatterTx(ctx, mtRepo, func(tx *MatterTxn) error {
		got, err := tx.LinksTo(mtRepo, "issue", "ABC-9")
		if err != nil {
			return err
		}
		var from []string
		for _, l := range got {
			from = append(from, l.FromType+":"+l.FromID)
		}
		sort.Strings(from)
		if !slices.Equal(from, []string{"matter:1", "pr:acme/api#5"}) {
			t.Errorf("LinksTo = %v", from)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// INV-MATTER-12: ReplaceRows rewrites the rows only: no version, no record.
func TestMatterReplaceRowsOnly(t *testing.T) {
	s := OpenForTest(t)
	ctx := context.Background()
	mtCreate(t, s, "rows", XrefLink{ToType: "pr", ToID: "acme/api#123", Relation: "includes"})
	if err := s.MatterTx(ctx, mtRepo, func(tx *MatterTxn) error {
		return tx.ReplaceRows(1, []XrefLink{{ToType: "thread", ToID: "t-1", Relation: "includes"}}, mtAt2)
	}); err != nil {
		t.Fatal(err)
	}
	rows := mtRows(t, s, "1")
	if len(rows) != 1 || rows[0].ToType != "thread" || rows[0].Origin != "derived:matter" || rows[0].FirstSeen != mtAt2 {
		t.Fatalf("rows = %+v", rows)
	}
	e, _, err := s.GetEntity(ctx, mtRepo, EntityTypeMatter, "1")
	if err != nil || e.Version != 1 || e.AsOf != mtAt {
		t.Fatalf("row after ReplaceRows = %+v (%v)", e, err)
	}
	if n := len(mtHistory(t, s, "1")); n != 1 {
		t.Fatalf("records = %d, want 1", n)
	}
	err = s.MatterTx(ctx, mtRepo, func(tx *MatterTxn) error {
		return tx.ReplaceRows(42, nil, mtAt2)
	})
	if !errors.Is(err, ErrNoEntity) {
		t.Fatalf("ReplaceRows on a missing matter err = %v, want ErrNoEntity", err)
	}
}

// INV-MATTER-1, INV-MATTER-12: every write of one MatterTx commits or
// rolls back together, the counter and the derived rows included.
func TestMatterTxOneTransaction(t *testing.T) {
	s := OpenForTest(t)
	ctx := context.Background()
	errBoom := errors.New("boom")
	err := s.MatterTx(ctx, mtRepo, func(tx *MatterTxn) error {
		for i := 0; i < 3; i++ {
			if _, _, err := tx.Write(MatterWrite{
				Facts: mtFacts("tx"), Kind: "matter_created", Active: true,
				Links: []XrefLink{{ToType: "issue", ToID: "ABC-9", Relation: "includes"}}, At: mtAt,
			}); err != nil {
				return err
			}
		}
		got, err := tx.List()
		if err != nil {
			return err
		}
		if len(got) != 3 {
			t.Errorf("in-tx List = %d rows, want 3", len(got))
		}
		return errBoom
	})
	if !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
	ms, err := s.ListMatters(ctx, mtRepo)
	if err != nil || len(ms) != 0 {
		t.Fatalf("matters = %d (%v), want 0", len(ms), err)
	}
	if n := changeCount(t, s); n != 0 {
		t.Fatalf("records = %d, want 0", n)
	}
	if got := mtCounter(t, s); got != 0 {
		t.Fatalf("counter = %d, want 0", got)
	}
	links, err := s.ListXrefLinksTo(ctx, mtRepo, "issue", "ABC-9")
	if err != nil || len(links) != 0 {
		t.Fatalf("rows = %+v (%v)", links, err)
	}
}

// List and ListMatters return the repo's matters only, in numeric id order.
func TestMatterListNumericOrder(t *testing.T) {
	s := OpenForTest(t)
	ctx := context.Background()
	for i := 0; i < 11; i++ {
		mtCreate(t, s, "m")
	}
	if _, err := s.WriteEntityWithLog(ctx, Entity{Repo: mtRepo, EntityType: "pr", EntityID: "acme/api#1", Facts: "{}", AsOf: mtAt, ContentHash: "h"}, 0, []string{"created"}, "sync", mtAt); err != nil {
		t.Fatal(err)
	}
	ids := func(es []Entity) []string {
		var out []string
		for _, e := range es {
			out = append(out, e.EntityID)
		}
		return out
	}
	want := []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11"}
	ms, err := s.ListMatters(ctx, mtRepo)
	if err != nil || !slices.Equal(ids(ms), want) {
		t.Fatalf("ListMatters = %v (%v)", ids(ms), err)
	}
	if other, err := s.ListMatters(ctx, "acme/other"); err != nil || len(other) != 0 {
		t.Fatalf("other repo = %v (%v)", ids(other), err)
	}
	if err := s.MatterTx(ctx, mtRepo, func(tx *MatterTxn) error {
		got, err := tx.List()
		if err != nil {
			return err
		}
		if !slices.Equal(ids(got), want) {
			t.Errorf("List = %v", ids(got))
		}
		if _, found, err := tx.Get(12); err != nil || found {
			t.Errorf("Get(12) = (%v, %v), want not found", found, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// INV-MATTER-1, INV-MATTER-41: two store handles on one file, each holding
// the group lock around its transaction, get distinct ids.
func TestMatterConcurrentCreates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "desk.db")
	var handles []*Store
	for i := 0; i < 2; i++ {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		handles = append(handles, s)
	}
	const perHandle = 3
	var mu sync.Mutex
	var got []int64
	var wg sync.WaitGroup
	errs := make(chan error, 2*perHandle)
	for _, s := range handles {
		wg.Add(1)
		go func(s *Store) {
			defer wg.Done()
			for i := 0; i < perHandle; i++ {
				unlock, err := MatterLock(s, mtRepo, LockDefaultTimeout)
				if err != nil {
					errs <- err
					return
				}
				err = s.MatterTx(context.Background(), mtRepo, func(tx *MatterTxn) error {
					id, _, err := tx.Write(MatterWrite{Facts: mtFacts("c"), Kind: "matter_created", Active: true, At: mtAt})
					if err == nil {
						mu.Lock()
						got = append(got, id)
						mu.Unlock()
					}
					return err
				})
				unlock()
				if err != nil {
					errs <- err
					return
				}
			}
		}(s)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent create: %v", err)
	}
	sort.Slice(got, func(i, j int) bool { return got[i] < got[j] })
	for i, id := range got {
		if id != int64(i+1) {
			t.Fatalf("ids = %v, want 1..%d", got, 2*perHandle)
		}
	}
	if len(got) != 2*perHandle {
		t.Fatalf("ids = %v", got)
	}
}

// INV-MATTER-41: a second holder of the group lock times out with
// ErrLockTimeout while the first holds it, and gets it once released.
func TestMatterLockTimeout(t *testing.T) {
	s := OpenForTest(t)
	other, err := Open(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	unlock, err := MatterLock(s, mtRepo, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := MatterLock(other, mtRepo, 10*time.Millisecond); !errors.Is(err, ErrLockTimeout) {
		t.Fatalf("second lock err = %v, want ErrLockTimeout", err)
	}
	unlock()
	again, err := MatterLock(other, mtRepo, 10*time.Millisecond)
	if err != nil {
		t.Fatalf("lock after release: %v", err)
	}
	again()
}

// INV-MATTER-41, INV-MATTER-1: the group lock serializes matter writers only,
// so a non-matter writer (one that never takes it) MAY commit while a matter
// transaction is open. A matter transaction that has already read MUST still
// write: it takes the store's write lock when it begins, so the other writer
// waits on busy_timeout instead of the matter write failing with a stale
// snapshot (SQLITE_BUSY_SNAPSHOT). Both writes MUST end up committed.
func TestMatterTxSurvivesConcurrentWriter(t *testing.T) {
	for _, tc := range []struct {
		name   string
		seeded bool // a matter (and so the counter) exists before the race
	}{{"fresh store", false}, {"counter set", true}} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "desk.db")
			a, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = a.Close() })
			b, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = b.Close() })
			if tc.seeded {
				mtCreate(t, a, "seed")
			}

			readDone := make(chan struct{})
			otherStarted := make(chan struct{})
			matterErr := make(chan error, 1)
			go func() {
				unlock, err := MatterLock(a, mtRepo, LockDefaultTimeout)
				if err != nil {
					close(readDone)
					matterErr <- err
					return
				}
				defer unlock()
				matterErr <- a.MatterTx(context.Background(), mtRepo, func(tx *MatterTxn) error {
					if _, err := tx.List(); err != nil {
						close(readDone)
						return err
					}
					if _, _, err := tx.Get(1); err != nil {
						close(readDone)
						return err
					}
					close(readDone)
					<-otherStarted
					// Give the other writer time to commit if it can.
					time.Sleep(150 * time.Millisecond)
					_, _, err := tx.Write(MatterWrite{Facts: mtFacts("raced"), Kind: "matter_created", Active: true, At: mtAt})
					return err
				})
			}()

			<-readDone
			close(otherStarted)
			pr := Entity{Repo: mtRepo, EntityType: "pr", EntityID: "acme/api#123", Facts: "{}", AsOf: mtAt, ContentHash: "h"}
			if _, err := b.WriteEntityWithLog(context.Background(), pr, 0, []string{"created"}, "sync", mtAt); err != nil {
				t.Fatalf("non-matter write: %v", err)
			}
			if err := <-matterErr; err != nil {
				t.Fatalf("matter write beside a non-matter commit: %v", err)
			}

			want := 1
			if tc.seeded {
				want = 2
			}
			ms, err := b.ListMatters(context.Background(), mtRepo)
			if err != nil || len(ms) != want {
				t.Fatalf("matters = %d (%v), want %d", len(ms), err, want)
			}
			if _, found, err := a.GetEntity(context.Background(), mtRepo, "pr", "acme/api#123"); err != nil || !found {
				t.Fatalf("pr row = (%v, %v), want committed", found, err)
			}
		})
	}
}

// INV-MATTER-44 (store half): matter.last_export_at reads back what was set.
func TestMatterExportedAt(t *testing.T) {
	s := OpenForTest(t)
	ctx := context.Background()
	if _, found, err := s.MatterExportedAt(ctx); err != nil || found {
		t.Fatalf("unset = (%v, %v), want not found", found, err)
	}
	if err := s.SetMatterExportedAt(ctx, mtAt); err != nil {
		t.Fatal(err)
	}
	at, found, err := s.MatterExportedAt(ctx)
	if err != nil || !found || at != mtAt {
		t.Fatalf("read back = (%q, %v, %v)", at, found, err)
	}
	if v, _, _ := s.GetMeta(ctx, MetaKeyMatterLastExportAt); v != mtAt {
		t.Fatalf("meta key %s = %q", MetaKeyMatterLastExportAt, v)
	}
}

// INV-MATTER-10: pruning never deletes a matter record, whatever its age and
// with no consumer; old records of other types are pruned as before.
func TestPruneKeepsMatterRecords(t *testing.T) {
	s := OpenForTest(t)
	old := formatTime(curNow.Add(-90 * 24 * time.Hour))
	mtWrite(t, s, MatterWrite{Facts: mtFacts("old"), Kind: "matter_created", Active: true, At: old})
	mtWrite(t, s, MatterWrite{ID: 1, ExpectedVersion: 1, Facts: mtFacts("old2"), Kind: "matter_updated", Active: true, At: old})
	prs := seedChanges(t, s, "pr", 2, curNow.Add(-30*24*time.Hour))
	n, err := s.PruneChangeLog(context.Background(), curNow, 0, 0)
	if err != nil || n != int64(len(prs)) {
		t.Fatalf("prune = (%d, %v), want %d", n, err, len(prs))
	}
	if got := len(mtHistory(t, s, "1")); got != 2 {
		t.Fatalf("matter records = %d, want 2", got)
	}
	if got := len(logSeqs(t, s, "pr")); got != 0 {
		t.Fatalf("pr records = %d, want 0", got)
	}
}

// INV-MATTER-55: the status line counts every matter the store holds, in
// every repository, in numeric id order, and reads the time of the newest
// record of one kind (the last import), not the newest of any kind.
func TestMatterStatusReads(t *testing.T) {
	ctx := context.Background()
	s := OpenForTest(t)
	if at, found, err := s.LastMatterChangeAt(ctx, "matter_imported"); err != nil || found || at != "" {
		t.Fatalf("empty store: LastMatterChangeAt = %q, %v, %v; want none", at, found, err)
	}
	mtWrite(t, s, MatterWrite{ID: 2, Facts: mtFacts("two"), Kind: "matter_imported", Active: true, At: mtAt})
	mtWrite(t, s, MatterWrite{ID: 10, Facts: mtFacts("ten"), Kind: "matter_imported", Active: true, At: mtAt2})
	mtWrite(t, s, MatterWrite{ID: 2, Facts: mtFacts("two again"), ExpectedVersion: 1, Kind: "matter_updated", Active: true, At: "2026-12-16T12:00:00Z"})
	if err := s.MatterTx(ctx, "other/repo", func(tx *MatterTxn) error {
		_, _, err := tx.Write(MatterWrite{ID: 3, Facts: mtFacts("three"), Kind: "matter_created", At: mtAt})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	at, found, err := s.LastMatterChangeAt(ctx, "matter_imported")
	if err != nil || !found || at != mtAt2 {
		t.Errorf("LastMatterChangeAt = %q, %v, %v; want %s (the newest matter_imported, not the later update)", at, found, err, mtAt2)
	}
	ms, err := s.ListAllMatters(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, e := range ms {
		ids = append(ids, e.Repo+":"+e.EntityID)
	}
	if got := strings.Join(ids, " "); got != "acme/api:2 other/repo:3 acme/api:10" {
		t.Errorf("ListAllMatters = %s, want every repository in numeric id order", got)
	}
}

// OpenExisting opens a store for writing but never creates one: a missing
// file is an error and is not created, while an existing store takes a
// write.
func TestOpenExistingNeverCreates(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "gone", "store.db")
	if st, err := OpenExisting(missing); err == nil {
		_ = st.Close()
		t.Fatal("OpenExisting opened a missing store")
	}
	if _, err := os.Stat(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("OpenExisting created %s: %v", missing, err)
	}
	if _, err := os.Stat(filepath.Dir(missing)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("OpenExisting created the directory of %s: %v", missing, err)
	}
	s := OpenForTest(t)
	st, err := OpenExisting(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if err := st.SetMatterExportedAt(context.Background(), mtAt); err != nil {
		t.Fatalf("write through OpenExisting: %v", err)
	}
	if at, _, _ := s.MatterExportedAt(context.Background()); at != mtAt {
		t.Errorf("export time = %q, want %s", at, mtAt)
	}
}

// INV-MATTER-52: a matter transaction that cannot take the store's write
// lock within busy_timeout fails with ErrBusy (exit 9 in the verbs), writing
// nothing, instead of an unexpected error.
func TestMatterTxBusyIsErrBusy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "desk.db")
	a, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	b, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	if _, err := b.sql.ExecContext(context.Background(), `PRAGMA busy_timeout = 50`); err != nil {
		t.Fatal(err)
	}
	held, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- a.MatterTx(context.Background(), mtRepo, func(*MatterTxn) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	err = b.MatterTx(context.Background(), mtRepo, func(*MatterTxn) error {
		t.Error("the transaction body ran without the write lock")
		return nil
	})
	close(release)
	if e := <-done; e != nil {
		t.Fatal(e)
	}
	if !errors.Is(err, ErrBusy) {
		t.Errorf("err = %v, want ErrBusy", err)
	}
}
