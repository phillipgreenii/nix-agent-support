package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/cache"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// writeCiConfigFor writes a connector.ci registry listing backends (in
// order) and points $PG_PR_CONFIG at it. connector.ci is list-valued
// (INV-REG-1), so this always writes a YAML list even for a single
// backend, mirroring writeConfigFor's own convention for connector.pr.
//
// Phase 14 (bead pg2-2j5ac.42.3): "ci list" now reads/writes this docket's
// umbrella entity cache on every call (default-on, no opt-out configured
// here), which resolves under $XDG_STATE_HOME/pg-connector/cache/ —
// isolated to this test's own temp dir so a test never touches the real
// ~/.local/state/pg-connector/cache/ on whatever machine runs `go test`
// [code-file-standards' unit-test-isolation rule], mirroring pr_test.go's
// own writeConfigFor.
func writeCiConfigFor(t *testing.T, backends ...string) {
	t.Helper()
	dir := t.TempDir()
	cfg := dir + "/config.yaml"
	var sb strings.Builder
	sb.WriteString("connector:\n  ci:\n")
	for _, b := range backends {
		sb.WriteString("    - " + b + "\n")
	}
	if err := os.WriteFile(cfg, []byte(sb.String()), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("PG_PR_CONFIG", cfg)
	t.Setenv("XDG_STATE_HOME", dir)
}

func TestRun_CiList_Success_SingleBackend(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-ci-list", map[string]string{
		"list_runs": `{"protocolVersion":1,"schemaVersion":1,"result":[{"id":"run-1","name":"build","status":"completed","conclusion":"success","url":"u","provider":"github-actions","head_sha":"deadbeef","pr_id":"pr-1"}]}`,
	}, `{}`)
	writeCiConfigFor(t, "backend-ci-list")

	stdout, _, code := executePr(t, []string{"ci", "list", "pr-1"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}

	var outcome ciListOutcome
	if err := json.Unmarshal([]byte(stdout), &outcome); err != nil {
		t.Fatalf("decode outcome: %v (stdout=%s)", err, stdout)
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].ID != "run-1" || outcome.Runs[0].PRID != "pr-1" {
		t.Fatalf("outcome.Runs = %+v", outcome.Runs)
	}
	if len(outcome.Sources) != 1 || outcome.Sources[0].Status != SourceSucceeded || outcome.Sources[0].Count != 1 {
		t.Fatalf("outcome.Sources = %+v", outcome.Sources)
	}
}

func TestRun_CiList_FanOut_ConcatenatesAcrossBackends(t *testing.T) {
	// The design's own "runs concatenates" merge strategy (INV-OUT-1):
	// every backend's runs land in one Runs slice, one sources[] row per
	// backend, never collapsed.
	writeOpAwareFakeBackend(t, "backend-ci-a", map[string]string{
		"list_runs": `{"protocolVersion":1,"schemaVersion":1,"result":[{"id":"run-a","pr_id":"pr-1"}]}`,
	}, `{}`)
	writeOpAwareFakeBackend(t, "backend-ci-b", map[string]string{
		"list_runs": `{"protocolVersion":1,"schemaVersion":1,"result":[{"id":"run-b","pr_id":"pr-1"}]}`,
	}, `{}`)
	writeCiConfigFor(t, "backend-ci-a", "backend-ci-b")

	stdout, _, code := executePr(t, []string{"ci", "list", "pr-1"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}

	var outcome ciListOutcome
	if err := json.Unmarshal([]byte(stdout), &outcome); err != nil {
		t.Fatalf("decode outcome: %v (stdout=%s)", err, stdout)
	}
	if len(outcome.Runs) != 2 {
		t.Fatalf("outcome.Runs = %+v, want 2 concatenated runs", outcome.Runs)
	}
	if len(outcome.Sources) != 2 {
		t.Fatalf("outcome.Sources = %+v, want one row per backend, never collapsed", outcome.Sources)
	}
}

func TestRun_CiList_FanOut_PartialFailure_Exit2(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-ci-ok", map[string]string{
		"list_runs": `{"protocolVersion":1,"schemaVersion":1,"result":[{"id":"run-1","pr_id":"pr-1"}]}`,
	}, `{}`)
	writeFakeBackend(t, "backend-ci-down", `{"protocolVersion":1,"error":{"code":"unauthenticated","message":"bad token"}}`)
	writeCiConfigFor(t, "backend-ci-ok", "backend-ci-down")

	stdout, _, code := executePr(t, []string{"ci", "list", "pr-1"})
	if code != 5 {
		t.Fatalf("exit code = %d, want 5 (degraded/partial); stdout=%s", code, stdout)
	}

	var outcome ciListOutcome
	if err := json.Unmarshal([]byte(stdout), &outcome); err != nil {
		t.Fatalf("decode outcome: %v (stdout=%s)", err, stdout)
	}
	if len(outcome.Sources) != 2 {
		t.Fatalf("outcome.Sources = %+v, want one row per backend queried, never collapsed", outcome.Sources)
	}
}

func TestRun_CiList_FanOut_NoBackendsRegistered_Exit3(t *testing.T) {
	// Zero sources queried is the total-failure case (INV-EXIT-1) — a
	// fan-out op with nothing registered under connector.ci is not the
	// generic CLI-level failure a targeted op with no backend hits (see
	// pr_test.go's TestRun_PrShow_NoBackendRegistered_IsGenericFailure); it
	// still produces a well-formed outcome envelope.
	dir := t.TempDir()
	cfg := dir + "/config.yaml"
	if err := os.WriteFile(cfg, []byte("connector: {}\n"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("PG_PR_CONFIG", cfg)

	stdout, _, code := executePr(t, []string{"ci", "list", "pr-1"})
	if code != 3 {
		t.Fatalf("exit code = %d, want 3; stdout=%s", code, stdout)
	}
	var outcome ciListOutcome
	if err := json.Unmarshal([]byte(stdout), &outcome); err != nil {
		t.Fatalf("decode outcome: %v (stdout=%s)", err, stdout)
	}
	if len(outcome.Sources) != 0 || len(outcome.Runs) != 0 {
		t.Fatalf("outcome = %+v, want an empty-but-well-formed envelope", outcome)
	}
	// The Go-level len()==0 check above passes whether the wire bytes said
	// [] or null — round-tripping through json.Unmarshal loses that
	// distinction. Check the raw bytes directly: runs/sources MUST be []
	// so `jq '.sources[]'`/`jq '.runs[]'` don't exit 5 on exactly the host
	// that's misconfigured [bug A15].
	if want := `"runs":[]`; !strings.Contains(stdout, want) {
		t.Fatalf("stdout = %s, want it to contain %s (not runs:null)", stdout, want)
	}
	if want := `"sources":[]`; !strings.Contains(stdout, want) {
		t.Fatalf("stdout = %s, want it to contain %s (not sources:null)", stdout, want)
	}
}

func TestFanOutCIList_NoBackends_RunsAndSourcesAreEmptyArraysNotNull(t *testing.T) {
	outcome := fanOutCIList(context.Background(), nil, nil, "pr-1")
	raw, err := json.Marshal(outcome)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if got := string(raw); got != `{"runs":[],"sources":[]}` {
		t.Fatalf("json = %s, want runs/sources to marshal as [] not null", got)
	}
}

// TestRun_CiListCacheFallback_LiveSuccessThenServedStaleOnUnavailable covers
// this packet's own Validation items (a) and (b) together, driven through
// the real CLI entry point exactly like
// TestPrShowCacheFallback_ServesStaleOnBackendUnavailable (pr_test.go) does
// for "pr show": a live "ci list" success (a) Puts that backend's returned
// run list into its own cache keyed by pr_id, and a SUBSEQUENT call against
// the same backend now answering unavailable for the SAME pr_id (b) is
// served from that cache with every run's stale: true and the ORIGINAL live
// as_of, reported degraded with a fallback reason — never succeeded (this
// docket's own Binding decision, matching fanOutPRList/fanOutIssueList's
// own fallback rows). A solo fallback-only backend's own exit code is 3
// (no OTHER healthy source), matching the unmodified fan-out exit-code
// scheme (INV-EXIT-1) computed from its still-degraded row.
func TestRun_CiListCacheFallback_LiveSuccessThenServedStaleOnUnavailable(t *testing.T) {
	liveAsOf := time.Now().UTC().Format(time.RFC3339)
	writeOpAwareFakeBackend(t, "backend-ci-cache-fallback", map[string]string{
		"list_runs": fmt.Sprintf(`{"protocolVersion":1,"schemaVersion":1,"result":[{"id":"run-1","name":"build","status":"completed","conclusion":"success","url":"u","provider":"github-actions","head_sha":"deadbeef","repo":"o/r","pr_id":"pr-1","as_of":%q,"stale":false}]}`, liveAsOf),
	}, `{"protocolVersion":1,"schemaVersions":{"ci":1},"ops":["capabilities","list_runs"]}`)
	writeCiConfigFor(t, "backend-ci-cache-fallback")

	stdout, _, code := executePr(t, []string{"ci", "list", "pr-1"})
	if code != 0 {
		t.Fatalf("live list exit code = %d, want 0; stdout=%s", code, stdout)
	}
	var outcome ciListOutcome
	if err := json.Unmarshal([]byte(stdout), &outcome); err != nil {
		t.Fatalf("decode outcome: %v (stdout=%s)", err, stdout)
	}
	if len(outcome.Runs) != 1 || outcome.Runs[0].Stale {
		t.Fatalf("live outcome.Runs = %+v, want exactly one non-stale run", outcome.Runs)
	}

	// Re-point the same registered backend name at a script now answering
	// unavailable for "list_runs" (the SAME pr_id).
	writeOpAwareFakeBackend(t, "backend-ci-cache-fallback", map[string]string{
		"list_runs": `{"protocolVersion":1,"schemaVersion":1,"error":{"code":"unavailable","message":"backend down"}}`,
	}, `{"protocolVersion":1,"schemaVersions":{"ci":1},"ops":["capabilities","list_runs"]}`)

	stdout2, _, code2 := executePr(t, []string{"ci", "list", "pr-1"})
	if code2 != 3 {
		t.Fatalf("cache-fallback list exit code = %d, want 3 (fallback-served row is still degraded, no other healthy source); stdout=%s", code2, stdout2)
	}
	var outcome2 ciListOutcome
	if err := json.Unmarshal([]byte(stdout2), &outcome2); err != nil {
		t.Fatalf("decode outcome 2: %v (stdout=%s)", err, stdout2)
	}
	if len(outcome2.Runs) != 1 || !outcome2.Runs[0].Stale {
		t.Fatalf("cache-fallback outcome.Runs = %+v, want exactly one stale-stamped run", outcome2.Runs)
	}
	if outcome2.Runs[0].AsOf != liveAsOf {
		t.Fatalf("cache-fallback outcome.Runs[0].AsOf = %q, want the ORIGINAL live as_of %q", outcome2.Runs[0].AsOf, liveAsOf)
	}
	if outcome2.Runs[0].ID != "run-1" || outcome2.Runs[0].PRID != "pr-1" {
		t.Fatalf("cache-fallback outcome.Runs[0] = %+v", outcome2.Runs[0])
	}
	if len(outcome2.Sources) != 1 || outcome2.Sources[0].Status != SourceDegraded || outcome2.Sources[0].Reason == "" {
		t.Fatalf("cache-fallback outcome.Sources = %+v, want a degraded row with a reason noting the fallback", outcome2.Sources)
	}
	if outcome2.Sources[0].Reason != cacheFallbackReason {
		t.Fatalf("cache-fallback outcome.Sources[0].Reason = %q, want %q", outcome2.Sources[0].Reason, cacheFallbackReason)
	}
}

// TestRun_CiListCacheFallback_OptedOutTypeUnaffected covers this packet's
// Validation item (c): with connector.ci's own type opted out of caching
// via state: cache_disabled_types, a backend answering unavailable reports
// today's unmodified SourceDegraded/no-runs behavior even though a matching
// cache entry exists — proving the opt-out check actually gates the
// fallback path itself, not merely the write that would have populated it.
func TestRun_CiListCacheFallback_OptedOutTypeUnaffected(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-ci-cache-optout", map[string]string{
		"list_runs": `{"protocolVersion":1,"schemaVersion":1,"error":{"code":"unavailable","message":"backend down"}}`,
	}, `{"protocolVersion":1,"schemaVersions":{"ci":1},"ops":["capabilities","list_runs"]}`)

	dir := t.TempDir()
	cfg := dir + "/config.yaml"
	cfgContent := "connector:\n  ci:\n    - backend-ci-cache-optout\nstate:\n  cache_disabled_types: \"ci\"\n"
	if err := os.WriteFile(cfg, []byte(cfgContent), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("PG_PR_CONFIG", cfg)
	t.Setenv("XDG_STATE_HOME", dir)

	// Seed a cache entry that WOULD be served if caching were enabled, to
	// prove the opt-out is actually checked rather than there simply being
	// nothing cached to serve.
	seedCache(t, cache.Ref{Type: "ci", Backend: "backend-ci-cache-optout"}, &cache.Cache{Entries: map[string]cache.Entry{
		"pr-1": {
			Content:    json.RawMessage(`[{"id":"run-1","pr_id":"pr-1","as_of":"2026-01-01T00:00:00Z","stale":false}]`),
			AsOf:       time.Now(),
			LastAccess: time.Now(),
		},
	}})

	stdout, _, code := executePr(t, []string{"ci", "list", "pr-1"})
	if code != 3 {
		t.Fatalf("exit code = %d, want 3 (total failure, no fallback attempted); stdout=%s", code, stdout)
	}
	var outcome ciListOutcome
	if err := json.Unmarshal([]byte(stdout), &outcome); err != nil {
		t.Fatalf("decode outcome: %v (stdout=%s)", err, stdout)
	}
	if len(outcome.Runs) != 0 {
		t.Fatalf("outcome.Runs = %+v, want zero runs (opt-out must skip the cache entirely)", outcome.Runs)
	}
	if len(outcome.Sources) != 1 || outcome.Sources[0].Status != SourceDegraded {
		t.Fatalf("outcome.Sources = %+v, want a single degraded row", outcome.Sources)
	}
	if outcome.Sources[0].Reason == cacheFallbackReason {
		t.Fatalf("outcome.Sources[0].Reason = %q, want the raw unavailable reason, not the fallback reason", outcome.Sources[0].Reason)
	}
}

func TestRun_CiLogs_Success(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte("log output"))
	writeOpAwareFakeBackend(t, "backend-ci-logs", map[string]string{
		"get_logs": `{"protocolVersion":1,"schemaVersion":1,"result":"` + encoded + `"}`,
	}, `{}`)
	writeCiConfigFor(t, "backend-ci-logs")

	stdout, _, code := executePr(t, []string{"ci", "logs", "run-1"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}

	var resp scriptout.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("decode response: %v (stdout=%s)", err, stdout)
	}
	var logs []byte
	if err := scriptout.Decode(resp.Result, &logs); err != nil {
		t.Fatalf("decode logs: %v", err)
	}
	if string(logs) != "log output" {
		t.Fatalf("logs = %q, want %q", logs, "log output")
	}
}

// TestRun_CiLogs_RepoFlag_ThreadsToBackendArgs is this packet's required
// test proving "ci logs"'s new --repo flag (CISchemaVersion 2 -> 3, bead
// pg2-2j5ac.28.4) actually reaches the backend's get_logs args, rather
// than being accepted and silently dropped.
func TestRun_CiLogs_RepoFlag_ThreadsToBackendArgs(t *testing.T) {
	writeEchoFakeBackend(t, "backend-ci-logs-repo-echo")
	writeCiConfigFor(t, "backend-ci-logs-repo-echo")

	stdout, _, code := executePr(t, []string{"ci", "logs", "run-1", "--repo", "foo/bar"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	var resp scriptout.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("decode response: %v (stdout=%s)", err, stdout)
	}
	var echoed struct {
		Args struct {
			RunID string `json:"run_id"`
			Repo  string `json:"repo"`
		} `json:"args"`
	}
	if err := scriptout.Decode(resp.Result, &echoed); err != nil {
		t.Fatalf("decode echoed request: %v", err)
	}
	if echoed.Args.RunID != "run-1" || echoed.Args.Repo != "foo/bar" {
		t.Fatalf("echoed args = %+v, want run_id=run-1 repo=foo/bar", echoed.Args)
	}
}

func TestRun_CiLogs_NotFound_Exit4(t *testing.T) {
	// A not_found response (e.g. the run id no longer exists) is a
	// well-formed negative answer under the targeted-op scheme (CLI exit
	// 4), not a broken call (INV-ERR-2).
	writeOpAwareFakeBackend(t, "backend-ci-logs-notfound", map[string]string{
		"get_logs": `{"protocolVersion":1,"schemaVersion":1,"error":{"code":"not_found","message":"run run-1 not found"}}`,
	}, `{}`)
	writeCiConfigFor(t, "backend-ci-logs-notfound")

	stdout, _, code := executePr(t, []string{"ci", "logs", "run-1"})
	if code != 4 {
		t.Fatalf("exit code = %d, want 4; stdout=%s", code, stdout)
	}
	var resp scriptout.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("decode response: %v (stdout=%s)", err, stdout)
	}
	if resp.Error == nil || resp.Error.Code != "not_found" {
		t.Fatalf("resp.Error = %+v", resp.Error)
	}
}

func TestRun_CiRerunFailed_Success(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-ci-rerun", map[string]string{
		"rerun_failed": `{"protocolVersion":1,"schemaVersion":1,"result":null}`,
	}, `{}`)
	writeCiConfigFor(t, "backend-ci-rerun")

	stdout, _, code := executePr(t, []string{"ci", "rerun-failed", "pr-1"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	var resp scriptout.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("decode response: %v (stdout=%s)", err, stdout)
	}
}

func TestRun_CiRerunFailed_NotFound_Exit4(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-ci-rerun-notfound", map[string]string{
		"rerun_failed": `{"protocolVersion":1,"schemaVersion":1,"error":{"code":"not_found","message":"pr pr-1 not found"}}`,
	}, `{}`)
	writeCiConfigFor(t, "backend-ci-rerun-notfound")

	stdout, _, code := executePr(t, []string{"ci", "rerun-failed", "pr-1"})
	if code != 4 {
		t.Fatalf("exit code = %d, want 4; stdout=%s", code, stdout)
	}
	var resp scriptout.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("decode response: %v (stdout=%s)", err, stdout)
	}
	if resp.Error == nil || resp.Error.Code != "not_found" {
		t.Fatalf("resp.Error = %+v", resp.Error)
	}
}

func TestRun_CiList_HumanOutput(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-ci-list-human", map[string]string{
		"list_runs": `{"protocolVersion":1,"schemaVersion":1,"result":[{"id":"run-1","name":"build","status":"completed","conclusion":"success","url":"u","provider":"github-actions","head_sha":"deadbeef","pr_id":"pr-1"}]}`,
	}, `{}`)
	writeCiConfigFor(t, "backend-ci-list-human")

	stdout, _, code := executePr(t, []string{"--output", "human", "ci", "list", "pr-1"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	if strings.Contains(stdout, "{") {
		t.Fatalf("human output must not contain raw JSON; stdout=%s", stdout)
	}
	for _, want := range []string{"ci runs (1)", "run-1", "build", "completed/success", "backend-ci-list-human: succeeded"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("human output missing %q; stdout=%s", want, stdout)
		}
	}
}

func TestRun_CiLogs_HumanOutput(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte("log output"))
	writeOpAwareFakeBackend(t, "backend-ci-logs-human", map[string]string{
		"get_logs": `{"protocolVersion":1,"schemaVersion":1,"result":"` + encoded + `"}`,
	}, `{}`)
	writeCiConfigFor(t, "backend-ci-logs-human")

	stdout, _, code := executePr(t, []string{"--output", "human", "ci", "logs", "run-1"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	if strings.TrimSpace(stdout) != "log output" {
		t.Fatalf("human logs output = %q, want the decoded log text verbatim", stdout)
	}
}

func TestRun_CiRerunFailed_HumanOutput(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-ci-rerun-human", map[string]string{
		"rerun_failed": `{"protocolVersion":1,"schemaVersion":1,"result":null}`,
	}, `{}`)
	writeCiConfigFor(t, "backend-ci-rerun-human")

	stdout, _, code := executePr(t, []string{"--output", "human", "ci", "rerun-failed", "pr-1"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	if !strings.Contains(stdout, "CI rerun triggered for PR pr-1") {
		t.Fatalf("human output = %q", stdout)
	}
}

// TestRun_CiLogs_MultipleBackends_FirstTriedSucceeds replaces the former
// TestRun_CiLogs_AmbiguousMultipleBackends_IsGenericFailure: "ci logs" is
// one of this docket's named id-keyed ops, so with two backends
// registered under connector.ci it no longer hard-fails — it tries each
// in registration order and returns the first non-not_found answer. Both
// fakes answer get_logs successfully with DIFFERENT log bytes; the
// outcome must be the FIRST-registered backend's (backend-ci-multi-a),
// proving registration order is honored.
func TestRun_CiLogs_MultipleBackends_FirstTriedSucceeds(t *testing.T) {
	encodedA := base64.StdEncoding.EncodeToString([]byte("log output A"))
	encodedB := base64.StdEncoding.EncodeToString([]byte("log output B"))
	writeOpAwareFakeBackend(t, "backend-ci-multi-a", map[string]string{
		"get_logs": `{"protocolVersion":1,"schemaVersion":1,"result":"` + encodedA + `"}`,
	}, `{}`)
	writeOpAwareFakeBackend(t, "backend-ci-multi-b", map[string]string{
		"get_logs": `{"protocolVersion":1,"schemaVersion":1,"result":"` + encodedB + `"}`,
	}, `{}`)
	writeCiConfigFor(t, "backend-ci-multi-a", "backend-ci-multi-b")

	stdout, _, code := executePr(t, []string{"ci", "logs", "run-1"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	var resp scriptout.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("decode response: %v (stdout=%s)", err, stdout)
	}
	var logs []byte
	if err := scriptout.Decode(resp.Result, &logs); err != nil {
		t.Fatalf("decode logs: %v", err)
	}
	if string(logs) != "log output A" {
		t.Fatalf("logs = %q, want the FIRST-registered backend's answer %q", logs, "log output A")
	}
}

// TestRun_CiLogs_MultipleBackends_FirstNotFound_SecondSucceeds covers the
// resolution policy's second branch: the first-tried backend answers
// not_found, so resolution tries the next registered backend and returns
// its non-not_found answer.
func TestRun_CiLogs_MultipleBackends_FirstNotFound_SecondSucceeds(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte("log output from second"))
	writeOpAwareFakeBackend(t, "backend-ci-multi-notfound", map[string]string{
		"get_logs": `{"protocolVersion":1,"schemaVersion":1,"error":{"code":"not_found","message":"run run-1 not found"}}`,
	}, `{}`)
	writeOpAwareFakeBackend(t, "backend-ci-multi-second", map[string]string{
		"get_logs": `{"protocolVersion":1,"schemaVersion":1,"result":"` + encoded + `"}`,
	}, `{}`)
	writeCiConfigFor(t, "backend-ci-multi-notfound", "backend-ci-multi-second")

	stdout, _, code := executePr(t, []string{"ci", "logs", "run-1"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	var resp scriptout.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("decode response: %v (stdout=%s)", err, stdout)
	}
	var logs []byte
	if err := scriptout.Decode(resp.Result, &logs); err != nil {
		t.Fatalf("decode logs: %v", err)
	}
	if string(logs) != "log output from second" {
		t.Fatalf("logs = %q, want the SECOND backend's answer after the first's not_found", logs)
	}
}

// TestRun_CiLogs_MultipleBackends_AllNotFound covers the resolution
// policy's third branch: every registered backend answers not_found, so the
// aggregate targeted-op result is not_found (CLI exit 4) — the same
// well-formed-negative-answer taxonomy a single-backend not_found already
// uses (TestRun_CiLogs_NotFound_Exit4 above), not a broken call.
func TestRun_CiLogs_MultipleBackends_AllNotFound(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-ci-multi-nf-a", map[string]string{
		"get_logs": `{"protocolVersion":1,"schemaVersion":1,"error":{"code":"not_found","message":"run run-1 not found in a"}}`,
	}, `{}`)
	writeOpAwareFakeBackend(t, "backend-ci-multi-nf-b", map[string]string{
		"get_logs": `{"protocolVersion":1,"schemaVersion":1,"error":{"code":"not_found","message":"run run-1 not found in b"}}`,
	}, `{}`)
	writeCiConfigFor(t, "backend-ci-multi-nf-a", "backend-ci-multi-nf-b")

	stdout, _, code := executePr(t, []string{"ci", "logs", "run-1"})
	if code != 4 {
		t.Fatalf("exit code = %d, want 4; stdout=%s", code, stdout)
	}
	var resp scriptout.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("decode response: %v (stdout=%s)", err, stdout)
	}
	if resp.Error == nil || resp.Error.Code != "not_found" {
		t.Fatalf("resp.Error = %+v", resp.Error)
	}
}

// TestRun_CiLogs_MultipleBackends_FirstError_ShortCircuits covers the
// resolution policy's short-circuit rule: a non-not_found error from the
// first-tried backend (here, unauthenticated) is returned immediately,
// without ever trying the second backend — proven by the second
// backend's own success response NOT appearing in the outcome.
func TestRun_CiLogs_MultipleBackends_FirstError_ShortCircuits(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte("should never be returned"))
	writeOpAwareFakeBackend(t, "backend-ci-multi-err-a", map[string]string{
		"get_logs": `{"protocolVersion":1,"schemaVersion":1,"error":{"code":"unauthenticated","message":"bad token"}}`,
	}, `{}`)
	writeOpAwareFakeBackend(t, "backend-ci-multi-err-b", map[string]string{
		"get_logs": `{"protocolVersion":1,"schemaVersion":1,"result":"` + encoded + `"}`,
	}, `{}`)
	writeCiConfigFor(t, "backend-ci-multi-err-a", "backend-ci-multi-err-b")

	stdout, _, code := executePr(t, []string{"ci", "logs", "run-1"})
	if code != 8 {
		t.Fatalf("exit code = %d, want 8 (non-not_found error is the generic failure code); stdout=%s", code, stdout)
	}
	var resp scriptout.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("decode response: %v (stdout=%s)", err, stdout)
	}
	if resp.Error == nil || resp.Error.Code != "unauthenticated" {
		t.Fatalf("resp.Error = %+v, want the first backend's unauthenticated error, never swallowed to fall through to the second", resp.Error)
	}
}
