package attention

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/interpret"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// noFullFactsReader wraps a real store and fails the test on any read of an
// entity's full facts: attention must read the narrow projection and the
// stored CI state (INV-ATTNEVAL-7).
type noFullFactsReader struct {
	Reader
	t *testing.T
}

func (r noFullFactsReader) ListEntities(context.Context) ([]store.Entity, error) {
	r.t.Helper()
	r.t.Fatal("attention read every entity's full facts through ListEntities")
	return nil, nil
}

func (r noFullFactsReader) GetEntity(_ context.Context, _, typ, id string) (store.Entity, bool, error) {
	r.t.Helper()
	r.t.Fatalf("attention read the full facts of %s:%s through GetEntity", typ, id)
	return store.Entity{}, false, nil
}

// getEntityCounter wraps a real store and records every GetEntity; a non-nil
// err makes each GetEntity fail.
type getEntityCounter struct {
	Reader
	err   error
	calls []string
}

func (r *getEntityCounter) GetEntity(ctx context.Context, repo, typ, id string) (store.Entity, bool, error) {
	r.calls = append(r.calls, Ref(typ, id))
	if r.err != nil {
		return store.Entity{}, false, r.err
	}
	return r.Reader.GetEntity(ctx, repo, typ, id)
}

// fullFactsReader serves the same store as the old full-facts path did: its
// narrow read returns the full facts, and its interpretation rows carry no CI
// state, so every own, open, non-draft PR takes the fallback read.
type fullFactsReader struct {
	Reader
	st *store.Store
}

func (r fullFactsReader) ListEntitiesForFocus(ctx context.Context) ([]store.Entity, error) {
	return r.st.ListEntities(ctx)
}

func (r fullFactsReader) ListInterpretations(ctx context.Context) ([]store.Interpretation, error) {
	rows, err := r.st.ListInterpretations(ctx)
	for i := range rows {
		rows[i].CIState = ""
	}
	return rows, err
}

// withStoredCI sets the CI state the interpretation path stores for p's facts
// (Interpret and DerivePRAttentionFacts agree on it).
func withStoredCI(t *testing.T, p prSpec) prSpec {
	t.Helper()
	f, err := interpret.DerivePRAttentionFacts(p.facts(), baseConfig())
	if err != nil {
		t.Fatal(err)
	}
	p.storedCI = f.CIState
	return p
}

// issueJSON is a stored issue payload: in progress since entered, last updated
// by the operator at operator, assigned and due as given.
func issueJSON(state, entered, operator, due string) string {
	return fmt.Sprintf(`{"issue_show":{"id":"K","state":%q,"assignee":"Someone","status_changed_at":%q,"operator_updated_at":%q,"due_date":%q}}`, state, entered, operator, due)
}

func annotateKV(t *testing.T, st *store.Store, typ, id, key, value string) {
	t.Helper()
	if err := st.SetAnnotation(context.Background(), store.KVAnnotation{Repo: testRepo, EntityType: typ, EntityID: id, Key: key, Value: value, Origin: "test", SetBy: "test", SetAt: "2026-10-06T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
}

func survivedKinds(tr Trace) []string {
	var out []string
	for _, c := range tr.Survived {
		out = append(out, c.Kind)
	}
	sort.Strings(out)
	return out
}

func TestEvaluate_ReadsNoFullFacts(t *testing.T) {
	st := store.OpenNewSchemaForTest(t)
	put(t, st, prSpec{number: 1, ownership: "mine", panel: interpret.PanelMineAwaitingTeam, ci: "failure", storedCI: "failure"})
	put(t, st, prSpec{number: 2, ownership: "mine", panel: interpret.PanelMineAwaitingTeam, ci: "success", storedCI: "success"})
	// A stacked pair of team PRs (#4 targets #3's branch): grouped by the stack
	// from the projected branch and base.
	put(t, st, withStoredCI(t, prSpec{number: 3, ownership: "team", panel: interpret.PanelTeamAwaitingMe, branch: "feat-a", base: "main"}))
	put(t, st, withStoredCI(t, prSpec{number: 4, ownership: "team", panel: interpret.PanelTeamAwaitingMe, branch: "feat-b", base: "feat-a"}))
	putIssue(t, st, "K-1", issueJSON("In Progress", ago(20*day), ago(20*day), "2026-10-03"))

	res := evaluate(t, noFullFactsReader{Reader: st, t: t}, baseConfig())

	if it := mustItem(t, res, 1); it.Rule != KindOwnCIFailing {
		t.Errorf("PR 1 item = %+v, want %s from the stored failure state", it, KindOwnCIFailing)
	}
	if _, ok := itemFor(res, 2); ok {
		t.Errorf("PR 2 listed, want nothing: its stored CI state is success")
	}
	if got := res.Traces[Ref("pr", pid(2))].NotRaised[KindOwnCIFailing]; got != "ci rollup state is success" {
		t.Errorf("PR 2 not-raised reason = %q, want the stored state named", got)
	}
	for _, n := range []int{3, 4} {
		if it := mustItem(t, res, n); it.Rule != KindReviewRequested || it.Group != "pr:"+pid(3) {
			t.Errorf("PR %d item = %+v, want %s in the stack group pr:%s", n, it, KindReviewRequested, pid(3))
		}
	}
	it, ok := issueItem(res, "K-1")
	if !ok || it.Rule != KindIssueOverdue {
		t.Fatalf("K-1 item = %+v (listed %v), want %s", it, ok, KindIssueOverdue)
	}
	if got, want := survivedKinds(res.Traces[Ref("issue", "K-1")]), []string{KindIssueOverdue, KindIssueStaleInProgress}; !reflect.DeepEqual(got, want) {
		t.Errorf("K-1 raised %v, want %v", got, want)
	}
}

func TestEvaluate_FallsBackForMissingCIState(t *testing.T) {
	seed := func(t *testing.T) *store.Store {
		t.Helper()
		st := store.OpenNewSchemaForTest(t)
		// Own, open, non-draft, failing CI, no stored CI state: the one fallback.
		put(t, st, prSpec{number: 1, ownership: "mine", panel: interpret.PanelMineAwaitingTeam, ci: "failure"})
		// None of these may read full facts: closed, draft, not own, degraded.
		put(t, st, prSpec{number: 2, ownership: "mine", panel: interpret.PanelMineAwaitingTeam, ci: "failure", state: "closed"})
		put(t, st, prSpec{number: 3, ownership: "mine", panel: interpret.PanelMineAwaitingTeam, ci: "failure", draft: true})
		put(t, st, prSpec{number: 4, ownership: "team", panel: interpret.PanelTeamAwaitingMe, ci: "failure"})
		put(t, st, prSpec{number: 5, ownership: "mine", panel: interpret.PanelMineAwaitingTeam, ci: "failure", degraded: true})
		// Own, open, with a stored state: read from the row.
		put(t, st, prSpec{number: 6, ownership: "mine", panel: interpret.PanelMineAwaitingTeam, ci: "failure", storedCI: "failure"})
		return st
	}

	t.Run("one full-facts read, for the own open non-draft PR only", func(t *testing.T) {
		r := &getEntityCounter{Reader: seed(t)}
		res := evaluate(t, r, baseConfig())
		if it := mustItem(t, res, 1); it.Rule != KindOwnCIFailing {
			t.Errorf("PR 1 item = %+v, want %s from its full facts", it, KindOwnCIFailing)
		}
		if it := mustItem(t, res, 6); it.Rule != KindOwnCIFailing {
			t.Errorf("PR 6 item = %+v, want %s from the stored state", it, KindOwnCIFailing)
		}
		if want := []string{Ref("pr", pid(1))}; !slices.Equal(r.calls, want) {
			t.Errorf("GetEntity calls = %v, want exactly %v", r.calls, want)
		}
		for n, want := range map[int]string{2: "pr is not open", 3: "pr is a draft", 5: "interpretation degraded"} {
			if got := res.Traces[Ref("pr", pid(n))].NotRaised[KindOwnCIFailing]; got != want {
				t.Errorf("PR %d not-raised reason = %q, want %q", n, got, want)
			}
		}
	})

	t.Run("a failing fallback read is an error, never an all-clear", func(t *testing.T) {
		boom := errors.New("entity read failed")
		r := &getEntityCounter{Reader: seed(t), err: boom}
		res, err := Evaluate(context.Background(), Inputs{Store: r, Repo: testRepo, Config: baseConfig(), Clock: testClock()})
		if !errors.Is(err, boom) {
			t.Fatalf("Evaluate = %+v, %v; want the read error (INV-ATTNEVAL-6)", res.Items, err)
		}
	})

	t.Run("a PR whose full facts are gone raises nothing", func(t *testing.T) {
		st := store.OpenNewSchemaForTest(t)
		put(t, st, prSpec{number: 1, ownership: "mine", panel: interpret.PanelMineAwaitingTeam, ci: "failure"})
		r := goneReader{Reader: st}
		res := evaluate(t, r, baseConfig())
		if got := res.Traces[Ref("pr", pid(1))].NotRaised[KindOwnCIFailing]; got != "stored facts unavailable" {
			t.Errorf("not-raised reason = %q, want stored facts unavailable", got)
		}
	})
}

// goneReader reports every entity as missing on GetEntity, as a row deleted
// between the list read and the fallback read.
type goneReader struct{ Reader }

func (goneReader) GetEntity(context.Context, string, string, string) (store.Entity, bool, error) {
	return store.Entity{}, false, nil
}

func TestEvaluate_NarrowMatchesFull(t *testing.T) {
	st := store.OpenNewSchemaForTest(t)
	stored := func(p prSpec) { put(t, st, withStoredCI(t, p)) }

	// Own PRs: failing, green with a conflict, draft, closed.
	stored(prSpec{number: 1, ownership: "mine", panel: interpret.PanelMineAwaitingMe, ci: "failure"})
	stored(prSpec{number: 2, ownership: "mine", panel: interpret.PanelMineAwaitingMe, ci: "success", conflict: true})
	stored(prSpec{number: 3, ownership: "mine", panel: interpret.PanelMineAwaitingMe, ci: "failure", draft: true})
	stored(prSpec{number: 4, ownership: "mine", panel: interpret.PanelMineAwaitingTeam, ci: "failure", state: "closed"})
	stored(prSpec{number: 5, ownership: "mine", panel: interpret.PanelMineAwaitingTeam, ci: "pending"})
	// Team PRs.
	stored(prSpec{number: 6, ownership: "team", panel: interpret.PanelTeamAwaitingMe})
	stored(prSpec{number: 7, ownership: "team", panel: interpret.PanelTeamAwaitingTeam, ci: "failure"})
	// A stack of own failing PRs whose base PR is open: #9 is dependency-suppressed.
	stored(stackPR(8, "feat-a", "main", "open"))
	stored(stackPR(9, "feat-b", "feat-a", "open"))
	// A Jira-linked group.
	stored(prSpec{number: 10, ownership: "team", panel: interpret.PanelTeamAwaitingMe})
	stored(prSpec{number: 11, ownership: "mine", panel: interpret.PanelMineAwaitingTeam, ci: "failure"})
	link(t, st, "pr", pid(10), "issue", "ABC-9", "jira")
	link(t, st, "pr", pid(11), "issue", "ABC-9", "jira")
	// Hidden and WIP annotations.
	stored(prSpec{number: 12, ownership: "team", panel: interpret.PanelTeamAwaitingMe})
	annotateKV(t, st, "pr", pid(12), store.AnnotationHidden, `{"value":true,"reason":null}`)
	stored(prSpec{number: 13, ownership: "mine", panel: interpret.PanelMineAwaitingMe, ci: "failure", conflict: true})
	annotateKV(t, st, "pr", pid(13), store.AnnotationWIP, "true")
	// An own failing PR whose row predates the stored CI state.
	put(t, st, prSpec{number: 14, ownership: "mine", panel: interpret.PanelMineAwaitingTeam, ci: "failure"})
	// Issues: due soon, in progress and stale, done and overdue, and one with
	// no usable facts.
	putIssue(t, st, "K-1", issueJSON("To Do", "", "", "2026-10-07"))
	putIssue(t, st, "K-2", issueJSON("In Progress", ago(20*day), ago(10*day), ""))
	putIssue(t, st, "K-3", issueJSON("Done", ago(20*day), ago(20*day), "2026-09-01"))
	putIssue(t, st, "K-4", `{}`)

	narrow := evaluate(t, st, baseConfig())
	full := evaluate(t, fullFactsReader{Reader: st, st: st}, baseConfig())

	if !reflect.DeepEqual(narrow.Items, full.Items) {
		t.Errorf("items differ:\nnarrow %+v\nfull   %+v", narrow.Items, full.Items)
	}
	if !reflect.DeepEqual(narrow.Groups, full.Groups) {
		t.Errorf("groups differ:\nnarrow %+v\nfull   %+v", narrow.Groups, full.Groups)
	}
	if len(narrow.Traces) != len(full.Traces) {
		t.Errorf("trace count: narrow %d, full %d", len(narrow.Traces), len(full.Traces))
	}
	for ref, tr := range narrow.Traces {
		if !reflect.DeepEqual(tr, full.Traces[ref]) {
			t.Errorf("trace %s differs:\nnarrow %+v\nfull   %+v", ref, tr, full.Traces[ref])
		}
	}

	// The mix exercises what it claims to.
	assertBlockedBy(t, narrow, 9)
	for n, by := range map[int]string{12: "hidden", 13: "wip"} {
		if tr := narrow.Traces[Ref("pr", pid(n))]; len(tr.Dropped) == 0 || tr.Dropped[0].By != by {
			t.Errorf("PR %d dropped = %+v, want by %s", n, tr.Dropped, by)
		}
	}
	for _, n := range []int{1, 8, 11, 14} {
		if it := mustItem(t, narrow, n); it.Rule != KindOwnCIFailing {
			t.Errorf("PR %d item = %+v, want %s", n, it, KindOwnCIFailing)
		}
	}
	if it := mustItem(t, narrow, 10); it.Group != "issue:ABC-9" {
		t.Errorf("PR 10 group = %q, want the Jira group issue:ABC-9", it.Group)
	}
	for id, kind := range map[string]string{"K-1": KindIssueDueSoon, "K-2": KindIssueStaleInProgress} {
		if it, ok := issueItem(narrow, id); !ok || it.Rule != kind {
			t.Errorf("%s item = %+v (listed %v), want %s", id, it, ok, kind)
		}
	}
	for _, id := range []string{"K-3", "K-4"} {
		if it, ok := issueItem(narrow, id); ok {
			t.Errorf("%s listed %+v, want nothing", id, it)
		}
	}
}
