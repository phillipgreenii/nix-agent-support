package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	alertrules "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/alert-rules"
	"github.com/spf13/cobra"
)

// testCmd builds a bare *cobra.Command with a real context and a captured
// stderr buffer -- runProbe is called directly (not via root.Execute()),
// mirroring newRunCmd's own RunE body without going through cobra's flag
// parsing.
func testCmd() (*cobra.Command, *bytes.Buffer) {
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	var stderr bytes.Buffer
	cmd.SetErr(&stderr)
	return cmd, &stderr
}

// spyDeps records every call this probe makes to its own external
// dependencies, so a test can assert on WHAT was attempted without a
// live Grafana server, a real pg-connector binary, or real snapshot I/O.
type spyDeps struct {
	backlogResult int
	backlogErr    error
	fetchAlertsFn func(ctx context.Context, opts runOptions) ([]grafanaAlert, error)

	listEscalatedResult []connectorIssue
	listEscalatedErr    error
	// listEscalatedByQuery, when non-nil, overrides listEscalatedResult:
	// it returns the beads a given named dedup query would see, letting a
	// test model "ready-only query hides a human-labeled bead, the
	// all-non-closed query shows it". listedQueries records every query
	// name the probe listed through.
	listEscalatedByQuery map[string][]connectorIssue
	listedQueries        []string

	created []struct {
		title    string
		labels   []string
		metadata map[string]string
		body     string
	}
	createErr error

	updated []struct {
		id       string
		metadata map[string]string
	}
	updateErr error

	commented []struct {
		id   string
		body string
	}
	commentErr error

	undeferred []struct {
		id     string
		reopen bool
	}
}

func (s *spyDeps) toRunDeps(clock time.Time) runDeps {
	return runDeps{
		now: func() time.Time { return clock },
		fetchAlerts: func(ctx context.Context, opts runOptions) ([]grafanaAlert, error) {
			if s.fetchAlertsFn == nil {
				return nil, nil
			}
			return s.fetchAlertsFn(ctx, opts)
		},
		listEscalated: func(ctx context.Context, query string, warn func(string)) ([]connectorIssue, error) {
			s.listedQueries = append(s.listedQueries, query)
			if s.listEscalatedByQuery != nil {
				return s.listEscalatedByQuery[query], s.listEscalatedErr
			}
			return s.listEscalatedResult, s.listEscalatedErr
		},
		createIssue: func(ctx context.Context, title string, labels []string, metadata map[string]string, description string, warn func(string)) (connectorIssue, error) {
			s.created = append(s.created, struct {
				title    string
				labels   []string
				metadata map[string]string
				body     string
			}{title, labels, metadata, description})
			if s.createErr != nil {
				return connectorIssue{}, s.createErr
			}
			return connectorIssue{ID: "zr-new"}, nil
		},
		updateMetadata: func(ctx context.Context, id string, metadata map[string]string, warn func(string)) error {
			s.updated = append(s.updated, struct {
				id       string
				metadata map[string]string
			}{id, metadata})
			return s.updateErr
		},
		undefer: func(ctx context.Context, id string, reopen bool, warn func(string)) error {
			s.undeferred = append(s.undeferred, struct {
				id     string
				reopen bool
			}{id, reopen})
			return nil
		},
		fetchBacklog: func(ctx context.Context, opts runOptions) (int, error) {
			return s.backlogResult, s.backlogErr
		},
		comment: func(ctx context.Context, id, body string, warn func(string)) error {
			s.commented = append(s.commented, struct {
				id   string
				body string
			}{id, body})
			return s.commentErr
		},
	}
}

// baseOpts leaves degradedThreshold at its zero value, which acts as 1
// (every sub-check failure is reported at once), so the pre-pg2-zzf54 tests
// below keep asserting on a single failing run. Tests of the consecutive
// threshold set it explicitly (see withProdThreshold).
func baseOpts(t *testing.T) runOptions {
	return runOptions{
		grafanaTimeout:     time.Second,
		pgConnectorTimeout: time.Second,
		ruleUIDs:           registeredRuleUIDs,
		snapshotPath:       filepath.Join(t.TempDir(), "snapshot.json"),
		dedupQuery:         defaultDedupQuery,
	}
}

func exitCodeOf(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	var ece *exitCodeError
	if errors.As(err, &ece) {
		return ece.code
	}
	t.Fatalf("expected an *exitCodeError, got %T: %v", err, err)
	return -1
}

func TestRunProbeTotalFailureWritesNoSnapshot(t *testing.T) {
	cmd, _ := testCmd()
	opts := baseOpts(t)
	// Nothing configured at all: alertmanager-url unset, queue-depth/backlog
	// not Changed, binary-path unset.
	spy := &spyDeps{}
	err := runProbe(cmd, opts, spy.toRunDeps(time.Now()))
	if exitCodeOf(t, err) != 3 {
		t.Fatalf("expected exit 3 (total failure), got err=%v", err)
	}
	if _, statErr := os.Stat(opts.snapshotPath); statErr == nil {
		t.Fatalf("expected no snapshot to be written on total failure")
	}
	if len(spy.created) != 0 {
		t.Fatalf("expected no bd issue to be created on total failure")
	}
}

func TestRunProbeCleanWhenGrafanaConfiguredButNothingFiring(t *testing.T) {
	cmd, _ := testCmd()
	opts := baseOpts(t)
	opts.alertmanagerURL = "http://example.invalid"
	spy := &spyDeps{
		fetchAlertsFn: func(ctx context.Context, opts runOptions) ([]grafanaAlert, error) { return nil, nil },
	}
	err := runProbe(cmd, opts, spy.toRunDeps(time.Now()))
	if err != nil {
		t.Fatalf("expected exit 0, got %v", err)
	}
	if len(spy.created) != 0 {
		t.Fatalf("expected no bd issue created when nothing is firing")
	}
	if _, statErr := os.Stat(opts.snapshotPath); statErr != nil {
		t.Fatalf("expected a snapshot to be written on a successful run: %v", statErr)
	}
}

func TestRunProbeGrafanaFindingCreatesIssue(t *testing.T) {
	cmd, _ := testCmd()
	opts := baseOpts(t)
	opts.alertmanagerURL = "http://example.invalid"
	spy := &spyDeps{
		fetchAlertsFn: func(ctx context.Context, opts runOptions) ([]grafanaAlert, error) {
			return []grafanaAlert{{RuleUID: "pg-router-liveness-down", Labels: map[string]string{"instance": "a"}, State: "active"}}, nil
		},
	}
	err := runProbe(cmd, opts, spy.toRunDeps(time.Now()))
	if err != nil {
		t.Fatalf("expected exit 0, got %v", err)
	}
	if len(spy.created) != 1 {
		t.Fatalf("expected exactly 1 bd issue created, got %d", len(spy.created))
	}
	got := spy.created[0]
	if got.labels[0] != "escalated" {
		t.Fatalf("expected the escalated label, got %v", got.labels)
	}
	if got.metadata[metaFingerprint] != "pg-router-liveness-down|instance=a" {
		t.Fatalf("got metadata %v", got.metadata)
	}
}

func TestRunProbeDedupSkipsWhenNothingNew(t *testing.T) {
	cmd, _ := testCmd()
	opts := baseOpts(t)
	opts.alertmanagerURL = "http://example.invalid"
	spy := &spyDeps{
		fetchAlertsFn: func(ctx context.Context, opts runOptions) ([]grafanaAlert, error) {
			return []grafanaAlert{{RuleUID: "pg-router-liveness-down", Labels: map[string]string{"instance": "a"}, State: "active"}}, nil
		},
		listEscalatedResult: []connectorIssue{{
			ID: "zr-1",
			Metadata: map[string]string{
				metaFingerprint:  "pg-router-liveness-down|instance=a",
				metaState:        "active",
				metaEpisodeCount: "0",
			},
		}},
	}
	err := runProbe(cmd, opts, spy.toRunDeps(time.Now()))
	if err != nil {
		t.Fatalf("expected exit 0, got %v", err)
	}
	// A first sight of an open bead is a seed: no comment, only the
	// last-firing marker.
	if len(spy.created) != 0 || len(spy.commented) != 0 || len(spy.updated) != 1 || len(spy.updated[0].metadata) != 1 || spy.updated[0].metadata[metaLastFiringAt] == "" {
		t.Fatalf("expected only a last-firing marker write: created=%d updated=%+v commented=%d", len(spy.created), spy.updated, len(spy.commented))
	}
}

func TestRunProbePartialWhenOneSubcheckFails(t *testing.T) {
	cmd, _ := testCmd()
	opts := baseOpts(t)
	opts.alertmanagerURL = "http://example.invalid"
	opts.haveQueueDepth = true
	opts.queueDepth = 60
	opts.haveBacklog = true
	opts.backlog = 60
	spy := &spyDeps{
		fetchAlertsFn: func(ctx context.Context, opts runOptions) ([]grafanaAlert, error) {
			return nil, errUnreachable
		},
	}
	// Seed a prior snapshot so a doubled reading would have been a drift
	// finding under the deleted check (pg2-7729r): it must stay quiet now.
	if err := saveSnapshot(opts.snapshotPath, snapshot{QueueDepth: 20, Backlog: 20}); err != nil {
		t.Fatal(err)
	}
	err := runProbe(cmd, opts, spy.toRunDeps(time.Now()))
	if exitCodeOf(t, err) != 5 {
		t.Fatalf("expected exit 5 (partial), got err=%v", err)
	}
	// binary-hash was never configured either, but the run still proceeded
	// on the queue/backlog reading that DID run (it counts as a sub-check
	// that ran, so this is a partial, not a total failure) and records it,
	// without filing anything for it.
	if len(spy.created) != 0 {
		t.Fatalf("a queue-depth/backlog jump must not file an issue, got %d: %+v", len(spy.created), spy.created)
	}
	snap, _ := loadSnapshot(opts.snapshotPath)
	if snap.QueueDepth != 60 || snap.Backlog != 60 {
		t.Fatalf("expected both readings persisted, got %+v", snap)
	}
}

var errUnreachable = &testError{"grafana unreachable"}

type testError struct{ msg string }

func (e *testError) Error() string { return e.msg }

func TestRunProbeBacklogAloneIsRecordedNotEscalated(t *testing.T) {
	cmd, _ := testCmd()
	opts := baseOpts(t)
	opts.haveBacklog = true
	opts.backlog = 60 // only --backlog; --queue-depth deliberately unset
	if err := saveSnapshot(opts.snapshotPath, snapshot{Backlog: 20, QueueDepth: 5}); err != nil {
		t.Fatal(err)
	}
	spy := &spyDeps{}
	if err := runProbe(cmd, opts, spy.toRunDeps(time.Now())); err != nil {
		t.Fatalf("expected exit 0, got %v", err)
	}
	if len(spy.created) != 0 {
		t.Fatalf("a backlog reading must not file an issue, got %+v", spy.created)
	}
	snap, _ := loadSnapshot(opts.snapshotPath)
	if snap.QueueDepth != 5 || snap.Backlog != 60 {
		t.Fatalf("queue-depth must be preserved and backlog updated, got %+v", snap)
	}
}

func TestRunProbeBacklogFromStatus(t *testing.T) {
	cmd, _ := testCmd()
	opts := baseOpts(t)
	opts.backlogFromStatus = true
	if err := saveSnapshot(opts.snapshotPath, snapshot{Backlog: 20}); err != nil {
		t.Fatal(err)
	}
	spy := &spyDeps{backlogResult: 80}
	if err := runProbe(cmd, opts, spy.toRunDeps(time.Now())); err != nil {
		t.Fatalf("expected exit 0, got %v", err)
	}
	if len(spy.created) != 0 {
		t.Fatalf("a backlog reading must not file an issue, got %+v", spy.created)
	}
	snap, _ := loadSnapshot(opts.snapshotPath)
	if snap.Backlog != 80 {
		t.Fatalf("expected snapshot backlog 80, got %d", snap.Backlog)
	}
}

func TestRunProbeBacklogFromStatusFailureIsDegraded(t *testing.T) {
	cmd, _ := testCmd()
	opts := baseOpts(t)
	opts.backlogFromStatus = true
	opts.binaryPath = os.Args[0] // a readable file so one sub-check succeeds
	spy := &spyDeps{backlogErr: errUnreachable}
	err := runProbe(cmd, opts, spy.toRunDeps(time.Now()))
	if exitCodeOf(t, err) != 5 {
		t.Fatalf("expected exit 5 (partial), got %v", err)
	}
}

func TestParseBacklog(t *testing.T) {
	got, err := parseBacklog([]byte(`{"queues":[{"type":"a","depth":3},{"type":"b","depth":4}]}`))
	if err != nil || got != 7 {
		t.Fatalf("got %d, %v; want 7", got, err)
	}
	if got, err := parseBacklog([]byte(`{"queues":[]}`)); err != nil || got != 0 {
		t.Fatalf("empty queues: got %d, %v", got, err)
	}
	if _, err := parseBacklog([]byte(`{}`)); err == nil {
		t.Fatalf("missing queues must error")
	}
	if _, err := parseBacklog([]byte(`not json`)); err == nil {
		t.Fatalf("bad json must error")
	}
}

// The full registered set, in order (registeredRuleUIDs' comment says why each
// uid is in it). pg2-p93c0 / pg2-o6z19: the probe watches the rule that
// replaced the deleted aggregate backlog rule, so a stalled queue still reaches
// the escalation flow. pg2-fp65l: and the slow-growth rule beside it.
func TestRegisteredRuleUIDsTrackAlertRules(t *testing.T) {
	want := []string{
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
	if strings.Join(registeredRuleUIDs, ",") != strings.Join(want, ",") {
		t.Fatalf("registeredRuleUIDs = %v, want %v", registeredRuleUIDs, want)
	}
}

// pg2-fp65l: a firing pg-router-queue-slow-growth instance (the per-type rule
// pg2-53n39 added) becomes a bead through the default registered set. The real
// Alertmanager fetch passes it, and the probe files one bead labeled "escalated"
// only, for the triager, keyed by the alert's fingerprint. A rule set without
// the uid, which is what a deployment's own --rule-uid list that omits it
// scans, files nothing.
func TestRegisteredRuleUIDsFileQueueSlowGrowthBead(t *testing.T) {
	srv := newAlertServer(t, `[{"labels":{"rule_uid":"pg-router-queue-slow-growth","severity":"warning","type":"drain.pg2"},"startsAt":"2026-10-05T09:00:00Z","status":{"state":"active"}}]`)
	defer srv.Close()
	const wantFP = "pg-router-queue-slow-growth|severity=warning,type=drain.pg2"
	without := slices.DeleteFunc(slices.Clone(registeredRuleUIDs), func(uid string) bool {
		return uid == "pg-router-queue-slow-growth"
	})

	for _, tc := range []struct {
		name     string
		ruleUIDs []string
		creates  int
	}{
		{"default registered set", registeredRuleUIDs, 1},
		{"set without the uid", without, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := episodeOpts(t)
			opts.alertmanagerURL = srv.URL
			opts.ruleUIDs = tc.ruleUIDs
			spy := &spyDeps{fetchAlertsFn: defaultRunDeps("").fetchAlerts}
			if err := tick(t, opts, spy, t0); err != nil {
				t.Fatal(err)
			}
			if len(spy.created) != tc.creates {
				t.Fatalf("created %d beads, want %d: %+v", len(spy.created), tc.creates, spy.created)
			}
			if tc.creates == 0 {
				return
			}
			if got := spy.created[0].labels; !slices.Equal(got, []string{"escalated"}) {
				t.Errorf("labels = %v, want [escalated]: the rule carries no escalation label", got)
			}
			if got := spy.created[0].metadata[metaFingerprint]; got != wantFP {
				t.Errorf("fingerprint = %q, want %q", got, wantFP)
			}
		})
	}
}

// The run verb scans registeredRuleUIDs when given no --rule-uid, and any
// --rule-uid replaces that whole default rather than adding to it. A
// deployment that passes its own list therefore scans a uid registered here
// only once its own list carries it too (pg2-fp65l).
func TestRunCmdRuleUIDFlagReplacesDefaults(t *testing.T) {
	cmd := newRunCmd()
	got, err := cmd.Flags().GetStringSlice("rule-uid")
	if err != nil || !slices.Equal(got, registeredRuleUIDs) {
		t.Fatalf("default --rule-uid = %v (err %v), want registeredRuleUIDs %v", got, err, registeredRuleUIDs)
	}
	if err := cmd.ParseFlags([]string{"--rule-uid", "pg-router-liveness-down"}); err != nil {
		t.Fatal(err)
	}
	got, err = cmd.Flags().GetStringSlice("rule-uid")
	if err != nil || !slices.Equal(got, []string{"pg-router-liveness-down"}) {
		t.Fatalf("--rule-uid pg-router-liveness-down gave %v (err %v), want only that uid", got, err)
	}
}

// TestRunProbeDedupSeesHumanLabeledBead reproduces pg2-dvkbh (2026-09-29:
// pg2-imr6o duplicated pg2-68005). The first bead for the fingerprint had
// gained the "human" label (and so was in neither the ready queue nor
// "escalated-work"); the next probe tick listed only ready beads, saw no
// match, and filed a second bead. The fake below models the two named
// queries faithfully: the ready-only triager query hides the parked bead,
// the dedup query shows it. No new bead MUST be created; a NEW EPISODE of
// the alert (startsAt moved, pg2-3tt2e) is recorded as a comment on the
// existing bead.
func TestRunProbeDedupSeesHumanLabeledBead(t *testing.T) {
	const fp = "pg-router-failure-rate|__alert_rule_uid__=pg-router-failure-rate,class=handler-error"
	parked := connectorIssue{
		ID:     "pg2-68005",
		Labels: []string{"escalated", "human"},
		Metadata: map[string]string{
			metaFingerprint:  fp,
			metaState:        "active",
			metaEpisodeCount: "0",
		},
	}
	fetch := func(ctx context.Context, opts runOptions) ([]grafanaAlert, error) {
		return []grafanaAlert{{
			RuleUID:  "pg-router-failure-rate",
			Labels:   map[string]string{"__alert_rule_uid__": "pg-router-failure-rate", "class": "handler-error"},
			State:    "active",
			StartsAt: started.Add(time.Hour), // a new episode vs the seeded state
		}}, nil
	}
	newSpy := func() *spyDeps {
		return &spyDeps{
			fetchAlertsFn: fetch,
			listEscalatedByQuery: map[string][]connectorIssue{
				"escalated-work":  nil, // ready --label escalated --exclude-label human
				defaultDedupQuery: {parked},
			},
		}
	}

	// Sanity: with the pre-fix (ready-only) query the probe cannot see the
	// parked bead and files a duplicate -- this is the bug.
	buggyCmd, _ := testCmd()
	buggyOpts := baseOpts(t)
	buggyOpts.alertmanagerURL = "http://example.invalid"
	buggyOpts.dedupQuery = "escalated-work"
	buggy := newSpy()
	if err := runProbe(buggyCmd, buggyOpts, buggy.toRunDeps(t0)); err != nil {
		t.Fatalf("expected exit 0, got %v", err)
	}
	if len(buggy.created) != 1 {
		t.Fatalf("test harness premise broken: ready-only query should reproduce the duplicate, created=%d", len(buggy.created))
	}

	// The fix: the default dedup query sees the human-labeled bead.
	cmd, _ := testCmd()
	opts := baseOpts(t)
	opts.alertmanagerURL = "http://example.invalid"
	seedAlertState(t, opts.snapshotPath, fp, alertState{LastStartsAt: started, Episodes: []time.Time{started}, LastNoted: t0})
	spy := newSpy()
	if err := runProbe(cmd, opts, spy.toRunDeps(t0)); err != nil {
		t.Fatalf("expected exit 0, got %v", err)
	}
	if len(spy.created) != 0 {
		t.Fatalf("a duplicate bead was created while a human-labeled bead held the fingerprint: %+v", spy.created)
	}
	if len(spy.commented) != 1 || spy.commented[0].id != "pg2-68005" {
		t.Fatalf("expected the new episode to be commented on pg2-68005, got %+v", spy.commented)
	}
	if len(spy.updated) != 1 || spy.updated[0].id != "pg2-68005" || spy.updated[0].metadata[metaEpisodeCount] != "2" {
		t.Fatalf("expected episode_count bumped to 2 on pg2-68005, got %+v", spy.updated)
	}
	if len(spy.listedQueries) != 1 || spy.listedQueries[0] != defaultDedupQuery {
		t.Fatalf("expected dedup to list through %q, got %v", defaultDedupQuery, spy.listedQueries)
	}
}

// TestRunCmdDedupQueryDefault pins the CLI default so a deployment that
// omits --dedup-query still dedups against every non-closed bead.
func TestRunCmdDedupQueryDefault(t *testing.T) {
	f := newRunCmd().Flags().Lookup("dedup-query")
	if f == nil {
		t.Fatalf("--dedup-query flag missing")
	}
	if f.DefValue != defaultDedupQuery || defaultDedupQuery == "escalated-work" {
		t.Fatalf("dedup-query default = %q (want %q, never the ready-only escalated-work)", f.DefValue, defaultDedupQuery)
	}
}

// probeTick runs one --backlog-from-status probe tick at the given fake time
// against a fake status source reporting depth, sharing snapshotPath across
// ticks like the real scheduled role does. It returns the issues the tick
// filed.
func probeTick(t *testing.T, snapshotPath string, at time.Time, depth int) int {
	t.Helper()
	cmd, _ := testCmd()
	opts := baseOpts(t)
	opts.snapshotPath = snapshotPath
	opts.backlogFromStatus = true
	spy := &spyDeps{backlogResult: depth}
	if err := runProbe(cmd, opts, spy.toRunDeps(at)); err != nil {
		t.Fatalf("tick at %s depth %d: unexpected error %v", at.Format(time.RFC3339), depth, err)
	}
	return len(spy.created)
}

// Replay of the periodic-sweep shape (pg2-ktbfk, from the pg2-1jx2x
// escalation): a burst is enqueued just before a probe tick, the tick samples
// it mid-drain (45), and it has drained (33 two minutes later, then 0) by the
// following ticks. No tick may escalate.
func TestReplayTransientDrainingSweepDoesNotEscalate(t *testing.T) {
	snap := filepath.Join(t.TempDir(), "snapshot.json")
	t0 := time.Date(2026, 9, 24, 15, 0, 0, 0, time.UTC)
	steps := []struct {
		after time.Duration
		depth int
	}{
		{0, 0},                                // quiet baseline tick
		{30*time.Minute + 14*time.Second, 45}, // first tick after the sweep enqueue: mid-drain
		{32 * time.Minute, 33},                // still draining two minutes later
		{60 * time.Minute, 0},                 // next scheduled tick: fully drained
		{90 * time.Minute, 0},
	}
	for _, s := range steps {
		if n := probeTick(t, snap, t0.Add(s.after), s.depth); n != 0 {
			t.Fatalf("draining sweep escalated at +%s depth %d (%d issues filed)", s.after, s.depth, n)
		}
	}
}

// The pg-router-probe backlog drift check was deleted (pg2-7729r, operator
// ruling on pg2-po4nj, option A): the 96 -> 156 and 38 -> 118 jumps that
// escalated on 2026-10-06..14 all self-cleared by the next reading, so no
// backlog reading may escalate any more, however it moves. This runs the real
// runProbe path with a persisted snapshot between ticks (the same path the
// scheduled role takes). It FAILS against the pre-deletion check, which filed
// an issue on the second tick of each pair, and on the flat high-band one.
func TestBacklogJumpDoesNotEscalate(t *testing.T) {
	for _, tc := range []struct {
		name         string
		first, again int
	}{
		{"96-to-156", 96, 156},
		{"38-to-118", 38, 118},
		{"growing", 45, 90},
		{"residual-plus-new-burst", 75, 150},
		{"flat-high", 300, 300},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snap := filepath.Join(t.TempDir(), "snapshot.json")
			t0 := time.Date(2026, 10, 6, 15, 0, 0, 0, time.UTC)
			if n := probeTick(t, snap, t0, 0); n != 0 {
				t.Fatalf("baseline tick filed %d issues", n)
			}
			if n := probeTick(t, snap, t0.Add(30*time.Minute), tc.first); n != 0 {
				t.Fatalf("first elevated tick filed %d issues", n)
			}
			if n := probeTick(t, snap, t0.Add(60*time.Minute), tc.again); n != 0 {
				t.Fatalf("backlog %d -> %d must not escalate, filed %d", tc.first, tc.again, n)
			}
			// The reading is still recorded: only the escalation is gone.
			if got, ok := loadSnapshot(snap); !ok || got.Backlog != tc.again {
				t.Fatalf("persisted snapshot = %+v ok=%v, want backlog %d", got, ok, tc.again)
			}
		})
	}
}

// Replay of the phase-locked cadence (pg2-3gqtw): the sweep and the probe tick
// are both 30-minute periods, a burst drains fully (~27 min) before the next
// one, and every tick samples a fresh burst shortly after it starts -- so each
// tick records a near-peak reading (70-77) against an elevated previous
// reading. A routine sweep repeated every tick must never escalate. The
// snapshot dir does not exist up front, as on a fresh host, so this also
// proves the persisted baseline actually exists between ticks.
func TestReplayPhaseLockedSweepEveryTickDoesNotEscalate(t *testing.T) {
	snap := filepath.Join(t.TempDir(), "state", "pg-router-probe", "snapshot.json")
	t0 := time.Date(2026, 10, 2, 12, 3, 0, 0, time.UTC)
	peaks := []int{0, 72, 75, 71, 77, 74, 77, 73, 76, 70, 77, 75}
	for i, depth := range peaks {
		at := t0.Add(time.Duration(i) * 30 * time.Minute)
		if n := probeTick(t, snap, at, depth); n != 0 {
			t.Fatalf("routine sweep tick %d (depth %d) escalated (%d issues filed)", i, depth, n)
		}
		got, ok := loadSnapshot(snap)
		if !ok || got.Backlog != depth {
			t.Fatalf("tick %d: persisted snapshot = %+v ok=%v, want backlog %d", i, got, ok, depth)
		}
	}
}

// A snapshot that cannot be persisted is a degraded run (exit 5), not just a
// stderr warning: it silently disables the drift checks (pg2-3gqtw).
func TestRunProbePersistFailureIsDegraded(t *testing.T) {
	cmd, stderr := testCmd()
	opts := baseOpts(t)
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	opts.snapshotPath = filepath.Join(blocker, "snapshot.json")
	opts.backlogFromStatus = true
	spy := &spyDeps{backlogResult: 3}
	err := runProbe(cmd, opts, spy.toRunDeps(time.Now()))
	if exitCodeOf(t, err) != 5 {
		t.Fatalf("expected exit 5 (partial) on a persist failure, got %v", err)
	}
	if !strings.Contains(stderr.String(), "failed to persist snapshot") {
		t.Fatalf("expected the persist warning on stderr, got %q", stderr.String())
	}
}

// writeBinary writes content to dir/name and returns its symlink-resolved
// path (t.TempDir() can itself sit behind a symlink, e.g. /var on macOS).
func writeBinary(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

// pg2-1jkai: the snapshot persists the symlink-resolved binary path next to
// the hash, and an unchanged binary files nothing.
func TestRunProbeBinaryHashPersistsResolvedPath(t *testing.T) {
	dir := t.TempDir()
	target := writeBinary(t, dir, "real-handler", "v1")
	link := filepath.Join(dir, "handler-link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	opts := baseOpts(t)
	opts.binaryPath = link
	spy := &spyDeps{}
	for i := 0; i < 2; i++ { // second run: same binary, must stay quiet
		cmd, _ := testCmd()
		if err := runProbe(cmd, opts, spy.toRunDeps(time.Now())); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}
	if len(spy.created) != 0 {
		t.Fatalf("unchanged binary must not file anything, got %+v", spy.created)
	}
	snap, ok := loadSnapshot(opts.snapshotPath)
	if !ok || snap.BinaryPath != target {
		t.Fatalf("snapshot path = %q (ok=%v), want resolved target %q", snap.BinaryPath, ok, target)
	}
}

// Table-driven end-to-end coverage of the non-store-path rules through
// runProbe (real hashing, real snapshot I/O, spy connector). Store-path
// decisions are covered exhaustively in TestCheckBinaryHash; /nix/store
// itself cannot be written here.
func TestRunProbeBinaryHashChange(t *testing.T) {
	cases := []struct {
		name        string
		oldSnapshot bool // seed a pre-pg2-1jkai snapshot with no binary_path
		deployAllow bool
		wantCreated int
	}{
		{"non-store path hash change alerts", false, false, 1},
		{"non-store path hash change allowed by deploy record", false, true, 0},
		{"old snapshot without path, non-store: falls back to alerting once", true, false, 1},
		{"old snapshot without path, deploy record allows", true, true, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			bin := writeBinary(t, dir, "handler", "v1")
			opts := baseOpts(t)
			opts.binaryPath = bin
			spy := &spyDeps{}
			if c.oldSnapshot {
				oldHash, err := hashFile(bin)
				if err != nil {
					t.Fatal(err)
				}
				raw := `{"version":1,"queue_depth":0,"backlog":0,"binary_hash":"` + oldHash + `","checked_at":"2026-09-01T00:00:00Z"}`
				if err := os.WriteFile(opts.snapshotPath, []byte(raw), 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				cmd, _ := testCmd()
				if err := runProbe(cmd, opts, spy.toRunDeps(time.Now())); err != nil {
					t.Fatalf("baseline run: %v", err)
				}
			}
			writeBinary(t, dir, "handler", "v2-changed")
			if c.deployAllow {
				newHash, err := hashFile(bin)
				if err != nil {
					t.Fatal(err)
				}
				opts.deployRecordPath = filepath.Join(dir, "deploys.txt")
				if err := os.WriteFile(opts.deployRecordPath, []byte(newHash+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cmd, _ := testCmd()
			if err := runProbe(cmd, opts, spy.toRunDeps(time.Now())); err != nil {
				t.Fatalf("run: %v", err)
			}
			if len(spy.created) != c.wantCreated {
				t.Fatalf("created %d beads, want %d: %+v", len(spy.created), c.wantCreated, spy.created)
			}
			// Either way the snapshot is re-baselined with hash AND path.
			snap, _ := loadSnapshot(opts.snapshotPath)
			wantHash, _ := hashFile(bin)
			if snap.BinaryHash != wantHash || snap.BinaryPath != bin {
				t.Fatalf("snapshot = %+v, want hash %s path %s", snap, wantHash, bin)
			}
		})
	}
}

// withProdThreshold applies the production --degraded-threshold default.
func withProdThreshold(opts runOptions) runOptions {
	opts.degradedThreshold = defaultDegradedThreshold
	return opts
}

// timeoutErr mimics the Grafana client's failure on a deadline expiry.
func timeoutErr() error {
	return fmt.Errorf("grafana: request: %w", context.DeadlineExceeded)
}

// runWithGrafanaErr drives one runProbe whose Grafana call fails with err
// and whose backlog sub-check succeeds, returning stderr and the error.
func runWithGrafanaErr(t *testing.T, opts runOptions, err error) (string, error) {
	t.Helper()
	cmd, stderr := testCmd()
	opts.alertmanagerURL = "http://example.invalid"
	opts.backlogFromStatus = true
	spy := &spyDeps{fetchAlertsFn: func(ctx context.Context, opts runOptions) ([]grafanaAlert, error) {
		return nil, err
	}}
	runErr := runProbe(cmd, opts, spy.toRunDeps(time.Now()))
	return stderr.String(), runErr
}

// TestRunProbeSingleDegradedRunIsLoggedNotReported is the pg2-zzf54 core
// acceptance: a sub-check that fails ONCE logs to stderr and exits 0, the
// counter is persisted in the snapshot, and only the threshold-th failure in
// a row exits 4.
func TestRunProbeSingleDegradedRunIsLoggedNotReported(t *testing.T) {
	opts := withProdThreshold(baseOpts(t))
	for run := 1; run < defaultDegradedThreshold; run++ {
		stderr, err := runWithGrafanaErr(t, opts, errUnreachable)
		if err != nil {
			t.Fatalf("run %d: expected exit 0 below the threshold, got %v", run, err)
		}
		if !strings.Contains(stderr, "sub-check degraded, not yet reported") || !strings.Contains(stderr, "grafana-alerts") {
			t.Fatalf("run %d: stderr must log the degraded sub-check, got:\n%s", run, stderr)
		}
		snap, ok := loadSnapshot(opts.snapshotPath)
		if !ok || snap.Degraded[grafanaAlertsKey] != run {
			t.Fatalf("run %d: Degraded[grafana-alerts] = %d (loaded=%v), want %d", run, snap.Degraded[grafanaAlertsKey], ok, run)
		}
	}
	_, err := runWithGrafanaErr(t, opts, errUnreachable)
	if exitCodeOf(t, err) != 5 {
		t.Fatalf("threshold-th consecutive failure must exit 5, got %v", err)
	}
	if !strings.Contains(err.Error(), "grafana-alerts") || !strings.Contains(err.Error(), "degraded 3 runs in a row") {
		t.Fatalf("exit error must name the sub-check and its streak, got %v", err)
	}
}

func TestRunProbeSuccessResetsDegradedStreak(t *testing.T) {
	opts := withProdThreshold(baseOpts(t))
	for range defaultDegradedThreshold - 1 {
		if _, err := runWithGrafanaErr(t, opts, errUnreachable); err != nil {
			t.Fatalf("expected exit 0 below the threshold, got %v", err)
		}
	}
	if _, err := runWithGrafanaErr(t, opts, nil); err != nil {
		t.Fatalf("clean run: expected exit 0, got %v", err)
	}
	if snap, _ := loadSnapshot(opts.snapshotPath); len(snap.Degraded) != 0 {
		t.Fatalf("a successful run must clear Degraded, got %v", snap.Degraded)
	}
	if _, err := runWithGrafanaErr(t, opts, errUnreachable); err != nil {
		t.Fatalf("failure after a reset must exit 0, got %v", err)
	}
	if snap, _ := loadSnapshot(opts.snapshotPath); snap.Degraded[grafanaAlertsKey] != 1 {
		t.Fatalf("streak must restart at 1, got %v", snap.Degraded)
	}
}

// TestRunProbeUnattemptedSubcheckKeepsItsStreak: an invocation that never
// runs a sub-check (no --grafana-url) must not erase the streak another
// invocation is accumulating, like every other snapshot field.
func TestRunProbeUnattemptedSubcheckKeepsItsStreak(t *testing.T) {
	opts := withProdThreshold(baseOpts(t))
	if err := saveSnapshot(opts.snapshotPath, snapshot{Degraded: map[string]int{grafanaAlertsKey: 2}}); err != nil {
		t.Fatal(err)
	}
	cmd, _ := testCmd()
	opts.backlogFromStatus = true // grafana NOT configured this run
	spy := &spyDeps{}
	if err := runProbe(cmd, opts, spy.toRunDeps(time.Now())); err != nil {
		t.Fatalf("expected exit 0, got %v", err)
	}
	if snap, _ := loadSnapshot(opts.snapshotPath); snap.Degraded[grafanaAlertsKey] != 2 {
		t.Fatalf("unattempted sub-check's streak must be preserved, got %v", snap.Degraded)
	}
}

func TestRunProbeDegradedThresholdOneReportsImmediately(t *testing.T) {
	opts := baseOpts(t)
	opts.degradedThreshold = 1
	_, err := runWithGrafanaErr(t, opts, errUnreachable)
	if exitCodeOf(t, err) != 5 {
		t.Fatalf("--degraded-threshold 1 must keep the immediate exit 5, got %v", err)
	}
}

// TestRunProbeRetriesTimedOutGrafanaCallOnce: a timed-out call is retried
// exactly once; when the retry succeeds the run is clean.
func TestRunProbeRetriesTimedOutGrafanaCallOnce(t *testing.T) {
	opts := withProdThreshold(baseOpts(t))
	opts.alertmanagerURL = "http://example.invalid"
	opts.backlogFromStatus = true
	cmd, stderr := testCmd()
	calls := 0
	spy := &spyDeps{fetchAlertsFn: func(ctx context.Context, opts runOptions) ([]grafanaAlert, error) {
		calls++
		if calls == 1 {
			return nil, timeoutErr()
		}
		return nil, nil
	}}
	if err := runProbe(cmd, opts, spy.toRunDeps(time.Now())); err != nil {
		t.Fatalf("expected exit 0, got %v", err)
	}
	if calls != 2 {
		t.Fatalf("a timed-out call must be retried exactly once, got %d calls", calls)
	}
	if strings.Contains(stderr.String(), "not yet reported") {
		t.Fatalf("a retry that succeeded is not a degraded run:\n%s", stderr.String())
	}
	if snap, _ := loadSnapshot(opts.snapshotPath); len(snap.Degraded) != 0 {
		t.Fatalf("Degraded must stay empty, got %v", snap.Degraded)
	}
}

// TestRunProbeRetryIsBounded: a call that times out on both attempts is
// tried exactly twice and counted as ONE degraded run.
func TestRunProbeRetryIsBounded(t *testing.T) {
	opts := withProdThreshold(baseOpts(t))
	opts.alertmanagerURL = "http://example.invalid"
	opts.backlogFromStatus = true
	cmd, _ := testCmd()
	calls := 0
	spy := &spyDeps{fetchAlertsFn: func(ctx context.Context, opts runOptions) ([]grafanaAlert, error) {
		calls++
		return nil, timeoutErr()
	}}
	if err := runProbe(cmd, opts, spy.toRunDeps(time.Now())); err != nil {
		t.Fatalf("one fully-failed run must exit 0, got %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected exactly 2 attempts, got %d", calls)
	}
	if snap, _ := loadSnapshot(opts.snapshotPath); snap.Degraded[grafanaAlertsKey] != 1 {
		t.Fatalf("a fully-failed call counts as ONE degraded run, got %v", snap.Degraded)
	}
}

// TestRunProbeDoesNotRetryNonTimeoutFailure: a Grafana that answered with an
// error is a real error, not host-load noise; it is not retried.
func TestRunProbeDoesNotRetryNonTimeoutFailure(t *testing.T) {
	opts := withProdThreshold(baseOpts(t))
	opts.alertmanagerURL = "http://example.invalid"
	opts.backlogFromStatus = true
	cmd, _ := testCmd()
	calls := 0
	spy := &spyDeps{fetchAlertsFn: func(ctx context.Context, opts runOptions) ([]grafanaAlert, error) {
		calls++
		return nil, errUnreachable
	}}
	_ = runProbe(cmd, opts, spy.toRunDeps(time.Now()))
	if calls != 1 {
		t.Fatalf("a non-timeout failure must not be retried, got %d calls", calls)
	}
}

// TestRunProbeBacklogTimeoutIsRetriedAndCounted covers the status call.
func TestRunProbeBacklogTimeoutIsRetriedAndCounted(t *testing.T) {
	opts := withProdThreshold(baseOpts(t))
	opts.backlogFromStatus = true
	opts.binaryPath = os.Args[0] // a readable file so one sub-check succeeds
	cmd, _ := testCmd()
	spy := &spyDeps{}
	deps := spy.toRunDeps(time.Now())
	calls := 0
	deps.fetchBacklog = func(ctx context.Context, opts runOptions) (int, error) {
		calls++
		return 0, fmt.Errorf("pg-router status --json: %w", context.DeadlineExceeded)
	}
	if err := runProbe(cmd, opts, deps); err != nil {
		t.Fatalf("one failed run must exit 0, got %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected one retry, got %d calls", calls)
	}
	if snap, _ := loadSnapshot(opts.snapshotPath); snap.Degraded[backlogDriftKey] != 1 {
		t.Fatalf("got %v", snap.Degraded)
	}
}

// TestFetchBacklogFromStatusDeadlineKillIsATimeout: a status child killed
// by the probe's own deadline is classified as a timeout (retryable).
func TestFetchBacklogFromStatusDeadlineKillIsATimeout(t *testing.T) {
	withFactory(t, "slow")
	opts := baseOpts(t)
	opts.pgRouterPath = "pg-router"
	opts.statusTimeout = 100 * time.Millisecond
	_, err := fetchBacklogFromStatus(context.Background(), opts)
	if err == nil || !isTimeout(err) {
		t.Fatalf("expected a timeout-classified error, got %v", err)
	}
}

func TestIsTimeout(t *testing.T) {
	if isTimeout(errUnreachable) || isTimeout(nil) {
		t.Fatalf("non-timeouts misclassified")
	}
	if !isTimeout(fmt.Errorf("wrapped: %w", context.DeadlineExceeded)) {
		t.Fatalf("wrapped deadline not classified")
	}
	if !isTimeout(&net.DNSError{IsTimeout: true}) {
		t.Fatalf("net.Error timeout not classified")
	}
}

// TestRunProbePersistFailureIgnoresThreshold: a snapshot that cannot be
// written exits 4 on its FIRST occurrence even at a high threshold.
func TestRunProbePersistFailureIgnoresThreshold(t *testing.T) {
	opts := baseOpts(t)
	opts.degradedThreshold = 99
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	opts.snapshotPath = filepath.Join(blocker, "snapshot.json")
	opts.backlogFromStatus = true
	cmd, _ := testCmd()
	spy := &spyDeps{}
	if err := runProbe(cmd, opts, spy.toRunDeps(time.Now())); exitCodeOf(t, err) != 5 {
		t.Fatalf("expected immediate exit 5, got %v", err)
	}
}

func TestRunCmdDegradedThresholdFlag(t *testing.T) {
	cmd := newRunCmd()
	f := cmd.Flags().Lookup("degraded-threshold")
	if f == nil || f.DefValue != "3" {
		t.Fatalf("--degraded-threshold must exist with default 3, got %+v", f)
	}
	cmd.SetArgs([]string{"--degraded-threshold", "0"})
	cmd.SetContext(context.Background())
	var out bytes.Buffer
	cmd.SetErr(&out)
	cmd.SetOut(&out)
	err := cmd.Execute()
	var ece *exitCodeError
	if !errors.As(err, &ece) || ece.code != 2 {
		t.Fatalf("--degraded-threshold 0 must be a usage error (exit 2), got %v", err)
	}
}

// recorderRuleFile and recorderLokiRuleFile are the pg-claude-code-recorder native rule files (the
// Prometheus rules, then the two Loki ruler rules), relative to this package.
const (
	recorderRuleFile     = "../../../pg-claude-code-recorder/alerting/rules.yaml"
	recorderLokiRuleFile = "../../../pg-claude-code-recorder/alerting/loki-rules.yaml"
)

// The recorder's rule uids (docket pg2-v77tsx, phase 7c) are registered exactly: the pg-ccrec-*
// entries of registeredRuleUIDs equal the uids of the rule file, in the file's order. The file lives
// in a sibling module, so a build that carries only this module (the nix go-tests sandbox) cannot see
// it; the test then checks the list against its own pinned twenty, and the flake check
// test-pg-claude-code-recorder-signals-registration compares the real file with run.go.
func TestRegisteredRuleUIDsMatchRecorderRuleFile(t *testing.T) {
	var registered []string
	for _, uid := range registeredRuleUIDs {
		if strings.HasPrefix(uid, "pg-ccrec-") {
			registered = append(registered, uid)
		}
	}
	if len(registered) != 22 {
		t.Fatalf("registered pg-ccrec uids = %d, want 22: %v", len(registered), registered)
	}
	for _, uid := range registered {
		if len(uid) > 40 {
			t.Fatalf("uid %q is over Grafana's 40-character cap", uid)
		}
	}
	prom, err := alertrules.ReadFile(recorderRuleFile)
	if errors.Is(err, os.ErrNotExist) {
		t.Skipf("rule file not in this build (%s); the signals-registration flake check covers it", recorderRuleFile)
	}
	if err != nil {
		t.Fatal(err)
	}
	loki, err := alertrules.ReadFile(recorderLokiRuleFile, alertrules.WithEngine("loki"))
	if err != nil {
		t.Fatal(err)
	}
	var fromFile []string
	for _, r := range append(prom, loki...) {
		fromFile = append(fromFile, r.UID)
	}
	if strings.Join(fromFile, ",") != strings.Join(registered, ",") {
		t.Fatalf("rule file uids = %v, registeredRuleUIDs pg-ccrec entries = %v", fromFile, registered)
	}
}

// gwmRuleFile is the pg-gwm alert rules file, relative to this package.
const gwmRuleFile = "../../../pg-gwm/grafana/alerting/alerts.yaml"

// gwmReaperRuleFile holds the reaper-stale rule alone.
const gwmReaperRuleFile = "../../../pg-gwm/grafana/alerting/alerts-reaper.yaml"

// The pg-gwm-* entries of registeredRuleUIDs equal the uids of the two pg-gwm rule files
// (alerts.yaml, then alerts-reaper.yaml), in order. The file lives in a sibling module, so a build that carries only this module
// (the nix go-tests sandbox) cannot see it and the test then checks the list's own pinned entry;
// the pg-gwm alert-rules flake check compares the real file with this list.
func TestRegisteredRuleUIDsMatchGwmRuleFile(t *testing.T) {
	var registered []string
	for _, uid := range registeredRuleUIDs {
		if strings.HasPrefix(uid, "pg-gwm-") {
			registered = append(registered, uid)
		}
	}
	if len(registered) != 7 {
		t.Fatalf("registered pg-gwm uids = %d, want 7: %v", len(registered), registered)
	}
	for _, uid := range registered {
		if len(uid) > 40 {
			t.Fatalf("uid %q is over Grafana's 40-character cap", uid)
		}
	}
	var fromFile []string
	for _, f := range []string{gwmRuleFile, gwmReaperRuleFile} {
		data, err := os.ReadFile(f)
		if errors.Is(err, os.ErrNotExist) {
			t.Skipf("rule file not in this build (%s); the pg-gwm alert-rules flake check covers it", f)
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(data), "\n") {
			if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "- uid: "); ok {
				fromFile = append(fromFile, strings.TrimSpace(rest))
			}
		}
	}
	if strings.Join(fromFile, ",") != strings.Join(registered, ",") {
		t.Fatalf("rule file uids = %v, registeredRuleUIDs pg-gwm entries = %v", fromFile, registered)
	}
}
