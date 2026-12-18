package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matter"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/pkg/deskapi"
)

// Tests of the writing matter verbs (docs/behavior/pg-desk/matter.md,
// "Changing a matter", "Links", "Shared flags, exit codes and errors"). They
// drive rootCmd and so run serially; the one concurrency test drives
// applyMatterWrite with two store handles.

const (
	mwRepo  = "acme/api"
	mwOther = "other/repo"
	mwAt    = "2026-12-16T09:00:00Z"
)

type matterFixture struct {
	t    *testing.T
	seed *store.Store
	open func() (*store.Store, error)
	cfg  *config.Config
}

// newMatterFixture points the matter verbs at a fresh store and a
// configuration with two repositories (acme/api primary), the actor
// example-actor and a ticket pattern, with JSON output and a fixed clock.
func newMatterFixture(t *testing.T) *matterFixture {
	t.Helper()
	seed, open := openTestStore(t)
	f := &matterFixture{t: t, seed: seed, open: open, cfg: &config.Config{
		Actor:          "example-actor",
		Repos:          []config.RepoConfig{{Remote: mwRepo}, {Remote: mwOther}},
		TicketPatterns: []string{`ABC-\d+`},
	}}
	origOpen, origRO, origExisting, origLoad, origNow, origTimeout := deskStoreOpen, deskStoreOpenReadOnly, deskStoreOpenExisting, matterConfigLoad, matterNow, matterLockTimeout
	t.Cleanup(func() {
		deskStoreOpen, deskStoreOpenReadOnly, deskStoreOpenExisting, matterConfigLoad, matterNow, matterLockTimeout = origOpen, origRO, origExisting, origLoad, origNow, origTimeout
	})
	deskStoreOpen = open
	deskStoreOpenReadOnly = func() (*store.Store, error) { return store.OpenReadOnly(seed.Path()) }
	deskStoreOpenExisting = func() (*store.Store, error) { return store.OpenExisting(seed.Path()) }
	matterConfigLoad = func(context.Context) (*config.Config, error) { return f.cfg, nil }
	matterNow = func() string { return mwAt }
	t.Setenv(outputEnvVar, "json")
	return f
}

// run runs one pg-desk command through rootCmd and returns its streams and
// exit code.
func (f *matterFixture) run(args ...string) (stdout, stderr string, code int) {
	f.t.Helper()
	var out, errb bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&errb)
	rootCmd.SetArgs(args)
	defer func() {
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
		rootCmd.SetArgs(nil)
		resetFlags(rootCmd)
	}()
	code = execute(context.Background(), &errb)
	return out.String(), errb.String(), code
}

// ok runs a matter command that must exit 0 and decodes its answer.
func (f *matterFixture) ok(args ...string) deskapi.MatterView {
	f.t.Helper()
	out, errOut, code := f.run(append([]string{"matter"}, args...)...)
	if code != 0 {
		f.t.Fatalf("matter %v: exit %d, stderr %q", args, code, errOut)
	}
	v, err := deskapi.DecodeMatter([]byte(out))
	if err != nil {
		f.t.Fatalf("matter %v: %v\n%s", args, err, out)
	}
	return v
}

// fails runs a matter command that must exit with code and returns stderr.
func (f *matterFixture) fails(code int, args ...string) string {
	f.t.Helper()
	out, errOut, got := f.run(append([]string{"matter"}, args...)...)
	if got != code {
		f.t.Fatalf("matter %v: exit %d, want %d (stdout %q, stderr %q)", args, got, code, out, errOut)
	}
	if strings.Count(strings.TrimRight(errOut, "\n"), "\n") != 0 || strings.TrimSpace(errOut) == "" {
		f.t.Errorf("matter %v: stderr must be one line, got %q", args, errOut) // INV-MATTER-53
	}
	if !hasMatterRemedy(errOut) {
		f.t.Errorf("matter %v: stderr must name the way out, got %q", args, errOut) // INV-MATTER-53
	}
	return errOut
}

// hasMatterRemedy reports whether a refusal line carries a remedy: the
// matterError form "<problem>; <way out>", the way out being non-empty.
func hasMatterRemedy(line string) bool {
	_, remedy, ok := strings.Cut(strings.TrimSpace(line), "; ")
	return ok && strings.TrimSpace(remedy) != ""
}

func (f *matterFixture) entity(id int64) (store.Entity, bool) {
	f.t.Helper()
	e, found, err := f.seed.GetEntity(context.Background(), mwRepo, store.EntityTypeMatter, fmt.Sprint(id))
	if err != nil {
		f.t.Fatal(err)
	}
	return e, found
}

func (f *matterFixture) facts(id int64) matter.Facts {
	f.t.Helper()
	e, found := f.entity(id)
	if !found {
		f.t.Fatalf("matter %d not stored", id)
	}
	facts, err := matter.DecodeFacts([]byte(e.Facts))
	if err != nil {
		f.t.Fatal(err)
	}
	return facts
}

func (f *matterFixture) version(id int64) int64 {
	f.t.Helper()
	e, _ := f.entity(id)
	return e.Version
}

// records is every change record of type matter, as "<id>:<kind>".
func (f *matterFixture) records() []string {
	f.t.Helper()
	rs, err := f.seed.ListChangesAfter(context.Background(), store.EntityTypeMatter, 0, 10000)
	if err != nil {
		f.t.Fatal(err)
	}
	var out []string
	for _, r := range rs {
		out = append(out, r.EntityID+":"+strings.Join(r.Kinds, ","))
	}
	return out
}

func (f *matterFixture) counter() int64 {
	f.t.Helper()
	n, err := f.seed.MatterCounter(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	return n
}

// rows is matter id's link rows as "<relation> <type>:<id>", sorted.
func (f *matterFixture) rows(id int64) []string {
	f.t.Helper()
	ls, err := f.seed.ListXrefLinksFrom(context.Background(), mwRepo, store.EntityTypeMatter, fmt.Sprint(id))
	if err != nil {
		f.t.Fatal(err)
	}
	var out []string
	for _, l := range ls {
		out = append(out, l.Relation+" "+l.ToType+":"+l.ToID)
	}
	sort.Strings(out)
	return out
}

func linkStrings(fs matter.Facts) []string {
	var out []string
	for _, l := range fs.Links {
		out = append(out, string(l.Relation)+" "+l.Target.Ref())
	}
	sort.Strings(out)
	return out
}

// source makes issue beadID a member of matter m through its source link.
func (f *matterFixture) source(beadID string, m int64) {
	f.t.Helper()
	if err := f.seed.ReplaceDerivedXrefs(context.Background(), mwRepo, "issue", beadID, []store.XrefLink{{
		Repo: mwRepo, FromType: "issue", FromID: beadID, ToType: store.EntityTypeMatter, ToID: fmt.Sprint(m),
		Relation: "source", Origin: "derived:source-entity", FirstSeen: mwAt, LastConfirmed: mwAt,
	}}); err != nil {
		f.t.Fatal(err)
	}
}

func results(v deskapi.MatterView) map[string]string {
	out := map[string]string{}
	for _, c := range v.Changes {
		out[c.Ref] = c.Result
	}
	return out
}

func eq(a, b []string) bool { return strings.Join(a, "\n") == strings.Join(b, "\n") }

// INV-MATTER-1, INV-MATTER-4, INV-MATTER-5, INV-MATTER-6, INV-MATTER-8,
// INV-MATTER-12, INV-MATTER-17, INV-MATTER-34, INV-MATTER-36,
// INV-MATTER-51: create writes version 1 with every tag, link and ref it
// names (the --tag and --ref aliases included), one matter_created record,
// link rows equal to the links, and answers with the view and changes[].
func TestMatterCreate(t *testing.T) {
	f := newMatterFixture(t)
	parent := f.ok("create", "--title", "API reliability")
	if parent.Matter.ID != 1 || parent.Verb != "create" || parent.Version != 1 {
		t.Fatalf("parent: id %d verb %q version %d", parent.Matter.ID, parent.Verb, parent.Version)
	}
	v := f.ok("create", "--title", "Retry flaky client calls", "--description", "Client retries\non 503.",
		"--add-tag", "Reliability", "--tag", "client", "--parent", "matter:1",
		"--add", "pr:123", "--add", "issue:abc-9",
		"--add-ref", "https://example.com/design=retry design", "--ref", "https://example.com/q?a=b=")
	if v.Contract != deskapi.MatterContract || v.Verb != "create" || v.Version != 1 || v.Matter.ID != 2 || v.Matter.Ref != "matter:2" {
		t.Fatalf("view head: %+v", v)
	}
	if !eq(v.Matter.Tags, []string{"client", "reliability"}) || v.Matter.CreatedBy != "example-actor" || v.Matter.CreatedAt != mwAt || v.Matter.Status != "open" {
		t.Errorf("matter: %+v", v.Matter)
	}
	if v.Parent == nil || v.Parent.ID != 1 {
		t.Errorf("parent = %+v", v.Parent)
	}
	wantRefs := []deskapi.ExternalRef{{URL: "https://example.com/design", Label: "retry design"}, {URL: "https://example.com/q?a=b", Label: ""}}
	if fmt.Sprint(v.Matter.ExternalRefs) != fmt.Sprint(wantRefs) {
		t.Errorf("external refs = %+v, want %+v", v.Matter.ExternalRefs, wantRefs)
	}
	var members []string
	for _, m := range v.Members {
		members = append(members, m.Type+":"+m.ID)
	}
	if !eq(members, []string{"pr:acme/api#123", "issue:ABC-9"}) {
		t.Errorf("members = %v", members)
	}
	want := map[string]string{
		"title": "updated", "description": "updated", "tag:reliability": "added", "tag:client": "added",
		"parent": "added", "pr:acme/api#123": "added", "issue:ABC-9": "added",
		"ref:https://example.com/design": "added", "ref:https://example.com/q?a=b": "added",
	}
	if got := results(v); fmt.Sprint(got) != fmt.Sprint(want) || len(v.Changes) != len(want) {
		t.Errorf("changes = %+v, want %v", v.Changes, want)
	}
	if got := f.records(); !eq(got, []string{"1:matter_created", "2:matter_created"}) {
		t.Errorf("records = %v", got)
	}
	if f.counter() != 2 {
		t.Errorf("counter = %d", f.counter())
	}
	if got, want := f.rows(2), linkStrings(f.facts(2)); !eq(got, want) || len(got) != 3 {
		t.Errorf("rows %v, links %v", got, want)
	}
	if e, _ := f.entity(2); e.FirstSeenAt != mwAt || e.Inactive {
		t.Errorf("row: first_seen_at %q active %v", e.FirstSeenAt, !e.Inactive)
	}
}

// INV-MATTER-2: human output writes a matter as matter:<n> "<title>".
func TestMatterHumanOutput(t *testing.T) {
	f := newMatterFixture(t)
	t.Setenv(outputEnvVar, "")
	out, errOut, code := f.run("matter", "create", "--title", "Retry flaky client calls", "--add", "pr:123")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if !strings.HasPrefix(out, `matter:1 "Retry flaky client calls"  open`) || !strings.Contains(out, "changes: title updated, pr:acme/api#123 added") {
		t.Errorf("human output:\n%s", out)
	}
}

// INV-MATTER-8: update, close and reopen each append exactly one record of
// their kind and bump the version by one; an update that changes nothing
// bumps nothing and appends nothing.
func TestMatterKindsPerVerb(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "a")
	if v := f.ok("update", "1", "--title", "b"); v.Version != 2 || results(v)["title"] != "updated" {
		t.Errorf("update: %+v", v)
	}
	if v := f.ok("update", "1", "--title", "b", "--description", ""); v.Version != 2 || results(v)["title"] != "already_present" || results(v)["description"] != "already_present" {
		t.Errorf("no-change update: version %d changes %+v", v.Version, v.Changes)
	}
	if v := f.ok("close", "1"); v.Version != 3 || v.Matter.Status != "closed" || v.Verb != "close" {
		t.Errorf("close: %+v", v)
	}
	if v := f.ok("reopen", "1"); v.Version != 4 || v.Matter.Status != "open" || v.Verb != "reopen" {
		t.Errorf("reopen: %+v", v)
	}
	want := []string{"1:matter_created", "1:matter_updated", "1:matter_closed", "1:matter_reopened"}
	if got := f.records(); !eq(got, want) {
		t.Errorf("records = %v, want %v", got, want)
	}
}

// INV-MATTER-40, INV-MATTER-11, INV-MATTER-1: one bad ref fails the whole
// call naming every bad ref; nothing is written, the counter included.
func TestMatterAllOrNothing(t *testing.T) {
	f := newMatterFixture(t)
	stderr := f.fails(2, "create", "--title", "x", "--add", "pr:1", "--add", "widget:1", "--add", "issue:ABC-1", "--add", "bogus")
	for _, bad := range []string{"widget", "bogus"} {
		if !strings.Contains(stderr, bad) {
			t.Errorf("create stderr %q does not name %s", stderr, bad)
		}
	}
	if _, found := f.entity(1); found || f.counter() != 0 || len(f.records()) != 0 {
		t.Fatalf("a refused create wrote: counter %d records %v", f.counter(), f.records())
	}

	f.ok("create", "--title", "x", "--add", "pr:1")
	f.ok("create", "--title", "y")
	before, beforeV := linkStrings(f.facts(1)), f.version(1)
	stderr = f.fails(2, "add", "1", "pr:124", "issue:ABC-10", "widget:1", "matter:2")
	for _, bad := range []string{"widget:1", "matter:2"} {
		if !strings.Contains(stderr, bad) {
			t.Errorf("add stderr %q does not name %s", stderr, bad)
		}
	}
	stderr = f.fails(2, "relate", "1", "2", "x", "017")
	for _, bad := range []string{`"x"`, `"017"`} {
		if !strings.Contains(stderr, bad) {
			t.Errorf("relate stderr %q does not name %s", stderr, bad)
		}
	}
	if !eq(linkStrings(f.facts(1)), before) || f.version(1) != beforeV || f.version(2) != 1 || f.counter() != 2 || len(f.records()) != 2 {
		t.Errorf("a refused call wrote: links %v version %d records %v", linkStrings(f.facts(1)), f.version(1), f.records())
	}
}

// INV-MATTER-50, INV-MATTER-67: create and close record the configured actor
// or --actor; with neither they exit 7 with the remedy; add, relate and
// update accept --actor with no effect without --note; every other verb
// refuses --actor with 2.
func TestMatterActor(t *testing.T) {
	f := newMatterFixture(t)
	if v := f.ok("create", "--title", "a"); v.Matter.CreatedBy != "example-actor" {
		t.Errorf("created_by = %q", v.Matter.CreatedBy)
	}
	if v := f.ok("create", "--title", "b", "--actor", "example-other"); v.Matter.CreatedBy != "example-other" {
		t.Errorf("created_by with --actor = %q", v.Matter.CreatedBy)
	}
	if v := f.ok("close", "1"); v.Matter.ClosedBy != "example-actor" || v.Matter.ClosedAt != mwAt {
		t.Errorf("closed: %+v", v.Matter)
	}
	if v := f.ok("close", "2", "--actor", "example-other", "--reason", "done"); v.Matter.ClosedBy != "example-other" || v.Matter.CloseReason != "done" {
		t.Errorf("closed with --actor: %+v", v.Matter)
	}
	f.ok("create", "--title", "c")
	f.cfg.Actor = ""
	const remedy = "set the actor in the pg-desk config or pass --actor"
	if s := f.fails(7, "create", "--title", "d"); !strings.Contains(s, remedy) {
		t.Errorf("create without actor: %q", s)
	}
	if s := f.fails(7, "close", "3"); !strings.Contains(s, remedy) {
		t.Errorf("close without actor: %q", s)
	}
	for _, args := range [][]string{
		{"reopen", "1", "--actor", "x"},
		{"remove", "3", "pr:1", "--actor", "x"},
		{"unrelate", "3", "1", "--actor", "x"},
		{"close", "3", "--note", "x"},
		{"remove", "3", "pr:1", "--note", "x"},
		{"unrelate", "3", "1", "--clear-note"},
		{"create", "--title", "n", "--note", "x"},
	} {
		f.fails(2, args...)
	}
	if f.counter() != 3 || f.facts(3).Title != "c" {
		t.Errorf("a refused call wrote")
	}
	f.ok("add", "3", "pr:1", "--actor", "x")
	f.ok("update", "3", "--title", "z", "--actor", "x")
	if fs := f.facts(3); fs.Title != "z" || len(fs.Links) != 1 || fs.Links[0].Note != (matter.Note{}) {
		t.Errorf("--actor without --note left a trace: %+v", fs)
	}
}

// INV-MATTER-2, INV-MATTER-18: every verb taking a matter accepts 1,
// matter:1, MATTER:1 and either with spaces, and refuses #1 and 01 with 2;
// a pull request is accepted as pr:123, pr:#123, pr:acme/api#123 and its URL,
// and one of another repository is refused with 2 and the --add-ref remedy.
func TestMatterRefSpellingsEveryVerb(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one")
	f.ok("create", "--title", "two")
	good := []string{"1", "matter:1", "MATTER:1", "Matter:1", " 1 ", " matter:1 "}
	bad := []string{"#1", "01", "matter:", "0", "-1", "x", "matter: 1"}
	verbs := []struct {
		name string
		args func(ref string) []string
	}{
		{"add", func(r string) []string { return []string{"add", r, "pr:7"} }},
		{"remove", func(r string) []string { return []string{"remove", r, "pr:7"} }},
		{"relate first", func(r string) []string { return []string{"relate", r, "2"} }},
		{"relate second", func(r string) []string { return []string{"relate", "2", r} }},
		{"unrelate", func(r string) []string { return []string{"unrelate", r, "2"} }},
		{"update", func(r string) []string { return []string{"update", r, "--add-tag", "t"} }},
		{"update --parent", func(r string) []string { return []string{"update", "2", "--parent", r} }},
		{"close", func(r string) []string { return []string{"close", r} }},
		{"reopen", func(r string) []string { return []string{"reopen", r} }},
		{"create --parent", func(r string) []string { return []string{"create", "--title", "c", "--parent", r} }},
		{"show", func(r string) []string { return []string{"show", r} }},
	}
	// history and list --parent answer other documents: each good spelling
	// exits 0, each bad one 2.
	for _, args := range []func(string) []string{
		func(r string) []string { return []string{"matter", "history", r} },
		func(r string) []string { return []string{"matter", "list", "--parent", r} },
	} {
		for _, ref := range good {
			if _, errOut, code := f.run(args(ref)...); code != 0 {
				t.Errorf("%v: exit %d, %s", args(ref), code, errOut)
			}
		}
		for _, ref := range bad {
			f.fails(2, args(ref)[1:]...)
		}
	}
	for _, vb := range verbs {
		for _, ref := range good {
			switch vb.name {
			case "remove":
				f.ok("add", "1", "pr:7")
			case "unrelate":
				f.ok("relate", "1", "2")
			case "close":
				f.ok("reopen", "1")
			case "reopen":
				f.ok("close", "1")
			}
			v := f.ok(vb.args(ref)...)
			if vb.name != "update --parent" && vb.name != "relate second" && vb.name != "create --parent" && v.Matter.ID != 1 {
				t.Errorf("%s %q: answered matter %d", vb.name, ref, v.Matter.ID)
			}
		}
		if vb.name == "close" {
			f.ok("reopen", "1")
		}
		for _, ref := range bad {
			f.fails(2, vb.args(ref)...)
		}
	}
	f.ok("update", "2", "--no-parent")

	prs := []string{"pr:123", "pr:#123", "pr:acme/api#123", "pr:https://github.com/acme/api/pull/123", "https://github.com/acme/api/pull/123", "PR:ACME/API#123"}
	for _, ref := range prs {
		v := f.ok("create", "--title", "p", "--add", ref)
		if len(v.Members) != 1 || v.Members[0].ID != "acme/api#123" {
			t.Errorf("create --add %q: members %+v", ref, v.Members)
		}
		v = f.ok("add", "1", ref)
		if results(v)["pr:acme/api#123"] == "" {
			t.Errorf("add %q: changes %+v", ref, v.Changes)
		}
	}
	const remedy = "matter links take PRs in acme/api only; record it with: pg-desk matter update %s --add-ref %s"
	for _, ref := range []string{"pr:other/repo#5", "pr:elsewhere/x#5"} {
		if s := f.fails(2, "add", "1", ref); !strings.Contains(s, fmt.Sprintf(remedy, "1", "<url>")) {
			t.Errorf("add %s: %q", ref, s)
		}
		if s := f.fails(2, "create", "--title", "x", "--add", ref); !strings.Contains(s, fmt.Sprintf(remedy, "<n>", "<url>")) {
			t.Errorf("create --add %s: %q", ref, s)
		}
	}
	u := "https://github.com/other/repo/pull/5"
	if s := f.fails(2, "add", "1", u); !strings.Contains(s, fmt.Sprintf(remedy, "1", u)) {
		t.Errorf("add %s: %q", u, s)
	}
}

// INV-MATTER-15, INV-MATTER-14, INV-MATTER-72: adding what is already there
// reports already_present, writes nothing for it and exits 0; a call whose
// every value is present appends no record; an issue that points at the
// matter through its source is not yet held by the matter, so add writes the
// matter's own link and reports added.
func TestMatterDuplicates(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one", "--add-tag", "ops", "--add-ref", "https://example.com/d=design")
	f.ok("create", "--title", "two")
	f.ok("create", "--title", "three", "--parent", "1")
	f.source("bd-x1y", 1)
	f.ok("add", "1", "pr:1")
	f.ok("relate", "1", "2")
	n := len(f.records())
	cases := []struct {
		args []string
		ref  string
	}{
		{[]string{"add", "1", "pr:1"}, "pr:acme/api#1"},
		{[]string{"relate", "1", "2"}, "matter:2"},
		{[]string{"update", "3", "--parent", "1"}, "parent"},
		{[]string{"update", "1", "--add-tag", "OPS"}, "tag:ops"},
		{[]string{"update", "1", "--add-ref", "https://example.com/d=another label"}, "ref:https://example.com/d"},
		{[]string{"reopen", "1"}, "status"},
	}
	for _, c := range cases {
		v := f.ok(c.args...)
		if got := results(v)[c.ref]; got != "already_present" || len(v.Changes) != 1 {
			t.Errorf("%v: changes %+v, want %s already_present", c.args, v.Changes, c.ref)
		}
	}
	if got := len(f.records()); got != n {
		t.Errorf("all-present calls appended %d records", got-n)
	}
	if fs := f.facts(1); fs.ExternalRefs[0].Label != "design" || len(fs.Links) != 2 {
		t.Errorf("facts changed: %+v", fs)
	}
	if fs := f.facts(2); len(fs.Links) != 0 {
		t.Errorf("relate 1 2 wrote matter 2: %+v", fs.Links)
	}

	// The bead points at matter 1 through its source, which the matter does
	// not hold: add writes the matter's own link and says so.
	v := f.ok("add", "1", "issue:bd-x1y")
	if got := results(v)["issue:bd-x1y"]; got != "added" || len(v.Changes) != 1 {
		t.Errorf("add of a source bead: changes %+v, want issue:bd-x1y added", v.Changes)
	}
	if got := len(f.records()); got != n+1 {
		t.Errorf("add of a source bead appended %d records, want 1", got-n)
	}
	if v := f.ok("add", "1", "issue:bd-x1y"); results(v)["issue:bd-x1y"] != "already_present" {
		t.Errorf("second add of a source bead: %+v", v.Changes)
	}
	n++

	v = f.ok("add", "1", "pr:1", "thread:C1/1.5")
	if r := results(v); r["pr:acme/api#1"] != "already_present" || r["thread:C1/1.5"] != "added" {
		t.Errorf("mixed add: %+v", v.Changes)
	}
	if got := len(f.records()); got != n+1 {
		t.Errorf("mixed add appended %d records, want 1", got-n)
	}
}

// INV-MATTER-16, INV-MATTER-17, INV-MATTER-40: removing what is not there,
// naming a missing matter or a missing matter target exits 4 and writes
// nothing.
func TestMatterAbsences(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one", "--add", "pr:1")
	f.ok("create", "--title", "two")
	before, n := f.version(1), len(f.records())
	for _, args := range [][]string{
		{"remove", "1", "pr:999"},
		{"remove", "1", "pr:999", "pr:1"},
		{"unrelate", "1", "2"},
		{"update", "1", "--remove-tag", "nope"},
		{"update", "1", "--remove-ref", "https://example.com/none"},
		{"update", "1", "--no-parent"},
		{"update", "1", "--parent", "99"},
		{"relate", "1", "99"},
		{"create", "--title", "x", "--parent", "99"},
	} {
		s := f.fails(4, args...)
		// The absence refusals name the read that lists what the matter holds.
		if args[0] == "remove" || args[0] == "unrelate" || (args[0] == "update" && args[2] != "--parent") {
			if !strings.Contains(s, "nothing to remove; see ") || !strings.Contains(s, ": pg-desk matter show 1") {
				t.Errorf("matter %v: remedy %q does not name pg-desk matter show 1", args, s)
			}
		}
	}
	if s := f.fails(4, "add", "99", "pr:1"); !strings.Contains(s, "matter 99 does not exist; list them: pg-desk matter list") {
		t.Errorf("missing matter: %q", s)
	}
	for _, verb := range [][]string{{"update", "99", "--title", "t"}, {"remove", "99", "pr:1"}, {"relate", "99", "1"}, {"unrelate", "99", "1"}, {"close", "99"}, {"reopen", "99"}} {
		f.fails(4, verb...)
	}
	if f.version(1) != before || len(f.records()) != n || f.counter() != 2 || !eq(linkStrings(f.facts(1)), []string{"includes pr:acme/api#1"}) {
		t.Errorf("an absence wrote: version %d records %v", f.version(1), f.records())
	}
}

// INV-MATTER-37, INV-MATTER-69: on a closed matter every write but reopen is
// refused with 11 and writes nothing, even when every value it names is
// already present; a note on a link that is not held changes more than the
// note and is refused too.
func TestMatterClosedRefusesEveryWrite(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one", "--add", "pr:1", "--add-tag", "ops")
	f.ok("create", "--title", "two")
	f.ok("create", "--title", "three")
	f.ok("relate", "1", "2")
	f.ok("close", "1")
	v, n := f.version(1), len(f.records())
	for _, args := range [][]string{
		{"update", "1", "--title", "new"},
		{"update", "1", "--title", "one"},
		{"update", "1", "--add-tag", "ops"},
		{"update", "1", "--remove-tag", "absent"},
		{"add", "1", "pr:1"},
		{"add", "1", "pr:2"},
		{"remove", "1", "pr:1"},
		{"remove", "1", "pr:2"},
		{"relate", "1", "2"},
		{"relate", "1", "3"},
		{"unrelate", "1", "2"},
		{"close", "1"},
		{"add", "1", "pr:2", "--note", "x"},
		{"relate", "1", "3", "--note", "x"},
		{"update", "1", "--title", "t", "--add-ref", "https://example.com/d", "--note", "x"},
	} {
		if s := f.fails(11, args...); !strings.Contains(s, "matter:1 is closed") {
			t.Errorf("%v: %q", args, s)
		}
	}
	if f.version(1) != v || len(f.records()) != n {
		t.Errorf("a refused write wrote")
	}
	if got := f.ok("reopen", "1"); got.Matter.Status != "open" {
		t.Errorf("reopen: %+v", got.Matter)
	}
}

// INV-MATTER-13, INV-MATTER-19, INV-MATTER-38, INV-MATTER-40,
// INV-MATTER-71: a parent cycle and a closed parent are 11; removing a
// source-only member is 11 with its remedy; relate and unrelate of a closed
// matter are 11, while a closed far side is no conflict because only the
// named matter is written; a not-found problem outranks a conflict in one
// call.
func TestMatterConflicts(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "root")
	f.ok("create", "--title", "child", "--parent", "1")
	f.ok("create", "--title", "grandchild", "--parent", "2")
	f.ok("create", "--title", "closed one")
	f.ok("create", "--title", "related then closed")
	f.ok("relate", "1", "5")
	f.ok("close", "4")
	f.ok("close", "5")
	f.source("bd-x1y", 1)
	n := len(f.records())
	f.fails(11, "update", "1", "--parent", "1")
	f.fails(11, "update", "1", "--parent", "3")
	f.fails(11, "update", "1", "--parent", "2")
	f.fails(11, "create", "--title", "x", "--parent", "4")
	f.fails(11, "update", "2", "--parent", "4")
	if s := f.fails(11, "remove", "1", "issue:bd-x1y"); !strings.Contains(s, "it joined through its source metadata; change the issue's source_type or source_id") {
		t.Errorf("source-only remove: %q", s)
	}
	f.fails(11, "relate", "4", "1")
	f.fails(11, "unrelate", "5", "1")
	f.fails(4, "relate", "1", "4", "99")
	f.fails(4, "update", "1", "--parent", "3", "--remove-tag", "nope")
	if len(f.records()) != n || f.counter() != 5 {
		t.Errorf("a conflict wrote: %v", f.records())
	}
	// Only the named matter is written, so a closed far side is no conflict.
	v4, v5 := f.version(4), f.version(5)
	f.ok("relate", "1", "4")
	f.ok("unrelate", "1", "5")
	if f.version(4) != v4 || f.version(5) != v5 {
		t.Errorf("relate or unrelate wrote the closed far side")
	}
	// A move within the tree that makes no cycle is fine.
	if v := f.ok("update", "3", "--parent", "1"); results(v)["parent"] != "updated" {
		t.Errorf("reparent: %+v", v.Changes)
	}
}

// INV-MATTER-37, INV-MATTER-38: closing keeps the links; closing a parent
// leaves its children open; an open child leaves a closed parent writing
// only the child; reopening removes the closed fields.
func TestMatterClosedRules(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "parent", "--add", "pr:1", "--add", "issue:ABC-9")
	f.ok("create", "--title", "child", "--parent", "1")
	links := linkStrings(f.facts(1))
	closed := f.ok("close", "1", "--reason", "shipped")
	if !eq(linkStrings(f.facts(1)), links) || closed.Counts.Direct != 2 || !eq(f.rows(1), links) {
		t.Errorf("close lost links: %v", linkStrings(f.facts(1)))
	}
	if e, _ := f.entity(1); !e.Inactive {
		t.Errorf("closed matter row is active")
	}
	if f.facts(2).Status != "open" || f.version(2) != 1 {
		t.Errorf("closing the parent changed the child")
	}
	pv := f.version(1)
	if v := f.ok("update", "2", "--no-parent"); results(v)["parent"] != "removed" || v.Parent != nil {
		t.Errorf("leave closed parent: %+v", v)
	}
	if f.version(1) != pv {
		t.Errorf("leaving the parent wrote the parent")
	}
	v := f.ok("reopen", "1")
	fs := f.facts(1)
	if fs.ClosedAt != "" || fs.ClosedBy != "" || fs.CloseReason != "" || v.Matter.ClosedAt != "" {
		t.Errorf("reopen kept closed fields: %+v", fs)
	}
	e, _ := f.entity(1)
	if strings.Contains(e.Facts, "closed_") || e.Inactive {
		t.Errorf("reopened facts %s active %v", e.Facts, !e.Inactive)
	}
}

// INV-MATTER-14, INV-MATTER-71: relate and unrelate write only the first
// matter's own link, whichever id is lower; both reads show the pair while
// either side holds a link; a matter related to itself is refused with 2.
func TestMatterRelateEitherSide(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "four")
	f.ok("create", "--title", "nine")
	v := f.ok("relate", "2", "1")
	if results(v)["matter:1"] != "added" || len(v.Related) != 1 || v.Related[0].ID != 1 {
		t.Errorf("relate 2 1: %+v", v)
	}
	if !eq(linkStrings(f.facts(2)), []string{"related matter:1"}) || len(f.facts(1).Links) != 0 || f.version(1) != 1 {
		t.Errorf("pair not stored on 2 only: %v / %v", linkStrings(f.facts(1)), linkStrings(f.facts(2)))
	}
	if got := f.records(); !eq(got, []string{"1:matter_created", "2:matter_created", "2:matter_updated"}) {
		t.Errorf("records = %v", got)
	}
	if v := f.ok("show", "1"); len(v.Related) != 1 || v.Related[0].ID != 2 {
		t.Errorf("show 1 does not list 2 through 2's link: %+v", v.Related)
	}
	v = f.ok("unrelate", "2", "1")
	if results(v)["matter:1"] != "removed" || len(v.Related) != 0 || len(f.facts(2).Links) != 0 || len(f.rows(2)) != 0 {
		t.Errorf("unrelate 2 1: %+v / %v", v.Changes, linkStrings(f.facts(2)))
	}
	f.fails(2, "relate", "1", "1")
	f.fails(2, "unrelate", "matter:1", "1")
}

// INV-MATTER-12: any write rewrites the matter's link rows from its facts,
// repairing a tampered row.
func TestMatterNextWriteRewritesRows(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one", "--add", "pr:1", "--add", "thread:C1/1.5")
	f.seed.ExecForTest(t, `DELETE FROM xref WHERE from_type = 'matter' AND to_type = 'pr'`)
	f.seed.ExecForTest(t, `INSERT INTO xref (repo, from_type, from_id, to_type, to_id, relation, origin, evidence, first_seen, last_confirmed)
		VALUES ('acme/api', 'matter', '1', 'issue', 'ABC-1', 'includes', 'derived:matter', 'tampered', ?, ?)`, mwAt, mwAt)
	if eq(f.rows(1), linkStrings(f.facts(1))) {
		t.Fatal("tampering did not change the rows")
	}
	f.ok("update", "1", "--title", "renamed")
	if got, want := f.rows(1), linkStrings(f.facts(1)); !eq(got, want) {
		t.Errorf("rows %v, links %v", got, want)
	}
}

// INV-MATTER-41: a lock wait that times out exits 9 and writes nothing.
func TestMatterLockBusy(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one")
	unlock, err := store.MatterLock(f.seed, mwRepo, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	matterLockTimeout = 10 * time.Millisecond
	if s := f.fails(9, "add", "1", "pr:5"); !strings.Contains(s, "retry once") {
		t.Errorf("busy: %q", s)
	}
	f.fails(9, "create", "--title", "two")
	if len(f.facts(1).Links) != 0 || f.version(1) != 1 || f.counter() != 1 {
		t.Errorf("a busy call wrote")
	}
}

// INV-MATTER-41, INV-MATTER-15: two writers adding the same link at once
// through two store handles leave one link; one answers added, the other
// already_present.
func TestApplyMatterWriteConcurrentSameLink(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one")
	tg, err := parseMatterTarget(f.cfg, "pr:123")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	got := make([]string, 2)
	errs := make([]error, 2)
	for i := range got {
		st, err := f.open()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		wg.Add(1)
		go func(i int, st *store.Store) {
			defer wg.Done()
			v, err := applyMatterWrite(context.Background(), st, f.cfg, 1, matterKindUpdated, matterIncludesMutation(f.cfg, 1, []matter.Target{tg}, true, noteFlags{}, ""))
			if err != nil {
				errs[i] = err
				return
			}
			got[i] = results(*v)["pr:acme/api#123"]
		}(i, st)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	sort.Strings(got)
	if !eq(got, []string{"added", "already_present"}) {
		t.Errorf("results = %v", got)
	}
	if links := linkStrings(f.facts(1)); !eq(links, []string{"includes pr:acme/api#123"}) {
		t.Errorf("links = %v", links)
	}
	if recs := f.records(); len(recs) != 2 || f.version(1) != 2 {
		t.Errorf("records %v version %d", recs, f.version(1))
	}
}

// INV-MATTER-20: the generic link verbs refuse a matter end with 2 and the
// remedy naming the matter verbs, and change no row.
func TestGenericLinkRefusesMatter(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one")
	cfgOrig := deskConfigLoad
	t.Cleanup(func() { deskConfigLoad = cfgOrig })
	deskConfigLoad = func(context.Context) (*config.Config, error) { return f.cfg, nil }
	count := func() int {
		var n int
		for _, typ := range []string{"pr", "issue", "matter"} {
			for _, id := range []string{"acme/api#123", "ABC-9", "1"} {
				ls, err := f.seed.ListXrefLinksFrom(context.Background(), mwRepo, typ, id)
				if err != nil {
					t.Fatal(err)
				}
				n += len(ls)
			}
		}
		return n
	}
	before := count()
	for _, args := range [][]string{
		{"pr", "link", "add", "123", "matter:1"},
		{"pr", "link", "remove", "123", "matter:1"},
		{"issue", "link", "add", "ABC-9", "MATTER:1"},
		{"issue", "link", "remove", "ABC-9", " matter:1"},
	} {
		_, stderr, code := f.run(args...)
		if code != 2 || !strings.Contains(stderr, "a matter's links live in the matter; use pg-desk matter add, remove, relate or update --parent") {
			t.Errorf("%v: exit %d stderr %q", args, code, stderr)
		}
	}
	if count() != before || f.version(1) != 1 {
		t.Errorf("a refused generic link changed rows")
	}
}

// INV-MATTER-59: a writing verb creates a missing store.
func TestMatterWriteCreatesMissingStore(t *testing.T) {
	f := newMatterFixture(t)
	path := filepath.Join(t.TempDir(), "new.db")
	deskStoreOpen = func() (*store.Store, error) { return store.Open(path) }
	f.ok("create", "--title", "first in a new store")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("store not created: %v", err)
	}
	st, err := store.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if ms, err := st.ListMatters(context.Background(), mwRepo); err != nil || len(ms) != 1 {
		t.Errorf("matters = %v, %v", ms, err)
	}
}

// INV-MATTER-7: a global --repo does not move a matter write off the primary
// repository (the production configuration loader, not the test seam).
func TestMatterRepoFlagKeepsPrimary(t *testing.T) {
	f := newMatterFixture(t)
	matterConfigLoad = func(ctx context.Context) (*config.Config, error) { return config.Load(ctx) }
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("self_login: example-user\nactor: example-actor\nrepos:\n  - remote: acme/api\n  - remote: other/repo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PG_DESK_CONFIG", cfgPath)
	v := f.ok("create", "--title", "under the primary", "--repo", "other/repo")
	if v.Matter.ID != 1 {
		t.Fatalf("id %d", v.Matter.ID)
	}
	if _, found := f.entity(1); !found {
		t.Errorf("matter not stored under %s", mwRepo)
	}
	if _, found, _ := f.seed.GetEntity(context.Background(), mwOther, store.EntityTypeMatter, "1"); found {
		t.Errorf("matter stored under %s", mwOther)
	}
}

// INV-MATTER-36, INV-MATTER-54: update with no change flag, or with both
// --parent and --no-parent, is a usage error, and so is a verb the group
// does not have.
func TestMatterUpdateUsage(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one")
	f.ok("create", "--title", "two")
	f.fails(2, "update", "1")
	f.fails(2, "update", "1", "--parent", "2", "--no-parent")
	f.fails(2, "create")
	f.fails(2, "create", "--title", "")
	f.fails(2, "create", "--title", "a\nb")
	f.fails(2, "create", "--title", strings.Repeat("x", 201))
	f.fails(2, "update", "1", "--add-tag", "Not ok")
	f.fails(2, "update", "1", "--add-ref", "example.com/x")
	f.fails(2, "refresh", "1")
	if f.version(1) != 1 || f.counter() != 2 {
		t.Errorf("a usage error wrote")
	}
}

// INV-MATTER-6: --add-ref splits at the last = only when the text before it
// is an absolute URL.
func TestParseExternalRef(t *testing.T) {
	ok := map[string]matter.ExternalRef{
		"https://example.com/design=retry design": {URL: "https://example.com/design", Label: "retry design"},
		"https://example.com/q?a=b=":              {URL: "https://example.com/q?a=b"},
		"https://example.com/q?a=b":               {URL: "https://example.com/q?a", Label: "b"},
		"https://example.com/x":                   {URL: "https://example.com/x"},
		"https://example.com/x=":                  {URL: "https://example.com/x"},
		"https://example.com/x=a=b":               {URL: "https://example.com/x=a", Label: "b"},
	}
	for in, want := range ok {
		got, err := parseExternalRef(in)
		if err != nil || got != want {
			t.Errorf("parseExternalRef(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, in := range []string{"design", "example.com/x", "=label", "https://", ""} {
		if got, err := parseExternalRef(in); err == nil {
			t.Errorf("parseExternalRef(%q) = %+v, want error", in, got)
		}
	}
}

// INV-MATTER-34: the answer of a writing verb round-trips through the strict
// decoder with its changes.
func TestMatterAnswerIsStrictJSON(t *testing.T) {
	f := newMatterFixture(t)
	out, _, code := f.run("matter", "create", "--title", "x", "--json")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"contract", "verb", "version", "changes"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("answer lacks %q", k)
		}
	}
}

// INV-MATTER-52: a usage problem (2) is reported before a configuration that
// cannot be loaded (7), in every matter verb; with well-formed arguments the
// unloadable configuration is 7.
func TestMatterUsageBeforeConfig(t *testing.T) {
	f := newMatterFixture(t)
	matterConfigLoad = func(context.Context) (*config.Config, error) {
		return nil, fmt.Errorf("example config error")
	}
	for _, args := range [][]string{
		{"create", "--title", "a\nb"},
		{"create", "--title", "t", "--add", "widget:1"},
		{"create", "--title", "t", "--add", "matter:1"},
		{"add", "01", "pr:1"},
		{"add", "1", "widget:1"},
		{"add", "1", "matter:2"},
		{"remove", "x", "pr:1"},
		{"remove", "1", "bogus"},
		{"update", "01", "--title", "t"},
		{"relate", "1", "x"},
		{"unrelate", "1", "1"},
		{"close", "#1"},
		{"reopen", "0"},
	} {
		f.fails(2, args...)
	}
	for _, args := range [][]string{
		{"create", "--title", "t", "--add", "pr:1", "--add", "issue:abc-9"},
		{"add", "1", "pr:1"},
		{"remove", "1", "issue:ABC-9"},
		{"update", "1", "--title", "t"},
		{"relate", "1", "2"},
		{"unrelate", "1", "2"},
		{"close", "1"},
		{"reopen", "1"},
	} {
		if s := f.fails(7, args...); !strings.Contains(s, "example config error") {
			t.Errorf("%v: %q", args, s)
		}
	}
}

// INV-MATTER-14: a repeated ref is one ref, in unrelate as in relate.
func TestMatterRelateRepeatedRef(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one")
	f.ok("create", "--title", "two")
	if v := f.ok("relate", "1", "2", "matter:2"); len(v.Changes) != 1 || results(v)["matter:2"] != "added" {
		t.Errorf("relate 1 2 2: changes %+v", v.Changes)
	}
	if v := f.ok("unrelate", "1", "2", "2"); len(v.Changes) != 1 || results(v)["matter:2"] != "removed" {
		t.Errorf("unrelate 1 2 2: changes %+v", v.Changes)
	}
	if got := linkStrings(f.facts(1)); len(got) != 0 {
		t.Errorf("links after unrelate: %v", got)
	}
}

// INV-MATTER-53: an item ref given without its type is refused with 2 and a
// remedy naming the typed spelling of what it looks like: a number or an
// owner/repo#n is a pull request, a ticket-shaped key an issue.
func TestMatterUntypedItemRemedy(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one")
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"add", "1", "123"}, "pr:123"},
		{[]string{"add", "1", "#123"}, "pr:#123"},
		{[]string{"add", "1", "ABC-10"}, "issue:ABC-10"},
		{[]string{"add", "1", "abc-10"}, "issue:ABC-10"},
		{[]string{"remove", "1", "acme/api#123"}, "pr:acme/api#123"},
		{[]string{"create", "--title", "t", "--add", "123"}, "pr:123"},
		{[]string{"list", "--member", "123"}, "pr:123"},
		{[]string{"list", "--member", "ABC-10"}, "issue:ABC-10"},
		{[]string{"list", "--member", "acme/api#123"}, "pr:acme/api#123"},
	} {
		s := f.fails(2, c.args...)
		if !strings.Contains(s, "is not <type>:<id>; ") || !strings.Contains(s, "write the type first: "+c.want+"\n") {
			t.Errorf("matter %v: %q, want the remedy naming %s", c.args, s, c.want)
		}
	}
	if s := f.fails(2, "add", "1", "something"); !strings.Contains(s, "write it as <type>:<id>, with type pr, issue or thread") {
		t.Errorf("an unshaped untyped ref: %q", s)
	}
}

// INV-MATTER-7, INV-MATTER-18: a bare pull-request number resolves against
// the global --repo, as in every pg-desk verb; under --repo naming a
// repository other than the primary it is that repository's pull request and
// is refused with 2 and the primary-only remedy. Under --repo naming the
// primary it is accepted. The matter stays under the primary repository.
func TestMatterRepoFlagResolvesBarePR(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one")
	f.ok("create", "--title", "two")
	before := f.version(2)
	for _, args := range [][]string{
		{"--repo", mwOther, "matter", "add", "2", "pr:7"},
		{"--repo", mwOther, "matter", "add", "2", "pr:#7"},
		{"--repo", mwOther, "matter", "remove", "2", "pr:7"},
		{"--repo", mwOther, "matter", "create", "--title", "t", "--add", "pr:7"},
	} {
		_, s, code := f.run(args...)
		if code != 2 || !strings.Contains(s, "is a pull request of "+mwOther) ||
			!strings.Contains(s, "matter links take PRs in "+mwRepo+" only; record it with: pg-desk matter update ") {
			t.Errorf("%v: exit %d, %q; want 2 and the primary-only remedy", args, code, s)
		}
	}
	if f.version(2) != before || f.counter() != 2 {
		t.Errorf("a refused --repo call wrote: version %d counter %d", f.version(2), f.counter())
	}
	out, s, code := f.run("--repo", mwRepo, "matter", "add", "2", "pr:7")
	if code != 0 {
		t.Fatalf("--repo %s matter add 2 pr:7: exit %d, %q", mwRepo, code, s)
	}
	v, err := deskapi.DecodeMatter([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	if results(v)["pr:"+mwRepo+"#7"] != "added" || !eq(linkStrings(f.facts(2)), []string{"includes pr:" + mwRepo + "#7"}) {
		t.Errorf("--repo %s add: changes %+v, links %v", mwRepo, v.Changes, linkStrings(f.facts(2)))
	}
	if _, s, code := f.run("--repo", "nowhere/x", "matter", "add", "2", "pr:8"); code != 2 || !hasMatterRemedy(s) {
		t.Errorf("--repo of an unconfigured repository: exit %d, %q", code, s)
	}
	// A pull request that names its repository is not moved by --repo.
	if _, s, code := f.run("--repo", mwOther, "matter", "add", "2", "pr:"+mwRepo+"#9"); code != 0 {
		t.Errorf("--repo %s add pr:%s#9: exit %d, %q", mwOther, mwRepo, code, s)
	}
}

// INV-MATTER-52, INV-MATTER-59: a store that cannot be opened is exit 3 with
// its remedy for every writing verb and for import (not the generic exit 1),
// and so is a store on the retired schema 1, for the writing verbs, import
// and the read verbs; nothing is written.
func TestMatterStoreUnavailable(t *testing.T) {
	writes := func(f *matterFixture, src string) [][]string {
		return [][]string{
			{"create", "--title", "t"},
			{"update", "1", "--title", "t"},
			{"add", "1", "pr:1"},
			{"remove", "1", "pr:1"},
			{"relate", "1", "2"},
			{"unrelate", "1", "2"},
			{"close", "1"},
			{"reopen", "1"},
			{"import", src},
		}
	}
	importFile := func(t *testing.T) string {
		p := filepath.Join(t.TempDir(), "m.jsonl")
		if err := os.WriteFile(p, []byte(`{"contract":"pg-desk.matter-export/v1","verb":"export","counter":0}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	t.Run("cannot be opened", func(t *testing.T) {
		f := newMatterFixture(t)
		file := filepath.Join(t.TempDir(), "a-file")
		if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		bad := filepath.Join(file, "store", "pg-desk.db") // its parent is a regular file
		deskStoreOpen = func() (*store.Store, error) { return store.Open(bad) }
		for _, args := range writes(f, importFile(t)) {
			if s := f.fails(3, args...); !strings.Contains(s, "check the pg-desk store path and permissions") {
				t.Errorf("matter %v: %q, want the store remedy", args, s)
			}
		}
	})
	t.Run("retired schema", func(t *testing.T) {
		f := newMatterFixture(t)
		old := storeAtVersion(t, "old")
		deskStoreOpen = func() (*store.Store, error) { return store.Open(old) }
		deskStoreOpenReadOnly = func() (*store.Store, error) { return store.OpenReadOnly(old) }
		for _, args := range append(writes(f, importFile(t)), []string{"show", "1"}, []string{"list"}, []string{"history", "1"}, []string{"export"}) {
			f.fails(3, args...)
		}
	})
}
