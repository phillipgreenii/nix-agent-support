package watchdog

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
	"github.com/phillipgreenii/pg-router/internal/handlers/ccpool"
	"github.com/phillipgreenii/pg-router/internal/handlers/complete"
	"github.com/phillipgreenii/pg-router/internal/handlers/gitenv"
	"github.com/phillipgreenii/pg-router/internal/handlers/parknote"
	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/gitclient"
)

// gitCallTimeout bounds each git probe/mutation this file issues through
// x/gitclient so a wedged git can neither hang the hard-stop sequence nor
// defeat ctx cancellation (pg2-yy42). gitclient's own Client.run already
// wraps ctx cancellation/deadlines explicitly and sets a WaitDelay bounding
// how long a killed child's inherited I/O pipes are waited on (design
// §4.4's Context contract); this per-call context.WithTimeout is this
// file's OWN outer bound layered on top of that. It replaces the retired
// execGit helper's identical bound for the read-only toplevel probe
// (safeToReset), and is newly applied to the mutating reset/clean calls in
// terminal, which previously had no bound of their own and relied solely
// on the caller's ambient ctx (pg2-ljyaj).
//
// A var only so the wedged-git tests can shrink it; nothing else assigns it.
var gitCallTimeout = 10 * time.Second

// gitLocatorCleaner is the composite role this file needs from x/gitclient
// at a given anchor directory: Locator.Toplevel backs safeToReset's
// worktree-root backstop, and Cleaner.ResetHard/CleanUntracked back
// terminal's guarded hard-stop reset (design §4.5's consumer mapping: "pr-
// pool watchdog -> Cleaner + Locator (Toplevel inside safeToReset)").
type gitLocatorCleaner interface {
	gitclient.Locator
	gitclient.Cleaner
}

// gitOpener anchors an x/gitclient client at dir, sized to the widest
// role(s) this file needs (design §4.6's app-local opener seam for multi-
// directory consumers -- this watchdog probes arbitrary session paths, one
// client per hard-stop rather than a cached long-lived one).
type gitOpener func(ctx context.Context, dir string) (gitLocatorCleaner, error)

// openGit is a package-level var, not a plain function, so tests can
// substitute a client anchored via gitclient.WithGit at a script that
// deliberately blocks -- proving ctx cancellation/timeout is honored end to
// end -- without threading a new testing seam through Watchdog itself.
var openGit gitOpener = func(ctx context.Context, dir string) (gitLocatorCleaner, error) {
	return gitclient.New(ctx, dir)
}

// terminal runs the 100% hard-stop sequence: 2nd cancel, guarded worktree reset,
// session close, budget note, unclaim, eventlog. Each step is best-effort.
// The session MUST be closed here, BEFORE the unclaim: the pass-level
// teardownAll does not reach a stable-named session that a duplicate-absorb
// re-attached to, so an open session let one dead session be re-absorbed 28
// times (pg2-uwnjp, pg2-vwb4c). purge=false keeps the transcript.
func (w *Watchdog) terminal(ctx context.Context, sessionName, beadID string, be *BudgetError) {
	_ = w.CC.Cancel(ctx, sessionName) // 2nd cancel (idempotent/safe)

	row := w.sessionRow(ctx, sessionName)
	wt := row.CWD
	didReset := false
	// A worktree leased from pg-gwm is cleaned up only by pg-gwm (operator ruling,
	// Phillip, 2026-12-02: "if a worktree is managed by pg-gwm, then only it should
	// deal with clean up. the watchdog will not affect a pg-gwm managed worktree.").
	// The reset and clean would discard unsaved work that pg-gwm preserves.
	if row.Meta[ccpool.MetaKeyGWMLease] == "" && safeToReset(ctx, wt, w.RepoRoot, w.SessionWorktree) {
		octx, ocancel := context.WithTimeout(ctx, gitCallTimeout)
		defer ocancel()
		if client, err := openGit(octx, wt); err == nil {
			rctx, rcancel := context.WithTimeout(ctx, gitCallTimeout)
			defer rcancel()
			if err := client.ResetHard(rctx); err == nil {
				cctx, ccancel := context.WithTimeout(ctx, gitCallTimeout)
				defer ccancel()
				_ = client.CleanUntracked(cctx)
				didReset = true
			}
		}
	}

	// No outcome mark precedes the close: the stopped row is settled, and a
	// settled row is never absorbed (INV-CCH-30), so the next dispatch runs in a
	// fresh session without one (the incomplete mark of bead pg2-tc9c3 is gone,
	// ADR 0094's Decision item 6). A row someone already closed is not closed
	// again: a second non-purge close re-stamps it and appends another close
	// event (bead pg2-92rfu).
	_, _ = ccpool.CloseIfOpen(ctx, w.CC, sessionName, false)

	var (
		iss      beads.Issue
		stops    int
		counted  bool
		outcome  string
		closed   bool
		released bool // the claim step of a filed request already released the claim
	)
	if w.FileRequests {
		// The stop is counted FIRST so the handler knows whether this stop files
		// before it comments: the comments of a stop that files are in the request.
		iss, stops, counted = w.countBudgetStop(ctx, sessionName, beadID)
		if counted && stops >= w.BudgetStopEscalateAfter {
			outcome, closed, released = w.fileBudgetStop(ctx, sessionName, beadID, be, row, iss, stops)
		} else {
			_ = beads.Comment(ctx, w.BD, beadID, "interrupted — budget")
			if counted {
				w.commentBudgetStopCount(ctx, sessionName, beadID, stops)
			}
		}
	} else {
		_ = beads.Comment(ctx, w.BD, beadID, "interrupted — budget")
		iss, stops, counted = w.recordBudgetStop(ctx, sessionName, beadID)
		if counted {
			outcome, closed = w.escalate(ctx, sessionName, beadID, be, iss, stops)
		}
	}
	// Never unclaim (= reopen) a bead that is already closed (bead pg2-sx246).
	// escalate only learns that on the AT-threshold path; below the threshold
	// (or with counting disabled / the record failed) it reports closed=false, so
	// the status is read fresh here, right before the release. A failed read
	// falls back to the plain unclaim (the pre-existing safe direction).
	if !closed && !released {
		if st, err := beads.Status(ctx, w.BD, beadID); err == nil && st == "closed" {
			closed = true
		}
	}
	unclaimSkipped := closed
	if unclaimSkipped {
		w.emit("info", "budget_unclaim_skipped", "bead already closed; release skipped (no reopen)", map[string]any{
			"session": sessionName, "bead": beadID, "role": be.Role,
		})
	} else if !released { // a filed request's claim step already released it
		w.releaseClaim(ctx, sessionName, beadID, be, nil)
	}
	fields := map[string]any{
		"session": sessionName, "bead": beadID, "worktree_reset": didReset, "worktree": wt,
		"role": be.Role, "pool": be.Pool, "limit": string(be.Limit),
		"failure_signature": "budget",
		"used":              be.Used, "cap": be.Cap, "elapsed": be.Elapsed.Seconds(),
	}
	if unclaimSkipped {
		fields["unclaim_skipped"] = true
	}
	if counted {
		fields["budget_stops"] = stops
		if outcome != "" {
			fields["escalation"] = outcome
		}
	}
	w.emit("error", "hard_stop", "budget hard stop reached", fields)
}

// recordBudgetStop writes this session's budget-stop record on the bead and
// returns the resulting distinct-session count (bead pg2-6akgz). It MUST run
// BEFORE the unclaim, and is reached only from terminal, i.e. only by the
// watchdog that OWNS the terminal outcome (ClaimTerminal), so the watchdog
// losing the race to waitDone never counts. Disabled (BudgetStopEscalateAfter
// <= 0) it does nothing. On any bd failure it logs and reports counted=false,
// so the caller falls back to today's plain unclaim (the safe direction); the
// Budget is never touched.
func (w *Watchdog) recordBudgetStop(ctx context.Context, sessionName, beadID string) (iss beads.Issue, stops int, counted bool) {
	iss, stops, counted = w.countBudgetStop(ctx, sessionName, beadID)
	if counted {
		w.commentBudgetStopCount(ctx, sessionName, beadID, stops)
	}
	return iss, stops, counted
}

// commentBudgetStopCount writes the "budget stop n of t" comment of a counted
// stop.
func (w *Watchdog) commentBudgetStopCount(ctx context.Context, sessionName, beadID string, n int) {
	_ = beads.Comment(ctx, w.BD, beadID,
		fmt.Sprintf("budget stop %d of %d (session %s)", n, w.BudgetStopEscalateAfter, sessionName))
}

// releaseClaim is the guarded release of the stopped bead's claim, observed
// from iss when the caller has already read the bead and read fresh when nil.
// A stale guard means the claim changed hands and is not a failure.
func (w *Watchdog) releaseClaim(ctx context.Context, sessionName, beadID string, be *BudgetError, iss *beads.Issue) {
	var err error
	if iss != nil {
		err = beads.UnclaimObserved(ctx, w.BD, *iss)
	} else {
		// The claim usually belongs to the worker's actor, not this runner's, so
		// the release is guarded by the observed holder (pg2-ybkav).
		err = beads.UnclaimHeld(ctx, w.BD, beadID)
	}
	if err != nil && !beads.IsGuardStale(err) {
		w.emit("error", "budget_unclaim_failed", "budget hard stop could not release the claim", map[string]any{
			"session": sessionName, "bead": beadID, "role": be.Role, "error": err.Error(),
		})
	}
}

// countBudgetStop is recordBudgetStop without the count comment: it writes the
// stop's label and reads the count back.
func (w *Watchdog) countBudgetStop(ctx context.Context, sessionName, beadID string) (iss beads.Issue, stops int, counted bool) {
	if w.BudgetStopEscalateAfter <= 0 {
		return beads.Issue{}, 0, false
	}
	if err := beads.RecordBudgetStop(ctx, w.BD, beadID, sessionName); err != nil {
		w.emit("warn", "budget_stop_record_failed", "budget-stop record failed; plain unclaim", map[string]any{
			"session": sessionName, "bead": beadID, "err": err.Error(),
		})
		return beads.Issue{}, 0, false
	}
	iss, err := beads.ShowObj(ctx, w.BD, beadID)
	n := beads.BudgetStopCount(iss)
	if err != nil {
		w.emit("warn", "budget_stop_record_failed", "budget-stop count failed; plain unclaim", map[string]any{
			"session": sessionName, "bead": beadID, "err": err.Error(),
		})
		return beads.Issue{}, 0, false
	}
	return iss, n, true
}

// Escalation outcomes (beads pg2-mab1w, pg2-cty80) and the labels they act through.
const (
	// OutcomeEscalated is a bead put on the escalated path: it carries the
	// escalated label the deployment's *-escalated-work query selects, so the
	// escalation triager role decides what happens next (a split review, a
	// human, or another disposition).
	OutcomeEscalated = "escalated"
	// OutcomeHuman is the triage-role exception: the triager must not escalate
	// its own bead back to itself, so a triage session's stop parks the bead
	// for a human.
	OutcomeHuman = "human"

	LabelEscalated        = complete.EscalatedLabel
	LabelNeedsSplitReview = beads.LabelNeedsSplitReview
	LabelWasSplit         = "was-split"
	LabelSplitFromPrefix  = "split-from:"
	labelHuman            = "human"
)

// isTriageRole reports whether role is a triage role: its name contains
// "triage" (covers pg2-/alt-escalation-triager and the split-triage role). A
// triage role's own budget stop goes to a human, never back onto the escalated
// path it works, so a bead cannot loop through the triager forever.
func isTriageRole(role string) bool {
	return strings.Contains(role, "triage")
}

// splitIneligibleReason reports why a bead at the escalation threshold MUST NOT
// be sent on to split review by the triager ("" = splitting is allowed). Review
// beads are PR reviews (splitting makes no sense); an already-split bead or a
// split child gets no second round (the split subcommand refuses both). The
// reason travels in the escalation comment so the triager need not rediscover
// it. It does not change the outcome: every non-triage role goes to escalated.
func splitIneligibleReason(role string, iss beads.Issue) string {
	switch {
	case role == "review":
		return "review role"
	case iss.HasLabel(LabelWasSplit):
		return "already split"
	}
	for _, l := range iss.Labels {
		if strings.HasPrefix(l, LabelSplitFromPrefix) {
			return "split child"
		}
	}
	return ""
}

// escalate acts on the stop count once it reaches the threshold (beads
// pg2-mab1w, pg2-cty80): the bead is labelled escalated and handed to the
// escalation triager, except that a triage role's own stop goes to human. It
// runs BEFORE the unclaim so the label is in place when the bead returns to the
// pool (the deployment's discovery queries exclude escalated, so it does not
// come back). The count is never reset, so a manually removed escalated/human
// label re-escalates on the next stop. closed=true means the bead was closed
// mid-flight: nothing is written (and the caller must not unclaim, which would
// reopen it). On a bd write failure it logs and returns outcome "" so the
// caller does today's plain unclaim.
func (w *Watchdog) escalate(ctx context.Context, sessionName, beadID string, be *BudgetError, iss beads.Issue, stops int) (outcome string, closed bool) {
	if stops < w.BudgetStopEscalateAfter {
		return "", false
	}
	if iss.Status == "closed" {
		w.emit("info", "budget_escalation_skipped", "bead closed mid-flight; no escalation", map[string]any{
			"session": sessionName, "bead": beadID, "role": be.Role,
		})
		return "", true
	}
	outcome, fields, err := w.escalateLabels(ctx, sessionName, beadID, be, iss, stops)
	if err != nil {
		fields["err"] = err.Error()
		w.emit("warn", "budget_escalation_failed", "budget escalation failed; plain unclaim", fields)
		return "", false
	}
	w.emit("warn", "budget_escalation", "budget stops reached threshold; escalated to "+outcome, fields)
	return outcome, false
}

// escalateLabels is today's label write of the threshold: the escalated label
// (or human + attention for a triage role's own stop), the threshold comment
// and, for a triage role, needs-split-review removed. It returns the outcome and
// the fields of the budget_escalation record; on a failed label write the
// outcome is "" and err is set.
func (w *Watchdog) escalateLabels(ctx context.Context, sessionName, beadID string, be *BudgetError, iss beads.Issue, stops int) (outcome string, fields map[string]any, err error) {
	triage := isTriageRole(be.Role)
	reason := splitIneligibleReason(be.Role, iss)
	outcome, how := OutcomeEscalated, "labelled escalated for the escalation triager"
	if triage {
		reason = "triage role"
		outcome, how = OutcomeHuman, "escalated to human (triage role; not escalated again)"
	} else if reason != "" {
		how += " (" + reason + "; not eligible for split review)"
	}
	comment := fmt.Sprintf("budget stops reached threshold %d; %s. stop sessions: %s. last stop: session=%s limit=%s used=%s cap=%s",
		w.BudgetStopEscalateAfter, how, strings.Join(beads.BudgetStopSessions(iss), ", "), sessionName, be.Limit,
		strconv.FormatFloat(be.Used, 'f', -1, 64), strconv.FormatFloat(be.Cap, 'f', -1, 64))
	fields = map[string]any{
		"session": sessionName, "bead": beadID, "role": be.Role, "pool": be.Pool,
		"outcome": outcome, "reason": reason, "budget_stops": stops, "threshold": w.BudgetStopEscalateAfter,
	}
	// A triage role's own stop is a hand-off to the operator: the strict pair
	// human + attention, written through the one-call helper (bead pg2-ikkpk;
	// docs/guides/bead-label-vocabulary.md). Every other role's stop only
	// labels the bead escalated for the triager.
	if triage {
		err = beads.HandToHuman(ctx, w.BD, beadID)
	} else {
		err = beads.AddLabel(ctx, w.BD, beadID, LabelEscalated)
	}
	if err != nil {
		return "", fields, err
	}
	_ = beads.Comment(ctx, w.BD, beadID, comment)
	if triage {
		// pg2-47rsh: the split-triage session hit its OWN budget. human is on;
		// drop needs-split-review so the bead is not left half-parked and the
		// split-triage completion sees a decided outcome. Never re-enters split.
		_ = beads.RemoveLabel(ctx, w.BD, beadID, LabelNeedsSplitReview)
	}
	return outcome, fields, nil
}

// fileBudgetStop is the budget stop at its threshold on a role whose
// on_failure is support-request: it files ONE support-request for the stop
// through beads.FileStop, which verifies the blocking edge and only then runs
// the claim step (the guarded release, then needs-split-review removed last for
// a triage role's bead that carries it). A dispatched support-request is handed
// up one rung, and a work bead that already carries escalated or a human label,
// or a tracker that cannot take the request, gets today's label write (outcome,
// comments and all). outcome is the rung (escalated or human), "" when nothing
// was written; closed reports a bead found closed (no write, no release);
// released reports that the claim step already released the claim.
func (w *Watchdog) fileBudgetStop(ctx context.Context, sessionName, beadID string, be *BudgetError, row ccpool.Session, iss beads.Issue, stops int) (outcome string, closed, released bool) {
	triage := isTriageRole(be.Role)
	var labelFields map[string]any
	labelOutcome := ""
	labelWrite := func(ctx context.Context) error {
		// Today's writes of this stop, in today's order: the interruption, the
		// count and the threshold comments.
		_ = beads.Comment(ctx, w.BD, beadID, "interrupted — budget")
		w.commentBudgetStopCount(ctx, sessionName, beadID, stops)
		o, fields, err := w.escalateLabels(ctx, sessionName, beadID, be, iss, stops)
		labelFields = fields
		if err != nil {
			fields["err"] = err.Error()
			w.emit("warn", "budget_escalation_failed", "budget escalation failed; plain unclaim", fields)
			return err
		}
		labelOutcome = o
		return nil
	}
	claimStep := func(ctx context.Context, v beads.Verified) error {
		released = true
		bead := v.Bead
		w.releaseClaim(ctx, sessionName, beadID, be, &bead)
		if triage && bead.HasLabel(LabelNeedsSplitReview) {
			// The split-triage session hit its OWN budget: drop needs-split-review
			// LAST so the bead is not left half-parked and the split-triage
			// completion sees a decided outcome. Never re-enters split.
			_ = beads.RemoveLabel(ctx, w.BD, beadID, LabelNeedsSplitReview)
		}
		return nil
	}
	in := beads.StopInput{
		Role: be.Role, Bead: beadID, Session: sessionName, Cause: beads.CauseBudgetStop,
		TriageRole: triage, RequestLabels: w.RequestLabels,
		Content: w.budgetStopContent(ctx, sessionName, beadID, be, row, iss, stops),
		Record: fmt.Sprintf("interrupted — budget; budget stop %d of %d (session %s): limit=%s used=%s cap=%s",
			stops, w.BudgetStopEscalateAfter, sessionName, be.Limit,
			strconv.FormatFloat(be.Used, 'f', -1, 64), strconv.FormatFloat(be.Cap, 'f', -1, 64)),
		LabelWrite: labelWrite, ClaimStep: claimStep,
	}
	if w.Log != nil {
		in.Log = w.Log
	}
	res, err := beads.FileStop(ctx, w.BD, in)
	fields := map[string]any{
		"session": sessionName, "bead": beadID, "role": be.Role, "pool": be.Pool,
		"budget_stops": stops, "threshold": w.BudgetStopEscalateAfter,
		"reason": splitIneligibleReason(be.Role, iss),
	}
	if triage {
		fields["reason"] = "triage role"
	}
	switch {
	case err != nil:
		// The bead could not be re-read and nothing was written: today's comments
		// and the plain release.
		fields["err"] = err.Error()
		w.emit("warn", "budget_escalation_failed", "budget escalation failed; plain unclaim", fields)
		_ = beads.Comment(ctx, w.BD, beadID, "interrupted — budget")
		w.commentBudgetStopCount(ctx, sessionName, beadID, stops)
		return "", false, false
	case res.Result == beads.StopClosedBead:
		w.emit("info", "budget_escalation_skipped", "bead closed mid-flight; no escalation", map[string]any{
			"session": sessionName, "bead": beadID, "role": be.Role,
		})
		return "", true, false
	case res.Result == beads.StopFiled || res.Result == beads.StopReused:
		fields["outcome"], fields["rung"], fields["support_request"] = string(res.Rung), string(res.Rung), res.Request
		w.emit("warn", "budget_escalation", "budget stops reached threshold; filed a support-request on the "+string(res.Rung)+" rung", fields)
		return string(res.Rung), false, released
	case res.Result == beads.StopHandedUp:
		if res.LabelErr != nil {
			fields["err"] = res.LabelErr.Error()
			w.emit("warn", "budget_escalation_failed", "budget escalation failed; plain unclaim", fields)
			return "", false, false
		}
		fields["outcome"], fields["rung"] = string(res.Rung), string(res.Rung)
		w.emit("warn", "budget_escalation", "budget stops reached threshold; handed the support-request up to the "+string(res.Rung)+" rung", fields)
		return string(res.Rung), false, false
	}
	// Skipped (a labeled work bead) or degraded: today's label write ran.
	if res.LabelErr != nil || labelOutcome == "" {
		return "", false, false
	}
	for k, v := range labelFields {
		fields[k] = v
	}
	fields["rung"] = labelOutcome
	w.emit("warn", "budget_escalation", "budget stops reached threshold; escalated to "+labelOutcome, fields)
	return labelOutcome, false, false
}

// budgetStopContent is the body content of a budget-stop request: the stopped
// session's facts, the limit it hit with used and cap, the bead's stop history,
// whether the session made progress, and the work it left (worktree, branch,
// commit subjects and changed files), all bounded and failing soft.
func (w *Watchdog) budgetStopContent(ctx context.Context, sessionName, beadID string, be *BudgetError, row ccpool.Session, iss beads.Issue, stops int) beads.StopContent {
	f := beads.SessionFacts{
		ID: sessionName, Role: be.Role,
		CloseReason: "closed by the budget hard stop (non-purge close; the transcript is kept)",
		ExitFacts:   "session state at the stop: " + string(row.State),
		Signature:   "budget",
		SignatureEvidence: fmt.Sprintf("limit=%s used=%s cap=%s", be.Limit,
			strconv.FormatFloat(be.Used, 'f', -1, 64), strconv.FormatFloat(be.Cap, 'f', -1, 64)),
	}
	if t, ok := ccpool.ParseMetaTime(row.Meta[ccpool.MetaKeyLaunchedAt]); ok {
		f.Started = t
	}
	if row.LastActivityAt > 0 {
		f.LastTranscript = time.Unix(row.LastActivityAt, 0)
	}
	ev := beads.SessionEvidence(f)
	ev += fmt.Sprintf("- limit hit: %s; used %s of cap %s; elapsed %s seconds\n", be.Limit,
		strconv.FormatFloat(be.Used, 'f', -1, 64), strconv.FormatFloat(be.Cap, 'f', -1, 64),
		strconv.FormatFloat(be.Elapsed.Seconds(), 'f', -1, 64))
	earlier := strings.Join(beads.BudgetStopSessions(iss), ", ")
	ev += fmt.Sprintf("- budget stops on this bead: %d of the threshold %d; the sessions stopped by a budget: %s\n",
		stops, w.BudgetStopEscalateAfter, earlier)

	dirs := []string{w.RepoRoot}
	if row.CWD != "" && row.CWD != w.RepoRoot {
		dirs = append(dirs, row.CWD)
	}
	work := parknote.Gather(ctx, parknote.Input{
		Session: sessionName, Role: be.Role, Bead: beadID, Dirs: dirs,
	})
	progress := "no work found, so no progress is known"
	for _, wk := range work.Works {
		if wk.AheadKnown && wk.Ahead > 0 {
			progress = fmt.Sprintf("yes: %d commit(s) ahead of the primary branch on %s", wk.Ahead, wk.Branch)
			break
		}
		progress = "none found: no commits ahead of the primary branch"
	}
	ev += "- progress made: " + progress + "\n"
	return beads.StopContent{
		Ask:      "Work on the bead was halted by a budget limit; decide whether it continues, is split or is changed.",
		Evidence: ev,
		Work:     beads.WorkEvidence(work),
	}
}

// sessionRow returns the pool row of the session named externalID, or the zero
// Session when the pool cannot be listed or holds no such row.
func (w *Watchdog) sessionRow(ctx context.Context, externalID string) ccpool.Session {
	sessions, err := w.CC.List(ctx)
	if err != nil {
		return ccpool.Session{}
	}
	for _, s := range sessions {
		if s.ExternalID == externalID {
			return s
		}
	}
	return ccpool.Session{}
}

// safeToReset returns true only when path is a real git worktree root, distinct
// from repoRoot, inside sessionWorktree. Symlink-resolved, boundary-checked (never a
// prefix-string match). On ANY uncertainty it returns false (no-op = safe).
func safeToReset(ctx context.Context, path, repoRoot, sessionWorktree string) bool {
	if path == "" {
		return false
	}
	rp, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false // path doesn't exist -> safe no-op
	}
	rr, err := filepath.EvalSymlinks(repoRoot)
	if err == nil && rp == rr {
		return false // never the monorepo
	}
	wd, err := filepath.EvalSymlinks(sessionWorktree)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(wd, rp)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false // outside sessionWorktree
	}
	// backstop: must be a worktree ROOT (toplevel == path), not REPO_ROOT.
	// x/gitclient's Locator role (Toplevel = `rev-parse --show-toplevel`)
	// backs this probe -- it replaces the retired execGit/gitToplevel
	// helpers (pg2-ljyaj) -- bounded by gitCallTimeout so a wedged git
	// can't hang this guard (pg2-yy42).
	cctx, cancel := context.WithTimeout(ctx, gitCallTimeout)
	defer cancel()
	client, err := openGit(cctx, rp)
	if err != nil {
		return false
	}
	tl, err := client.Toplevel(cctx)
	if err != nil {
		return false
	}
	if resolved, evalErr := filepath.EvalSymlinks(tl); evalErr == nil {
		tl = resolved
	}
	return tl == rp
}

// OSGit is the production GitRunner — runs `git -C <dir> <args...>`. This
// file's own hard-stop sequence (terminal/safeToReset above) no longer uses
// it: they migrated onto x/gitclient's Cleaner+Locator roles (bead pg2-
// ljyaj). OSGit remains here because internal/executor still injects it as
// the shared worktree-CREATION git seam (executor.Deps.git's nil fallback,
// which worktreeIsolation passes to internal/worktree.Ensure) — a separate,
// not-yet-landed migration (pg2-mj9n0, x/gitclient's WorktreeManager role).
// Retire this type only once that bead lands.
type OSGit struct {
	// Exec runs the call; nil means cmdrun.Exec.
	Exec cmdrun.Runner
}

// Run runs `git -C <dir> <args...>` with a hermetic child environment (see
// this package's gitenv import) — retained for internal/executor's
// worktree-creation seam; see the OSGit doc comment above for why this
// file still defines it despite no longer calling it itself.
func (g OSGit) Run(ctx context.Context, dir string, args ...string) error {
	run := g.Exec
	if run == nil {
		run = cmdrun.Exec
	}
	return gitenv.ResultErr(run(ctx, gitenv.Call(dir, args...)))
}

// HardStop runs the 100% hard-stop sequence (terminal) for a session whose
// dispatching handler is gone, so no Run loop is metering it: the dispatch-time
// orphan reconcile calls it for a starting/ready/working session whose
// supervision lease expired and whose time budget is exhausted (bead
// pg2-g2u9m, INV-CCH-18). The caller owns the "should this stop fire" decision
// and the single-terminal guarantee (it holds the per-session lock and
// re-checked the lease); w needs BD, CC, Log, RepoRoot, SessionWorktree (the
// session's own worktree, which safeToReset requires to be a worktree root) and
// BudgetStopEscalateAfter. w.ClaimTerminal is not consulted -- nothing races.
// The worktree is NOT removed here; the caller removes it afterwards under its
// own guards, as the dispatch-time cleanup does.
func HardStop(ctx context.Context, w *Watchdog, sessionName, beadID string, be *BudgetError) {
	w.terminal(ctx, sessionName, beadID, be)
}
