package issue

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// fakeProvider is a mock Provider used to assert (a) that it satisfies the
// Provider interface's method set (a compile-time assertion, below), and
// (b) that NewDispatchTable wires each op to the right method and passes
// args/results/errors straight through.
type fakeProvider struct {
	showFn       func(ctx context.Context, id string) (*schema.Issue, error)
	createFn     func(ctx context.Context, input IssueInput) (*schema.Issue, error)
	commentFn    func(ctx context.Context, id, body string) error
	transitionFn func(ctx context.Context, id, targetState string) error
	listFn       func(ctx context.Context, query schema.QueryExpr, idsOnly bool, cursor json.RawMessage) (*schema.IssueListResult, error)
	updateFn     func(ctx context.Context, id string, fields IssueUpdateFields) (*schema.Issue, error)
	closeFn      func(ctx context.Context, id, reason string) error
	depsFn       func(ctx context.Context, id string, q DepsQuery) (*schema.IssueDepsResult, error)
}

var _ Provider = (*fakeProvider)(nil)

func (f *fakeProvider) Show(ctx context.Context, id string) (*schema.Issue, error) {
	return f.showFn(ctx, id)
}

func (f *fakeProvider) Create(ctx context.Context, input IssueInput) (*schema.Issue, error) {
	return f.createFn(ctx, input)
}

func (f *fakeProvider) Comment(ctx context.Context, id, body string) error {
	return f.commentFn(ctx, id, body)
}

func (f *fakeProvider) Transition(ctx context.Context, id, targetState string) error {
	return f.transitionFn(ctx, id, targetState)
}

func (f *fakeProvider) List(ctx context.Context, query schema.QueryExpr, idsOnly bool, cursor json.RawMessage) (*schema.IssueListResult, error) {
	return f.listFn(ctx, query, idsOnly, cursor)
}

func (f *fakeProvider) Update(ctx context.Context, id string, fields IssueUpdateFields) (*schema.Issue, error) {
	return f.updateFn(ctx, id, fields)
}

func (f *fakeProvider) Close(ctx context.Context, id, reason string) error {
	return f.closeFn(ctx, id, reason)
}

func (f *fakeProvider) Deps(ctx context.Context, id string, q DepsQuery) (*schema.IssueDepsResult, error) {
	return f.depsFn(ctx, id, q)
}

// fakeProviderWithAuth additionally implements pkg/provider.AuthChecker, to
// exercise NewDispatchTable's type-check-asserted auth_status entry.
type fakeProviderWithAuth struct {
	fakeProvider
	checkAuthFn func(ctx context.Context) error
}

func (f *fakeProviderWithAuth) CheckAuth(ctx context.Context) error {
	return f.checkAuthFn(ctx)
}

func TestNewDispatchTable_Show(t *testing.T) {
	want := &schema.Issue{ID: "issue-1", Title: "hello", State: "open"}
	p := &fakeProvider{
		showFn: func(ctx context.Context, id string) (*schema.Issue, error) {
			if id != "issue-1" {
				t.Fatalf("id = %q, want issue-1", id)
			}
			return want, nil
		},
	}
	table := NewDispatchTable(p)
	entry, ok := table["show"]
	if !ok {
		t.Fatal(`table["show"] missing`)
	}
	result, err := entry.Handle(context.Background(), json.RawMessage(`{"id":"issue-1"}`))
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	got, ok := result.(*schema.Issue)
	if !ok || got.ID != "issue-1" || got.Title != "hello" {
		t.Fatalf("result = %#v", result)
	}
}

func TestNewDispatchTable_Show_NotFoundPassesThroughUnwrapped(t *testing.T) {
	sentinelErr := scriptout.WrapError(scriptout.ErrNotFound, "issue issue-404 not found")
	p := &fakeProvider{
		showFn: func(ctx context.Context, id string) (*schema.Issue, error) {
			return nil, sentinelErr
		},
	}
	table := NewDispatchTable(p)
	_, err := table["show"].Handle(context.Background(), json.RawMessage(`{"id":"issue-404"}`))
	if !errors.Is(err, scriptout.ErrNotFound) {
		t.Fatalf("err = %v, want errors.Is(err, ErrNotFound)", err)
	}
}

func TestNewDispatchTable_Create(t *testing.T) {
	p := &fakeProvider{
		createFn: func(ctx context.Context, input IssueInput) (*schema.Issue, error) {
			if input.Title != "new issue" || input.Priority != "High" || input.IssueType != "Bug" {
				t.Fatalf("input = %#v", input)
			}
			if len(input.Labels) != 2 || input.Labels[0] != "a" || input.Labels[1] != "b" {
				t.Fatalf("input.Labels = %#v", input.Labels)
			}
			return &schema.Issue{ID: "issue-2", Title: input.Title, State: "open", Priority: input.Priority, IssueType: input.IssueType, Labels: input.Labels}, nil
		},
	}
	table := NewDispatchTable(p)
	entry := table["create"]
	result, err := entry.Handle(context.Background(), json.RawMessage(`{"title":"new issue","priority":"High","issue_type":"Bug","labels":["a","b"]}`))
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	got, ok := result.(*schema.Issue)
	if !ok || got.ID != "issue-2" || got.Title != "new issue" {
		t.Fatalf("result = %#v", result)
	}
}

func TestNewDispatchTable_Comment(t *testing.T) {
	var gotID, gotBody string
	p := &fakeProvider{
		commentFn: func(ctx context.Context, id, body string) error {
			gotID, gotBody = id, body
			return nil
		},
	}
	table := NewDispatchTable(p)
	entry := table["comment"]
	result, err := entry.Handle(context.Background(), json.RawMessage(`{"id":"issue-1","body":"a comment"}`))
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if result != nil {
		t.Fatalf("result = %#v, want nil (Comment reports no value of its own)", result)
	}
	if gotID != "issue-1" || gotBody != "a comment" {
		t.Fatalf("id=%q body=%q", gotID, gotBody)
	}
}

func TestNewDispatchTable_Comment_NotFoundPassesThroughUnwrapped(t *testing.T) {
	sentinelErr := scriptout.WrapError(scriptout.ErrNotFound, "issue issue-404 not found")
	p := &fakeProvider{
		commentFn: func(ctx context.Context, id, body string) error {
			return sentinelErr
		},
	}
	table := NewDispatchTable(p)
	_, err := table["comment"].Handle(context.Background(), json.RawMessage(`{"id":"issue-404","body":"x"}`))
	if !errors.Is(err, scriptout.ErrNotFound) {
		t.Fatalf("err = %v, want errors.Is(err, ErrNotFound)", err)
	}
}

func TestNewDispatchTable_Transition(t *testing.T) {
	var gotID, gotState string
	p := &fakeProvider{
		transitionFn: func(ctx context.Context, id, targetState string) error {
			gotID, gotState = id, targetState
			return nil
		},
	}
	table := NewDispatchTable(p)
	entry := table["transition"]
	result, err := entry.Handle(context.Background(), json.RawMessage(`{"id":"issue-1","target_state":"Done"}`))
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if result != nil {
		t.Fatalf("result = %#v, want nil (Transition reports no value of its own)", result)
	}
	if gotID != "issue-1" || gotState != "Done" {
		t.Fatalf("id=%q targetState=%q", gotID, gotState)
	}
}

func TestNewDispatchTable_Transition_UnrecognizedTargetStateIsProviderError(t *testing.T) {
	// targetState's valid values are declared per-backend via capabilities,
	// never a shared Go enum — this table performs no client-side
	// vocabulary validation of its own; an unrecognized value is entirely
	// the concrete Provider's own well-formed error to report, and this
	// table must pass it through unwrapped rather than reject the call
	// itself before ever invoking Transition.
	vocabErr := scriptout.WrapError(scriptout.ErrUnavailable, `target state "bogus" not in vocabulary`)
	called := false
	p := &fakeProvider{
		transitionFn: func(ctx context.Context, id, targetState string) error {
			called = true
			return vocabErr
		},
	}
	table := NewDispatchTable(p)
	_, err := table["transition"].Handle(context.Background(), json.RawMessage(`{"id":"issue-1","target_state":"bogus"}`))
	if !called {
		t.Fatal("Transition was never invoked; vocabulary must be validated by the provider, not pre-filtered by this table")
	}
	if !errors.Is(err, scriptout.ErrUnavailable) {
		t.Fatalf("err = %v, want errors.Is(err, ErrUnavailable)", err)
	}
	if errors.Is(err, scriptout.ErrNotFound) {
		t.Fatal("a vocabulary mismatch must not be reported as not_found")
	}
}

func TestNewDispatchTable_Show_DecodeFailureIsInvalidArgument(t *testing.T) {
	// A malformed args payload fails scriptout.Decode -- a caller mistake,
	// not backend ill-health -- so NewDispatchTable must classify it as
	// invalid_argument, not unavailable (INV-ERR-2; bug pg2-vmfzp).
	p := &fakeProvider{
		showFn: func(ctx context.Context, id string) (*schema.Issue, error) {
			t.Fatal("Show must not be invoked when args fail to decode")
			return nil, nil
		},
	}
	table := NewDispatchTable(p)
	_, err := table["show"].Handle(context.Background(), json.RawMessage(`{not valid json`))
	if !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Fatalf("err = %v, want errors.Is(err, ErrInvalidArgument)", err)
	}
	if errors.Is(err, scriptout.ErrUnavailable) {
		t.Fatal("a decode failure must not be reported as unavailable")
	}
}

// TestNewDispatchTable_List_ResolvesQueryFromConfig mirrors
// pkg/provider/pr/dispatch_test.go's identical test.
func TestNewDispatchTable_List_ResolvesQueryFromConfig(t *testing.T) {
	var gotQuery schema.QueryExpr
	p := &fakeProvider{
		listFn: func(ctx context.Context, query schema.QueryExpr, idsOnly bool, cursor json.RawMessage) (*schema.IssueListResult, error) {
			gotQuery = query
			return &schema.IssueListResult{Entities: []schema.Issue{{ID: "issue-1"}}, PresentIDs: []string{"issue-1"}}, nil
		},
	}
	table := NewDispatchTable(p)
	ctx := scriptout.WithConfig(context.Background(), json.RawMessage(`{"queries":{"ready":"ready"}}`))
	result, err := table["list"].Handle(ctx, json.RawMessage(`{"query":"ready","cursor":null}`))
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if len(gotQuery) != 1 || gotQuery[0] != "ready" {
		t.Fatalf("query = %#v", gotQuery)
	}
	got, ok := result.(*schema.IssueListResult)
	if !ok || len(got.PresentIDs) != 1 || got.PresentIDs[0] != "issue-1" {
		t.Fatalf("result = %#v", result)
	}
}

// TestNewDispatchTable_List_PassesCursorThrough proves the "list" entry
// decodes a non-null wire cursor into an opaque json.RawMessage and hands
// it to p.List UNCHANGED, rather than discarding it (the 2026-09-18
// operator decision widening this table's prior "decode Cursor *string
// then drop it" shape — mirroring
// pkg/provider/pr/dispatch_test.go's identical bead-pg2-2j5ac.30.6 test):
// only its own Provider decides what a cursor means, so this table must
// not interpret or validate its shape.
func TestNewDispatchTable_List_PassesCursorThrough(t *testing.T) {
	var gotCursor json.RawMessage
	p := &fakeProvider{
		listFn: func(ctx context.Context, query schema.QueryExpr, idsOnly bool, cursor json.RawMessage) (*schema.IssueListResult, error) {
			gotCursor = cursor
			return &schema.IssueListResult{PresentIDs: []string{}}, nil
		},
	}
	table := NewDispatchTable(p)
	ctx := scriptout.WithConfig(context.Background(), json.RawMessage(`{"queries":{"mine":"assignee = currentUser()"}}`))
	if _, err := table["list"].Handle(ctx, json.RawMessage(`{"query":"mine","cursor":{"updated_since":"2026-09-18T00:00:00Z"}}`)); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	var decoded struct {
		UpdatedSince string `json:"updated_since"`
	}
	if err := json.Unmarshal(gotCursor, &decoded); err != nil {
		t.Fatalf("cursor passed to p.List did not decode: %v (raw: %s)", err, gotCursor)
	}
	if decoded.UpdatedSince != "2026-09-18T00:00:00Z" {
		t.Fatalf("cursor = %#v, want the opaque blob passed through unchanged", decoded)
	}
}

// TestNewDispatchTable_List_NilCursorPassesThroughAsNil proves the common
// case (no cursor field on the wire) reaches p.List as a nil
// json.RawMessage — a full/first fetch.
func TestNewDispatchTable_List_NilCursorPassesThroughAsNil(t *testing.T) {
	var gotCursor json.RawMessage
	sawCall := false
	p := &fakeProvider{
		listFn: func(ctx context.Context, query schema.QueryExpr, idsOnly bool, cursor json.RawMessage) (*schema.IssueListResult, error) {
			sawCall = true
			gotCursor = cursor
			return &schema.IssueListResult{PresentIDs: []string{}}, nil
		},
	}
	table := NewDispatchTable(p)
	ctx := scriptout.WithConfig(context.Background(), json.RawMessage(`{"queries":{"mine":"assignee = currentUser()"}}`))
	if _, err := table["list"].Handle(ctx, json.RawMessage(`{"query":"mine"}`)); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if !sawCall {
		t.Fatal("p.List was never called")
	}
	if len(gotCursor) != 0 {
		t.Fatalf("cursor = %s, want empty/nil when the wire request carries no cursor", gotCursor)
	}
}

func TestNewDispatchTable_List_QueryNotRecognized(t *testing.T) {
	p := &fakeProvider{
		listFn: func(ctx context.Context, query schema.QueryExpr, idsOnly bool, cursor json.RawMessage) (*schema.IssueListResult, error) {
			t.Fatal("List must not be invoked for an unrecognized query name")
			return nil, nil
		},
	}
	table := NewDispatchTable(p)
	ctx := scriptout.WithConfig(context.Background(), json.RawMessage(`{"queries":{"ready":"ready"}}`))
	_, err := table["list"].Handle(ctx, json.RawMessage(`{"query":"nonexistent-name"}`))
	if !errors.Is(err, scriptout.ErrQueryNotRecognized) {
		t.Fatalf("err = %v, want errors.Is(err, ErrQueryNotRecognized)", err)
	}
}

func TestNewDispatchTable_List_DecodeFailureIsInvalidArgument(t *testing.T) {
	p := &fakeProvider{
		listFn: func(ctx context.Context, query schema.QueryExpr, idsOnly bool, cursor json.RawMessage) (*schema.IssueListResult, error) {
			t.Fatal("List must not be invoked when args fail to decode")
			return nil, nil
		},
	}
	table := NewDispatchTable(p)
	_, err := table["list"].Handle(context.Background(), json.RawMessage(`{not valid json`))
	if !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Fatalf("err = %v, want errors.Is(err, ErrInvalidArgument)", err)
	}
}

// ----------------------------------------------------------------------
// Update / Close / Deps (bead pg2-2j5ac.28.3)
// ----------------------------------------------------------------------

func TestNewDispatchTable_Update(t *testing.T) {
	var gotID string
	var gotFields IssueUpdateFields
	p := &fakeProvider{
		updateFn: func(ctx context.Context, id string, fields IssueUpdateFields) (*schema.Issue, error) {
			gotID, gotFields = id, fields
			return &schema.Issue{ID: id, Metadata: fields.Metadata}, nil
		},
	}
	table := NewDispatchTable(p)
	entry, ok := table["update"]
	if !ok {
		t.Fatal(`table["update"] missing`)
	}
	result, err := entry.Handle(context.Background(), json.RawMessage(`{"id":"issue-1","fields":{"metadata":{"foo":"bar"},"priority":"P1"}}`))
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if gotID != "issue-1" {
		t.Fatalf("id = %q, want issue-1", gotID)
	}
	if gotFields.Priority != "P1" || gotFields.Metadata["foo"] != "bar" {
		t.Fatalf("fields = %#v", gotFields)
	}
	if gotFields.Status != "" || gotFields.ClearAssignee {
		t.Fatalf("status/clear_assignee must default to unset, got %#v", gotFields)
	}
	// pg2-1pt7r: status + clear_assignee ride the same update op.
	if _, err := entry.Handle(context.Background(), json.RawMessage(`{"id":"issue-1","fields":{"status":"open","clear_assignee":true}}`)); err != nil {
		t.Fatalf("Handle reopen: %v", err)
	}
	if gotFields.Status != "open" || !gotFields.ClearAssignee {
		t.Fatalf("reopen fields = %#v, want Status=open ClearAssignee=true", gotFields)
	}
	if gotFields.ClearDefer {
		t.Fatalf("clear_defer must default to unset, got %#v", gotFields)
	}
	// pg2-vhs3e: clear_defer rides the same update op.
	if _, err := entry.Handle(context.Background(), json.RawMessage(`{"id":"issue-1","fields":{"status":"open","clear_assignee":true,"clear_defer":true}}`)); err != nil {
		t.Fatalf("Handle reopen+clear_defer: %v", err)
	}
	if !gotFields.ClearDefer {
		t.Fatalf("fields = %#v, want ClearDefer=true", gotFields)
	}
	// pg2-9rq3r: release_expired_claim rides the same update op.
	if gotFields.ReleaseExpiredClaim {
		t.Fatalf("release_expired_claim must default to unset, got %#v", gotFields)
	}
	if _, err := entry.Handle(context.Background(), json.RawMessage(`{"id":"issue-1","fields":{"status":"open","clear_assignee":true,"release_expired_claim":true}}`)); err != nil {
		t.Fatalf("Handle reopen+release_expired_claim: %v", err)
	}
	if !gotFields.ReleaseExpiredClaim {
		t.Fatalf("fields = %#v, want ReleaseExpiredClaim=true", gotFields)
	}
	got, ok := result.(*schema.Issue)
	if !ok || got.ID != "issue-1" {
		t.Fatalf("result = %#v", result)
	}
}

func TestNewDispatchTable_Update_NotFoundPassesThroughUnwrapped(t *testing.T) {
	sentinelErr := scriptout.WrapError(scriptout.ErrNotFound, "issue issue-404 not found")
	p := &fakeProvider{
		updateFn: func(ctx context.Context, id string, fields IssueUpdateFields) (*schema.Issue, error) {
			return nil, sentinelErr
		},
	}
	table := NewDispatchTable(p)
	_, err := table["update"].Handle(context.Background(), json.RawMessage(`{"id":"issue-404","fields":{}}`))
	if !errors.Is(err, scriptout.ErrNotFound) {
		t.Fatalf("err = %v, want errors.Is(err, ErrNotFound)", err)
	}
}

func TestNewDispatchTable_Update_DecodeFailureIsInvalidArgument(t *testing.T) {
	p := &fakeProvider{
		updateFn: func(ctx context.Context, id string, fields IssueUpdateFields) (*schema.Issue, error) {
			t.Fatal("Update must not be invoked when args fail to decode")
			return nil, nil
		},
	}
	table := NewDispatchTable(p)
	_, err := table["update"].Handle(context.Background(), json.RawMessage(`{not valid json`))
	if !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Fatalf("err = %v, want errors.Is(err, ErrInvalidArgument)", err)
	}
}

func TestNewDispatchTable_Close(t *testing.T) {
	var gotID, gotReason string
	p := &fakeProvider{
		closeFn: func(ctx context.Context, id, reason string) error {
			gotID, gotReason = id, reason
			return nil
		},
	}
	table := NewDispatchTable(p)
	entry := table["close"]
	result, err := entry.Handle(context.Background(), json.RawMessage(`{"id":"issue-1","reason":"done"}`))
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if result != nil {
		t.Fatalf("result = %#v, want nil (Close reports no value of its own)", result)
	}
	if gotID != "issue-1" || gotReason != "done" {
		t.Fatalf("id=%q reason=%q", gotID, gotReason)
	}
}

// forceFakeProvider additionally implements ForceCloser.
type forceFakeProvider struct {
	fakeProvider
	forceFn func(ctx context.Context, id, reason string) error
}

func (f *forceFakeProvider) CloseForce(ctx context.Context, id, reason string) error {
	return f.forceFn(ctx, id, reason)
}

// TestNewDispatchTable_Close_ForceRouting pins pg2-jp5m8: force:true goes to
// CloseForce on a ForceCloser, a plain close never does, and a provider with
// no ForceCloser treats force as an ordinary close.
func TestNewDispatchTable_Close_ForceRouting(t *testing.T) {
	var plain, forced int
	fp := &forceFakeProvider{
		fakeProvider: fakeProvider{closeFn: func(context.Context, string, string) error { plain++; return nil }},
		forceFn:      func(context.Context, string, string) error { forced++; return nil },
	}
	table := NewDispatchTable(fp)
	if _, err := table["close"].Handle(context.Background(), json.RawMessage(`{"id":"i","reason":"r","force":true}`)); err != nil {
		t.Fatalf("force close: %v", err)
	}
	if plain != 0 || forced != 1 {
		t.Fatalf("force:true: plain=%d forced=%d, want 0/1", plain, forced)
	}
	if _, err := table["close"].Handle(context.Background(), json.RawMessage(`{"id":"i","reason":"r"}`)); err != nil {
		t.Fatalf("plain close: %v", err)
	}
	if plain != 1 || forced != 1 {
		t.Fatalf("plain close: plain=%d forced=%d, want 1/1", plain, forced)
	}

	var noForce int
	np := &fakeProvider{closeFn: func(context.Context, string, string) error { noForce++; return nil }}
	if _, err := NewDispatchTable(np)["close"].Handle(context.Background(), json.RawMessage(`{"id":"i","reason":"r","force":true}`)); err != nil {
		t.Fatalf("force close on a non-ForceCloser: %v", err)
	}
	if noForce != 1 {
		t.Fatalf("a provider without ForceCloser must run its ordinary Close, got %d calls", noForce)
	}
}

func TestNewDispatchTable_Close_NotFoundPassesThroughUnwrapped(t *testing.T) {
	sentinelErr := scriptout.WrapError(scriptout.ErrNotFound, "issue issue-404 not found")
	p := &fakeProvider{
		closeFn: func(ctx context.Context, id, reason string) error {
			return sentinelErr
		},
	}
	table := NewDispatchTable(p)
	_, err := table["close"].Handle(context.Background(), json.RawMessage(`{"id":"issue-404","reason":"x"}`))
	if !errors.Is(err, scriptout.ErrNotFound) {
		t.Fatalf("err = %v, want errors.Is(err, ErrNotFound)", err)
	}
}

func TestNewDispatchTable_Close_DecodeFailureIsInvalidArgument(t *testing.T) {
	p := &fakeProvider{
		closeFn: func(ctx context.Context, id, reason string) error {
			t.Fatal("Close must not be invoked when args fail to decode")
			return nil
		},
	}
	table := NewDispatchTable(p)
	_, err := table["close"].Handle(context.Background(), json.RawMessage(`{not valid json`))
	if !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Fatalf("err = %v, want errors.Is(err, ErrInvalidArgument)", err)
	}
}

func TestNewDispatchTable_Deps(t *testing.T) {
	var gotID string
	var gotFull bool
	p := &fakeProvider{
		depsFn: func(ctx context.Context, id string, q DepsQuery) (*schema.IssueDepsResult, error) {
			gotID, gotFull = id, q.Full
			return &schema.IssueDepsResult{IDs: []string{"issue-2"}, Entities: []schema.Issue{{ID: "issue-2"}}}, nil
		},
	}
	table := NewDispatchTable(p)
	entry := table["deps"]
	result, err := entry.Handle(context.Background(), json.RawMessage(`{"id":"issue-1","full":true}`))
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if gotID != "issue-1" || !gotFull {
		t.Fatalf("id=%q full=%v", gotID, gotFull)
	}
	got, ok := result.(*schema.IssueDepsResult)
	if !ok || len(got.IDs) != 1 || got.IDs[0] != "issue-2" || len(got.Entities) != 1 {
		t.Fatalf("result = %#v", result)
	}
}

func TestNewDispatchTable_Deps_DecodeFailureIsInvalidArgument(t *testing.T) {
	p := &fakeProvider{
		depsFn: func(ctx context.Context, id string, q DepsQuery) (*schema.IssueDepsResult, error) {
			t.Fatal("Deps must not be invoked when args fail to decode")
			return nil, nil
		},
	}
	table := NewDispatchTable(p)
	_, err := table["deps"].Handle(context.Background(), json.RawMessage(`{not valid json`))
	if !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Fatalf("err = %v, want errors.Is(err, ErrInvalidArgument)", err)
	}
}

// TestNewDispatchTable_Deps_DefaultsAndFilters pins the normalized query the
// provider receives: defaults with no new args, the passed values otherwise.
func TestNewDispatchTable_Deps_DefaultsAndFilters(t *testing.T) {
	var got DepsQuery
	p := &fakeProviderWithDeps{
		types: []string{"blocks", "related"},
		fakeProvider: fakeProvider{
			depsFn: func(ctx context.Context, id string, q DepsQuery) (*schema.IssueDepsResult, error) {
				got = q
				return &schema.IssueDepsResult{IDs: []string{}}, nil
			},
		},
	}
	table := NewDispatchTable(p)
	if _, err := table["deps"].Handle(context.Background(), json.RawMessage(`{"id":"a"}`)); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if got.Direction != DepsDirectionBlockedBy || got.Depth != DepsDepthAll || len(got.Types) != 1 || got.Types[0] != "blocks" {
		t.Fatalf("defaults = %+v", got)
	}
	if _, err := table["deps"].Handle(context.Background(),
		json.RawMessage(`{"id":"a","type":["related","blocks","related"],"direction":"blocking","depth":"1"}`)); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if got.Direction != DepsDirectionBlocking || got.Depth != DepsDepthOne || len(got.Types) != 2 || got.Types[0] != "related" || got.Types[1] != "blocks" {
		t.Fatalf("filters = %+v", got)
	}
}

func TestNewDispatchTable_Deps_RefusesBadArgs(t *testing.T) {
	p := &fakeProviderWithDeps{
		types: []string{"blocks", "related"},
		fakeProvider: fakeProvider{
			depsFn: func(ctx context.Context, id string, q DepsQuery) (*schema.IssueDepsResult, error) {
				t.Fatal("Deps must not be invoked for a refused query")
				return nil, nil
			},
		},
	}
	table := NewDispatchTable(p)
	for _, args := range []string{
		`{"id":"a","type":["nope"]}`,
		`{"id":"a","type":["parent-child"]}`,
		`{"id":"a","direction":"sideways"}`,
		`{"id":"a","depth":"2"}`,
	} {
		_, err := table["deps"].Handle(context.Background(), json.RawMessage(args))
		if !errors.Is(err, scriptout.ErrInvalidArgument) {
			t.Fatalf("%s: err = %v, want invalid_argument", args, err)
		}
	}
}

// TestNewDispatchTable_Deps_BackendWithoutVocabularyKeepsRead proves a backend
// that declares no dependency_types still gets the read, with the type filter
// unchecked.
func TestNewDispatchTable_Deps_BackendWithoutVocabularyKeepsRead(t *testing.T) {
	called := false
	p := &fakeProvider{depsFn: func(ctx context.Context, id string, q DepsQuery) (*schema.IssueDepsResult, error) {
		called = true
		return &schema.IssueDepsResult{IDs: []string{}}, nil
	}}
	if _, err := NewDispatchTable(p)["deps"].Handle(context.Background(), json.RawMessage(`{"id":"a","type":["related"]}`)); err != nil || !called {
		t.Fatalf("err = %v, called = %v", err, called)
	}
}

func TestNewDispatchTable_AuthStatusAbsentWithoutAuthChecker(t *testing.T) {
	table := NewDispatchTable(&fakeProvider{})
	if _, ok := table[scriptout.OpAuthStatus]; ok {
		t.Fatal("auth_status entry present for a Provider not implementing AuthChecker")
	}
}

func TestNewDispatchTable_AuthStatusPresentWithAuthChecker_OK(t *testing.T) {
	p := &fakeProviderWithAuth{checkAuthFn: func(ctx context.Context) error { return nil }}
	table := NewDispatchTable(p)
	entry, ok := table[scriptout.OpAuthStatus]
	if !ok {
		t.Fatal("auth_status entry missing for a Provider implementing AuthChecker")
	}
	result, err := entry.Handle(context.Background(), nil)
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	status, ok := result.(scriptout.AuthStatus)
	if !ok || status.State != scriptout.AuthOK {
		t.Fatalf("result = %#v", result)
	}
}

func TestNewDispatchTable_AuthStatusPresentWithAuthChecker_Failure(t *testing.T) {
	p := &fakeProviderWithAuth{checkAuthFn: func(ctx context.Context) error { return errors.New("bad token") }}
	table := NewDispatchTable(p)
	result, err := table[scriptout.OpAuthStatus].Handle(context.Background(), nil)
	if err != nil {
		t.Fatalf("auth_status must answer with a well-formed result, not a wire error: %v", err)
	}
	status, ok := result.(scriptout.AuthStatus)
	if !ok || status.State == scriptout.AuthOK || status.Detail == "" {
		t.Fatalf("result = %#v", result)
	}
}

// fakeProviderWithChildren additionally implements the optional
// ChildrenLister, to exercise NewDispatchTable's type-check-asserted
// children entry (bead pg2-nd60k).
type fakeProviderWithChildren struct {
	fakeProvider
	childrenFn func(ctx context.Context, id string) (*schema.IssueChildrenResult, error)
}

func (f *fakeProviderWithChildren) Children(ctx context.Context, id string) (*schema.IssueChildrenResult, error) {
	return f.childrenFn(ctx, id)
}

func TestNewDispatchTable_ChildrenAbsentWithoutChildrenLister(t *testing.T) {
	table := NewDispatchTable(&fakeProvider{})
	if _, ok := table["children"]; ok {
		t.Fatal("children entry present for a Provider not implementing ChildrenLister")
	}
}

func TestNewDispatchTable_ChildrenPresentWithChildrenLister(t *testing.T) {
	var gotID string
	p := &fakeProviderWithChildren{childrenFn: func(ctx context.Context, id string) (*schema.IssueChildrenResult, error) {
		gotID = id
		return &schema.IssueChildrenResult{Children: []schema.Issue{{ID: "issue-1.1", State: "open"}}}, nil
	}}
	table := NewDispatchTable(p)
	entry, ok := table["children"]
	if !ok {
		t.Fatal("children entry missing for a Provider implementing ChildrenLister")
	}
	if entry.SchemaVersion != schema.IssueSchemaVersion {
		t.Fatalf("SchemaVersion = %d, want %d", entry.SchemaVersion, schema.IssueSchemaVersion)
	}
	result, err := entry.Handle(context.Background(), json.RawMessage(`{"id":"issue-1"}`))
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	got, ok := result.(*schema.IssueChildrenResult)
	if gotID != "issue-1" || !ok || len(got.Children) != 1 || got.Children[0].ID != "issue-1.1" {
		t.Fatalf("id = %q, result = %#v", gotID, result)
	}
}

func TestNewDispatchTable_Children_ErrorsPassThroughUnwrapped(t *testing.T) {
	p := &fakeProviderWithChildren{childrenFn: func(ctx context.Context, id string) (*schema.IssueChildrenResult, error) {
		return nil, scriptout.WrapError(scriptout.ErrNotFound, "no such issue")
	}}
	_, err := NewDispatchTable(p)["children"].Handle(context.Background(), json.RawMessage(`{"id":"x"}`))
	if !errors.Is(err, scriptout.ErrNotFound) {
		t.Fatalf("err = %v, want errors.Is(err, ErrNotFound)", err)
	}
}

func TestNewDispatchTable_Children_DecodeFailureIsInvalidArgument(t *testing.T) {
	p := &fakeProviderWithChildren{childrenFn: func(ctx context.Context, id string) (*schema.IssueChildrenResult, error) {
		t.Fatal("Children must not be invoked when args fail to decode")
		return nil, nil
	}}
	_, err := NewDispatchTable(p)["children"].Handle(context.Background(), json.RawMessage(`{not valid json`))
	if !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Fatalf("err = %v, want errors.Is(err, ErrInvalidArgument)", err)
	}
}
