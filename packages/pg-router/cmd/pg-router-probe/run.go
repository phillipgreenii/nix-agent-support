// run.go: the "run" verb — the real work. Runs the checks
// (checks.go), applies the "nothing new" dedup rule (dedup.go) against
// pg-connector's every-non-closed-escalated-bead dedup query (connector.go's
// defaultDedupQuery, NOT the ready-only escalated-work triager query), files/updates a
// bd issue on a genuine finding, and signals the caller via one of the
// four documented exit codes [Binding decisions: "Exit codes"
// paragraph]:
//
//	0 clean       -- every ATTEMPTED sub-check ran cleanly; nothing new to
//	                 report, or every new finding was successfully
//	                 filed/updated (every bd create, metadata update and
//	                 comment it needed succeeded). A sub-check this invocation was never
//	                 CONFIGURED to run (see below) does not by itself
//	                 block a clean exit.
//	2 usage error -- a cobra-level flag/arg problem (see main.go's run()).
//	3 total failure -- every sub-check was unreachable/unconfigured (none
//	                 of them produced a result); this run writes
//	                 nothing at all (no bd issue is filed on a
//	                 total-failure run) [design: "Exit codes" paragraph].
//	5 partial     -- at least one CONFIGURED sub-check was attempted and
//	                 actually degraded (its dependency was unreachable for
//	                 --degraded-threshold CONSECUTIVE runs, or the
//	                 snapshot/dedup query failed, or a bd create/update/
//	                 comment write for a finding failed), while at least one
//	                 other sub-check produced a
//	                 result; this run proceeds with whatever succeeded,
//	                 and any bead it files/updates carries a note about
//	                 which sub-check(s) were skipped or degraded [design:
//	                 same paragraph].
//
// A single sub-check failure is NOT enough for exit 5 (pg2-zzf54): a
// timed-out Grafana/status call is retried once, and a sub-check that still
// fails is logged to stderr and counted in the snapshot (snapshot.Degraded).
// Only a sub-check that has failed --degraded-threshold runs in a row
// degrades the exit code. The snapshot-persist and dedup-query failures stay
// immediate: the first disables every later comparison, and the second drops
// findings that a later run could no longer re-derive.
//
// A failed bd write for a finding (create, metadata update or comment) is
// immediate too (pg2-a7pz9): pg-router discards a role's stderr on exit 0,
// so a stderr warning alone loses the escalation this probe exists to file.
// The run ends through partialErrorf (exit 5). For the edge-triggered
// binary-hash finding the persisted baseline additionally stays at the
// PREVIOUS hash/path when a write for it failed, so the next run derives the
// finding again instead of comparing the new hash with itself.
//
// Which sub-checks are "configured" at all (Grafana URL set,
// --queue-depth and/or --backlog/--backlog-from-status set, --binary-path set) is entirely a
// function of this run invocation's own flags — wiring REAL values into
// those flags in production is the out-of-scope sibling scheduling
// packet's job [Files: "Scheduling this probe through pg-router" Out of
// scope bullet]. Within runProbe below, "skipped" (every reason a
// sub-check contributed nothing, used only for the informational note on
// a filed bead) is intentionally a SUPERSET of "degraded" (a configured
// sub-check that was actually attempted and failed, which is what alone
// drives the partial-vs-clean choice above) — an invocation that simply
// never wires --binary-path, say, has not had that dependency go
// unreachable; it was never asked to check it, so that omission alone
// must not turn an otherwise-clean run into a reported partial failure.
// This packet's own implementation choice; no design citation for the
// configured/attempted distinction itself.
//
// # Bead labels and the `escalation` alert label (pg2-x7ie2)
//
// Every bead this verb creates carries the label "escalated" (the dedup
// query and the triager both key on it). A Grafana alert rule MAY route its
// beads straight to the operator, skipping the triager, by setting the
// alert label escalation="human": the bead is then created with the strict
// operator pair "human" + "attention" (bead pg2-ikkpk; the label vocabulary
// is docs/guides/bead-label-vocabulary.md) AND "escalated"; "human" is what
// keeps the triager's dispatch query away from it, and the dedup queries read
// the UNION of the escalated and human label sets, so they would see the bead
// without "escalated" too (the triage precheck strips "escalated" from a bead
// that carries both, bead pg2-n7pufu). The pair is written in
// the ONE create call, so there is no window with neither label and the
// hand-to-human command (which edits an existing bead) is not needed here.
// Recognised values: "human"; absent or anything else is the default,
// "escalated" only. The
// `escalation` label is routing metadata, not identity: it is excluded from
// the alert fingerprint (fingerprint.go), so adding it to an
// already-registered rule keeps matching that rule's open beads.
//
// For an escalation=human bead the body also carries a Remediation: section
// rendered from the alert's annotations.summary and annotations.description
// (body.go), ending with the instruction to close the bead once the alert
// clears after remediation: the probe never closes beads. Annotations are
// never part of the fingerprint.
//
// Which rule UIDs are probed at all is registeredRuleUIDs below; adding a
// rule's escalation label does not register it.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// registeredRuleUIDs are the Grafana rule UIDs this probe is scoped to when run
// is given no --rule-uid [design: Contract's "Grafana's alerting API" bullet].
// The rules live in alerting/rules.yaml in packages/pg-router. The full
// set, in registration order:
//
//   - pg-router-liveness-down: the daemon stopped ticking or its metrics
//     endpoint is gone.
//   - pg-router-queue-stalled: a type holds a backlog and nothing processes it.
//     pg2-o6z19 added it in place of pg-router-backlog-growing, which pg2-p93c0
//     deleted.
//   - pg-router-queue-depth-growing: a type's queue builds up fast.
//   - pg-router-failure-rate: the residual failure rate, by class and role.
//   - pg-router-budget-stops: repeated session-budget hard stops, split out of
//     pg-router-failure-rate by pg2-irowq (pg2-6k0l9 registered it).
//   - pg-router-upstream-killed: the sustained-only rule for killed gh calls
//     (>= 10 in 30m), excluded from pg-router-failure-rate, so a persistent
//     GitHub outage still escalates through this path, as the original
//     pg-router-failure-rate page did (pg2-m6ei2; pg2-fy2pm registered it).
//   - pg-router-queue-slow-growth: a type's arrivals outpace its completions
//     over 6h while its consumer IS working, which pg-router-queue-stalled
//     cannot see (pg2-53n39 added it, pg2-fp65l registered it). The rule
//     carries no escalation label, so its bead goes to the triager.
//   - pg-router-event-dispatch-failed: a dispatch for an issue.changed event
//     ended failed after the retry window (pg_router_dispatch_failed_total), so
//     the issue waits for its next change; the rule cannot tell whether the
//     issue changed since (docket pg2-2qyyh.5). The rule carries no escalation
//     label, so its bead goes to the triager.
//   - the eleven pg-conn-jira-* rules of the Jira daemon's alert file
//     (packages/pg-connector/grafana/alerting/pg-connector-issue-jira-daemon-alerts.yaml,
//     docket pg2-2qyyh.2): daemon-down, query-stale, consumer-stuck, settle-holding,
//     tracked-over, rows-no-kind, store-aside, auth-failing, unavailable, rate-limited and
//     below-floor (the origin's remaining burst allowance under the daemon's floor, pg2-doihln).
//     Registered so a firing one reaches the escalation flow; none carries an escalation
//     label, so each bead goes to the triager. A machine where the daemon is not deployed
//     never holds the rules (the file's deleteRules twin is registered instead).
//
// pg-desk-ingest-failed-old is the pg-desk rule of packages/pg-desk/grafana/
// alerting/alerts.yaml that fires on the oldest failed-ingest entry (a change-feed
// row of an owning backend that could not be hydrated) waiting over 1800 seconds.
// Registered so a firing instance reaches the escalation flow; it carries no
// escalation label, so its bead goes to the triager. A machine where pg-desk
// serve is not deployed never holds the rule.
//
// pg-desk-watched-source-not-observed and pg-desk-issue-unflagged-members are the
// two outcome rules of the same file for an owning backend (the oldest successful
// observation of a watched query over a day old, and watched-query members that
// are not flagged watched across two polls). Registered the same way, with no
// escalation label.
//
// pg-desk-issue-orphan-read-lag is the rule of the same file for the oldest
// orphan (a watched issue no watched query holds) whose last successful read is
// over 1800 seconds old. Registered the same way, with no escalation label.
//
// pg-conn-beads-budget-denied, pg-conn-beads-bd-timeouts and
// pg-conn-beads-write-timeout are the three log-derived rules of the beads
// backend's alert file (packages/pg-connector/alerting/issue-beads/
// loki-rules.yaml, registered by the beads darwin module): sustained bd budget
// denials, sustained bd executions killed at the call deadline (the signals
// that would justify a beads daemon), and a single bd write killed at the call
// deadline (the bead may be in an unknown state, which an agent can check).
// Registered the same way, with no escalation label.
//
// The twenty pg-ccrec-* rules of the recorder's alert file (packages/
// pg-claude-code-recorder/alerting/rules.yaml, docket pg2-v77tsx phase 7c;
// registered by darwin/modules/pg-claude-code-recorder while the daemon is deployed):
// daemon-down, heartbeat-stale, copy-lag, parse-stuck, held-old,
// format-drift, data-loss, removal-due, doctor-mismatch, control-inbox-gone,
// crash-share, removal-stuck, settle-tick-slow, field-type-mismatch, cpu-high, wal-large, loop-stalled, request-slow, schema-rebuild-required and blocked-no-space. Registered the same way, with no escalation label.
// TestRegisteredRuleUIDsMatchRecorderRuleFile compares the file's uids with this list.
//
// pg-gwm-exporter-down, pg-gwm-broken-persisting, pg-gwm-max-reached-rate, pg-gwm-unmanaged-worktrees and pg-gwm-collector-stale are the rules of
// pg-gwm's alert file (packages/pg-gwm/alerting/rules.yaml) and pg-gwm-reaper-stale
// the one rule of alerts-reaper.yaml beside it. Registered the same way, with no escalation
// label. TestRegisteredRuleUIDsMatchGwmRuleFile compares the two files' uids with this list.
// A machine where pg-gwm is not deployed never holds the rules.
//
// pa-monitor-scan-stale is the age alert on pa-monitor's last successful corpus scan
// (packages/pa-monitor/alerting/rules.yaml): a failing scan keeps the last good
// session gauges, so only the age shows it. Registered the same way, with no escalation label.
//
// pg-router-source-frontier-age is the router-side watch on a cursor-feed lane held behind an
// unsettled event (pg_router_source_frontier_age_seconds above half of the default 24 hour
// ack_hold_limit); the consumer-stuck rules exclude the settle consumers it watches in their place.
// Registered the same way, with no escalation label.
//
// pg-router-pr-dispatch-failed (pg2-87pjb1: three or more pr.changed dispatches
// ended failed in an hour) is likewise NOT registered at first; add it here and to
// TestRegisteredRuleUIDsTrackAlertRules once it has proven quiet.
//
// pg-router-triager-failures (pg2-u2yub) is deliberately NOT registered: the
// probe files escalated beads/dispatches triagers, so probing triager failures
// could feed a loop (operator decision pending).
//
// Overridable via --rule-uid so tests/fixtures never depend on a real Grafana
// deployment having rules by these exact names. Passing any --rule-uid
// replaces this whole list rather than adding to it, so a deployment that
// passes its own list (the consuming flake's pg-router-probe role does) scans
// a uid added here only once its own list carries it too.
var registeredRuleUIDs = []string{
	"pg-router-liveness-down",
	"pg-router-queue-stalled",
	"pg-router-queue-depth-growing",
	"pg-router-failure-rate",
	"pg-router-budget-stops",
	"pg-router-upstream-killed",
	"pg-router-queue-slow-growth",
	"pg-router-event-dispatch-failed",
	"pg-conn-jira-daemon-down",
	"pg-conn-jira-query-stale",
	"pg-conn-jira-consumer-stuck",
	"pg-conn-jira-settle-holding",
	"pg-conn-jira-tracked-over",
	"pg-conn-jira-rows-no-kind",
	"pg-conn-jira-store-aside",
	"pg-conn-jira-auth-failing",
	"pg-conn-jira-unavailable",
	"pg-conn-jira-rate-limited",
	"pg-conn-jira-below-floor",
	"pg-desk-ingest-failed-old",
	"pg-desk-watched-source-not-observed",
	"pg-desk-issue-unflagged-members",
	"pg-desk-issue-orphan-read-lag",
	"pg-conn-beads-budget-denied",
	"pg-conn-beads-bd-timeouts",
	"pg-conn-beads-write-timeout",
	"pg-ccrec-daemon-down",
	"pg-ccrec-heartbeat-stale",
	"pg-ccrec-copy-lag",
	"pg-ccrec-parse-stuck",
	"pg-ccrec-held-old",
	"pg-ccrec-format-drift",
	"pg-ccrec-data-loss",
	"pg-ccrec-removal-due",
	"pg-ccrec-doctor-mismatch",
	"pg-ccrec-control-inbox-gone",
	"pg-ccrec-crash-share",
	"pg-ccrec-removal-stuck",
	"pg-ccrec-settle-tick-slow",
	"pg-ccrec-field-type-mismatch",
	"pg-ccrec-blocked-no-space",
	"pg-ccrec-cpu-high",
	"pg-ccrec-wal-large",
	"pg-ccrec-loop-stalled",
	"pg-ccrec-request-slow",
	"pg-ccrec-startup-stuck",
	"pg-ccrec-schema-rebuild-required",
	"pg-ccrec-shutdown-overrun",
	"pg-gwm-exporter-down",
	"pg-gwm-broken-persisting",
	"pg-gwm-max-reached-rate",
	"pg-gwm-unmanaged-worktrees",
	"pg-gwm-collector-stale",
	"pg-gwm-reaper-stale",
	"pg-gwm-reap-not-completing",
	"pa-monitor-scan-stale",
	"pg-router-source-frontier-age",
}

// defaultGroupRuleUIDs are the rules that fire once per label value (repo,
// queue type) on a single systemic event, so a bead per label set were
// near-duplicates of each other.
var defaultGroupRuleUIDs = []string{
	"pg-repo-runner-tips-stale",
	"pg-router-queue-stalled",
	"pg-repo-runner-red-no-newer-tip",
	"pg-repo-runner-diverged",
	"pg-router-failure-rate",
	"pg-router-role-stalled",
	"beads-claims-no-live-owner",
	"pg-router-source-persistent-failure",
	"pg-router-role-paused-long",
	"pg-gwm-reaper-stale",
	"pg-repo-runner-tip-unverified",
}

// burstCap is how many NEW grafana beads one run files before every further
// new fingerprint is absorbed into the single burstFingerprint summary bead
// as an episode comment. A systemic event (a host-load stall) otherwise
// files one bead per label value within seconds. The probe ticks far less
// often than the 10-minute burst window, so one run is the window.
const burstCap = 3

// burstFingerprint is the fingerprint of the burst summary bead.
const burstFingerprint = "group:burst"

func defaultSnapshotPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ".pg-router-probe-snapshot.json"
	}
	return filepath.Join(home, ".local", "state", "pg-router-probe", "snapshot.json")
}

// runOptions is every "run" flag value, gathered before runProbe is
// called.
type runOptions struct {
	// degradedThreshold is how many consecutive runs a sub-check must
	// degrade before the run exits 4; values below 1 act as 1.
	degradedThreshold int
	grafanaURL        string
	// alertSource selects the alert sub-check's source: "grafana" (default,
	// also "") reads --grafana-url, "alertmanager" reads the standalone
	// Alertmanager at alertmanagerURL.
	alertSource     string
	alertmanagerURL string
	grafanaToken    string
	grafanaTimeout  time.Duration
	// lokiURL is the Loki base URL log lines are read from ("" disables);
	// the Grafana token is sent as its bearer token.
	lokiURL            string
	lokiTimeout        time.Duration
	pgConnectorTimeout time.Duration
	ruleUIDs           []string
	// groupRuleUIDs lists rule uids whose label sets share one bead
	// (an episode comment per label set) instead of one bead each.
	groupRuleUIDs []string

	haveQueueDepth bool
	queueDepth     int
	haveBacklog    bool
	backlog        int

	// backlogFromStatus makes the probe read the backlog itself from
	// `<pgRouterPath> status --json` (sum of queues[].depth, pg-router's
	// MetricBacklog definition) instead of taking a bare --backlog int.
	// pg2-5g9e0: a scheduled role's argv is static, so a live reading
	// cannot be passed as a flag value.
	backlogFromStatus bool
	pgRouterPath      string
	statusTimeout     time.Duration

	binaryPath       string
	deployRecordPath string
	snapshotPath     string

	// dedupQuery is the named pg-connector query the dedup check lists
	// existing beads through; see connector.go's defaultDedupQuery.
	dedupQuery string

	// connectorBackend is the pg-connector backend instance name every
	// pg-connector call passes as --backend (connector.go).
	connectorBackend string

	// closedDedupQuery names a pg-connector query listing recently CLOSED
	// escalated beads (connector.go); "" disables the lookup. A bead
	// created with only a closed match references the newest one.
	closedDedupQuery string
	// stillFiringInterval throttles still-firing comments on an open
	// bead whose alert has not changed episode (dedup.go).
	stillFiringInterval time.Duration

	// remediate lists the rule uids opted in to the alert pre-step
	// (--remediate, repeatable). Empty (the default) disables remediation.
	remediate []string
	// remediationRegistry is the table --remediate selects from; newRunCmd
	// wires the package registry, a test injects its own rows.
	remediationRegistry map[string]remediationSpec
}

// alertsConfigured reports whether the alerts sub-check has a source to read.
func (o runOptions) alertsConfigured() bool {
	if o.alertSource == alertSourceAlertmanager {
		return o.alertmanagerURL != ""
	}
	return o.grafanaURL != ""
}

// runDeps is every external side effect runProbe performs, gathered into
// one struct so a test can override just the ones it cares about without
// a live Grafana server, a real pg-connector binary, or real filesystem
// snapshot I/O. newRunCmd wires the real implementations; run_test.go
// overrides them directly.
type runDeps struct {
	now            func() time.Time
	fetchAlerts    func(ctx context.Context, opts runOptions) ([]grafanaAlert, error)
	listEscalated  func(ctx context.Context, query string, warn func(string)) ([]connectorIssue, error)
	createIssue    func(ctx context.Context, title string, labels []string, metadata map[string]string, description string, warn func(string)) (connectorIssue, error)
	updateMetadata func(ctx context.Context, id string, metadata map[string]string, warn func(string)) error
	comment        func(ctx context.Context, id, body string, warn func(string)) error
	// undefer clears a bead's deferral (and reopens it when reopen is set);
	// nil disables the un-defer.
	undefer      func(ctx context.Context, id string, reopen bool, warn func(string)) error
	fetchBacklog func(ctx context.Context, opts runOptions) (int, error)
	// fetchLogs returns the newest lines for a LogQL query (Loki). nil, or
	// an empty --loki-url, disables log fetching; a failure never blocks
	// filing the bead.
	fetchLogs func(ctx context.Context, opts runOptions, query string) ([]string, error)
	// fetchHistory returns the rule's last alerting episodes from Grafana's
	// state history; nil or an empty --grafana-url disables it, and a
	// failure never blocks filing the bead.
	fetchHistory func(ctx context.Context, opts runOptions, ruleUID string) ([]stateEpisode, error)
	// remediate runs one remediation argv (no shell) under a hard timeout;
	// nil disables remediation. remediation holds the injected environment
	// guards (job state, apply marker, wake time); an absent member reads as
	// unknown and disables remediation for the attempt (remediation.go).
	remediate   func(ctx context.Context, argv []string, timeout time.Duration) remediationRun
	remediation remediationGuards
}

// defaultRunDeps wires the real implementations; backend is the pg-connector
// backend instance name every connector call passes as --backend
// (runOptions.connectorBackend).
func defaultRunDeps(backend string) runDeps {
	return runDeps{
		now: time.Now,
		fetchAlerts: func(ctx context.Context, opts runOptions) ([]grafanaAlert, error) {
			gctx, cancel := context.WithTimeout(ctx, opts.grafanaTimeout)
			defer cancel()
			if opts.alertSource == alertSourceAlertmanager {
				return newAlertmanagerClient(opts.alertmanagerURL, &http.Client{Timeout: opts.grafanaTimeout}).alerts(gctx, opts.ruleUIDs)
			}
			client := newGrafanaClient(opts.grafanaURL, opts.grafanaToken, &http.Client{Timeout: opts.grafanaTimeout})
			return client.firingAlerts(gctx, opts.ruleUIDs)
		},
		listEscalated: func(ctx context.Context, query string, warn func(string)) ([]connectorIssue, error) {
			return listEscalated(ctx, backend, query, warn)
		},
		createIssue: func(ctx context.Context, title string, labels []string, metadata map[string]string, description string, warn func(string)) (connectorIssue, error) {
			return createIssue(ctx, backend, title, labels, metadata, description, warn)
		},
		updateMetadata: func(ctx context.Context, id string, metadata map[string]string, warn func(string)) error {
			return updateIssueMetadata(ctx, backend, id, metadata, warn)
		},
		comment: func(ctx context.Context, id, body string, warn func(string)) error {
			return commentIssue(ctx, backend, id, body, warn)
		},
		undefer: func(ctx context.Context, id string, reopen bool, warn func(string)) error {
			return undeferIssue(ctx, backend, id, reopen, warn)
		},
		fetchBacklog: fetchBacklogFromStatus,
		fetchLogs: func(ctx context.Context, opts runOptions, query string) ([]string, error) {
			c := &lokiClient{baseURL: opts.lokiURL, token: opts.grafanaToken, httpClient: &http.Client{Timeout: opts.lokiTimeout}}
			lctx, cancel := context.WithTimeout(ctx, opts.lokiTimeout)
			defer cancel()
			return c.recentLines(lctx, query, recentLogLines, time.Now())
		},
		fetchHistory: func(ctx context.Context, opts runOptions, ruleUID string) ([]stateEpisode, error) {
			hctx, cancel := context.WithTimeout(ctx, opts.grafanaTimeout)
			defer cancel()
			return newGrafanaClient(opts.grafanaURL, opts.grafanaToken, &http.Client{Timeout: opts.grafanaTimeout}).ruleHistory(hctx, ruleUID)
		},
		remediate: defaultRemediate,
		// No apply-in-progress marker, wake time or job-state reader is
		// wired yet: each reads as unknown, so a --remediate rule is skipped
		// ("skipped: <guard>") until the row changes wire them.
		remediation: remediationGuards{domain: fmt.Sprintf("gui/%d", os.Getuid())},
	}
}

// defaultDegradedThreshold is the --degraded-threshold default: three
// consecutive degraded runs of the same sub-check before exit 5.
const defaultDegradedThreshold = 3

// Sub-check keys in snapshot.Degraded.
const (
	grafanaAlertsKey = "grafana-alerts"

	// The --alert-source values.
	alertSourceGrafana      = "grafana"
	alertSourceAlertmanager = "alertmanager"
	backlogDriftKey         = "backlog-drift"
	binaryHashKey           = "binary-hash"
)

// isTimeout reports whether err is a deadline expiry: the transient,
// host-load-shaped failure runProbe retries once (pg2-zzf54).
func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func newRunCmd() *cobra.Command {
	opts := runOptions{
		degradedThreshold:  defaultDegradedThreshold,
		grafanaTimeout:     10 * time.Second,
		alertSource:        alertSourceGrafana,
		alertmanagerURL:    defaultAlertmanagerURL,
		lokiTimeout:        10 * time.Second,
		pgConnectorTimeout: 30 * time.Second,
		ruleUIDs:           append([]string{}, registeredRuleUIDs...),
		groupRuleUIDs:      append([]string{}, defaultGroupRuleUIDs...),
		snapshotPath:       defaultSnapshotPath(),
		pgRouterPath:       "pg-router",
		statusTimeout:      10 * time.Second,
		dedupQuery:         defaultDedupQuery,
		connectorBackend:   defaultPgConnectorBackend,

		stillFiringInterval: 6 * time.Hour,

		remediationRegistry: remediationRegistry,
	}
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Run the health checks, filing/updating an escalated bd issue on a real finding",
		Long: `Run the health checks, filing/updating an escalated bd issue on a real finding.

Beads are created with the label "escalated". A firing Grafana alert whose rule
sets the label escalation="human" is filed with labels "escalated", "human" AND
"attention" instead: it skips the escalation triager and lands in the operator's
attention list (the strict pair human + attention), with
the alert's summary/description rendered as a Remediation: section. The probe
never closes beads: when the alert behind an open bead stops firing it adds one
"Resolved:" comment and records pg_router_escalation_resolved_at. Closing needs
an alert_close_verdict.`,
		Args: cobra.NoArgs,
	}
	cmd.Flags().StringVar(&opts.grafanaURL, "grafana-url", "", "Grafana base URL; unset skips the Grafana alerts sub-check")
	cmd.Flags().StringVar(&opts.alertSource, "alert-source", opts.alertSource, "where the alerts sub-check reads current alerts: grafana (--grafana-url) or alertmanager (--alertmanager-url, the standalone Alertmanager: identity from rule_uid, suppressed alerts skipped with their cause logged)")
	cmd.Flags().StringVar(&opts.alertmanagerURL, "alertmanager-url", opts.alertmanagerURL, "standalone Alertmanager base URL, read when --alert-source is alertmanager")
	cmd.Flags().StringVar(&opts.grafanaToken, "grafana-token", os.Getenv("PG_ROUTER_PROBE_GRAFANA_TOKEN"), "Grafana bearer token (default from PG_ROUTER_PROBE_GRAFANA_TOKEN)")
	cmd.Flags().IntVar(&opts.degradedThreshold, "degraded-threshold", opts.degradedThreshold, "consecutive runs a sub-check must degrade (after one retry of a timed-out call) before the run exits 4; an earlier failure is only logged to stderr")
	cmd.Flags().DurationVar(&opts.grafanaTimeout, "grafana-timeout", opts.grafanaTimeout, "explicit timeout for the Grafana HTTP call")
	cmd.Flags().StringVar(&opts.lokiURL, "loki-url", "", "Loki base URL for the bead body's recent-log lines (query from the rule's \"logql\" annotation); unset omits them")
	cmd.Flags().DurationVar(&opts.lokiTimeout, "loki-timeout", opts.lokiTimeout, "explicit timeout for the Loki HTTP call")
	cmd.Flags().DurationVar(&opts.pgConnectorTimeout, "pg-connector-timeout", opts.pgConnectorTimeout, "explicit timeout for each pg-connector subprocess call (list/create/update/comment)")
	cmd.Flags().StringSliceVar(&opts.ruleUIDs, "rule-uid", opts.ruleUIDs, "Grafana rule UID to check (repeatable); defaults to the registered rule UIDs")
	cmd.Flags().StringSliceVar(&opts.groupRuleUIDs, "group-rule-uid", opts.groupRuleUIDs, "Grafana rule UID whose label sets share ONE bead, each label set an episode comment (repeatable); other rules file one bead per label set. Pass an empty value to disable grouping")
	cmd.Flags().IntVar(&opts.queueDepth, "queue-depth", 0, "current queue depth reading, recorded in the snapshot only (no check escalates on it)")
	cmd.Flags().IntVar(&opts.backlog, "backlog", 0, "current backlog reading, recorded in the snapshot only (no check escalates on it)")
	cmd.Flags().BoolVar(&opts.backlogFromStatus, "backlog-from-status", false, "read the backlog from `pg-router status --json` (sum of queues[].depth) instead of --backlog")
	cmd.Flags().StringVar(&opts.pgRouterPath, "pg-router-path", opts.pgRouterPath, "pg-router binary used by --backlog-from-status")
	cmd.Flags().DurationVar(&opts.statusTimeout, "status-timeout", opts.statusTimeout, "explicit timeout for the `pg-router status --json` call")
	cmd.MarkFlagsMutuallyExclusive("backlog", "backlog-from-status")
	cmd.Flags().StringVar(&opts.binaryPath, "binary-path", "", "path to the daemon/handler binary to hash; unset skips the binary hash sanity sub-check")
	cmd.Flags().StringVar(&opts.deployRecordPath, "deploy-record-file", "", "optional file of known-expected binary hashes, one per line")
	cmd.Flags().StringVar(&opts.dedupQuery, "dedup-query", opts.dedupQuery, "named pg-connector query listing every non-closed escalated bead (open, in_progress, blocked, deferred, human-labeled) for the dedup check; MUST NOT be the ready-only triager dispatch query")
	cmd.Flags().StringVar(&opts.closedDedupQuery, "closed-dedup-query", opts.closedDedupQuery, "named pg-connector query listing recently CLOSED escalated beads; a new bead for a re-firing alert whose only match is closed references the newest one. Unset disables the lookup; a failing query degrades the run (exit 5) but the bead is still filed")
	cmd.Flags().DurationVar(&opts.stillFiringInterval, "still-firing-interval", opts.stillFiringInterval, "minimum time between still-firing comments on an open bead for an alert that has not changed episode")
	cmd.Flags().StringSliceVar(&opts.remediate, "remediate", nil, "rule UID opted in to the one-shot alert pre-step remediation (repeatable); disabled by default. A uid that is not in the remediation registry, or is in the deny set (credentials, disk, router, repo runner, integrity), is a startup error")
	cmd.Flags().StringVar(&opts.connectorBackend, "connector-backend", opts.connectorBackend, "pg-connector backend instance name passed as --backend on every pg-connector call (a suffixed registration of the beads backend, e.g. pg-connector-issue-beads-zr, once the unsuffixed one is dropped)")
	cmd.Flags().StringVar(&opts.snapshotPath, "snapshot-path", opts.snapshotPath, "path to this probe's own persisted last-run snapshot")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if opts.degradedThreshold < 1 {
			return usageErrorf("run: --degraded-threshold must be at least 1")
		}
		if opts.stillFiringInterval < 0 {
			return usageErrorf("run: --still-firing-interval must not be negative")
		}
		if opts.connectorBackend == "" {
			return usageErrorf("run: --connector-backend must not be empty")
		}
		if opts.alertSource != alertSourceGrafana && opts.alertSource != alertSourceAlertmanager {
			return usageErrorf("run: --alert-source must be %q or %q, got %q", alertSourceGrafana, alertSourceAlertmanager, opts.alertSource)
		}
		if opts.alertSource == alertSourceAlertmanager && opts.alertmanagerURL == "" {
			return usageErrorf("run: --alertmanager-url must not be empty with --alert-source alertmanager")
		}
		if err := validateRemediation(opts); err != nil {
			return usageErrorf("run: %v", err)
		}
		opts.haveQueueDepth = cmd.Flags().Changed("queue-depth")
		opts.haveBacklog = cmd.Flags().Changed("backlog")
		return runProbe(cmd, opts, defaultRunDeps(opts.connectorBackend))
	}
	return cmd
}

// runProbe is the orchestration entry point, kept separate from RunE so
// run_test.go can drive it directly with a fake runDeps.
func runProbe(cmd *cobra.Command, opts runOptions, deps runDeps) error {
	ctx := cmd.Context()
	stderr := cmd.ErrOrStderr()
	warn := func(msg string) { fmt.Fprintln(stderr, "pg-router-probe: "+msg) }

	prevSnap, hadPrev := loadSnapshot(opts.snapshotPath)
	if !hadPrev {
		warn(fmt.Sprintf("no usable prior snapshot at %s; treating as no baseline", opts.snapshotPath))
	}

	// skipped is EVERY reason a sub-check did not contribute a result this
	// run -- both "never configured" and "configured but degraded" -- and
	// is used only for the informational note attached to a filed/updated
	// bead. degraded is the STRICT SUBSET that were actually attempted and
	// failed; only degraded (not mere non-configuration) drives the
	// partial-vs-clean exit code below. This split exists because
	// wiring REAL argv for every sub-check is an out-of-scope sibling
	// packet's job [Files: "Scheduling this probe through pg-router" Out
	// of scope bullet] -- an invocation that simply omits a flag has not
	// had that sub-check's dependency go unreachable, it was never asked
	// to run one, so it must not by itself turn an otherwise-clean run
	// into a reported partial failure.
	// retryOnTimeout runs call and, when it failed with a deadline expiry
	// (and the run itself was not cancelled), runs it exactly ONCE more --
	// each call carries its own fresh deadline, so the retry is not starved.
	retryOnTimeout := func(what string, call func() error) error {
		err := call()
		if err != nil && isTimeout(err) && ctx.Err() == nil {
			warn(fmt.Sprintf("%s: timed out; retrying once", what))
			err = call()
		}
		return err
	}

	var findings []finding
	// alertsOK is set when this run read the alerts successfully: only then
	// is "not firing" a fact (a settled remediation is resolved).
	alertsOK := false
	// presentFindings is one finding per alert in the successful read,
	// suppressed ones included (presence, not firing-and-actionable).
	var presentFindings []finding
	var skipped []string
	// degraded holds failures that exit 5 immediately (snapshot persist,
	// dedup query) plus, once counted below, sub-check failures that reached
	// the consecutive threshold. failures are this run's sub-check failures
	// still to be counted against the threshold.
	var degraded []string
	type subcheckFailure struct{ key, msg string }
	var failures []subcheckFailure
	ranAny := false

	// Sub-check 1: Grafana firing alerts.
	if !opts.alertsConfigured() {
		skipped = append(skipped, "grafana-alerts: not configured (--grafana-url unset)")
	} else {
		var alerts []grafanaAlert
		err := retryOnTimeout(grafanaAlertsKey, func() (e error) {
			alerts, e = deps.fetchAlerts(ctx, opts)
			return e
		})
		if err != nil {
			msg := fmt.Sprintf("grafana-alerts: %v", err)
			skipped = append(skipped, msg)
			failures = append(failures, subcheckFailure{grafanaAlertsKey, msg})
		} else {
			ranAny = true
			alertsOK = true
			// Presence is judged on the read BEFORE suppressed alerts are
			// dropped: a silenced alert is still present.
			presentFindings = checkGrafanaAlerts(alerts)
			active, notes := splitSuppressed(alerts)
			for _, n := range notes {
				warn(n)
			}
			findings = append(findings, checkGrafanaAlerts(active)...)
		}
	}

	// Sub-check 2: queue/backlog reading. Record-only since pg2-7729r: the
	// drift escalation was deleted by operator ruling (pg2-po4nj option A),
	// so a reading is fetched (or taken from --queue-depth/--backlog) and
	// persisted in the snapshot but never produces a finding.
	// The two readings are independent: either flag alone configures its
	// own reading (pg2-5g9e0 -- only --backlog is wired in production; there
	// is no defined single-queue reading for --queue-depth).
	if opts.backlogFromStatus {
		var n int
		err := retryOnTimeout(backlogDriftKey, func() (e error) {
			n, e = deps.fetchBacklog(ctx, opts)
			return e
		})
		if err != nil {
			msg := fmt.Sprintf("backlog-drift: %v", err)
			skipped = append(skipped, msg)
			failures = append(failures, subcheckFailure{backlogDriftKey, msg})
		} else {
			opts.haveBacklog = true
			opts.backlog = n
		}
	}
	if !opts.haveQueueDepth && !opts.haveBacklog {
		if !opts.backlogFromStatus {
			skipped = append(skipped, "queue-backlog-reading: not configured (--queue-depth/--backlog unset)")
		}
	} else {
		ranAny = true
	}

	// Sub-check 3: binary hash sanity.
	var currentHash string
	var currentPath string
	var haveHash bool
	if opts.binaryPath == "" {
		skipped = append(skipped, "binary-hash: not configured (--binary-path unset)")
	} else if h, err := hashFile(opts.binaryPath); err != nil {
		msg := fmt.Sprintf("binary-hash: %v", err)
		skipped = append(skipped, msg)
		failures = append(failures, subcheckFailure{binaryHashKey, msg})
	} else {
		ranAny = true
		haveHash = true
		currentHash = h
		currentPath = resolveBinaryPath(opts.binaryPath)
		deployExpected := deployRecordAllows(opts.deployRecordPath, h)
		prevID := binaryIdentity{Hash: prevSnap.BinaryHash, Path: prevSnap.BinaryPath}
		if f := checkBinaryHash(hadPrev && prevSnap.BinaryHash != "", prevID, binaryIdentity{Hash: h, Path: currentPath}, deployExpected); f != nil {
			findings = append(findings, *f)
		}
	}

	if !ranAny {
		// Total failure: every sub-check unreachable/unconfigured. Writes
		// nothing -- no snapshot update, no bd call [design: "Exit codes"
		// paragraph, "writes nothing"].
		return totalFailureErrorf("run: every sub-check unreachable: %s", strings.Join(skipped, "; "))
	}

	// Persist a fresh snapshot, merging (never clobbering) whatever this
	// run did NOT observe -- an unconfigured sub-check must not erase a
	// value a DIFFERENT invocation is tracking [design: "Snapshot
	// robustness" paragraph, generalized to every successful run, not
	// only the broken-snapshot path].
	// Consecutive-degraded bookkeeping (pg2-zzf54): a sub-check that failed
	// this run is one higher than last run's count; one that was attempted
	// and succeeded drops out; one that was not attempted keeps its count
	// (like every other field here, an invocation that never ran a sub-check
	// must not erase what a different invocation tracks). Only counts that
	// reached the threshold degrade the exit code; the rest are logged.
	threshold := max(opts.degradedThreshold, 1)
	nextDegraded := make(map[string]int, len(prevSnap.Degraded)+len(failures))
	for k, n := range prevSnap.Degraded {
		nextDegraded[k] = n
	}
	attempted := []string{}
	if opts.alertsConfigured() {
		attempted = append(attempted, grafanaAlertsKey)
	}
	if opts.backlogFromStatus {
		attempted = append(attempted, backlogDriftKey)
	}
	if opts.binaryPath != "" {
		attempted = append(attempted, binaryHashKey)
	}
	for _, k := range attempted {
		delete(nextDegraded, k)
	}
	for _, f := range failures {
		n := prevSnap.Degraded[f.key] + 1
		nextDegraded[f.key] = n
		if n >= threshold {
			degraded = append(degraded, f.msg+fmt.Sprintf(" (degraded %d runs in a row)", n))
		} else {
			warn(fmt.Sprintf("sub-check degraded, not yet reported (%d of %d consecutive runs): %s", n, threshold, f.msg))
		}
	}
	if len(nextDegraded) == 0 {
		nextDegraded = nil
	}

	// Settled remediation attempts whose alert is no longer firing are
	// resolved (and counted toward the recurring-success rule) before the
	// snapshot is rebuilt.
	remSnap := snapshot{RemediationAttempts: cloneTimeMap(prevSnap.RemediationAttempts), RemediationSuccesses: cloneTimeMap(prevSnap.RemediationSuccesses)}
	if alertsOK && len(prevSnap.Alerts) > 0 {
		firingFP := map[string]bool{}
		for _, f := range findings {
			firingFP[f.Fingerprint] = true
		}
		resolveRemediations(prevSnap.Alerts, firingFP, &remSnap, deps.now(), func(rec *remediationRecord, fp string) {
			b, _ := json.Marshal(map[string]any{"msg": "remediation", "event": "outcome", "rule_uid": rec.RuleUID, "fingerprint": fp, "starts_at": rec.StartsAt.UTC().Format(time.RFC3339), "outcome": rec.Outcome, "job": rec.Job})
			warn(string(b))
		})
	}
	pruneRemediationHistory(&remSnap, deps.now())

	next := snapshot{
		Degraded: nextDegraded, QueueDepth: prevSnap.QueueDepth, Backlog: prevSnap.Backlog, BinaryHash: prevSnap.BinaryHash, BinaryPath: prevSnap.BinaryPath, CheckedAt: deps.now().UTC().Format(time.RFC3339), Alerts: pruneAlertStates(prevSnap.Alerts, deps.now()),
		RemediationAttempts: remSnap.RemediationAttempts, RemediationSuccesses: remSnap.RemediationSuccesses,
	}
	// Every tick whose read contains a fingerprint that already has state
	// records it as seen, even when nothing is written to the bead.
	if alertsOK {
		for _, pf := range presentFindings {
			if st, ok := next.Alerts[pf.Fingerprint]; ok {
				st.LastSeen = deps.now()
				next.Alerts[pf.Fingerprint] = st
			}
		}
	}
	if opts.haveQueueDepth {
		next.QueueDepth = opts.queueDepth
	}
	if opts.haveBacklog {
		next.Backlog = opts.backlog
	}
	if haveHash {
		next.BinaryHash = currentHash
		next.BinaryPath = currentPath
	}
	persistFailed := false
	if err := saveSnapshot(opts.snapshotPath, next); err != nil {
		persistFailed = true
		// A snapshot that cannot be persisted silently disables the drift
		// checks (every later run sees "no baseline"; pg2-3gqtw), so this
		// is a degraded sub-check -- exit 5 after the run's findings are
		// filed -- not merely a stderr warning nobody reads.
		warn(fmt.Sprintf("failed to persist snapshot: %v", err))
		degraded = append(degraded, fmt.Sprintf("snapshot-persist: %v", err))
	}

	skippedNote := strings.Join(skipped, "; ")

	// withPgTimeout derives a FRESH, independent deadline for each
	// individual pg-connector subprocess call below -- "every external
	// call in run MUST carry an explicit timeout" [Binding decisions],
	// same requirement as the Grafana HTTP call above, just applied at
	// the call site here instead of inside defaultRunDeps, since there
	// are 1..N such calls per run (one list, then one create/update+
	// comment PER finding) rather than Grafana's single call -- a single
	// shared deadline across all of them would let an early finding's
	// call eat into a later finding's own budget.
	withPgTimeout := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(ctx, opts.pgConnectorTimeout)
	}

	var existing []connectorIssue
	existingRead := false
	if len(findings) > 0 {
		listCtx, cancel := withPgTimeout()
		var err error
		existing, err = deps.listEscalated(listCtx, opts.dedupQuery, warn)
		existingRead = err == nil
		cancel()
		if err != nil {
			// Not added to `skipped` -- this run is returning immediately
			// (no bead is filed/updated on this path), so `skippedNote`
			// above (already computed) is never used again either.
			degraded = append(degraded, fmt.Sprintf("dedup query: %v", err))
			return partialErrorf("run: partial (%s)", strings.Join(degraded, "; "))
		}

		// Closed predecessors are looked up lazily, at most once, and only
		// when some finding is about to create a bead. A failure degrades
		// the run (exit 5) but never blocks the create: the bead is filed
		// without the reference.
		var closed []connectorIssue
		closedLoaded := false
		loadClosed := func() []connectorIssue {
			if closedLoaded || opts.closedDedupQuery == "" {
				return closed
			}
			closedLoaded = true
			closedCtx, cancel := withPgTimeout()
			defer cancel()
			list, err := deps.listEscalated(closedCtx, opts.closedDedupQuery, warn)
			if err != nil {
				warn(fmt.Sprintf("closed-dedup query %q failed: %v", opts.closedDedupQuery, err))
				degraded = append(degraded, fmt.Sprintf("closed-dedup query: %v", err))
				return nil
			}
			closed = list
			return closed
		}

		now := deps.now()
		alertStates := make(map[string]alertState, len(next.Alerts))
		for fp, st := range next.Alerts {
			alertStates[fp] = st
		}
		alertsChanged := false
		// holdBinaryBaseline is set when a write for the edge-triggered
		// binary-hash finding failed: the snapshot must keep the previous
		// baseline so the next run re-derives the finding.
		holdBinaryBaseline := false
		// writeFailed records a failed bd write for f: warn, degrade the
		// run (exit 5), and hold the binary-hash baseline if f is that
		// finding.
		writeFailed := func(f finding, msg string, err error) {
			warn(fmt.Sprintf("%s: %v", msg, err))
			degraded = append(degraded, fmt.Sprintf("%s: %v", msg, err))
			if f.Kind == kindBinaryHashMismatch {
				holdBinaryBaseline = true
			}
		}
		// noted records a successful note about a grafana fingerprint.
		// firingMeta is trackedMetadata plus the last-firing marker for a
		// grafana finding (a write that happens on a firing tick).
		firingMeta := func(f finding) map[string]string {
			m := trackedMetadata(f)
			if f.Kind == kindGrafanaAlert {
				withLastFiring(m, now)
			}
			return m
		}
		// setBeadMeta writes meta to the matched bead and mirrors it in the
		// in-memory copy on success.
		setBeadMeta := func(f finding, match *connectorIssue, meta map[string]string) {
			updateCtx, cancel := withPgTimeout()
			err := deps.updateMetadata(updateCtx, match.ID, meta, warn)
			cancel()
			if err != nil {
				writeFailed(f, fmt.Sprintf("failed to update bd issue %s for %s", match.ID, f.Fingerprint), err)
				return
			}
			if match.Metadata == nil {
				match.Metadata = map[string]string{}
			}
			for k, v := range meta {
				match.Metadata[k] = v
			}
		}
		// undeferMatch clears a still-future deferral on a bead whose alert
		// just fired a NEW episode, so it re-enters the escalation feed. A
		// failure is reported but never blocks the episode's other writes.
		undeferMatch := func(f finding, match *connectorIssue, now time.Time) {
			if deps.undefer == nil {
				return
			}
			clear, reopen := futureDeferral(match, now)
			if !clear {
				return
			}
			uctx, cancel := withPgTimeout()
			err := deps.undefer(uctx, match.ID, reopen, warn)
			cancel()
			if err != nil {
				writeFailed(f, fmt.Sprintf("failed to clear deferral on bd issue %s for %s", match.ID, f.Fingerprint), err)
				return
			}
			match.DeferUntil = ""
			if reopen {
				match.State = "open"
			}
		}
		noted := func(f finding) {
			alertStates[f.Fingerprint] = recordEpisode(alertStates[f.Fingerprint], f.StartsAt, now)
			alertsChanged = true
		}

		grouped := make(map[string]bool, len(opts.groupRuleUIDs))
		for _, uid := range opts.groupRuleUIDs {
			if uid != "" {
				grouped[uid] = true
			}
		}

		// markBurst remembers that f lives on the burst bead.
		markBurst := func(f finding) {
			if f.GroupKey != burstFingerprint {
				return
			}
			s := alertStates[f.Fingerprint]
			s.Burst = true
			alertStates[f.Fingerprint] = s
			alertsChanged = true
		}
		// The alert pre-step (remediation.go): off unless --remediate names a
		// registered rule, and off when the once-per-episode record cannot
		// be persisted.
		rem := newRemediator(opts, deps, now, findings, alertStates, &next, func() error {
			next.Alerts = pruneAlertStates(alertStates, now)
			return saveSnapshot(opts.snapshotPath, next)
		}, warn)
		if persistFailed {
			rem.on = false
		}
		newBeads := 0
		for _, f := range findings {
			if f.Kind == kindGrafanaAlert && grouped[f.RuleUID] {
				f.GroupKey = groupFingerprint(f.RuleUID)
			}
			st, haveState := alertStates[f.Fingerprint]
			dc := dedupContext{state: st, haveState: haveState, now: now, stillFiringInterval: opts.stillFiringInterval}
			burstEligible := f.Kind == kindGrafanaAlert && f.Escalation != escalationHuman
			if burstEligible && haveState && st.Burst {
				f.GroupKey = burstFingerprint
			}
			action, match := decideAction(f, existing, dc)
			if action == actionCreate && f.Kind == kindGrafanaAlert {
				verdict, rec, changed := rem.handle(ctx, f)
				if changed {
					alertsChanged = true
				}
				if verdict == remediationDefer {
					continue
				}
				f.Remediation = rec
			}
			if action == actionCreate && burstEligible && f.GroupKey != burstFingerprint && newBeads >= burstCap {
				f.GroupKey = burstFingerprint
				action, match = decideAction(f, existing, dc)
			}
			// A firing tick on a resolved bead always notes it (comment and
			// last-firing marker), whatever the throttle says, so the marker
			// moves past the resolved one.
			if match != nil && f.Kind == kindGrafanaAlert && (action == actionSeed || action == actionSkip) && beadResolved(match) {
				action = actionStillFiring
			}
			if action == actionCreate {
				if f.GroupKey == burstFingerprint {
					f.Summary = "alert burst: more than 3 new alerts fired in one probe run"
				} else {
					newBeads++
				}
			}
			switch action {
			case actionCreate:
				predecessor := ""
				if c := newestClosedMatch(f, loadClosed()); c != nil {
					predecessor = c.ID
					f.PredecessorReason = strings.TrimSpace(c.CloseReason)
				}
				f.Context = gatherContext(ctx, opts, deps, f, existing)
				body := renderBody(f, now, skippedNote, predecessor)
				createCtx, cancel := withPgTimeout()
				created, err := deps.createIssue(createCtx, escalationTitle(f), escalationLabels(f), firingMeta(f), body, warn)
				cancel()
				if err != nil {
					writeFailed(f, fmt.Sprintf("failed to create bd issue for %s", f.Fingerprint), err)
				} else {
					// Every kind: a later finding in THIS run with the same
					// fingerprint (or the same group) must find the bead
					// just filed and comment on it instead of filing a
					// second one; the dedup list above was read before
					// this create.
					meta := firingMeta(f)
					if f.GroupKey != "" {
						meta[metaEpisodeCount] = "1"
					}
					existing = append(existing, connectorIssue{ID: created.ID, Labels: escalationLabels(f), Metadata: meta})
					if f.Remediation != nil {
						// The body just filed carries the Remediation section.
						f.Remediation.Reported = true
						alertsChanged = true
					}
				}
				if err == nil && f.Kind == kindGrafanaAlert {
					noted(f)
					markBurst(f)
					if f.GroupKey != "" {
						// This label set is the group bead's first episode
						// comment.
						episodeCtx, cancel3 := withPgTimeout()
						err := deps.comment(episodeCtx, created.ID, stillFiringComment(f, alertStates[f.Fingerprint], now), warn)
						cancel3()
						if err != nil {
							writeFailed(f, fmt.Sprintf("failed to comment on bd issue %s for %s", created.ID, f.Fingerprint), err)
						}
					}
				}
			case actionJoin:
				after := recordEpisode(st, f.StartsAt, now)
				commentCtx, cancel := withPgTimeout()
				err := deps.comment(commentCtx, match.ID, stillFiringComment(f, after, now), warn)
				cancel()
				if err != nil {
					// State stays put, so the next tick retries the join.
					writeFailed(f, fmt.Sprintf("failed to comment on bd issue %s for %s", match.ID, f.Fingerprint), err)
					continue
				}
				noted(f)
				markBurst(f)
				undeferMatch(f, match, now)
				joinMeta := withLastFiring(recurrenceMetadata(f, match), now)
				updateCtx, cancel2 := withPgTimeout()
				err = deps.updateMetadata(updateCtx, match.ID, joinMeta, warn)
				cancel2()
				if err != nil {
					writeFailed(f, fmt.Sprintf("failed to update bd issue %s for %s", match.ID, f.Fingerprint), err)
				} else {
					for k, v := range joinMeta {
						match.Metadata[k] = v
					}
				}
			case actionUpdate:
				f.Context = gatherContext(ctx, opts, deps, f, existing)
				body := renderBody(f, now, skippedNote, "")
				updateCtx, cancel := withPgTimeout()
				err := deps.updateMetadata(updateCtx, match.ID, trackedMetadata(f), warn)
				cancel()
				if err != nil {
					writeFailed(f, fmt.Sprintf("failed to update bd issue %s for %s", match.ID, f.Fingerprint), err)
				}
				commentCtx, cancel2 := withPgTimeout()
				err = deps.comment(commentCtx, match.ID, body, warn)
				cancel2()
				if err != nil {
					writeFailed(f, fmt.Sprintf("failed to comment on bd issue %s for %s", match.ID, f.Fingerprint), err)
				}
			case actionSeed:
				// First tick with no state for an already-open bead
				// (rollout, or a lost snapshot): remember the episode
				// WITHOUT writing to the bead, so deploying this logic
				// cannot burst a comment onto every open escalation. Only
				// the last-firing marker is written (no comment).
				alertStates[f.Fingerprint] = recordEpisode(st, f.StartsAt, now)
				alertsChanged = true
				setBeadMeta(f, match, withLastFiring(map[string]string{}, now))
			case actionRecurrence, actionStillFiring:
				after := recordEpisode(st, f.StartsAt, now)
				commentCtx, cancel := withPgTimeout()
				err := deps.comment(commentCtx, match.ID, stillFiringComment(f, after, now), warn)
				cancel()
				if err != nil {
					// State stays put, so the next tick retries the note.
					writeFailed(f, fmt.Sprintf("failed to comment on bd issue %s for %s", match.ID, f.Fingerprint), err)
					continue
				}
				noted(f)
				meta := map[string]string{}
				if action == actionRecurrence {
					undeferMatch(f, match, now)
					meta = recurrenceMetadata(f, match)
				}
				setBeadMeta(f, match, withLastFiring(meta, now))
			case actionSkip:
				// Nothing new -- no write [Binding decisions: "'Nothing
				// new' rule"].
			}

			// An open bead that matches the fingerprint gets a settled
			// remediation record as an episode comment plus the metadata
			// keys, never an overwritten body.
			if action != actionCreate && match != nil && f.Kind == kindGrafanaAlert {
				if rec := alertStates[f.Fingerprint].Remediation; rec != nil && rec.Outcome != "" && rec.Outcome != outcomeResolved && !rec.Reported && rec.StartsAt.Equal(f.StartsAt) {
					cctx, cancelC := withPgTimeout()
					err := deps.comment(cctx, match.ID, remediationSectionText(rec), warn)
					cancelC()
					if err != nil {
						writeFailed(f, fmt.Sprintf("failed to comment on bd issue %s for %s", match.ID, f.Fingerprint), err)
					} else {
						mctx, cancelM := withPgTimeout()
						err = deps.updateMetadata(mctx, match.ID, remediationMetadata(rec), warn)
						cancelM()
						if err != nil {
							writeFailed(f, fmt.Sprintf("failed to update bd issue %s for %s", match.ID, f.Fingerprint), err)
						}
						rec.Reported = true
						alertsChanged = true
					}
				}
			}
		}

		// Persist the alert state AFTER the writes it describes, so a
		// failed comment is retried rather than recorded as noted.
		if holdBinaryBaseline {
			next.BinaryHash = prevSnap.BinaryHash
			next.BinaryPath = prevSnap.BinaryPath
		}
		if (alertsChanged || holdBinaryBaseline) && !persistFailed {
			if alertsChanged {
				next.Alerts = pruneAlertStates(alertStates, now)
			}
			if err := saveSnapshot(opts.snapshotPath, next); err != nil {
				warn(fmt.Sprintf("failed to persist snapshot: %v", err))
				degraded = append(degraded, fmt.Sprintf("snapshot-persist: %v", err))
			}
		}
	}

	// Resolved pass: on every tick that read the alerts successfully (a
	// failed read is unknown, never resolved), an open probe bead no alert
	// matches gets one resolved comment and the resolved marker. The probe
	// never closes a bead.
	if alertsOK {
		if !existingRead {
			listCtx, cancel := withPgTimeout()
			list, err := deps.listEscalated(listCtx, opts.dedupQuery, warn)
			cancel()
			if err != nil {
				degraded = append(degraded, fmt.Sprintf("dedup query: %v", err))
				return partialErrorf("run: partial (%s)", strings.Join(degraded, "; "))
			}
			existing = list
		}
		now := deps.now()
		for _, b := range quietBeads(existing, presentFindings) {
			last, known := lastFiringOf(b, next.Alerts)
			cctx, cancelC := withPgTimeout()
			err := deps.comment(cctx, b.ID, resolvedComment(now, last, known), warn)
			cancelC()
			if err != nil {
				msg := fmt.Sprintf("failed to comment on bd issue %s", b.ID)
				warn(fmt.Sprintf("%s: %v", msg, err))
				degraded = append(degraded, fmt.Sprintf("%s: %v", msg, err))
				continue
			}
			meta := map[string]string{metaResolvedAt: formatMetaTime(now)}
			if known {
				meta[metaLastFiringAt] = formatMetaTime(last)
			}
			mctx, cancelM := withPgTimeout()
			err = deps.updateMetadata(mctx, b.ID, meta, warn)
			cancelM()
			if err != nil {
				msg := fmt.Sprintf("failed to update bd issue %s", b.ID)
				warn(fmt.Sprintf("%s: %v", msg, err))
				degraded = append(degraded, fmt.Sprintf("%s: %v", msg, err))
			}
		}
	}

	if len(degraded) > 0 {
		return partialErrorf("run: partial (%s)", strings.Join(degraded, "; "))
	}
	return nil
}

// escalationLabels returns the labels a brand-new bead is created with.
// Every bead carries "escalated": it is what the dedup query
// (connector.go's defaultDedupQuery, `list --label escalated ...`) matches
// on, so a bead without it would be invisible to dedup and re-created on
// every tick (the pg2-dvkbh/pg2-imr6o duplicate class). A Grafana alert
// whose rule sets the label escalation="human" additionally gets "human",
// which keeps the bead out of the triager's `ready --label escalated
// --exclude-label human` dispatch query and puts it straight in the
// operator's queue (pg2-x7ie2), plus "attention" (bead pg2-ikkpk): the strict
// pair human + attention is what puts a bead on the operator's attention list.
// Any other escalation value (or none) is the default, "escalated" only.
func escalationLabels(f finding) []string {
	if f.Kind == kindGrafanaAlert && f.Escalation == escalationHuman {
		return []string{"escalated", "human", "attention"}
	}
	return []string{"escalated"}
}

// escalationTitle renders a short, deterministic title for a brand-new
// bead — no design citation for the exact title text (the body template
// is what design specifies; the title is this packet's own choice).
func escalationTitle(f finding) string {
	return fmt.Sprintf("pg-router-probe: %s", f.Summary)
}

// gatherContext builds the body's alert context for f, fetching logs through
// deps.fetchLogs only when --loki-url is set.
func gatherContext(ctx context.Context, opts runOptions, deps runDeps, f finding, existing []connectorIssue) alertContext {
	if f.Kind != kindGrafanaAlert {
		return alertContext{}
	}
	var fetchHist func(context.Context, string) ([]stateEpisode, error)
	if opts.grafanaURL != "" && deps.fetchHistory != nil {
		fetchHist = func(c context.Context, uid string) ([]stateEpisode, error) { return deps.fetchHistory(c, opts, uid) }
	}
	var fetch func(context.Context, string) ([]string, error)
	if opts.lokiURL != "" && deps.fetchLogs != nil {
		fetch = func(c context.Context, q string) ([]string, error) { return deps.fetchLogs(c, opts, q) }
	}
	return buildAlertContext(ctx, f, existing, fetch, fetchHist)
}
