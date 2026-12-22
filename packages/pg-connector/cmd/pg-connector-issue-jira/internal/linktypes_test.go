package internal

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/issue"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// instanceLinkTypesJSON is a `pjira link-types` answer with custom types
// beyond Jira's defaults, including one whose name contains a slash and one
// named like Jira's parent field.
const instanceLinkTypesJSON = `{"items":[` +
	`{"id":"1","name":"Blocks","inward":"is blocked by","outward":"blocks"},` +
	`{"id":"2","name":"Cloners","inward":"is cloned by","outward":"clones"},` +
	`{"id":"3","name":"Dependent","inward":"is depended on by","outward":"depends on"},` +
	`{"id":"4","name":"Duplicate","inward":"is duplicated by","outward":"duplicates"},` +
	`{"id":"5","name":"Parent Child","inward":"is child of","outward":"is parent of"},` +
	`{"id":"6","name":"Precedes","inward":"is preceded by","outward":"precedes"},` +
	`{"id":"7","name":"Problem/Incident","inward":"is caused by","outward":"causes"},` +
	`{"id":"8","name":"Relates","inward":"relates to","outward":"relates to"}]}`

var instanceTypes = []string{"blocks", "Cloners", "Dependent", "Duplicate", "Parent Child", "Precedes", "Problem/Incident", "Relates"}

// linkTypesRunner answers `pjira link-types` with answer (or fails with err)
// and every other call with an issue of no links, counting the link-types
// reads.
type linkTypesRunner struct {
	fakeRunner
	answer string
	err    error
}

func newLinkTypesRunner(answer string) *linkTypesRunner {
	r := &linkTypesRunner{answer: answer}
	r.handle = func(args []string) (string, error) {
		switch args[0] {
		case "link-types":
			return r.answer, r.err
		case "issue":
			return issueJSON(args[len(args)-1], ""), nil
		}
		return "{}", nil
	}
	return r
}

func (r *linkTypesRunner) reads() int {
	n := 0
	for _, c := range r.calls {
		if c[0] == "link-types" {
			n++
		}
	}
	return n
}

// writeCache writes a cache file listing names, with its mtime set to mtime.
func writeCache(t *testing.T, path string, mtime time.Time, names ...string) {
	t.Helper()
	items := make([]LinkType, 0, len(names))
	for _, n := range names {
		items = append(items, LinkType{Name: n})
	}
	if err := writeLinkTypesFile(path, items); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func mtimeOf(t *testing.T, path string) time.Time {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.ModTime()
}

func at(tm time.Time) func() time.Time { return func() time.Time { return tm } }

// cachedBackend is a backend over r whose view keeps the cache file at path,
// measured with clock.
func cachedBackend(r Runner, path string, clock func() time.Time) *Backend {
	return New(r).UseLinkTypes(NewLinkTypes(path).WithClock(clock))
}

func TestDependencyTypesOf_BlocksFirstThenEveryOtherNameVerbatimSorted(t *testing.T) {
	items, err := decodeLinkTypes([]byte(instanceLinkTypesJSON))
	if err != nil {
		t.Fatal(err)
	}
	if got := DependencyTypesOf(items); !reflect.DeepEqual(got, instanceTypes) {
		t.Fatalf("types = %v, want %v", got, instanceTypes)
	}
	// Empty names, duplicates and the reserved parent-child are dropped; a
	// differently cased Blocks is still the blocking type.
	got := DependencyTypesOf([]LinkType{{Name: "Zeta"}, {Name: ""}, {Name: "  "}, {Name: "parent-child"}, {Name: "Zeta"}, {Name: "BLOCKS"}, {Name: "Alpha"}})
	if want := []string{"blocks", "Alpha", "Zeta"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("types = %v, want %v", got, want)
	}
}

func TestDependencyTypesOf_NoBlocksTypeMeansNoBlocks(t *testing.T) {
	got := DependencyTypesOf([]LinkType{{Name: "Relates"}, {Name: "Cloners"}})
	if want := []string{"Cloners", "Relates"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("types = %v, want %v", got, want)
	}
}

func TestDecodeLinkTypes_RequiresAnItemsArray(t *testing.T) {
	for _, bad := range []string{"", "{}", `{"items":null}`, "not json", `Error: unknown command "link-types" for "pjira"`} {
		if _, err := decodeLinkTypes([]byte(bad)); err == nil {
			t.Errorf("decodeLinkTypes(%q) must fail", bad)
		}
	}
	if items, err := decodeLinkTypes([]byte(`{"items":[]}`)); err != nil || len(items) != 0 {
		t.Errorf("an empty items array is an instance with no types: %v, %v", items, err)
	}
}

// TestDepAdd_ACustomInstanceTypeIsAccepted drives the production dispatch
// table: a type the instance has, beyond Jira's defaults, is written as its own
// link type.
func TestDepAdd_ACustomInstanceTypeIsAccepted(t *testing.T) {
	r := newDepsRunner(map[string]string{"A-1": issueJSON("A-1", ""), "A-2": issueJSON("A-2", "")})
	r.linkTypes = instanceLinkTypesJSON
	for _, typ := range []string{"Dependent", "Problem/Incident", "Parent Child"} {
		r.calls = nil
		_, err := issue.NewDispatchTable(New(r))["dep_add"].Handle(context.Background(),
			json.RawMessage(`{"id":"A-1","to":"A-2","type":"`+typ+`"}`))
		if err != nil {
			t.Fatalf("dep_add %s: %v", typ, err)
		}
		if w := r.writes(); !reflect.DeepEqual(w, [][]string{{"link-create", "A-1", typ, "outward", "A-2"}}) {
			t.Fatalf("writes = %v", w)
		}
	}
}

func TestDepAdd_WithoutABlocksTypeBlocksIsRefused(t *testing.T) {
	r := newDepsRunner(map[string]string{"A-1": issueJSON("A-1", ""), "A-2": issueJSON("A-2", "")})
	r.linkTypes = `{"items":[{"id":"8","name":"Relates"}]}`
	_, err := issue.NewDispatchTable(New(r))["dep_add"].Handle(context.Background(),
		json.RawMessage(`{"id":"A-1","to":"A-2","type":"blocks"}`))
	if !errors.Is(err, scriptout.ErrInvalidArgument) || !strings.Contains(err.Error(), "accepted types: Relates") {
		t.Fatalf("err = %v, want invalid_argument naming Relates only", err)
	}
	if len(r.writes()) != 0 {
		t.Fatalf("a refused type must write nothing: %v", r.writes())
	}
}

// TestDependencyTypes_APjiraFailureFailsClosed pins that a failed read is the
// lookup's error, classified like every pjira failure, never the compiled list.
func TestDependencyTypes_APjiraFailureFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		out  string
		want error
	}{
		{"unauthenticated", errors.New("pjira link-types: exit status 1: pjira: unauthenticated: status 401"), "", scriptout.ErrUnauthenticated},
		{"outage", errors.New("pjira link-types: exit status 1: pjira: status 503: Service Unavailable"), "", scriptout.ErrUnavailable},
		{"older pjira", errors.New(`pjira link-types: exit status 1: Error: unknown command "link-types" for "pjira"`), "", scriptout.ErrUnavailable},
		{"undecodable", nil, "garbage", scriptout.ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newLinkTypesRunner(tc.out)
			r.err = tc.err
			dir := t.TempDir()
			b := cachedBackend(r, filepath.Join(dir, LinkTypesFileName), time.Now)
			types, err := b.DependencyTypes(context.Background())
			if types != nil || !errors.Is(err, tc.want) {
				t.Fatalf("types=%v err=%v, want %v", types, err, tc.want)
			}
			if _, serr := os.Stat(filepath.Join(dir, LinkTypesFileName)); !os.IsNotExist(serr) {
				t.Fatalf("a failed read must write no file: %v", serr)
			}
		})
	}
}

func TestLinkTypes_AbsentFileIsReadLiveAndWritten(t *testing.T) {
	r := newLinkTypesRunner(instanceLinkTypesJSON)
	path := filepath.Join(t.TempDir(), LinkTypesFileName)
	b := cachedBackend(r, path, time.Now)
	got, err := b.DependencyTypes(context.Background())
	if err != nil || !reflect.DeepEqual(got, instanceTypes) {
		t.Fatalf("types=%v err=%v", got, err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("the live read must write the cache: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("cache mode = %v, want 0600", fi.Mode().Perm())
	}
	if got := CapabilityDependencyTypes(path); !reflect.DeepEqual(got, instanceTypes) {
		t.Fatalf("the written file lists %v", got)
	}
	// A second lookup in the same process is answered from the memo.
	if _, err := b.DependencyTypes(context.Background()); err != nil || r.reads() != 1 {
		t.Fatalf("reads = %d, err = %v, want one", r.reads(), err)
	}
}

func TestLinkTypes_ACorruptFileIsReadLiveAndRewritten(t *testing.T) {
	r := newLinkTypesRunner(instanceLinkTypesJSON)
	path := filepath.Join(t.TempDir(), LinkTypesFileName)
	if err := os.WriteFile(path, []byte("{truncated"), 0o600); err != nil {
		t.Fatal(err)
	}
	var logged []string
	b := New(r).UseLinkTypes(NewLinkTypes(path).WithLogger(func(change string, _ ...any) { logged = append(logged, change) }))
	got, err := b.DependencyTypes(context.Background())
	if err != nil || !reflect.DeepEqual(got, instanceTypes) || r.reads() != 1 {
		t.Fatalf("types=%v err=%v reads=%d", got, err, r.reads())
	}
	if got := CapabilityDependencyTypes(path); !reflect.DeepEqual(got, instanceTypes) {
		t.Fatalf("the corrupt file must be replaced, it lists %v", got)
	}
	if !reflect.DeepEqual(logged, []string{"link_types_cache_unreadable"}) {
		t.Fatalf("logged = %v", logged)
	}
}

func TestLinkTypes_APresentFileOfAnyAgeAnswersAKnownTypeWithoutACall(t *testing.T) {
	r := newLinkTypesRunner(instanceLinkTypesJSON)
	path := filepath.Join(t.TempDir(), LinkTypesFileName)
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	writeCache(t, path, old, "Blocks", "Relates")
	b := cachedBackend(r, path, at(old.Add(30*24*time.Hour)))
	got, err := b.DependencyTypesFor(context.Background(), []string{"Relates"})
	if err != nil || !reflect.DeepEqual(got, []string{"blocks", "Relates"}) || r.reads() != 0 {
		t.Fatalf("types=%v err=%v reads=%d, want the file's list and no call", got, err, r.reads())
	}
}

// TestLinkTypes_AMissFromAStaleFileRefetchesOnceAndIsAccepted covers a type
// added in Jira after the file was written.
func TestLinkTypes_AMissFromAStaleFileRefetchesOnceAndIsAccepted(t *testing.T) {
	r := newDepsRunner(map[string]string{"A-1": issueJSON("A-1", ""), "A-2": issueJSON("A-2", "")})
	r.linkTypes = instanceLinkTypesJSON
	path := filepath.Join(t.TempDir(), LinkTypesFileName)
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	writeCache(t, path, old, "Blocks", "Relates")
	b := cachedBackend(r, path, at(old.Add(2*LinkTypesRefetchFloor)))
	_, err := issue.NewDispatchTable(b)["dep_add"].Handle(context.Background(),
		json.RawMessage(`{"id":"A-1","to":"A-2","type":"Dependent"}`))
	if err != nil {
		t.Fatalf("dep_add Dependent: %v", err)
	}
	reads := 0
	for _, c := range r.calls {
		if c[0] == "link-types" {
			reads++
		}
	}
	if reads != 1 {
		t.Fatalf("link-types reads = %d, want exactly one refetch (calls %v)", reads, r.calls)
	}
	if got := CapabilityDependencyTypes(path); !reflect.DeepEqual(got, instanceTypes) {
		t.Fatalf("the refetch must rewrite the file, it lists %v", got)
	}
}

// TestLinkTypes_TwoMissesInsideTheFloorMakeOneCall covers a repeated unknown
// type across processes: the first refetch rewrites the file, and a second
// process missing again within the floor answers from that young file.
func TestLinkTypes_TwoMissesInsideTheFloorMakeOneCall(t *testing.T) {
	r := newLinkTypesRunner(instanceLinkTypesJSON)
	path := filepath.Join(t.TempDir(), LinkTypesFileName)
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	writeCache(t, path, old, "Blocks", "Relates")
	ctx := context.Background()

	first := cachedBackend(r, path, at(old.Add(2*LinkTypesRefetchFloor)))
	got, err := first.DependencyTypesFor(ctx, []string{"Bogus"})
	if err != nil || hasType(got, "Bogus") || r.reads() != 1 {
		t.Fatalf("first miss: types=%v err=%v reads=%d", got, err, r.reads())
	}
	written := mtimeOf(t, path)

	second := cachedBackend(r, path, at(written.Add(LinkTypesRefetchFloor/2)))
	if _, err := second.DependencyTypesFor(ctx, []string{"Bogus"}); err != nil || r.reads() != 1 {
		t.Fatalf("a miss inside the floor must not call: reads=%d err=%v", r.reads(), err)
	}
	third := cachedBackend(r, path, at(written.Add(LinkTypesRefetchFloor+time.Second)))
	if _, err := third.DependencyTypesFor(ctx, []string{"Bogus"}); err != nil || r.reads() != 2 {
		t.Fatalf("a miss past the floor refetches once: reads=%d err=%v", r.reads(), err)
	}
}

// TestLinkTypes_AMissAfterALiveReadInTheSameProcessIsFinal covers a short-lived
// process: a miss against the list it has just read live (younger than the
// floor) makes no second call, with a cache file and without one.
func TestLinkTypes_AMissAfterALiveReadInTheSameProcessIsFinal(t *testing.T) {
	ctx := context.Background()
	r := newLinkTypesRunner(instanceLinkTypesJSON)
	live := cachedBackend(r, filepath.Join(t.TempDir(), LinkTypesFileName), time.Now)
	for range 3 {
		if _, err := live.DependencyTypesFor(ctx, []string{"Bogus"}); err != nil {
			t.Fatal(err)
		}
	}
	if r.reads() != 1 {
		t.Fatalf("reads = %d, want the one live read", r.reads())
	}

	// No file at all (the stateless path): the memo is per process.
	r2 := newLinkTypesRunner(instanceLinkTypesJSON)
	b := New(r2)
	for range 3 {
		if _, err := b.DependencyTypesFor(ctx, []string{"Bogus"}); err != nil {
			t.Fatal(err)
		}
	}
	if r2.reads() != 1 {
		t.Fatalf("stateless reads = %d, want one per process", r2.reads())
	}
}

// TestLinkTypes_ALongLivedProcessRefetchesAMissOnceTheFloorPasses covers the
// daemon: after its own live read (its refresh), a miss inside the floor is
// final, but a miss once the floor has passed refetches, so a type added in
// Jira is accepted without waiting for the next scheduled refresh; and a
// repeated unknown type costs one call per floor, not one per request.
func TestLinkTypes_ALongLivedProcessRefetchesAMissOnceTheFloorPasses(t *testing.T) {
	ctx := context.Background()
	r := newLinkTypesRunner(`{"items":[{"id":"1","name":"Blocks"}]}`)
	path := filepath.Join(t.TempDir(), LinkTypesFileName)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	b := cachedBackend(r, path, func() time.Time { return now })
	if err := b.RefreshLinkTypes(ctx); err != nil || r.reads() != 1 {
		t.Fatalf("refresh: err=%v reads=%d", err, r.reads())
	}
	// The file this process just wrote carries the real mtime; keep it old so
	// only this process's own clock decides the memo's age.
	if err := os.Chtimes(path, now, now); err != nil {
		t.Fatal(err)
	}

	now = now.Add(LinkTypesRefetchFloor / 2)
	if got, err := b.DependencyTypesFor(ctx, []string{"Dependent"}); err != nil || hasType(got, "Dependent") || r.reads() != 1 {
		t.Fatalf("a miss inside the floor must be final: types=%v err=%v reads=%d", got, err, r.reads())
	}

	r.answer = `{"items":[{"id":"1","name":"Blocks"},{"id":"2","name":"Dependent"}]}`
	now = now.Add(LinkTypesRefetchFloor)
	got, err := b.DependencyTypesFor(ctx, []string{"Dependent"})
	if err != nil || !hasType(got, "Dependent") || r.reads() != 2 {
		t.Fatalf("a miss past the floor must refetch and accept: types=%v err=%v reads=%d", got, err, r.reads())
	}
	for range 3 {
		if _, err := b.DependencyTypesFor(ctx, []string{"Bogus"}); err != nil {
			t.Fatal(err)
		}
	}
	if r.reads() != 2 {
		t.Fatalf("repeated unknown types inside the floor: reads=%d, want 2", r.reads())
	}
}

// TestLinkTypes_AnUnwritableStateDirDoesNotFailTheLookup covers the one-shot
// and sandbox case: the cache write fails, is logged, and the write proceeds.
func TestLinkTypes_AnUnwritableStateDirDoesNotFailTheLookup(t *testing.T) {
	r := newDepsRunner(map[string]string{"A-1": issueJSON("A-1", ""), "A-2": issueJSON("A-2", "")})
	path := filepath.Join(t.TempDir(), "missing-state-dir", LinkTypesFileName)
	var logged []string
	b := New(r).UseLinkTypes(NewLinkTypes(path).WithLogger(func(change string, _ ...any) { logged = append(logged, change) }))
	changed, err := issue.NewDispatchTable(b)["dep_add"].Handle(context.Background(),
		json.RawMessage(`{"id":"A-1","to":"A-2","type":"blocks"}`))
	if err != nil || changed == nil {
		t.Fatalf("dep_add: %v, %v", changed, err)
	}
	if !reflect.DeepEqual(logged, []string{"link_types_cache_write_failed"}) {
		t.Fatalf("logged = %v, want the failed write", logged)
	}
	if len(r.writes()) != 1 {
		t.Fatalf("the link must still be written: %v", r.writes())
	}
}

// TestLinkTypes_TheMemoFollowsTheFile covers the daemon's in-memory copy: a
// file another process rewrote replaces the memo without an origin call.
func TestLinkTypes_TheMemoFollowsTheFile(t *testing.T) {
	r := newLinkTypesRunner(instanceLinkTypesJSON)
	path := filepath.Join(t.TempDir(), LinkTypesFileName)
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	writeCache(t, path, t0, "Relates")
	b := cachedBackend(r, path, at(t0.Add(time.Hour)))
	ctx := context.Background()
	if got, _ := b.DependencyTypes(ctx); !reflect.DeepEqual(got, []string{"Relates"}) {
		t.Fatalf("types = %v", got)
	}
	writeCache(t, path, t0.Add(time.Minute), "Blocks", "Relates")
	if got, _ := b.DependencyTypes(ctx); !reflect.DeepEqual(got, []string{"blocks", "Relates"}) || r.reads() != 0 {
		t.Fatalf("types = %v reads = %d, want the rewritten file and no call", got, r.reads())
	}
}

func TestRefreshLinkTypes_AFailureLeavesTheFileUntouched(t *testing.T) {
	r := newLinkTypesRunner("")
	r.err = errors.New("pjira link-types: exit status 1: pjira: status 404: link types are disabled")
	path := filepath.Join(t.TempDir(), LinkTypesFileName)
	writeCache(t, path, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), "Blocks", "Relates")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	b := cachedBackend(r, path, time.Now)
	if err := b.RefreshLinkTypes(context.Background()); err == nil {
		t.Fatal("RefreshLinkTypes must report the failure")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(before) {
		t.Fatalf("the file changed on a failed refresh: %q, %v", after, err)
	}
	// The last good list is still served.
	if got, err := b.DependencyTypes(context.Background()); err != nil || !reflect.DeepEqual(got, []string{"blocks", "Relates"}) {
		t.Fatalf("types=%v err=%v", got, err)
	}

	r.answer, r.err = instanceLinkTypesJSON, nil
	if err := b.RefreshLinkTypes(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := CapabilityDependencyTypes(path); !reflect.DeepEqual(got, instanceTypes) {
		t.Fatalf("a good refresh rewrites the file: %v", got)
	}
}

func TestCapabilityDependencyTypes_FileAbsentCorruptPresent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, LinkTypesFileName)
	if got := CapabilityDependencyTypes(""); !reflect.DeepEqual(got, DependencyTypeVocabulary) {
		t.Fatalf("no path: %v", got)
	}
	if got := CapabilityDependencyTypes(path); !reflect.DeepEqual(got, DependencyTypeVocabulary) {
		t.Fatalf("absent: %v", got)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := CapabilityDependencyTypes(path); !reflect.DeepEqual(got, DependencyTypeVocabulary) {
		t.Fatalf("corrupt: %v", got)
	}
	writeCache(t, path, time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), "Precedes", "Blocks")
	if got := CapabilityDependencyTypes(path); !reflect.DeepEqual(got, []string{"blocks", "Precedes"}) {
		t.Fatalf("present (any age): %v", got)
	}
	got := CapabilityDependencyTypes("")
	got[0] = "mutated"
	if DependencyTypeVocabulary[0] != "blocks" {
		t.Fatal("the compiled defaults must not be mutable through the result")
	}
}

func hasType(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}
