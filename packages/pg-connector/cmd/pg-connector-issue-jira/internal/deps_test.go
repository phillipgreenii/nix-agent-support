package internal

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/issue"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// depsRunner is a fake pjira over a map key -> `pjira issue` JSON, recording
// every call. link-create and link-delete succeed unless failLink is set;
// link-types answers linkTypes (Jira's default link types unless a test sets
// its own).
type depsRunner struct {
	fakeRunner
	issues    map[string]string
	failLink  bool
	linkTypes string
}

// defaultLinkTypesJSON is a `pjira link-types` answer listing Jira's default
// issue link types.
const defaultLinkTypesJSON = `{"items":[` +
	`{"id":"1","name":"Blocks","inward":"is blocked by","outward":"blocks"},` +
	`{"id":"2","name":"Cloners","inward":"is cloned by","outward":"clones"},` +
	`{"id":"3","name":"Duplicate","inward":"is duplicated by","outward":"duplicates"},` +
	`{"id":"4","name":"Relates","inward":"relates to","outward":"relates to"}]}`

func newDepsRunner(issues map[string]string) *depsRunner {
	r := &depsRunner{issues: issues, linkTypes: defaultLinkTypesJSON}
	r.handle = func(args []string) (string, error) {
		switch args[0] {
		case "link-types":
			return r.linkTypes, nil
		case "issue":
			key := args[len(args)-1]
			out, ok := r.issues[key]
			if !ok {
				return "", errors.New("pjira issue -- " + key + ": exit status 1: pjira: issue " + key + " not found")
			}
			return out, nil
		case "link-create", "link-delete":
			if r.failLink {
				return "", errors.New("pjira " + args[0] + ": exit status 1: pjira: link failed")
			}
			return "{}", nil
		}
		return "", errors.New("unexpected pjira call: " + strings.Join(args, " "))
	}
	return r
}

// issueJSON is a `pjira issue` answer for key carrying the given raw links.
func issueJSON(key, links string) string {
	out := `{"key":"` + key + `","summary":"s","status":"To Do"`
	if links != "" {
		out += `,"links":[` + links + `]`
	}
	return out + `}`
}

func link(id, typ, dir, key string) string {
	return `{"id":"` + id + `","type":"` + typ + `","direction":"` + dir + `","key":"` + key + `"}`
}

func (r *depsRunner) writes() [][]string {
	var w [][]string
	for _, c := range r.calls {
		if c[0] != "issue" && c[0] != "link-types" {
			w = append(w, c)
		}
	}
	return w
}

func TestDependencyTypes_AreTheInstanceLinkTypesWithBlocksFirst(t *testing.T) {
	r := newDepsRunner(nil)
	got, err := New(r).DependencyTypes(context.Background())
	if err != nil {
		t.Fatalf("DependencyTypes: %v", err)
	}
	want := []string{"blocks", "Cloners", "Duplicate", "Relates"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("types = %v, want %v", got, want)
	}
	if !reflect.DeepEqual(r.calls, [][]string{{"link-types"}}) {
		t.Fatalf("calls = %v, want one pjira link-types", r.calls)
	}
}

func TestShow_DepsAreTheEdgesTheIssueDependsOn(t *testing.T) {
	r := newDepsRunner(map[string]string{"A-1": issueJSON("A-1",
		link("1", "Blocks", "inward", "A-3")+","+ // A-1 is blocked by A-3: depends on A-3
			link("2", "Blocks", "outward", "A-4")+","+ // A-1 blocks A-4: A-4 depends on A-1
			link("3", "Relates", "outward", "A-2")+","+
			link("4", "Custom Type", "outward", "A-5")+","+
			link("5", "Cloners", "inward", "A-6"))}) // A-6 depends on A-1
	got, err := New(r).Show(context.Background(), "A-1")
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	want := []schema.IssueDependency{{ID: "A-2", Type: "Relates"}, {ID: "A-3", Type: "blocks"}, {ID: "A-5", Type: "Custom Type"}}
	if !reflect.DeepEqual(got.Deps, want) {
		t.Fatalf("deps = %+v, want %+v", got.Deps, want)
	}
}

func TestShow_DepsListTheParentAsAParentChildEdge(t *testing.T) {
	r := newDepsRunner(map[string]string{
		"A-1": `{"key":"A-1","summary":"s","status":"To Do","parent":"A-9","links":[` +
			link("1", "Relates", "outward", "A-2") + `]}`,
		"A-2": issueJSON("A-2", ""),
	})
	got, err := New(r).Show(context.Background(), "A-1")
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	want := []schema.IssueDependency{{ID: "A-2", Type: "Relates"}, {ID: "A-9", Type: "parent-child"}}
	if !reflect.DeepEqual(got.Deps, want) {
		t.Fatalf("deps = %+v, want %+v", got.Deps, want)
	}
	if got.Parent != "A-9" {
		t.Fatalf("parent = %q, want it kept as its own field", got.Parent)
	}
	// The recursive deps walk follows issue links only, never the parent.
	res, err := New(r).Deps(context.Background(), "A-1", issue.DepsQuery{})
	if err != nil {
		t.Fatalf("Deps: %v", err)
	}
	for _, e := range res.Edges {
		if e.Type == "parent-child" {
			t.Fatalf("the deps walk must not carry the parent edge: %+v", res.Edges)
		}
	}
}

func TestAddDependency_WritesTheLinkInTheDirectionOfTheType(t *testing.T) {
	for _, tc := range []struct {
		depType string
		want    []string
	}{
		{"blocks", []string{"link-create", "A-1", "Blocks", "inward", "A-2"}},
		{"Relates", []string{"link-create", "A-1", "Relates", "outward", "A-2"}},
		{"Duplicate", []string{"link-create", "A-1", "Duplicate", "outward", "A-2"}},
	} {
		t.Run(tc.depType, func(t *testing.T) {
			r := newDepsRunner(map[string]string{"A-1": issueJSON("A-1", ""), "A-2": issueJSON("A-2", "")})
			changed, err := New(r).AddDependency(context.Background(), "A-1", "A-2", tc.depType)
			if err != nil || !changed {
				t.Fatalf("AddDependency = %v, %v; want changed", changed, err)
			}
			if w := r.writes(); !reflect.DeepEqual(w, [][]string{tc.want}) {
				t.Fatalf("writes = %v, want %v", w, tc.want)
			}
		})
	}
}

func TestAddDependency_IsIdempotentAndTypeSpecific(t *testing.T) {
	r := newDepsRunner(map[string]string{
		"A-1": issueJSON("A-1", link("9", "Blocks", "inward", "A-2")),
		"A-2": issueJSON("A-2", ""),
	})
	b := New(r)
	changed, err := b.AddDependency(context.Background(), "A-1", "A-2", "blocks")
	if err != nil || changed {
		t.Fatalf("existing edge: changed=%v err=%v, want changed=false", changed, err)
	}
	if len(r.writes()) != 0 {
		t.Fatalf("an existing edge must not be written again: %v", r.writes())
	}
	// A different type between the same pair is a different edge.
	changed, err = b.AddDependency(context.Background(), "A-1", "A-2", "Relates")
	if err != nil || !changed {
		t.Fatalf("other type: changed=%v err=%v, want changed", changed, err)
	}
}

func TestDependencyWrites_EndpointRules(t *testing.T) {
	r := newDepsRunner(map[string]string{"A-1": issueJSON("A-1", "")})
	b := New(r)
	ctx := context.Background()
	for _, tc := range []struct {
		name     string
		id, to   string
		depType  string
		want     error
		anyCalls bool
	}{
		{"unknown target", "A-1", "A-9", "blocks", scriptout.ErrNotFound, true},
		{"unknown id", "A-8", "A-1", "blocks", scriptout.ErrNotFound, true},
		{"bead id as id", "pg2-abc", "A-1", "blocks", scriptout.ErrNotFound, false},
		{"bead id as target", "A-1", "pg2-abd", "blocks", scriptout.ErrInvalidArgument, false},
		{"missing type", "A-1", "A-2", "", scriptout.ErrInvalidArgument, false},
	} {
		for _, op := range []struct {
			name string
			f    func(context.Context, string, string, string) (bool, error)
		}{{"add", b.AddDependency}, {"remove", b.RemoveDependency}} {
			t.Run(tc.name+"/"+op.name, func(t *testing.T) {
				r.calls = nil
				changed, err := op.f(ctx, tc.id, tc.to, tc.depType)
				if changed || !errors.Is(err, tc.want) {
					t.Fatalf("changed=%v err=%v, want %v", changed, err, tc.want)
				}
				if got := len(r.calls) > 0; got != tc.anyCalls {
					t.Fatalf("pjira called = %v, want %v (%v)", got, tc.anyCalls, r.calls)
				}
				if len(r.writes()) != 0 {
					t.Fatalf("a refused call must write nothing: %v", r.writes())
				}
			})
		}
	}
}

func TestAddDependency_LinkFailureIsTheCallsError(t *testing.T) {
	r := newDepsRunner(map[string]string{"A-1": issueJSON("A-1", ""), "A-2": issueJSON("A-2", "")})
	r.failLink = true
	changed, err := New(r).AddDependency(context.Background(), "A-1", "A-2", "blocks")
	if changed || !errors.Is(err, scriptout.ErrUnavailable) {
		t.Fatalf("changed=%v err=%v, want unavailable", changed, err)
	}
}

func TestRemoveDependency_DeletesOnlyTheExactEdge(t *testing.T) {
	r := newDepsRunner(map[string]string{
		"A-1": issueJSON("A-1", link("11", "Blocks", "inward", "A-2")+","+link("12", "Relates", "outward", "A-2")+","+link("13", "Blocks", "outward", "A-2")),
		"A-2": issueJSON("A-2", ""),
	})
	b := New(r)
	changed, err := b.RemoveDependency(context.Background(), "A-1", "A-2", "blocks")
	if err != nil || !changed {
		t.Fatalf("RemoveDependency = %v, %v", changed, err)
	}
	if w := r.writes(); !reflect.DeepEqual(w, [][]string{{"link-delete", "11"}}) {
		t.Fatalf("writes = %v, want only link 11 deleted (the Relates link and the reverse Blocks link stay)", w)
	}
	r.calls = nil
	changed, err = b.RemoveDependency(context.Background(), "A-1", "A-2", "Duplicate")
	if err != nil || changed || len(r.writes()) != 0 {
		t.Fatalf("absent edge: changed=%v err=%v writes=%v, want a no-op success", changed, err, r.writes())
	}
}

// chain: A-1 depends on A-2 depends on A-3 (blocks), A-1 relates to A-4, and
// A-5 depends on A-1.
func chainRunner() *depsRunner {
	return newDepsRunner(map[string]string{
		"A-1": issueJSON("A-1", link("1", "Blocks", "inward", "A-2")+","+link("2", "Relates", "outward", "A-4")+","+link("3", "Blocks", "outward", "A-5")),
		"A-2": issueJSON("A-2", link("4", "Blocks", "outward", "A-1")+","+link("5", "Blocks", "inward", "A-3")),
		"A-3": issueJSON("A-3", link("6", "Blocks", "outward", "A-2")),
		"A-4": issueJSON("A-4", link("7", "Relates", "inward", "A-1")),
		"A-5": issueJSON("A-5", link("8", "Blocks", "inward", "A-1")),
	})
}

func edge(from, to, typ string) schema.IssueDepsEdge {
	return schema.IssueDepsEdge{From: from, To: to, Type: typ}
}

func TestDeps_DefaultIsTheRecursiveBlockedBySet(t *testing.T) {
	got, err := New(chainRunner()).Deps(context.Background(), "A-1", issue.DepsQuery{})
	if err != nil {
		t.Fatalf("Deps: %v", err)
	}
	if want := []string{"A-2", "A-3"}; !reflect.DeepEqual(got.IDs, want) {
		t.Fatalf("ids = %v, want %v", got.IDs, want)
	}
	if want := []schema.IssueDepsEdge{edge("A-1", "A-2", "blocks"), edge("A-2", "A-3", "blocks")}; !reflect.DeepEqual(got.Edges, want) {
		t.Fatalf("edges = %v, want %v", got.Edges, want)
	}
}

func TestDeps_DepthOneTypeFilterAndDirection(t *testing.T) {
	ctx := context.Background()
	b := New(chainRunner())
	one, err := b.Deps(ctx, "A-1", issue.DepsQuery{Depth: issue.DepsDepthOne})
	if err != nil || !reflect.DeepEqual(one.IDs, []string{"A-2"}) {
		t.Fatalf("depth 1: %+v, %v", one, err)
	}
	rel, err := b.Deps(ctx, "A-1", issue.DepsQuery{Types: []string{"Relates"}})
	if err != nil || !reflect.DeepEqual(rel.IDs, []string{"A-4"}) || !reflect.DeepEqual(rel.Edges, []schema.IssueDepsEdge{edge("A-1", "A-4", "Relates")}) {
		t.Fatalf("type Relates: %+v, %v", rel, err)
	}
	both, err := b.Deps(ctx, "A-1", issue.DepsQuery{Types: []string{"blocks", "Relates"}})
	if err != nil || !reflect.DeepEqual(both.IDs, []string{"A-2", "A-4", "A-3"}) {
		t.Fatalf("two types: %+v, %v", both, err)
	}
	blocking, err := b.Deps(ctx, "A-3", issue.DepsQuery{Direction: issue.DepsDirectionBlocking})
	if err != nil || !reflect.DeepEqual(blocking.IDs, []string{"A-2", "A-1", "A-5"}) ||
		!reflect.DeepEqual(blocking.Edges, []schema.IssueDepsEdge{edge("A-2", "A-3", "blocks"), edge("A-1", "A-2", "blocks"), edge("A-5", "A-1", "blocks")}) {
		t.Fatalf("blocking: %+v, %v", blocking, err)
	}
	full, err := b.Deps(ctx, "A-1", issue.DepsQuery{Full: true, Depth: issue.DepsDepthOne})
	if err != nil || len(full.Entities) != 1 || full.Entities[0].ID != "A-2" {
		t.Fatalf("full: %+v, %v", full, err)
	}
}

func TestDeps_ACycleTerminatesAndTheRootIsNeverListed(t *testing.T) {
	r := newDepsRunner(map[string]string{
		"A-1": issueJSON("A-1", link("1", "Blocks", "inward", "A-2")),
		"A-2": issueJSON("A-2", link("2", "Blocks", "inward", "A-1")),
	})
	got, err := New(r).Deps(context.Background(), "A-1", issue.DepsQuery{})
	if err != nil || !reflect.DeepEqual(got.IDs, []string{"A-2"}) || len(got.Edges) != 2 {
		t.Fatalf("cycle: %+v, %v", got, err)
	}
}

func TestCreate_DependenciesRideAsLinksAndTheIssueIsReturnedWithThem(t *testing.T) {
	r := newDepsRunner(map[string]string{"PROJ-7": issueJSON("PROJ-7", link("1", "Blocks", "inward", "PROJ-1"))})
	r.handle = wrapHandle(r.handle, func(args []string) (string, bool) {
		if args[0] == "create" {
			return `{"key":"PROJ-7","url":"u"}`, true
		}
		return "", false
	})
	b := New(r)
	b.getenv = fakeEnv(map[string]string{EnvProject: "PROJ"})
	got, err := b.Create(context.Background(), issue.IssueInput{
		Title: "t", IssueType: "Task",
		Deps: []schema.IssueDependency{{ID: "PROJ-1", Type: "blocks"}, {ID: "PROJ-2", Type: "Relates"}},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	want := []string{"create", "--project", "PROJ", "--type", "Task", "--summary", "t", "--link", "Blocks:inward:PROJ-1", "--link", "Relates:outward:PROJ-2"}
	if w := r.writes(); len(w) == 0 || !reflect.DeepEqual(w[0], want) {
		t.Fatalf("create args = %v, want %v", w, want)
	}
	if !reflect.DeepEqual(got.Deps, []schema.IssueDependency{{ID: "PROJ-1", Type: "blocks"}}) {
		t.Fatalf("deps = %+v", got.Deps)
	}
}

func TestCreate_ABadDependencyCreatesNothing(t *testing.T) {
	for name, deps := range map[string][]schema.IssueDependency{
		"cross-backend id": {{ID: "pg2-abc", Type: "blocks"}},
		"undeclared type":  {{ID: "PROJ-1", Type: "tracks"}},
		"missing type":     {{ID: "PROJ-1"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newDepsRunner(nil)
			b := New(r)
			b.getenv = fakeEnv(map[string]string{EnvProject: "PROJ"})
			_, err := b.Create(context.Background(), issue.IssueInput{Title: "t", IssueType: "Task", Deps: deps})
			if !errors.Is(err, scriptout.ErrInvalidArgument) || len(r.writes()) != 0 {
				t.Fatalf("err=%v calls=%v, want invalid_argument and no write", err, r.calls)
			}
			// Only an edge of a well-formed shape costs the link-types read.
			wantRead := name == "undeclared type"
			if got := len(r.calls) == 1 && r.calls[0][0] == "link-types"; got != wantRead || len(r.calls) > 1 {
				t.Fatalf("calls = %v, want a link-types read only for the undeclared type", r.calls)
			}
		})
	}
}

func TestCreate_AFailedLinkNamesTheCreatedIssueAndTheEdgesNotWritten(t *testing.T) {
	r := newDepsRunner(nil)
	r.handle = func(args []string) (string, error) {
		if args[0] == "link-types" {
			return defaultLinkTypesJSON, nil
		}
		// pjira made the issue and the first link, then the second link failed.
		return `{"key":"PROJ-7","url":"u","links":[{"key":"PROJ-7","type":"Blocks","direction":"inward","other":"PROJ-1"}]}`,
			errors.New("pjira create: exit status 1: pjira: issue PROJ-7 was created but a link failed: status 404")
	}
	b := New(r)
	b.getenv = fakeEnv(map[string]string{EnvProject: "PROJ"})
	got, err := b.Create(context.Background(), issue.IssueInput{
		Title: "t", IssueType: "Task",
		Deps: []schema.IssueDependency{{ID: "PROJ-1", Type: "blocks"}, {ID: "PROJ-2", Type: "Relates"}, {ID: "PROJ-3", Type: "Duplicate"}},
	})
	if got != nil || err == nil {
		t.Fatalf("got=%v err=%v, a half-linked create must not report success", got, err)
	}
	if errors.Is(err, scriptout.ErrNotFound) {
		t.Fatalf("err = %v: a created issue must never answer not_found (the umbrella would try the next backend)", err)
	}
	msg := err.Error()
	for _, want := range []string{"PROJ-7", "Relates PROJ-2", "Duplicate PROJ-3"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q lacks %q", msg, want)
		}
	}
	if strings.Contains(msg, "blocks PROJ-1") {
		t.Errorf("error %q names the edge that WAS written", msg)
	}
}

// wrapHandle answers the calls over(args) claims and delegates the rest.
func wrapHandle(inner func([]string) (string, error), over func([]string) (string, bool)) func([]string) (string, error) {
	return func(args []string) (string, error) {
		if out, ok := over(args); ok {
			return out, nil
		}
		return inner(args)
	}
}
