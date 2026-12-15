package issue

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// fakeProviderWithDeps additionally implements the optional DependencyWriter,
// to exercise NewDispatchTable's type-check-asserted dep_add and dep_remove
// entries.
type fakeProviderWithDeps struct {
	fakeProvider
	types     []string
	typesErr  error
	addCalls  [][3]string
	remCalls  [][3]string
	addResult bool
	addErr    error
}

func (f *fakeProviderWithDeps) DependencyTypes(context.Context) ([]string, error) {
	return f.types, f.typesErr
}

func (f *fakeProviderWithDeps) AddDependency(_ context.Context, id, to, typ string) (bool, error) {
	f.addCalls = append(f.addCalls, [3]string{id, to, typ})
	return f.addResult, f.addErr
}

func (f *fakeProviderWithDeps) RemoveDependency(_ context.Context, id, to, typ string) (bool, error) {
	f.remCalls = append(f.remCalls, [3]string{id, to, typ})
	return f.addResult, f.addErr
}

func TestNewDispatchTable_DepOpsAbsentWithoutDependencyWriter(t *testing.T) {
	table := NewDispatchTable(&fakeProvider{})
	for _, op := range []string{"dep_add", "dep_remove"} {
		if _, ok := table[op]; ok {
			t.Fatalf("%s entry present for a Provider not implementing DependencyWriter", op)
		}
	}
}

// TestNewDispatchTable_DepOpsAbsentAnswerUnknownOp serves a real request for
// each op against a table built from a provider without the optional interface.
func TestNewDispatchTable_DepOpsAbsentAnswerUnknownOp(t *testing.T) {
	table := NewDispatchTable(&fakeProvider{})
	for _, op := range []string{"dep_add", "dep_remove"} {
		resp := serveOne(t, table, `{"op":"`+op+`","args":{"id":"a","to":"b","type":"blocks"}}`)
		if resp.Error == nil || resp.Error.Code != "unknown_op" {
			t.Fatalf("%s: response = %#v, want an unknown_op error", op, resp)
		}
	}
}

func TestNewDispatchTable_DepOpsPresentWithDependencyWriter(t *testing.T) {
	table := NewDispatchTable(&fakeProviderWithDeps{})
	for _, op := range []string{"dep_add", "dep_remove"} {
		entry, ok := table[op]
		if !ok {
			t.Fatalf("%s entry missing for a Provider implementing DependencyWriter", op)
		}
		if entry.SchemaVersion != schema.IssueSchemaVersion {
			t.Fatalf("%s SchemaVersion = %d, want %d", op, entry.SchemaVersion, schema.IssueSchemaVersion)
		}
	}
}

func TestDepOps_ResultCarriesEdgeAndChanged(t *testing.T) {
	for _, tc := range []struct {
		op      string
		changed bool
	}{{"dep_add", true}, {"dep_add", false}, {"dep_remove", true}, {"dep_remove", false}} {
		p := &fakeProviderWithDeps{types: []string{"blocks", "related"}, addResult: tc.changed}
		got, err := NewDispatchTable(p)[tc.op].Handle(context.Background(), json.RawMessage(`{"id":"a","to":"b","type":"related"}`))
		if err != nil {
			t.Fatalf("%s: %v", tc.op, err)
		}
		want := schema.IssueDepWriteResult{ID: "a", To: "b", Type: "related", Changed: tc.changed}
		if got != want {
			t.Fatalf("%s result = %#v, want %#v", tc.op, got, want)
		}
	}
}

func TestDepOps_InvalidArgumentBeforeProviderWrite(t *testing.T) {
	cases := []struct {
		name     string
		args     string
		wantText string
	}{
		{"type omitted", `{"id":"a","to":"b"}`, "type is required"},
		{"type empty", `{"id":"a","to":"b","type":""}`, "type is required"},
		{"self edge", `{"id":"a","to":"a","type":"blocks"}`, "itself"},
		{"parent-child", `{"id":"a","to":"b","type":"parent-child"}`, "issue create --parent"},
		{"undeclared type", `{"id":"a","to":"b","type":"nonsense"}`, "blocks, related"},
		{"missing to", `{"id":"a","type":"blocks"}`, "required"},
		{"bad json", `{not json`, "decode"},
	}
	for _, op := range []string{"dep_add", "dep_remove"} {
		for _, tc := range cases {
			t.Run(op+"/"+tc.name, func(t *testing.T) {
				p := &fakeProviderWithDeps{types: []string{"blocks", "related"}, addResult: true}
				_, err := NewDispatchTable(p)[op].Handle(context.Background(), json.RawMessage(tc.args))
				if !errors.Is(err, scriptout.ErrInvalidArgument) {
					t.Fatalf("err = %v, want invalid_argument", err)
				}
				if !strings.Contains(err.Error(), tc.wantText) {
					t.Fatalf("err = %q, want it to contain %q", err, tc.wantText)
				}
				if len(p.addCalls)+len(p.remCalls) != 0 {
					t.Fatalf("provider was called for a refused request: add=%v remove=%v", p.addCalls, p.remCalls)
				}
			})
		}
	}
}

func TestDepOps_ProviderErrorsPassThrough(t *testing.T) {
	p := &fakeProviderWithDeps{types: []string{"blocks"}, addErr: scriptout.WrapError(scriptout.ErrNotFound, "no such issue")}
	for _, op := range []string{"dep_add", "dep_remove"} {
		_, err := NewDispatchTable(p)[op].Handle(context.Background(), json.RawMessage(`{"id":"a","to":"b","type":"blocks"}`))
		if !errors.Is(err, scriptout.ErrNotFound) {
			t.Fatalf("%s: err = %v, want not_found", op, err)
		}
	}
}

func TestDepOps_UnreadableTypeListIsReportedNotGuessed(t *testing.T) {
	p := &fakeProviderWithDeps{typesErr: scriptout.WrapError(scriptout.ErrUnavailable, "bd down")}
	_, err := NewDispatchTable(p)["dep_add"].Handle(context.Background(), json.RawMessage(`{"id":"a","to":"b","type":"blocks"}`))
	if !errors.Is(err, scriptout.ErrUnavailable) {
		t.Fatalf("err = %v, want unavailable", err)
	}
	if len(p.addCalls) != 0 {
		t.Fatalf("provider was written to although its type list could not be read")
	}
}

// serveOne runs one request through scriptout.ServeLoop over pipes.
func serveOne(t *testing.T, table scriptout.DispatchTable, request string) scriptout.Response {
	t.Helper()
	origStdin, origStdout := os.Stdin, os.Stdout
	defer func() { os.Stdin, os.Stdout = origStdin, origStdout }()
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stdin, os.Stdout = inR, outW
	if _, err := inW.WriteString(request); err != nil {
		t.Fatalf("write request: %v", err)
	}
	_ = inW.Close()
	scriptout.ServeLoop(table)
	_ = outW.Close()
	raw, err := io.ReadAll(outR)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	var resp scriptout.Response
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("decode response: %v (stdout=%s)", err, raw)
	}
	return resp
}

func TestCreate_DepsRefusedWithoutDependencyWriter(t *testing.T) {
	created := 0
	table := NewDispatchTable(&fakeProvider{createFn: func(context.Context, IssueInput) (*schema.Issue, error) {
		created++
		return &schema.Issue{ID: "x"}, nil
	}})
	resp := serveOne(t, table, `{"op":"create","args":{"title":"t","deps":[{"id":"a","type":"blocks"}]}}`)
	if resp.Error == nil || resp.Error.Code != "invalid_argument" {
		t.Fatalf("response = %#v, want invalid_argument", resp)
	}
	if created != 0 {
		t.Fatalf("Create ran %d times, want 0", created)
	}
}

func TestCreate_DepsValidatedAgainstDeclaredTypes(t *testing.T) {
	var got IssueInput
	p := &fakeProviderWithDeps{types: []string{"blocks", "related"}}
	p.createFn = func(_ context.Context, in IssueInput) (*schema.Issue, error) {
		got = in
		return &schema.Issue{ID: "x"}, nil
	}
	table := NewDispatchTable(p)

	resp := serveOne(t, table, `{"op":"create","args":{"title":"t","deps":[{"id":"a","type":"related"}]}}`)
	if resp.Error != nil || len(got.Deps) != 1 || got.Deps[0].ID != "a" || got.Deps[0].Type != "related" {
		t.Fatalf("declared type: resp = %#v, input = %+v", resp, got)
	}

	got = IssueInput{}
	for _, body := range []string{
		`{"id":"a","type":"nope"}`,
		`{"id":"a","type":"parent-child"}`,
		`{"id":"","type":"blocks"}`,
	} {
		resp = serveOne(t, table, `{"op":"create","args":{"title":"t","deps":[`+body+`]}}`)
		if resp.Error == nil || resp.Error.Code != "invalid_argument" {
			t.Fatalf("%s: response = %#v, want invalid_argument", body, resp)
		}
	}
	if got.Title != "" {
		t.Fatalf("Create ran for a refused dependency: %+v", got)
	}
	resp = serveOne(t, table, `{"op":"create","args":{"title":"t","deps":[{"id":"a","type":"nope"}]}}`)
	if resp.Error == nil || !strings.Contains(resp.Error.Message, "blocks, related") {
		t.Fatalf("message must name accepted types: %#v", resp.Error)
	}
}
