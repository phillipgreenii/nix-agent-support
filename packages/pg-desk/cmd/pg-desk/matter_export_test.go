package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matter"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/pkg/deskapi"
)

// Tests of matter export and import (docs/behavior/pg-desk/matter.md,
// "Export and import", and JOURNEY-MATTER-MOVE-ASIDE). They drive rootCmd and
// so run serially. A second fixture stands for the new store of a
// move-aside: newMatterFixture repoints the store seams at its own store.

// exportTo runs `matter export --output` into a new file and returns its
// bytes; it must exit 0 with an empty stderr.
func (f *matterFixture) exportTo(path string) []byte {
	f.t.Helper()
	out, errOut, code := f.run("matter", "export", "--output", path)
	if code != 0 || errOut != "" {
		f.t.Fatalf("export: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		f.t.Fatal(err)
	}
	return b
}

// importText writes content to a file and runs `matter import` on it with
// the extra flags; it returns the decoded answer, stderr and the exit code.
func (f *matterFixture) importText(content string, extra ...string) (deskapi.MatterImport, string, int) {
	f.t.Helper()
	path := filepath.Join(f.t.TempDir(), "matters.jsonl")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		f.t.Fatal(err)
	}
	out, errOut, code := f.run(append([]string{"matter", "import", path}, extra...)...)
	ans, err := deskapi.DecodeMatterImport([]byte(out))
	if err != nil {
		f.t.Fatalf("import answer: %v\nstdout %q\nstderr %q", err, out, errOut)
	}
	if code != 0 && (strings.TrimSpace(errOut) == "" || strings.Count(strings.TrimRight(errOut, "\n"), "\n") != 0) {
		f.t.Errorf("import: stderr must be one line, got %q", errOut) // INV-MATTER-53
	}
	return ans, errOut, code
}

// snapshot is everything an import may write: the counter, the matter
// records, each matter's version, facts and rows, and the export time.
func (f *matterFixture) snapshot() string {
	f.t.Helper()
	ctx := context.Background()
	ms, err := f.seed.ListMatters(ctx, mwRepo)
	if err != nil {
		f.t.Fatal(err)
	}
	var b strings.Builder
	at, found, _ := f.seed.MatterExportedAt(ctx)
	_, hasCounter, _ := f.seed.GetMeta(ctx, store.MetaKeyMatterLastID)
	fmt.Fprintf(&b, "counter %d (key %v)\nrecords %v\nexport %q %v\n", f.counter(), hasCounter, f.records(), at, found)
	for _, e := range ms {
		var id int64
		_, _ = fmt.Sscan(e.EntityID, &id)
		fmt.Fprintf(&b, "%s v%d %s rows %v\n", e.EntityID, e.Version, e.Facts, f.rows(id))
	}
	return b.String()
}

// mfacts is a valid open matter's facts with the given title and links.
func mfacts(title string, links ...matter.Link) matter.Facts {
	return matter.Facts{
		Title: title, Status: matter.StatusOpen, Links: links,
		CreatedAt: "2026-12-01T10:00:00Z", CreatedBy: "example-actor",
	}
}

func relatedLink(id string) matter.Link {
	return matter.Link{Relation: matter.RelRelated, Target: matter.Target{Type: matter.EntityType, ID: id}}
}

// header is an export header line with the counter.
func header(counter int64) string {
	return fmt.Sprintf(`{"contract":"pg-desk.matter-export/v1","verb":"export","counter":%d}`, counter)
}

// mline is one matter line of an export.
func mline(t *testing.T, id, version int64, f matter.Facts) string {
	t.Helper()
	facts, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(deskapi.MatterExportLine{ID: id, Version: version, Facts: facts})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func jsonl(lines ...string) string { return strings.Join(lines, "\n") + "\n" }

// seedVerbMatters writes a small store through the verbs: an open matter
// with members, tags and a ref, its child (closed), a third matter related to
// the first, and an update so the versions differ.
func (f *matterFixture) seedVerbMatters() {
	f.t.Helper()
	f.ok("create", "--title", "Retry flaky client calls", "--add-tag", "reliability", "--add", "pr:123",
		"--add", "issue:ABC-9", "--add", "thread:C1/1.5", "--add-ref", "https://example.com/design/retries=retry design")
	f.ok("create", "--title", "Retry config flag", "--parent", "1", "--add", "pr:130")
	f.ok("create", "--title", "API reliability", "--description", "Line one.\nLine two.")
	f.ok("relate", "1", "3")
	f.ok("update", "1", "--add-tag", "client")
	f.ok("close", "2", "--reason", "shipped")
}

// INV-MATTER-42, INV-MATTER-43, INV-MATTER-44: two exports of one store are
// byte-identical, sorted by id in numeric order, start with the header
// (contract, verb, counter, no timestamp), equal the golden and the contract
// golden, go to standard output without --output, and record the export
// time.
func TestExportStable(t *testing.T) {
	f := newMatterFixture(t)
	f.seedVerbMatters()
	f.seedMatter(10, mfacts("Tenth matter"))
	f.seedMatter(11, notedFacts("Noted matter"))
	dir := t.TempDir()
	a := f.exportTo(filepath.Join(dir, "a.jsonl"))
	b := f.exportTo(filepath.Join(dir, "b.jsonl"))
	if string(a) != string(b) {
		t.Fatalf("two exports differ:\n%s\n%s", a, b)
	}
	stdout, errOut, code := f.run("matter", "export")
	if code != 0 || errOut != "" || stdout != string(a) {
		t.Errorf("export to stdout: exit %d, stderr %q, equal to the file %v", code, errOut, stdout == string(a))
	}
	lines := strings.Split(strings.TrimSuffix(string(a), "\n"), "\n")
	if lines[0] != header(11) {
		t.Errorf("header = %s, want %s", lines[0], header(11))
	}
	var ids []int64
	for _, l := range lines[1:] {
		ml, err := deskapi.DecodeMatterExportLine([]byte(l))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, ml.ID)
	}
	if fmt.Sprint(ids) != "[1 2 3 10 11]" {
		t.Errorf("ids = %v, want [1 2 3 10 11](numeric order, closed included)", ids)
	}
	assertTextGolden(t, "matter_export.golden.jsonl", string(a))
	contract, err := os.ReadFile("../../pkg/deskapi/testdata/golden/matter-export_v1.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if string(contract) != string(a) {
		t.Error("testdata/matter_export.golden.jsonl differs from the contract golden pkg/deskapi/testdata/golden/matter-export_v1.jsonl")
	}
	if at, found, err := f.seed.MatterExportedAt(context.Background()); err != nil || !found || at != mwAt {
		t.Errorf("matter.last_export_at = %q, %v, %v; want %s", at, found, err, mwAt)
	}
}

// INV-MATTER-44, INV-MATTER-55: export takes its time before it reads, so a
// matter written between the two counts as changed since the export (its
// last write is at or after the recorded export time).
func TestExportStampPrecedesRead(t *testing.T) {
	f := newMatterFixture(t)
	base, _ := time.Parse(time.RFC3339, mwAt)
	tick := 0
	matterNow = func() string {
		tick++
		return base.Add(time.Duration(tick) * time.Second).UTC().Format(time.RFC3339)
	}
	f.ok("create", "--title", "Before the export")
	orig := matterExportBeforeRead
	t.Cleanup(func() { matterExportBeforeRead = orig })
	matterExportBeforeRead = func(ctx context.Context) {
		st, err := f.open()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = st.Close() }()
		if _, err := applyMatterWrite(ctx, st, f.cfg, 1, matterKindUpdated, func(fs *matter.Facts, _ *store.MatterTxn, _ string) ([]deskapi.Change, error) {
			fs.Title = "Written during the export"
			return nil, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	data := f.exportTo(filepath.Join(t.TempDir(), "m.jsonl"))
	at, found, err := f.seed.MatterExportedAt(context.Background())
	if err != nil || !found {
		t.Fatalf("no export time: %v", err)
	}
	e, _ := f.entity(1)
	if e.AsOf < at {
		t.Errorf("the matter written during the export (as_of %s) is not changed since the export time %s", e.AsOf, at)
	}
	if !strings.Contains(string(data), "Written during the export") {
		t.Errorf("the export does not hold the write made before its read:\n%s", data)
	}
	// The same effect through status: the write is counted as changed since.
	if got := lineWithPrefix(t, f.status(), "matters:"); !strings.HasSuffix(got, "last export "+at+" (1 changed since)") {
		t.Errorf("status: %q, want the write during the export counted `(1 changed since)` the export time %s", got, at)
	}
}

// INV-MATTER-44, INV-MATTER-59: the export's time stamp opens the store
// without creating it, so a store moved aside between the read and the stamp
// is not recreated; the stamp failure is the one stderr line and exit 0.
func TestExportStampDoesNotRecreateStore(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "One")
	path := f.seed.Path()
	orig := matterExportStamp
	t.Cleanup(func() { matterExportStamp = orig })
	matterExportStamp = func(ctx context.Context, at string) error {
		// The operator moves the store aside after the read, before the stamp.
		for _, suffix := range []string{"", "-wal", "-shm"} {
			if err := os.Rename(path+suffix, path+suffix+".aside"); err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Fatal(err)
			}
		}
		return orig(ctx, at)
	}
	out := filepath.Join(t.TempDir(), "m.jsonl")
	stdout, errOut, code := f.run("matter", "export", "--output", out)
	if code != 0 || stdout != "" {
		t.Fatalf("exit %d, stdout %q, want 0 and nothing", code, stdout)
	}
	if !strings.HasPrefix(errOut, matterExportStampFailed) || strings.Count(errOut, "\n") != 1 {
		t.Errorf("stderr = %q, want one line `%s<error>`", errOut, matterExportStampFailed)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the stamp recreated the store moved aside: %v", err)
	}
	if b, err := os.ReadFile(out); err != nil || !strings.Contains(string(b), `"One"`) {
		t.Errorf("the export file is not complete: %q, %v", b, err)
	}
}

// INV-MATTER-44: when the export time cannot be recorded, export exits 0,
// keeps the complete file and prints exactly one stderr line; this holds for
// a failing stamp and for a store that opens only read-only.
func TestExportStampFailure(t *testing.T) {
	f := newMatterFixture(t)
	f.seedVerbMatters()
	orig := matterExportStamp
	t.Cleanup(func() { matterExportStamp = orig })
	matterExportStamp = func(context.Context, string) error { return nil } // the reference export records nothing
	want, _, _ := f.run("matter", "export")
	for name, setup := range map[string]func(){
		"failing stamp": func() {
			matterExportStamp = func(context.Context, string) error { return errors.New("disk I/O error") }
		},
		"read-only store": func() {
			matterExportStamp = orig
			deskStoreOpenExisting = func() (*store.Store, error) { return store.OpenReadOnly(f.seed.Path()) }
		},
	} {
		t.Run(name, func(t *testing.T) {
			setup()
			path := filepath.Join(t.TempDir(), "m.jsonl")
			out, errOut, code := f.run("matter", "export", "--output", path)
			if code != 0 || out != "" {
				t.Fatalf("exit %d, stdout %q, want 0 and nothing", code, out)
			}
			if !strings.HasPrefix(errOut, "export written; could not record its time: ") || strings.Count(errOut, "\n") != 1 || !strings.HasSuffix(errOut, "\n") {
				t.Errorf("stderr = %q, want one line `export written; could not record its time: <error>`", errOut)
			}
			if got, _ := os.ReadFile(path); string(got) != want {
				t.Errorf("file = %q, want the complete export %q", got, want)
			}
			if _, found, _ := f.seed.MatterExportedAt(context.Background()); found {
				t.Error("an export time was recorded")
			}
		})
	}
}

// INV-MATTER-41, INV-MATTER-42, INV-MATTER-59: an output that cannot be
// written exits 3 and records no time; a missing store is 3 and is not
// created; export takes no matter lock; the human form with --output is one
// summary line.
func TestExportRefusalsAndLock(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "One")
	f.fails(3, "export", "--output", filepath.Join(t.TempDir(), "no-such-dir", "m.jsonl"))
	if _, found, _ := f.seed.MatterExportedAt(context.Background()); found {
		t.Error("an unwritable output recorded an export time")
	}

	unlock, err := store.MatterLock(f.seed, mwRepo, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	matterLockTimeout = 50 * time.Millisecond
	t.Setenv(outputEnvVar, "")
	path := filepath.Join(t.TempDir(), "m.jsonl")
	out, errOut, code := f.run("matter", "export", "--output", path)
	unlock()
	if code != 0 || errOut != "" || out != "exported 1 matters to "+path+"\n" {
		t.Errorf("export under a held matter lock: exit %d, stdout %q, stderr %q", code, out, errOut)
	}

	t.Setenv(outputEnvVar, "json")
	missing := filepath.Join(t.TempDir(), "missing.db")
	deskStoreOpenReadOnly = func() (*store.Store, error) { return store.OpenReadOnly(missing) }
	deskStoreOpen = func() (*store.Store, error) { return store.Open(missing) }
	f.fails(3, "export")
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Errorf("export created the missing store: %v", err)
	}
}

// INV-MATTER-49, INV-MATTER-59, JOURNEY-MATTER-MOVE-ASIDE: an export imported
// into an empty store reproduces the matters, ids, versions, counter and
// derived rows, with first_seen_at each matter's created_at, the as_of the
// import time and one matter_imported record each; the import creates a
// missing store.
func TestExportImportRoundTrip(t *testing.T) {
	old := newMatterFixture(t)
	old.seedVerbMatters()
	path := filepath.Join(t.TempDir(), "m.jsonl")
	old.exportTo(path)
	data, _ := os.ReadFile(path)

	nw := newMatterFixture(t)
	fresh := filepath.Join(t.TempDir(), "new", "store.db")
	if err := os.MkdirAll(filepath.Dir(fresh), 0o755); err != nil {
		t.Fatal(err)
	}
	deskStoreOpen = func() (*store.Store, error) { return store.Open(fresh) }
	const importAt = "2026-12-17T08:00:00Z"
	matterNow = func() string { return importAt }
	ans, errOut, code := nw.importText(string(data))
	if code != 0 || ans.Outcome != deskapi.ImportImported || fmt.Sprint(ans.Inserted) != "[1 2 3]" || len(ans.Skipped) != 0 {
		t.Fatalf("import: exit %d, %+v, stderr %q", code, ans, errOut)
	}
	st, err := store.Open(fresh)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	nw.seed = st
	deskStoreOpenReadOnly = func() (*store.Store, error) { return store.OpenReadOnly(fresh) }
	if nw.counter() != old.counter() {
		t.Errorf("counter = %d, want %d", nw.counter(), old.counter())
	}
	for id := int64(1); id <= 3; id++ {
		a, _ := old.entity(id)
		b, found := nw.entity(id)
		if !found {
			t.Fatalf("matter %d not imported", id)
		}
		if a.Facts != b.Facts || a.Version != b.Version || a.Inactive != b.Inactive || a.ContentHash != b.ContentHash {
			t.Errorf("matter %d: imported (v%d, inactive %v) %s, want (v%d, inactive %v) %s", id, b.Version, b.Inactive, b.Facts, a.Version, a.Inactive, a.Facts)
		}
		if !eq(old.rows(id), nw.rows(id)) {
			t.Errorf("matter %d rows = %v, want %v", id, nw.rows(id), old.rows(id))
		}
		if b.FirstSeenAt != nw.facts(id).CreatedAt || b.AsOf != importAt {
			t.Errorf("matter %d first_seen_at %q as_of %q, want %q and %q", id, b.FirstSeenAt, b.AsOf, nw.facts(id).CreatedAt, importAt)
		}
	}
	if got := nw.records(); fmt.Sprint(got) != "[1:matter_imported 2:matter_imported 3:matter_imported]" {
		t.Errorf("records = %v, want one matter_imported per matter", got)
	}
	again := nw.exportTo(filepath.Join(t.TempDir(), "again.jsonl"))
	if string(again) != string(data) {
		t.Errorf("re-export of the imported store differs:\n%s\nwant\n%s", again, data)
	}
}

// importedFixture is a fixture holding the import of the verb-built store's
// export, with the export file's text.
func importedFixture(t *testing.T) (*matterFixture, string) {
	t.Helper()
	old := newMatterFixture(t)
	old.seedVerbMatters()
	data := old.exportTo(filepath.Join(t.TempDir(), "m.jsonl"))
	nw := newMatterFixture(t)
	if ans, errOut, code := nw.importText(string(data)); code != 0 {
		t.Fatalf("import: exit %d, %+v, stderr %q", code, ans, errOut)
	}
	return nw, string(data)
}

// INV-MATTER-49: a re-import of the same file is nothing_to_do and exits 0,
// with no version bump and no record.
func TestImportIdempotent(t *testing.T) {
	f, data := importedFixture(t)
	before := f.snapshot()
	ans, errOut, code := f.importText(data)
	if code != 0 || ans.Outcome != deskapi.ImportNothingToDo || len(ans.Inserted) != 0 || fmt.Sprint(ans.Skipped) != "[1 2 3]" {
		t.Fatalf("re-import: exit %d, %+v, stderr %q", code, ans, errOut)
	}
	if after := f.snapshot(); after != before {
		t.Errorf("a re-import changed the store:\n%s\nwant\n%s", after, before)
	}
}

// INV-MATTER-47: a child before its parent in the file is accepted.
func TestImportOrderIndependent(t *testing.T) {
	f := newMatterFixture(t)
	ans, errOut, code := f.importText(jsonl(header(2),
		mline(t, 2, 1, mfacts("Child", parentLink("1"))),
		mline(t, 1, 3, mfacts("Parent"))))
	if code != 0 || fmt.Sprint(ans.Inserted) != "[1 2]" {
		t.Fatalf("exit %d, %+v, stderr %q", code, ans, errOut)
	}
	if f.version(1) != 3 || f.version(2) != 1 || !eq(f.rows(2), []string{"parent matter:1"}) {
		t.Errorf("versions %d, %d; rows of 2 %v", f.version(1), f.version(2), f.rows(2))
	}
}

// INV-MATTER-45, INV-MATTER-46, INV-MATTER-47, INV-MATTER-48: every check
// fails the whole import with its class, writes nothing, and lists every
// problem with its own code; a mixed file exits with the most fundamental
// class present.
func TestImportChecks(t *testing.T) {
	closed := mfacts("Closed")
	closed.Status, closed.ClosedAt, closed.ClosedBy = matter.StatusClosed, "2026-12-02T10:00:00Z", "example-actor"
	badTag := mfacts("Bad tag")
	badTag.Tags = []string{"Has Space"}
	cases := []struct {
		name  string
		seed  func(f *matterFixture)
		lines func(t *testing.T) []string
		code  int
		codes []int // the problems' codes, sorted
		has   []string
	}{
		{name: "bad JSON", lines: func(t *testing.T) []string { return []string{header(1), `{"id":1,`} }, code: 2, codes: []int{2}, has: []string{"line 2"}},
		{name: "bad tag", lines: func(t *testing.T) []string { return []string{header(1), mline(t, 1, 1, badTag)} }, code: 2, codes: []int{2}, has: []string{"Has Space"}},
		{name: "unknown relation", lines: func(t *testing.T) []string {
			return []string{header(1), mline(t, 1, 1, mfacts("x", matter.Link{Relation: "blocks", Target: matter.Target{Type: "pr", ID: "acme/api#1"}}))}
		}, code: 2, codes: []int{2}, has: []string{`unknown relation "blocks"`}},
		{name: "two parents", lines: func(t *testing.T) []string {
			return []string{header(3), mline(t, 1, 1, mfacts("p1")), mline(t, 2, 1, mfacts("p2")), mline(t, 3, 1, mfacts("c", parentLink("1"), parentLink("2")))}
		}, code: 2, codes: []int{2}, has: []string{"at most one parent"}},
		{name: "pr outside the primary repository", lines: func(t *testing.T) []string {
			return []string{header(1), mline(t, 1, 1, mfacts("x", includesLinks("pr:other/repo#5")...))}
		}, code: 2, codes: []int{2}, has: []string{"matter links take PRs in acme/api only", "pg-desk matter update 1 --add-ref"}},
		{name: "pr not in the stored form", lines: func(t *testing.T) []string {
			return []string{header(1), mline(t, 1, 1, mfacts("x", includesLinks("pr:123")...))}
		}, code: 2, codes: []int{2}, has: []string{`pr target "123" is not in the stored form acme/api#123`}},
		{name: "id twice", lines: func(t *testing.T) []string {
			return []string{header(1), mline(t, 1, 1, mfacts("a")), mline(t, 1, 1, mfacts("a"))}
		}, code: 11, codes: []int{11}, has: []string{"given twice"}},
		{
			name: "differing facts", seed: func(f *matterFixture) { f.ok("create", "--title", "Created in the new store first") },
			lines: func(t *testing.T) []string { return []string{header(1), mline(t, 1, 4, mfacts("The exported matter"))} },
			code:  11, codes: []int{11},
			has: []string{"file version 4", "stored version 1", "the store already holds a different matter 1; import into an empty store"},
		},
		{name: "parent cycle", lines: func(t *testing.T) []string {
			return []string{header(2), mline(t, 1, 1, mfacts("a", parentLink("2"))), mline(t, 2, 1, mfacts("b", parentLink("1")))}
		}, code: 11, codes: []int{11, 11}, has: []string{"cycle"}},
		{
			name: "parent cycle through the store", seed: func(f *matterFixture) { f.seedMatter(1, mfacts("a", parentLink("2"))) },
			lines: func(t *testing.T) []string {
				return []string{header(2), mline(t, 2, 1, mfacts("b", parentLink("1")))}
			}, code: 11, codes: []int{11}, has: []string{"cycle"},
		},
		{name: "missing matter target", lines: func(t *testing.T) []string {
			return []string{header(1), mline(t, 1, 1, mfacts("a", parentLink("9")))}
		}, code: 4, codes: []int{4}, has: []string{"matter:9"}},
		{name: "mixed file", lines: func(t *testing.T) []string {
			return []string{header(2), `not json`, mline(t, 1, 1, mfacts("a", relatedLink("8"))), mline(t, 2, 1, mfacts("b")), mline(t, 2, 1, mfacts("b"))}
		}, code: 2, codes: []int{2, 4, 11}, has: []string{"line 2", "matter:8", "given twice"}},
		// INV-MATTER-1, INV-MATTER-45: an id or a header counter above
		// 2^53-1 is refused, so the next create cannot overflow.
		{name: "id above the bound", lines: func(t *testing.T) []string {
			return []string{header(1), mline(t, math.MaxInt64, 1, mfacts("huge"))}
		}, code: 2, codes: []int{2}, has: []string{"id 9223372036854775807 is above 9007199254740991"}},
		{name: "id just above the bound", lines: func(t *testing.T) []string {
			return []string{header(1), mline(t, 1<<53, 1, mfacts("huge"))}
		}, code: 2, codes: []int{2}, has: []string{"id 9007199254740992 is above 9007199254740991"}},
		{name: "counter above the bound", lines: func(t *testing.T) []string {
			return []string{header(math.MaxInt64), mline(t, 1, 1, mfacts("a"))}
		}, code: 2, codes: []int{2}, has: []string{"counter 9223372036854775807 is above 9007199254740991"}},
		// INV-MATTER-4, INV-MATTER-45: created_at (RFC 3339) and created_by are
		// required.
		{name: "no created_at", lines: func(t *testing.T) []string {
			return []string{header(1), `{"id":1,"version":1,"facts":{"matter":{"title":"x","status":"open","created_by":"example-actor"}}}`}
		}, code: 2, codes: []int{2}, has: []string{"created_at"}},
		{name: "no created_by", lines: func(t *testing.T) []string {
			return []string{header(1), `{"id":1,"version":1,"facts":{"matter":{"title":"x","status":"open","created_at":"2026-12-01T10:00:00Z"}}}`}
		}, code: 2, codes: []int{2}, has: []string{"created_by"}},
		{name: "neither", lines: func(t *testing.T) []string {
			return []string{header(1), `{"id":1,"version":1,"facts":{"matter":{"title":"x","status":"open"}}}`}
		}, code: 2, codes: []int{2}, has: []string{"created_at"}},
		{name: "created_at not RFC 3339", lines: func(t *testing.T) []string {
			bad := mfacts("x")
			bad.CreatedAt = "last tuesday"
			return []string{header(1), mline(t, 1, 1, bad)}
		}, code: 2, codes: []int{2}, has: []string{"created_at", "last tuesday"}},
		{name: "closed parent is no problem, a missing one is", lines: func(t *testing.T) []string {
			return []string{header(2), mline(t, 1, 1, closed), mline(t, 2, 1, mfacts("child", parentLink("1"), relatedLink("7")))}
		}, code: 4, codes: []int{4}, has: []string{"matter:7"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newMatterFixture(t)
			if tc.seed != nil {
				tc.seed(f)
			}
			before := f.snapshot()
			ans, errOut, code := f.importText(jsonl(tc.lines(t)...))
			if code != tc.code || ans.Outcome != deskapi.ImportFailed || len(ans.Inserted)+len(ans.Skipped) != 0 {
				t.Fatalf("exit %d (want %d), %+v, stderr %q", code, tc.code, ans, errOut)
			}
			var codes []int
			var msgs []string
			for _, p := range ans.Problems {
				codes = append(codes, p.Code)
				msgs = append(msgs, fmt.Sprintf("line %d: %s", p.Line, p.Msg))
			}
			sort.Ints(codes)
			if fmt.Sprint(codes) != fmt.Sprint(tc.codes) {
				t.Errorf("problem codes = %v, want %v: %v", codes, tc.codes, msgs)
			}
			for _, s := range tc.has {
				if !strings.Contains(strings.Join(msgs, "\n"), s) || !strings.Contains(errOut, s) {
					t.Errorf("%q missing from the problems %v or stderr %q", s, msgs, errOut)
				}
			}
			if after := f.snapshot(); after != before {
				t.Errorf("a failed import wrote:\n%s\nwant\n%s", after, before)
			}
		})
	}
}

// INV-MATTER-12, INV-MATTER-49: an import of a file whose matters are stored
// rewrites their tampered rows with no record and no version bump.
func TestImportRepairsRows(t *testing.T) {
	f, data := importedFixture(t)
	want := f.rows(1)
	if err := f.seed.ReplaceDerivedXrefs(context.Background(), mwRepo, store.EntityTypeMatter, "1", nil); err != nil {
		t.Fatal(err)
	}
	if len(f.rows(1)) != 0 {
		t.Fatal("tampering left rows")
	}
	records, version := f.records(), f.version(1)
	ans, errOut, code := f.importText(data)
	if code != 0 || ans.Outcome != deskapi.ImportNothingToDo {
		t.Fatalf("exit %d, %+v, stderr %q", code, ans, errOut)
	}
	if !eq(f.rows(1), want) || !eq(f.records(), records) || f.version(1) != version {
		t.Errorf("rows %v (want %v), records %v (want %v), version %d (want %d)", f.rows(1), want, f.records(), records, f.version(1), version)
	}
}

// INV-MATTER-47: an export may hold a closed parent with an open child.
func TestImportClosedParent(t *testing.T) {
	f := newMatterFixture(t)
	parent := mfacts("Closed parent")
	parent.Status, parent.ClosedAt, parent.ClosedBy = matter.StatusClosed, "2026-12-02T10:00:00Z", "example-actor"
	ans, errOut, code := f.importText(jsonl(header(2), mline(t, 1, 2, parent), mline(t, 2, 1, mfacts("Open child", parentLink("1")))))
	if code != 0 || fmt.Sprint(ans.Inserted) != "[1 2]" {
		t.Fatalf("exit %d, %+v, stderr %q", code, ans, errOut)
	}
	if e, _ := f.entity(1); !e.Inactive {
		t.Error("the closed parent is active")
	}
}

// INV-MATTER-48, INV-MATTER-59: --dry-run gives the same answer and exit
// code with dry_run true and writes nothing, on success and on failure; on a
// missing store a dry run or a failed import MAY create the empty schema but
// writes no matter, no record and no matter meta key.
func TestImportDryRun(t *testing.T) {
	good := func(t *testing.T) string {
		return jsonl(header(5), mline(t, 1, 2, mfacts("a")), mline(t, 2, 1, mfacts("b", parentLink("1"))))
	}
	t.Run("success", func(t *testing.T) {
		f := newMatterFixture(t)
		f.seedMatter(1, mfacts("a"))
		before := f.snapshot()
		dry, errOut, code := f.importText(good(t), "--dry-run")
		if code != 0 || !dry.DryRun {
			t.Fatalf("dry run: exit %d, %+v, stderr %q", code, dry, errOut)
		}
		if after := f.snapshot(); after != before {
			t.Fatalf("a dry run wrote:\n%s\nwant\n%s", after, before)
		}
		real, _, code := f.importText(good(t))
		if code != 0 {
			t.Fatalf("import: exit %d", code)
		}
		dry.DryRun = false
		if fmt.Sprintf("%+v", dry) != fmt.Sprintf("%+v", real) {
			t.Errorf("dry run answer %+v, import answer %+v", dry, real)
		}
		if f.counter() != 5 {
			t.Errorf("counter = %d, want the header's 5", f.counter())
		}
	})
	t.Run("failure", func(t *testing.T) {
		f := newMatterFixture(t)
		bad := jsonl(header(1), mline(t, 1, 1, mfacts("a", parentLink("9"))), "{")
		dry, _, dcode := f.importText(bad, "--dry-run")
		real, _, rcode := f.importText(bad)
		dry.DryRun = false
		if dcode != rcode || dcode != 2 || fmt.Sprintf("%+v", dry) != fmt.Sprintf("%+v", real) {
			t.Errorf("dry run exit %d %+v, import exit %d %+v", dcode, dry, rcode, real)
		}
	})
	// On a missing store a dry run and a failed import MAY create the empty
	// schema, but write no matter, no record and no matter meta key.
	for _, tc := range []struct {
		name  string
		file  func(t *testing.T) string
		extra []string
		code  int
	}{
		{name: "missing store", file: good, extra: []string{"--dry-run"}, code: 0},
		{name: "failed import on a missing store", file: func(t *testing.T) string {
			return jsonl(header(5), mline(t, 1, 2, mfacts("a", parentLink("9"))))
		}, code: 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newMatterFixture(t)
			path := filepath.Join(t.TempDir(), "missing.db")
			deskStoreOpen = func() (*store.Store, error) { return store.Open(path) }
			if _, errOut, code := f.importText(tc.file(t), tc.extra...); code != tc.code {
				t.Fatalf("exit %d, want %d, stderr %q", code, tc.code, errOut)
			}
			st, err := store.OpenReadOnly(path)
			if err != nil {
				return // the import created nothing at all
			}
			defer func() { _ = st.Close() }()
			ctx := context.Background()
			ms, err := st.ListMatters(ctx, mwRepo)
			if err != nil || len(ms) != 0 {
				t.Errorf("matters = %v, %v", ms, err)
			}
			if keys, err := st.ListMetaPrefix(ctx, "matter."); err != nil || len(keys) != 0 {
				t.Errorf("matter meta keys written: %v, %v", keys, err)
			}
			if rs, _ := st.ListChangesAfter(ctx, store.EntityTypeMatter, 0, 10); len(rs) != 0 {
				t.Errorf("records = %v", rs)
			}
		})
	}
}

// INV-MATTER-45, INV-MATTER-58, Review Focus 3: CRLF line endings and a
// trailing newline and blank lines are accepted; a blank line before the last
// matter line, an unknown facts field, an unknown line member and another
// contract version are usage problems naming what is wrong.
func TestImportTolerance(t *testing.T) {
	lines := []string{header(2), mline(t, 1, 1, mfacts("a")), mline(t, 2, 1, mfacts("b"))}
	t.Run("crlf and trailing blank lines", func(t *testing.T) {
		f := newMatterFixture(t)
		ans, errOut, code := f.importText(strings.Join(lines, "\r\n") + "\r\n\r\n\n")
		if code != 0 || fmt.Sprint(ans.Inserted) != "[1 2]" {
			t.Fatalf("exit %d, %+v, stderr %q", code, ans, errOut)
		}
	})
	unknownFact := strings.Replace(mline(t, 1, 1, mfacts("a")), `"title":"a"`, `"title":"a","owner":"x"`, 1)
	for name, tc := range map[string]struct {
		content string
		line    int
		field   string
		has     string
	}{
		"blank line inside":   {content: jsonl(lines[0], lines[1], "", lines[2]), line: 3, has: "blank line"},
		"unknown facts field": {content: jsonl(header(1), unknownFact), line: 2, field: "facts", has: `"owner"`},
		"unknown line member": {content: jsonl(header(1), strings.Replace(lines[1], `{"id":1,`, `{"id":1,"extra":true,`, 1)), line: 2, field: "extra", has: `"extra"`},
		"another version":     {content: jsonl(strings.Replace(header(1), "/v1", "/v2", 1), lines[1]), line: 1, field: "contract", has: "pg-desk.matter-export/v2"},
		"string id":           {content: jsonl(header(1), strings.Replace(lines[1], `"id":1`, `"id":"1"`, 1)), line: 2, field: "id", has: "id"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newMatterFixture(t)
			ans, errOut, code := f.importText(tc.content)
			if code != 2 || len(ans.Problems) != 1 {
				t.Fatalf("exit %d, %+v, stderr %q", code, ans, errOut)
			}
			p := ans.Problems[0]
			if p.Line != tc.line || p.Field != tc.field || p.Code != 2 || !strings.Contains(p.Msg, tc.has) {
				t.Errorf("problem = %+v, want line %d field %q code 2 naming %q", p, tc.line, tc.field, tc.has)
			}
			if f.counter() != 0 || len(f.records()) != 0 {
				t.Error("a refused import wrote")
			}
		})
	}
}

// INV-MATTER-49, INV-MATTER-48: the counter becomes the largest of its
// value, the header's and the highest id in the file.
func TestImportCounter(t *testing.T) {
	for name, tc := range map[string]struct {
		stored, header, want int64
		ids                  []int64
	}{
		"header highest": {header: 7, ids: []int64{1, 2}, want: 7},
		"store highest":  {stored: 9, header: 3, ids: []int64{1}, want: 9},
		"id highest":     {header: 3, ids: []int64{12}, want: 12},
	} {
		t.Run(name, func(t *testing.T) {
			f := newMatterFixture(t)
			if tc.stored > 0 {
				f.seedMatter(tc.stored, mfacts("stored"))
			}
			content := []string{header(tc.header)}
			for _, id := range tc.ids {
				content = append(content, mline(t, id, 1, mfacts(fmt.Sprint("m", id))))
			}
			if _, errOut, code := f.importText(jsonl(content...)); code != 0 {
				t.Fatalf("exit %d, stderr %q", code, errOut)
			}
			if f.counter() != tc.want {
				t.Errorf("counter = %d, want %d", f.counter(), tc.want)
			}
		})
	}
}

// INV-MATTER-41: import holds the matter lock; a wait that times out is 9
// and writes nothing.
func TestImportLockBusy(t *testing.T) {
	f := newMatterFixture(t)
	unlock, err := store.MatterLock(f.seed, mwRepo, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	matterLockTimeout = 50 * time.Millisecond
	path := filepath.Join(t.TempDir(), "m.jsonl")
	if err := os.WriteFile(path, []byte(jsonl(header(1), mline(t, 1, 1, mfacts("a")))), 0o600); err != nil {
		t.Fatal(err)
	}
	before := f.snapshot()
	errOut := f.fails(9, "import", path)
	if !strings.Contains(errOut, "retry once") {
		t.Errorf("stderr = %q", errOut)
	}
	if f.snapshot() != before {
		t.Error("a busy import wrote")
	}
}

// INV-MATTER-49, INV-MATTER-48: the answer's two shapes match the goldens
// (which are the contract goldens), and the human forms name the ids and
// every problem.
func TestImportAnswerGolden(t *testing.T) {
	f := newMatterFixture(t)
	f.seedMatter(1, mfacts("Already stored"))
	content := jsonl(header(3), mline(t, 1, 1, mfacts("Already stored")), mline(t, 2, 1, mfacts("New", parentLink("1"))), mline(t, 3, 2, mfacts("Also new")))
	path := filepath.Join(t.TempDir(), "m.jsonl")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := f.run("matter", "import", path, "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	assertGolden(t, "matter_import.golden.json", out)

	bad := filepath.Join(t.TempDir(), "bad.jsonl")
	if err := os.WriteFile(bad, []byte(jsonl(header(2), mline(t, 2, 1, mfacts("Orphan", parentLink("9"))), "", `{"id":3}`)), 0o600); err != nil {
		t.Fatal(err)
	}
	out, _, code = f.run("matter", "import", bad)
	if code != 2 {
		t.Fatalf("exit %d", code)
	}
	assertGolden(t, "matter_import_failed.golden.json", out)

	t.Setenv(outputEnvVar, "")
	out, _, _ = f.run("matter", "import", path, "--dry-run")
	if out != "dry run, nothing written: imported: inserted matter:2, matter:3; skipped matter:1\n" {
		t.Errorf("human answer = %q", out)
	}
	out, _, _ = f.run("matter", "import", bad)
	for _, s := range []string{"import failed, nothing written: 4 problem(s)", "line 2 (exit 4)", "line 3 (exit 2)", "line 4 (exit 2)"} {
		if !strings.Contains(out, s) {
			t.Errorf("human failure %q lacks %q", out, s)
		}
	}
}

// INV-MATTER-54: the matter group registers exactly the thirteen verbs.
func TestMatterVerbSet(t *testing.T) {
	g, _, err := rootCmd.Find([]string{"matter"})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range g.Commands() {
		if c.Name() != "help" && c.Name() != "completion" {
			got = append(got, c.Name())
		}
	}
	sort.Strings(got)
	want := []string{"add", "close", "create", "export", "history", "import", "list", "relate", "remove", "reopen", "show", "unrelate", "update"}
	if !eq(got, want) {
		t.Errorf("matter verbs = %v, want %v", got, want)
	}
}

// INV-MATTER-1: an import whose id or counter would leave no id for the next
// create is refused and writes nothing, so the next create takes id 1 and a
// positive id; an import at the bound itself is accepted and the create after
// it is refused rather than wrapping to a negative id.
func TestImportBoundKeepsCreatePositive(t *testing.T) {
	f := newMatterFixture(t)
	if ans, errOut, code := f.importText(jsonl(header(math.MaxInt64), mline(t, math.MaxInt64, 1, mfacts("huge")))); code != 2 || ans.Outcome != deskapi.ImportFailed {
		t.Fatalf("import of id MaxInt64: exit %d, %+v, %q", code, ans, errOut)
	}
	if v := f.ok("create", "--title", "next"); v.Matter.ID != 1 || f.counter() != 1 {
		t.Errorf("create after a refused import: id %d, counter %d; want 1, 1", v.Matter.ID, f.counter())
	}
	const maxID = int64(1)<<53 - 1
	if ans, errOut, code := f.importText(jsonl(header(maxID), mline(t, maxID, 1, mfacts("at the bound")))); code != 0 || ans.Outcome != deskapi.ImportImported {
		t.Fatalf("import of id 2^53-1: exit %d, %+v, %q", code, ans, errOut)
	}
	s := f.fails(1, "create", "--title", "past the bound")
	if !strings.Contains(s, "no matter id is left") {
		t.Errorf("create past the bound: %q", s)
	}
	if ms, err := f.seed.ListMatters(context.Background(), mwRepo); err != nil || len(ms) != 2 {
		t.Errorf("matters after the refused create = %d, %v; want 2", len(ms), err)
	}
}

// INV-MATTER-42, JOURNEY-MATTER-MOVE-ASIDE step 2: on a truly read-only store
// (the file 0444 inside a 0555 directory, where SQLite cannot create its side
// files) export still writes the complete file and exits 0, its time not
// recorded (one stderr line), and the read verbs still read it.
func TestExportReadOnlyDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	f := newMatterFixture(t)
	f.seedVerbMatters()
	dir := filepath.Join(t.TempDir(), "aside")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "pg-desk.db")
	orig := matterExportStamp
	t.Cleanup(func() { matterExportStamp = orig })
	matterExportStamp = func(context.Context, string) error { return nil }
	want, _, _ := f.run("matter", "export")
	if !strings.Contains(want, `"id":3`) {
		t.Fatalf("the reference export holds no matters: %q", want)
	}
	moved, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	deskStoreOpen = func() (*store.Store, error) { return store.Open(path) }
	deskStoreOpenReadOnly = func() (*store.Store, error) { return store.OpenReadOnly(path) }
	deskStoreOpenExisting = func() (*store.Store, error) { return store.OpenExisting(path) }
	src := filepath.Join(t.TempDir(), "src.jsonl")
	if err := os.WriteFile(src, []byte(want), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := f.run("matter", "import", src); code != 0 {
		t.Fatalf("import into the moved store: exit %d, %s", code, errOut)
	}
	if err := moved.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + "-wal"); err == nil {
		t.Fatalf("the moved store kept a WAL after its last close")
	}
	beforeEntries, _ := os.ReadDir(dir)
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(dir, 0o755)
		_ = os.Chmod(path, 0o644)
	})
	matterExportStamp = orig
	out := filepath.Join(t.TempDir(), "m.jsonl")
	stdout, errOut, code := f.run("matter", "export", "--output", out)
	if code != 0 || stdout != "" {
		t.Fatalf("export of a read-only store: exit %d, stdout %q, stderr %q; want 0", code, stdout, errOut)
	}
	if !strings.HasPrefix(errOut, matterExportStampFailed) || strings.Count(errOut, "\n") != 1 {
		t.Errorf("stderr = %q, want the one stamp-failure line", errOut)
	}
	if got, _ := os.ReadFile(out); string(got) != want {
		t.Errorf("file = %q, want the complete export %q", got, want)
	}
	if v := f.ok("show", "1"); v.Matter.ID != 1 {
		t.Errorf("show 1 on the read-only store: %+v", v.Matter)
	}
	if _, errOut, code := f.run("matter", "list"); code != 0 {
		t.Errorf("list on the read-only store: exit %d, %s", code, errOut)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != len(beforeEntries) {
		t.Errorf("the read-only directory changed: %v, before %v", entries, beforeEntries)
	}
}

// INV-MATTER-42: a store set aside into a read-only directory together with a
// non-empty -wal holding a matter the main file lacks is not read immutable
// (that would export an older store and exit 0). Export exits 3, writes no
// file and names the -wal.
func TestExportReadOnlyDirectoryWithWAL(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	f := newMatterFixture(t)
	path := filepath.Join(t.TempDir(), "pg-desk.db")
	deskStoreOpen = func() (*store.Store, error) { return store.Open(path) }
	deskStoreOpenExisting = func() (*store.Store, error) { return store.OpenExisting(path) }
	if _, errOut, code := f.run("matter", "create", "--title", "checkpointed"); code != 0 {
		t.Fatalf("create: exit %d, %s", code, errOut)
	}
	// A second handle held open keeps the next write in the -wal: SQLite
	// checkpoints and removes it only when its last connection closes.
	held, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Close() }()
	if _, errOut, code := f.run("matter", "create", "--title", "only in the wal"); code != 0 {
		t.Fatalf("create: exit %d, %s", code, errOut)
	}
	aside := filepath.Join(t.TempDir(), "aside")
	if err := os.Mkdir(aside, 0o755); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(aside, "pg-desk.db")
	for _, suf := range []string{"", "-wal"} {
		data, err := os.ReadFile(path + suf)
		if err != nil {
			t.Fatal(err)
		}
		if suf == "-wal" && len(data) == 0 {
			t.Fatal("fixture: the -wal is empty, so the test would not exercise the guard")
		}
		if err := os.WriteFile(dst+suf, data, 0o444); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(aside, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(aside, 0o755) })
	beforeEntries, _ := os.ReadDir(aside)
	deskStoreOpenReadOnly = func() (*store.Store, error) { return store.OpenReadOnly(dst) }

	out := filepath.Join(t.TempDir(), "m.jsonl")
	stdout, errOut, code := f.run("matter", "export", "--output", out)
	if code != 3 || stdout != "" {
		t.Fatalf("export of a read-only store with a -wal: exit %d, stdout %q, stderr %q; want 3", code, stdout, errOut)
	}
	if !strings.Contains(errOut, dst+"-wal") {
		t.Errorf("stderr = %q, want it to name %s-wal", errOut, dst)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("export wrote %s (stat err %v); want no file", out, err)
	}
	if entries, _ := os.ReadDir(aside); len(entries) != len(beforeEntries) {
		t.Errorf("the read-only directory changed: %v, before %v", entries, beforeEntries)
	}
}

// notedFacts is a valid open matter whose pr link and external ref carry a
// note.
func notedFacts(title string) matter.Facts {
	f := mfacts(title, includesLinks("pr:acme/api#123")...)
	f.Links[0].Note = matter.Note{Text: "the fix", By: "example-actor", At: "2026-12-02T10:00:00Z"}
	f.ExternalRefs = []matter.ExternalRef{{
		URL: "https://example.com/design", Label: "design",
		Note: matter.Note{Text: "read first", By: "example-actor", At: "2026-12-02T10:00:00Z"},
	}}
	return f
}

// INV-MATTER-80, INV-MATTER-81: notes ride inside the exported links and
// refs: export, import into a fresh store and export again is byte-identical;
// a matter with no notes exports with no note key; a file written before notes
// existed still imports.
func TestMatterExportImportNotes(t *testing.T) {
	old := newMatterFixture(t)
	old.seedVerbMatters()
	old.seedMatter(11, notedFacts("Noted matter"))
	data := old.exportTo(filepath.Join(t.TempDir(), "m.jsonl"))
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	for _, l := range lines[1:] {
		hasNote := strings.Contains(l, `"note`)
		if isNoted := strings.HasPrefix(l, `{"id":11,`); hasNote != isNoted {
			t.Errorf("note key present = %v on %s", hasNote, l)
		}
	}
	for _, key := range []string{`"note":"the fix"`, `"note_by":"example-actor"`, `"note_at":"2026-12-02T10:00:00Z"`, `"note":"read first"`} {
		if !strings.Contains(string(data), key) {
			t.Errorf("export lacks %s:\n%s", key, data)
		}
	}

	nw := newMatterFixture(t)
	if ans, errOut, code := nw.importText(string(data)); code != 0 {
		t.Fatalf("import: exit %d, %+v, stderr %q", code, ans, errOut)
	}
	again := nw.exportTo(filepath.Join(t.TempDir(), "again.jsonl"))
	if string(again) != string(data) {
		t.Errorf("re-export differs:\n%s\nwant\n%s", again, data)
	}
	if got := nw.facts(11); got.Links[0].Text != "the fix" || got.ExternalRefs[0].Text != "read first" {
		t.Errorf("imported notes lost: %+v", got)
	}

	legacy := `{"id":1,"version":1,"facts":{"matter":{"title":"Before notes","description":"","status":"open","tags":[],"external_refs":[{"url":"https://example.com/d","label":"d"}],"links":[{"relation":"includes","target":{"type":"pr","id":"acme/api#123"}}],"created_at":"2026-12-01T10:00:00Z","created_by":"example-actor"}}}`
	older := newMatterFixture(t)
	if ans, errOut, code := older.importText(jsonl(header(1), legacy)); code != 0 || ans.Outcome != deskapi.ImportImported {
		t.Fatalf("a file without notes: exit %d, %+v, stderr %q", code, ans, errOut)
	}
}

// INV-MATTER-65, INV-MATTER-82: an import line whose note is over-long, starts
// with ~, lacks note_by, or has a note_at that is not RFC 3339 is refused with
// code 2 naming links or external_refs, and nothing is written.
func TestMatterImportRefusesBadNotes(t *testing.T) {
	good := matter.Note{Text: "the fix", By: "example-actor", At: "2026-12-02T10:00:00Z"}
	withLink := func(n matter.Note) matter.Facts {
		f := mfacts("x", includesLinks("pr:acme/api#123")...)
		f.Links[0].Note = n
		return f
	}
	withRef := func(n matter.Note) matter.Facts {
		f := mfacts("x")
		f.ExternalRefs = []matter.ExternalRef{{URL: "https://example.com/d", Label: "d", Note: n}}
		return f
	}
	long := good
	long.Text = strings.Repeat("x", matter.MaxNoteRunes+1)
	tilde := good
	tilde.Text = "~hidden"
	noBy := good
	noBy.By = ""
	badAt := good
	badAt.At = "yesterday"
	cases := []struct {
		name  string
		facts matter.Facts
		field string
	}{
		{"link over-long", withLink(long), "links"},
		{"link tilde", withLink(tilde), "links"},
		{"link without note_by", withLink(noBy), "links"},
		{"link bad note_at", withLink(badAt), "links"},
		{"ref over-long", withRef(long), "external_refs"},
		{"ref tilde", withRef(tilde), "external_refs"},
		{"ref without note_by", withRef(noBy), "external_refs"},
		{"ref bad note_at", withRef(badAt), "external_refs"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newMatterFixture(t)
			before := f.snapshot()
			ans, errOut, code := f.importText(jsonl(header(1), mline(t, 1, 1, tc.facts)))
			if code != 2 || ans.Outcome != deskapi.ImportFailed || len(ans.Problems) != 1 || ans.Problems[0].Code != 2 {
				t.Fatalf("exit %d, %+v, stderr %q; want one problem with code 2", code, ans, errOut)
			}
			if msg := ans.Problems[0].Msg; !strings.Contains(msg, tc.field) {
				t.Errorf("problem %q does not name %s", msg, tc.field)
			}
			if after := f.snapshot(); after != before {
				t.Errorf("a failed import wrote:\n%s\nwant\n%s", after, before)
			}
		})
	}
}
