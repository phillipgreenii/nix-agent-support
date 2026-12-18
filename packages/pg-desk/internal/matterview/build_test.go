package matterview

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matter"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/pkg/deskapi"
)

const (
	primary = "acme/api"
	second  = "acme/web"
	at      = "2026-12-16T08:00:00Z"
)

// fixture is one store with the two configured repositories.
type fixture struct {
	t   *testing.T
	st  *store.Store
	cfg *config.Config
	// rows accumulates each entity's derived rows: ReplaceDerivedXrefs
	// replaces the whole derived set leaving an entity.
	rows map[string][]store.XrefLink
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return &fixture{
		t:    t,
		st:   store.OpenNewSchemaForTest(t),
		cfg:  &config.Config{Repos: []config.RepoConfig{{Remote: primary}, {Remote: second}}},
		rows: map[string][]store.XrefLink{},
	}
}

func (f *fixture) put(e store.Entity) {
	f.t.Helper()
	if e.AsOf == "" {
		e.AsOf = at
	}
	if err := f.st.UpsertEntityForTest(context.Background(), e); err != nil {
		f.t.Fatal(err)
	}
}

func prNum(repo string, n int) string { return fmt.Sprintf("%s#%d", repo, n) }

// pr stores a pull request of repo with a head and a base branch.
func (f *fixture) pr(repo string, n int, title, state, branch, base string) string {
	f.t.Helper()
	id := prNum(repo, n)
	f.put(store.Entity{Repo: repo, EntityType: "pr", EntityID: id, Facts: fmt.Sprintf(
		`{"pr_show":{"title":%q,"state":%q,"merged":%t,"url":"https://example.com/%s/pull/%d","branch":%q,"base":%q}}`,
		title, state, state == "merged", repo, n, branch, base,
	)})
	return id
}

// issue stores an issue of the primary repository; deps are its direct
// issue_show.deps edges ({id, type}).
func (f *fixture) issue(id, title, state string, deps ...[2]string) {
	f.t.Helper()
	edges := make([]string, 0, len(deps))
	for _, d := range deps {
		edges = append(edges, fmt.Sprintf(`{"id":%q,"type":%q}`, d[0], d[1]))
	}
	f.put(store.Entity{Repo: primary, EntityType: "issue", EntityID: id, Facts: fmt.Sprintf(
		`{"issue_show":{"id":%q,"title":%q,"state":%q,"url":"https://example.com/issue/%s","deps":[%s]}}`,
		id, title, state, id, strings.Join(edges, ","),
	)})
}

func (f *fixture) thread(id, text string) {
	f.t.Helper()
	f.put(store.Entity{Repo: primary, EntityType: "thread", EntityID: id, Facts: fmt.Sprintf(
		`{"thread_show":{"id":%q,"text":%q,"permalink":"https://example.com/chat/%s"}}`, id, text, id,
	)})
}

// link records a derived row (origin derived:test, or the given origin).
func (f *fixture) link(repo, fromType, fromID, toType, toID, rel string, origin ...string) {
	f.t.Helper()
	o := "derived:test"
	if len(origin) > 0 {
		o = origin[0]
	}
	k := repo + "|" + fromType + "|" + fromID
	f.rows[k] = append(f.rows[k], store.XrefLink{
		Repo: repo, FromType: fromType, FromID: fromID, ToType: toType, ToID: toID,
		Relation: rel, Origin: o, FirstSeen: at, LastConfirmed: at,
	})
	if err := f.st.ReplaceDerivedXrefs(context.Background(), repo, fromType, fromID, f.rows[k]); err != nil {
		f.t.Fatal(err)
	}
}

// extLink records an external row by example-actor.
func (f *fixture) extLink(repo, fromType, fromID, toType, toID, rel string) {
	f.t.Helper()
	if err := f.st.AddExternalXref(context.Background(), store.XrefLink{
		Repo: repo, FromType: fromType, FromID: fromID, ToType: toType, ToID: toID,
		Relation: rel, Actor: "example-actor", FirstSeen: at, LastConfirmed: at, ActedAt: at,
	}); err != nil {
		f.t.Fatal(err)
	}
}

// source makes bead id a member of matter m through its source link.
func (f *fixture) source(beadID string, m int64) {
	f.t.Helper()
	f.link(primary, "issue", beadID, "matter", fmt.Sprint(m), "source", "derived:source-entity")
}

// matter writes a matter through the production transaction and returns its
// stored row. links are "<relation> <type>:<id>".
func (f *fixture) matter(id int64, title string, links ...string) store.Entity {
	f.t.Helper()
	facts := matter.Facts{Title: title, Status: matter.StatusOpen, CreatedAt: at, CreatedBy: "example-actor"}
	for _, l := range links {
		rel, tgt, _ := strings.Cut(l, " ")
		typ, tid, _ := strings.Cut(tgt, ":")
		facts.Links = append(facts.Links, matter.Link{Relation: matter.Relation(rel), Target: matter.Target{Type: typ, ID: tid}})
	}
	if err := facts.Validate(); err != nil {
		f.t.Fatal(err)
	}
	b, err := facts.MarshalJSON()
	if err != nil {
		f.t.Fatal(err)
	}
	f.st.SeedMatterForTest(f.t, primary, id, b, true, at, matter.LinkRows(facts)...)
	return f.get(id)
}

func (f *fixture) get(id int64) store.Entity {
	f.t.Helper()
	e, found, err := f.st.GetEntity(context.Background(), primary, "matter", fmt.Sprint(id))
	if err != nil || !found {
		f.t.Fatalf("get matter %d: found %v, err %v", id, found, err)
	}
	return e
}

func (f *fixture) build(e store.Entity, depth int) *deskapi.MatterView {
	f.t.Helper()
	v, err := Build(context.Background(), f.st, f.cfg, primary, e, depth)
	if err != nil {
		f.t.Fatalf("Build: %v", err)
	}
	return v
}

// refs lists "<type>:<id>" of members, with " <- <via>" for a reached one.
func refs(ms []deskapi.Member) []string {
	out := []string{}
	for _, m := range ms {
		s := m.Type + ":" + m.ID
		if m.Via != nil {
			s += " <- " + m.Via.From + " " + m.Via.Relation + " " + m.Via.Direction
		}
		out = append(out, s)
	}
	return out
}

func wantRefs(t *testing.T, what string, got []deskapi.Member, want ...string) {
	t.Helper()
	if want == nil {
		want = []string{}
	}
	if g := refs(got); !reflect.DeepEqual(g, want) {
		t.Errorf("%s:\n  got  %q\n  want %q", what, g, want)
	}
}

// TestBuildDirect: the direct members are exactly the includes targets plus
// the issues whose source link names the matter; a target the store does not
// hold is listed with known false and in not_stored with its refresh remedy.
// INV-MATTER-28, INV-MATTER-33.
func TestBuildDirect(t *testing.T) {
	f := newFixture(t)
	pr := f.pr(primary, 1, "Add retry to client", "open", "retry", "main")
	f.issue("ABC-9", "Client retry policy", "open")
	f.thread("C1/1.5", "503s from api\nmore")
	f.issue("bd-1", "Review the retry", "open")
	f.source("bd-1", 17)
	f.issue("bd-other", "Another matter's bead", "open")
	f.source("bd-other", 18)
	e := f.matter(17, "Retry flaky client calls", "includes pr:"+pr, "includes issue:ABC-9", "includes thread:C1/1.5", "includes issue:ABC-77")

	v := f.build(e, 1)
	wantRefs(t, "members", v.Members, "pr:"+pr, "issue:ABC-9", "issue:ABC-77", "issue:bd-1", "thread:C1/1.5")
	if v.Counts != (deskapi.Counts{Direct: 5, Reached: 0, Related: 0, NotStored: 1}) {
		t.Errorf("counts = %+v", v.Counts)
	}
	first := v.Members[0]
	if want := (deskapi.Member{Type: "pr", ID: pr, Title: "Add retry to client", State: "open", URL: "https://example.com/acme/api/pull/1", SnapshotAt: at, Known: true}); !reflect.DeepEqual(first, want) {
		t.Errorf("pr member = %+v, want %+v", first, want)
	}
	if th := v.Members[4]; th.Title != "503s from api" || th.URL != "https://example.com/chat/C1/1.5" || th.State != "" {
		t.Errorf("thread member = %+v", th)
	}
	if unk := v.Members[2]; unk.Known || unk.Title != "" || unk.SnapshotAt != "" {
		t.Errorf("unknown member = %+v, want known false and no snapshot", unk)
	}
	if want := []deskapi.NotStored{{Type: "issue", ID: "ABC-77", Remedy: "pg-desk issue refresh ABC-77"}}; !reflect.DeepEqual(v.NotStored, want) {
		t.Errorf("not_stored = %+v, want %+v", v.NotStored, want)
	}
	if v.Contract != deskapi.MatterContract || v.Verb != "show" || v.Version != e.Version || v.Changes != nil {
		t.Errorf("header = %q %q %d %v", v.Contract, v.Verb, v.Version, v.Changes)
	}
	if v.Matter.ID != 17 || v.Matter.Ref != "matter:17" || v.Matter.Title != "Retry flaky client calls" || v.Matter.CreatedBy != "example-actor" {
		t.Errorf("matter head = %+v", v.Matter)
	}
	if v.AsOf != at {
		t.Errorf("as_of = %q, want %q", v.AsOf, at)
	}
}

// TestBuildReachedRelations: each of work, jira, source, mentions and an
// external references link, in either direction, reaches one entity with its
// via; a derived references link and the other relations reach nothing.
// INV-MATTER-29, INV-MATTER-33.
func TestBuildReachedRelations(t *testing.T) {
	for _, rel := range []string{"work", "jira", "source", "mentions", "references"} {
		for _, dir := range []string{"out", "in"} {
			t.Run(rel+"/"+dir, func(t *testing.T) {
				f := newFixture(t)
				f.issue("ABC-9", "Client retry policy", "open")
				other := f.pr(primary, 2, "Other", "open", "b", "main")
				from, fromID, to, toID := "issue", "ABC-9", "pr", other
				if dir == "in" {
					from, fromID, to, toID = "pr", other, "issue", "ABC-9"
				}
				if rel == "references" {
					f.extLink(primary, from, fromID, to, toID, rel)
				} else {
					f.link(primary, from, fromID, to, toID, rel)
				}
				e := f.matter(17, "m", "includes issue:ABC-9")
				v := f.build(e, 1)
				wantRefs(t, "members", v.Members, "issue:ABC-9", "pr:"+other+" <- issue:ABC-9 "+rel+" "+dir)
				if v.Counts.Reached != 1 || v.Members[1].Title != "Other" || !v.Members[1].Known {
					t.Errorf("reached = %+v, counts %+v", v.Members[1], v.Counts)
				}
			})
		}
	}
	t.Run("not followed", func(t *testing.T) {
		f := newFixture(t)
		f.issue("ABC-9", "Client retry policy", "open")
		for i, rel := range []string{"references", "ci", "self", "related"} {
			f.link(primary, "issue", "ABC-9", "pr", prNum(primary, 10+i), rel)
		}
		e := f.matter(17, "m", "includes issue:ABC-9")
		wantRefs(t, "members", f.build(e, 1).Members, "issue:ABC-9")
	})
	t.Run("legacy references reads as jira", func(t *testing.T) {
		f := newFixture(t)
		f.issue("ABC-9", "Client retry policy", "open")
		other := f.pr(primary, 2, "Other", "open", "b", "main")
		f.st.ExecForTest(t, `INSERT INTO xref (repo, from_type, from_id, to_type, to_id, origin, relation, first_seen, last_confirmed)
			VALUES (?, 'pr', ?, 'issue', 'ABC-9', 'derived:legacy', 'references', ?, ?)`, primary, other, at, at)
		e := f.matter(17, "m", "includes issue:ABC-9")
		wantRefs(t, "members", f.build(e, 1).Members, "issue:ABC-9", "pr:"+other+" <- issue:ABC-9 jira in")
	})
}

// TestBuildRelatedItems: a stored depends_on, a PR stack dependency and a
// bead blocking dependency derived at read time, and a member's parent are
// related items, not members; an entity that is also a member (direct or
// reached) is listed only as a member. INV-MATTER-31.
func TestBuildRelatedItems(t *testing.T) {
	f := newFixture(t)
	member := f.pr(primary, 10, "Member", "open", "feat-b", "feat-a")
	stored := f.pr(primary, 11, "Stored dep", "open", "x", "main")
	f.extLink(primary, "pr", member, "pr", stored, "depends_on")
	stack := f.pr(primary, 12, "Stack base", "open", "feat-a", "main")
	alsoMember := f.pr(primary, 13, "Also a member", "open", "y", "main")
	f.extLink(primary, "pr", member, "pr", alsoMember, "depends_on")
	f.issue("bd-a", "Bead member", "open", [2]string{"bd-b", "blocks"}, [2]string{"bd-c", "blocks"}, [2]string{"bd-d", "related"})
	f.issue("bd-b", "Blocker", "open")
	f.issue("bd-c", "Blocker that is reached", "open")
	f.link(primary, "issue", "bd-c", "pr", member, "source")
	f.issue("bd-p", "Parent epic", "open")
	f.link(primary, "issue", "bd-a", "issue", "bd-p", "parent")
	e := f.matter(17, "m", "includes pr:"+member, "includes issue:bd-a", "includes pr:"+alsoMember)

	v := f.build(e, 1)
	wantRefs(t, "members", v.Members, "pr:"+member, "pr:"+alsoMember, "issue:bd-a", "issue:bd-c <- pr:"+member+" source in")
	wantRefs(
		t, "related items", v.RelatedItems,
		"pr:"+stored+" <- pr:"+member+" depends_on out",
		"pr:"+stack+" <- pr:"+member+" depends_on out",
		"issue:bd-b <- issue:bd-a blocks in",
		"issue:bd-p <- issue:bd-a parent out",
	)
	if v.Counts.Related != 4 || v.RelatedItems[0].Title != "Stored dep" || !v.RelatedItems[0].Known {
		t.Errorf("counts %+v, first related %+v", v.Counts, v.RelatedItems[0])
	}

	// At depth 0 nothing is reached, so the reached blocker is a related item.
	v = f.build(e, 0)
	wantRefs(
		t, "depth 0 related items", v.RelatedItems,
		"pr:"+stored+" <- pr:"+member+" depends_on out",
		"pr:"+stack+" <- pr:"+member+" depends_on out",
		"issue:bd-b <- issue:bd-a blocks in",
		"issue:bd-c <- issue:bd-a blocks in",
		"issue:bd-p <- issue:bd-a parent out",
	)
}

// TestBuildDepthZero: depth 0 lists the direct members only; a depth other
// than 0 or 1 is refused. INV-MATTER-27.
func TestBuildDepthZero(t *testing.T) {
	f := newFixture(t)
	f.issue("ABC-9", "Client retry policy", "open")
	other := f.pr(primary, 2, "Other", "open", "b", "main")
	f.link(primary, "pr", other, "issue", "ABC-9", "jira")
	e := f.matter(17, "m", "includes issue:ABC-9")
	v := f.build(e, 0)
	wantRefs(t, "members", v.Members, "issue:ABC-9")
	if v.Counts.Reached != 0 {
		t.Errorf("counts = %+v", v.Counts)
	}
	for _, d := range []int{-1, 2} {
		if _, err := Build(context.Background(), f.st, f.cfg, primary, e, d); err == nil {
			t.Errorf("Build depth %d: no error", d)
		}
	}
}

// TestBuildNoSecondHop: expansion starts only from direct members.
// INV-MATTER-29.
func TestBuildNoSecondHop(t *testing.T) {
	f := newFixture(t)
	f.issue("ABC-9", "Client retry policy", "open")
	hop1 := f.pr(primary, 2, "Hop one", "open", "b", "main")
	f.link(primary, "pr", hop1, "issue", "ABC-9", "jira")
	f.thread("T1", "mentions hop one")
	f.link(primary, "thread", "T1", "pr", hop1, "mentions")
	f.issue("bd-2", "Work of hop one", "open")
	f.link(primary, "issue", "bd-2", "pr", hop1, "work")
	e := f.matter(17, "m", "includes issue:ABC-9")
	wantRefs(t, "members", f.build(e, 1).Members, "issue:ABC-9", "pr:"+hop1+" <- issue:ABC-9 jira in")
}

// TestBuildHubCap: a direct member that reaches exactly the cap by one
// relation contributes them all; one more and it contributes none by that
// relation and is flagged truncated, while its other relations still count.
// INV-MATTER-30.
func TestBuildHubCap(t *testing.T) {
	for _, n := range []int{20, 21} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			f := newFixture(t)
			f.issue("ABC-9", "Epic", "open")
			for i := 1; i <= n; i++ {
				f.link(primary, "pr", prNum(primary, i), "issue", "ABC-9", "jira")
			}
			f.issue("bd-w", "Work item", "open")
			f.link(primary, "issue", "bd-w", "issue", "ABC-9", "work")
			e := f.matter(17, "m", "includes issue:ABC-9")
			v := f.build(e, 1)
			jira := 0
			for _, m := range v.Members {
				if m.Via != nil && m.Via.Relation == "jira" {
					jira++
				}
			}
			wantJira, wantTrunc := n, false
			if n > 20 {
				wantJira, wantTrunc = 0, true
			}
			if jira != wantJira || v.Members[0].Truncated != wantTrunc || v.Counts.Reached != wantJira+1 {
				t.Errorf("jira reached %d truncated %v counts %+v; want %d, %v", jira, v.Members[0].Truncated, v.Counts, wantJira, wantTrunc)
			}
			if last := v.Members[len(v.Members)-1]; last.ID != "bd-w" || last.Truncated {
				t.Errorf("work member = %+v, want bd-w reached and not truncated", last)
			}
		})
	}
	t.Run("configured cap", func(t *testing.T) {
		f := newFixture(t)
		limit := 2
		f.cfg.Matter.ReachCap = &limit
		f.issue("ABC-9", "Epic", "open")
		for i := 1; i <= 3; i++ {
			f.link(primary, "pr", prNum(primary, i), "issue", "ABC-9", "jira")
		}
		e := f.matter(17, "m", "includes issue:ABC-9")
		v := f.build(e, 1)
		wantRefs(t, "members", v.Members, "issue:ABC-9")
		if !v.Members[0].Truncated {
			t.Error("not truncated over a cap of 2")
		}
		if v0 := f.build(e, 0); v0.Members[0].Truncated {
			t.Error("truncated at depth 0, where nothing is expanded")
		}
	})
}

// TestBuildIncomingAcrossRepos: an incoming jira row lives under its source
// PR's repository, so the incoming lookup reads every configured repository.
// INV-MATTER-29.
func TestBuildIncomingAcrossRepos(t *testing.T) {
	f := newFixture(t)
	f.issue("ABC-9", "Client retry policy", "open")
	web := f.pr(second, 5, "Web retry", "open", "retry", "main")
	f.link(second, "pr", web, "issue", "ABC-9", "jira")
	e := f.matter(17, "m", "includes issue:ABC-9")
	v := f.build(e, 1)
	wantRefs(t, "members", v.Members, "issue:ABC-9", "pr:"+web+" <- issue:ABC-9 jira in")
	if m := v.Members[1]; !m.Known || m.Title != "Web retry" || m.URL != "https://example.com/acme/web/pull/5" {
		t.Errorf("cross-repo member = %+v, want it read from its own repository", m)
	}
}

// TestBuildMatterEndNotReached: a bead's source link back to the matter, and
// another matter that includes a member, never make a matter a member.
// INV-MATTER-29.
func TestBuildMatterEndNotReached(t *testing.T) {
	f := newFixture(t)
	f.issue("bd-1", "Bead", "open")
	f.source("bd-1", 17)
	f.issue("ABC-9", "Client retry policy", "open")
	e := f.matter(17, "m", "includes issue:ABC-9")
	f.matter(18, "other", "includes issue:ABC-9", "related matter:17")
	v := f.build(e, 1)
	wantRefs(t, "members", v.Members, "issue:ABC-9", "issue:bd-1")
	for _, m := range append(v.Members, v.RelatedItems...) {
		if m.Type == "matter" {
			t.Errorf("matter end listed: %+v", m)
		}
	}
}

// TestBuildMattersAround: the parent from the facts, the children from the
// rows, the related matters from either side, none expanded.
// INV-MATTER-32, INV-MATTER-13, INV-MATTER-14.
func TestBuildMattersAround(t *testing.T) {
	f := newFixture(t)
	f.matter(4, "API reliability")
	f.matter(9, "Low side", "related matter:17")
	f.matter(17, "Retry flaky client calls", "parent matter:4", "related matter:30", "includes issue:ABC-9")
	f.matter(21, "Retry config flag", "parent matter:17", "includes pr:"+prNum(primary, 99))
	f.matter(30, "High side")
	f.issue("ABC-9", "Client retry policy", "open")
	v := f.build(f.get(17), 1)
	if v.Parent == nil || v.Parent.ID != 4 || v.Parent.Ref != "matter:4" || v.Parent.Title != "API reliability" || v.Parent.Status != "open" || v.Parent.Tags == nil {
		t.Errorf("parent = %+v", v.Parent)
	}
	ids := func(rs []deskapi.MatterAround) []int64 {
		out := []int64{}
		for _, r := range rs {
			out = append(out, r.ID)
		}
		return out
	}
	if got := ids(v.Children); !reflect.DeepEqual(got, []int64{21}) {
		t.Errorf("children = %v", got)
	}
	if got := ids(v.Related); !reflect.DeepEqual(got, []int64{9, 30}) {
		t.Errorf("related = %v", got)
	}
	wantRefs(t, "members", v.Members, "issue:ABC-9")

	// The other side of a related link sees it too, and the child's parent.
	v9 := f.build(f.get(9), 1)
	if got := ids(v9.Related); !reflect.DeepEqual(got, []int64{17}) {
		t.Errorf("matter 9 related = %v", got)
	}
	if v21 := f.build(f.get(21), 1); v21.Parent == nil || v21.Parent.ID != 17 {
		t.Errorf("matter 21 parent = %+v", v21.Parent)
	}
	if v4 := f.build(f.get(4), 1); v4.Parent != nil || !reflect.DeepEqual(ids(v4.Children), []int64{17}) {
		t.Errorf("matter 4 parent %+v children %v", v4.Parent, ids(v4.Children))
	}
}

// TestBuildOrder: direct first, then pr, issue, thread, then id; via is the
// first by relation order, then by the direct member's id. INV-MATTER-33.
func TestBuildOrder(t *testing.T) {
	f := newFixture(t)
	f.thread("T2", "t")
	f.issue("ABC-2", "two", "open")
	f.issue("ABC-1", "one", "open")
	pr := f.pr(primary, 1, "pr", "open", "a", "main")
	// X is reached by jira from ABC-1 and by work from the PR: work wins.
	f.issue("bd-x", "x", "open")
	f.link(primary, "issue", "bd-x", "issue", "ABC-1", "jira")
	f.link(primary, "issue", "bd-x", "pr", pr, "work")
	// Y is reached by jira from ABC-2 and ABC-1: the lower id wins.
	y := f.pr(primary, 7, "y", "open", "y", "main")
	f.link(primary, "pr", y, "issue", "ABC-2", "jira")
	f.link(primary, "pr", y, "issue", "ABC-1", "jira")
	// Z, a thread, is reached by mentions from the PR.
	f.thread("T1", "z")
	f.link(primary, "thread", "T1", "pr", pr, "mentions")
	e := f.matter(17, "m", "includes thread:T2", "includes issue:ABC-2", "includes issue:ABC-1", "includes pr:"+pr)
	wantRefs(
		t, "members", f.build(e, 1).Members,
		"pr:"+pr, "issue:ABC-1", "issue:ABC-2", "thread:T2",
		"pr:"+y+" <- issue:ABC-1 jira in",
		"issue:bd-x <- pr:"+pr+" work in",
		"thread:T1 <- pr:"+pr+" mentions in",
	)
}

// TestBuildCycleEnds: members linking each other, and reached entities
// linking each other and back, give a finite read in which no direct member is
// also reached. INV-MATTER-29.
func TestBuildCycleEnds(t *testing.T) {
	f := newFixture(t)
	a := f.pr(primary, 1, "a", "open", "a", "main")
	f.issue("ABC-1", "one", "open")
	f.link(primary, "pr", a, "issue", "ABC-1", "jira")
	f.link(primary, "issue", "ABC-1", "pr", a, "work")
	b := f.pr(primary, 2, "b", "open", "b", "main")
	f.link(primary, "pr", b, "issue", "ABC-1", "jira")
	f.link(primary, "issue", "ABC-1", "pr", b, "work")
	f.thread("T1", "loops")
	f.link(primary, "thread", "T1", "pr", b, "mentions")
	f.link(primary, "thread", "T1", "pr", a, "mentions")
	e := f.matter(17, "m", "includes pr:"+a, "includes issue:ABC-1")
	wantRefs(
		t, "members", f.build(e, 1).Members,
		"pr:"+a, "issue:ABC-1",
		"pr:"+b+" <- issue:ABC-1 work out",
		"thread:T1 <- pr:"+a+" mentions in",
	)
}

// TestBuildReadsFacts: with the derived:matter rows deleted by hand, the
// direct members still come from the facts. INV-MATTER-27, INV-MATTER-12.
func TestBuildReadsFacts(t *testing.T) {
	f := newFixture(t)
	f.issue("ABC-9", "Client retry policy", "open")
	e := f.matter(17, "m", "includes issue:ABC-9", "includes issue:ABC-10")
	f.st.ExecForTest(t, `DELETE FROM xref WHERE origin = 'derived:matter'`)
	wantRefs(t, "members", f.build(e, 1).Members, "issue:ABC-9", "issue:ABC-10")

	// A derived:matter row the facts do not hold stays out of the read too.
	f.link(primary, "matter", "17", "issue", "ABC-77", "includes", "derived:matter")
	wantRefs(t, "members with an extra row", f.build(e, 1).Members, "issue:ABC-9", "issue:ABC-10")
}

// TestBuildChildrenComeFromRows: a matter's children are read from the
// derived rows, not found by scanning every matter's facts: with the child's
// parent row deleted the parent's read no longer lists it, and the child's
// own read still names its parent from its facts. INV-MATTER-13.
func TestBuildChildrenComeFromRows(t *testing.T) {
	f := newFixture(t)
	f.matter(17, "Parent")
	f.matter(21, "Child", "parent matter:17")
	if got := len(f.build(f.get(17), 1).Children); got != 1 {
		t.Fatalf("children before tampering = %d, want 1", got)
	}
	f.st.ExecForTest(t, `DELETE FROM xref WHERE from_type = 'matter' AND from_id = '21'`)
	if got := f.build(f.get(17), 1).Children; len(got) != 0 {
		t.Errorf("children with the child's row deleted = %v, want none (read from the rows)", got)
	}
	if v := f.build(f.get(21), 1); v.Parent == nil || v.Parent.ID != 17 {
		t.Errorf("the child's own read lost its parent: %+v", v.Parent)
	}
}

// TestBuildChildStatusIsItsOwn: the read shows each child's own status, also
// when the child is closed. INV-MATTER-38.
func TestBuildChildStatusIsItsOwn(t *testing.T) {
	f := newFixture(t)
	f.matter(17, "Parent")
	f.matter(21, "Open child", "parent matter:17")
	closed := matter.Facts{
		Title: "Closed child", Status: matter.StatusClosed, CreatedAt: at, CreatedBy: "example-actor", ClosedAt: at, ClosedBy: "example-actor",
		Links: []matter.Link{{Relation: matter.RelParent, Target: matter.Target{Type: matter.EntityType, ID: "17"}}},
	}
	b, err := closed.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	f.st.SeedMatterForTest(t, primary, 22, b, false, at, matter.LinkRows(closed)...)
	got := map[int64]string{}
	for _, c := range f.build(f.get(17), 1).Children {
		got[c.ID] = c.Status
	}
	if got[21] != "open" || got[22] != "closed" {
		t.Errorf("children statuses = %v, want 21 open and 22 closed", got)
	}
}

// TestBuildReadOnly: the read runs on a store opened read-only, so it writes
// nothing. INV-MATTER-27.
func TestBuildReadOnly(t *testing.T) {
	f := newFixture(t)
	pr := f.pr(primary, 10, "Member", "open", "feat-b", "feat-a")
	f.pr(primary, 12, "Stack base", "open", "feat-a", "main")
	f.issue("bd-a", "Bead", "open", [2]string{"bd-b", "blocks"})
	e := f.matter(17, "m", "includes pr:"+pr, "includes issue:bd-a", "includes thread:T9")
	ro, err := store.OpenReadOnly(f.st.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ro.Close() }()
	v, err := Build(context.Background(), ro, f.cfg, primary, e, 1)
	if err != nil {
		t.Fatalf("Build on a read-only store: %v", err)
	}
	if len(v.Members) != 3 || len(v.RelatedItems) != 2 {
		t.Errorf("members %v related %v", refs(v.Members), refs(v.RelatedItems))
	}
}

// TestMembersOf: the membership answer is the read's direct and reached
// members at depth 1. INV-MATTER-35 (list --member counts both).
func TestMembersOf(t *testing.T) {
	f := newFixture(t)
	f.issue("ABC-9", "Client retry policy", "open")
	other := f.pr(primary, 2, "Other", "open", "b", "main")
	f.link(primary, "pr", other, "issue", "ABC-9", "jira")
	f.issue("bd-1", "Bead", "open")
	f.source("bd-1", 17)
	e := f.matter(17, "m", "includes issue:ABC-9")
	direct, reached, err := MembersOf(context.Background(), f.st, f.cfg, primary, e)
	if err != nil {
		t.Fatal(err)
	}
	wantRefs(t, "direct", direct, "issue:ABC-9", "issue:bd-1")
	wantRefs(t, "reached", reached, "pr:"+other+" <- issue:ABC-9 jira in")
	v := f.build(e, 1)
	if !reflect.DeepEqual(append(append([]deskapi.Member{}, direct...), reached...), v.Members) {
		t.Errorf("MembersOf disagrees with Build:\n %v\n %v", refs(append(direct, reached...)), refs(v.Members))
	}
}

// TestBuildRefusesNonMatter: Build takes a matter row only.
func TestBuildRefusesNonMatter(t *testing.T) {
	f := newFixture(t)
	f.issue("ABC-9", "x", "open")
	e, _, _ := f.st.GetEntity(context.Background(), primary, "issue", "ABC-9")
	if _, err := Build(context.Background(), f.st, f.cfg, primary, e, 1); err == nil {
		t.Error("Build accepted an issue row")
	}
}

// TestBuildNaturalIDOrder: members and the via tie-break compare ids in
// natural order, digit runs as numbers: acme/api#9 before acme/api#10 and
// ABC-9 before ABC-77. INV-MATTER-33.
func TestBuildNaturalIDOrder(t *testing.T) {
	f := newFixture(t)
	p10 := f.pr(primary, 10, "ten", "open", "t", "main")
	p9 := f.pr(primary, 9, "nine", "open", "n", "main")
	f.issue("ABC-77", "seventy-seven", "open")
	f.issue("ABC-9", "nine", "open")
	// X is reached by jira from both issues: the lower id in natural order
	// (ABC-9) names the via.
	x := f.pr(primary, 100, "x", "open", "x", "main")
	f.link(primary, "pr", x, "issue", "ABC-77", "jira")
	f.link(primary, "pr", x, "issue", "ABC-9", "jira")
	e := f.matter(17, "m", "includes issue:ABC-77", "includes pr:"+p10, "includes issue:ABC-9", "includes pr:"+p9)
	wantRefs(
		t, "members", f.build(e, 1).Members,
		"pr:"+p9, "pr:"+p10, "issue:ABC-9", "issue:ABC-77",
		"pr:"+x+" <- issue:ABC-9 jira in",
	)
}

func TestNaturalLess(t *testing.T) {
	for _, c := range []struct {
		a, b string
		less bool
	}{
		{"acme/api#9", "acme/api#10", true},
		{"acme/api#10", "acme/api#9", false},
		{"ABC-9", "ABC-77", true},
		{"ABC-77", "ABC-9", false},
		{"ABC-9", "ABC-9", false},
		{"ABC-09", "ABC-9", false},
		{"ABC-9", "ABC-09", true},
		{"ABC-9", "bd-1", true},
		{"a", "ab", true},
		{"a2b", "a10a", true},
		{"C1/1.5", "C1/1.10", true},
		{"x99999999999999999999", "x100000000000000000000", true},
	} {
		if got := naturalLess(c.a, c.b); got != c.less {
			t.Errorf("naturalLess(%q, %q) = %v, want %v", c.a, c.b, got, c.less)
		}
	}
}

// TestMembersOfDoesNotAlias: the direct list does not share its backing
// array with the reached list, so appending to it leaves reached intact.
func TestMembersOfDoesNotAlias(t *testing.T) {
	f := newFixture(t)
	f.issue("ABC-9", "Client retry policy", "open")
	other := f.pr(primary, 2, "Other", "open", "b", "main")
	f.link(primary, "pr", other, "issue", "ABC-9", "jira")
	e := f.matter(17, "m", "includes issue:ABC-9")
	direct, reached, err := MembersOf(context.Background(), f.st, f.cfg, primary, e)
	if err != nil {
		t.Fatal(err)
	}
	_ = append(direct, deskapi.Member{Type: "issue", ID: "appended"})
	wantRefs(t, "reached", reached, "pr:"+other+" <- issue:ABC-9 jira in")
}

// TestDirectCount: the direct member count is the includes targets plus the
// source members, each once, as Build counts them. INV-MATTER-28,
// INV-MATTER-35.
func TestDirectCount(t *testing.T) {
	f := newFixture(t)
	f.issue("ABC-9", "Client retry policy", "open")
	other := f.pr(primary, 2, "Other", "open", "b", "main")
	f.link(primary, "pr", other, "issue", "ABC-9", "jira")
	f.source("bd-1", 17)
	f.source("ABC-9", 17)
	e := f.matter(17, "m", "includes issue:ABC-9", "includes pr:"+prNum(primary, 5))
	n, err := DirectCount(context.Background(), f.st, f.cfg, primary, e)
	if err != nil {
		t.Fatal(err)
	}
	if v := f.build(e, 1); n != 3 || v.Counts.Direct != n {
		t.Errorf("DirectCount = %d, Build counts %+v; want 3", n, v.Counts)
	}
}
