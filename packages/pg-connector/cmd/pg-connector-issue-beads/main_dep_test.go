package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-issue-beads/internal"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

const depHelp = `  -t, --type string   Dependency type (blocks|related|parent-child|discovered-from); 'blocked-by' is an alias (default "blocks")`

// depBackend is a Backend over a fake bd that holds bd-1 (no deps) and bd-2
// (depending on bd-1 with type blocks), serves the dependency type help, and
// records every dep write.
func depBackend(writes *[][]string) *internal.Backend {
	show := func(id string, deps string) string {
		return `{"data":[{"id":"` + id + `","title":"t","status":"open","priority":2,"issue_type":"task","dependencies":[` + deps + `]}],"schema_version":1}`
	}
	return internal.New(&fakeRunner{handle: func(args []string) (string, error) {
		switch {
		case args[0] == "dep" && args[1] == "add" && args[2] == "--help":
			return depHelp, nil
		case args[0] == "dep":
			*writes = append(*writes, args)
			return `{"data":{"status":"ok"},"schema_version":1}`, nil
		case args[0] == "show" && args[len(args)-1] == "bd-1":
			return show("bd-1", ""), nil
		case args[0] == "show" && args[len(args)-1] == "bd-2":
			return show("bd-2", `{"id":"bd-1","dependency_type":"blocks"}`), nil
		case args[0] == "show":
			return `{"data":{"error":"no issues found matching the provided IDs"},"schema_version":1}`, errors.New("exit status 1")
		}
		return "", errors.New("unexpected bd call: " + strings.Join(args, " "))
	}})
}

func TestIssueDepOps_AdvertisedWithTheLiveTypeListWithoutParentChild(t *testing.T) {
	var writes [][]string
	table := newDispatchTable(depBackend(&writes))
	result, err := table[scriptout.OpCapabilities].Handle(context.Background(), nil)
	if err != nil {
		t.Fatalf("capabilities: %v", err)
	}
	resp := result.(scriptout.CapabilitiesResponse)
	for _, op := range []string{"dep_add", "dep_remove"} {
		if !slices.Contains(resp.Ops, op) {
			t.Fatalf("capabilities.ops = %v, want it to list %s", resp.Ops, op)
		}
	}
	types, ok := resp.Vocabulary.Map()["dependency_types"].([]string)
	if !ok || !slices.Equal(types, []string{"blocks", "related", "discovered-from"}) {
		t.Fatalf("vocabulary.dependency_types = %#v, want the list bd reported without parent-child", resp.Vocabulary.Map()["dependency_types"])
	}
	if resp.SchemaVersions["issue"] != 14 {
		t.Fatalf("schemaVersions.issue = %d, want 14", resp.SchemaVersions["issue"])
	}
}

// With a bd that cannot report its types, dependency_types is omitted (no
// dependency write is declared) and a write is refused rather than guessed.
func TestIssueDepOps_UnreportableTypesOmitTheDeclarationAndRefuseWrites(t *testing.T) {
	table := newDispatchTable(newTestBackend())
	result, err := table[scriptout.OpCapabilities].Handle(context.Background(), nil)
	if err != nil {
		t.Fatalf("capabilities: %v", err)
	}
	if _, present := result.(scriptout.CapabilitiesResponse).Vocabulary.Map()["dependency_types"]; present {
		t.Fatal("dependency_types declared although bd reported no list")
	}
	_, err = table["dep_add"].Handle(context.Background(), json.RawMessage(`{"id":"tp-1","to":"tp-2","type":"blocks"}`))
	if !errors.Is(err, scriptout.ErrUnavailable) {
		t.Fatalf("err = %v, want unavailable", err)
	}
}

func TestIssueDepOps_WireValidationAndWrites(t *testing.T) {
	var writes [][]string
	table := newDispatchTable(depBackend(&writes))
	call := func(op, args string) (any, error) {
		return table[op].Handle(context.Background(), json.RawMessage(args))
	}

	for name, args := range map[string]string{
		"type omitted":    `{"id":"bd-2","to":"bd-1"}`,
		"self edge":       `{"id":"bd-2","to":"bd-2","type":"blocks"}`,
		"parent-child":    `{"id":"bd-2","to":"bd-1","type":"parent-child"}`,
		"undeclared type": `{"id":"bd-2","to":"bd-1","type":"nonsense"}`,
	} {
		for _, op := range []string{"dep_add", "dep_remove"} {
			if _, err := call(op, args); !errors.Is(err, scriptout.ErrInvalidArgument) {
				t.Errorf("%s %s: err = %v, want invalid_argument", op, name, err)
			}
		}
	}
	if _, err := call("dep_add", `{"id":"bd-2","to":"bd-1","type":"nonsense"}`); !strings.Contains(err.Error(), "blocks, related, discovered-from") {
		t.Errorf("an undeclared type must name the accepted types, got %v", err)
	}
	if _, err := call("dep_add", `{"id":"bd-2","to":"bd-1","type":"parent-child"}`); !strings.Contains(err.Error(), "issue create --parent") {
		t.Errorf("parent-child must point to create --parent, got %v", err)
	}
	if _, err := call("dep_add", `{"id":"bd-2","to":"bd-404","type":"blocks"}`); !errors.Is(err, scriptout.ErrNotFound) {
		t.Errorf("unknown endpoint: err = %v, want not_found", err)
	}
	if len(writes) != 0 {
		t.Fatalf("a refused call wrote to bd: %v", writes)
	}

	// Re-adding the existing edge and removing an absent one succeed unchanged.
	for op, args := range map[string]string{
		"dep_add":    `{"id":"bd-2","to":"bd-1","type":"blocks"}`,
		"dep_remove": `{"id":"bd-1","to":"bd-2","type":"blocks"}`,
	} {
		out, err := call(op, args)
		if err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		if raw, _ := json.Marshal(out); !strings.Contains(string(raw), `"changed":false`) {
			t.Fatalf("%s result = %s, want changed:false", op, raw)
		}
	}
	if len(writes) != 0 {
		t.Fatalf("an unchanged call wrote to bd: %v", writes)
	}

	// A real write: the new edge, then the removal of the existing one.
	if out, err := call("dep_add", `{"id":"bd-1","to":"bd-2","type":"related"}`); err != nil || !strings.Contains(mustJSON(t, out), `"changed":true`) {
		t.Fatalf("dep_add = %v, %v", out, err)
	}
	if out, err := call("dep_remove", `{"id":"bd-2","to":"bd-1","type":"blocks"}`); err != nil || !strings.Contains(mustJSON(t, out), `"changed":true`) {
		t.Fatalf("dep_remove = %v, %v", out, err)
	}
	if len(writes) != 2 {
		t.Fatalf("bd writes = %v, want two", writes)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
