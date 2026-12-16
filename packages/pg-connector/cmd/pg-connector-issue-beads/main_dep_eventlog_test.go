package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-issue-beads/internal"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-issue-beads/internal/eventlog"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// recordingRunner is the fake bd plus what the production runner does for
// every bd run: it notes the run on the in-flight call's event, so the per-op
// rows carry bd_calls.
type recordingRunner struct{ *fakeRunner }

func (r *recordingRunner) Run(ctx context.Context, args ...string) (string, error) {
	eventlog.RecordBDCall(ctx, append([]string{"bd"}, args...), 0)
	return r.fakeRunner.Run(ctx, args...)
}

// TestInstrument_DependencyOpsWriteTheSamePerOpRowsAsOtherIssueOps: dep_add,
// dep_remove, create carrying deps and the deps read with its type filter
// each leave a start row and one final row naming the op, ok or the wire
// error code, and the bd runs the call made, exactly as the other issue ops
// do. A refused write carries the wire error_code on its final row.
func TestInstrument_DependencyOpsWriteTheSamePerOpRowsAsOtherIssueOps(t *testing.T) {
	show := func(id, deps string) string {
		return `{"data":[{"id":"` + id + `","title":"t","status":"open","priority":2,"issue_type":"task","dependencies":[` + deps + `]}],"schema_version":1}`
	}
	backend := internal.New(&recordingRunner{&fakeRunner{handle: func(args []string) (string, error) {
		switch {
		case args[0] == "dep" && len(args) > 2 && args[1] == "add" && args[2] == "--help":
			return depHelp, nil
		case args[0] == "dep" && args[1] == "list":
			return `{"data":[],"schema_version":1}`, nil
		case args[0] == "dep":
			return `{"data":{"status":"ok"},"schema_version":1}`, nil
		case args[0] == "create":
			return `{"data":{"id":"bd-9","title":"t","status":"open","priority":2,"issue_type":"task"},"schema_version":1}`, nil
		case args[0] == "show" && args[len(args)-1] == "bd-1":
			return show("bd-1", ""), nil
		case args[0] == "show" && args[len(args)-1] == "bd-2":
			return show("bd-2", `{"id":"bd-1","dependency_type":"blocks"}`), nil
		case args[0] == "show":
			return `{"data":{"error":"no issues found matching the provided IDs"},"schema_version":1}`, errors.New("exit status 1")
		}
		return "", errors.New("unexpected bd call: " + strings.Join(args, " "))
	}}})

	stateHome := t.TempDir()
	getenv := func(k string) string {
		if k == "XDG_STATE_HOME" {
			return stateHome
		}
		return ""
	}
	table := instrument(newDispatchTable(backend), getenv)
	calls := []struct{ op, args string }{
		{"dep_add", `{"id":"bd-1","to":"bd-2","type":"related"}`},
		{"dep_remove", `{"id":"bd-2","to":"bd-1","type":"blocks"}`},
		{"create", `{"title":"t","deps":[{"id":"bd-1","type":"blocks"}]}`},
		{"deps", `{"id":"bd-2","type":["blocks"],"direction":"blocked-by"}`},
		{"dep_add", `{"id":"bd-2","to":"bd-1","type":"nonsense"}`},
	}
	for _, c := range calls {
		var out bytes.Buffer
		scriptout.ServeOne(context.Background(), table, strings.NewReader(`{"op":"`+c.op+`","args":`+c.args+`}`), &out)
	}

	raw, err := os.ReadFile(filepath.Join(stateHome, "pg-connector-issue-beads", "events.jsonl"))
	if err != nil {
		t.Fatalf("event log not written: %v", err)
	}
	var finals []map[string]any
	starts := 0
	for _, line := range strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n") {
		var row map[string]any
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatalf("bad row %q: %v", line, err)
		}
		phase, hasPhase := row["phase"]
		switch {
		case phase == "start":
			starts++
		case !hasPhase:
			finals = append(finals, row)
		}
	}
	if starts != len(calls) || len(finals) != len(calls) {
		t.Fatalf("start rows = %d, final rows = %d, want %d each:\n%s", starts, len(finals), len(calls), raw)
	}
	for i, c := range calls {
		f := finals[i]
		if f["op"] != c.op || f["service"] != "pg-connector-issue-beads" || f["caller"] != "unknown" {
			t.Errorf("final row %d = %v, want op %s", i, f, c.op)
		}
		if i < len(calls)-1 {
			if f["level"] != "info" || f["msg"] != c.op+" ok" {
				t.Errorf("final row %d = %v, want %s ok", i, f, c.op)
			}
			if n, _ := f["bd_calls"].(float64); n < 1 {
				t.Errorf("final row %d carries bd_calls = %v, want at least 1", i, f["bd_calls"])
			}
		}
	}
	if last := finals[len(calls)-1]; last["level"] == "info" || last["error_code"] != "invalid_argument" {
		t.Errorf("refused dep_add row = %v, want a non-info row with error_code invalid_argument", last)
	}
}
