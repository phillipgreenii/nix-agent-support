// remediation_rows.go: the registry rows of the alert pre-step. Each row is
// a fixed launchd label plus preconditions; the rows only take effect for a
// rule named with --remediate, and no module or config names one yet.
package main

import "time"

// jiraConnectorJob is the launchd label of the Jira connector daemon.
const jiraConnectorJob = "com.phillipg.pg-connector-issue-jira-daemon"

// Rule uids the Jira connector rows refer to.
const (
	uidJiraDaemonDown    = "pg-conn-jira-daemon-down"
	uidJiraQueryStale    = "pg-conn-jira-query-stale"
	uidJiraAuthFailing   = "pg-conn-jira-auth-failing"
	uidJiraUnavailable   = "pg-conn-jira-unavailable"
	uidJiraRateLimited   = "pg-conn-jira-rate-limited"
	uidDeskSourceNotSeen = "pg-desk-watched-source-not-observed"
)

func predJobNotRunning() remediationPredicate {
	return remediationPredicate{Name: "job-not-running", Check: func(rc remediationContext) bool {
		return rc.Job.Loaded && !rc.Job.Running
	}}
}

func predJobRunning() remediationPredicate {
	return remediationPredicate{Name: "job-running", Check: func(rc remediationContext) bool {
		return rc.Job.Running
	}}
}

func predDaemonDownNotFiring() remediationPredicate {
	return remediationPredicate{Name: "jira-daemon-down-not-firing", Check: func(rc remediationContext) bool {
		return !rc.Firing[uidJiraDaemonDown]
	}}
}

// predNoUpstreamFault holds when no alert that blames the Jira origin or its
// credentials fires: a restart does not help those and could mask them.
func predNoUpstreamFault() remediationPredicate {
	return remediationPredicate{Name: "no-jira-upstream-fault-firing", Check: func(rc remediationContext) bool {
		return !rc.Firing[uidJiraAuthFailing] && !rc.Firing[uidJiraUnavailable] && !rc.Firing[uidJiraRateLimited]
	}}
}

// predConnectorAlertFiring holds when the connector itself is the visible
// cause: otherwise the not-observed alert is not the connector's fault.
func predConnectorAlertFiring() remediationPredicate {
	return remediationPredicate{Name: "jira-connector-alert-firing", Check: func(rc remediationContext) bool {
		return rc.Firing[uidJiraQueryStale] || rc.Firing[uidJiraDaemonDown]
	}}
}

func init() {
	remediationRegistry[uidJiraDaemonDown] = remediationSpec{
		Job: jiraConnectorJob, Settle: 10 * time.Minute, Risk: "low",
		Requires: []remediationPredicate{predJobNotRunning()},
	}
	remediationRegistry[uidJiraQueryStale] = remediationSpec{
		Job: jiraConnectorJob, Kill: true, Settle: 15 * time.Minute, Risk: "medium",
		Requires: []remediationPredicate{predJobRunning(), predDaemonDownNotFiring(), predNoUpstreamFault()},
	}
	remediationRegistry[uidDeskSourceNotSeen] = remediationSpec{
		Job: jiraConnectorJob, Kill: true, Settle: 15 * time.Minute, Risk: "medium",
		Requires: []remediationPredicate{predConnectorAlertFiring()},
	}
}

// Launchd labels and rule uids of the recorder and GitHub connector rows.
const (
	recorderJob        = "com.phillipg.pg-claude-code-recorder"
	githubConnectorJob = "com.phillipg.pg-connector-github-daemon"

	uidCcrecDaemonDown     = "pg-ccrec-daemon-down"
	uidCcrecBlockedNoSpace = "pg-ccrec-blocked-no-space"
	uidCcrecSchemaRebuild  = "pg-ccrec-schema-rebuild-required"
	uidGithubDaemonDown    = "pg-conn-github-daemon-down"
	uidGithubAuthFailing   = "pg-conn-github-auth-failing"
)

// predNoneFiring holds when none of the named rules fires. The rules named
// are the ones a plain restart would only mask.
func predNoneFiring(name string, uids ...string) remediationPredicate {
	return remediationPredicate{Name: name, Check: func(rc remediationContext) bool {
		for _, u := range uids {
			if rc.Firing[u] {
				return false
			}
		}
		return true
	}}
}

func init() {
	// Recorder: a store that is down for lack of space or a pending schema
	// rebuild restarts into the same state, so those alerts veto the restart.
	remediationRegistry[uidCcrecDaemonDown] = remediationSpec{
		Job: recorderJob, Settle: 10 * time.Minute, Risk: "medium",
		Requires: []remediationPredicate{
			predJobNotRunning(),
			predNoneFiring("recorder-space-and-rebuild-not-firing", uidCcrecBlockedNoSpace, uidCcrecSchemaRebuild),
		},
	}
	// GitHub connector: never masks a credential failure. The row only
	// kickstarts the daemon job; it does not touch git or gh authentication.
	remediationRegistry[uidGithubDaemonDown] = remediationSpec{
		Job: githubConnectorJob, Settle: 10 * time.Minute, Risk: "low",
		Requires: []remediationPredicate{
			predJobNotRunning(),
			predNoneFiring("no-github-auth-failing-firing", uidGithubAuthFailing),
		},
	}
}
