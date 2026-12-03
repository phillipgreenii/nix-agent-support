// remediation.go: the alert pre-step. Before a bead is filed for a firing
// alert, the probe MAY run one safe, idempotent, fixed-argv action (a
// launchctl kickstart of a job this deployment owns) once per episode and
// file the bead only if the alert is still firing after a settle delay.
//
// Contract (all RFC 2119 words are binding on this file):
//
//   - Remediation is disabled by default. A rule is remediated only when its
//     uid is BOTH in the registry (remediationRegistry) AND passed with
//     --remediate. A uid that is passed but unknown, or that is in the deny
//     set, is a startup error (validateRemediation).
//   - The deny set is checked first (isRemediationDenied): credentials and
//     git auth, disk and space, the router and the repo runner, integrity
//     and crash rules. A registry row whose uid is denied never runs.
//   - An episode is the fingerprint plus the alert's startsAt. The attempt is
//     written to the snapshot BEFORE the argv runs, so a crash or a timeout
//     still counts as the one attempt, across probe restarts too.
//   - The argv is fixed and runs without a shell; the launchd label comes
//     from the registry row, never from an alert label.
//   - The action runs through runDeps.remediate (hard timeout, 30 s) and the
//     environment guards through runDeps.remediation, so no test touches
//     launchd. A guard whose collaborator is absent reads as unknown, and an
//     unknown guard disables remediation for that attempt (recorded as
//     "skipped: <guard>").
//   - Every attempt, skip and outcome is logged as one structured JSON line
//     on stderr (the probe's log path to Loki) and recorded in the snapshot.
//     A bead filed after an attempt carries a Remediation section, the
//     metadata keys below, and (for a bead that already exists) an episode
//     comment.
//   - A uid with successful remediations in three or more episodes within
//     seven days is no longer remediated: the bead is filed with the note
//     that the alert keeps self-healing, so a root cause gets looked at.
//
// The registry holds no rows here; rows are added by separate changes.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/phillipgreenii/x/cmdrun"
)

// Bead metadata keys written for a remediation.
const (
	metaRemediationAction  = "pg_router_remediation_action"
	metaRemediationOutcome = "pg_router_remediation_outcome"
	metaRemediationAt      = "pg_router_remediation_at"
)

// Outcomes recorded on a remediationRecord ("skipped: <guard>" is built from
// outcomeSkippedPrefix).
const (
	outcomeSkippedPrefix = "skipped: "
	outcomeNotFound      = "not_found"
	outcomeStillFiring   = "still_firing"
	outcomeTimedOut      = "timed_out"
	outcomeResolved      = "resolved"
)

// Run results of the argv itself (remediationRecord.Run).
const (
	runOK       = "ok"
	runFailed   = "failed"
	runTimedOut = "timed_out"
)

// Common-guard thresholds.
const (
	remediationTimeout       = 30 * time.Second
	remediationJobCooldown   = 6 * time.Hour
	remediationJobDayCap     = 2
	remediationMinJobAge     = 15 * time.Minute
	remediationMinSinceWake  = 10 * time.Minute
	remediationMaxStartsHour = 3
	remediationSuccessCap    = 3
	remediationSuccessWindow = 7 * 24 * time.Hour
	remediationAttemptWindow = 24 * time.Hour
)

// remediationPredicate is one registry precondition, evaluated against the
// job's state and the rule uids firing in this run.
type remediationPredicate struct {
	Name  string
	Check func(rc remediationContext) bool
}

// remediationContext is what a predicate sees.
type remediationContext struct {
	Job jobState
	// Firing is the set of rule uids firing in this run.
	Firing map[string]bool
}

// remediationSpec is one registry row. The launchd label is Job; the argv is
// derived from it (command), never from an alert label.
type remediationSpec struct {
	// Job is the fixed launchd label of the job to kickstart.
	Job string
	// Kill makes it `kickstart -k` (kills a running instance first).
	Kill bool
	// Requires are the row's preconditions; every one MUST hold.
	Requires []remediationPredicate
	// Settle is how long after the attempt the alert is re-checked.
	Settle time.Duration
	// Timeout is the hard timeout of the argv; zero means 30 s.
	Timeout time.Duration
	// Risk is "low" or "medium".
	Risk string
}

func (s remediationSpec) action() string {
	if s.Kill {
		return "kickstart -k"
	}
	return "kickstart"
}

// command is the fixed argv, with no shell; domain is the launchd domain of
// the probe's user (for example gui/501).
func (s remediationSpec) command(domain string) []string {
	argv := []string{"launchctl", "kickstart"}
	if s.Kill {
		argv = append(argv, "-k")
	}
	return append(argv, domain+"/"+s.Job)
}

func (s remediationSpec) timeout() time.Duration {
	if s.Timeout > 0 {
		return s.Timeout
	}
	return remediationTimeout
}

// remediationRegistry maps a rule uid to its remediation. Empty by design:
// each rule's row is added by its own change.
var remediationRegistry = map[string]remediationSpec{}

// Deny set, checked BEFORE the registry. Exact uids, prefixes and substrings
// (a substring match is deliberately broad: a false deny only means a bead is
// filed as before).
var (
	remediationDenyExact = []string{
		"pg-ccrec-blocked-no-space",
		"pg-ccrec-wal-large",
		"pg-ccrec-data-loss",
		"pg-ccrec-doctor-mismatch",
		"pg-ccrec-field-type-mismatch",
		"pg-ccrec-schema-rebuild-required",
		"pg-ccrec-format-drift",
		"pg-ccrec-crash-share",
		"pg-ccrec-heartbeat-stale",
		"pg-ccrec-loop-stalled",
	}
	remediationDenyPrefixes = []string{
		"pg-router-",      // the router and its own job
		"pg-repo-runner-", // a red or stale tip needs a human
		"loki-",           // disk and space
	}
	remediationDenySubstrings = []string{
		"auth", "ssh", "cert", "token", "login", "credential",
		"disk", "space",
	}
)

// isRemediationDenied reports whether uid is in the deny set.
func isRemediationDenied(uid string) bool {
	if slices.Contains(remediationDenyExact, uid) {
		return true
	}
	for _, p := range remediationDenyPrefixes {
		if strings.HasPrefix(uid, p) {
			return true
		}
	}
	for _, s := range remediationDenySubstrings {
		if strings.Contains(uid, s) {
			return true
		}
	}
	return false
}

// validateRemediation is the startup check of --remediate: a denied or unknown
// uid is an error, never silently ignored.
func validateRemediation(opts runOptions) error {
	for _, uid := range opts.remediate {
		if uid == "" {
			continue
		}
		if isRemediationDenied(uid) {
			return fmt.Errorf("--remediate %q: the rule is in the remediation deny set", uid)
		}
		if _, ok := opts.remediationRegistry[uid]; !ok {
			return fmt.Errorf("--remediate %q: no remediation is registered for this rule", uid)
		}
	}
	return nil
}

// validateRegistry returns the problems with a registry: a denied uid, a row
// without a settle delay or a precondition, or a job label that is not a
// plain launchd label (a value that could carry a path or an argument).
func validateRegistry(reg map[string]remediationSpec) []string {
	var problems []string
	for uid, s := range reg {
		if isRemediationDenied(uid) {
			problems = append(problems, uid+": in the deny set")
		}
		if s.Settle <= 0 {
			problems = append(problems, uid+": no settle delay")
		}
		if len(s.Requires) == 0 {
			problems = append(problems, uid+": no precondition")
		}
		if s.Job == "" || strings.ContainsAny(s.Job, "/ \t\n$;|&<>\"'`\\") || strings.HasPrefix(s.Job, "-") {
			problems = append(problems, uid+": job is not a plain launchd label")
		}
		if s.Risk != "low" && s.Risk != "medium" {
			problems = append(problems, uid+": risk must be low or medium")
		}
	}
	slices.Sort(problems)
	return problems
}

// jobState is the launchd view of one job, from the injected collaborator.
type jobState struct {
	Loaded         bool
	Running        bool
	StartedAgo     time.Duration
	LastExit       int
	StartsLastHour int
	// Summary is a short human text (a `launchctl print` digest) for the bead.
	Summary string
}

// remediationGuards are the injected environment collaborators of the common
// guards. A nil member reads as "unknown", which disables remediation.
type remediationGuards struct {
	// jobState describes the job in the probe's own user domain.
	jobState func(ctx context.Context, job string) (jobState, error)
	// applyInProgress reports whether a workspace apply is running; known is
	// false when no reliable marker exists. No such marker is identified yet,
	// so the real default is nil (unknown, remediation disabled).
	applyInProgress func() (inProgress, known bool)
	// sinceWake is the time since the host last woke from sleep.
	sinceWake func() (d time.Duration, known bool)
	// domain is the launchd domain, for example gui/501.
	domain string
}

// remediationRun is the result of running the fixed argv.
type remediationRun struct {
	ExitCode int
	TimedOut bool
	Output   string
}

// defaultRemediate runs argv once, without a shell, under a hard timeout.
func defaultRemediate(ctx context.Context, argv []string, timeout time.Duration) remediationRun {
	//cmdrun:bare launchctl
	r := runnerOrExec()(ctx, cmdrun.Call{Name: argv[0], Args: argv[1:], Timeout: timeout})
	out := strings.TrimSpace(string(r.Stdout) + string(r.Stderr))
	if len(out) > 500 {
		out = out[:500]
	}
	run := remediationRun{ExitCode: r.Code, TimedOut: r.TimedOut || r.CtxErr != nil, Output: out}
	if r.StartErr != nil {
		run.ExitCode = -1
		run.Output = r.StartErr.Error()
	}
	return run
}

// remediationRecord is what the probe remembers about one episode's attempt.
type remediationRecord struct {
	RuleUID     string    `json:"rule_uid"`
	StartsAt    time.Time `json:"starts_at"`
	AttemptedAt time.Time `json:"attempted_at,omitzero"`
	Action      string    `json:"action,omitempty"`
	Job         string    `json:"job,omitempty"`
	SettleAt    time.Time `json:"settle_at,omitzero"`
	Settle      string    `json:"settle,omitempty"`
	Guards      []string  `json:"guards,omitempty"`
	Before      string    `json:"job_before,omitempty"`
	After       string    `json:"job_after,omitempty"`
	// Run is the argv's own result: ok, failed or timed_out.
	Run    string `json:"run,omitempty"`
	Detail string `json:"detail,omitempty"`
	// Outcome is empty while the attempt is settling.
	Outcome   string    `json:"outcome,omitempty"`
	DecidedAt time.Time `json:"decided_at,omitzero"`
	// Reported is set once a bead body or an episode comment carries it.
	Reported bool `json:"reported,omitempty"`
}

func (r *remediationRecord) at() time.Time {
	if !r.AttemptedAt.IsZero() {
		return r.AttemptedAt
	}
	return r.DecidedAt
}

// outcomeText is the human text of the outcome.
func (r *remediationRecord) outcomeText() string {
	switch r.Outcome {
	case outcomeStillFiring:
		return "still firing after " + r.Settle
	case "":
		return "settling"
	}
	return r.Outcome
}

// remediationMetadata is the bead metadata for a record.
func remediationMetadata(r *remediationRecord) map[string]string {
	action := r.Action
	if action == "" {
		action = "none"
	}
	return map[string]string{
		metaRemediationAction:  action,
		metaRemediationOutcome: r.Outcome,
		metaRemediationAt:      r.at().UTC().Format(time.RFC3339),
	}
}

// remediationSectionText is the Remediation section of a bead body and the
// text of an episode comment.
func remediationSectionText(r *remediationRecord) string {
	var b strings.Builder
	b.WriteString("Remediation (automatic attempt by pg-router-probe):\n")
	if r.Action != "" {
		fmt.Fprintf(&b, "Action: %s %s at %s\n", r.Action, r.Job, r.AttemptedAt.UTC().Format(time.RFC3339))
	} else {
		b.WriteString("Action: none\n")
	}
	fmt.Fprintf(&b, "Outcome: %s\n", r.outcomeText())
	if len(r.Guards) > 0 {
		fmt.Fprintf(&b, "Guards evaluated: %s\n", strings.Join(r.Guards, ", "))
	}
	if r.Before != "" {
		fmt.Fprintf(&b, "Job before: %s\n", r.Before)
	}
	if r.After != "" {
		fmt.Fprintf(&b, "Job after: %s\n", r.After)
	}
	if r.Detail != "" {
		fmt.Fprintf(&b, "Detail: %s\n", r.Detail)
	}
	return b.String()
}

type remediationVerdict int

const (
	// remediationProceed: file the bead (or note the open one) as usual.
	remediationProceed remediationVerdict = iota
	// remediationDefer: write nothing this tick.
	remediationDefer
)

// remediator runs the pre-step for one probe run.
type remediator struct {
	opts   runOptions
	deps   runDeps
	now    time.Time
	optIn  map[string]bool
	firing map[string]bool
	states map[string]alertState
	snap   *snapshot
	// persist saves the snapshot with the current states; its failure means
	// the once-per-episode record cannot be guaranteed.
	persist func() error
	warn    func(string)
	// on is false when the run cannot honor once-per-episode (the snapshot
	// could not be persisted).
	on bool
}

func newRemediator(opts runOptions, deps runDeps, now time.Time, findings []finding, states map[string]alertState, snap *snapshot, persist func() error, warn func(string)) *remediator {
	r := &remediator{
		opts: opts, deps: deps, now: now, states: states, snap: snap, persist: persist, warn: warn,
		optIn: map[string]bool{}, firing: map[string]bool{}, on: len(opts.remediate) > 0 && deps.remediate != nil,
	}
	for _, uid := range opts.remediate {
		if uid != "" {
			r.optIn[uid] = true
		}
	}
	for _, f := range findings {
		if f.Kind == kindGrafanaAlert {
			r.firing[f.RuleUID] = true
		}
	}
	return r
}

// applies reports whether the pre-step is in play for f at all.
func (r *remediator) applies(f finding) (remediationSpec, bool) {
	if !r.on || f.Kind != kindGrafanaAlert || f.RuleUID == "" {
		return remediationSpec{}, false
	}
	// Dispatch order: deny set, opt-in, registry.
	if isRemediationDenied(f.RuleUID) || !r.optIn[f.RuleUID] {
		return remediationSpec{}, false
	}
	spec, ok := r.opts.remediationRegistry[f.RuleUID]
	return spec, ok
}

// logEvent writes one structured line for a remediation decision.
func (r *remediator) logEvent(event string, f finding, fields map[string]any) {
	m := map[string]any{
		"msg": "remediation", "event": event, "rule_uid": f.RuleUID,
		"fingerprint": f.Fingerprint, "starts_at": f.StartsAt.UTC().Format(time.RFC3339),
	}
	for k, v := range fields {
		m[k] = v
	}
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	r.warn(string(b))
}

func (r *remediator) setRecord(fp string, rec *remediationRecord) {
	st := r.states[fp]
	st.Remediation = rec
	r.states[fp] = st
}

// handle decides what to do about a finding that would otherwise create a
// bead. changed reports that the alert state was modified.
func (r *remediator) handle(ctx context.Context, f finding) (v remediationVerdict, rec *remediationRecord, changed bool) {
	spec, ok := r.applies(f)
	if !ok {
		return remediationProceed, nil, false
	}
	st := r.states[f.Fingerprint]
	if cur := st.Remediation; cur != nil && !f.StartsAt.IsZero() && cur.StartsAt.Equal(f.StartsAt) {
		return r.settle(ctx, f, spec, cur)
	}

	guards, fail, wake, js := r.evaluate(ctx, f, spec)
	if wake {
		// A deferral for a recent wake writes nothing and does not count
		// against any grace period.
		r.logEvent("deferred", f, map[string]any{"reason": "recent-wake", "guards": guards})
		return remediationDefer, nil, false
	}
	rec = &remediationRecord{RuleUID: f.RuleUID, StartsAt: f.StartsAt, Guards: guards, Job: spec.Job, Settle: spec.Settle.String()}
	if fail != "" {
		if fail == outcomeNotFound {
			rec.Outcome = outcomeNotFound
		} else {
			rec.Outcome = outcomeSkippedPrefix + fail
		}
		rec.DecidedAt = r.now
		if fail == "recurring-success" {
			rec.Detail = "recurring, self-healed by remediation: this alert resolved after remediation in 3 or more episodes within 7 days; a root cause needs investigating"
		}
		r.setRecord(f.Fingerprint, rec)
		r.logEvent("skip", f, map[string]any{"outcome": rec.Outcome, "job": spec.Job, "guards": guards})
		return remediationProceed, rec, true
	}

	// Write the attempt BEFORE running it.
	rec.Action = spec.action()
	rec.AttemptedAt = r.now
	rec.SettleAt = r.now.Add(spec.Settle)
	rec.Before = js.Summary
	r.setRecord(f.Fingerprint, rec)
	if r.snap.RemediationAttempts == nil {
		r.snap.RemediationAttempts = map[string][]time.Time{}
	}
	r.snap.RemediationAttempts[spec.Job] = append(r.snap.RemediationAttempts[spec.Job], r.now)
	if err := r.persist(); err != nil {
		// Without a durable record the once-per-episode promise cannot be
		// kept: do not run, and stop remediating for the rest of this run.
		r.on = false
		r.warn(fmt.Sprintf("remediation disabled for this run: cannot persist the attempt record: %v", err))
		rec.Outcome = outcomeSkippedPrefix + "state-not-persisted"
		rec.Action = ""
		rec.AttemptedAt = time.Time{}
		rec.DecidedAt = r.now
		r.snap.RemediationAttempts[spec.Job] = r.snap.RemediationAttempts[spec.Job][:len(r.snap.RemediationAttempts[spec.Job])-1]
		return remediationProceed, rec, true
	}
	r.logEvent("attempt", f, map[string]any{"action": rec.Action, "job": spec.Job, "guards": guards, "settle": spec.Settle.String()})

	argv := spec.command(r.deps.remediation.domain)
	res := r.deps.remediate(ctx, argv, spec.timeout())
	switch {
	case res.TimedOut:
		rec.Run = runTimedOut
	case res.ExitCode != 0:
		rec.Run = runFailed
		rec.Detail = fmt.Sprintf("exit %d: %s", res.ExitCode, res.Output)
	default:
		rec.Run = runOK
	}
	r.setRecord(f.Fingerprint, rec)
	r.logEvent("ran", f, map[string]any{"job": spec.Job, "run": rec.Run, "exit_code": res.ExitCode})
	return remediationDefer, rec, true
}

// settle handles a finding whose episode already has a record.
func (r *remediator) settle(ctx context.Context, f finding, spec remediationSpec, rec *remediationRecord) (remediationVerdict, *remediationRecord, bool) {
	if rec.Outcome != "" {
		// Decided already: never a second attempt in this episode.
		return remediationProceed, rec, false
	}
	if rec.Run != runTimedOut && r.now.Before(rec.SettleAt) {
		return remediationDefer, rec, false
	}
	if rec.Run == runTimedOut {
		rec.Outcome = outcomeTimedOut
	} else {
		rec.Outcome = outcomeStillFiring
	}
	rec.DecidedAt = r.now
	if g := r.deps.remediation.jobState; g != nil {
		if js, err := g(ctx, spec.Job); err == nil {
			rec.After = js.Summary
		}
	}
	r.setRecord(f.Fingerprint, rec)
	r.logEvent("outcome", f, map[string]any{"outcome": rec.Outcome, "job": rec.Job, "job_after": rec.After})
	return remediationProceed, rec, true
}

// evaluate runs the common guards and the row's preconditions in order and
// stops at the first failure. fail is the guard name ("" when all pass,
// outcomeNotFound for a job not loaded); wake is true for a deferral.
func (r *remediator) evaluate(ctx context.Context, f finding, spec remediationSpec) (guards []string, fail string, wake bool, js jobState) {
	pass := func(name string) { guards = append(guards, name+"=pass") }
	failed := func(name string) ([]string, string, bool, jobState) {
		return append(guards, name+"=fail"), name, false, js
	}
	g := r.deps.remediation

	if f.StartsAt.IsZero() {
		return failed("episode-identity")
	}
	pass("episode-identity")

	if n := len(recentTimes(r.snap.RemediationSuccesses[f.RuleUID], r.now, remediationSuccessWindow)); n >= remediationSuccessCap {
		return failed("recurring-success")
	}
	pass("recurring-success")

	attempts := recentTimes(r.snap.RemediationAttempts[spec.Job], r.now, remediationAttemptWindow)
	if len(attempts) >= remediationJobDayCap || len(recentTimes(attempts, r.now, remediationJobCooldown)) > 0 {
		return failed("job-brake")
	}
	pass("job-brake")

	if g.applyInProgress == nil {
		return failed("apply-marker-unknown")
	}
	if inProgress, known := g.applyInProgress(); !known {
		return failed("apply-marker-unknown")
	} else if inProgress {
		return failed("apply-in-progress")
	}
	pass("apply-not-in-progress")

	if g.sinceWake == nil {
		return failed("wake-unknown")
	}
	d, known := g.sinceWake()
	if !known {
		return failed("wake-unknown")
	}
	if d < remediationMinSinceWake {
		return append(guards, "recent-wake=defer"), "", true, js
	}
	pass("wake")

	if g.jobState == nil {
		return failed("job-state-unavailable")
	}
	var err error
	if js, err = g.jobState(ctx, spec.Job); err != nil {
		return failed("job-state-error")
	}
	if !js.Loaded {
		guards = append(guards, "job-loaded=fail")
		return guards, outcomeNotFound, false, js
	}
	pass("job-loaded")
	if js.StartedAgo < remediationMinJobAge {
		return failed("job-recently-started")
	}
	pass("job-age")
	if js.LastExit != 0 || js.StartsLastHour >= remediationMaxStartsHour {
		return failed("job-crash-looping")
	}
	pass("job-not-crash-looping")

	rc := remediationContext{Job: js, Firing: r.firing}
	for _, p := range spec.Requires {
		if p.Check == nil || !p.Check(rc) {
			return failed("precondition:" + p.Name)
		}
		pass("precondition:" + p.Name)
	}
	return guards, "", false, js
}

// cloneTimeMap copies a map of time slices (nil stays nil).
func cloneTimeMap(m map[string][]time.Time) map[string][]time.Time {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string][]time.Time, len(m))
	for k, v := range m {
		out[k] = append([]time.Time(nil), v...)
	}
	return out
}

// recentTimes returns the entries of ts within window of now.
func recentTimes(ts []time.Time, now time.Time, window time.Duration) []time.Time {
	var out []time.Time
	for _, t := range ts {
		if now.Sub(t) < window {
			out = append(out, t)
		}
	}
	return out
}

// resolveRemediations marks every settled attempt whose alert is no longer
// firing as resolved and counts the success toward the recurring-success
// rule. It MUST only be called when this run read the alerts successfully (a
// missing alert is otherwise unknown, not resolved). Reports whether it
// changed anything; log receives one structured line per resolution.
func resolveRemediations(states map[string]alertState, firingFP map[string]bool, snap *snapshot, now time.Time, log func(rec *remediationRecord, fp string)) bool {
	changed := false
	for fp, st := range states {
		rec := st.Remediation
		if rec == nil || rec.Outcome != "" || rec.Action == "" || firingFP[fp] || now.Before(rec.SettleAt) {
			continue
		}
		rec.Outcome = outcomeResolved
		rec.DecidedAt = now
		if snap.RemediationSuccesses == nil {
			snap.RemediationSuccesses = map[string][]time.Time{}
		}
		snap.RemediationSuccesses[rec.RuleUID] = append(snap.RemediationSuccesses[rec.RuleUID], now)
		states[fp] = st
		changed = true
		log(rec, fp)
	}
	return changed
}

// pruneRemediationHistory drops brake history outside its window.
func pruneRemediationHistory(s *snapshot, now time.Time) {
	for k, v := range s.RemediationAttempts {
		if v = recentTimes(v, now, remediationAttemptWindow); len(v) == 0 {
			delete(s.RemediationAttempts, k)
		} else {
			s.RemediationAttempts[k] = v
		}
	}
	for k, v := range s.RemediationSuccesses {
		if v = recentTimes(v, now, remediationSuccessWindow); len(v) == 0 {
			delete(s.RemediationSuccesses, k)
		} else {
			s.RemediationSuccesses[k] = v
		}
	}
	if len(s.RemediationAttempts) == 0 {
		s.RemediationAttempts = nil
	}
	if len(s.RemediationSuccesses) == 0 {
		s.RemediationSuccesses = nil
	}
}
