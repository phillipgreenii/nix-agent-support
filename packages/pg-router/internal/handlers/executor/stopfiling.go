package executor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/phillipgreenii/pg-router/api/participant"
	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
	"github.com/phillipgreenii/pg-router/internal/handlers/ccpool"
	"github.com/phillipgreenii/pg-router/internal/handlers/parknote"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
)

// supportRequestRefType is the Ref type the dispatch report carries the id of a
// filed, reused or handed-up support-request under, beside the bead's own ref.
const supportRequestRefType = "support-request"

// filesRequests reports whether the role's failure action files a
// support-request for a stop the handler's own code decides (cases 2 to 6 of
// INV-CCH-46). Any other action keeps the label writes of before.
func filesRequests(cc *roles.CCPoolConfig) bool {
	return cc != nil && cc.OnFailure == roles.SupportRequest
}

// isTriageRole is the role-name test that feeds the rung table only: a triage
// role's stop starts on the operator rung (the same test the watchdog applies).
func isTriageRole(role string) bool { return strings.Contains(role, "triage") }

// stopRequester is implemented by the result errors of the stop cases: the id of
// the support-request the stop filed, reused or handed up ("" when none).
type stopRequester interface{ stopRequest() string }

// filedStop wraps the error of a stop that filed (or handed up) a request, so the
// dispatch report can carry the request id. Its text is the wrapped error's.
type filedStop struct {
	err     error
	request string
}

func (e *filedStop) Error() string       { return e.err.Error() }
func (e *filedStop) Unwrap() error       { return e.err }
func (e *filedStop) stopRequest() string { return e.request }

// withRequestRef adds the request id to every escalated action of res as a
// second reference (the report verb escalated now means a support-request was
// filed or handed up for the bead).
func withRequestRef(res participant.Report, err error) participant.Report {
	var sr stopRequester
	if !errors.As(err, &sr) || sr.stopRequest() == "" {
		return res
	}
	ref := participant.Ref{Type: supportRequestRefType, ID: sr.stopRequest()}
	acts := make([]participant.Action, len(res.Actions))
	copy(acts, res.Actions)
	for i := range acts {
		if acts[i].Verb == participant.Escalated {
			acts[i].Refs = append(append([]participant.Ref(nil), acts[i].Refs...), ref)
		}
	}
	res.Actions = acts
	return res
}

// stopSpec is one stop case's contribution to beads.FileStop: the cause, what the
// responder reads, the stop's record for a reused or handed-up request, and the
// case's two writes. The primitive alone decides the rung and when each write runs.
type stopSpec struct {
	cause   beads.StopCause
	content beads.StopContent
	record  string
	// keepClaim: a hand-up releases nothing (a wait bound keeps the claim).
	keepClaim bool
	// requireOpenUnassigned: file only when the re-read shows the bead open and
	// unassigned (an unclaimed end).
	requireOpenUnassigned bool
	// labelWrite is today's write of the case (labeled work bead, degraded mode).
	labelWrite func(ctx context.Context) error
	// claimStep runs only after the read-back shows the blocking edge.
	claimStep func(ctx context.Context, v beads.Verified) error
}

// fileStop files the stop through the one primitive. When the bead cannot be
// re-read nothing was written, so the case's own label write runs, as before.
func (r *ccpoolRun) fileStop(ctx context.Context, d DispatchContext, name string, sp stopSpec) (beads.StopOutcome, error) {
	in := beads.StopInput{
		Role: d.Role.Name, Bead: d.Item.ID, Session: name, Cause: sp.cause,
		TriageRole: isTriageRole(d.Role.Name), RequestLabels: d.Role.CCPool.RequestLabels,
		Content: sp.content, Record: sp.record,
		KeepClaim: sp.keepClaim, RequireOpenUnassigned: sp.requireOpenUnassigned,
		LabelWrite: sp.labelWrite, ClaimStep: sp.claimStep,
	}
	if r.deps.Log != nil {
		in.Log = r.deps.Log
	}
	out, err := beads.FileStop(ctx, r.deps.BD, in)
	if err != nil {
		if sp.labelWrite != nil {
			out = beads.StopOutcome{Result: beads.StopDegraded, Labeled: true, LabelErr: sp.labelWrite(ctx)}
		}
		return out, err
	}
	return out, nil
}

// sessionFacts is what the handler observed about the session this dispatch
// ran: its id and role, when it started and was last active, the close reason
// and exit facts, and the failure signature with its evidence. The last
// assistant message and last tool call are not read from the transcript here, so
// they render as "not available" (the evidence fails soft).
func (r *ccpoolRun) sessionFacts(d DispatchContext, name string) beads.SessionFacts {
	sig := r.captureSignature()
	r.sigMu.Lock()
	row, ex := r.row, r.exit
	r.sigMu.Unlock()
	f := beads.SessionFacts{
		ID: name, Role: d.Role.Name,
		CloseReason: ex.CloseReason, ExitFacts: formatExitCause(sig.Signature, ex),
		Signature: string(sig.Signature), SignatureEvidence: sig.Evidence,
	}
	if t, ok := ccpool.ParseMetaTime(row.Meta[ccpool.MetaKeyLaunchedAt]); ok {
		f.Started = t
	}
	if row.LastActivityAt > 0 {
		f.LastTranscript = time.Unix(row.LastActivityAt, 0)
	}
	return f
}

// workEvidence is the work evidence of the dispatched bead: the worktree and
// branch the session left, commits ahead with their subjects, dirty state and
// the changed files, bounded and failing soft.
func (r *ccpoolRun) workEvidence(ctx context.Context, d DispatchContext, name string) string {
	r.sigMu.Lock()
	cwd := r.row.CWD
	r.sigMu.Unlock()
	return beads.WorkEvidence(parknote.Gather(ctx, parknote.Input{
		Session: name, Display: d.Role.DisplayName(r.deps.Cfg.SessionPrefix, d.Item.ID),
		Role: d.Role.Name, Bead: d.Item.ID,
		Dirs: []string{r.deps.Cfg.RepoRoot, cwd}, Git: r.deps.ParkGit, Run: r.deps.ParkRun,
	}))
}

// leaseNote says whether the dispatch's worktree is a managed lease, which
// preserves unsaved work after the session is gone.
func leaseNote(d DispatchContext) string {
	if d.Role.CCPool != nil && usesWorktreeIsolation(d.Role.CCPool.Isolation) {
		return "- worktree: a managed lease, which preserves unsaved work after the session is gone\n"
	}
	return "- worktree: not a managed lease; unsaved work may not survive the session\n"
}

// stopContent builds the body content of a stop: the ask (the default of the
// cause), the session evidence plus the case's own lines, and the work evidence.
func (r *ccpoolRun) stopContent(ctx context.Context, d DispatchContext, name string, extra string) beads.StopContent {
	return beads.StopContent{
		Evidence: beads.SessionEvidence(r.sessionFacts(d, name)) + extra,
		Work:     r.workEvidence(ctx, d, name),
	}
}

// reportedEscalation says whether the dispatch report carries escalated: a
// request was filed, reused or handed up, or a label was written.
func reportedEscalation(out beads.StopOutcome) bool {
	return out.Reported() || (out.Labeled && out.LabelErr == nil)
}

// stopErr wraps err so the dispatch report carries the request id of out.
func stopErr(err error, out beads.StopOutcome) error {
	if out.Request == "" {
		return err
	}
	return &filedStop{err: err, request: out.Request}
}

// claimErrOf is the error of the claim release a stop's outcome reflects: the
// claim step's, or the label write's (which carries the release in degraded
// mode and on a hand-up). A closed bead or a skip wrote nothing to release.
func claimErrOf(out beads.StopOutcome) error {
	if out.ClaimErr != nil {
		return out.ClaimErr
	}
	return out.LabelErr
}

// waitBoundContent is the case 3 body: the wait bound, the session's state,
// liveness and last activity as last observed and how the handler read them,
// and who holds the claim.
func (r *ccpoolRun) waitBoundContent(ctx context.Context, d DispatchContext, name string, maxWait time.Duration) beads.StopContent {
	r.sigMu.Lock()
	row, ok, ex := r.row, r.rowOK, r.exit
	r.sigMu.Unlock()
	pool := "default"
	if d.Role.CCPool != nil && d.Role.CCPool.PoolDir != "" {
		pool = d.Role.CCPool.PoolDir
	}
	var b strings.Builder
	fmt.Fprintf(&b, "- wait bound: %s; the bead was not complete when it passed\n", maxWait)
	switch {
	case ok:
		fmt.Fprintf(&b, "- session state as last observed: %s, live %t, last activity %s\n", row.State, row.Live, activityOf(row))
	case ex.Observed:
		fmt.Fprintf(&b, "- session state as last observed: %s, live %t (the pool row was not present at the last poll)\n", ex.State, ex.Live)
	default:
		b.WriteString("- session state as last observed: not available\n")
	}
	fmt.Fprintf(&b, "- pool: %s; the handler read the state from `ccpool list` for the session %s and the bead from `bd show`; repeat both on a host that can run them\n", pool, name)
	holder := "not available"
	if iss, err := beads.ShowObj(ctx, r.deps.BD, d.Item.ID); err == nil {
		holder = "none"
		if strings.TrimSpace(iss.Assignee) != "" {
			holder = iss.Assignee
		}
		holder += " (status " + iss.Status + ")"
	}
	fmt.Fprintf(&b, "- claim held by: %s. The handler keeps the claim; releasing it while the session is alive lets two sessions work the bead\n", holder)
	return beads.StopContent{
		Ask:      beads.DefaultAsk(beads.CauseSessionTimeout) + " Determine whether it is alive; if it is gone, release the claim and say whether the work can be resumed.",
		Evidence: beads.SessionEvidence(r.sessionFacts(d, name)) + b.String(),
		Work:     r.workEvidence(ctx, d, name),
	}
}

func activityOf(row ccpool.Session) string {
	if row.LastActivityAt <= 0 {
		return "not available"
	}
	return time.Unix(row.LastActivityAt, 0).UTC().Format(time.RFC3339)
}
