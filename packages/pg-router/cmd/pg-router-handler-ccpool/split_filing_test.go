package main

import (
	"slices"
	"testing"

	"github.com/phillipgreenii/pg-router/internal/handlers/executor"
)

func TestSplitFilingFromEnv(t *testing.T) {
	env := map[string]string{}
	get := func(k string) string { return env[k] }
	if splitFilingFromEnv(get) != nil {
		t.Fatal("without the switch the split verbs keep the labels of before")
	}
	env[executor.EnvFileRequests] = "1"
	env["PG_ROUTER_ROLE"] = "split-triage"
	env[executor.EnvSession] = "sess-1"
	env[executor.EnvRequestLabels] = "example-a, example-b,"
	f := splitFilingFromEnv(get)
	if f == nil || f.Role != "split-triage" || f.Session != "sess-1" || !slices.Equal(f.RequestLabels, []string{"example-a", "example-b"}) {
		t.Fatalf("filing = %+v", f)
	}
	if f.Log != nil {
		t.Errorf("no state directory, so no event log")
	}
	env[executor.EnvStateDir] = t.TempDir()
	if f = splitFilingFromEnv(get); f.Log == nil {
		t.Errorf("a state directory opens the event log")
	}
}
