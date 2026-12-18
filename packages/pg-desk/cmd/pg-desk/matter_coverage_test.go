package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matter"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/pkg/deskapi"
)

// Coverage the final reviews found missing for the matter invariants.

// INV-MATTER-38: show and list print each child's own status.
func TestMatterShowsClosedChildStatus(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "parent")
	f.ok("create", "--title", "child", "--parent", "1")
	f.ok("close", "2")
	v := f.ok("show", "1")
	if len(v.Children) != 1 || v.Children[0].Status != "closed" {
		t.Errorf("show 1 children = %+v, want one closed child", v.Children)
	}
	t.Setenv(outputEnvVar, "")
	out, _, code := f.run("matter", "show", "1")
	if code != 0 || !strings.Contains(out, `children: matter:2 "child" (closed)`) {
		t.Errorf("human show: exit %d\n%s", code, out)
	}
	out, _, code = f.run("matter", "list", "--status", "all", "--parent", "1")
	if code != 0 || !strings.Contains(out, `matter:2 "child"  closed`) {
		t.Errorf("list --parent: exit %d\n%s", code, out)
	}
}

// INV-MATTER-50: every matter verb but create, close, add, relate and update
// refuses --actor with 2, the read verbs and the file verbs included.
func TestMatterReadAndFileVerbsRefuseActor(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one")
	for _, args := range [][]string{
		{"show", "1", "--actor", "x"},
		{"list", "--actor", "x"},
		{"history", "1", "--actor", "x"},
		{"export", "--actor", "x"},
		{"import", "no-such-file", "--actor", "x"},
	} {
		if _, _, code := f.run(append([]string{"matter"}, args...)...); code != 2 {
			t.Errorf("matter %v: exit %d, want 2", args, code)
		}
	}
}

// INV-MATTER-51: every matter verb registers --json.
func TestMatterEveryVerbTakesJSON(t *testing.T) {
	g, _, err := rootCmd.Find([]string{"matter"})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, c := range g.Commands() {
		if c.Name() == "help" || c.Name() == "completion" {
			continue
		}
		n++
		if c.Flags().Lookup(matterFlagJSON) == nil {
			t.Errorf("matter %s has no --json", c.Name())
		}
	}
	if n != 13 {
		t.Errorf("checked %d verbs, want 13", n)
	}
}

// INV-MATTER-41: the lock wait is the store's default, 5 seconds.
func TestMatterLockWaitIsStoreDefault(t *testing.T) {
	if matterLockTimeout != store.LockDefaultTimeout {
		t.Errorf("matterLockTimeout = %v, store default %v", matterLockTimeout, store.LockDefaultTimeout)
	}
	if store.LockDefaultTimeout != 5*time.Second {
		t.Errorf("the store default lock wait = %v, want 5s", store.LockDefaultTimeout)
	}
}

// INV-MATTER-44: export writes no other meta key than matter.last_export_at.
func TestExportWritesOnlyItsTimeKey(t *testing.T) {
	f := newMatterFixture(t)
	f.seedVerbMatters()
	ctx := context.Background()
	before, err := f.seed.ListMetaPrefix(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	f.run("matter", "export")
	after, err := f.seed.ListMetaPrefix(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range after {
		if k != "matter.last_export_at" && before[k] != v {
			t.Errorf("export changed meta key %q: %q -> %q", k, before[k], v)
		}
	}
	for k := range before {
		if _, ok := after[k]; !ok {
			t.Errorf("export removed meta key %q", k)
		}
	}
	if after["matter.last_export_at"] != mwAt {
		t.Errorf("matter.last_export_at = %q, want %q", after["matter.last_export_at"], mwAt)
	}
}

// INV-MATTER-12: opening the store, and a write that is not a matter write,
// leave tampered rows as they are; doctor still fails.
func TestOpeningStoreDoesNotRepairRows(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one", "--add", "pr:1")
	f.seed.ExecForTest(t, `DELETE FROM xref WHERE from_type = 'matter'`)
	st, err := f.open()
	if err != nil {
		t.Fatal(err)
	}
	pr := store.Entity{Repo: mwRepo, EntityType: "pr", EntityID: "acme/api#1", Facts: "{}", AsOf: mwAt, ContentHash: "h"}
	if _, err := st.WriteEntityWithLog(context.Background(), pr, 0, []string{"created"}, "sync", mwAt); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	if got := f.rows(1); len(got) != 0 {
		t.Errorf("rows after an open and a non-matter write = %v, want still tampered (none)", got)
	}
	if _, err := f.runMatterDoctor(); err == nil {
		t.Error("doctor passed with the rows still tampered")
	}
}

// INV-MATTER-47: an import accepts a parent or related target that only the
// store holds, and the second position of unrelate is spell-checked.
func TestImportResolvesTargetsHeldOnlyByStore(t *testing.T) {
	f := newMatterFixture(t)
	f.seedMatter(1, mfacts("stored"))
	ans, errOut, code := f.importText(jsonl(header(3),
		mline(t, 2, 1, mfacts("child", parentLink("1"))),
		mline(t, 3, 1, mfacts("sibling", relatedLink("1")))))
	if code != 0 || ans.Outcome != deskapi.ImportImported {
		t.Fatalf("exit %d, %+v, stderr %q", code, ans, errOut)
	}
	if got := f.facts(2); len(got.Links) != 1 || got.Links[0].Relation != matter.RelParent {
		t.Errorf("matter 2 facts = %+v", got)
	}
	for _, bad := range []string{"#2", "abc", "02"} {
		if s := f.fails(2, "unrelate", "1", bad); !strings.Contains(s, `"`+bad+`"`) {
			t.Errorf("unrelate 1 %s: %q", bad, s)
		}
	}
}
