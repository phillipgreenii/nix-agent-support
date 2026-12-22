package pgconnector

import (
	"encoding/json"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

func mustJSON(cmd string) json.RawMessage {
	b, _ := json.Marshal(hookio.BashToolInput{Command: cmd})
	return b
}

// evalPgConnector is the shared one-command driver.
func evalPgConnector(t *testing.T, cmd string) hookio.RuleResult {
	t.Helper()
	return hookio.Verdict(New().Evaluate(&hookio.HookInput{
		ToolName:  "Bash",
		ToolInput: mustJSON(cmd),
	}))
}

// TestPgConnector_IssueGrantedVerbs_Approve pins the four verbs
// PG_ROUTER_CCPOOL_HANDLER_CONFIG's allowedTools already grants (bead
// pg2-s9zh5) to Approve, bare and with a --backend flag.
func TestPgConnector_IssueGrantedVerbs_Approve(t *testing.T) {
	cmds := []string{
		"pg-connector issue show pg2-itxtv",
		"pg-connector issue show pg2-itxtv --backend pg-connector-issue-beads",
		// --fresh is a no-value bool (bead pg2-e2h4q; pg-desk gather passes it).
		"pg-connector issue show pg2-itxtv --fresh",
		"pg-connector issue show --fresh pg2-itxtv",
		"pg-connector issue comment pg2-itxtv --body hi",
		"pg-connector issue update pg2-itxtv --add-label human",
		"pg-connector issue close pg2-itxtv",
	}
	for _, cmd := range cmds {
		if got := evalPgConnector(t, cmd); got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s (%s), want Approve", cmd, got.Decision, got.Reason)
		}
	}
}

// TestPgConnector_BackendFlag_StillApprove pins the current escalation-triager
// convention (bead pg2-y1fhh/pg2-1qhls): the tracker instance is chosen with
// --backend <instance> on each granted issue verb, in any position (after the
// id, before the verb, glued with '='). --backend is a per-leaf String flag, so
// the resource/verb resolver skips it and its value.
func TestPgConnector_BackendFlag_StillApprove(t *testing.T) {
	cmds := []string{
		"pg-connector issue show pg2-itxtv --backend pg-connector-issue-beads-x",
		"pg-connector issue comment pg2-itxtv --backend pg-connector-issue-beads-x --body hi",
		"pg-connector issue update pg2-itxtv --backend pg-connector-issue-beads-x --add-label human",
		"pg-connector issue close pg2-itxtv --backend pg-connector-issue-beads-x",
		"pg-connector issue close pg2-itxtv --backend=pg-connector-issue-beads-x",
		"pg-connector issue close --backend pg-connector-issue-beads-x pg2-itxtv",
		"pg-connector issue --backend pg-connector-issue-beads-x close pg2-itxtv",
	}
	for _, cmd := range cmds {
		if got := evalPgConnector(t, cmd); got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s (%s), want Approve", cmd, got.Decision, got.Reason)
		}
	}
	// An ungranted verb must stay unclaimed even when it carries --backend.
	if got := evalPgConnector(t, "pg-connector issue create --backend pg-connector-issue-beads-x --title x"); got.Decision != hookio.NoOpinion {
		t.Errorf("issue create with --backend: got %s (%s), want NoOpinion", got.Decision, got.Reason)
	}
}

// TestPgConnector_EscalationTriagerCommandForms_Approve pins, verbatim, every
// `pg-connector issue` command shape the two escalation-triager prompts
// instruct (one prompt per tracker instance; {{.BeadID}} replaced by a concrete
// id), including the multi-label `update` forms (bead pg2-3i7on). The
// plugin-conformance flake check never evaluates these lines (the prompts hold
// no fenced shell blocks), so this table is the only permanent guard that a
// triager dispatch under permissionMode=dontAsk is not auto-denied.
func TestPgConnector_EscalationTriagerCommandForms_Approve(t *testing.T) {
	for _, backend := range []string{
		"pg-connector-issue-beads-pg2",
		"pg-connector-issue-beads-zr",
	} {
		cmds := []string{
			"pg-connector issue show pg2-abc12 --backend " + backend,
			`pg-connector issue close pg2-abc12 --backend ` + backend + ` --reason "<what you did>"`,
			`pg-connector issue comment pg2-abc12 --backend ` + backend + ` --body "<finding>"`,
			"pg-connector issue update pg2-abc12 --backend " + backend + " --add-label human",
			"pg-connector issue update pg2-abc12 --backend " + backend + " --add-label needs-split-review --remove-label escalated",
			"pg-connector issue update pg2-abc12 --backend " + backend + " --add-label human --remove-label escalated",
			"pg-connector issue update pg2-abc12 --backend " + backend + " --remove-label escalated",
		}
		for _, cmd := range cmds {
			got := evalPgConnector(t, cmd)
			if got.Decision != hookio.Approve {
				t.Errorf("cmd %q: got %s (%s), want Approve", cmd, got.Decision, got.Reason)
			}
			if got.Module != "pg-connector" {
				t.Errorf("cmd %q: approved by module %q, want pg-connector", cmd, got.Module)
			}
		}
	}
}

// TestPgConnector_EnvVarPrefix_StillApprove is the bead pg2-r848s regression
// case: the escalation-triager's prompt instructs it to prefix EVERY
// pg-connector invocation with PG_CONNECTOR_ISSUE_BEADS_DIR=<dir> (per
// docs/superpowers/specs/2026-09-22-pg-router-ccpool-escalation-design.md's
// "Tracker targeting" section). That prefix breaks Claude Code's own native
// --allowedTools literal-text-prefix match against
// "Bash(pg-connector issue show:*)" (the command text no longer starts with
// "pg-connector"). This rule must still Approve because cmdparse lifts the
// leading VAR=value assignment into EnvVars before Evaluate ever sees
// Executable/Args, making the decision invocation-shape-independent.
func TestPgConnector_EnvVarPrefix_StillApprove(t *testing.T) {
	cmds := []string{
		"PG_CONNECTOR_ISSUE_BEADS_DIR=/Users/phillipg/phillipg_mbp pg-connector issue show pg2-itxtv",
		"PG_CONNECTOR_ISSUE_BEADS_DIR=/Users/phillipg/phillipg_mbp pg-connector issue comment pg2-itxtv --body hi",
		"PG_CONNECTOR_ISSUE_BEADS_DIR=/Users/phillipg/phillipg_mbp pg-connector issue update pg2-itxtv --add-label human",
		"PG_CONNECTOR_ISSUE_BEADS_DIR=/Users/phillipg/phillipg_mbp pg-connector issue close pg2-itxtv",
	}
	for _, cmd := range cmds {
		if got := evalPgConnector(t, cmd); got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s (%s), want Approve", cmd, got.Decision, got.Reason)
		}
	}
}

// TestPgConnector_UngrantedIssueVerbs_Unclaimed pins every `pg-connector
// issue` verb OUTSIDE the four-verb grant (create/list/transition/deps/
// changes) to NoOpinion (unclaimed) — this rule must not widen approval past
// what PG_ROUTER_CCPOOL_HANDLER_CONFIG's allowedTools actually authorizes.
func TestPgConnector_UngrantedIssueVerbs_Unclaimed(t *testing.T) {
	cmds := []string{
		"pg-connector issue create --title x",
		"pg-connector issue list",
		"pg-connector issue transition pg2-itxtv --state done",
		"pg-connector issue deps pg2-itxtv",
		"pg-connector issue changes escalated-work",
	}
	for _, cmd := range cmds {
		if got := evalPgConnector(t, cmd); got.Decision != hookio.NoOpinion {
			t.Errorf("cmd %q: got %s (%s), want NoOpinion (unclaimed)", cmd, got.Decision, got.Reason)
		}
	}
}

// TestPgConnector_OtherResourcesAndBinaries_Unclaimed pins every OTHER
// pg-connector resource (not "issue") and, per acceptance criterion 4, the
// SEPARATE ccpool/pg-router binaries this bug report says already succeed —
// to NoOpinion. This rule checks Executable == "pg-connector" before doing
// anything else, so ccpool/pg-router can never reach (let alone be affected
// by) its issue-verb classification.
func TestPgConnector_OtherResourcesAndBinaries_Unclaimed(t *testing.T) {
	cmds := []string{
		"pg-connector pr files",
		"pg-connector ci runs",
		"pg-connector scm worktree add",
		"pg-connector config show",
		"pg-connector --help",
		"pg-connector issue --help",
		"ccpool list",
		"ccpool state pg-router-pg2-escalation-triager-pg2-itxtv-20260929T061947.457718000",
		"pg-router run-role escalation-triager",
	}
	for _, cmd := range cmds {
		if got := evalPgConnector(t, cmd); got.Decision != hookio.NoOpinion {
			t.Errorf("cmd %q: got %s (%s), want NoOpinion (unclaimed by THIS rule)", cmd, got.Decision, got.Reason)
		}
	}
}

// TestPgConnector_OutputFlagBeforeResource_StillApprove exercises pg-connector's
// persistent root --output flag (output.go's addOutputFlag) placed BEFORE the
// resource/verb path, confirming pgConnectorCommandWordIndexes skips it
// (flag-skipping resolver coverage).
func TestPgConnector_OutputFlagBeforeResource_StillApprove(t *testing.T) {
	cmds := []string{
		"pg-connector --output json issue show pg2-itxtv",
		"pg-connector --output=json issue show pg2-itxtv",
	}
	for _, cmd := range cmds {
		if got := evalPgConnector(t, cmd); got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s (%s), want Approve", cmd, got.Decision, got.Reason)
		}
	}
}

// TestPgConnector_RouterReadVerbs pins the read-only router capability verbs
// (dispatch history and per-role summary) to Approve, with and without filter
// flags, and keeps unknown router verbs and other resources unclaimed.
func TestPgConnector_RouterReadVerbs(t *testing.T) {
	approve := []string{
		"pg-connector router summary",
		"pg-connector router summary --json",
		"pg-connector router summary --since 2h --role x --outcome failed",
		"pg-connector router summary --backend pg-connector-router-pg-router",
		"pg-connector --output json router summary",
		"pg-connector router dispatches",
		"pg-connector router dispatches --since 3d --role a --role b",
	}
	for _, cmd := range approve {
		if got := evalPgConnector(t, cmd); got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s (%s), want Approve", cmd, got.Decision, got.Reason)
		}
	}
	for _, cmd := range []string{"pg-connector router", "pg-connector router frobnicate", "pg-connector pr show 1", "pg-connector cache clear"} {
		if got := evalPgConnector(t, cmd); got.Decision != hookio.NoOpinion {
			t.Errorf("cmd %q: got %s (%s), want NoOpinion", cmd, got.Decision, got.Reason)
		}
	}
}

// TestPgConnector_CalendarReadVerbs pins the read-only calendar verbs (list with
// each of its flags, and capabilities) to Approve, and keeps the cursor-writing
// changes-ack, changes and unknown calendar verbs unclaimed.
func TestPgConnector_CalendarReadVerbs(t *testing.T) {
	approve := []string{
		"pg-connector calendar list",
		"pg-connector calendar list --start 2026-12-22T00:00:00Z --end 2026-12-23T00:00:00Z",
		"pg-connector calendar list --backend pg-connector-calendar-x",
		"pg-connector calendar list --calendar Work",
		"pg-connector calendar list --output json",
		"pg-connector --output json calendar list --start 2026-12-22T00:00:00Z",
		"pg-connector calendar list --help",
		"pg-connector calendar capabilities",
		"pg-connector calendar capabilities --backend pg-connector-calendar-x",
		"pg-connector calendar capabilities --output json",
	}
	for _, cmd := range approve {
		if got := evalPgConnector(t, cmd); got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s (%s), want Approve", cmd, got.Decision, got.Reason)
		}
	}
	for _, cmd := range []string{
		"pg-connector calendar",
		"pg-connector calendar changes-ack",
		"pg-connector calendar changes-ack --backend x",
		"pg-connector calendar changes",
		"pg-connector calendar create",
		"pg-connector calendar frobnicate",
	} {
		if got := evalPgConnector(t, cmd); got.Decision != hookio.NoOpinion {
			t.Errorf("cmd %q: got %s (%s), want NoOpinion", cmd, got.Decision, got.Reason)
		}
	}
}
