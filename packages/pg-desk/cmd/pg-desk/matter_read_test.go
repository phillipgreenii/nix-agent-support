package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/changes"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matter"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/pkg/deskapi"
)

// Tests of the reading matter verbs (docs/behavior/pg-desk/matter.md,
// "Reading a matter", "Finding a matter", "The record" for history) and of
// the typed show's matter links ("The typed show of a linked item"). They
// drive rootCmd and so run serially.

// mrNow is the read clock of these tests: the sketch's ages are measured
// from it.
const mrNow = "2026-12-16T10:00:00Z"

func mrAgo(d time.Duration) string {
	now, _ := time.Parse(time.RFC3339, mrNow)
	return now.Add(-d).UTC().Format(time.RFC3339)
}

// put stores one pr, issue or thread row of the primary repository.
func (f *matterFixture) put(typ, id, facts, asOf string, stale bool) {
	f.t.Helper()
	if err := f.seed.UpsertEntityForTest(context.Background(), store.Entity{
		Repo: mwRepo, EntityType: typ, EntityID: id, Facts: facts, AsOf: asOf, Stale: stale,
	}); err != nil {
		f.t.Fatal(err)
	}
}

// derived makes rows the derived set leaving (typ, id): "<relation> <type>:<id>".
func (f *matterFixture) derived(typ, id string, rows ...string) {
	f.t.Helper()
	var ls []store.XrefLink
	for _, r := range rows {
		rel, tgt, _ := strings.Cut(r, " ")
		tt, tid, _ := strings.Cut(tgt, ":")
		origin := "derived:test"
		if rel == "source" {
			origin = "derived:source-entity"
		}
		ls = append(ls, store.XrefLink{
			Repo: mwRepo, FromType: typ, FromID: id, ToType: tt, ToID: tid,
			Relation: rel, Origin: origin, FirstSeen: mwAt, LastConfirmed: mwAt,
		})
	}
	if err := f.seed.ReplaceDerivedXrefs(context.Background(), mwRepo, typ, id, ls); err != nil {
		f.t.Fatal(err)
	}
}

// seedMatter writes matter id through the production transaction with the
// given facts.
func (f *matterFixture) seedMatter(id int64, facts matter.Facts) {
	f.t.Helper()
	if facts.Status == "" {
		facts.Status = matter.StatusOpen
	}
	if facts.CreatedAt == "" {
		facts.CreatedAt, facts.CreatedBy = "2026-12-01T10:00:00Z", "example-actor"
	}
	if err := facts.Validate(); err != nil {
		f.t.Fatal(err)
	}
	b, err := facts.MarshalJSON()
	if err != nil {
		f.t.Fatal(err)
	}
	f.seed.SeedMatterForTest(f.t, mwRepo, id, b, facts.Status == matter.StatusOpen, mwAt, matter.LinkRows(facts)...)
}

func includesLinks(refs ...string) []matter.Link {
	var out []matter.Link
	for _, r := range refs {
		typ, id, _ := strings.Cut(r, ":")
		out = append(out, matter.Link{Relation: matter.RelIncludes, Target: matter.Target{Type: typ, ID: id}})
	}
	return out
}

func parentLink(id string) matter.Link {
	return matter.Link{Relation: matter.RelParent, Target: matter.Target{Type: matter.EntityType, ID: id}}
}

func prFacts(n int, title, state string) string {
	return fmt.Sprintf(`{"pr_show":{"title":%q,"state":%q,"merged":%t,"url":"https://example.com/acme/api/pull/%d"}}`,
		title, state, state == "merged", n)
}

func issueFacts(id, title, state string) string {
	return fmt.Sprintf(`{"issue_show":{"id":%q,"title":%q,"state":%q,"url":"https://example.com/issue/%s"}}`, id, title, state, id)
}

// seedSketch stores the data of the human-output sketch in matter.md,
// "Reading a matter": matter 17 under matter 4 with child 21; four direct
// members (one not stored, one a hub truncated by the reach cap of 2), two
// reached members and one related item.
func (f *matterFixture) seedSketch() { f.seedSketchData(false) }

// seedIndexSketch is seedSketch with the index's data: written notes on the
// parent, three direct members and the external ref, and items whose own text
// is the fallback (a reached pull request, the bead that names the matter
// through its source metadata, the child), plus the backends of the two
// issues. The note-free seedSketch must keep reading exactly as before notes.
func (f *matterFixture) seedIndexSketch() { f.seedSketchData(true) }

func prFactsBody(n int, title, state, body string) string {
	return fmt.Sprintf(`{"pr_show":{"title":%q,"state":%q,"merged":%t,"url":"https://example.com/acme/api/pull/%d","body":%q}}`,
		title, state, state == "merged", n, body)
}

func issueFactsDesc(id, title, state, desc string) string {
	return fmt.Sprintf(`{"issue_show":{"id":%q,"title":%q,"state":%q,"url":"https://example.com/issue/%s","description":%q}}`, id, title, state, id, desc)
}

func (f *matterFixture) seedSketchData(index bool) {
	f.t.Helper()
	cap2 := 2
	f.cfg.Matter.ReachCap = &cap2
	f.cfg.Links.IssueURLTemplate = "https://example.com/browse/%s"
	f.put("pr", "acme/api#123", prFacts(123, "Add retry to client", "open"), mrAgo(2*time.Hour), false)
	f.put("issue", "ABC-9", issueFacts("ABC-9", "Client retry policy", "open"), mrAgo(24*time.Hour), false)
	f.put("thread", "C1/1.5", `{"thread_show":{"id":"C1/1.5","text":"503s from api","permalink":"https://example.com/chat/C1/1.5"}}`, mrAgo(72*time.Hour), false)
	bead, pr130 := issueFacts("bd-x1y", "Review acme/api#123", "open"), prFacts(130, "Retry config flag", "merged")
	if index {
		bead = issueFactsDesc("bd-x1y", "Review acme/api#123", "open", "## Description\n\nReview the retry wrapper PR for error handling")
		pr130 = prFactsBody(130, "Retry config flag", "merged", "<!-- template -->\nAdds RETRY_MAX to the client config\nmore detail")
	}
	f.put("issue", "bd-x1y", bead, mrAgo(time.Hour), false)
	f.derived("issue", "bd-x1y", "source pr:acme/api#123")
	f.put("pr", "acme/api#130", pr130, mrAgo(5*time.Hour), false)
	f.derived("pr", "acme/api#130", "jira issue:ABC-9")
	f.put("pr", "acme/api#101", prFacts(101, "Base client refactor", "open"), mrAgo(3*time.Hour), true)
	f.derived("pr", "acme/api#123", "depends_on pr:acme/api#101")
	// ABC-9 is a hub by mentions: three threads mention it, over the cap.
	for _, th := range []string{"C2/1.1", "C2/1.2", "C2/1.3"} {
		f.derived("thread", th, "mentions issue:ABC-9")
	}
	f.seedMatter(4, matter.Facts{Title: "API reliability"})
	facts17 := matter.Facts{
		Title:        "Retry flaky client calls",
		Description:  "Client retries on 503 are missing; see the incident thread.",
		Tags:         []string{"client", "reliability"},
		ExternalRefs: []matter.ExternalRef{{URL: "https://example.com/design/retries", Label: "retry design"}},
		Links: append([]matter.Link{parentLink("4")},
			includesLinks("pr:acme/api#123", "issue:ABC-9", "thread:C1/1.5", "issue:ABC-77")...),
	}
	child := matter.Facts{Title: "Retry config flag", Tags: []string{"client"}, Links: []matter.Link{parentLink("17")}}
	if index {
		written := func(text string) matter.Note {
			return matter.Note{Text: text, By: "example-actor", At: "2026-12-17T10:00:00Z"}
		}
		notes := map[string]string{
			"parent:matter:4":          "the reliability umbrella; read only for priorities",
			"includes:pr:acme/api#123": "the fix; open for review feedback",
			"includes:issue:ABC-9":     "original report; repro steps in the description",
			"includes:thread:C1/1.5":   "decision on retry limits, 2026-12-10",
		}
		for i, l := range facts17.Links {
			if text, ok := notes[string(l.Relation)+":"+l.Target.Type+":"+l.Target.ID]; ok {
				facts17.Links[i].Note = written(text)
			}
		}
		facts17.ExternalRefs[0].Note = written("read before changing the API")
		child.Description = "Adds the RETRY_MAX flag to the client config"
		ctx := context.Background()
		for id, backend := range map[string]string{"bd-x1y": "beads", "ABC-9": "jira"} {
			if err := f.seed.SetEntityBackendForTest(ctx, mwRepo, "issue", id, backend); err != nil {
				f.t.Fatal(err)
			}
		}
	}
	f.seedMatter(17, facts17)
	f.seedMatter(21, child)
}

// readFixture is the matter fixture with the read clock fixed at mrNow.
func newReadFixture(t *testing.T) *matterFixture {
	t.Helper()
	f := newMatterFixture(t)
	orig := matterClock
	t.Cleanup(func() { matterClock = orig })
	now, _ := time.Parse(time.RFC3339, mrNow)
	matterClock = func() time.Time { return now }
	return f
}

// assertTextGolden compares got with testdata/<name> byte for byte;
// PG_DESK_UPDATE_GOLDEN=1 rewrites it.
func assertTextGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if os.Getenv("PG_DESK_UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("%s drifted from the golden:\n got:\n%s\nwant:\n%s", name, got, want)
	}
}

// INV-MATTER-27, INV-MATTER-28, INV-MATTER-29, INV-MATTER-30,
// INV-MATTER-31, INV-MATTER-32, INV-MATTER-33, INV-MATTER-34,
// INV-MATTER-2: the sketch's data reads as the golden document and the
// golden human text (the sketch itself).
func TestMatterShowGolden(t *testing.T) {
	f := newReadFixture(t)
	f.seedSketch()
	out, errOut, code := f.run("matter", "show", "17", "--json")
	if code != 0 {
		t.Fatalf("show: exit %d, %s", code, errOut)
	}
	// The note-free data reads with no note field anywhere (INV-MATTER-75).
	for _, key := range []string{`"note`, `"backend"`} {
		if strings.Contains(out, key) {
			t.Errorf("a matter with no note and no fallback text prints %s:\n%s", key, out)
		}
	}
	v, err := deskapi.DecodeMatter([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	if v.Verb != "show" || v.Changes != nil || v.Counts != (deskapi.Counts{Direct: 4, Reached: 2, Related: 1, NotStored: 1}) {
		t.Errorf("verb %q changes %v counts %+v", v.Verb, v.Changes, v.Counts)
	}

	t.Setenv(outputEnvVar, "")
	out, errOut, code = f.run("matter", "show", "matter:17")
	if code != 0 {
		t.Fatalf("show: exit %d, %s", code, errOut)
	}
	// Today's output, byte for byte, for data with no note and no fallback.
	assertTextGolden(t, "matter_show_plain.golden.txt", out)

	// --depth 0 lists no reached member; another depth is a usage error.
	t.Setenv(outputEnvVar, "json")
	if v := f.ok("show", "17", "--depth", "0"); v.Counts.Reached != 0 || len(v.Members) != 4 {
		t.Errorf("depth 0: counts %+v members %d", v.Counts, len(v.Members))
	}
	for _, d := range []string{"2", "-1", "x"} {
		f.fails(2, "show", "17", "--depth", d)
	}
	if s := f.fails(4, "show", "99"); !strings.Contains(s, "matter 99 does not exist; list them: pg-desk matter list") {
		t.Errorf("missing matter: %q", s)
	}
	f.fails(2, "show", "17", "--refresh")
	f.fails(2, "show")
}

// INV-MATTER-75, INV-MATTER-76, INV-MATTER-77, INV-MATTER-78, INV-MATTER-33,
// INV-MATTER-34: the index fixture (written notes, fallbacks, backends) reads
// as the golden document and the golden human text, which is the sample in
// matter.md and the producer's published contract golden.
func TestMatterShowIndexGolden(t *testing.T) {
	f := newReadFixture(t)
	f.seedIndexSketch()
	t.Setenv(outputEnvVar, "json")
	out, errOut, code := f.run("matter", "show", "17", "--json")
	if code != 0 {
		t.Fatalf("show: exit %d, %s", code, errOut)
	}
	assertGolden(t, "matter_show.golden.json", out)
	v, err := deskapi.DecodeMatter([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	if v.Counts != (deskapi.Counts{Direct: 4, Reached: 2, Related: 1, NotStored: 1}) {
		t.Errorf("counts %+v", v.Counts)
	}
	// No written note under a reached member or a child; both show the item.
	for _, m := range v.Members {
		if m.Via != nil && m.NoteSource == deskapi.NoteSourceMatter {
			t.Errorf("reached member %s/%s carries a written note", m.Type, m.ID)
		}
	}
	if len(v.Children) != 1 || v.Children[0].NoteSource != deskapi.NoteSourceItem {
		t.Errorf("children = %+v, want one with the item fallback", v.Children)
	}

	t.Setenv(outputEnvVar, "")
	out, errOut, code = f.run("matter", "show", "matter:17")
	if code != 0 {
		t.Fatalf("show: exit %d, %s", code, errOut)
	}
	assertTextGolden(t, "matter_show.golden.txt", out)
}

// INV-MATTER-78: the parent, children and related matters share one line
// while none has a note or fallback line; once one has, each prints on its
// own line, later entries of a label aligned under the first, and the note
// line follows its row.
func TestMatterShowAroundLines(t *testing.T) {
	f := newReadFixture(t)
	f.seedMatter(1, matter.Facts{Title: "Umbrella"})
	f.seedMatter(2, matter.Facts{Title: "Kid a", Description: "## Summary\nfirst kid", Links: []matter.Link{parentLink("3")}})
	f.seedMatter(4, matter.Facts{Title: "Kid b", Links: []matter.Link{parentLink("3")}})
	f.seedMatter(5, matter.Facts{Title: "Sibling", Links: []matter.Link{{Relation: matter.RelRelated, Target: matter.Target{Type: matter.EntityType, ID: "3"}}}})
	f.seedMatter(3, matter.Facts{Title: "Middle", Links: []matter.Link{parentLink("1")}})
	t.Setenv(outputEnvVar, "")
	out, errOut, code := f.run("matter", "show", "3")
	if code != 0 {
		t.Fatalf("show: exit %d, %s", code, errOut)
	}
	want := `matter:3 "Middle"  open
parent: matter:1 "Umbrella" (open)
children: matter:2 "Kid a" (open)
    item: first kid
          matter:4 "Kid b" (open)
related: matter:5 "Sibling" (open)
members: 0 direct, 0 reached
`
	if out != want {
		t.Errorf("noted around lines:\n got:\n%s\nwant:\n%s", out, want)
	}
	// Without any note or fallback line the three stay on one line.
	out, _, code = f.run("matter", "show", "4")
	if code != 0 || !strings.Contains(out, "parent: matter:3 \"Middle\" (open)\n") || strings.Contains(out, "children:") {
		t.Errorf("show 4 (exit %d):\n%s", code, out)
	}
	f.seedMatter(6, matter.Facts{Title: "Plain", Links: []matter.Link{parentLink("1")}})
	out, _, _ = f.run("matter", "show", "6")
	if !strings.Contains(out, "parent: matter:1 \"Umbrella\" (open)\nmembers:") {
		t.Errorf("a parent with no note or fallback prints on its joined line:\n%s", out)
	}
}

// INV-MATTER-27, INV-MATTER-59: show, list and history open the store
// read-only, call no connector and leave the store file byte-identical; a
// missing store is 3 and is not created.
func TestMatterReadVerbsReadOnly(t *testing.T) {
	f := newReadFixture(t)
	f.seedSketch()
	if v := f.ok("create", "--title", "a write first, so history has records"); v.Matter.ID != 22 {
		t.Fatalf("created matter %d, want 22 (after the sketch's 21)", v.Matter.ID)
	}
	useFakeConnector(t, func(args []string) (string, int) {
		t.Errorf("a read verb called the connector: %v", args)
		return "", 1
	})
	deskStoreOpen = func() (*store.Store, error) {
		t.Error("a read verb opened the store for writing")
		return nil, fmt.Errorf("no writable store in this test")
	}
	path := f.seed.Path()
	if err := f.seed.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"show", "17"},
		{"show", "17", "--depth", "0"},
		{"show", "21"},
		{"list"},
		{"list", "--status", "all"},
		{"list", "--member", "issue:ABC-9"},
		{"list", "--parent", "17"},
		{"list", "--tag", "client"},
		{"history", "17"},
		{"history", "22", "--limit", "1"},
	} {
		if _, errOut, code := f.run(append([]string{"matter"}, args...)...); code != 0 {
			t.Errorf("matter %v: exit %d, %s", args, code, errOut)
		}
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("a read verb changed the store file")
	}

	missing := filepath.Join(t.TempDir(), "absent.db")
	deskStoreOpenReadOnly = func() (*store.Store, error) { return store.OpenReadOnly(missing) }
	for _, args := range [][]string{{"show", "1"}, {"list"}, {"history", "1"}} {
		f.fails(3, args...)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Errorf("a read verb created the store: %v", err)
	}
}

func listIDs(l deskapi.MatterList) []string {
	out := []string{}
	for _, m := range l.Matters {
		out = append(out, fmt.Sprint(m.ID))
	}
	return out
}

func (f *matterFixture) list(args ...string) deskapi.MatterList {
	f.t.Helper()
	out, errOut, code := f.run(append([]string{"matter", "list"}, args...)...)
	if code != 0 {
		f.t.Fatalf("matter list %v: exit %d, %s", args, code, errOut)
	}
	l, err := deskapi.DecodeMatterList([]byte(out))
	if err != nil {
		f.t.Fatalf("matter list %v: %v\n%s", args, err, out)
	}
	return l
}

// INV-MATTER-35, INV-MATTER-38: list defaults to open (to all with
// --member), needs every --tag, finds direct and reached members stored or
// not, lists a parent's children, and answers pg-desk.matter-list/v1.
func TestMatterList(t *testing.T) {
	t.Run("golden", func(t *testing.T) {
		f := newReadFixture(t)
		f.seedSketch()
		out, errOut, code := f.run("matter", "list")
		if code != 0 {
			t.Fatalf("list: exit %d, %s", code, errOut)
		}
		assertGolden(t, "matter_list.golden.json", out)
		t.Setenv(outputEnvVar, "")
		out, _, _ = f.run("matter", "list")
		want := `matter:4 "API reliability"  open  0 members
matter:17 "Retry flaky client calls"  open  [client, reliability]  parent matter:4  4 members
matter:21 "Retry config flag"  open  [client]  parent matter:17  0 members
`
		if out != want {
			t.Errorf("human list:\n%s\nwant:\n%s", out, want)
		}
	})

	f := newReadFixture(t)
	f.put("pr", "acme/api#2", prFacts(2, "two", "open"), mwAt, false)
	f.derived("pr", "acme/api#2", "jira issue:ABC-9")
	f.ok("create", "--title", "one", "--add-tag", "a", "--add-tag", "b", "--add", "pr:1", "--add", "issue:abc-9")
	f.ok("create", "--title", "two", "--add-tag", "a")
	f.ok("create", "--title", "three", "--add-tag", "a", "--add-tag", "b")
	f.ok("close", "3")
	f.ok("create", "--title", "four", "--parent", "1")
	f.ok("create", "--title", "five", "--add", "issue:ABC-5")
	f.ok("close", "5")
	f.source("bd-7", 2)

	for _, c := range []struct {
		args []string
		want []string
	}{
		{nil, []string{"1", "2", "4"}},
		{[]string{"--status", "open"}, []string{"1", "2", "4"}},
		{[]string{"--status", "closed"}, []string{"3", "5"}},
		{[]string{"--status", "all"}, []string{"1", "2", "3", "4", "5"}},
		{[]string{"--tag", "a", "--tag", "b"}, []string{"1"}},
		{[]string{"--tag", "A", "--tag", "b", "--status", "all"}, []string{"1", "3"}},
		{[]string{"--tag", "a"}, []string{"1", "2"}},
		{[]string{"--tag", "none"}, []string{}},
		{[]string{"--parent", "1"}, []string{"4"}},
		{[]string{"--parent", "matter:2"}, []string{}},
		{[]string{"--member", "pr:1"}, []string{"1"}},
		{[]string{"--member", "issue:abc-9"}, []string{"1"}},
		{[]string{"--member", "pr:acme/api#2"}, []string{"1"}},
		{[]string{"--member", "issue:bd-7"}, []string{"2"}},
		{[]string{"--member", "issue:ABC-5"}, []string{"5"}},
		{[]string{"--member", "issue:ABC-5", "--status", "open"}, []string{}},
		{[]string{"--member", "thread:nowhere"}, []string{}},
	} {
		l := f.list(c.args...)
		if !eq(listIDs(l), c.want) {
			t.Errorf("list %v = %v, want %v", c.args, listIDs(l), c.want)
		}
		if l.Contract != deskapi.MatterListContract || l.Verb != "list" {
			t.Errorf("list %v: contract %q verb %q", c.args, l.Contract, l.Verb)
		}
	}
	all := f.list("--status", "all")
	if m := all.Matters[0]; m.Members != 2 || m.Parent != nil || !eq(m.Tags, []string{"a", "b"}) || m.Ref != "matter:1" {
		t.Errorf("matter 1 listed as %+v", m)
	}
	if m := all.Matters[1]; m.Members != 1 {
		t.Errorf("matter 2 (one source member) listed with %d members", m.Members)
	}
	if m := all.Matters[3]; m.Parent == nil || *m.Parent != 1 {
		t.Errorf("matter 4 listed with parent %v", m.Parent)
	}
	for _, args := range [][]string{
		{"list", "--status", "bogus"},
		{"list", "--member", "widget:1"},
		{"list", "--member", "matter:1"},
		{"list", "--member", "pr:elsewhere/x#1"},
		{"list", "--parent", "x"},
		{"list", "--tag", "not ok"},
		{"list", "extra"},
	} {
		f.fails(2, args...)
	}
	if s := f.fails(4, "list", "--parent", "99"); !strings.Contains(s, "matter 99 does not exist") {
		t.Errorf("missing parent: %q", s)
	}
}

// INV-MATTER-9, INV-MATTER-8: history lists the matter's records newest
// first, matter_imported included, honors --limit and --json, and exits 4
// for a matter that does not exist.
func TestMatterHistory(t *testing.T) {
	f := newReadFixture(t)
	f.ok("create", "--title", "one")
	f.ok("update", "1", "--title", "uno")
	f.ok("close", "1")
	b, err := json.Marshal(matter.Facts{Title: "imported", Status: matter.StatusOpen, CreatedAt: mwAt, CreatedBy: "example-actor"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.seed.MatterTx(context.Background(), mwRepo, func(tx *store.MatterTxn) error {
		_, _, err := tx.Write(store.MatterWrite{ID: 2, Facts: b, ImportVersion: 7, Kind: "matter_imported", Active: true, At: mwAt})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	t.Setenv(outputEnvVar, "")
	out, errOut, code := f.run("matter", "history", "1")
	if code != 0 {
		t.Fatalf("history: exit %d, %s", code, errOut)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], "matter_closed") || !strings.Contains(lines[1], "matter_updated") || !strings.Contains(lines[2], "matter_created") {
		t.Errorf("history 1:\n%s", out)
	}
	for i, l := range lines {
		if !strings.Contains(l, "  "+mwAt+"  ") || !strings.HasSuffix(l, "origin=pg-desk") {
			t.Errorf("history line %q", l)
		}
		// INV-MATTER-9: each line carries its version, newest first.
		if want := fmt.Sprintf("  v%d  %s  ", 3-i, mwAt); !strings.Contains(l, want) {
			t.Errorf("history line %q has no version %q", l, want)
		}
	}
	if out, _, _ := f.run("matter", "history", "2"); !strings.Contains(out, "  v7  "+mwAt+"  matter_imported  origin=pg-desk") {
		t.Errorf("history 2 (imported at version 7):\n%s", out)
	}
	if out, _, _ := f.run("matter", "history", "1", "--limit", "1"); strings.Count(out, "\n") != 1 || !strings.Contains(out, "matter_closed") {
		t.Errorf("history --limit 1:\n%s", out)
	}

	out, _, code = f.run("matter", "history", "matter:2", "--json")
	if code != 0 {
		t.Fatalf("history --json: exit %d", code)
	}
	var p struct {
		Records []changes.Record `json:"records"`
	}
	if err := json.Unmarshal([]byte(out), &p); err != nil {
		t.Fatal(err)
	}
	if len(p.Records) != 1 || p.Records[0].Kinds[0] != "matter_imported" || p.Records[0].Version != 7 || p.Records[0].Title != "imported" || p.Records[0].Type != "matter" || p.Records[0].ID != "2" {
		t.Errorf("history 2 --json = %+v", p.Records)
	}
	t.Setenv(outputEnvVar, "json")
	if out, _, _ := f.run("matter", "history", "1"); !strings.HasPrefix(strings.TrimSpace(out), `{`) {
		t.Errorf("PG_DESK_OUTPUT=json history:\n%s", out)
	}
	if s := f.fails(4, "history", "99"); !strings.Contains(s, "matter 99 does not exist") {
		t.Errorf("missing matter: %q", s)
	}
	f.fails(2, "history", "1", "--limit", "-1")
	f.fails(2, "history", "01")
}

// Review focus 5, INV-MATTER-33, INV-MATTER-35: a matter whose members are
// all unknown (as after an import into a fresh store) reads with every
// member known false and in not_stored with its refresh remedy, exits 0, and
// list --member still finds it.
func TestShowAllMembersUnknown(t *testing.T) {
	f := newReadFixture(t)
	f.seedMatter(3, matter.Facts{Title: "imported", Links: includesLinks("pr:acme/api#5", "issue:ABC-9", "thread:C9/1.1")})
	v := f.ok("show", "3")
	for _, m := range v.Members {
		if m.Known || m.Title != "" || m.SnapshotAt != "" {
			t.Errorf("member %+v, want known false", m)
		}
	}
	want := []deskapi.NotStored{
		{Type: "pr", ID: "acme/api#5", Remedy: "pg-desk pr refresh acme/api#5"},
		{Type: "issue", ID: "ABC-9", Remedy: "pg-desk issue refresh ABC-9"},
		{Type: "thread", ID: "C9/1.1", Remedy: "pg-desk thread refresh C9/1.1"},
	}
	if fmt.Sprint(v.NotStored) != fmt.Sprint(want) || v.Counts.NotStored != 3 || v.AsOf != "" {
		t.Errorf("not_stored = %+v (counts %+v, as_of %q), want %+v", v.NotStored, v.Counts, v.AsOf, want)
	}
	for _, member := range []string{"issue:ABC-9", "pr:5", "thread:C9/1.1"} {
		if l := f.list("--member", member); !eq(listIDs(l), []string{"3"}) {
			t.Errorf("list --member %s = %v", member, listIDs(l))
		}
	}
	t.Setenv(outputEnvVar, "")
	out, _, code := f.run("matter", "show", "3")
	if code != 0 || !strings.Contains(out, "not stored: pr acme/api#5 (run pg-desk pr refresh acme/api#5)") {
		t.Errorf("human show (exit %d):\n%s", code, out)
	}
}

// INV-MATTER-26: pr show, issue show and thread show list each matter the
// item is a direct member of, with its title, and not one that only reaches
// it; every link carries known, false for a bead's source to a missing
// matter. INV-MATTER-79: a matter link carries the note of that matter's own
// includes link to the item with note_source matter, and neither field for a
// noteless link or a source-only join.
func TestTypedShowListsMatters(t *testing.T) {
	newViewFixture(t)
	seed := func() *store.Store {
		st, err := deskStoreOpen()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		return st
	}()
	write := func(id int64, facts matter.Facts) {
		facts.Status, facts.CreatedAt, facts.CreatedBy = matter.StatusOpen, mwAt, "example-actor"
		b, err := facts.MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		seed.SeedMatterForTest(t, "o/r", id, b, true, mwAt, matter.LinkRows(facts)...)
	}
	// Matter 1 includes the PR and the thread; matter 2 includes only the
	// PR, so it reaches the bead (a work item of the PR) without including
	// it; the bead joins matter 3 through its source and names missing
	// matter 99 the same way (two source rows stand for two hydrations).
	noted := includesLinks("pr:o/r#5", "thread:C1/1.5")
	noted[0].Note = matter.Note{Text: "the fix", By: "example-actor", At: mwAt}
	noted[1].Note = matter.Note{Text: "the incident thread", By: "example-actor", At: mwAt}
	write(1, matter.Facts{Title: "Retry flaky client calls", Links: noted})
	write(2, matter.Facts{Title: "Only reaches the bead", Links: includesLinks("pr:o/r#5")})
	write(3, matter.Facts{Title: "Joined by source"})
	if err := seed.ReplaceDerivedXrefs(context.Background(), "o/r", "issue", "bd-1", []store.XrefLink{
		{Repo: "o/r", FromType: "issue", FromID: "bd-1", ToType: "pr", ToID: "o/r#5", Relation: "work", Origin: "derived:work-item", FirstSeen: mwAt, LastConfirmed: mwAt},
		{Repo: "o/r", FromType: "issue", FromID: "bd-1", ToType: "matter", ToID: "3", Relation: "source", Origin: "derived:source-entity", FirstSeen: mwAt, LastConfirmed: mwAt},
		{Repo: "o/r", FromType: "issue", FromID: "bd-1", ToType: "matter", ToID: "99", Relation: "source", Origin: "derived:source-entity", FirstSeen: mwAt, LastConfirmed: mwAt},
	}); err != nil {
		t.Fatal(err)
	}

	type entry struct {
		rel, title string
		known      bool
		note, src  string
	}
	matters := func(typ, id string) map[string]entry {
		out, _, err := runTypedShowCmd(t, typ, id, "--json")
		if err != nil {
			t.Fatal(err)
		}
		var raw struct {
			Links []map[string]json.RawMessage `json:"links"`
		}
		if err := json.Unmarshal([]byte(out), &raw); err != nil {
			t.Fatal(err)
		}
		for _, l := range raw.Links {
			if _, has := l["known"]; !has {
				t.Errorf("%s %s: a link lacks known: %v", typ, id, l)
			}
		}
		v, err := deskapi.DecodeView([]byte(out))
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]entry{}
		for _, l := range v.Links {
			if l.Type == "matter" {
				got[l.ID] = entry{l.Relation, l.Title, l.Known, l.Note, l.NoteSource}
			} else if !l.Known {
				// every other linked entity of the fixture is stored
				t.Errorf("%s %s: link %s:%s known false", typ, id, l.Type, l.ID)
			}
		}
		return got
	}
	check := func(typ, id string, want map[string]entry) {
		t.Helper()
		if got := matters(typ, id); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s show %s matters = %v, want %v", typ, id, got, want)
		}
	}
	check("pr", "5", map[string]entry{
		"1": {"includes", "Retry flaky client calls", true, "the fix", "matter"},
		"2": {"includes", "Only reaches the bead", true, "", ""},
	})
	check("thread", "C1/1.5", map[string]entry{"1": {"includes", "Retry flaky client calls", true, "the incident thread", "matter"}})
	check("issue", "bd-1", map[string]entry{
		"3":  {"source", "Joined by source", true, "", ""},
		"99": {"source", "", false, "", ""},
	})

	out, _, err := runTypedShowCmd(t, "issue", "bd-1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `matter:3 "Joined by source" (source, open)`) || !strings.Contains(out, `matter:99 (source, not stored)`) {
		t.Errorf("human issue show:\n%s", out)
	}
}

// the read-verb config: with no repository the read verbs exit 7, after
// their usage checks.
func TestMatterReadConfig(t *testing.T) {
	f := newReadFixture(t)
	f.cfg = &config.Config{}
	for _, args := range [][]string{{"show", "1"}, {"list"}, {"history", "1"}} {
		f.fails(7, args...)
	}
	for _, args := range [][]string{{"show", "x"}, {"list", "--status", "x"}, {"history", "1", "--limit", "-2"}} {
		f.fails(2, args...)
	}
}

// INV-MATTER-35: list --member finds a matter by a pull request of a second
// configured repository that is a reached member (its own row, under its own
// repository, points at a direct member), whether the pull request is named
// with its repository or as a bare number under the global --repo.
func TestMatterListMemberSecondRepo(t *testing.T) {
	f := newReadFixture(t)
	f.ok("create", "--title", "one", "--add", "issue:ABC-9")
	f.ok("create", "--title", "two")
	if err := f.seed.ReplaceDerivedXrefs(context.Background(), mwOther, "pr", mwOther+"#5", []store.XrefLink{{
		Repo: mwOther, FromType: "pr", FromID: mwOther + "#5", ToType: "issue", ToID: "ABC-9",
		Relation: "jira", Origin: "derived:test", FirstSeen: mwAt, LastConfirmed: mwAt,
	}}); err != nil {
		t.Fatal(err)
	}
	if l := f.list("--member", "pr:"+mwOther+"#5"); !eq(listIDs(l), []string{"1"}) {
		t.Errorf("list --member pr:%s#5 = %v, want [1]", mwOther, listIDs(l))
	}
	if l := f.list("--repo", mwOther, "--member", "pr:5"); !eq(listIDs(l), []string{"1"}) {
		t.Errorf("--repo %s list --member pr:5 = %v, want [1]", mwOther, listIDs(l))
	}
	if l := f.list("--member", "pr:5"); !eq(listIDs(l), []string{}) {
		t.Errorf("list --member pr:5 (the primary's #5) = %v, want none", listIDs(l))
	}
}

// INV-MATTER-32, INV-MATTER-38: the human show gives the status of the
// parent, of each child and of each related matter, so a closed sub-matter
// reads as done.
func TestMatterShowAroundStatus(t *testing.T) {
	f := newReadFixture(t)
	f.ok("create", "--title", "parent")
	f.ok("create", "--title", "child", "--parent", "1")
	f.ok("create", "--title", "side")
	f.ok("relate", "1", "3")
	f.ok("close", "2")
	f.ok("close", "3")
	t.Setenv(outputEnvVar, "")
	out, errOut, code := f.run("matter", "show", "1")
	if code != 0 {
		t.Fatalf("show 1: exit %d, %s", code, errOut)
	}
	if !strings.Contains(out, `children: matter:2 "child" (closed)   related: matter:3 "side" (closed)`+"\n") {
		t.Errorf("show 1 does not give the children's and related matters' status:\n%s", out)
	}
	out, _, _ = f.run("matter", "show", "2")
	if !strings.Contains(out, `parent: matter:1 "parent" (open)`+"\n") {
		t.Errorf("show 2 does not give its parent's status:\n%s", out)
	}
}
