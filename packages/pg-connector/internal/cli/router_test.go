package cli

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func writeRouterConfigFor(t *testing.T, backends ...string) {
	t.Helper()
	var sb strings.Builder
	sb.WriteString("connector:\n  router:\n")
	for _, b := range backends {
		sb.WriteString("    - " + b + "\n")
	}
	cfg := t.TempDir() + "/config.yaml"
	if err := os.WriteFile(cfg, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PG_PR_CONFIG", cfg)
}

const routerDispatchesReply = `{"protocolVersion":1,"schemaVersion":1,"result":{"records":[{"time":"2026-12-02T10:00:00Z","role":"drain","bead":"b-1","outcome":"failed","error":"x","failureClass":"killed","willRetry":false,"actions":[]}],"as_of":"2026-12-18T09:00:00Z","stale":false}}`

const routerSummaryReply = `{"protocolVersion":1,"schemaVersion":1,"result":{"roles":[{"role":"drain","dispatches":3,"errorCount":2,"errors":{"killed":2},"retries":1,"results":{"close":1}}],"as_of":"2026-12-18T09:00:00Z","stale":false}}`

func TestNewRouterCmd_HasDispatchesAndSummaryOnly(t *testing.T) {
	names := map[string]bool{}
	for _, c := range newRouterCmd().Commands() {
		names[c.Name()] = true
	}
	if len(names) != 2 || !names["dispatches"] || !names["summary"] {
		t.Fatalf("subcommands = %v, want exactly dispatches/summary (read-only)", names)
	}
}

func TestRun_RouterDispatches_PassesFiltersAndConcatenates(t *testing.T) {
	var req string
	registerFake(t, "backend-router-d", func(r string) string { req = r; return routerDispatchesReply + "\n" })
	writeRouterConfigFor(t, "backend-router-d")
	stdout, _, code := executePr(t, []string{"router", "dispatches", "--role", "drain", "--role", "review", "--since", "2h", "--outcome", "failed"})
	if code != 0 {
		t.Fatalf("exit=%d stdout=%s", code, stdout)
	}
	var o routerDispatchesOutcome
	if err := json.Unmarshal([]byte(stdout), &o); err != nil {
		t.Fatal(err)
	}
	if len(o.Records) != 1 || o.Records[0].FailureClass != "killed" || o.Sources[0].Status != SourceSucceeded || o.Sources[0].Count != 1 {
		t.Fatalf("outcome=%+v", o)
	}
	for _, want := range []string{`"op":"dispatches"`, `"roles":["drain","review"]`, `"since":"2h"`, `"outcome":"failed"`} {
		if !strings.Contains(req, want) {
			t.Errorf("request %s lacks %s", req, want)
		}
	}
	human, _, hcode := executePr(t, []string{"--output", "human", "router", "dispatches"})
	if hcode != 0 || !strings.Contains(human, "role=drain bead=b-1 outcome=failed class=killed") {
		t.Fatalf("human exit=%d out=%s", hcode, human)
	}
}

func TestRun_RouterSummary(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-router-s", map[string]string{"summary": routerSummaryReply}, `{}`)
	writeRouterConfigFor(t, "backend-router-s")
	stdout, _, code := executePr(t, []string{"router", "summary"})
	if code != 0 {
		t.Fatalf("exit=%d stdout=%s", code, stdout)
	}
	var o routerSummaryOutcome
	if err := json.Unmarshal([]byte(stdout), &o); err != nil || len(o.Roles) != 1 || o.Roles[0].Errors["killed"] != 2 || o.Sources[0].Count != 1 {
		t.Fatalf("outcome=%+v err=%v", o, err)
	}
	human, _, _ := executePr(t, []string{"--output", "human", "router", "summary"})
	if !strings.Contains(human, "drain dispatches=3 errors=2 retries=1") {
		t.Fatalf("human=%s", human)
	}
}

// An unavailable backend is a degraded source (exit 3), never an empty success.
func TestRun_RouterDispatches_UnavailableIsDegradedExit3(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-router-down", map[string]string{
		"dispatches": `{"protocolVersion":1,"schemaVersion":1,"error":{"code":"unavailable","message":"log unreadable"}}`,
	}, `{}`)
	writeRouterConfigFor(t, "backend-router-down")
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	stdout, _, code := executePr(t, []string{"router", "dispatches"})
	if code != 3 {
		t.Fatalf("exit=%d stdout=%s", code, stdout)
	}
	var o routerDispatchesOutcome
	if err := json.Unmarshal([]byte(stdout), &o); err != nil || len(o.Records) != 0 || o.Sources[0].Status != SourceDegraded {
		t.Fatalf("outcome=%+v err=%v", o, err)
	}
}
