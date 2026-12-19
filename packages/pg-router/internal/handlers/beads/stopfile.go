package beads

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Event-log record kinds the filing primitive writes. Every record uses the
// log's envelope (time, level, kind, msg) and snake_case fields; in every
// record `session` is the pool session's external id, the same id as the
// request's stop_session.
const (
	// EventFiled is one record per filing or reuse: role, bead, session, cause,
	// rung, support_request, reused, repeat.
	EventFiled = "support_request_filed"
	// EventDegraded is one record per use of degraded mode: role, bead, session,
	// cause, reason and, when a stray could not be withdrawn, unwithdrawn.
	EventDegraded = "support_request_degraded"
	// EventSkipped is one record per stop that files nothing: role, bead,
	// session, cause, reason.
	EventSkipped = "support_request_skipped"
	// EventTypeMissing is the janitor run's warning for a tracker that lacks
	// the support-request type: role, tracker.
	EventTypeMissing = "support_request_type_missing"
)

// SkipReason is the reason of a support_request_skipped record.
type SkipReason string

const (
	// SkipLabeledWorkBead: the work bead already carries escalated or a human
	// label, so it gets the label write of before and nothing is filed.
	SkipLabeledWorkBead SkipReason = "labeled-work-bead"
	// SkipNotOpenUnassigned: an unclaimed end whose re-read shows the bead is
	// no longer open and unassigned.
	SkipNotOpenUnassigned SkipReason = "not-open-unassigned"
)

// DegradedReason is the reason of a support_request_degraded record. There are
// exactly two.
type DegradedReason string

const (
	// DegradedTypeUnregistered: the tracker's registered types do not name
	// support-request.
	DegradedTypeUnregistered DegradedReason = "type-unregistered"
	// DegradedFileFailed: the create, the edge or the read-back returned an
	// error or disagreed, or the registered-types read itself failed.
	DegradedFileFailed DegradedReason = "file-failed"
)

// EventLog is the event-log writer seam (eventlog.Writer satisfies it). Callers
// with no log pass a nil interface, never a typed nil pointer.
type EventLog interface {
	Emit(level, kind, msg string, fields map[string]any) error
}

// StopResult says what a stop did.
type StopResult string

const (
	// StopFiled: a new request was filed, its edge verified and the claim step run.
	StopFiled StopResult = "filed"
	// StopReused: an open same-cause request was reused.
	StopReused StopResult = "reused"
	// StopHandedUp: the dispatched bead is itself a support-request and was
	// handed up one rung; nothing was filed.
	StopHandedUp StopResult = "handed-up"
	// StopClosedBead: the bead is closed; nothing was written.
	StopClosedBead StopResult = "closed-bead"
	// StopSkipped: nothing was filed (see Outcome.Skip); a labeled work bead got
	// the case's label write.
	StopSkipped StopResult = "skipped"
	// StopDegraded: degraded mode ran the case's label write (see Outcome.Reason).
	StopDegraded StopResult = "degraded"
)

// Verified is what the claim step receives once the filing is verified: the
// request and the work bead as read back.
type Verified struct {
	Request string
	Rung    Rung
	// Bead is the work bead as the read-back saw it (open blocks dependency on
	// Request included).
	Bead Issue
}

// StopInput is one code-written stop.
type StopInput struct {
	// Role is the dispatched role's name; Bead the stopped work bead; Session
	// the pool session's external id (the request's stop_session).
	Role, Bead, Session string
	Cause               StopCause
	// TriageRole is the code's isTriageRole for the role. It feeds the rung
	// table only.
	TriageRole bool
	// RequestLabels are the role's request_labels: the only labels, besides the
	// rung's, that the request carries.
	RequestLabels []string
	// Content is the case's contribution to the request's body.
	Content StopContent
	// Record is the stop's record: written as ONE comment on a reused or
	// handed-up request. It is not written on a new request (the body carries it).
	Record string
	// KeepClaim makes a hand-up add the label and release nothing (a wait bound).
	KeepClaim bool
	// RequireOpenUnassigned makes the stop file only when the re-read shows the
	// bead `open` and unassigned; otherwise nothing is written but one skipped
	// record, reason not-open-unassigned (unclaimed-end).
	RequireOpenUnassigned bool
	// LabelWrite is the case's write of before support-requests existed (the
	// labels, and the comments of that case). The primitive runs it for a
	// labeled work bead and in degraded mode; a case never decides when.
	LabelWrite func(ctx context.Context) error
	// ClaimStep is the case's claim step; the primitive runs it only after the
	// read-back shows an open blocks dependency of the work bead on the request.
	// Nil means no claim step (a wait bound keeps the claim; an unclaimed end has
	// none).
	ClaimStep func(ctx context.Context, v Verified) error
	// Log receives the event-log records; nil writes none.
	Log EventLog
}

// StopOutcome is what FileStop did.
type StopOutcome struct {
	Result StopResult
	// Request is the id of the request filed, reused or handed up ("" when none).
	Request string
	// Rung is the rung the request started on, the reused request's own rung, or
	// the rung a handed-up request holds AFTER the hand-up.
	Rung Rung
	// Reused: an open same-cause request was reused. Repeat: the request started
	// on the operator rung because a counted closed same-cause request existed.
	Reused, Repeat bool
	// Skip is the reason of a StopSkipped; Reason of a StopDegraded.
	Skip   SkipReason
	Reason DegradedReason
	// Unwithdrawn lists the strays the rollback could not withdraw.
	Unwithdrawn []string
	// Labeled is true when a label was written (the dispatch report's escalated
	// boolean): a labeled work bead, degraded mode, or a hand-up that added one.
	Labeled bool
	// ClaimErr is the claim step's error; the request stays filed. LabelErr is
	// the error of the case's label write, when it ran.
	ClaimErr, LabelErr error
}

// Reported is true when the dispatch report carries support_request: the
// request was filed, reused or handed up.
func (o StopOutcome) Reported() bool { return o.Request != "" }

func (in StopInput) emit(level, kind, msg string, extra map[string]any) {
	if in.Log == nil {
		return
	}
	f := map[string]any{"role": in.Role, "bead": in.Bead, "session": in.Session, "cause": string(in.Cause)}
	for k, v := range extra {
		f[k] = v
	}
	_ = in.Log.Emit(level, kind, msg, f)
}

// FileStop is the one filing primitive of every code-written stop (INV-CCH-46),
// a Template Method: the sequence is fixed and each case supplies the cause,
// the body content, the claim step and its degraded write. It
//
//  1. re-reads the bead; a closed bead gets no write;
//  2. hands a dispatched support-request up one rung and files nothing;
//  3. gives a work bead that already carries escalated or a human label the
//     case's label write and files nothing (one skipped record);
//  4. reads the registered types; a tracker without support-request takes
//     degraded mode;
//  5. lists the bead's blockers, keeps the support-requests of this cause,
//     reuses an open one, and starts a new one on the operator rung when a
//     counted (closed, not withdrawn) one exists;
//  6. creates the request and its blocks edge in ONE bd create (after a reuse it
//     adds the edge with a separate call only when missing);
//  7. reads the work bead and the request back;
//  8. only when the read-back shows an open blocks dependency runs the claim
//     step; and
//  9. writes the support_request_filed record.
//
// A create, edge or read-back failure withdraws the stray request, writes one
// support_request_degraded record and runs the case's label write. FileStop
// never computes a rung for a case: the starting rung is StartingRung, raised
// to the operator rung on a repeat. The returned error is set only when the
// bead could not be re-read (nothing was written).
func FileStop(ctx context.Context, r Runner, in StopInput) (StopOutcome, error) {
	if !in.Cause.Valid() {
		return StopOutcome{}, fmt.Errorf("file stop %s: unknown cause %q", in.Bead, in.Cause)
	}
	iss, err := ShowObj(ctx, r, in.Bead)
	if err != nil {
		return StopOutcome{}, fmt.Errorf("file stop %s: re-read: %w", in.Bead, err)
	}
	if iss.Status == "closed" {
		return StopOutcome{Result: StopClosedBead}, nil
	}
	// An unclaimed end on a bead that is no longer open and unassigned writes
	// nothing, a dispatched support-request included.
	if in.RequireOpenUnassigned && (iss.Status != "open" || strings.TrimSpace(iss.Assignee) != "") {
		in.emit("info", EventSkipped, "support request skipped: bead is not open and unassigned",
			map[string]any{"reason": string(SkipNotOpenUnassigned)})
		return StopOutcome{Result: StopSkipped, Skip: SkipNotOpenUnassigned}, nil
	}
	if iss.Type == RequestType {
		return handUpOutcome(ctx, r, in, iss)
	}
	if hasStopLabel(iss) {
		out := StopOutcome{Result: StopSkipped, Skip: SkipLabeledWorkBead}
		out.LabelErr = runLabelWrite(ctx, in)
		out.Labeled = true
		in.emit("info", EventSkipped, "support request skipped: bead already carries an escalation label",
			map[string]any{"reason": string(SkipLabeledWorkBead)})
		return out, nil
	}

	types, err := RegisteredTypes(ctx, r)
	if err != nil {
		return degrade(ctx, r, in, DegradedFileFailed, nil), nil
	}
	if !slices.Contains(types, RequestType) {
		return degrade(ctx, r, in, DegradedTypeUnregistered, nil), nil
	}

	hist, err := StopRequests(ctx, r, in.Bead, in.Cause)
	if err != nil {
		return degrade(ctx, r, in, DegradedFileFailed, nil), nil
	}

	out := StopOutcome{}
	var stray []string
	switch {
	case hist.Open != nil:
		out.Result, out.Request, out.Reused = StopReused, hist.Open.ID, true
		if err := ensureEdge(ctx, r, in.Bead, hist.Open.ID); err != nil {
			return degrade(ctx, r, in, DegradedFileFailed, nil), nil
		}
	default:
		out.Result = StopFiled
		out.Rung = StartingRung(in.Cause, in.TriageRole)
		var earlier *earlierResponse
		if hist.Counted != nil {
			out.Repeat, out.Rung = true, RungHuman
			earlier = readEarlier(ctx, r, *hist.Counted)
		}
		body, err := renderStopBody(in.Cause, iss, in.Content, earlier)
		if err != nil {
			return degrade(ctx, r, in, DegradedFileFailed, nil), nil
		}
		id, err := createRequest(ctx, r, in, iss, out.Rung, body)
		if err != nil {
			return degrade(ctx, r, in, DegradedFileFailed, nil), nil
		}
		out.Request = id
		stray = []string{id}
	}

	rung, err := readBack(ctx, r, in, out)
	if err != nil {
		slog.Error("support-request read-back failed; falling back to the label write",
			"bead", in.Bead, "request", out.Request, "err", err)
		if out.Reused {
			stray = nil // the reused request was not ours to withdraw
		}
		return degrade(ctx, r, in, DegradedFileFailed, stray), nil
	}
	if out.Reused {
		out.Rung = rung.rung
		if in.Record != "" {
			if err := Comment(ctx, r, out.Request, in.Record); err != nil {
				slog.Error("stop record not written on the reused request", "request", out.Request, "err", err)
			}
		}
	}
	if in.ClaimStep != nil {
		out.ClaimErr = in.ClaimStep(ctx, Verified{Request: out.Request, Rung: out.Rung, Bead: rung.bead})
	}
	in.emit("info", EventFiled, "support request filed", map[string]any{
		"rung": string(out.Rung), "support_request": out.Request, "reused": out.Reused, "repeat": out.Repeat,
	})
	return out, nil
}

func hasStopLabel(iss Issue) bool {
	if iss.HasLabel(LabelEscalated) {
		return true
	}
	for _, l := range HumanLabels {
		if iss.HasLabel(l) {
			return true
		}
	}
	return false
}

func runLabelWrite(ctx context.Context, in StopInput) error {
	if in.LabelWrite == nil {
		return nil
	}
	return in.LabelWrite(ctx)
}

// degrade is degraded mode: it withdraws each stray request best effort, names
// one that could not be withdrawn in ONE comment on the work bead, writes one
// support_request_degraded record and runs the case's label write.
func degrade(ctx context.Context, r Runner, in StopInput, reason DegradedReason, stray []string) StopOutcome {
	out := StopOutcome{Result: StopDegraded, Reason: reason, Labeled: true}
	for _, id := range stray {
		if err := WithdrawRequest(ctx, r, id); err != nil {
			slog.Error("stray support-request not withdrawn", "request", id, "err", err)
			out.Unwithdrawn = append(out.Unwithdrawn, id)
		}
	}
	if len(out.Unwithdrawn) > 0 {
		note := "A support-request filed for this stop could not be withdrawn and may block no bead: " +
			strings.Join(out.Unwithdrawn, ", ") + ". Withdraw it (resolution withdrawn) or close it."
		if err := Comment(ctx, r, in.Bead, note); err != nil {
			slog.Error("unwithdrawn-request comment not written", "bead", in.Bead, "err", err)
		}
	}
	extra := map[string]any{"reason": string(reason)}
	if len(out.Unwithdrawn) > 0 {
		extra["unwithdrawn"] = out.Unwithdrawn
	}
	in.emit("warn", EventDegraded, "support request degraded: "+string(reason), extra)
	out.LabelErr = runLabelWrite(ctx, in)
	return out
}

// requestLabels is the create call's label list: the rung's labels, then the
// role's request_labels (reserved or non-plain tokens dropped: the role loader
// rejects them, so this is only a guard), without repeats.
func requestLabels(rung Rung, extra []string) []string {
	labels := slices.Clone(rung.Labels())
	for _, l := range extra {
		if !IsPlainLabel(l) || slices.Contains(labels, l) {
			continue
		}
		labels = append(labels, l)
	}
	return labels
}

// plainLabel is the helper's plain-token rule for a label.
var plainLabel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+-]*$`)

// reservedRequestLabels are the labels the rung owns; a role MUST NOT name them.
var reservedRequestLabels = []string{LabelEscalated, LabelHuman, LabelAttention}

// IsPlainLabel reports whether l is a plain label token the role setting
// request_labels may carry: it matches the helper's token rule and is not one of
// the labels the rung owns (escalated, human, attention).
func IsPlainLabel(l string) bool {
	return plainLabel.MatchString(l) && !slices.Contains(reservedRequestLabels, l)
}

// maxTitleRunes is bd's cap on a bead title.
const maxTitleRunes = 500

func titleOf(in StopInput) string {
	ask := in.Content.Ask
	if strings.TrimSpace(ask) == "" {
		ask = DefaultAsk(in.Cause)
	}
	t := oneLine(ask)
	if utf8.RuneCountInString(t) > maxTitleRunes {
		rs := []rune(t)
		t = string(rs[:maxTitleRunes])
	}
	return t
}

// createRequest creates the request and its blocks edge in ONE bd create. All
// bead-derived text is a discrete argv element.
func createRequest(ctx context.Context, r Runner, in StopInput, iss Issue, rung Rung, body string) (string, error) {
	meta, err := json.Marshal(map[string]string{
		MetaKind: KindFor(in.Cause), MetaFiledBy: FiledByHandler,
		MetaStopCause: string(in.Cause), MetaStopSession: in.Session,
	})
	if err != nil {
		return "", err
	}
	args := []string{
		"create", "--type", RequestType, "--title", titleOf(in), "--description", body,
		"--priority", strconv.Itoa(iss.Priority), "--deps", "blocks:" + in.Bead,
		"--metadata", string(meta),
	}
	if labels := requestLabels(rung, in.RequestLabels); len(labels) > 0 {
		args = append(args, "--labels", strings.Join(labels, ","))
	}
	args = append(args, "--silent")
	out, err := r.Run(ctx, args...)
	if err != nil {
		return "", fmt.Errorf("create support-request for %s: %w", in.Bead, err)
	}
	f := strings.Fields(strings.TrimSpace(out))
	if len(f) == 0 {
		return "", fmt.Errorf("create support-request for %s: no id printed", in.Bead)
	}
	return f[len(f)-1], nil
}

// ensureEdge reads the work bead's dependencies and adds the blocks edge on
// request with a separate `bd dep add` only when it is missing.
func ensureEdge(ctx context.Context, r Runner, bead, request string) error {
	iss, err := ShowObj(ctx, r, bead)
	if err != nil {
		return fmt.Errorf("read %s: %w", bead, err)
	}
	if hasOpenEdge(iss, request) {
		return nil
	}
	if _, err := r.Run(ctx, "dep", "add", bead, request); err != nil {
		return fmt.Errorf("add edge %s -> %s: %w", bead, request, err)
	}
	return nil
}

func hasOpenEdge(iss Issue, request string) bool {
	return slices.ContainsFunc(iss.Dependencies, func(d Dependency) bool {
		return d.ID == request && d.DependencyType == blocksType && d.Status != "closed"
	})
}

type readBackResult struct {
	bead Issue
	rung Rung
}

// readBack reads the work bead and the request back. It requires an open blocks
// dependency of the bead on the request, and the request to be of the right type
// and open; for a request just filed it also checks the priority, the labels and
// the metadata.
func readBack(ctx context.Context, r Runner, in StopInput, out StopOutcome) (readBackResult, error) {
	bead, err := ShowObj(ctx, r, in.Bead)
	if err != nil {
		return readBackResult{}, fmt.Errorf("read back %s: %w", in.Bead, err)
	}
	if !hasOpenEdge(bead, out.Request) {
		return readBackResult{}, fmt.Errorf("%s has no open blocks dependency on %s", in.Bead, out.Request)
	}
	req, err := ShowObj(ctx, r, out.Request)
	if err != nil {
		return readBackResult{}, fmt.Errorf("read back %s: %w", out.Request, err)
	}
	if req.Type != RequestType {
		return readBackResult{}, fmt.Errorf("%s has type %q, want %s", out.Request, req.Type, RequestType)
	}
	if req.Status == "closed" {
		return readBackResult{}, fmt.Errorf("%s is closed", out.Request)
	}
	rung := RungEscalated
	if req.HasLabel(LabelHuman) {
		rung = RungHuman
	}
	if !out.Reused {
		if req.Priority != bead.Priority {
			return readBackResult{}, fmt.Errorf("%s has priority %d, want %d", out.Request, req.Priority, bead.Priority)
		}
		want := requestLabels(out.Rung, in.RequestLabels)
		for _, l := range want {
			if !req.HasLabel(l) {
				return readBackResult{}, fmt.Errorf("%s lacks label %q", out.Request, l)
			}
		}
		for _, l := range req.Labels {
			if !slices.Contains(want, l) {
				return readBackResult{}, fmt.Errorf("%s carries label %q that was not asked for", out.Request, l)
			}
		}
		for k, v := range map[string]string{
			MetaKind: KindFor(in.Cause), MetaFiledBy: FiledByHandler,
			MetaStopCause: string(in.Cause), MetaStopSession: in.Session,
		} {
			if got := req.MetaString(k); got != v {
				return readBackResult{}, fmt.Errorf("%s metadata %q is %q, want %q", out.Request, k, got, v)
			}
		}
		rung = out.Rung
	}
	return readBackResult{bead: bead, rung: rung}, nil
}

// WithdrawRequest closes an open request as withdrawn: the resolution and
// responder metadata first, then the close. A re-run on a half-withdrawn
// request converges.
func WithdrawRequest(ctx context.Context, r Runner, id string) error {
	return CloseRequest(ctx, r, id, ResolutionWithdrawn, "withdrawn: the stop that filed this request did not complete")
}

// CloseRequest records a request's resolution (with responder = agent) with
// `bd update --set-metadata` BEFORE it closes the request with `bd close`, and
// does not close a request whose metadata write failed.
func CloseRequest(ctx context.Context, r Runner, id, resolution, reason string) error {
	if _, err := r.Run(ctx, "update", id,
		"--set-metadata", MetaResolution+"="+resolution,
		"--set-metadata", MetaResponder+"="+ResponderAgent); err != nil {
		return fmt.Errorf("record resolution of %s: %w", id, err)
	}
	if _, err := r.Run(ctx, "close", id, "--reason", reason); err != nil {
		return fmt.Errorf("close %s: %w", id, err)
	}
	return nil
}
