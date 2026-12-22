package issue

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// fakeResolver is a DependencyWriter that also implements
// DependencyTypeResolver: DependencyTypes answers the stale list, and
// DependencyTypesFor records what each request named and answers the fresh one.
type fakeResolver struct {
	fakeProviderWithDeps
	fresh     []string
	requested [][]string
}

func (f *fakeResolver) DependencyTypesFor(_ context.Context, requested []string) ([]string, error) {
	f.requested = append(f.requested, append([]string(nil), requested...))
	return f.fresh, f.typesErr
}

// TestDispatch_ATypeCheckAsksTheResolverWithTheRequestedTypes pins that every
// place a request names types (dep_add, dep_remove, a create's deps, the deps
// filter) asks DependencyTypesFor with exactly those types, and decides on its
// answer, not on DependencyTypes'.
func TestDispatch_ATypeCheckAsksTheResolverWithTheRequestedTypes(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		op, args string
		want     []string
	}{
		{"dep_add", `{"id":"a","to":"b","type":"Dependent"}`, []string{"Dependent"}},
		{"dep_remove", `{"id":"a","to":"b","type":"Dependent"}`, []string{"Dependent"}},
		{"create", `{"title":"t","deps":[{"id":"x","type":"blocks"},{"id":"y","type":"Dependent"}]}`, []string{"blocks", "Dependent"}},
		{"deps", `{"id":"a","type":["Dependent"]}`, []string{"Dependent"}},
	} {
		t.Run(tc.op, func(t *testing.T) {
			p := &fakeResolver{
				fakeProviderWithDeps: fakeProviderWithDeps{
					fakeProvider: fakeProvider{
						createFn: func(context.Context, IssueInput) (*schema.Issue, error) { return &schema.Issue{ID: "new"}, nil },
						depsFn: func(context.Context, string, DepsQuery) (*schema.IssueDepsResult, error) {
							return &schema.IssueDepsResult{}, nil
						},
					},
					types: []string{"blocks"}, addResult: true,
				},
				fresh: []string{"blocks", "Dependent"},
			}
			_, err := NewDispatchTable(p)[tc.op].Handle(ctx, json.RawMessage(tc.args))
			if errors.Is(err, scriptout.ErrInvalidArgument) {
				t.Fatalf("%s refused a type the resolver accepts: %v", tc.op, err)
			}
			if !reflect.DeepEqual(p.requested, [][]string{tc.want}) {
				t.Fatalf("requested = %v, want %v", p.requested, [][]string{tc.want})
			}
		})
	}
}

// TestDispatch_TheResolversFailureFailsTheWriteClosed pins that a failed
// lookup is the op's error and nothing is written.
func TestDispatch_TheResolversFailureFailsTheWriteClosed(t *testing.T) {
	p := &fakeResolver{fakeProviderWithDeps: fakeProviderWithDeps{
		typesErr: scriptout.WrapError(scriptout.ErrUnauthenticated, "pjira: status 401"),
	}}
	_, err := NewDispatchTable(p)["dep_add"].Handle(context.Background(), json.RawMessage(`{"id":"a","to":"b","type":"blocks"}`))
	if !errors.Is(err, scriptout.ErrUnauthenticated) {
		t.Fatalf("err = %v, want unauthenticated", err)
	}
	if len(p.addCalls) != 0 {
		t.Fatalf("a failed lookup must write nothing: %v", p.addCalls)
	}
}
