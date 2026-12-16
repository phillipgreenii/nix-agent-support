package internal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-issue-beads/internal/budget"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/issue"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// fakeRunner is a minimal double for Runner, so this file's unit tests
// never spawn a real `bd` subprocess. handle computes (stdout, err) for a
// given invocation; calls records every invocation for assertions.
// workspace/workspaceErr back Workspace(), defaulting to a fixed
// non-empty test value so toSchemaIssue's Tracker field has something to
// assert against.
type fakeRunner struct {
	calls        [][]string
	handle       func(args []string) (string, error)
	workspace    string
	workspaceErr error
}

func (f *fakeRunner) Run(_ context.Context, args ...string) (string, error) {
	f.calls = append(f.calls, args)
	if f.handle != nil {
		return f.handle(args)
	}
	return "", nil
}

func (f *fakeRunner) Workspace() (string, error) {
	if f.workspaceErr != nil {
		return "", f.workspaceErr
	}
	if f.workspace != "" {
		return f.workspace, nil
	}
	return "/fake/workspace", nil
}

func containsArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

// argsEndWith reports whether args ends with exactly the given tail, in
// order — used to assert that every caller-supplied id/body positional was
// placed after a literal "--" terminator [bead: pg2-usu5b], since bd's
// cobra/pflag layer stops treating anything past "--" as a flag.
func argsEndWith(args []string, tail ...string) bool {
	if len(tail) > len(args) {
		return false
	}
	start := len(args) - len(tail)
	for i, want := range tail {
		if args[start+i] != want {
			return false
		}
	}
	return true
}

// ----------------------------------------------------------------------
// Show
// ----------------------------------------------------------------------

func TestBackend_Show_Success(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		if args[0] != "show" {
			t.Fatalf("unexpected op: %v", args)
		}
		return `{"data":[{"id":"tp-1","title":"probe","status":"open","priority":1,"issue_type":"bug","labels":["a","b"]}],"schema_version":1}`, nil
	}}
	b := New(fr)

	got, err := b.Show(context.Background(), "tp-1")
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	if got.ID != "tp-1" || got.Title != "probe" || got.State != "open" {
		t.Fatalf("got %+v", got)
	}
	if got.Priority != "P1" {
		t.Fatalf("Priority = %q, want P1", got.Priority)
	}
	if got.IssueType != "bug" {
		t.Fatalf("IssueType = %q, want bug", got.IssueType)
	}
	if len(got.Labels) != 2 || got.Labels[0] != "a" || got.Labels[1] != "b" {
		t.Fatalf("Labels = %v", got.Labels)
	}
	if got.URL != "" {
		t.Fatalf("URL = %q, want empty (bd has no hosted URL convention)", got.URL)
	}
	if got.Tracker != "/fake/workspace" {
		t.Fatalf("Tracker = %q, want /fake/workspace (bead pg2-1q9c0, AC2)", got.Tracker)
	}
	if !containsArg(fr.calls[0], "--readonly") {
		t.Fatalf("expected --readonly in Show's bd invocation (bead pg2-1q9c0, AC3), got %v", fr.calls[0])
	}
	if !argsEndWith(fr.calls[0], "--", "tp-1") {
		t.Fatalf("expected id as a literal positional after a \"--\" terminator (bead pg2-usu5b), got %v", fr.calls[0])
	}
}

// TestBackend_Show_IDLooksLikeBDFlag locks in the pg2-usu5b fix: an id that
// is itself a valid bd flag string (e.g. "--current", which really does
// mean "show the last-touched issue" per `bd show --help`) must not be
// interpretable as a flag by bd's own cobra/pflag layer — it must be sent
// as a literal positional, after a "--" terminator [review finding A-8]. Verified live
// against real bd v1.2.2 that the unescaped shape actually redirects to an
// unrelated issue and the escaped shape correctly reports not-found.
func TestBackend_Show_IDLooksLikeBDFlag(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		if !argsEndWith(args, "--", "--current") {
			t.Fatalf("expected \"--current\" escaped as a literal positional after \"--\", got %v", args)
		}
		out := `{"data":{"error":"no issues found matching the provided IDs"},"schema_version":1}`
		return out, errors.New(`bd show --readonly --json -- --current: exit status 1: Error fetching --current: no issue found matching "--current"`)
	}}
	b := New(fr)
	_, err := b.Show(context.Background(), "--current")
	if !errors.Is(err, scriptout.ErrNotFound) {
		t.Fatalf("err = %v, want wrapping ErrNotFound (bd treated \"--current\" as a literal, nonexistent id)", err)
	}
}

// TestBackend_Show_WorkspaceNotConfigured locks in bead pg2-1q9c0's AC1: a
// Runner that cannot resolve a workspace (CLIRunner.Run's own behavior when
// neither $PG_CONNECTOR_ISSUE_BEADS_DIR nor $BEADS_DIR is set) must surface
// as a well-formed scriptout.ErrUnavailable through Backend.Show, not a
// silent success against whatever tracker happened to be ambient.
func TestBackend_Show_WorkspaceNotConfigured(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		return "", ErrWorkspaceNotConfigured
	}}
	b := New(fr)
	_, err := b.Show(context.Background(), "tp-1")
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, scriptout.ErrUnavailable) {
		t.Fatalf("err = %v, want wrapping ErrUnavailable", err)
	}
}

func TestBackend_Show_NotFound_ViaJSONErrorEnvelope(t *testing.T) {
	// Mirrors bd's observed behavior for `bd show <missing-id> --json`: exit
	// 1 AND a well-formed {"data":{"error":...}} envelope on stdout.
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		out := `{"data":{"error":"no issues found matching the provided IDs"},"schema_version":1}`
		return out, fmt.Errorf("bd %s: exit status 1: Error fetching tp-zzz: no issue found matching \"tp-zzz\"", strings.Join(args, " "))
	}}
	b := New(fr)

	_, err := b.Show(context.Background(), "tp-zzz")
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, scriptout.ErrNotFound) {
		t.Fatalf("err = %v, want wrapping ErrNotFound", err)
	}
}

// TestBackend_Show_EmptyStdoutOnSuccess_FailsAtDecodeNotAvailability locks
// in finding 24's fix at the OTHER pole from
// TestBackend_Comment_SuccessWithEmptyStdout below: for an op that DOES
// need the payload (Show), an exit-0-with-empty-stdout call must still
// fail — but as a decode failure (ErrUnavailable via bdIssueFromArray),
// never silently succeeding with a zero-value issue, and never confused
// with ErrNotFound [review finding A-24].
func TestBackend_Show_EmptyStdoutOnSuccess_FailsAtDecodeNotAvailability(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		return "", nil
	}}
	b := New(fr)
	_, err := b.Show(context.Background(), "tp-1")
	if err == nil {
		t.Fatal("expected an error decoding a nil/empty payload")
	}
	if errors.Is(err, scriptout.ErrNotFound) {
		t.Fatalf("err = %v, must not be classified as ErrNotFound", err)
	}
	if !errors.Is(err, scriptout.ErrUnavailable) {
		t.Fatalf("err = %v, want wrapping ErrUnavailable", err)
	}
}

// TestBackend_Show_IncludesDescriptionAssigneeParentDeps locks in the fix
// for finding 33's "Show drops description/assignee/parent/deps from its
// response" [review finding A-33].
func TestBackend_Show_IncludesDescriptionAssigneeParentDeps(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		return `{"data":[{"id":"tp-1.1","title":"child","description":"a desc",` +
			`"status":"open","priority":1,"issue_type":"task",` +
			`"assignee":"someone@example.com","parent":"tp-1",` +
			`"dependencies":[{"id":"tp-1","title":"parent","status":"open",` +
			`"priority":1,"issue_type":"task","dependency_type":"parent-child"}]}],` +
			`"schema_version":1}`, nil
	}}
	b := New(fr)
	got, err := b.Show(context.Background(), "tp-1.1")
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	if got.Description != "a desc" {
		t.Fatalf("Description = %q, want %q", got.Description, "a desc")
	}
	if got.Assignee != "someone@example.com" {
		t.Fatalf("Assignee = %q, want %q", got.Assignee, "someone@example.com")
	}
	if got.Parent != "tp-1" {
		t.Fatalf("Parent = %q, want %q", got.Parent, "tp-1")
	}
	if len(got.Deps) != 1 || got.Deps[0].ID != "tp-1" || got.Deps[0].Type != "parent-child" {
		t.Fatalf("Deps = %+v, want one dependency {ID:tp-1 Type:parent-child}", got.Deps)
	}
}

// TestBackend_Show_IncludesOwner locks in bead pg2-t9zzg (D-F8): bd's own
// `owner` field, distinct from `assignee`, is carried through Show's
// response on schema.Issue.Owner.
func TestBackend_Show_IncludesOwner(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		return `{"data":[{"id":"tp-1","title":"t","status":"open","priority":1,` +
			`"issue_type":"task","owner":"owner@example.com",` +
			`"assignee":"assignee@example.com"}],"schema_version":1}`, nil
	}}
	b := New(fr)
	got, err := b.Show(context.Background(), "tp-1")
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	if got.Owner != "owner@example.com" {
		t.Fatalf("Owner = %q, want %q", got.Owner, "owner@example.com")
	}
	if got.Assignee != "assignee@example.com" {
		t.Fatalf("Assignee = %q, want %q (Owner must not clobber Assignee)", got.Assignee, "assignee@example.com")
	}
}

// TestBackend_Show_IncludesFreshnessAndMetadataFields locks in bead
// pg2-2j5ac.28.3's own additions: AsOf/Stale always populated (a live
// read, so Stale is always false), UpdatedAt/DueDate carried straight
// through from bd's own updated_at/due_at fields, ExternalRefs wrapping
// bd's singular external_ref into a one-element slice, and Metadata
// coerced to string-to-string even though bd's own JSON values may be a
// number or boolean (verified live against a real bd v1.2.2: `--set-metadata
// num=42`/`flag=true` round-trip as JSON number/boolean, not strings).
func TestBackend_Show_IncludesFreshnessAndMetadataFields(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		return `{"data":[{"id":"tp-1","title":"t","status":"open","priority":1,` +
			`"updated_at":"2026-09-10T00:00:00Z","due_at":"2027-01-15T00:00:00Z",` +
			`"external_ref":"gh-9","metadata":{"foo":"bar","num":42,"flag":true}}],` +
			`"schema_version":1}`, nil
	}}
	b := New(fr)
	got, err := b.Show(context.Background(), "tp-1")
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	if got.Stale {
		t.Fatal("Stale = true, want false (a live bd read)")
	}
	asOf, parseErr := time.Parse(time.RFC3339, got.AsOf)
	// RFC3339 (no sub-second precision) truncates below the second, so
	// compare against "now" with slack rather than a strict Before check
	// against a sub-second-precision "before" snapshot.
	if parseErr != nil || time.Since(asOf) > 10*time.Second || time.Since(asOf) < -10*time.Second {
		t.Fatalf("AsOf = %q, want a valid RFC3339 timestamp close to now", got.AsOf)
	}
	if got.UpdatedAt != "2026-09-10T00:00:00Z" {
		t.Fatalf("UpdatedAt = %q", got.UpdatedAt)
	}
	if got.DueDate != "2027-01-15T00:00:00Z" {
		t.Fatalf("DueDate = %q", got.DueDate)
	}
	if len(got.ExternalRefs) != 1 || got.ExternalRefs[0] != "gh-9" {
		t.Fatalf("ExternalRefs = %+v, want [gh-9]", got.ExternalRefs)
	}
	if got.Metadata["foo"] != "bar" || got.Metadata["num"] != "42" || got.Metadata["flag"] != "true" {
		t.Fatalf("Metadata = %+v, want string-coerced values", got.Metadata)
	}
}

// TestBdIssue_DecodesActivityTimestampsAndCreator locks in the activity
// fields: a row with all four set decodes to those values, and a row with
// started_at absent and closed_at null decodes both to the empty string.
func TestBdIssue_DecodesActivityTimestampsAndCreator(t *testing.T) {
	data := json.RawMessage(`[` +
		`{"id":"tp-1","title":"full","status":"closed","priority":1,` +
		`"created_at":"2026-09-01T10:00:00Z","started_at":"2026-09-02T11:00:00Z",` +
		`"closed_at":"2026-09-03T12:00:00Z","created_by":"creator@example.com"},` +
		`{"id":"tp-2","title":"open","status":"open","priority":1,` +
		`"created_at":"2026-09-01T10:00:00Z","closed_at":null,"created_by":"creator@example.com"}]`)
	issues, err := bdIssuesFromArray(data)
	if err != nil {
		t.Fatalf("bdIssuesFromArray: %v", err)
	}
	if len(issues) != 2 {
		t.Fatalf("len = %d, want 2", len(issues))
	}
	full := issues[0]
	if full.CreatedAt != "2026-09-01T10:00:00Z" || full.StartedAt != "2026-09-02T11:00:00Z" ||
		full.ClosedAt != "2026-09-03T12:00:00Z" || full.CreatedBy != "creator@example.com" {
		t.Fatalf("full row = %+v", full)
	}
	open := issues[1]
	if open.CreatedAt != "2026-09-01T10:00:00Z" || open.CreatedBy != "creator@example.com" {
		t.Fatalf("open row = %+v", open)
	}
	if open.StartedAt != "" || open.ClosedAt != "" {
		t.Fatalf("StartedAt/ClosedAt = %q/%q, want both empty (absent/null)", open.StartedAt, open.ClosedAt)
	}
}

func TestBackend_Show_EmptyID(t *testing.T) {
	fr := &fakeRunner{}
	b := New(fr)
	_, err := b.Show(context.Background(), "  ")
	if err == nil {
		t.Fatal("expected error for empty id")
	}
	if len(fr.calls) != 0 {
		t.Fatalf("expected no bd invocation for an invalid call, got %v", fr.calls)
	}
	// An empty id is the CALLER's mistake, not this backend being
	// unhealthy (INV-ERR-2; bug pg2-r9iok) — it must not share
	// ErrUnavailable's "this backend cannot currently be used" meaning,
	// and must not be confused with ErrNotFound (a well-formed id that
	// genuinely doesn't exist) either — an empty id was never even a
	// candidate for lookup.
	if !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Fatalf("err = %v, want errors.Is(err, ErrInvalidArgument)", err)
	}
	if errors.Is(err, scriptout.ErrNotFound) || errors.Is(err, scriptout.ErrUnavailable) {
		t.Fatalf("err = %v, must not also be ErrNotFound/ErrUnavailable", err)
	}
}

// ----------------------------------------------------------------------
// Create
// ----------------------------------------------------------------------

func TestBackend_Create_Success(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		if args[0] != "create" {
			t.Fatalf("unexpected op: %v", args)
		}
		if !containsArg(args, "--title") || !containsArg(args, "new issue") {
			t.Fatalf("expected --title \"new issue\" in args, got %v", args)
		}
		if !containsArg(args, "-p") || !containsArg(args, "P2") {
			t.Fatalf("expected -p P2 in args, got %v", args)
		}
		if !containsArg(args, "--type") || !containsArg(args, "bug") {
			t.Fatalf("expected --type bug in args, got %v", args)
		}
		if !containsArg(args, "--labels") || !containsArg(args, "x,y") {
			t.Fatalf("expected --labels x,y in args, got %v", args)
		}
		return `{"data":{"id":"tp-2","title":"new issue","status":"open","priority":2,"issue_type":"bug","labels":["x","y"]},"schema_version":1}`, nil
	}}
	b := New(fr)

	got, err := b.Create(context.Background(), issue.IssueInput{
		Title:     "new issue",
		Priority:  "P2",
		Labels:    []string{"x", "y"},
		IssueType: "bug",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.ID != "tp-2" || got.State != "open" || got.Priority != "P2" {
		t.Fatalf("got %+v", got)
	}
	if got.Tracker != "/fake/workspace" {
		t.Fatalf("Tracker = %q, want /fake/workspace (bead pg2-1q9c0, AC2)", got.Tracker)
	}
}

func TestBackend_Create_MissingTitle(t *testing.T) {
	fr := &fakeRunner{}
	b := New(fr)
	_, err := b.Create(context.Background(), issue.IssueInput{})
	if err == nil {
		t.Fatal("expected error for empty title")
	}
	if len(fr.calls) != 0 {
		t.Fatalf("expected no bd invocation for an invalid call, got %v", fr.calls)
	}
	if !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Fatalf("err = %v, want errors.Is(err, ErrInvalidArgument)", err)
	}
}

func TestBackend_Create_OmitsOptionalFlagsWhenUnset(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		for _, flag := range []string{"-p", "--type", "--labels", "--description"} {
			if containsArg(args, flag) {
				t.Fatalf("did not expect %s in args when unset, got %v", flag, args)
			}
		}
		return `{"data":{"id":"tp-3","title":"bare","status":"open","priority":2,"issue_type":"task"},"schema_version":1}`, nil
	}}
	b := New(fr)
	if _, err := b.Create(context.Background(), issue.IssueInput{Title: "bare"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
}

// TestBackend_Create_CommaBearingLabelRoundTrips locks in finding 33's fix
// for "--labels values are joined with a bare ',' ... which splits any
// label that itself contains a comma" [review finding A-33]. The expected
// --labels value is CSV-quoted exactly the way bd's own pflag StringSlice
// flag decodes it (verified live against a real bd v1.2.2 in this bead's
// investigation).
func TestBackend_Create_CommaBearingLabelRoundTrips(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		idx := -1
		for i, a := range args {
			if a == "--labels" {
				idx = i
				break
			}
		}
		if idx == -1 || idx+1 >= len(args) {
			t.Fatalf("expected --labels <value> in args, got %v", args)
		}
		got := args[idx+1]
		want := `"foo,bar",baz`
		if got != want {
			t.Fatalf("--labels value = %q, want %q (CSV-quoted so bd decodes the embedded comma as part of one label)", got, want)
		}
		return `{"data":{"id":"tp-9","title":"t","status":"open","priority":2,"issue_type":"task","labels":["foo,bar","baz"]},"schema_version":1}`, nil
	}}
	b := New(fr)
	got, err := b.Create(context.Background(), issue.IssueInput{
		Title:  "t",
		Labels: []string{"foo,bar", "baz"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if len(got.Labels) != 2 || got.Labels[0] != "foo,bar" || got.Labels[1] != "baz" {
		t.Fatalf(`Labels = %v, want ["foo,bar" "baz"] (a comma-bearing label must round-trip intact)`, got.Labels)
	}
}

// TestBackend_Create_SetsDescription locks in finding 33's fix for
// "Create has no way to set a description at all" [review finding A-33].
func TestBackend_Create_SetsDescription(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		if !containsArg(args, "--description") || !containsArg(args, "a desc") {
			t.Fatalf(`expected --description "a desc" in args, got %v`, args)
		}
		return `{"data":{"id":"tp-9","title":"t","description":"a desc","status":"open","priority":2,"issue_type":"task"},"schema_version":1}`, nil
	}}
	b := New(fr)
	got, err := b.Create(context.Background(), issue.IssueInput{Title: "t", Description: "a desc"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.Description != "a desc" {
		t.Fatalf("Description = %q, want %q", got.Description, "a desc")
	}
}

// TestBackend_Create_SetsMetadataAndParent locks in bead pg2-2j5ac.28.3's
// own IssueInput widening: --metadata is a single JSON-blob value (bd
// create's own only metadata flag), --parent passes straight through.
func TestBackend_Create_SetsMetadataAndParent(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		if !containsArg(args, "--parent") || !containsArg(args, "tp-0") {
			t.Fatalf("expected --parent tp-0 in args, got %v", args)
		}
		idx := -1
		for i, a := range args {
			if a == "--metadata" {
				idx = i
				break
			}
		}
		if idx == -1 || idx+1 >= len(args) {
			t.Fatalf("expected --metadata <json> in args, got %v", args)
		}
		if args[idx+1] != `{"foo":"bar"}` {
			t.Fatalf("--metadata value = %q, want %q", args[idx+1], `{"foo":"bar"}`)
		}
		return `{"data":{"id":"tp-9","title":"t","status":"open","priority":2,"issue_type":"task","parent":"tp-0","metadata":{"foo":"bar"}}}`, nil
	}}
	b := New(fr)
	got, err := b.Create(context.Background(), issue.IssueInput{
		Title:    "t",
		Parent:   "tp-0",
		Metadata: map[string]string{"foo": "bar"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.Parent != "tp-0" {
		t.Fatalf("Parent = %q, want tp-0", got.Parent)
	}
	if got.Metadata["foo"] != "bar" {
		t.Fatalf("Metadata = %+v, want foo=bar", got.Metadata)
	}
}

// ----------------------------------------------------------------------
// Comment
// ----------------------------------------------------------------------

func TestBackend_Comment_Success(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		if args[0] != "comment" {
			t.Fatalf("unexpected op: %v", args)
		}
		if !argsEndWith(args, "--", "tp-1", "hello there") {
			t.Fatalf("expected id/body positionals after a \"--\" terminator, got %v", args)
		}
		return `{"data":{"id":"c1","issue_id":"tp-1","text":"hello there"},"schema_version":1}`, nil
	}}
	b := New(fr)
	if err := b.Comment(context.Background(), "tp-1", "hello there"); err != nil {
		t.Fatalf("Comment: %v", err)
	}
}

// TestBackend_Comment_IDLooksLikeBDFlag locks in the pg2-usu5b fix: an id
// that is itself a valid bd flag string (e.g. "--claim") must not be
// interpretable as a flag by bd's own cobra/pflag layer — it must be sent
// as a literal positional, after a "--" terminator, exactly like any other
// id [review finding A-8].
func TestBackend_Comment_IDLooksLikeBDFlag(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		if !argsEndWith(args, "--", "--claim", "hijack attempt") {
			t.Fatalf("expected \"--claim\" escaped as a literal positional after \"--\", got %v", args)
		}
		return `{"data":{"error":"resolving --claim: no issue found matching \"--claim\""},"schema_version":1}`,
			errors.New("bd comment --json -- --claim \"hijack attempt\": exit status 1")
	}}
	b := New(fr)
	err := b.Comment(context.Background(), "--claim", "hijack attempt")
	if !errors.Is(err, scriptout.ErrNotFound) {
		t.Fatalf("err = %v, want wrapping ErrNotFound (bd treated \"--claim\" as a literal, nonexistent id)", err)
	}
}

func TestBackend_Comment_NotFound_ViaStderrOnlyFailure(t *testing.T) {
	// Mirrors bd's observed behavior for `bd comment <missing-id> ... --json`:
	// a well-formed JSON error envelope IS written for comment's not-found
	// path (unlike update's stderr-only path exercised below).
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		out := `{"data":{"error":"resolving tp-zzz: no issue found matching \"tp-zzz\""},"schema_version":1}`
		return out, errors.New("bd comment tp-zzz hi --json: exit status 1")
	}}
	b := New(fr)
	err := b.Comment(context.Background(), "tp-zzz", "hi")
	if !errors.Is(err, scriptout.ErrNotFound) {
		t.Fatalf("err = %v, want wrapping ErrNotFound", err)
	}
}

// TestBackend_Comment_SuccessWithEmptyStdout locks in finding 24's fix: an
// exit-0 bd invocation with genuinely empty stdout must be treated as a
// real, payload-less success, not backend ill-health [review finding A-24] — Comment already
// discards whatever payload b.run returns, so this exercises the
// hypothetical future bd version that stops echoing JSON on this op.
func TestBackend_Comment_SuccessWithEmptyStdout(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		return "", nil // exit 0, no stdout
	}}
	b := New(fr)
	if err := b.Comment(context.Background(), "tp-1", "hello"); err != nil {
		t.Fatalf("Comment: %v, want success (exit 0 + empty stdout is a real success, not ErrUnavailable)", err)
	}
}

func TestBackend_Comment_EmptyBody(t *testing.T) {
	fr := &fakeRunner{}
	b := New(fr)
	err := b.Comment(context.Background(), "tp-1", "")
	if err == nil {
		t.Fatal("expected error for empty body")
	}
	if len(fr.calls) != 0 {
		t.Fatalf("expected no bd invocation for an invalid call, got %v", fr.calls)
	}
	if !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Fatalf("err = %v, want errors.Is(err, ErrInvalidArgument)", err)
	}
}

func TestBackend_Comment_EmptyID(t *testing.T) {
	fr := &fakeRunner{}
	b := New(fr)
	err := b.Comment(context.Background(), "  ", "hello")
	if len(fr.calls) != 0 {
		t.Fatalf("expected no bd invocation for an invalid call, got %v", fr.calls)
	}
	if !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Fatalf("err = %v, want errors.Is(err, ErrInvalidArgument)", err)
	}
}

// ----------------------------------------------------------------------
// Transition
// ----------------------------------------------------------------------

func TestBackend_Transition_Success(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		if args[0] != "update" {
			t.Fatalf("unexpected op: %v", args)
		}
		if !containsArg(args, "--status") || !containsArg(args, "in_progress") {
			t.Fatalf("expected --status in_progress in args, got %v", args)
		}
		if !argsEndWith(args, "--", "tp-1") {
			t.Fatalf("expected id as a literal positional after a \"--\" terminator (bead pg2-usu5b), got %v", args)
		}
		return `{"data":[{"id":"tp-1","title":"probe","status":"in_progress","priority":2,"issue_type":"task"}],"schema_version":1}`, nil
	}}
	b := New(fr)
	if err := b.Transition(context.Background(), "tp-1", "in_progress"); err != nil {
		t.Fatalf("Transition: %v", err)
	}
}

// TestBackend_Transition_IDLooksLikeBDFlag locks in the pg2-usu5b fix: an
// id that is itself a valid bd flag string (e.g. "--claim") must not be
// interpretable as a flag by bd's own cobra/pflag layer — it must be sent
// as a literal positional, after a "--" terminator [review finding A-8]. Verified live
// against real bd v1.2.2 that the unescaped shape
// (`bd update --claim --status closed --json`) actually claims AND closes
// bd's workspace-wide "last touched" issue — an unrelated bead — while the
// escaped shape correctly reports not-found for the literal id.
func TestBackend_Transition_IDLooksLikeBDFlag(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		if !argsEndWith(args, "--", "--claim") {
			t.Fatalf("expected \"--claim\" escaped as a literal positional after \"--\", got %v", args)
		}
		return "", errors.New(`bd update --status closed --json -- --claim: exit status 1: Error resolving --claim: no issue found matching "--claim"`)
	}}
	b := New(fr)
	err := b.Transition(context.Background(), "--claim", "closed")
	if !errors.Is(err, scriptout.ErrNotFound) {
		t.Fatalf("err = %v, want wrapping ErrNotFound (bd treated \"--claim\" as a literal, nonexistent id)", err)
	}
}

// TestBackend_Transition_NotFound_ViaStderrOnlyFailure mirrors bd's
// observed behavior for `bd update <missing-id> --status ... --json`:
// unlike show/comment, update writes NOTHING to stdout on this failure —
// only a stderr message, surfaced here via the wrapped exec error. The
// classifier must still recognize it as not_found from that message alone.
func TestBackend_Transition_NotFound_ViaStderrOnlyFailure(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		return "", errors.New(`bd update tp-zzz --status closed --json: exit status 1: Error resolving tp-zzz: no issue found matching "tp-zzz"`)
	}}
	b := New(fr)
	err := b.Transition(context.Background(), "tp-zzz", "closed")
	if !errors.Is(err, scriptout.ErrNotFound) {
		t.Fatalf("err = %v, want wrapping ErrNotFound", err)
	}
}

// TestBackend_Transition_SuccessWithEmptyStdout locks in finding 24's fix,
// mirroring TestBackend_Comment_SuccessWithEmptyStdout above: an exit-0
// `bd update ... --json` with empty stdout is a real success (Transition
// already discards the payload), not backend ill-health [review finding A-24].
func TestBackend_Transition_SuccessWithEmptyStdout(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		return "", nil
	}}
	b := New(fr)
	if err := b.Transition(context.Background(), "tp-1", "in_progress"); err != nil {
		t.Fatalf("Transition: %v, want success (exit 0 + empty stdout is a real success, not ErrUnavailable)", err)
	}
}

// TestBackend_Transition_InvalidTargetState_IsNotMisclassifiedAsNotFound
// locks in the Freedom boundary choice documented on Transition: an
// unrecognized target state is bd's own rejection to report, passed
// through as the taxonomy's generic ErrUnavailable — never confused with
// ErrNotFound just because both are failures.
func TestBackend_Transition_InvalidTargetState_IsNotMisclassifiedAsNotFound(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		out := `{"data":{"error":"invalid status \"bogus\" (built-in: open, in_progress, blocked, deferred, closed, pinned, hooked; or configure custom statuses via 'bd config set status.custom')"},"schema_version":1}`
		return out, errors.New("bd update tp-1 --status bogus --json: exit status 1")
	}}
	b := New(fr)
	err := b.Transition(context.Background(), "tp-1", "bogus")
	if err == nil {
		t.Fatal("expected error")
	}
	if errors.Is(err, scriptout.ErrNotFound) {
		t.Fatalf("err = %v, must not be classified as ErrNotFound", err)
	}
	if !errors.Is(err, scriptout.ErrUnavailable) {
		t.Fatalf("err = %v, want wrapping ErrUnavailable", err)
	}
}

// TestBackend_Run_PathMissing_IsNotMisclassifiedAsNotFound guards
// classifyBDErrorMessage's deliberately narrow "no issue(s) found" match:
// exec's own "executable file not found in $PATH" message also contains
// the substring "not found", but must never be classified as ErrNotFound —
// that would misreport "bd is entirely unavailable" as "this one issue
// doesn't exist".
func TestBackend_Run_PathMissing_IsNotMisclassifiedAsNotFound(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		return "", errors.New(`bd show tp-1 --json: exec: "bd": executable file not found in $PATH (is bd on PATH?)`)
	}}
	b := New(fr)
	_, err := b.Show(context.Background(), "tp-1")
	if errors.Is(err, scriptout.ErrNotFound) {
		t.Fatalf("err = %v, must not be classified as ErrNotFound", err)
	}
	if !errors.Is(err, scriptout.ErrUnavailable) {
		t.Fatalf("err = %v, want wrapping ErrUnavailable", err)
	}
}

func TestBackend_Transition_EmptyTargetState(t *testing.T) {
	fr := &fakeRunner{}
	b := New(fr)
	err := b.Transition(context.Background(), "tp-1", "")
	if err == nil {
		t.Fatal("expected error for empty target state")
	}
	if len(fr.calls) != 0 {
		t.Fatalf("expected no bd invocation for an invalid call, got %v", fr.calls)
	}
	if !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Fatalf("err = %v, want errors.Is(err, ErrInvalidArgument)", err)
	}
}

func TestBackend_Transition_EmptyID(t *testing.T) {
	fr := &fakeRunner{}
	b := New(fr)
	err := b.Transition(context.Background(), "  ", "closed")
	if len(fr.calls) != 0 {
		t.Fatalf("expected no bd invocation for an invalid call, got %v", fr.calls)
	}
	if !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Fatalf("err = %v, want errors.Is(err, ErrInvalidArgument)", err)
	}
}

// ----------------------------------------------------------------------
// Binding decisions
// ----------------------------------------------------------------------

// TestBackend_DoesNotImplementAuthChecker locks in backend.go's documented
// binding decision: this workspace's bd/dolt setup has no per-caller auth
// concept, so Backend deliberately does not implement
// pkg/provider.AuthChecker.
func TestBackend_DoesNotImplementAuthChecker(t *testing.T) {
	var p issue.Provider = New(&fakeRunner{})
	if _, ok := p.(provider.AuthChecker); ok {
		t.Fatal("Backend must not implement provider.AuthChecker (bd has no per-caller auth concept)")
	}
}

func TestVocabulary_NonEmptyAndMatchesRealBDStatuses(t *testing.T) {
	if len(Vocabulary) == 0 {
		t.Fatal("Vocabulary must be non-empty")
	}
	want := map[string]bool{
		"open": true, "in_progress": true, "blocked": true,
		"deferred": true, "closed": true, "pinned": true, "hooked": true,
	}
	got := map[string]bool{}
	for _, v := range Vocabulary {
		got[v] = true
	}
	for w := range want {
		if !got[w] {
			t.Errorf("Vocabulary missing bd built-in status %q", w)
		}
	}
	for g := range got {
		if !want[g] {
			t.Errorf("Vocabulary has unexpected entry %q not among bd's built-in statuses", g)
		}
	}
}

// TestPriorityVocabulary_NonEmptyAndMatchesRealBDPriorities locks in
// finding 33's fix: capabilities.vocabulary must declare a priority
// vocabulary matching what bd's own `-p`/`--priority` flag actually
// accepts ("0-4 or P0-P4"), not the invented "High"/"Medium"/"Low" scale
// schema.Issue.Priority's doc comment used to advertise [review finding A-33].
func TestPriorityVocabulary_NonEmptyAndMatchesRealBDPriorities(t *testing.T) {
	if len(PriorityVocabulary) == 0 {
		t.Fatal("PriorityVocabulary must be non-empty")
	}
	want := map[string]bool{"P0": true, "P1": true, "P2": true, "P3": true, "P4": true}
	got := map[string]bool{}
	for _, v := range PriorityVocabulary {
		got[v] = true
	}
	for w := range want {
		if !got[w] {
			t.Errorf("PriorityVocabulary missing bd priority %q", w)
		}
	}
	for g := range got {
		if !want[g] {
			t.Errorf("PriorityVocabulary has unexpected entry %q not among bd's real priority values", g)
		}
	}
}

// ----------------------------------------------------------------------
// List (bead pg2-2j5ac.28.1)
// ----------------------------------------------------------------------

func TestBackend_List_ReadyExpr_AppendsJSONAndUnlimitedLimit(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		if args[0] != "ready" {
			t.Fatalf("unexpected op: %v", args)
		}
		if !argsEndWith(args, "--json", "--limit", "0") {
			t.Fatalf("args = %v, want --json --limit 0 appended by the backend itself", args)
		}
		return `{"data":[{"id":"tp-1","title":"a","status":"open","priority":1}],"schema_version":1}`, nil
	}}
	b := New(fr)

	got, err := b.List(context.Background(), []string{"ready"}, false, nil)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got.Entities) != 1 || got.Entities[0].ID != "tp-1" {
		t.Fatalf("Entities = %+v", got.Entities)
	}
	if len(got.PresentIDs) != 1 || got.PresentIDs[0] != "tp-1" {
		t.Fatalf("PresentIDs = %+v", got.PresentIDs)
	}
	if got.Cursor != nil {
		t.Fatalf("Cursor = %v, want nil (always null)", got.Cursor)
	}
	if got.Truncated {
		t.Fatal("Truncated = true, want false")
	}
}

func TestBackend_List_ListExprWithFlags(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		if args[0] != "list" {
			t.Fatalf("unexpected op: %v", args)
		}
		if !containsArg(args, "--status") || !containsArg(args, "open") {
			t.Fatalf("args = %v, want the full argv from the query expression preserved", args)
		}
		return `{"data":[],"schema_version":1}`, nil
	}}
	b := New(fr)

	got, err := b.List(context.Background(), []string{"list --status open"}, false, nil)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got.Entities) != 0 {
		t.Fatalf("Entities = %+v, want none", got.Entities)
	}
}

func TestBackend_List_MultipleExpressions_UnionDeduplicated(t *testing.T) {
	calls := 0
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		calls++
		if args[0] == "ready" {
			return `{"data":[{"id":"tp-1","title":"a","status":"open"},{"id":"tp-2","title":"b","status":"open"}],"schema_version":1}`, nil
		}
		return `{"data":[{"id":"tp-2","title":"b","status":"open"}],"schema_version":1}`, nil
	}}
	b := New(fr)

	got, err := b.List(context.Background(), []string{"ready", "list --label focus"}, false, nil)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2 (one per expression)", calls)
	}
	if len(got.Entities) != 2 {
		t.Fatalf("Entities = %+v, want exactly 2 after dedup by id (tp-2 appeared in both expressions)", got.Entities)
	}
}

func TestBackend_List_IDsOnly_OmitsEntities(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		return `{"data":[{"id":"tp-1","title":"a","status":"open"}],"schema_version":1}`, nil
	}}
	b := New(fr)

	got, err := b.List(context.Background(), []string{"ready"}, true, nil)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got.Entities) != 0 {
		t.Fatalf("Entities = %+v, want empty when ids_only is true", got.Entities)
	}
	if len(got.PresentIDs) != 1 || got.PresentIDs[0] != "tp-1" {
		t.Fatalf("PresentIDs = %+v, want present_ids populated regardless of ids_only", got.PresentIDs)
	}
}

func TestBackend_List_DisallowedFirstToken_IsUnavailable(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		t.Fatal("bd must not be invoked for a disallowed query expression")
		return "", nil
	}}
	b := New(fr)

	_, err := b.List(context.Background(), []string{"close tp-1"}, false, nil)
	if !errors.Is(err, scriptout.ErrUnavailable) {
		t.Fatalf("err = %v, want errors.Is(err, ErrUnavailable) — a disallowed first token is a config-authoring problem", err)
	}
}

func TestParseBDListExpr_AllowsReadyAndList(t *testing.T) {
	if _, err := parseBDListExpr("ready"); err != nil {
		t.Fatalf("ready: %v", err)
	}
	if _, err := parseBDListExpr("list --status open"); err != nil {
		t.Fatalf("list --status open: %v", err)
	}
}

// ----------------------------------------------------------------------
// Update / Close / Deps (bead pg2-2j5ac.28.3)
// ----------------------------------------------------------------------

func TestBackend_Update_AppliesAllFieldsInOneCall(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		if args[0] != "update" {
			t.Fatalf("unexpected op: %v", args)
		}
		for _, want := range []string{"--set-metadata", "flag=true", "--add-label", "urgent", "--remove-label", "stale", "--priority", "P1", "--title", "new title", "--description", "new desc"} {
			if !containsArg(args, want) {
				t.Fatalf("args = %v, missing %q", args, want)
			}
		}
		if !argsEndWith(args, "--json", "--", "tp-1") {
			t.Fatalf("expected --json then a literal id positional after \"--\", got %v", args)
		}
		return `{"data":[{"id":"tp-1","title":"new title","description":"new desc","status":"open","priority":1,"labels":["urgent"]}],"schema_version":1}`, nil
	}}
	b := New(fr)
	got, err := b.Update(context.Background(), "tp-1", issue.IssueUpdateFields{
		Metadata:     map[string]string{"flag": "true"},
		AddLabels:    []string{"urgent"},
		RemoveLabels: []string{"stale"},
		Priority:     "P1",
		Title:        "new title",
		Description:  "new desc",
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got.Title != "new title" || got.Description != "new desc" {
		t.Fatalf("got %+v", got)
	}
}

// TestBackend_Update_ReopenClearsAssigneeInOneCall pins pg2-1pt7r: a reopen
// (Status "open") with ClearAssignee is ONE bd update carrying both
// --status open and --assignee= — never two calls, since a status-only
// reopen leaves the previous claimant on the bead.
func TestBackend_Update_ReopenClearsAssigneeInOneCall(t *testing.T) {
	calls := 0
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		calls++
		if args[0] != "update" {
			t.Fatalf("unexpected op: %v", args)
		}
		if !containsArg(args, "--assignee=") {
			t.Fatalf("args = %v, missing the single-token --assignee=", args)
		}
		for i, a := range args {
			if a == "--status" && (i+1 >= len(args) || args[i+1] != "open") {
				t.Fatalf("--status must be followed by open, got %v", args)
			}
		}
		if !containsArg(args, "--status") {
			t.Fatalf("args = %v, missing --status", args)
		}
		return `{"data":[{"id":"tp-1","title":"t","status":"open","priority":2}],"schema_version":1}`, nil
	}}
	b := New(fr)
	if _, err := b.Update(context.Background(), "tp-1", issue.IssueUpdateFields{
		Status: "open", ClearAssignee: true, Metadata: map[string]string{"head_sha": "abc"},
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if calls != 1 {
		t.Fatalf("bd invoked %d times, want exactly 1", calls)
	}
}

// TestBackend_Update_ClearDeferInSameCall pins pg2-vhs3e: ClearDefer is bd's
// single-token --defer= (empty clears the deferral) in the SAME update as the
// reopen, never a second call, since a reopen that keeps defer_until stays
// hidden from `bd ready` until the old deferral expires.
func TestBackend_Update_ClearDeferInSameCall(t *testing.T) {
	calls := 0
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		calls++
		if !containsArg(args, "--defer=") {
			t.Fatalf("args = %v, missing the single-token --defer=", args)
		}
		if !containsArg(args, "--assignee=") || !containsArg(args, "--status") {
			t.Fatalf("args = %v, want the reopen (--status, --assignee=) in the same call", args)
		}
		return `{"data":[{"id":"tp-1","title":"t","status":"open","priority":2}],"schema_version":1}`, nil
	}}
	b := New(fr)
	if _, err := b.Update(context.Background(), "tp-1", issue.IssueUpdateFields{
		Status: "open", ClearAssignee: true, ClearDefer: true,
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if calls != 1 {
		t.Fatalf("bd invoked %d times, want exactly 1", calls)
	}
}

// TestBackend_Update_DeferUntilPassesSingleToken pins INV-DEFER-1: DeferUntil
// is bd's single-token --defer=<time> in the same update call.
func TestBackend_Update_DeferUntilPassesSingleToken(t *testing.T) {
	calls := 0
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		calls++
		if !containsArg(args, "--defer=+2h") {
			t.Fatalf("args = %v, missing the single-token --defer=+2h", args)
		}
		return `{"data":[{"id":"tp-1","title":"t","status":"open","priority":2}],"schema_version":1}`, nil
	}}
	b := New(fr)
	if _, err := b.Update(context.Background(), "tp-1", issue.IssueUpdateFields{DeferUntil: " +2h "}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if calls != 1 {
		t.Fatalf("bd invoked %d times, want exactly 1", calls)
	}
}

// TestBackend_Update_DeferUntilWithClearDeferRefused pins INV-DEFER-1: both
// set and clear is invalid_argument and never reaches bd.
func TestBackend_Update_DeferUntilWithClearDeferRefused(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		t.Fatalf("bd must not run, got %v", args)
		return "", nil
	}}
	_, err := New(fr).Update(context.Background(), "tp-1", issue.IssueUpdateFields{DeferUntil: "+2h", ClearDefer: true})
	if err == nil || !strings.Contains(err.Error(), "mutually exclusive") {
		t.Fatalf("err = %v, want mutually exclusive refusal", err)
	}
}

// releaseClaimRunner answers `show` with an in_progress bead held by "dead"
// whose lease expires at leaseExpires, and records every `update` argv.
func releaseClaimRunner(leaseExpires string, updates *[][]string) *fakeRunner {
	return &fakeRunner{handle: func(args []string) (string, error) {
		if len(args) > 0 && args[0] == "show" {
			return `{"data":[{"id":"tp-1","title":"t","status":"in_progress","assignee":"dead","lease_expires_at":"` + leaseExpires + `","priority":2}],"schema_version":1}`, nil
		}
		*updates = append(*updates, args)
		return `{"data":[{"id":"tp-1","title":"t","status":"open","priority":2}],"schema_version":1}`, nil
	}}
}

// TestBackend_Update_ReleaseExpiredClaim_GuardsExpiredHolder pins pg2-9rq3r:
// with ReleaseExpiredClaim, an in_progress bead whose holder's lease expired
// is released with bd's compare-and-swap guard on that exact holder and
// status, in the same update as the reopen.
func TestBackend_Update_ReleaseExpiredClaim_GuardsExpiredHolder(t *testing.T) {
	var updates [][]string
	b := New(releaseClaimRunner("2020-01-01T00:00:00Z", &updates))
	if _, err := b.Update(context.Background(), "tp-1", issue.IssueUpdateFields{
		Status: "open", ClearAssignee: true, ReleaseExpiredClaim: true,
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if len(updates) != 1 {
		t.Fatalf("update calls = %v, want exactly one", updates)
	}
	joined := strings.Join(updates[0], " ")
	for _, want := range []string{"--if-assignee dead", "--if-status in_progress", "--assignee=", "--status open"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("update args = %q, missing %q", joined, want)
		}
	}
}

// TestBackend_Update_ReleaseExpiredClaim_NeverGuardsLiveLease: a live lease is
// not stolen. The update carries no guard flags, so bd's own refusal is the
// outcome.
func TestBackend_Update_ReleaseExpiredClaim_NeverGuardsLiveLease(t *testing.T) {
	for name, lease := range map[string]string{
		"live":        time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
		"missing":     "",
		"unparseable": "soon",
	} {
		t.Run(name, func(t *testing.T) {
			var updates [][]string
			b := New(releaseClaimRunner(lease, &updates))
			if _, err := b.Update(context.Background(), "tp-1", issue.IssueUpdateFields{
				Status: "open", ClearAssignee: true, ReleaseExpiredClaim: true,
			}); err != nil {
				t.Fatalf("Update: %v", err)
			}
			if len(updates) != 1 || containsArg(updates[0], "--if-assignee") || containsArg(updates[0], "--if-status") {
				t.Fatalf("updates = %v, want one unguarded update", updates)
			}
		})
	}
}

// TestBackend_Update_ReleaseExpiredClaim_RequiresClearAssignee: the flag is
// meaningless without ClearAssignee and is refused before any bd call.
func TestBackend_Update_ReleaseExpiredClaim_RequiresClearAssignee(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		t.Fatalf("bd must not run, got %v", args)
		return "", nil
	}}
	_, err := New(fr).Update(context.Background(), "tp-1", issue.IssueUpdateFields{Status: "open", ReleaseExpiredClaim: true})
	if err == nil {
		t.Fatal("Update succeeded, want invalid_argument")
	}
}

// TestBackend_Update_ReleaseClaimFrom_GuardsNamedHolderEvenWithLiveLease: the
// caller names the holder it observed; the update carries the compare-and-swap
// guard on that holder and in_progress whatever the lease says, and does no
// pre-read.
func TestBackend_Update_ReleaseClaimFrom_GuardsNamedHolderEvenWithLiveLease(t *testing.T) {
	var updates [][]string
	live := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	b := New(releaseClaimRunner(live, &updates))
	if _, err := b.Update(context.Background(), "tp-1", issue.IssueUpdateFields{
		Status: "open", ClearAssignee: true, ReleaseClaimFrom: "holder-9",
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if len(updates) != 1 {
		t.Fatalf("update calls = %v, want exactly one", updates)
	}
	joined := strings.Join(updates[0], " ")
	for _, want := range []string{"--if-assignee holder-9", "--if-status in_progress", "--assignee=", "--status open"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("update args = %q, missing %q", joined, want)
		}
	}
}

// TestBackend_Update_ReleaseClaimFrom_RejectsBadCombinations: the field needs
// ClearAssignee and excludes ReleaseExpiredClaim, refused before any bd call.
func TestBackend_Update_ReleaseClaimFrom_RejectsBadCombinations(t *testing.T) {
	for name, f := range map[string]issue.IssueUpdateFields{
		"no clear_assignee":    {Status: "open", ReleaseClaimFrom: "h"},
		"with expired-release": {Status: "open", ClearAssignee: true, ReleaseClaimFrom: "h", ReleaseExpiredClaim: true},
	} {
		t.Run(name, func(t *testing.T) {
			fr := &fakeRunner{handle: func(args []string) (string, error) {
				t.Fatalf("bd must not run, got %v", args)
				return "", nil
			}}
			if _, err := New(fr).Update(context.Background(), "tp-1", f); err == nil {
				t.Fatal("Update succeeded, want invalid_argument")
			}
		})
	}
}

func TestBackend_Update_OmitsUnsetFields(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		for _, flag := range []string{"--set-metadata", "--add-label", "--remove-label", "--priority", "--title", "--description", "--status", "--assignee=", "--defer="} {
			if containsArg(args, flag) {
				t.Fatalf("did not expect %s in args when unset, got %v", flag, args)
			}
		}
		return `{"data":[{"id":"tp-1","title":"t","status":"open","priority":2}],"schema_version":1}`, nil
	}}
	b := New(fr)
	if _, err := b.Update(context.Background(), "tp-1", issue.IssueUpdateFields{}); err != nil {
		t.Fatalf("Update: %v", err)
	}
}

func TestBackend_Update_EmptyID(t *testing.T) {
	fr := &fakeRunner{}
	b := New(fr)
	_, err := b.Update(context.Background(), "  ", issue.IssueUpdateFields{Title: "x"})
	if len(fr.calls) != 0 {
		t.Fatalf("expected no bd invocation for an invalid call, got %v", fr.calls)
	}
	if !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Fatalf("err = %v, want errors.Is(err, ErrInvalidArgument)", err)
	}
}

func TestBackend_Update_NotFound_ViaStderrOnlyFailure(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		return "", errors.New(`bd update --title x --json -- tp-zzz: exit status 1: Error resolving tp-zzz: no issue found matching "tp-zzz"`)
	}}
	b := New(fr)
	_, err := b.Update(context.Background(), "tp-zzz", issue.IssueUpdateFields{Title: "x"})
	if !errors.Is(err, scriptout.ErrNotFound) {
		t.Fatalf("err = %v, want errors.Is(err, ErrNotFound)", err)
	}
}

func TestBackend_Close_Success(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		if args[0] != "close" {
			t.Fatalf("unexpected op: %v", args)
		}
		if !containsArg(args, "--reason") || !containsArg(args, "done here") {
			t.Fatalf("expected --reason \"done here\" in args, got %v", args)
		}
		if !argsEndWith(args, "--json", "--", "tp-1") {
			t.Fatalf("expected --json then a literal id positional after \"--\", got %v", args)
		}
		return `{"data":[{"id":"tp-1","title":"t","status":"closed","close_reason":"done here"}],"schema_version":1}`, nil
	}}
	b := New(fr)
	if err := b.Close(context.Background(), "tp-1", "done here"); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestBackend_Close_NeverForces_CloseForceDoes(t *testing.T) {
	var got [][]string
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		got = append(got, args)
		return `{"data":[{"id":"tp-1","title":"t","status":"closed"}],"schema_version":1}`, nil
	}}
	b := New(fr)
	if err := b.Close(context.Background(), "tp-1", "r"); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := b.CloseForce(context.Background(), "tp-1", "r"); err != nil {
		t.Fatalf("CloseForce: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("calls = %v", got)
	}
	if containsArg(got[0], "--force") {
		t.Fatalf("a plain Close must not pass --force: %v", got[0])
	}
	if !containsArg(got[1], "--force") || !argsEndWith(got[1], "--json", "--", "tp-1") {
		t.Fatalf("CloseForce must pass --force before the -- terminator: %v", got[1])
	}
	if err := b.CloseForce(context.Background(), " ", "r"); !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Fatalf("CloseForce(empty id) = %v, want ErrInvalidArgument", err)
	}
}

func TestBackend_Close_OmitsReasonWhenEmpty(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		if containsArg(args, "--reason") {
			t.Fatalf("did not expect --reason in args when empty, got %v", args)
		}
		return `{"data":[{"id":"tp-1","title":"t","status":"closed"}],"schema_version":1}`, nil
	}}
	b := New(fr)
	if err := b.Close(context.Background(), "tp-1", ""); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestBackend_Close_EmptyID(t *testing.T) {
	fr := &fakeRunner{}
	b := New(fr)
	err := b.Close(context.Background(), "  ", "reason")
	if len(fr.calls) != 0 {
		t.Fatalf("expected no bd invocation for an invalid call, got %v", fr.calls)
	}
	if !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Fatalf("err = %v, want errors.Is(err, ErrInvalidArgument)", err)
	}
}

func TestBackend_Close_NotFound_ViaStderrOnlyFailure(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		return "", errors.New(`bd close --reason x --json -- tp-zzz: exit status 1: Error resolving tp-zzz: no issue found matching "tp-zzz"`)
	}}
	b := New(fr)
	err := b.Close(context.Background(), "tp-zzz", "x")
	if !errors.Is(err, scriptout.ErrNotFound) {
		t.Fatalf("err = %v, want errors.Is(err, ErrNotFound)", err)
	}
}

func TestBackend_Deps_EmptyID(t *testing.T) {
	fr := &fakeRunner{}
	b := New(fr)
	_, err := b.Deps(context.Background(), "  ", issue.DepsQuery{})
	if len(fr.calls) != 0 {
		t.Fatalf("expected no bd invocation for an invalid call, got %v", fr.calls)
	}
	if !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Fatalf("err = %v, want errors.Is(err, ErrInvalidArgument)", err)
	}
}

// TestBackend_Deps_RecursiveBlocksOnly_IDsOnly proves Deps walks the
// blocks-only chain recursively (tp-1 blocked-by tp-2 blocked-by tp-3) and
// filters to dependency_type "blocks" via `--type blocks`, matching
// bd's own vocabulary rather than pulling in unrelated edge types.
func TestBackend_Deps_RecursiveBlocksOnly_IDsOnly(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		if args[0] != "dep" || args[1] != "list" {
			t.Fatalf("unexpected op: %v", args)
		}
		if !containsArg(args, "--type") || !containsArg(args, "blocks") {
			t.Fatalf("expected --type blocks in args, got %v", args)
		}
		id := args[len(args)-1]
		if !argsEndWith(args, "--json", "--", id) {
			t.Fatalf("expected --json then a literal id positional after \"--\", got %v", args)
		}
		switch id {
		case "tp-1":
			return `{"data":[{"id":"tp-2","title":"b","status":"open","dependency_type":"blocks"}],"schema_version":1}`, nil
		case "tp-2":
			return `{"data":[{"id":"tp-3","title":"c","status":"open","dependency_type":"blocks"}],"schema_version":1}`, nil
		case "tp-3":
			return `{"data":[],"schema_version":1}`, nil
		}
		t.Fatalf("unexpected id: %q", id)
		return "", nil
	}}
	b := New(fr)
	got, err := b.Deps(context.Background(), "tp-1", issue.DepsQuery{})
	if err != nil {
		t.Fatalf("Deps: %v", err)
	}
	wantEdges := []schema.IssueDepsEdge{{From: "tp-1", To: "tp-2", Type: "blocks"}, {From: "tp-2", To: "tp-3", Type: "blocks"}}
	if !slices.Equal(got.Edges, wantEdges) {
		t.Fatalf("Edges = %+v, want %+v", got.Edges, wantEdges)
	}
	if len(got.IDs) != 2 {
		t.Fatalf("IDs = %+v, want exactly [tp-2 tp-3]", got.IDs)
	}
	want := map[string]bool{"tp-2": true, "tp-3": true}
	for _, id := range got.IDs {
		if !want[id] {
			t.Fatalf("unexpected id %q in IDs = %+v", id, got.IDs)
		}
	}
	if len(got.Entities) != 0 {
		t.Fatalf("Entities = %+v, want empty when full=false", got.Entities)
	}
}

// TestBackend_Deps_Full_PopulatesEntities proves full=true additionally
// populates Entities with the full schema.Issue shape for each id.
func TestBackend_Deps_Full_PopulatesEntities(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		id := args[len(args)-1]
		if id == "tp-1" {
			return `{"data":[{"id":"tp-2","title":"blocker","status":"open","priority":1,"dependency_type":"blocks"}],"schema_version":1}`, nil
		}
		return `{"data":[],"schema_version":1}`, nil
	}}
	b := New(fr)
	got, err := b.Deps(context.Background(), "tp-1", issue.DepsQuery{Full: true})
	if err != nil {
		t.Fatalf("Deps: %v", err)
	}
	if len(got.Entities) != 1 || got.Entities[0].ID != "tp-2" || got.Entities[0].Title != "blocker" {
		t.Fatalf("Entities = %+v", got.Entities)
	}
}

// TestBackend_Deps_NoDependencies_EmptyResult proves a leaf issue with no
// blockers answers an empty (never error) result.
func TestBackend_Deps_NoDependencies_EmptyResult(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		return `{"data":[],"schema_version":1}`, nil
	}}
	b := New(fr)
	got, err := b.Deps(context.Background(), "tp-1", issue.DepsQuery{})
	if err != nil {
		t.Fatalf("Deps: %v", err)
	}
	if len(got.IDs) != 0 {
		t.Fatalf("IDs = %+v, want empty", got.IDs)
	}
	if got.Edges == nil || len(got.Edges) != 0 {
		t.Fatalf("Edges = %#v, want a non-nil empty list", got.Edges)
	}
}

// TestBackend_Deps_BlockingDirectionDepthOneMultiType proves direction
// blocking asks bd for --direction up and reports each edge from the
// dependent to the given issue, that depth 1 stops after the root's edges,
// and that each requested type is its own bd call.
func TestBackend_Deps_BlockingDirectionDepthOneMultiType(t *testing.T) {
	var calls [][]string
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		calls = append(calls, args)
		typ := args[slices.Index(args, "--type")+1]
		if typ == "blocks" {
			return `{"data":[{"id":"tp-2","title":"b","status":"open","dependency_type":"blocks"}],"schema_version":1}`, nil
		}
		return `{"data":[{"id":"tp-3","title":"c","status":"open","dependency_type":"related"}],"schema_version":1}`, nil
	}}
	got, err := New(fr).Deps(context.Background(), "tp-1", issue.DepsQuery{
		Types: []string{"blocks", "related"}, Direction: issue.DepsDirectionBlocking, Depth: issue.DepsDepthOne,
	})
	if err != nil {
		t.Fatalf("Deps: %v", err)
	}
	if len(calls) != 2 {
		t.Fatalf("bd calls = %v, want one per type and no recursion", calls)
	}
	for _, c := range calls {
		if i := slices.Index(c, "--direction"); i < 0 || c[i+1] != "up" {
			t.Fatalf("call %v lacks --direction up", c)
		}
	}
	wantEdges := []schema.IssueDepsEdge{{From: "tp-2", To: "tp-1", Type: "blocks"}, {From: "tp-3", To: "tp-1", Type: "related"}}
	if !slices.Equal(got.Edges, wantEdges) || !slices.Equal(got.IDs, []string{"tp-2", "tp-3"}) {
		t.Fatalf("IDs = %v Edges = %+v", got.IDs, got.Edges)
	}
}

func TestBackend_Deps_RefusesBadDirection(t *testing.T) {
	_, err := New(&fakeRunner{handle: func([]string) (string, error) { return "", nil }}).Deps(context.Background(), "tp-1", issue.DepsQuery{Direction: "sideways"})
	if !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Fatalf("err = %v, want invalid_argument", err)
	}
}

// TestBackend_Deps_CycleProtection proves a cyclic dependency graph (tp-1
// blocked-by tp-2 blocked-by tp-1) terminates rather than looping forever,
// and never re-includes the root id itself in the result.
func TestBackend_Deps_CycleProtection(t *testing.T) {
	calls := 0
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		calls++
		if calls > 10 {
			t.Fatal("Deps did not terminate on a cyclic dependency graph")
		}
		id := args[len(args)-1]
		if id == "tp-1" {
			return `{"data":[{"id":"tp-2","title":"b","status":"open","dependency_type":"blocks"}],"schema_version":1}`, nil
		}
		return `{"data":[{"id":"tp-1","title":"a","status":"open","dependency_type":"blocks"}],"schema_version":1}`, nil
	}}
	b := New(fr)
	got, err := b.Deps(context.Background(), "tp-1", issue.DepsQuery{})
	if err != nil {
		t.Fatalf("Deps: %v", err)
	}
	if len(got.IDs) != 1 || got.IDs[0] != "tp-2" {
		t.Fatalf("IDs = %+v, want exactly [tp-2] (tp-1 itself must never appear)", got.IDs)
	}
}

func TestParseBDListExpr_RejectsOtherFirstTokens(t *testing.T) {
	for _, expr := range []string{"close tp-1", "update tp-1 --status closed", "", "  "} {
		if _, err := parseBDListExpr(expr); err == nil {
			t.Errorf("parseBDListExpr(%q) = nil error, want a rejection", expr)
		}
	}
}

// TestBackend_List_DeclaresLastCheckedAtFingerprintExclude pins the beads
// backend's volatile-field declaration: every list result (full and
// ids-only) names metadata.last_checked_at, which the umbrella's list
// fingerprint drops before hashing.
func TestBackend_List_DeclaresLastCheckedAtFingerprintExclude(t *testing.T) {
	fr := &fakeRunner{handle: func(args []string) (string, error) {
		return `{"data":[{"id":"tp-1","title":"a","status":"open","priority":1,"metadata":{"last_checked_at":"2026-10-05T00:00:00Z"}}],"schema_version":1}`, nil
	}}
	for _, idsOnly := range []bool{false, true} {
		got, err := New(fr).List(context.Background(), []string{"list"}, idsOnly, nil)
		if err != nil {
			t.Fatalf("List(idsOnly=%v): %v", idsOnly, err)
		}
		if len(got.FingerprintExcludes) != 1 || got.FingerprintExcludes[0] != "metadata.last_checked_at" {
			t.Fatalf("FingerprintExcludes = %v, want [metadata.last_checked_at]", got.FingerprintExcludes)
		}
	}
}

// ----------------------------------------------------------------------
// Children (bead pg2-nd60k)
// ----------------------------------------------------------------------

// childrenRunner answers Children's two bd reads: the parent-existence
// `show` and the `list --parent=...` listing.
func childrenRunner(parentExists bool, listOut string) *fakeRunner {
	return &fakeRunner{handle: func(args []string) (string, error) {
		switch args[0] {
		case "show":
			if !parentExists {
				return `{"data":{"error":"no issues found matching the provided IDs"},"schema_version":1}`,
					errors.New("bd show: exit status 1: no issue found matching")
			}
			return `{"data":[{"id":"tp-1","title":"parent","status":"open","priority":2}],"schema_version":1}`, nil
		case "list":
			return listOut, nil
		}
		return "", fmt.Errorf("unexpected bd call %v", args)
	}}
}

// TestBackend_Children_ListsNonClosedDirectChildren pins the argv (read-only,
// --parent= joined, --limit 0, no --all so closed children stay out) and the
// decoded entities.
func TestBackend_Children_ListsNonClosedDirectChildren(t *testing.T) {
	fr := childrenRunner(true, `{"data":[`+
		`{"id":"tp-1.1","title":"a","status":"open","priority":1,"parent":"tp-1","labels":["x"]},`+
		`{"id":"tp-1.2","title":"b","status":"deferred","priority":2}],"schema_version":1}`)
	got, err := New(fr).Children(context.Background(), "tp-1")
	if err != nil {
		t.Fatalf("Children: %v", err)
	}
	if len(got.Children) != 2 || got.Children[0].ID != "tp-1.1" || got.Children[0].State != "open" ||
		got.Children[1].ID != "tp-1.2" || got.Children[1].State != "deferred" {
		t.Fatalf("Children = %+v", got.Children)
	}
	if len(got.Children[0].Labels) != 1 || got.Children[0].Labels[0] != "x" {
		t.Fatalf("labels not carried: %+v", got.Children[0])
	}
	list := fr.calls[len(fr.calls)-1]
	want := []string{"list", "--parent=tp-1", "--readonly", "--json", "--limit", "0"}
	if strings.Join(list, " ") != strings.Join(want, " ") {
		t.Fatalf("list argv = %v, want %v", list, want)
	}
	if containsArg(list, "--all") {
		t.Fatalf("list argv %v must not pass --all (closed children are excluded)", list)
	}
}

// TestBackend_Children_NoChildrenIsEmptyNonNilList: success with an empty
// array means "no children" and must encode as [], not null.
func TestBackend_Children_NoChildrenIsEmptyNonNilList(t *testing.T) {
	got, err := New(childrenRunner(true, `{"data":[],"schema_version":1}`)).Children(context.Background(), "tp-1")
	if err != nil {
		t.Fatalf("Children: %v", err)
	}
	if got.Children == nil || len(got.Children) != 0 {
		t.Fatalf("Children = %#v, want a non-nil empty slice", got.Children)
	}
}

// TestBackend_Children_UnknownParentIsNotFound: bd list --parent answers an
// empty list for a missing parent, so Children must resolve the parent first
// and answer not_found (which lets the umbrella try the next backend).
func TestBackend_Children_UnknownParentIsNotFound(t *testing.T) {
	fr := childrenRunner(false, `{"data":[],"schema_version":1}`)
	_, err := New(fr).Children(context.Background(), "nope-1")
	if !errors.Is(err, scriptout.ErrNotFound) {
		t.Fatalf("err = %v, want errors.Is(err, ErrNotFound)", err)
	}
	for _, c := range fr.calls {
		if c[0] == "list" {
			t.Fatalf("list must not run for an unknown parent, calls = %v", fr.calls)
		}
	}
}

// TestBackend_Children_FailsClosed: a bd failure or an undecodable payload
// is an error, never an empty (apparently childless) result.
func TestBackend_Children_FailsClosed(t *testing.T) {
	t.Run("list fails", func(t *testing.T) {
		fr := &fakeRunner{handle: func(args []string) (string, error) {
			if args[0] == "show" {
				return `{"data":[{"id":"tp-1","title":"p","status":"open"}],"schema_version":1}`, nil
			}
			return "", errors.New("bd list: exit status 1: connection refused")
		}}
		got, err := New(fr).Children(context.Background(), "tp-1")
		if err == nil || got != nil {
			t.Fatalf("got %+v, err %v; want a nil result and an error", got, err)
		}
	})
	t.Run("list payload undecodable", func(t *testing.T) {
		got, err := New(childrenRunner(true, `{"data":{"not":"an array"},"schema_version":1}`)).Children(context.Background(), "tp-1")
		if err == nil || got != nil {
			t.Fatalf("got %+v, err %v; want a nil result and an error", got, err)
		}
	})
	t.Run("empty id", func(t *testing.T) {
		fr := &fakeRunner{}
		_, err := New(fr).Children(context.Background(), " ")
		if !errors.Is(err, scriptout.ErrInvalidArgument) || len(fr.calls) != 0 {
			t.Fatalf("err = %v, calls = %v; want invalid_argument and no bd call", err, fr.calls)
		}
	})
}

// TestBackend_Children_IDLooksLikeBDFlag: the id travels as the value of
// --parent=, so a flag-shaped id cannot be read as a bd flag.
func TestBackend_Children_IDLooksLikeBDFlag(t *testing.T) {
	fr := childrenRunner(true, `{"data":[],"schema_version":1}`)
	if _, err := New(fr).Children(context.Background(), "--all"); err != nil {
		t.Fatalf("Children: %v", err)
	}
	list := fr.calls[len(fr.calls)-1]
	if !containsArg(list, "--parent=--all") || containsArg(list, "--all") {
		t.Fatalf("list argv = %v, want the id only inside --parent=--all", list)
	}
}

// TestBackend_Show_CreatedAt locks in bead pg2-2j5ac.44.2: bd's created_at
// is carried onto schema.Issue.CreatedAt unparsed, and an issue without one
// leaves it empty.
func TestBackend_Show_CreatedAt(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
	}{
		{"present", `"created_at":"2026-01-01T00:00:00Z",`, "2026-01-01T00:00:00Z"},
		{"absent", ``, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fr := &fakeRunner{handle: func(args []string) (string, error) {
				return `{"data":[{"id":"tp-1","title":"t",` + tc.body + `"status":"open","priority":1}],"schema_version":1}`, nil
			}}
			got, err := New(fr).Show(context.Background(), "tp-1")
			if err != nil {
				t.Fatalf("Show: %v", err)
			}
			if got.CreatedAt != tc.want {
				t.Fatalf("CreatedAt = %q, want %q", got.CreatedAt, tc.want)
			}
		})
	}
}

// TestBackend_Show_DeferUntil: bd's defer_until is carried onto
// schema.Issue.DeferUntil unparsed, and an issue without one leaves it empty.
func TestBackend_Show_DeferUntil(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
	}{
		{"present", `"defer_until":"2026-12-20T00:00:00Z",`, "2026-12-20T00:00:00Z"},
		{"absent", ``, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fr := &fakeRunner{handle: func(args []string) (string, error) {
				return `{"data":[{"id":"tp-1","title":"t",` + tc.body + `"status":"open","priority":1}],"schema_version":1}`, nil
			}}
			got, err := New(fr).Show(context.Background(), "tp-1")
			if err != nil {
				t.Fatalf("Show: %v", err)
			}
			if got.DeferUntil != tc.want {
				t.Fatalf("DeferUntil = %q, want %q", got.DeferUntil, tc.want)
			}
		})
	}
}

// A budget denial from the runner is the retryable wire error unavailable,
// whatever wraps it, with the pinned message.
func TestBackend_BudgetDeniedIsRetryableUnavailable(t *testing.T) {
	fr := &fakeRunner{handle: func([]string) (string, error) {
		return "", fmt.Errorf("runner: %w", budget.ErrDenied)
	}}
	err := New(fr).Comment(context.Background(), "x-1", "hello")
	if !errors.Is(err, scriptout.ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	if code := scriptout.CodeForError(err); code != "unavailable" {
		t.Errorf("wire code = %q, want unavailable", code)
	}
	msg := strings.TrimPrefix(err.Error(), scriptout.ErrUnavailable.Error()+": ")
	if !strings.HasPrefix(msg, "bd budget denied (retryable): ") {
		t.Errorf("message = %q, want it to start with %q", msg, "bd budget denied (retryable): ")
	}
}
