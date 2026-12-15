package internal

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/issue"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// depAddHelp is the shape of `bd dep add --help` this backend reads the type
// list from (bd 1.3.1), reduced to the lines that matter.
const depAddHelp = `Add a dependency between two issues.

Flags:
      --blocked-by string   Issue ID that blocks the first issue (alternative to positional arg)
  -h, --help                help for add
  -t, --type string         Dependency type (blocks|tracks|related|parent-child|discovered-from|until|caused-by|validates|relates-to|supersedes); 'blocked-by' and 'depends-on' are accepted as aliases for 'blocks' (default "blocks")

Global Flags:
      --json                      Output in JSON format
`

const bdNotFoundEnvelope = `{"data":{"error":"no issues found matching the provided IDs"},"schema_version":1}`

func bdShowWithDeps(id string, deps ...[2]string) string {
	var parts []string
	for _, d := range deps {
		parts = append(parts, fmt.Sprintf(`{"id":%q,"dependency_type":%q}`, d[0], d[1]))
	}
	return fmt.Sprintf(`{"data":[{"id":%q,"title":"t","status":"open","priority":2,"issue_type":"task","dependencies":[%s]}],"schema_version":1}`, id, strings.Join(parts, ","))
}

// depRunner answers show for the issues in held (with the deps given for
// each), the help text for `dep add --help`, and records dep writes. A dep
// write answers writeErr when set.
type depRunner struct {
	*fakeRunner
	held     map[string][][2]string
	help     string
	helpErr  error
	writeErr error
}

func newDepRunner(held map[string][][2]string) *depRunner {
	r := &depRunner{fakeRunner: &fakeRunner{}, held: held, help: depAddHelp}
	r.handle = func(args []string) (string, error) {
		switch {
		case len(args) >= 3 && args[0] == "dep" && args[1] == "add" && args[2] == "--help":
			return r.help, r.helpErr
		case args[0] == "show":
			id := args[len(args)-1]
			deps, ok := r.held[id]
			if !ok {
				return bdNotFoundEnvelope, errors.New("exit status 1")
			}
			return bdShowWithDeps(id, deps...), nil
		case args[0] == "dep":
			if r.writeErr != nil {
				return "", r.writeErr
			}
			return `{"data":{"status":"ok"},"schema_version":1}`, nil
		}
		return "", fmt.Errorf("unexpected bd call %v", args)
	}
	return r
}

func (r *depRunner) writes() [][]string {
	var out [][]string
	for _, c := range r.calls {
		if c[0] == "dep" && (len(c) <= 2 || c[2] != "--help") {
			out = append(out, c)
		}
	}
	return out
}

func TestDependencyTypes_ReadLiveFromBDWithoutParentChild(t *testing.T) {
	r := newDepRunner(nil)
	got, err := New(r).DependencyTypes(context.Background())
	if err != nil {
		t.Fatalf("DependencyTypes: %v", err)
	}
	want := []string{"blocks", "tracks", "related", "discovered-from", "until", "caused-by", "validates", "relates-to", "supersedes"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("types = %v, want %v", got, want)
	}
}

func TestDependencyTypes_FollowsWhatBDReports(t *testing.T) {
	r := newDepRunner(nil)
	r.help = strings.Replace(depAddHelp, "(blocks|tracks|related|parent-child|", "(blocks|brand-new|parent-child|", 1)
	got, err := New(r).DependencyTypes(context.Background())
	if err != nil {
		t.Fatalf("DependencyTypes: %v", err)
	}
	if !reflect.DeepEqual(got[:2], []string{"blocks", "brand-new"}) {
		t.Fatalf("types = %v, want the list bd reported (not a copied one)", got)
	}
}

func TestDependencyTypes_ReadOnceThenCached(t *testing.T) {
	r := newDepRunner(nil)
	b := New(r)
	for i := 0; i < 3; i++ {
		if _, err := b.DependencyTypes(context.Background()); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if len(r.calls) != 1 {
		t.Fatalf("bd was called %d times, want 1: %v", len(r.calls), r.calls)
	}
}

func TestDependencyTypes_UnreportableListIsAnErrorAndRetried(t *testing.T) {
	r := newDepRunner(nil)
	r.help = "Usage: bd dep add\n  -t, --type string  Dependency type\n"
	b := New(r)
	if _, err := b.DependencyTypes(context.Background()); !errors.Is(err, scriptout.ErrUnavailable) {
		t.Fatalf("err = %v, want unavailable", err)
	}
	if v := b.DependencyVocabulary(context.Background()); v != nil {
		t.Fatalf("vocabulary = %v, want nil when bd cannot report the list", v)
	}
	r.help = depAddHelp
	if _, err := b.DependencyTypes(context.Background()); err != nil {
		t.Fatalf("a failed read must not be cached: %v", err)
	}

	r2 := newDepRunner(nil)
	r2.helpErr = errors.New("bd: not on PATH")
	if _, err := New(r2).DependencyTypes(context.Background()); err == nil {
		t.Fatal("a bd that fails to answer must be an error, not an empty list")
	}
	r3 := newDepRunner(nil)
	r3.help = strings.Replace(depAddHelp, "(blocks|", "(tracks|", 1)
	if _, err := New(r3).DependencyTypes(context.Background()); err == nil {
		t.Fatal("a list without blocks must be an error")
	}
}

func TestAddDependency_WritesTheEdgeWithItsType(t *testing.T) {
	r := newDepRunner(map[string][][2]string{"bd-2": nil, "bd-1": nil})
	changed, err := New(r).AddDependency(context.Background(), "bd-2", "bd-1", "related")
	if err != nil || !changed {
		t.Fatalf("AddDependency = %v, %v; want true, nil", changed, err)
	}
	want := [][]string{{"dep", "add", "--type", "related", "--json", "--", "bd-2", "bd-1"}}
	if got := r.writes(); !reflect.DeepEqual(got, want) {
		t.Fatalf("bd writes = %v, want %v", got, want)
	}
}

func TestAddDependency_ExistingSameTypeEdgeIsUnchanged(t *testing.T) {
	r := newDepRunner(map[string][][2]string{"bd-2": {{"bd-1", "blocks"}}, "bd-1": nil})
	changed, err := New(r).AddDependency(context.Background(), "bd-2", "bd-1", "blocks")
	if err != nil || changed {
		t.Fatalf("AddDependency = %v, %v; want false, nil", changed, err)
	}
	if w := r.writes(); len(w) != 0 {
		t.Fatalf("a re-add wrote to bd: %v", w)
	}
}

func TestAddDependency_UnknownEndIsNotFoundAndWritesNothing(t *testing.T) {
	for name, held := range map[string]map[string][][2]string{
		"unknown from": {"bd-1": nil},
		"unknown to":   {"bd-2": nil},
	} {
		t.Run(name, func(t *testing.T) {
			r := newDepRunner(held)
			_, err := New(r).AddDependency(context.Background(), "bd-2", "bd-1", "blocks")
			if !errors.Is(err, scriptout.ErrNotFound) {
				t.Fatalf("err = %v, want not_found", err)
			}
			if w := r.writes(); len(w) != 0 {
				t.Fatalf("bd was written to: %v", w)
			}
		})
	}
}

func TestAddDependency_TrackerRefusalIsTheOrdinaryFailedCallError(t *testing.T) {
	r := newDepRunner(map[string][][2]string{"bd-2": nil, "bd-1": nil})
	r.writeErr = errors.New("bd dep add: adding this dependency would create a cycle")
	_, err := New(r).AddDependency(context.Background(), "bd-2", "bd-1", "blocks")
	if !errors.Is(err, scriptout.ErrUnavailable) || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("err = %v, want the tracker's own refusal as an unavailable error", err)
	}
}

func TestRemoveDependency_DropsOnlyAnEdgeOfTheNamedType(t *testing.T) {
	held := map[string][][2]string{"bd-2": {{"bd-1", "related"}}, "bd-1": nil}

	r := newDepRunner(held)
	changed, err := New(r).RemoveDependency(context.Background(), "bd-2", "bd-1", "related")
	if err != nil || !changed {
		t.Fatalf("RemoveDependency = %v, %v; want true, nil", changed, err)
	}
	want := [][]string{{"dep", "remove", "--json", "--", "bd-2", "bd-1"}}
	if got := r.writes(); !reflect.DeepEqual(got, want) {
		t.Fatalf("bd writes = %v, want %v", got, want)
	}

	// A different type between the same pair is not this edge: left alone.
	r = newDepRunner(held)
	changed, err = New(r).RemoveDependency(context.Background(), "bd-2", "bd-1", "blocks")
	if err != nil || changed {
		t.Fatalf("RemoveDependency of another type = %v, %v; want false, nil", changed, err)
	}
	if w := r.writes(); len(w) != 0 {
		t.Fatalf("a removal of a different type wrote to bd: %v", w)
	}
}

func TestRemoveDependency_AbsentEdgeIsUnchangedAndUnknownEndIsNotFound(t *testing.T) {
	r := newDepRunner(map[string][][2]string{"bd-2": nil, "bd-1": nil})
	changed, err := New(r).RemoveDependency(context.Background(), "bd-2", "bd-1", "blocks")
	if err != nil || changed {
		t.Fatalf("RemoveDependency of an absent edge = %v, %v; want false, nil", changed, err)
	}

	r = newDepRunner(map[string][][2]string{"bd-2": nil})
	if _, err := New(r).RemoveDependency(context.Background(), "bd-2", "bd-404", "blocks"); !errors.Is(err, scriptout.ErrNotFound) {
		t.Fatalf("err = %v, want not_found", err)
	}
}

func TestIsWriteVerb_DepAddAndRemoveAreWritesButListAndHelpAreNot(t *testing.T) {
	for args, want := range map[string]bool{
		"dep add --type blocks --json -- a b": true,
		"dep remove --json -- a b":            true,
		"dep list --json -- a":                false,
		"dep add --help":                      false,
		"show --json -- a":                    false,
		"update --json -- a":                  true,
	} {
		if got := isWriteVerb(strings.Fields(args)); got != want {
			t.Errorf("isWriteVerb(%q) = %v, want %v", args, got, want)
		}
	}
}

func TestBackend_Create_WithDepsUsesBdAtomicCreate(t *testing.T) {
	r := newDepRunner(nil)
	base := r.handle
	r.handle = func(args []string) (string, error) {
		if args[0] == "create" {
			return `{"data":{"id":"tp-9","title":"t","status":"open","priority":2,"issue_type":"task"},"schema_version":1}`, nil
		}
		return base(args)
	}
	b := New(r)
	_, err := b.Create(context.Background(), issue.IssueInput{
		Title: "t",
		Deps: []schema.IssueDependency{
			{ID: "tp-1", Type: "blocks"},
			{ID: "tp-2", Type: "discovered-from"},
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	var create []string
	for _, c := range r.calls {
		if c[0] == "create" {
			create = c
		}
	}
	idx := slices.Index(create, "--deps")
	if idx < 0 || create[idx+1] != "blocked-by:tp-1,discovered-from:tp-2" {
		t.Fatalf("create args = %v, want --deps blocked-by:tp-1,discovered-from:tp-2", create)
	}
}

func TestBackend_Create_UndeclaredDepTypeFailsBeforeCreate(t *testing.T) {
	r := newDepRunner(nil)
	b := New(r)
	_, err := b.Create(context.Background(), issue.IssueInput{
		Title: "t",
		Deps:  []schema.IssueDependency{{ID: "tp-1", Type: "frobnicates"}},
	})
	if !errors.Is(err, scriptout.ErrInvalidArgument) || !strings.Contains(err.Error(), "blocks") {
		t.Fatalf("err = %v, want invalid_argument naming the accepted types", err)
	}
	for _, c := range r.calls {
		if c[0] == "create" {
			t.Fatalf("bd create was called: %v", c)
		}
	}
}
