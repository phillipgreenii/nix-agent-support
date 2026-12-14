package dependency

import (
	"context"
	"reflect"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// narrowOnlyReader wraps a real store and fails the test on any full-facts
// read: the dependency index must use the narrow projection.
type narrowOnlyReader struct {
	Reader
	t *testing.T
}

func (r narrowOnlyReader) ListEntities(_ context.Context) ([]store.Entity, error) {
	r.t.Helper()
	r.t.Fatal("dependency read the full entity facts through ListEntities")
	return nil, nil
}

func TestDependency_ReadsOnlyNarrowProjection(t *testing.T) {
	st := store.OpenNewSchemaForTest(t)
	seedStack(t, st)
	putIssue(t, st, "bd-a", "open", true, `{"ids":[]}`)
	putIssue(t, st, "bd-b", "open", true, `{"ids":["bd-a"]}`, [2]string{"bd-a", "blocks"})

	// narrowOnlyReader does not define ListEntities on the Reader interface
	// any more; the guard also covers a store that is asked for it directly.
	rd := narrowOnlyReader{Reader: st, t: t}
	r := NewResolver(rd, testRepo)
	if got := ids(deps(t, r, prID(2))); !reflect.DeepEqual(got, []string{prID(1)}) {
		t.Errorf("deps of #2 = %v, want #1", got)
	}
	if got := ids(dependents(t, r, prID(1))); !reflect.DeepEqual(got, []string{prID(2)}) {
		t.Errorf("dependents of #1 = %v, want #2", got)
	}

	x, err := NewIssueDependents(context.Background(), rd, terminalByState)
	if err != nil {
		t.Fatalf("NewIssueDependents: %v", err)
	}
	if got := x.DependentsOf("bd-a"); !reflect.DeepEqual(got, []string{"bd-b"}) {
		t.Errorf("DependentsOf(bd-a) = %v, want [bd-b]", got)
	}
	if !x.Available("bd-a") {
		t.Error("bd-a not available, want available (its issue_deps is stored)")
	}
}
