package main

import (
	"slices"
	"testing"
	"time"
)

// Subject: the shipped Jira connector rows (remediation_rows.go). Pure
// predicate checks over a jobState and a firing set: no launchd is touched.

func rowRequiresHold(t *testing.T, uid string, js jobState, firing ...string) (bool, string) {
	t.Helper()
	spec, ok := remediationRegistry[uid]
	if !ok {
		t.Fatalf("no registry row for %s", uid)
	}
	fm := map[string]bool{}
	for _, f := range firing {
		fm[f] = true
	}
	rc := remediationContext{Job: js, Firing: fm}
	for _, p := range spec.Requires {
		if !p.Check(rc) {
			return false, p.Name
		}
	}
	return true, ""
}

func TestJiraRowsShape(t *testing.T) {
	want := map[string]struct {
		kill   bool
		settle time.Duration
		argv   []string
	}{
		"pg-conn-jira-daemon-down":            {false, 10 * time.Minute, []string{"launchctl", "kickstart", "gui/501/" + jiraConnectorJob}},
		"pg-conn-jira-query-stale":            {true, 15 * time.Minute, []string{"launchctl", "kickstart", "-k", "gui/501/" + jiraConnectorJob}},
		"pg-desk-watched-source-not-observed": {true, 15 * time.Minute, []string{"launchctl", "kickstart", "-k", "gui/501/" + jiraConnectorJob}},
		"pg-ccrec-daemon-down":                {false, 10 * time.Minute, []string{"launchctl", "kickstart", "gui/501/" + recorderJob}},
		"pg-conn-github-daemon-down":          {false, 10 * time.Minute, []string{"launchctl", "kickstart", "gui/501/" + githubConnectorJob}},
	}
	for uid, w := range want {
		s, ok := remediationRegistry[uid]
		if !ok {
			t.Fatalf("missing row %s", uid)
		}
		if s.Kill != w.kill || s.Settle != w.settle || !slices.Equal(s.command("gui/501"), w.argv) {
			t.Errorf("%s: got kill=%v settle=%v argv=%v", uid, s.Kill, s.Settle, s.command("gui/501"))
		}
		if isRemediationDenied(uid) {
			t.Errorf("%s is in the deny set", uid)
		}
	}
	if len(remediationRegistry) != len(want) {
		t.Errorf("unexpected row count: %d", len(remediationRegistry))
	}
}

func TestJiraDaemonDownPrecondition(t *testing.T) {
	const uid = "pg-conn-jira-daemon-down"
	if ok, n := rowRequiresHold(t, uid, jobState{Loaded: true, Running: false}); !ok {
		t.Errorf("loaded and stopped must pass, failed %s", n)
	}
	if ok, _ := rowRequiresHold(t, uid, jobState{Loaded: true, Running: true}); ok {
		t.Error("a running job must fail")
	}
	if ok, _ := rowRequiresHold(t, uid, jobState{Loaded: false}); ok {
		t.Error("a job that is not loaded must fail")
	}
}

func TestJiraQueryStalePrecondition(t *testing.T) {
	const uid = "pg-conn-jira-query-stale"
	running := jobState{Loaded: true, Running: true}
	if ok, n := rowRequiresHold(t, uid, running, uid); !ok {
		t.Errorf("running, nothing else firing must pass, failed %s", n)
	}
	if ok, _ := rowRequiresHold(t, uid, jobState{Loaded: true}, uid); ok {
		t.Error("a stopped job must fail")
	}
	for _, other := range []string{"pg-conn-jira-daemon-down", "pg-conn-jira-auth-failing", "pg-conn-jira-unavailable", "pg-conn-jira-rate-limited"} {
		if ok, _ := rowRequiresHold(t, uid, running, uid, other); ok {
			t.Errorf("%s firing must fail", other)
		}
	}
}

func TestRecorderDaemonDownPrecondition(t *testing.T) {
	const uid = "pg-ccrec-daemon-down"
	if ok, n := rowRequiresHold(t, uid, jobState{Loaded: true}, uid); !ok {
		t.Errorf("loaded and stopped must pass, failed %s", n)
	}
	if ok, _ := rowRequiresHold(t, uid, jobState{Loaded: true, Running: true}, uid); ok {
		t.Error("a running job must fail")
	}
	if ok, _ := rowRequiresHold(t, uid, jobState{}, uid); ok {
		t.Error("a job that is not loaded must fail")
	}
	for _, other := range []string{"pg-ccrec-blocked-no-space", "pg-ccrec-schema-rebuild-required"} {
		if ok, _ := rowRequiresHold(t, uid, jobState{Loaded: true}, uid, other); ok {
			t.Errorf("%s firing must fail", other)
		}
	}
}

func TestGithubDaemonDownPrecondition(t *testing.T) {
	const uid = "pg-conn-github-daemon-down"
	if ok, n := rowRequiresHold(t, uid, jobState{Loaded: true}, uid); !ok {
		t.Errorf("loaded and stopped must pass, failed %s", n)
	}
	if ok, _ := rowRequiresHold(t, uid, jobState{Loaded: true, Running: true}, uid); ok {
		t.Error("a running job must fail")
	}
	if ok, _ := rowRequiresHold(t, uid, jobState{}, uid); ok {
		t.Error("a job that is not loaded must fail")
	}
	if ok, _ := rowRequiresHold(t, uid, jobState{Loaded: true}, uid, "pg-conn-github-auth-failing"); ok {
		t.Error("an auth-failing alert must fail: a restart must not mask a credential failure")
	}
}

func TestDeskSourceNotObservedPrecondition(t *testing.T) {
	const uid = "pg-desk-watched-source-not-observed"
	js := jobState{Loaded: true, Running: true}
	for _, cause := range []string{"pg-conn-jira-query-stale", "pg-conn-jira-daemon-down"} {
		if ok, n := rowRequiresHold(t, uid, js, uid, cause); !ok {
			t.Errorf("%s firing must pass, failed %s", cause, n)
		}
	}
	if ok, _ := rowRequiresHold(t, uid, js, uid); ok {
		t.Error("with no connector alert firing the cause is not the connector: must fail")
	}
	if ok, _ := rowRequiresHold(t, uid, js, uid, "pg-conn-jira-auth-failing"); ok {
		t.Error("an unrelated Jira alert must not satisfy the precondition")
	}
}
