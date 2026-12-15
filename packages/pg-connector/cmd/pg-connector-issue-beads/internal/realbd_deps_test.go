//go:build contract

package internal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/issue"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// depFixture is one real bd tracker in a disposable directory plus a Backend
// and the issue dispatch table over it. One tracker serves every Dep test, as
// bd init is slow; each test makes its own issues.
type depFixture struct {
	t     *testing.T
	b     *Backend
	table scriptout.DispatchTable
	ctx   context.Context
}

func newDepFixture(t *testing.T) *depFixture {
	t.Helper()
	if _, err := exec.LookPath("bd"); err != nil {
		t.Skip("bd not on PATH")
	}
	dir := t.TempDir()
	env := cleanBDEnv(t)
	prefix := "tp" + fmt.Sprintf("%x", time.Now().UnixNano())[:10]
	initCtx, cancelInit := context.WithTimeout(context.Background(), runDeadline)
	defer cancelInit()
	cmd := exec.CommandContext(initCtx, "bd", "init", "--prefix", prefix,
		"--non-interactive", "-q", "--skip-agents", "--skip-hooks")
	cmd.Dir = dir
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("bd init: %v\n%s", err, out)
	}
	b := New(&CLIRunner{Dir: dir, Env: env, Actor: realBDTestActor})
	ctx, cancel := context.WithTimeout(context.Background(), 4*runDeadline)
	t.Cleanup(cancel)
	return &depFixture{t: t, b: b, table: issue.NewDispatchTable(b), ctx: ctx}
}

func (f *depFixture) newIssue(title string, deps ...schema.IssueDependency) string {
	f.t.Helper()
	created, err := f.b.Create(f.ctx, issue.IssueInput{Title: title, IssueType: "task", Deps: deps})
	if err != nil {
		f.t.Fatalf("Create %q: %v", title, err)
	}
	return created.ID
}

// call runs one op through the dispatch table, as the wire does.
func (f *depFixture) call(op string, args map[string]string) (any, error) {
	f.t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		f.t.Fatal(err)
	}
	h, ok := f.table[op]
	if !ok {
		f.t.Fatalf("op %q is not registered", op)
	}
	return h.Handle(f.ctx, raw)
}

func (f *depFixture) write(op, id, to, typ string) schema.IssueDepWriteResult {
	f.t.Helper()
	out, err := f.call(op, map[string]string{"id": id, "to": to, "type": typ})
	if err != nil {
		f.t.Fatalf("%s %s -> %s (%s): %v", op, id, to, typ, err)
	}
	res, ok := out.(schema.IssueDepWriteResult)
	if !ok {
		f.t.Fatalf("%s result = %T, want IssueDepWriteResult", op, out)
	}
	return res
}

func (f *depFixture) hasEdge(from, to, typ string) bool {
	f.t.Helper()
	shown, err := f.b.Show(f.ctx, from)
	if err != nil {
		f.t.Fatalf("Show %s: %v", from, err)
	}
	for _, d := range shown.Deps {
		if d.ID == to && d.Type == typ {
			return true
		}
	}
	return false
}

func TestRealBD_DepAddRemove_Idempotent(t *testing.T) {
	f := newDepFixture(t)
	a, c := f.newIssue("dep a"), f.newIssue("dep c")

	if r := f.write("dep_add", a, c, "related"); !r.Changed {
		t.Fatalf("first dep_add changed = false, want true")
	}
	if !f.hasEdge(a, c, "related") {
		t.Fatal("edge not read back after dep_add")
	}
	if r := f.write("dep_add", a, c, "related"); r.Changed {
		t.Fatal("repeated dep_add changed = true, want false")
	}
	if r := f.write("dep_remove", a, c, "related"); !r.Changed {
		t.Fatal("first dep_remove changed = false, want true")
	}
	if f.hasEdge(a, c, "related") {
		t.Fatal("edge still present after dep_remove")
	}
	if r := f.write("dep_remove", a, c, "related"); r.Changed {
		t.Fatal("repeated dep_remove changed = true, want false")
	}
}

func TestRealBD_DepWrite_Refusals(t *testing.T) {
	f := newDepFixture(t)
	a, c := f.newIssue("refuse a"), f.newIssue("refuse c")

	for _, op := range []string{"dep_add", "dep_remove"} {
		if _, err := f.call(op, map[string]string{"id": a, "to": a, "type": "blocks"}); !errors.Is(err, scriptout.ErrInvalidArgument) {
			t.Errorf("%s self-edge = %v, want invalid_argument", op, err)
		}
		if _, err := f.call(op, map[string]string{"id": a, "to": c, "type": "parent-child"}); !errors.Is(err, scriptout.ErrInvalidArgument) {
			t.Errorf("%s parent-child = %v, want invalid_argument", op, err)
		}
		if _, err := f.call(op, map[string]string{"id": a, "to": c, "type": "nonsense"}); !errors.Is(err, scriptout.ErrInvalidArgument) {
			t.Errorf("%s undeclared type = %v, want invalid_argument", op, err)
		}
		if _, err := f.call(op, map[string]string{"id": a, "to": a + "-nope", "type": "blocks"}); !errors.Is(err, scriptout.ErrNotFound) {
			t.Errorf("%s unknown to = %v, want not_found", op, err)
		}
		if _, err := f.call(op, map[string]string{"id": c + "-nope", "to": a, "type": "blocks"}); !errors.Is(err, scriptout.ErrNotFound) {
			t.Errorf("%s unknown id = %v, want not_found", op, err)
		}
	}
}

func TestRealBD_DepAdd_CycleRefusedOnlyByTracker(t *testing.T) {
	f := newDepFixture(t)
	a, c := f.newIssue("cycle a"), f.newIssue("cycle c")
	f.write("dep_add", a, c, "blocks")
	// bd itself refuses a blocking cycle; the connector adds no check.
	if _, err := f.call("dep_add", map[string]string{"id": c, "to": a, "type": "blocks"}); err == nil {
		t.Fatal("a blocking cycle was accepted, want the tracker's refusal")
	}
	if f.hasEdge(c, a, "blocks") {
		t.Fatal("the refused cycle edge was recorded")
	}
}

func TestRealBD_DepCreate_TypedDepsReadBack(t *testing.T) {
	f := newDepFixture(t)
	x, y := f.newIssue("create target x"), f.newIssue("create target y")
	n := f.newIssue("created with deps",
		schema.IssueDependency{ID: x, Type: "blocks"},
		schema.IssueDependency{ID: y, Type: "related"})

	if !f.hasEdge(n, x, "blocks") {
		t.Errorf("blocks edge %s -> %s not read back", n, x)
	}
	if !f.hasEdge(n, y, "related") {
		t.Errorf("related edge %s -> %s not read back", n, y)
	}
	if _, err := f.b.Create(f.ctx, issue.IssueInput{
		Title: "bad type", IssueType: "task",
		Deps: []schema.IssueDependency{{ID: x, Type: "nonsense"}},
	}); !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Errorf("create with undeclared dep type = %v, want invalid_argument", err)
	}
}

func TestRealBD_DepsFilters(t *testing.T) {
	f := newDepFixture(t)
	// chain: top blocks-on mid, mid blocks-on low; top related to rel.
	low := f.newIssue("deps low")
	mid := f.newIssue("deps mid", schema.IssueDependency{ID: low, Type: "blocks"})
	top := f.newIssue("deps top", schema.IssueDependency{ID: mid, Type: "blocks"})
	rel := f.newIssue("deps rel")
	f.write("dep_add", top, rel, "related")

	deps := func(q issue.DepsQuery) *schema.IssueDepsResult {
		t.Helper()
		res, err := f.b.Deps(f.ctx, top, q)
		if err != nil {
			t.Fatalf("Deps(%+v): %v", q, err)
		}
		return res
	}
	has := func(res *schema.IssueDepsResult, from, to, typ string) bool {
		for _, e := range res.Edges {
			if e.From == from && e.To == to && e.Type == typ {
				return true
			}
		}
		return false
	}
	idSet := func(res *schema.IssueDepsResult) string {
		ids := append([]string(nil), res.IDs...)
		return "," + strings.Join(ids, ",") + ","
	}

	// Default: blocks only, transitive.
	res := deps(issue.DepsQuery{})
	if !strings.Contains(idSet(res), ","+mid+",") || !strings.Contains(idSet(res), ","+low+",") || strings.Contains(idSet(res), ","+rel+",") {
		t.Errorf("default ids = %v, want mid and low but not rel", res.IDs)
	}
	if !has(res, top, mid, "blocks") || !has(res, mid, low, "blocks") {
		t.Errorf("default edges = %+v, want top->mid and mid->low", res.Edges)
	}

	// Type filter.
	res = deps(issue.DepsQuery{Types: []string{"related"}})
	if len(res.IDs) != 1 || res.IDs[0] != rel || !has(res, top, rel, "related") {
		t.Errorf("type=related: ids %v edges %+v, want only rel", res.IDs, res.Edges)
	}

	// Depth one.
	res = deps(issue.DepsQuery{Depth: issue.DepsDepthOne})
	if len(res.IDs) != 1 || res.IDs[0] != mid || has(res, mid, low, "blocks") {
		t.Errorf("depth=1: ids %v edges %+v, want only mid", res.IDs, res.Edges)
	}

	// Direction blocking, from low: what depends on it, edges still from->to.
	blocking, err := f.b.Deps(f.ctx, low, issue.DepsQuery{Direction: issue.DepsDirectionBlocking})
	if err != nil {
		t.Fatalf("Deps blocking: %v", err)
	}
	if !strings.Contains(idSet(blocking), ","+mid+",") || !strings.Contains(idSet(blocking), ","+top+",") {
		t.Errorf("blocking ids = %v, want mid and top", blocking.IDs)
	}
	if !has(blocking, mid, low, "blocks") || !has(blocking, top, mid, "blocks") {
		t.Errorf("blocking edges = %+v, want mid->low and top->mid (from depends on to)", blocking.Edges)
	}

	// Edges are present even with no walk.
	empty, err := f.b.Deps(f.ctx, rel, issue.DepsQuery{})
	if err != nil || empty.Edges == nil || len(empty.IDs) != 0 {
		t.Errorf("no-dep issue: %+v, %v, want empty ids and a non-nil edges list", empty, err)
	}
}
