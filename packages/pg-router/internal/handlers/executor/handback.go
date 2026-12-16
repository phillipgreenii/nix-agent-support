package executor

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/phillipgreenii/pg-failsig"
	"github.com/phillipgreenii/pg-router/api/participant"
	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
	"github.com/phillipgreenii/pg-router/internal/handlers/originprobe"
	"github.com/phillipgreenii/pg-router/internal/handlers/parknote"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
)

// Hand-back counting (INV-CCH-43). A close-or-handback worker that cannot
// finish releases its bead open; the router offers it again on the next poll.
// Without a count that is a livelock (the 2026-12-03 incident: five sessions
// each found a committed fix, failed to push and handed back). The handler
// therefore classifies every hand-back, records it, and escalates a bead whose
// hand-backs stop making progress on its work branch. The state lives on the
// bead (labels and metadata), never in the handler.

// OutcomeHandedBack is the dispatch_end outcome of a dispatch whose worker
// released the bead open instead of closing it.
const OutcomeHandedBack = "handed-back"

// handbackEscalateAfter is how many consecutive no-progress hand-backs
// escalate a bead (the operator's ruling of 2026-12-16: 2).
const handbackEscalateAfter = 2

// OriginHolder is the part of the origin gate a dispatch's end feeds
// (INV-CCH-10): a git-auth end holds the origin, any other end resets the hold.
// *originprobe.Prober implements it. nil disables both.
type OriginHolder interface {
	ReportGitAuth(repoRoot, evidence string)
	ReportNotGitAuth(repoRoot string)
}

// handbackRecord is what processHandback learned about one hand-back, carried to
// the dispatch_end record and the report.
type handbackRecord struct {
	signature failsig.Result
	// strikes is the count of no-progress hand-backs after this one.
	strikes int
	// progress is true when the work branch head moved since the last hand-back
	// (the strike record was reset).
	progress bool
	// counted is false for a hand-back that is exempt from the count (git-auth).
	counted   bool
	escalated bool
}

// classifyHandbackText is classifyText for a hand-back comment: the worker's own
// HANDBACK line first, then the raw text. The evidence is never empty.
func classifyHandbackText(text string) failsig.Result {
	res := failsig.ClassifyHandback(text)
	if res.Evidence != "" {
		return res
	}
	ev := failsig.Redact(text)
	if len(ev) > failsig.MaxEvidenceLen {
		ev = ev[:failsig.MaxEvidenceLen]
		for len(ev) > 0 && !utf8.ValidString(ev) {
			ev = ev[:len(ev)-1]
		}
	}
	if ev == "" {
		ev = "no comment"
	}
	res.Evidence = ev
	return res
}

// handbackSignature names why the worker handed back: its latest comment
// (HANDBACK line, then raw text), and, when that says nothing (unknown), the
// signature captured from the session's transcript tail and exit facts.
func (r *ccpoolRun) handbackSignature(ctx context.Context, beadID string) failsig.Result {
	session := r.captureSignature() // before any teardown (INV-CCH-9)
	text, err := beads.LatestComment(ctx, r.deps.BD, beadID)
	if err != nil {
		slog.Warn("hand-back: latest comment unreadable; classifying the session alone", "bead", beadID, "err", err)
	}
	res := classifyHandbackText(text)
	if res.Signature == failsig.Unknown {
		return session
	}
	return res
}

func (r *ccpoolRun) handbackWork(ctx context.Context, d DispatchContext) parknote.HandbackState {
	r.sigMu.Lock()
	cwd := r.row.CWD
	r.sigMu.Unlock()
	in := parknote.Input{
		Bead: d.Item.ID, Dirs: []string{r.deps.Cfg.RepoRoot, cwd},
		Git: r.deps.ParkGit, Run: r.deps.ParkRun,
	}
	if r.deps.HandbackWork != nil {
		return r.deps.HandbackWork(ctx, in)
	}
	return parknote.Handback(ctx, in)
}

// processHandback records one hand-back of a close-or-handback role after the
// wait loop has decided the dispatch completed by hand-back and this dispatch
// owns the outcome. It never fails the dispatch: every write is best effort and
// logged.
//
//   - git-auth (the worker's stated reason or the transcript) counts no strike
//     and leaves the stamp alone: the cause is the origin's login, not the bead
//     (the hold of INV-CCH-10 handles it).
//   - Otherwise the work branch head is compared with the head stamped at the
//     previous hand-back. The first hand-back only stamps. The same head is one
//     no-progress strike, a handback:<session> label. A different head resets
//     the strikes and re-stamps.
//   - At handbackEscalateAfter strikes the bead is escalated (never human) and
//     released in one update, after a findings comment naming the signatures and
//     each unpushed commit by patch id.
func (r *ccpoolRun) processHandback(ctx context.Context, d DispatchContext, name string) {
	id := d.Item.ID
	rec := &handbackRecord{signature: r.handbackSignature(ctx, id)}
	r.handback = rec
	sig := rec.signature.Signature
	slog.Info("worker handed the bead back", "role", d.Role.Name, "bead", id, "session", name,
		"failure_signature", string(sig), "signature_evidence", rec.signature.Evidence)
	if d.Role.CCPool.Completion != roles.CloseOrHandback || sig == failsig.GitAuth {
		return
	}
	rec.counted = true
	iss, err := beads.ShowObj(ctx, r.deps.BD, id)
	if err != nil {
		slog.Warn("hand-back: bead unreadable; no strike counted", "bead", id, "err", err)
		rec.counted = false
		return
	}
	work := r.handbackWork(ctx, d)
	prev := iss.MetaString(beads.MetaHandbackHead)
	sigs := beads.AppendHandbackSig(iss.MetaString(beads.MetaHandbackSigs), string(sig))
	switch {
	case prev == "":
		// The first hand-back: nothing to compare with, so stamp only.
		rec.progress = true
		r.warn(beads.StampHandback(ctx, r.deps.BD, id, work.Head, sigs), "stamp the first hand-back", id)
		return
	case work.Head != prev:
		rec.progress = true
		r.warn(beads.ResetHandbacks(ctx, r.deps.BD, id, iss, work.Head), "reset the strikes after progress", id)
		r.warn(beads.StampHandback(ctx, r.deps.BD, id, work.Head, string(sig)), "stamp the hand-back", id)
		return
	}
	// No progress: one strike for this session. The label set makes a repeat of
	// the same session idempotent.
	if err := beads.RecordHandback(ctx, r.deps.BD, id, name); err != nil {
		slog.Warn("hand-back: strike label not written", "bead", id, "err", err)
		return
	}
	rec.strikes = beads.HandbackCount(withLabel(iss, beads.HandbackLabelPrefix+name))
	r.warn(beads.StampHandback(ctx, r.deps.BD, id, work.Head, sigs), "stamp the hand-back", id)
	if rec.strikes < handbackEscalateAfter {
		return
	}
	note := handbackNote(rec.strikes, sigs, work.Unpushed)
	if err := beads.EscalateAndUnclaimHeld(ctx, r.deps.BD, id, note); err != nil {
		slog.Error("hand-back: escalation did not land", "bead", id, "err", err)
		return
	}
	rec.escalated = true
}

func (r *ccpoolRun) warn(err error, what, bead string) {
	if err != nil {
		slog.Warn("hand-back: "+what+" failed", "bead", bead, "err", err)
	}
}

// withLabel is iss with label added when it is not already there.
func withLabel(iss beads.Issue, label string) beads.Issue {
	if iss.HasLabel(label) {
		return iss
	}
	iss.Labels = append(append([]string(nil), iss.Labels...), label)
	return iss
}

// handbackNote is the findings comment written before the escalation: why the
// bead was escalated, the signatures of its hand-backs, and every unpushed
// commit by `git patch-id --stable`.
func handbackNote(strikes int, sigs string, unpushed []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Handler findings: this bead was handed back %d times in a row with no new commit on its work branch, "+
		"so the pg-router-ccpool-handler escalated it (escalated, never human) and released the claim. "+
		"The escalation-triager decides what happens next.\n", strikes)
	fmt.Fprintf(&b, "Hand-back failure signatures, oldest first: %s.\n", orNone(sigs))
	if len(unpushed) == 0 {
		b.WriteString("Unpushed commits on the work branch: none found.")
	} else {
		b.WriteString("Unpushed commits on the work branch (git patch-id --stable): ")
		b.WriteString(strings.Join(unpushed, "; "))
		b.WriteString(".")
	}
	return b.String()
}

func orNone(s string) string {
	if s == "" {
		return "none recorded"
	}
	return s
}

// resetHandbacksOnClose clears the no-progress record of a bead that closed,
// from the labels the last bead read already carried (no extra bd read).
func (r *ccpoolRun) resetHandbacksOnClose(ctx context.Context, beadID string) {
	if r.lastObs == nil {
		return
	}
	iss := beads.Issue{Labels: r.lastObs.Labels}
	if err := beads.ResetHandbacks(ctx, r.deps.BD, beadID, iss, ""); err != nil {
		slog.Warn("close: handback strikes not cleared", "bead", beadID, "err", err)
	}
}

// handbackReport is the report of a dispatch that ended by hand-back: the
// handed-back verb, plus escalated when the bead was escalated.
func handbackReport(rec *handbackRecord, beadID string) participant.Report {
	refs := []participant.Ref{{Type: "bead", ID: beadID}}
	acts := []participant.Action{{Verb: participant.HandedBack, Refs: refs}}
	if rec != nil && rec.escalated {
		acts = append(acts, participant.Action{Verb: participant.Escalated, Refs: refs})
	}
	return participant.Report{Actions: acts}
}

// handbackFields are the extra fields of a hand-back's dispatch_end record.
func handbackFields(rec *handbackRecord) map[string]any {
	return map[string]any{
		"failure_signature":  string(rec.signature.Signature),
		"signature_evidence": rec.signature.Evidence,
		"counted":            rec.counted,
		"progress":           rec.progress,
		"strikes":            rec.strikes,
		"escalated":          rec.escalated,
	}
}

// reportOrigin tells the origin gate how this dispatch ended (INV-CCH-10): a
// git-auth hand-back or death holds the origin, any other end of a dispatch
// that reached its outcome resets the hold. An interrupted, superseded or
// peer-held dispatch says nothing.
func (r *ccpoolRun) reportOrigin(d DispatchContext, werr error) {
	if r.deps.OriginHold == nil || d.Role.CCPool == nil {
		return
	}
	root := originprobe.DispatchRepoRoot(d.Role, r.deps.Cfg)
	if root == "" {
		return
	}
	var res failsig.Result
	switch {
	case werr == nil && r.handback != nil:
		res = r.handback.signature
	case werr == nil:
		r.deps.OriginHold.ReportNotGitAuth(root)
		return
	case errors.Is(werr, context.Canceled), errors.Is(werr, context.DeadlineExceeded),
		errors.Is(werr, ErrSuperseded), errors.Is(werr, ErrPeerHeld):
		return
	default:
		res = r.captureSignature()
	}
	if res.Signature == failsig.GitAuth {
		r.deps.OriginHold.ReportGitAuth(root, res.Evidence)
		return
	}
	r.deps.OriginHold.ReportNotGitAuth(root)
}
