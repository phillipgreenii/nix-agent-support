package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/cache"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// writeIssueConfigFor writes a connector.issue registry config naming
// backend as the sole registered issue backend. A distinct helper from
// pr_test.go's writeConfigFor (which is pr-specific) since both live in
// this same package main test binary.
func writeIssueConfigFor(t *testing.T, backend string) {
	t.Helper()
	dir := t.TempDir()
	cfg := dir + "/config.yaml"
	if err := os.WriteFile(cfg, []byte("connector:\n  issue:\n    - "+backend+"\n"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("PG_PR_CONFIG", cfg)
	// Phase 14 (bead pg2-2j5ac.42.2): see pr_test.go's writeConfigFor's
	// identical comment — "issue show"/"issue list" now read/write this
	// docket's umbrella entity cache too, so isolate it the same way.
	t.Setenv("XDG_STATE_HOME", dir)
}

func TestRun_IssueShow_Success(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-show", map[string]string{
		"show": `{"protocolVersion":1,"schemaVersion":1,"result":{"id":"issue-1","title":"t","state":"open","url":"u","priority":"High","labels":["a","b"],"issue_type":"Bug"}}`,
	}, `{}`)
	writeIssueConfigFor(t, "backend-issue-show")

	stdout, _, code := executePr(t, []string{"issue", "show", "issue-1"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}

	var resp scriptout.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("decode response: %v (stdout=%s)", err, stdout)
	}
	var issue schema.Issue
	if err := scriptout.Decode(resp.Result, &issue); err != nil {
		t.Fatalf("decode Issue: %v", err)
	}
	if issue.ID != "issue-1" || issue.Priority != "High" || issue.IssueType != "Bug" {
		t.Fatalf("issue = %+v", issue)
	}
	if len(issue.Labels) != 2 || issue.Labels[0] != "a" {
		t.Fatalf("issue.Labels = %+v", issue.Labels)
	}
}

func TestRun_IssueShow_NotFound_Exit4(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-show-notfound", map[string]string{
		"show": `{"protocolVersion":1,"schemaVersion":1,"error":{"code":"not_found","message":"issue issue-404 not found"}}`,
	}, `{}`)
	writeIssueConfigFor(t, "backend-issue-show-notfound")

	stdout, _, code := executePr(t, []string{"issue", "show", "issue-404"})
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

func TestRun_IssueCreate_Success(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-create", map[string]string{
		"create": `{"protocolVersion":1,"schemaVersion":1,"result":{"id":"issue-2","title":"new issue","state":"open"}}`,
	}, `{}`)
	writeIssueConfigFor(t, "backend-issue-create")

	stdout, _, code := executePr(t, []string{"issue", "create", "--title", "new issue"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	var resp scriptout.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("decode response: %v (stdout=%s)", err, stdout)
	}
	var issue schema.Issue
	if err := scriptout.Decode(resp.Result, &issue); err != nil {
		t.Fatalf("decode Issue: %v", err)
	}
	if issue.ID != "issue-2" || issue.Title != "new issue" {
		t.Fatalf("issue = %+v", issue)
	}
}

// TestRun_IssueCreate_WithDescription_Success locks in the CLI half of
// finding 33's fix: `pg-connector issue create` must accept a
// --description flag at all (it previously had none), reaching exit 0
// [review finding A-33].
func TestRun_IssueCreate_WithDescription_Success(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-create-desc", map[string]string{
		"create": `{"protocolVersion":1,"schemaVersion":1,"result":{"id":"issue-2","title":"new issue","state":"open","description":"a desc"}}`,
	}, `{}`)
	writeIssueConfigFor(t, "backend-issue-create-desc")

	stdout, _, code := executePr(t, []string{"issue", "create", "--title", "new issue", "--description", "a desc"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	var resp scriptout.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("decode response: %v (stdout=%s)", err, stdout)
	}
	var issue schema.Issue
	if err := scriptout.Decode(resp.Result, &issue); err != nil {
		t.Fatalf("decode Issue: %v", err)
	}
	if issue.Description != "a desc" {
		t.Fatalf("issue.Description = %q, want %q", issue.Description, "a desc")
	}
}

// TestRun_IssueCreate_WithMetadataAndParent_Success locks in bead
// pg2-2j5ac.28.3's own IssueInput widening at the CLI layer.
func TestRun_IssueCreate_WithMetadataAndParent_Success(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-create-meta", map[string]string{
		"create": `{"protocolVersion":1,"schemaVersion":1,"result":{"id":"issue-2","title":"new issue","state":"open","parent":"issue-0","metadata":{"foo":"bar"}}}`,
	}, `{}`)
	writeIssueConfigFor(t, "backend-issue-create-meta")

	stdout, _, code := executePr(t, []string{"issue", "create", "--title", "new issue", "--metadata", "foo=bar", "--parent", "issue-0"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	var resp scriptout.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("decode response: %v (stdout=%s)", err, stdout)
	}
	var issue schema.Issue
	if err := scriptout.Decode(resp.Result, &issue); err != nil {
		t.Fatalf("decode Issue: %v", err)
	}
	if issue.Parent != "issue-0" || issue.Metadata["foo"] != "bar" {
		t.Fatalf("issue = %+v", issue)
	}
}

func TestRun_IssueUpdate_Success(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-update", map[string]string{
		"update": `{"protocolVersion":1,"schemaVersion":1,"result":{"id":"issue-1","title":"new title","state":"open","priority":"P1"}}`,
	}, `{}`)
	writeIssueConfigFor(t, "backend-issue-update")

	stdout, _, code := executePr(t, []string{"issue", "update", "issue-1", "--title", "new title", "--priority", "P1", "--metadata", "foo=bar", "--add-label", "urgent", "--remove-label", "stale"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	var resp scriptout.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("decode response: %v (stdout=%s)", err, stdout)
	}
	var issue schema.Issue
	if err := scriptout.Decode(resp.Result, &issue); err != nil {
		t.Fatalf("decode Issue: %v", err)
	}
	if issue.Title != "new title" || issue.Priority != "P1" {
		t.Fatalf("issue = %+v", issue)
	}
}

// TestRun_IssueUpdate_StatusAndClearAssigneeReachWire pins pg2-1pt7r: --status
// and --clear-assignee are forwarded in the update op's fields.* shape.
func TestRun_IssueUpdate_StatusAndClearAssigneeReachWire(t *testing.T) {
	argvLog := filepath.Join(t.TempDir(), "argv.log")
	registerFake(t, "backend-issue-reopen", fakeAnswers(t, argvLog, nil, `{"protocolVersion":1,"schemaVersion":1,"result":{"id":"issue-1","state":"open"}}`))
	writeIssueConfigFor(t, "backend-issue-reopen")

	_, _, code := executePr(t, []string{"issue", "update", "issue-1", "--status", "open", "--clear-assignee"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	b, err := os.ReadFile(argvLog)
	if err != nil {
		t.Fatalf("read request log: %v", err)
	}
	for _, want := range []string{`"status":"open"`, `"clear_assignee":true`} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("backend request missing %s; got %s", want, b)
		}
	}
}

// TestRun_IssueUpdate_ClearDeferReachesWire pins pg2-vhs3e: --clear-defer is
// forwarded as fields.clear_defer, and is false when the flag is absent.
func TestRun_IssueUpdate_ClearDeferReachesWire(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"set", []string{"issue", "update", "issue-1", "--status", "open", "--clear-defer"}, `"clear_defer":true`},
		{"unset", []string{"issue", "update", "issue-1", "--status", "open"}, `"clear_defer":false`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			argvLog := filepath.Join(t.TempDir(), "argv.log")
			registerFake(t, "backend-issue-defer", fakeAnswers(t, argvLog, nil, `{"protocolVersion":1,"schemaVersion":1,"result":{"id":"issue-1","state":"open"}}`))
			writeIssueConfigFor(t, "backend-issue-defer")

			_, _, code := executePr(t, tc.args)
			if code != 0 {
				t.Fatalf("exit code = %d, want 0", code)
			}
			b, err := os.ReadFile(argvLog)
			if err != nil {
				t.Fatalf("read request log: %v", err)
			}
			if !strings.Contains(string(b), tc.want) {
				t.Fatalf("backend request missing %s; got %s", tc.want, b)
			}
		})
	}
}

// TestRun_IssueUpdate_DeferUntilReachesWire pins INV-DEFER-1: --defer-until
// is forwarded as fields.defer_until.
func TestRun_IssueUpdate_DeferUntilReachesWire(t *testing.T) {
	argvLog := filepath.Join(t.TempDir(), "argv.log")
	registerFake(t, "backend-issue-defer-until", fakeAnswers(t, argvLog, nil, `{"protocolVersion":1,"schemaVersion":1,"result":{"id":"issue-1","state":"open"}}`))
	writeIssueConfigFor(t, "backend-issue-defer-until")

	_, _, code := executePr(t, []string{"issue", "update", "issue-1", "--defer-until", "+2h"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	b, err := os.ReadFile(argvLog)
	if err != nil {
		t.Fatalf("read request log: %v", err)
	}
	if !strings.Contains(string(b), `"defer_until":"+2h"`) {
		t.Fatalf("backend request missing defer_until; got %s", b)
	}
}

// TestRun_IssueUpdate_ReleaseExpiredClaimReachesWire pins pg2-9rq3r: --release-expired-claim is
// forwarded as fields.release_expired_claim, and is false when the flag is absent.
func TestRun_IssueUpdate_ReleaseExpiredClaimReachesWire(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"set", []string{"issue", "update", "issue-1", "--status", "open", "--clear-assignee", "--release-expired-claim"}, `"release_expired_claim":true`},
		{"unset", []string{"issue", "update", "issue-1", "--status", "open"}, `"release_expired_claim":false`},
		{"claim-from", []string{"issue", "update", "issue-1", "--status", "open", "--clear-assignee", "--release-claim-from", "holder-9"}, `"release_claim_from":"holder-9"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			argvLog := filepath.Join(t.TempDir(), "argv.log")
			registerFake(t, "backend-issue-release", fakeAnswers(t, argvLog, nil, `{"protocolVersion":1,"schemaVersion":1,"result":{"id":"issue-1","state":"open"}}`))
			writeIssueConfigFor(t, "backend-issue-release")

			_, _, code := executePr(t, tc.args)
			if code != 0 {
				t.Fatalf("exit code = %d, want 0", code)
			}
			b, err := os.ReadFile(argvLog)
			if err != nil {
				t.Fatalf("read request log: %v", err)
			}
			if !strings.Contains(string(b), tc.want) {
				t.Fatalf("backend request missing %s; got %s", tc.want, b)
			}
		})
	}
}

func TestRun_IssueUpdate_NotFound_Exit4(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-update-notfound", map[string]string{
		"update": `{"protocolVersion":1,"schemaVersion":1,"error":{"code":"not_found","message":"issue issue-404 not found"}}`,
	}, `{}`)
	writeIssueConfigFor(t, "backend-issue-update-notfound")

	stdout, _, code := executePr(t, []string{"issue", "update", "issue-404", "--title", "x"})
	if code != 4 {
		t.Fatalf("exit code = %d, want 4; stdout=%s", code, stdout)
	}
}

// TestRun_IssueClose_ForceFlagOnTheWire pins pg2-jp5m8: --force reaches the
// backend as "force":true, and a plain close sends no force key at all, so an
// older backend is never handed an argument it did not ask for.
func TestRun_IssueClose_ForceFlagOnTheWire(t *testing.T) {
	writeEchoFakeBackend(t, "backend-issue-close-force")
	writeIssueConfigFor(t, "backend-issue-close-force")

	stdout, _, code := executePr(t, []string{"issue", "close", "issue-1", "--reason", "done", "--force"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	if !strings.Contains(stdout, `"force":true`) {
		t.Fatalf("--force did not reach the backend request: %s", stdout)
	}

	stdout, _, code = executePr(t, []string{"issue", "close", "issue-1", "--reason", "done"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	if strings.Contains(stdout, "force") {
		t.Fatalf("a plain close must not send a force key: %s", stdout)
	}
}

func TestRun_IssueClose_Success(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-close", map[string]string{
		"close": `{"protocolVersion":1,"schemaVersion":1,"result":null}`,
	}, `{}`)
	writeIssueConfigFor(t, "backend-issue-close")

	stdout, _, code := executePr(t, []string{"issue", "close", "issue-1", "--reason", "done"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	var resp scriptout.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("decode response: %v (stdout=%s)", err, stdout)
	}
	if resp.Error != nil {
		t.Fatalf("resp.Error = %+v, want nil", resp.Error)
	}
}

func TestRun_IssueClose_HumanOutput(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-close-human", map[string]string{
		"close": `{"protocolVersion":1,"schemaVersion":1,"result":null}`,
	}, `{}`)
	writeIssueConfigFor(t, "backend-issue-close-human")

	stdout, _, code := executePr(t, []string{"--output", "human", "issue", "close", "issue-1", "--reason", "done"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	if !strings.Contains(stdout, "Issue issue-1 closed") {
		t.Fatalf("human output = %q", stdout)
	}
}

func TestRun_IssueDeps_Success(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-deps", map[string]string{
		"deps": `{"protocolVersion":1,"schemaVersion":1,"result":{"ids":["issue-2","issue-3"]}}`,
	}, `{}`)
	writeIssueConfigFor(t, "backend-issue-deps")

	stdout, _, code := executePr(t, []string{"issue", "deps", "issue-1"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	var resp scriptout.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("decode response: %v (stdout=%s)", err, stdout)
	}
	var result schema.IssueDepsResult
	if err := scriptout.Decode(resp.Result, &result); err != nil {
		t.Fatalf("decode IssueDepsResult: %v", err)
	}
	if len(result.IDs) != 2 || result.IDs[0] != "issue-2" || result.IDs[1] != "issue-3" {
		t.Fatalf("IDs = %+v", result.IDs)
	}
}

func TestRun_IssueDeps_Full_HumanOutput(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-deps-full", map[string]string{
		"deps": `{"protocolVersion":1,"schemaVersion":1,"result":{"ids":["issue-2"],"entities":[{"id":"issue-2","title":"blocker","state":"open"}]}}`,
	}, `{}`)
	writeIssueConfigFor(t, "backend-issue-deps-full")

	stdout, _, code := executePr(t, []string{"--output", "human", "issue", "deps", "issue-1", "--full"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	for _, want := range []string{"deps (1): issue-2", `[issue-2] "blocker" [open]`} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("human output missing %q; stdout=%s", want, stdout)
		}
	}
}

func TestRun_IssueDeps_FiltersAndEdges_HumanOutput(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-deps-edges", map[string]string{
		"deps": `{"protocolVersion":1,"schemaVersion":1,"result":{"ids":["issue-2"],"edges":[{"from":"issue-2","to":"issue-1","type":"related"}]}}`,
	}, `{}`)
	writeIssueConfigFor(t, "backend-issue-deps-edges")

	stdout, _, code := executePr(t, []string{
		"--output", "human", "issue", "deps", "issue-1",
		"--type", "related", "--type", "blocks", "--direction", "blocking", "--depth", "1",
	})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	if !strings.Contains(stdout, "issue-2 -[related]-> issue-1") {
		t.Fatalf("human output missing the edge; stdout=%s", stdout)
	}
}

func TestRun_IssueComment_Success(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-comment", map[string]string{
		"comment": `{"protocolVersion":1,"schemaVersion":1,"result":null}`,
	}, `{}`)
	writeIssueConfigFor(t, "backend-issue-comment")

	stdout, _, code := executePr(t, []string{"issue", "comment", "issue-1", "--body", "a comment"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	var resp scriptout.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("decode response: %v (stdout=%s)", err, stdout)
	}
	if resp.Error != nil {
		t.Fatalf("resp.Error = %+v, want nil", resp.Error)
	}
}

func TestRun_IssueTransition_Success(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-transition", map[string]string{
		"transition": `{"protocolVersion":1,"schemaVersion":1,"result":null}`,
	}, `{}`)
	writeIssueConfigFor(t, "backend-issue-transition")

	stdout, _, code := executePr(t, []string{"issue", "transition", "issue-1", "--state", "Done"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	var resp scriptout.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("decode response: %v (stdout=%s)", err, stdout)
	}
	if resp.Error != nil {
		t.Fatalf("resp.Error = %+v, want nil", resp.Error)
	}
}

func TestRun_IssueTransition_NotFound_Exit4(t *testing.T) {
	// Transition on an unknown issue id is a well-formed negative answer
	// under the targeted-op scheme (CLI exit 4), not a broken call.
	writeOpAwareFakeBackend(t, "backend-issue-transition-notfound", map[string]string{
		"transition": `{"protocolVersion":1,"schemaVersion":1,"error":{"code":"not_found","message":"issue issue-404 not found"}}`,
	}, `{}`)
	writeIssueConfigFor(t, "backend-issue-transition-notfound")

	stdout, _, code := executePr(t, []string{"issue", "transition", "issue-404", "--state", "Done"})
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

func TestRun_IssueTransition_VocabularyMismatch_PassesToBackendAndIsGenericFailure(t *testing.T) {
	// transition's target-state vocabulary is backend-declared, never a
	// fixed Go enum, so there is no client-side --state validation. The
	// request must actually reach the backend, and an unrecognized
	// target state is reported by the backend as a well-formed (non
	// not_found) error, which maps to the generic exit-1 failure code —
	// never exit 4 (not_found is reserved for a genuinely missing entity,
	// not an invalid vocabulary value).
	writeOpAwareFakeBackend(t, "backend-issue-transition-vocab", map[string]string{
		"transition": `{"protocolVersion":1,"schemaVersion":1,"error":{"code":"unavailable","message":"target state \"bogus\" not in vocabulary"}}`,
	}, `{}`)
	writeIssueConfigFor(t, "backend-issue-transition-vocab")

	stdout, _, code := executePr(t, []string{"issue", "transition", "issue-1", "--state", "bogus"})
	if code != 3 {
		t.Fatalf("exit code = %d, want 3; stdout=%s", code, stdout)
	}
	var resp scriptout.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("decode response: %v (stdout=%s)", err, stdout)
	}
	if resp.Error == nil || resp.Error.Code == "not_found" {
		t.Fatalf("resp.Error = %+v, want a non-not_found error", resp.Error)
	}
}

func TestRun_IssueShow_HumanOutput(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-show-human", map[string]string{
		"show": `{"protocolVersion":1,"schemaVersion":1,"result":{"id":"issue-1","title":"t","state":"open","url":"u","priority":"High","labels":["a","b"],"issue_type":"Bug"}}`,
	}, `{}`)
	writeIssueConfigFor(t, "backend-issue-show-human")

	stdout, _, code := executePr(t, []string{"--output", "human", "issue", "show", "issue-1"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	if strings.Contains(stdout, "{") {
		t.Fatalf("human output must not contain raw JSON; stdout=%s", stdout)
	}
	for _, want := range []string{"issue issue-1", "[open]", "priority: High", "type: Bug", "labels: a, b"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("human output missing %q; stdout=%s", want, stdout)
		}
	}
}

// TestRun_IssueShow_HumanOutput_IncludesDescriptionAssigneeParentDeps locks
// in the CLI-rendering half of finding 33's fix: once Show's response
// carries description/assignee/parent/deps (schema.Issue side, verified in
// pkg/schema and cmd/pg-connector-issue-beads/internal), formatIssue must
// actually display them in human mode rather than silently dropping them
// again at this last rendering step [review finding A-33].
func TestRun_IssueShow_HumanOutput_IncludesDescriptionAssigneeParentDeps(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-show-human-fields", map[string]string{
		"show": `{"protocolVersion":1,"schemaVersion":1,"result":{"id":"issue-1","title":"t","state":"open",` +
			`"priority":"P1","assignee":"someone@example.com","parent":"issue-0",` +
			`"deps":[{"id":"issue-0","type":"parent-child"}],"description":"a desc"}}`,
	}, `{}`)
	writeIssueConfigFor(t, "backend-issue-show-human-fields")

	stdout, _, code := executePr(t, []string{"--output", "human", "issue", "show", "issue-1"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	for _, want := range []string{
		"assignee: someone@example.com",
		"parent: issue-0",
		"deps: issue-0 (parent-child)",
		"description: a desc",
	} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("human output missing %q; stdout=%s", want, stdout)
		}
	}
}

func TestRun_IssueCreate_HumanOutput(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-create-human", map[string]string{
		"create": `{"protocolVersion":1,"schemaVersion":1,"result":{"id":"issue-2","title":"new issue","state":"open"}}`,
	}, `{}`)
	writeIssueConfigFor(t, "backend-issue-create-human")

	stdout, _, code := executePr(t, []string{"--output", "human", "issue", "create", "--title", "new issue"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	if !strings.Contains(stdout, "created issue issue-2") {
		t.Fatalf("human output = %q", stdout)
	}
}

func TestRun_IssueComment_HumanOutput(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-comment-human", map[string]string{
		"comment": `{"protocolVersion":1,"schemaVersion":1,"result":null}`,
	}, `{}`)
	writeIssueConfigFor(t, "backend-issue-comment-human")

	stdout, _, code := executePr(t, []string{"--output", "human", "issue", "comment", "issue-1", "--body", "a comment"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	if !strings.Contains(stdout, "Comment added to issue issue-1") {
		t.Fatalf("human output = %q", stdout)
	}
}

func TestRun_IssueTransition_HumanOutput(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-transition-human", map[string]string{
		"transition": `{"protocolVersion":1,"schemaVersion":1,"result":null}`,
	}, `{}`)
	writeIssueConfigFor(t, "backend-issue-transition-human")

	stdout, _, code := executePr(t, []string{"--output", "human", "issue", "transition", "issue-1", "--state", "Done"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	if !strings.Contains(stdout, "Issue issue-1 transitioned to Done") {
		t.Fatalf("human output = %q", stdout)
	}
}

func TestRun_IssueShow_NoBackendRegistered_IsGenericFailure(t *testing.T) {
	dir := t.TempDir()
	cfg := dir + "/config.yaml"
	if err := os.WriteFile(cfg, []byte("connector: {}\n"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("PG_PR_CONFIG", cfg)

	stdout, _, code := executePr(t, []string{"issue", "show", "issue-1"})
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	// Regression for bug pg2-njx27: a Tier-1 "no backend registered"
	// failure must still produce a JSON error envelope on stdout, not an
	// empty stdout with the message only as stderr prose.
	var resp scriptout.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("stdout is not a JSON envelope: %v; stdout=%q", err, stdout)
	}
	if resp.Error == nil || !strings.Contains(resp.Error.Message, "no backend registered") {
		t.Fatalf("resp.Error = %+v, want a message naming the no-backend-registered failure", resp.Error)
	}
}

// TestRun_IssueCreate_AmbiguousMultipleBackends_IsGenericFailure is the
// regression this packet's own acceptance criteria requires: issue create
// is the one id-less write routed through the same dispatch path as the
// id-keyed ops (issue show/comment/transition, ci get_logs/rerun_failed,
// pr show/files/commits) — the multi-instance try-each resolution
// policy is scoped to id-keyed ops only, by this phase's own operator
// ruling, so create must be BYTE-FOR-BYTE unchanged at N > 1: it stays
// on Dispatch (never DispatchTargeted), keeps hard-failing with the
// exact pre-existing error message and CLI exit code, and never
// attempts a fan-out/try-each across the two registered backends. This
// is the same generic exit-1 CLI failure path
// TestRun_CiLogs_AmbiguousMultipleBackends_IsGenericFailure used to
// assert for ci logs before this packet's change — that assertion moved
// to ci logs' own new multi-backend resolution tests in ci_test.go; this
// test keeps it alive for create, the one op it still applies to.
// TestRun_IssueList_Success_FullEntities is a baseline sanity check for
// "issue list" without --ids-only: the pre-existing, already-correct path
// (entities populated, present_ids populated alongside it per
// IssueListResult's "always populated regardless of ids_only" contract).
// There was no existing coverage of "issue list" at all before bug
// pg2-v6vhk's fix.
func TestRun_IssueList_Success_FullEntities(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-list", map[string]string{
		"list": `{"protocolVersion":1,"schemaVersion":1,"result":{"entities":[{"id":"issue-1","title":"t","state":"open"}],"present_ids":["issue-1"],"cursor":null,"truncated":false}}`,
	}, `{}`)
	writeIssueConfigFor(t, "backend-issue-list")

	stdout, _, code := executePr(t, []string{"issue", "list", "--query", "mine"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}

	var outcome issueListOutcome
	if err := json.Unmarshal([]byte(stdout), &outcome); err != nil {
		t.Fatalf("decode outcome: %v (stdout=%s)", err, stdout)
	}
	if len(outcome.Entities) != 1 || outcome.Entities[0].ID != "issue-1" {
		t.Fatalf("outcome.Entities = %+v", outcome.Entities)
	}
	if len(outcome.PresentIDs) != 1 || outcome.PresentIDs[0] != "issue-1" {
		t.Fatalf("outcome.PresentIDs = %+v", outcome.PresentIDs)
	}
	if len(outcome.Sources) != 1 || outcome.Sources[0].Status != SourceSucceeded || outcome.Sources[0].Count != 1 {
		t.Fatalf("outcome.Sources = %+v", outcome.Sources)
	}
}

// TestRun_IssueList_IdsOnly_ReturnsPresentIDsNotEmptyEntities is the
// regression test for bug pg2-v6vhk: `pg-connector issue list --ids-only`
// always returned an empty entities array despite sources[].count
// correctly reporting the real match count. Root cause: fanOutIssueList
// (issue.go) only ever forwarded a backend's result.Entities into the
// umbrella outcome; with ids_only true, a backend correctly leaves its
// own Entities empty per IssueListResult's documented ids_only contract
// (pkg/schema/issue.go) and populates only PresentIDs instead, so the
// concatenation step appended nothing and the caller had no way to
// recover the matched ids at all. The fix surfaces PresentIDs on
// issueListOutcome itself.
func TestRun_IssueList_IdsOnly_ReturnsPresentIDsNotEmptyEntities(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-list-ids", map[string]string{
		"list": `{"protocolVersion":1,"schemaVersion":1,"result":{"entities":[],"present_ids":["issue-1","issue-2"],"cursor":null,"truncated":false}}`,
	}, `{}`)
	writeIssueConfigFor(t, "backend-issue-list-ids")

	stdout, _, code := executePr(t, []string{"issue", "list", "--query", "mine", "--ids-only"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}

	var outcome issueListOutcome
	if err := json.Unmarshal([]byte(stdout), &outcome); err != nil {
		t.Fatalf("decode outcome: %v (stdout=%s)", err, stdout)
	}
	if len(outcome.Entities) != 0 {
		t.Fatalf("outcome.Entities = %+v, want empty (ids_only leaves entities empty by design)", outcome.Entities)
	}
	if len(outcome.PresentIDs) != 2 || outcome.PresentIDs[0] != "issue-1" || outcome.PresentIDs[1] != "issue-2" {
		t.Fatalf("outcome.PresentIDs = %+v, want both matched ids surfaced (the bug: this was always empty)", outcome.PresentIDs)
	}
	if len(outcome.Sources) != 1 || outcome.Sources[0].Status != SourceSucceeded || outcome.Sources[0].Count != 2 {
		t.Fatalf("outcome.Sources = %+v, want count 2 (sources[].count already worked pre-fix)", outcome.Sources)
	}
}

// TestRun_IssueList_IdsOnly_FanOut_ConcatenatesPresentIDsAcrossBackends
// proves the fix also works across a multi-backend fan-out, mirroring
// pr_test.go's identical proof for "pr list" — present_ids from every
// queried backend must concatenate, exactly like entities does in the
// non-ids_only case.
func TestRun_IssueList_IdsOnly_FanOut_ConcatenatesPresentIDsAcrossBackends(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-list-a", map[string]string{
		"list": `{"protocolVersion":1,"schemaVersion":1,"result":{"entities":[],"present_ids":["issue-1"],"cursor":null,"truncated":false}}`,
	}, `{}`)
	writeOpAwareFakeBackend(t, "backend-issue-list-b", map[string]string{
		"list": `{"protocolVersion":1,"schemaVersion":1,"result":{"entities":[],"present_ids":["issue-2"],"cursor":null,"truncated":false}}`,
	}, `{}`)
	// writeIssueConfigFor only supports a single backend -- issue list's
	// fan-out needs its own list-valued "connector.issue" block with two
	// entries, so build the config directly (mirroring pr_test.go's
	// identical multi-backend fan-out fixture).
	dir := t.TempDir()
	cfg := dir + "/config.yaml"
	if err := os.WriteFile(cfg, []byte("connector:\n  issue:\n    - backend-issue-list-a\n    - backend-issue-list-b\n"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("PG_PR_CONFIG", cfg)

	stdout, _, code := executePr(t, []string{"issue", "list", "--query", "team", "--ids-only"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}

	var outcome issueListOutcome
	if err := json.Unmarshal([]byte(stdout), &outcome); err != nil {
		t.Fatalf("decode outcome: %v (stdout=%s)", err, stdout)
	}
	if len(outcome.PresentIDs) != 2 {
		t.Fatalf("outcome.PresentIDs = %+v, want 2 concatenated ids across both backends", outcome.PresentIDs)
	}
	if len(outcome.Sources) != 2 {
		t.Fatalf("outcome.Sources = %+v, want one row per backend, never collapsed", outcome.Sources)
	}
}

// TestRun_IssueList_IdsOnly_HumanOutput_ShowsIDsNotNone covers the human
// (--output human) rendering path, which branched on len(Entities) alone
// before the fix and so always printed "issues: (none)" for --ids-only
// regardless of how many ids actually matched.
func TestRun_IssueList_IdsOnly_HumanOutput_ShowsIDsNotNone(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-list-human", map[string]string{
		"list": `{"protocolVersion":1,"schemaVersion":1,"result":{"entities":[],"present_ids":["issue-1"],"cursor":null,"truncated":false}}`,
	}, `{}`)
	writeIssueConfigFor(t, "backend-issue-list-human")

	stdout, _, code := executePr(t, []string{"--output", "human", "issue", "list", "--query", "mine", "--ids-only"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	if strings.Contains(stdout, "issues: (none)") {
		t.Fatalf("human output = %q, want it to show the matched id, not report zero matches", stdout)
	}
	if !strings.Contains(stdout, "issue-1") {
		t.Fatalf("human output = %q, want it to contain the matched id", stdout)
	}
}

func TestRun_IssueCreate_AmbiguousMultipleBackends_IsGenericFailure(t *testing.T) {
	dir := t.TempDir()
	cfg := dir + "/config.yaml"
	if err := os.WriteFile(cfg, []byte("connector:\n  issue:\n    - backend-issue-create-a\n    - backend-issue-create-b\n"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("PG_PR_CONFIG", cfg)

	// Deliberately no fake backend binaries are written for
	// backend-issue-create-a/-b: Dispatch's hard-fail-at-N>1 check must
	// reject this registration before ever attempting to exec either
	// one, exactly as it always has — mirroring the pre-existing (now
	// superseded for ci logs) ambiguous-backends test's own fixture
	// style.
	stdout, _, code := executePr(t, []string{"issue", "create", "--title", "new issue"})
	if code != 1 {
		t.Fatalf("exit code = %d, want 1 (unchanged generic CLI failure); stdout=%s", code, stdout)
	}
	var resp scriptout.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("stdout is not a JSON envelope: %v; stdout=%q", err, stdout)
	}
	if resp.Error == nil || !strings.Contains(resp.Error.Message, "backends registered") {
		t.Fatalf("resp.Error = %+v, want the same ambiguous-registration message Dispatch has always produced", resp.Error)
	}
}

// TestIssueShowCacheFallback_ServesStaleOnBackendUnavailable mirrors
// pr_test.go's TestPrShowCacheFallback_ServesStaleOnBackendUnavailable:
// proves issue.go's newIssueShowCmd wiring (dispatchShowWithCache +
// putLiveEntity) end to end through the real CLI entry point.
func TestIssueShowCacheFallback_ServesStaleOnBackendUnavailable(t *testing.T) {
	liveAsOf := time.Now().UTC().Format(time.RFC3339)
	writeOpAwareFakeBackend(t, "backend-issue-cache-fallback", map[string]string{
		"show": fmt.Sprintf(`{"protocolVersion":1,"schemaVersion":1,"result":{"id":"issue-1","title":"t","state":"open","url":"u","as_of":%q,"stale":false}}`, liveAsOf),
	}, `{"protocolVersion":1,"schemaVersions":{"issue":1},"ops":["capabilities","show"]}`)
	writeIssueConfigFor(t, "backend-issue-cache-fallback")

	stdout, _, code := executePr(t, []string{"issue", "show", "issue-1"})
	if code != 0 {
		t.Fatalf("live show exit code = %d, want 0; stdout=%s", code, stdout)
	}
	var resp scriptout.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	var issue schema.Issue
	if err := scriptout.Decode(resp.Result, &issue); err != nil {
		t.Fatalf("decode issue: %v", err)
	}
	if issue.Stale {
		t.Fatal("live issue.Stale = true, want false")
	}

	writeOpAwareFakeBackend(t, "backend-issue-cache-fallback", map[string]string{
		"show": `{"protocolVersion":1,"schemaVersion":1,"error":{"code":"unavailable","message":"backend down"}}`,
	}, `{"protocolVersion":1,"schemaVersions":{"issue":1},"ops":["capabilities","show"]}`)

	// --fresh skips the read-through so the stale fallback is what is
	// exercised (INV-CACHE-5).
	stdout2, _, code2 := executePr(t, []string{"issue", "show", "issue-1", "--fresh"})
	if code2 != 0 {
		t.Fatalf("cache-fallback show exit code = %d, want 0 (a stale-but-served read); stdout=%s", code2, stdout2)
	}
	var resp2 scriptout.Response
	if err := json.Unmarshal([]byte(stdout2), &resp2); err != nil {
		t.Fatalf("decode response 2: %v", err)
	}
	var issue2 schema.Issue
	if err := scriptout.Decode(resp2.Result, &issue2); err != nil {
		t.Fatalf("decode issue 2: %v", err)
	}
	if !issue2.Stale {
		t.Fatal("cache-fallback issue.Stale = false, want true")
	}
	if issue2.AsOf != liveAsOf {
		t.Fatalf("cache-fallback issue.AsOf = %q, want the ORIGINAL live as_of %q", issue2.AsOf, liveAsOf)
	}
	if issue2.ID != "issue-1" {
		t.Fatalf("cache-fallback issue.ID = %q, want issue-1", issue2.ID)
	}
}

// ---- issue children (bead pg2-nd60k) ----

const (
	unknownOpResponse = `{"protocolVersion":1,"schemaVersion":1,"error":{"code":"unknown_op","message":"no such op"}}`
	notFoundResponse  = `{"protocolVersion":1,"schemaVersion":1,"error":{"code":"not_found","message":"no such issue"}}`
	childrenResponse  = `{"protocolVersion":1,"schemaVersion":1,"result":{"children":[` +
		`{"id":"bd-1.1","title":"kid one","state":"open"},{"id":"bd-1.2","title":"kid two","state":"deferred"}]}}`
)

func writeIssueConfigForBackends(t *testing.T, backends ...string) {
	t.Helper()
	dir := t.TempDir()
	cfg := dir + "/config.yaml"
	body := "connector:\n  issue:\n"
	for _, b := range backends {
		body += "    - " + b + "\n"
	}
	if err := os.WriteFile(cfg, []byte(body), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("PG_PR_CONFIG", cfg)
	t.Setenv("XDG_STATE_HOME", dir)
}

func decodeChildren(t *testing.T, stdout string) []schema.Issue {
	t.Helper()
	var resp scriptout.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("decode response: %v (stdout=%s)", err, stdout)
	}
	var result schema.IssueChildrenResult
	if err := scriptout.Decode(resp.Result, &result); err != nil {
		t.Fatalf("decode IssueChildrenResult: %v (stdout=%s)", err, stdout)
	}
	return result.Children
}

func TestRun_IssueChildren_Success(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-children", map[string]string{"children": childrenResponse}, unknownOpResponse)
	writeIssueConfigFor(t, "backend-issue-children")

	stdout, _, code := executePr(t, []string{"issue", "children", "bd-1"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	kids := decodeChildren(t, stdout)
	if len(kids) != 2 || kids[0].ID != "bd-1.1" || kids[1].State != "deferred" {
		t.Fatalf("children = %+v", kids)
	}
}

func TestRun_IssueChildren_HumanOutput(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-children-human", map[string]string{"children": childrenResponse}, unknownOpResponse)
	writeIssueConfigFor(t, "backend-issue-children-human")

	stdout, _, code := executePr(t, []string{"--output", "human", "issue", "children", "bd-1"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	for _, want := range []string{"children (2):", `[bd-1.1] "kid one" [open]`, `[bd-1.2] "kid two" [deferred]`} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("human output missing %q; stdout=%s", want, stdout)
		}
	}
}

func TestRun_IssueChildren_NoChildrenIsSuccessWithEmptyList(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-children-none", map[string]string{
		"children": `{"protocolVersion":1,"schemaVersion":1,"result":{"children":[]}}`,
	}, unknownOpResponse)
	writeIssueConfigFor(t, "backend-issue-children-none")

	stdout, _, code := executePr(t, []string{"issue", "children", "bd-1"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	if kids := decodeChildren(t, stdout); len(kids) != 0 {
		t.Fatalf("children = %+v, want none", kids)
	}
}

// TestRun_IssueChildren_BackendErrorFailsClosed: any backend error is a
// non-zero exit with the error on the wire, never an empty success.
func TestRun_IssueChildren_BackendErrorFailsClosed(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-children-down", map[string]string{
		"children": `{"protocolVersion":1,"schemaVersion":1,"error":{"code":"unavailable","message":"bd down"}}`,
	}, unknownOpResponse)
	writeIssueConfigFor(t, "backend-issue-children-down")

	stdout, _, code := executePr(t, []string{"issue", "children", "bd-1"})
	if code == 0 {
		t.Fatalf("exit code = 0, want non-zero; stdout=%s", stdout)
	}
	if !strings.Contains(stdout, `"unavailable"`) {
		t.Fatalf("stdout = %s, want the unavailable error", stdout)
	}
}

// TestRun_IssueChildren_BypassesEntityCache: children is a live
// read. The fake backend answers children only; a cache-served answer would
// need a prior show, and the call must leave no issue cache entry behind.
func TestRun_IssueChildren_BypassesEntityCache(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-children-live", map[string]string{"children": childrenResponse}, unknownOpResponse)
	writeIssueConfigFor(t, "backend-issue-children-live")
	stateDir := os.Getenv("XDG_STATE_HOME")

	for i := 0; i < 2; i++ {
		if _, _, code := executePr(t, []string{"issue", "children", "bd-1"}); code != 0 {
			t.Fatalf("call %d exit code = %d", i, code)
		}
	}
	// The default entity cache lives under XDG_STATE_HOME; a live read must
	// not have created any file there.
	entries, err := os.ReadDir(stateDir)
	if err != nil {
		t.Fatalf("read state dir: %v", err)
	}
	for _, e := range entries {
		if e.Name() != "config.yaml" {
			t.Fatalf("children wrote %q under XDG_STATE_HOME; it must bypass the entity cache", e.Name())
		}
	}
}

// TestIssueChildrenBeadsWithJiraRegistered: with a Jira-style backend (no
// children op, answers unknown_op) registered BEFORE the beads backend, a
// bead id still resolves against beads. Without skipping unknown_op the
// first backend's answer would end the call.
func TestIssueChildrenBeadsWithJiraRegistered(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-jira-like", map[string]string{}, unknownOpResponse)
	writeOpAwareFakeBackend(t, "backend-issue-beads-like", map[string]string{"children": childrenResponse}, notFoundResponse)
	writeIssueConfigForBackends(t, "backend-issue-jira-like", "backend-issue-beads-like")

	stdout, _, code := executePr(t, []string{"issue", "children", "bd-1"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	if kids := decodeChildren(t, stdout); len(kids) != 2 || kids[0].ID != "bd-1.1" {
		t.Fatalf("children = %+v", kids)
	}

	// Pinning the backend that lacks the op reports unknown_op, not a skip.
	stdout, _, code = executePr(t, []string{"issue", "children", "bd-1", "--backend", "backend-issue-jira-like"})
	if code == 0 || !strings.Contains(stdout, `"unknown_op"`) {
		t.Fatalf("pinned to the backend without the op: code = %d, stdout=%s; want non-zero unknown_op", code, stdout)
	}
}

// TestIssueChildren_NoBackendImplementsOpIsUnknownOp: every registered
// backend lacking the op fails the call with unknown_op (fail closed).
func TestIssueChildren_NoBackendImplementsOpIsUnknownOp(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-no-children-a", map[string]string{}, unknownOpResponse)
	writeOpAwareFakeBackend(t, "backend-issue-no-children-b", map[string]string{}, unknownOpResponse)
	writeIssueConfigForBackends(t, "backend-issue-no-children-a", "backend-issue-no-children-b")

	stdout, _, code := executePr(t, []string{"issue", "children", "bd-1"})
	if code == 0 || !strings.Contains(stdout, `"unknown_op"`) {
		t.Fatalf("code = %d, stdout=%s; want non-zero unknown_op", code, stdout)
	}
}

// TestIssueChildren_UnknownIDWithOneBackendLackingOpIsNotFound: a not_found
// from the backend that does implement the op wins over the other backend's
// unknown_op, since it says the id is unknown.
func TestIssueChildren_UnknownIDWithOneBackendLackingOpIsNotFound(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-lacks-op", map[string]string{}, unknownOpResponse)
	writeOpAwareFakeBackend(t, "backend-issue-has-op", map[string]string{"children": notFoundResponse}, unknownOpResponse)
	writeIssueConfigForBackends(t, "backend-issue-has-op", "backend-issue-lacks-op")

	stdout, _, code := executePr(t, []string{"issue", "children", "zz-9"})
	if code == 0 || !strings.Contains(stdout, `"not_found"`) {
		t.Fatalf("code = %d, stdout=%s; want non-zero not_found", code, stdout)
	}
}

// TestIssueChildren_OtherErrorShortCircuits: an error that is neither
// not_found nor unknown_op ends the call; the next backend is never tried.
func TestIssueChildren_OtherErrorShortCircuits(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-issue-erroring", map[string]string{
		"children": `{"protocolVersion":1,"schemaVersion":1,"error":{"code":"unavailable","message":"bd down"}}`,
	}, unknownOpResponse)
	writeOpAwareFakeBackend(t, "backend-issue-healthy", map[string]string{"children": childrenResponse}, unknownOpResponse)
	writeIssueConfigForBackends(t, "backend-issue-erroring", "backend-issue-healthy")

	stdout, _, code := executePr(t, []string{"issue", "children", "bd-1"})
	if code == 0 || !strings.Contains(stdout, `"unavailable"`) || strings.Contains(stdout, "bd-1.1") {
		t.Fatalf("code = %d, stdout=%s; want the first backend's unavailable error and no children", code, stdout)
	}
}

// TestRun_IssueList_WritesTheListingBackWithOneCacheSave pins the poll-cost
// fix of bead pg2-z0qfu. `issue list` writes every listed entity through to
// the umbrella entity cache; it used to do so one entity at a time, and each
// write re-read and re-wrote the WHOLE cache file, so a 150-issue poll cost
// about 3 CPU-s while bd plus the backend cost about 0.2. The listing is now
// written back with one load, evict and save. The negative control is the old
// per-entity loop: it makes this test fail with one save per entity.
func TestRun_IssueList_WritesTheListingBackWithOneCacheSave(t *testing.T) {
	const backend = "backend-issue-list-batch"
	const n = 40
	asOf := time.Now().UTC().Format(time.RFC3339)
	entities := make([]string, 0, n)
	ids := make([]string, 0, n)
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("issue-%02d", i)
		ids = append(ids, fmt.Sprintf("%q", id))
		entities = append(entities, fmt.Sprintf(`{"id":%q,"title":"t","state":"open","as_of":%q,"stale":false}`, id, asOf))
	}
	writeOpAwareFakeBackend(t, backend, map[string]string{
		"list": fmt.Sprintf(`{"protocolVersion":1,"schemaVersion":1,"result":{"entities":[%s],"present_ids":[%s],"cursor":null,"truncated":false}}`,
			strings.Join(entities, ","), strings.Join(ids, ",")),
	}, `{}`)
	writeIssueConfigFor(t, backend)

	before := cache.Saves.Load()
	stdout, _, code := executePr(t, []string{"issue", "list", "--query", "mine"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	if got := cache.Saves.Load() - before; got != 1 {
		t.Fatalf("a %d-entity listing made %d cache saves, want exactly 1 (one load/evict/save per listing, not per entity)", n, got)
	}

	// The batch must still cache every listed entity.
	c, err := cache.Load(cache.Ref{Type: "issue", Backend: backend})
	if err != nil {
		t.Fatalf("loadCache: %v", err)
	}
	if len(c.Entries) != n {
		t.Fatalf("cache holds %d entries, want all %d listed entities", len(c.Entries), n)
	}
	for _, id := range []string{"issue-00", "issue-39"} {
		if _, ok := c.Entries[id]; !ok {
			t.Fatalf("cache is missing listed entity %s", id)
		}
	}
}

func TestRun_IssueCreate_DepFlagFillsDeps(t *testing.T) {
	writeEchoFakeBackend(t, "backend-issue-create-dep")
	writeIssueConfigFor(t, "backend-issue-create-dep")

	stdout, _, code := executePr(t, []string{"issue", "create", "--title", "t", "--dep", "blocks:issue-1", "--dep", "related:issue-2"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	if !strings.Contains(stdout, `"deps":[{"id":"issue-1","type":"blocks"},{"id":"issue-2","type":"related"}]`) {
		t.Fatalf("request deps not as expected: %s", stdout)
	}
}

func TestRun_IssueCreate_MalformedDepFlagFailsBeforeDispatch(t *testing.T) {
	writeEchoFakeBackend(t, "backend-issue-create-baddep")
	writeIssueConfigFor(t, "backend-issue-create-baddep")

	stdout, _, code := executePr(t, []string{"issue", "create", "--title", "t", "--dep", "blocks"})
	if code == 0 {
		t.Fatalf("a malformed --dep must fail; stdout=%s", stdout)
	}
	if strings.Contains(stdout, `"op":"create"`) {
		t.Fatalf("create reached the backend: %s", stdout)
	}
}
