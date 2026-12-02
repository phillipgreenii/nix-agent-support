package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Subject: the alert pre-step framework (remediation.go) end to end through
// runProbe with an injected clock, a real snapshot file, a spy connector and
// injected collaborators: no launchd is ever touched.

const (
	remUID = "test-svc-down"
	remJob = "com.example.test-job"
)

var remT0 = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

func testRemediationRegistry() map[string]remediationSpec {
	return map[string]remediationSpec{
		remUID: {
			Job:    remJob,
			Kill:   true,
			Settle: 10 * time.Minute,
			Risk:   "medium",
			Requires: []remediationPredicate{
				{Name: "job-running", Check: func(rc remediationContext) bool { return rc.Job.Running }},
			},
		},
	}
}

type remHarness struct {
	t    *testing.T
	opts runOptions

	// firing controls whether the alert is returned; startsAt is its episode.
	firing   bool
	startsAt time.Time
	existing []connectorIssue

	run       remediationRun
	js        jobState
	jsErr     error
	applyKnow bool
	applyBusy bool
	wakeAgo   time.Duration
	wakeKnow  bool
	nilGuards bool

	calls [][]string
	logs  strings.Builder
}

func newRemHarness(t *testing.T) *remHarness {
	opts := baseOpts(t)
	opts.grafanaURL = "http://example.invalid"
	opts.stillFiringInterval = 6 * time.Hour
	opts.remediate = []string{remUID}
	opts.remediationRegistry = testRemediationRegistry()
	return &remHarness{
		t: t, opts: opts, firing: true, startsAt: remT0,
		js:        jobState{Loaded: true, Running: true, StartedAgo: time.Hour, Summary: "running pid 42"},
		applyKnow: true, wakeAgo: time.Hour, wakeKnow: true,
	}
}

func (h *remHarness) fingerprint() string {
	return checkGrafanaAlerts(h.alerts(true))[0].Fingerprint
}

func (h *remHarness) alerts(firing bool) []grafanaAlert {
	if !firing {
		return nil
	}
	return []grafanaAlert{{
		RuleUID: remUID, Labels: map[string]string{"__alert_rule_uid__": remUID},
		State: "active", StartsAt: h.startsAt, Values: "B=1",
	}}
}

func (h *remHarness) tick(at time.Time) *spyDeps {
	h.t.Helper()
	spy := &spyDeps{
		fetchAlertsFn: func(ctx context.Context, opts runOptions) ([]grafanaAlert, error) {
			return h.alerts(h.firing), nil
		},
		listEscalatedResult: h.existing,
	}
	deps := spy.toRunDeps(at)
	deps.remediate = func(ctx context.Context, argv []string, timeout time.Duration) remediationRun {
		h.calls = append(h.calls, append([]string{}, argv...))
		if timeout != remediationTimeout {
			h.t.Errorf("timeout = %v, want %v", timeout, remediationTimeout)
		}
		// Once per episode: the attempt MUST already be on disk.
		snap, ok := loadSnapshot(h.opts.snapshotPath)
		rec := snap.Alerts[h.fingerprint()].Remediation
		if !ok || rec == nil || rec.AttemptedAt.IsZero() || rec.Action == "" {
			h.t.Errorf("attempt not persisted before the run: %+v", rec)
		}
		return h.run
	}
	if !h.nilGuards {
		deps.remediation = remediationGuards{
			domain: "gui/501",
			jobState: func(ctx context.Context, job string) (jobState, error) {
				if job != remJob {
					h.t.Errorf("jobState job = %q", job)
				}
				return h.js, h.jsErr
			},
			applyInProgress: func() (bool, bool) { return h.applyBusy, h.applyKnow },
			sinceWake:       func() (time.Duration, bool) { return h.wakeAgo, h.wakeKnow },
		}
	}
	cmd, stderr := testCmd()
	if err := runProbe(cmd, h.opts, deps); err != nil {
		h.t.Fatalf("runProbe: %v", err)
	}
	h.logs.WriteString(stderr.String())
	return spy
}

func (h *remHarness) record() *remediationRecord {
	snap, _ := loadSnapshot(h.opts.snapshotPath)
	return snap.Alerts[h.fingerprint()].Remediation
}

func TestRegistryShippedEmptyAndValid(t *testing.T) {
	if len(remediationRegistry) != 0 {
		t.Fatalf("the framework change enables no rule, got %d rows", len(remediationRegistry))
	}
	if p := validateRegistry(remediationRegistry); len(p) != 0 {
		t.Fatalf("registry problems: %v", p)
	}
}

func TestValidateRegistryCatchesBadRows(t *testing.T) {
	ok := remediationSpec{Job: remJob, Settle: time.Minute, Risk: "low", Requires: []remediationPredicate{{Name: "p", Check: func(remediationContext) bool { return true }}}}
	if p := validateRegistry(map[string]remediationSpec{remUID: ok}); len(p) != 0 {
		t.Fatalf("a good row has problems: %v", p)
	}
	cases := map[string]func(s remediationSpec) remediationSpec{
		"no settle":       func(s remediationSpec) remediationSpec { s.Settle = 0; return s },
		"no precondition": func(s remediationSpec) remediationSpec { s.Requires = nil; return s },
		"label shaped":    func(s remediationSpec) remediationSpec { s.Job = "gui/501/x"; return s },
		"argument shaped": func(s remediationSpec) remediationSpec { s.Job = "-k"; return s },
		"no risk":         func(s remediationSpec) remediationSpec { s.Risk = ""; return s },
	}
	for name, mut := range cases {
		if p := validateRegistry(map[string]remediationSpec{remUID: mut(ok)}); len(p) == 0 {
			t.Errorf("%s: no problem reported", name)
		}
	}
	if p := validateRegistry(map[string]remediationSpec{"pg-conn-github-auth-failing": ok}); len(p) == 0 {
		t.Error("a denied uid in the registry must be reported")
	}
}

func TestDenySet(t *testing.T) {
	for _, uid := range []string{
		"pg-conn-jira-auth-failing", "pg-conn-github-auth-failing", "pg-repo-runner-tips-stale",
		"pg-ccrec-blocked-no-space", "pg-ccrec-wal-large", "loki-ingest-down", "pg-router-role-paused-long",
		"pg-router-liveness-down", "pg-ccrec-data-loss", "pg-ccrec-doctor-mismatch", "pg-ccrec-field-type-mismatch",
		"pg-ccrec-schema-rebuild-required", "pg-ccrec-format-drift", "pg-ccrec-crash-share",
		"pg-ccrec-heartbeat-stale", "pg-ccrec-loop-stalled", "host-ssh-cert-expiring", "low-disk-gate",
	} {
		if !isRemediationDenied(uid) {
			t.Errorf("%s must be denied", uid)
		}
	}
	for _, uid := range []string{"pg-conn-jira-daemon-down", "pg-conn-jira-query-stale", "pg-ccrec-daemon-down", remUID} {
		if isRemediationDenied(uid) {
			t.Errorf("%s must not be denied", uid)
		}
	}
}

func TestStartupValidation(t *testing.T) {
	opts := runOptions{remediationRegistry: testRemediationRegistry()}
	if err := validateRemediation(opts); err != nil {
		t.Fatalf("no --remediate must pass: %v", err)
	}
	opts.remediate = []string{remUID}
	if err := validateRemediation(opts); err != nil {
		t.Fatalf("a registered uid must pass: %v", err)
	}
	opts.remediate = []string{"not-in-registry"}
	if err := validateRemediation(opts); err == nil {
		t.Fatal("an unknown uid must be a startup error")
	}
	opts.remediate = []string{"pg-conn-jira-auth-failing"}
	opts.remediationRegistry["pg-conn-jira-auth-failing"] = remediationSpec{}
	if err := validateRemediation(opts); err == nil || !strings.Contains(err.Error(), "deny") {
		t.Fatalf("a denied uid must be a startup error naming the deny set, got %v", err)
	}
}

func TestRunCmdRejectsUnknownAndDeniedUIDs(t *testing.T) {
	for _, uid := range []string{"pg-conn-jira-query-stale", "pg-router-liveness-down"} {
		cmd := newRunCmd()
		cmd.SetArgs([]string{"--remediate", uid, "--snapshot-path", filepath.Join(t.TempDir(), "s.json")})
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		err := cmd.Execute()
		if err == nil {
			t.Fatalf("--remediate %s must fail at startup (the shipped registry has no rows)", uid)
		}
		if got := exitCodeOf(t, err); got != 2 {
			t.Errorf("--remediate %s: exit %d, want 2 (usage error)", uid, got)
		}
	}
}

func TestSpecCommandIsFixedArgv(t *testing.T) {
	s := remediationSpec{Job: remJob}
	if got := strings.Join(s.command("gui/501"), " "); got != "launchctl kickstart gui/501/"+remJob {
		t.Errorf("kickstart argv = %q", got)
	}
	s.Kill = true
	if got := strings.Join(s.command("gui/501"), " "); got != "launchctl kickstart -k gui/501/"+remJob {
		t.Errorf("kickstart -k argv = %q", got)
	}
}

func TestRemediationDisabledByDefault(t *testing.T) {
	h := newRemHarness(t)
	h.opts.remediate = nil
	spy := h.tick(remT0.Add(time.Minute))
	if len(h.calls) != 0 {
		t.Fatalf("remediation ran without --remediate: %v", h.calls)
	}
	if len(spy.created) != 1 || strings.Contains(spy.created[0].body, "Remediation (automatic") {
		t.Fatalf("expected a plain bead, got %+v", spy.created)
	}
	if h.record() != nil {
		t.Fatal("no remediation record may be written when disabled")
	}
}

func TestRemediationOnlyForOptedInUID(t *testing.T) {
	h := newRemHarness(t)
	h.opts.remediationRegistry["other-svc-down"] = h.opts.remediationRegistry[remUID]
	// The registry holds the row, but --remediate names only another uid.
	h.opts.remediate = []string{"other-svc-down"}
	spy := h.tick(remT0.Add(time.Minute))
	if len(h.calls) != 0 || len(spy.created) != 1 {
		t.Fatalf("calls=%v created=%d", h.calls, len(spy.created))
	}
}

func TestOncePerEpisodeAttemptSettleThenBead(t *testing.T) {
	h := newRemHarness(t)

	// Tick 1: guards pass, the argv runs once, no bead yet.
	spy := h.tick(remT0.Add(time.Minute))
	if len(h.calls) != 1 || strings.Join(h.calls[0], " ") != "launchctl kickstart -k gui/501/"+remJob {
		t.Fatalf("calls = %v", h.calls)
	}
	if len(spy.created) != 0 {
		t.Fatalf("no bead while settling: %+v", spy.created)
	}
	rec := h.record()
	if rec == nil || rec.Outcome != "" || rec.Job != remJob || rec.Action != "kickstart -k" || rec.Before != "running pid 42" {
		t.Fatalf("record = %+v", rec)
	}

	// Tick 2: inside the settle delay -> nothing, no second run.
	spy = h.tick(remT0.Add(5 * time.Minute))
	if len(h.calls) != 1 || len(spy.created) != 0 {
		t.Fatalf("settling tick: calls=%d created=%d", len(h.calls), len(spy.created))
	}

	// Tick 3: after the settle delay, still firing with the same startsAt.
	h.js.Summary = "running pid 43"
	spy = h.tick(remT0.Add(15 * time.Minute))
	if len(h.calls) != 1 {
		t.Fatalf("a second attempt ran in the same episode: %v", h.calls)
	}
	if len(spy.created) != 1 {
		t.Fatalf("expected the bead after the settle delay, got %d", len(spy.created))
	}
	body := spy.created[0].body
	for _, want := range []string{"Remediation (automatic attempt by pg-router-probe)", "Action: kickstart -k " + remJob, "still firing after 10m0s", "Job before: running pid 42", "Job after: running pid 43", "job-running=pass"} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
	md := spy.created[0].metadata
	if md[metaRemediationAction] != "kickstart -k" || md[metaRemediationOutcome] != outcomeStillFiring || md[metaRemediationAt] == "" {
		t.Errorf("metadata = %v", md)
	}

	// Later ticks never run it again for the episode.
	h.existing = []connectorIssue{{ID: "zr-new", Labels: []string{"escalated"}, Metadata: spy.created[0].metadata}}
	h.tick(remT0.Add(30 * time.Minute))
	h.tick(remT0.Add(10 * time.Hour))
	if len(h.calls) != 1 {
		t.Fatalf("calls = %v", h.calls)
	}

	// Every decision reached the log as a structured line.
	for _, want := range []string{`"event":"attempt"`, `"event":"ran"`, `"event":"outcome"`, `"rule_uid":"` + remUID + `"`, `"job":"` + remJob + `"`} {
		if !strings.Contains(h.logs.String(), want) {
			t.Errorf("log lacks %s:\n%s", want, h.logs.String())
		}
	}
}

func TestRemediationResolvedFilesNoBead(t *testing.T) {
	h := newRemHarness(t)
	h.tick(remT0.Add(time.Minute))
	h.firing = false
	spy := h.tick(remT0.Add(15 * time.Minute))
	if len(spy.created) != 0 || len(spy.commented) != 0 {
		t.Fatalf("a resolved alert files nothing: %+v", spy)
	}
	rec := h.record()
	if rec == nil || rec.Outcome != outcomeResolved {
		t.Fatalf("record = %+v", rec)
	}
	snap, _ := loadSnapshot(h.opts.snapshotPath)
	if len(snap.RemediationSuccesses[remUID]) != 1 {
		t.Fatalf("successes = %v", snap.RemediationSuccesses)
	}
	if !strings.Contains(h.logs.String(), `"outcome":"resolved"`) {
		t.Errorf("resolution not logged:\n%s", h.logs.String())
	}
}

func TestRemediationNotResolvedBeforeSettleOrWhenAlertsUnreadable(t *testing.T) {
	h := newRemHarness(t)
	h.tick(remT0.Add(time.Minute))
	h.firing = false
	h.tick(remT0.Add(3 * time.Minute)) // inside the settle delay
	if rec := h.record(); rec == nil || rec.Outcome != "" {
		t.Fatalf("resolved too early: %+v", rec)
	}
	// An unreachable alert source is not "resolved".
	spy := &spyDeps{fetchAlertsFn: func(ctx context.Context, opts runOptions) ([]grafanaAlert, error) {
		return nil, context.Canceled
	}}
	cmd, _ := testCmd()
	_ = runProbe(cmd, h.opts, spy.toRunDeps(remT0.Add(time.Hour)))
	if rec := h.record(); rec == nil || rec.Outcome != "" {
		t.Fatalf("an unreadable alert source resolved the attempt: %+v", rec)
	}
}

func TestRemediationTimeoutCountsAsAttemptAndFilesNextTick(t *testing.T) {
	h := newRemHarness(t)
	h.run = remediationRun{TimedOut: true, ExitCode: -1}
	spy := h.tick(remT0.Add(time.Minute))
	if len(h.calls) != 1 || len(spy.created) != 0 {
		t.Fatalf("calls=%d created=%d", len(h.calls), len(spy.created))
	}
	spy = h.tick(remT0.Add(2 * time.Minute)) // well inside the settle delay
	if len(h.calls) != 1 {
		t.Fatalf("a timed-out attempt ran twice: %v", h.calls)
	}
	if len(spy.created) != 1 || spy.created[0].metadata[metaRemediationOutcome] != outcomeTimedOut || !strings.Contains(spy.created[0].body, "Outcome: timed_out") {
		t.Fatalf("expected a timed_out bead, got %+v", spy.created)
	}
}

func TestRemediationFailedRunIsRecordedAsDetail(t *testing.T) {
	h := newRemHarness(t)
	h.run = remediationRun{ExitCode: 113, Output: "Could not find service"}
	h.tick(remT0.Add(time.Minute))
	spy := h.tick(remT0.Add(12 * time.Minute))
	if len(spy.created) != 1 || !strings.Contains(spy.created[0].body, "Detail: exit 113: Could not find service") {
		t.Fatalf("created = %+v", spy.created)
	}
}

func TestGuardFailuresSkipAndFileBead(t *testing.T) {
	cases := []struct {
		name  string
		setup func(h *remHarness)
		guard string
	}{
		{"apply marker unknown", func(h *remHarness) { h.applyKnow = false }, "apply-marker-unknown"},
		{"apply in progress", func(h *remHarness) { h.applyBusy = true }, "apply-in-progress"},
		{"wake unknown", func(h *remHarness) { h.wakeKnow = false }, "wake-unknown"},
		{"job state error", func(h *remHarness) { h.jsErr = context.DeadlineExceeded }, "job-state-error"},
		{"job recently started", func(h *remHarness) { h.js.StartedAgo = 5 * time.Minute }, "job-recently-started"},
		{"job exited nonzero", func(h *remHarness) { h.js.LastExit = 78 }, "job-crash-looping"},
		{"job restarting often", func(h *remHarness) { h.js.StartsLastHour = 3 }, "job-crash-looping"},
		{"precondition false", func(h *remHarness) { h.js.Running = false }, "precondition:job-running"},
		{"no episode identity", func(h *remHarness) { h.startsAt = time.Time{} }, "episode-identity"},
		{"no collaborators wired", func(h *remHarness) { h.nilGuards = true }, "apply-marker-unknown"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newRemHarness(t)
			c.setup(h)
			spy := h.tick(remT0.Add(time.Minute))
			if len(h.calls) != 0 {
				t.Fatalf("the argv ran despite a failed guard: %v", h.calls)
			}
			if len(spy.created) != 1 {
				t.Fatalf("a failed guard files the bead as before, got %d", len(spy.created))
			}
			want := outcomeSkippedPrefix + c.guard
			if got := spy.created[0].metadata[metaRemediationOutcome]; got != want {
				t.Errorf("outcome = %q, want %q", got, want)
			}
			if !strings.Contains(spy.created[0].body, "Outcome: "+want) || !strings.Contains(spy.created[0].body, c.guard+"=fail") {
				t.Errorf("body lacks the skip record:\n%s", spy.created[0].body)
			}
			if got := spy.created[0].metadata[metaRemediationAction]; got != "none" {
				t.Errorf("action = %q, want none", got)
			}
			if !strings.Contains(h.logs.String(), `"event":"skip"`) {
				t.Errorf("skip not logged:\n%s", h.logs.String())
			}
		})
	}
}

func TestRecentWakeDefersWithoutRecording(t *testing.T) {
	h := newRemHarness(t)
	h.wakeAgo = 3 * time.Minute
	spy := h.tick(remT0.Add(time.Minute))
	if len(h.calls) != 0 || len(spy.created) != 0 {
		t.Fatalf("calls=%d created=%d", len(h.calls), len(spy.created))
	}
	if h.record() != nil {
		t.Fatal("a wake deferral must write no state (it does not count against grace)")
	}
	h.wakeAgo = time.Hour
	h.tick(remT0.Add(10 * time.Minute))
	if len(h.calls) != 1 {
		t.Fatalf("the attempt should run once the wake window passed, calls=%d", len(h.calls))
	}
}

func TestJobNotLoadedIsRecordedNoOp(t *testing.T) {
	h := newRemHarness(t)
	h.js = jobState{Loaded: false}
	spy := h.tick(remT0.Add(time.Minute))
	if len(h.calls) != 0 || len(spy.created) != 1 {
		t.Fatalf("calls=%d created=%d", len(h.calls), len(spy.created))
	}
	if got := spy.created[0].metadata[metaRemediationOutcome]; got != outcomeNotFound {
		t.Errorf("outcome = %q, want %q", got, outcomeNotFound)
	}
}

func TestPerJobBrakeAcrossEpisodes(t *testing.T) {
	h := newRemHarness(t)
	h.tick(remT0.Add(time.Minute))
	h.tick(remT0.Add(15 * time.Minute)) // bead filed
	h.existing = nil                    // the bead is closed; the alert refires
	h.startsAt = remT0.Add(2 * time.Hour)
	spy := h.tick(remT0.Add(2*time.Hour + time.Minute))
	if len(h.calls) != 1 {
		t.Fatalf("a second episode inside the 6h brake ran the argv: %v", h.calls)
	}
	if len(spy.created) != 1 || spy.created[0].metadata[metaRemediationOutcome] != outcomeSkippedPrefix+"job-brake" {
		t.Fatalf("created = %+v", spy.created)
	}

	// After the cooldown a new episode may be remediated again.
	h.existing = nil
	h.startsAt = remT0.Add(8 * time.Hour)
	h.tick(remT0.Add(8*time.Hour + time.Minute))
	if len(h.calls) != 2 {
		t.Fatalf("calls after the cooldown = %d, want 2", len(h.calls))
	}
}

func TestRecurringSuccessFilesBeadInsteadOfRemediating(t *testing.T) {
	h := newRemHarness(t)
	now := remT0.Add(time.Minute)
	if err := saveSnapshot(h.opts.snapshotPath, snapshot{RemediationSuccesses: map[string][]time.Time{
		remUID: {now.Add(-6 * 24 * time.Hour), now.Add(-3 * 24 * time.Hour), now.Add(-time.Hour)},
	}}); err != nil {
		t.Fatal(err)
	}
	spy := h.tick(now)
	if len(h.calls) != 0 || len(spy.created) != 1 {
		t.Fatalf("calls=%d created=%d", len(h.calls), len(spy.created))
	}
	if !strings.Contains(spy.created[0].body, "recurring, self-healed by remediation") {
		t.Errorf("body lacks the recurring note:\n%s", spy.created[0].body)
	}

	// Two successes only: remediation still runs.
	h2 := newRemHarness(t)
	if err := saveSnapshot(h2.opts.snapshotPath, snapshot{RemediationSuccesses: map[string][]time.Time{
		remUID: {now.Add(-3 * 24 * time.Hour), now.Add(-time.Hour)},
	}}); err != nil {
		t.Fatal(err)
	}
	h2.tick(now)
	if len(h2.calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(h2.calls))
	}
}

func TestSuccessOlderThanSevenDaysDoesNotCount(t *testing.T) {
	h := newRemHarness(t)
	now := remT0.Add(time.Minute)
	if err := saveSnapshot(h.opts.snapshotPath, snapshot{RemediationSuccesses: map[string][]time.Time{
		remUID: {now.Add(-9 * 24 * time.Hour), now.Add(-8 * 24 * time.Hour), now.Add(-7*24*time.Hour - time.Second)},
	}}); err != nil {
		t.Fatal(err)
	}
	h.tick(now)
	if len(h.calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(h.calls))
	}
}

func TestUnpersistableSnapshotDisablesRemediation(t *testing.T) {
	h := newRemHarness(t)
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.opts.snapshotPath = filepath.Join(blocker, "snapshot.json") // parent is a file
	spy := &spyDeps{fetchAlertsFn: func(ctx context.Context, opts runOptions) ([]grafanaAlert, error) { return h.alerts(true), nil }}
	deps := spy.toRunDeps(remT0.Add(time.Minute))
	deps.remediate = func(ctx context.Context, argv []string, timeout time.Duration) remediationRun {
		t.Error("the argv ran although the attempt could not be recorded")
		return remediationRun{}
	}
	deps.remediation = remediationGuards{
		domain:          "gui/501",
		jobState:        func(context.Context, string) (jobState, error) { return h.js, nil },
		applyInProgress: func() (bool, bool) { return false, true },
		sinceWake:       func() (time.Duration, bool) { return time.Hour, true },
	}
	cmd, _ := testCmd()
	_ = runProbe(cmd, h.opts, deps) // exit 5 (snapshot-persist) is expected
	if len(spy.created) != 1 {
		t.Fatalf("the bead is still filed, got %d", len(spy.created))
	}
}

func TestSettledRecordCommentsOnAlreadyOpenBead(t *testing.T) {
	h := newRemHarness(t)
	fp := h.fingerprint()
	rec := &remediationRecord{
		RuleUID: remUID, StartsAt: h.startsAt, AttemptedAt: remT0, Action: "kickstart -k", Job: remJob,
		Settle: "10m0s", Outcome: outcomeStillFiring, Guards: []string{"job-running=pass"},
	}
	if err := saveSnapshot(h.opts.snapshotPath, snapshot{Alerts: map[string]alertState{fp: {
		LastStartsAt: h.startsAt, Episodes: []time.Time{h.startsAt}, LastNoted: remT0, Remediation: rec,
	}}}); err != nil {
		t.Fatal(err)
	}
	h.existing = []connectorIssue{{ID: "zr-9", Labels: []string{"escalated"}, Metadata: map[string]string{
		metaFingerprint: fp, metaState: "active", metaEpisodeCount: "1",
	}}}
	spy := h.tick(remT0.Add(time.Minute))
	if len(spy.created) != 0 || len(h.calls) != 0 {
		t.Fatalf("created=%d calls=%d", len(spy.created), len(h.calls))
	}
	if len(spy.commented) != 1 || spy.commented[0].id != "zr-9" || !strings.Contains(spy.commented[0].body, "Action: kickstart -k "+remJob) {
		t.Fatalf("commented = %+v", spy.commented)
	}
	if len(spy.updated) != 1 || spy.updated[0].metadata[metaRemediationOutcome] != outcomeStillFiring {
		t.Fatalf("updated = %+v", spy.updated)
	}
	// Reported once only.
	spy = h.tick(remT0.Add(2 * time.Minute))
	if len(spy.commented) != 0 {
		t.Fatalf("the remediation comment repeated: %+v", spy.commented)
	}
}

func TestPrunedStateKeepsRecentRemediationRecord(t *testing.T) {
	now := remT0
	st := map[string]alertState{
		"fp-a": {Remediation: &remediationRecord{StartsAt: now.Add(-time.Hour)}},
		"fp-b": {Remediation: &remediationRecord{StartsAt: now.Add(-9 * 24 * time.Hour)}},
	}
	got := pruneAlertStates(st, now)
	if _, ok := got["fp-a"]; !ok {
		t.Error("a recent record must survive pruning (once-per-episode)")
	}
	if _, ok := got["fp-b"]; ok {
		t.Error("an old record must be pruned")
	}
}

func TestDefaultRunDepsWireRealRemediateWithUnknownGuards(t *testing.T) {
	d := defaultRunDeps("backend")
	if d.remediate == nil {
		t.Fatal("remediate is not wired")
	}
	if d.remediation.applyInProgress != nil || d.remediation.sinceWake != nil || d.remediation.jobState != nil {
		t.Fatal("no marker is identified yet: the guards MUST default to unknown (nil)")
	}
	if !strings.HasPrefix(d.remediation.domain, "gui/") {
		t.Errorf("domain = %q", d.remediation.domain)
	}
}

func TestDefaultRemediateRunsArgvThroughRunnerWithTimeout(t *testing.T) {
	withFactory(t, "update_ok")
	res := defaultRemediate(context.Background(), []string{"launchctl", "kickstart", "gui/1/x"}, remediationTimeout)
	if res.ExitCode != 0 || res.TimedOut {
		t.Fatalf("res = %+v", res)
	}
	calls := currentFake.Calls()
	if len(calls) != 1 || calls[0].Name != "launchctl" || !slices.Equal(calls[0].Args, []string{"kickstart", "gui/1/x"}) || calls[0].Timeout != remediationTimeout {
		t.Fatalf("calls = %+v", calls)
	}
}
