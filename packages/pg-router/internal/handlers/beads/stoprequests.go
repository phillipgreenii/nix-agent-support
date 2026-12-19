package beads

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
)

// typeName is the shape of one registered type name in `bd config get
// types.custom` output.
var typeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// RegisteredTypes reads the tracker's custom bead types with `bd config get
// types.custom` through r. A value that is not set (bd prints "(not set)"), or
// an empty one, is the empty list: the type is not registered. A non-zero exit,
// or output that cannot be read as a list of type names, is an error (degraded
// reason file-failed).
func RegisteredTypes(ctx context.Context, r Runner) ([]string, error) {
	out, err := r.Run(ctx, "config", "get", "types.custom")
	if err != nil {
		return nil, fmt.Errorf("read registered types: %w", err)
	}
	return parseTypes(out)
}

func parseTypes(out string) ([]string, error) {
	v := strings.TrimSpace(out)
	if v == "" || strings.Contains(v, "(not set)") {
		return nil, nil
	}
	var names []string
	for _, f := range strings.FieldsFunc(v, func(c rune) bool { return c == ',' || c == '\n' || c == ' ' || c == '\t' || c == '\r' }) {
		if !typeName.MatchString(f) {
			return nil, fmt.Errorf("read registered types: cannot read %q as a list of type names", Bound(v))
		}
		names = append(names, f)
	}
	return names, nil
}

// TypeRegistered reports whether the tracker behind r has registered the
// support-request type. The error is a read that failed or could not be
// understood.
func TypeRegistered(ctx context.Context, r Runner) (bool, error) {
	types, err := RegisteredTypes(ctx, r)
	if err != nil {
		return false, err
	}
	for _, t := range types {
		if t == RequestType {
			return true, nil
		}
	}
	return false, nil
}

// DetectDegraded reports the degraded-mode reason that applies to the tracker
// behind r BEFORE a create, or "" when filing may go ahead: type-unregistered
// when the type is not registered, file-failed when the read itself failed.
func DetectDegraded(ctx context.Context, r Runner) DegradedReason {
	ok, err := TypeRegistered(ctx, r)
	switch {
	case err != nil:
		return DegradedFileFailed
	case !ok:
		return DegradedTypeUnregistered
	}
	return ""
}

// Request is one support-request among a bead's blockers, with what the repeat
// check reads from it.
type Request struct {
	ID, Status, StopCause, Resolution string
}

// Open reports whether the request is not closed.
func (q Request) Open() bool { return q.Status != "closed" }

// StopHistory is the same-cause requests among a bead's blockers.
type StopHistory struct {
	// Open is an open same-cause request (the first listed), nil when none.
	Open *Request
	// Counted is the last-listed closed same-cause request whose resolution is
	// not withdrawn: an earlier response. Nil when none.
	Counted *Request
}

// blockerRow is one row of `bd dep list <bead> --json`: every blocker, open and
// closed, with its type and status. Metadata is kept raw because an edge
// record's metadata is a string and a show's is an object.
type blockerRow struct {
	ID             string          `json:"id"`
	Type           string          `json:"issue_type"`
	Status         string          `json:"status"`
	DependencyType string          `json:"dependency_type"`
	Metadata       json.RawMessage `json:"metadata"`
}

// StopRequests lists bead's blockers (`bd dep list <bead> --json`: the edge is
// the only link, so a request that also blocks another bead is still found),
// keeps the support-requests whose stop_cause is cause, and classifies them. It
// reads stop_cause and resolution from the listing when a row carries them as
// metadata, else with one `bd show` per request. A withdrawn request, another
// cause and another bead type are ignored.
func StopRequests(ctx context.Context, r Runner, bead string, cause StopCause) (StopHistory, error) {
	out, err := r.Run(ctx, "dep", "list", bead, "--json")
	if err != nil {
		return StopHistory{}, fmt.Errorf("list blockers of %s: %w", bead, err)
	}
	var rows []blockerRow
	if b := unwrapData([]byte(out)); len(strings.TrimSpace(string(b))) > 0 {
		if err := json.Unmarshal(b, &rows); err != nil {
			return StopHistory{}, fmt.Errorf("decode blockers of %s: %w", bead, err)
		}
	}
	var h StopHistory
	for _, row := range rows {
		if row.Type != RequestType || (row.DependencyType != "" && row.DependencyType != blocksType) {
			continue
		}
		q := Request{ID: row.ID, Status: row.Status}
		var meta map[string]any
		if len(row.Metadata) > 0 && json.Unmarshal(row.Metadata, &meta) == nil && meta != nil {
			q.StopCause, _ = meta[MetaStopCause].(string)
			q.Resolution, _ = meta[MetaResolution].(string)
		} else {
			iss, err := ShowObj(ctx, r, row.ID)
			if err != nil {
				return StopHistory{}, fmt.Errorf("read blocker %s of %s: %w", row.ID, bead, err)
			}
			q.Status = iss.Status
			q.StopCause, q.Resolution = iss.MetaString(MetaStopCause), iss.MetaString(MetaResolution)
		}
		if q.StopCause != string(cause) {
			continue
		}
		switch {
		case q.Open():
			if h.Open == nil {
				c := q
				h.Open = &c
			}
		case q.Resolution != ResolutionWithdrawn:
			c := q
			h.Counted = &c
		}
	}
	return h, nil
}

var askSection = regexp.MustCompile(`(?s)## Ask\n\n(.*?)(\n\n## |\z)`)

// readEarlier reads the counted earlier request so the new body can recount
// what it asked (its Ask section) and what the response was (its close reason).
// A part that cannot be read becomes a line saying so.
func readEarlier(ctx context.Context, r Runner, q Request) *earlierResponse {
	e := &earlierResponse{ID: q.ID, Ask: "not available", Response: "not available"}
	iss, err := ShowObj(ctx, r, q.ID)
	if err != nil {
		slog.Warn("earlier support-request not read; the repeat body says so", "request", q.ID, "err", err)
		return e
	}
	if m := askSection.FindStringSubmatch(iss.Description); m != nil {
		e.Ask = strings.TrimSpace(m[1])
	} else if iss.Title != "" {
		e.Ask = iss.Title
	}
	if resp := strings.TrimSpace(iss.CloseReason); resp != "" {
		e.Response = resp
	} else if q.Resolution != "" {
		e.Response = "resolution " + q.Resolution
	}
	return e
}

// HandUpResult is what handing a dispatched support-request up one rung did.
type HandUpResult struct {
	// Rung is the rung the request holds AFTER the hand-up.
	Rung Rung
	// Labeled is true when the update added a label.
	Labeled bool
	// Released is true when the update also released a held claim.
	Released bool
}

// HandUp hands a dispatched support-request up one rung in ONE update and
// creates no bead. iss is the request as the caller re-read it:
//   - neither escalated nor human: escalated is added, and a held claim is
//     released in the same update (guarded by the observed holder) unless
//     keepClaim;
//   - escalated: human and attention are added and escalated removed
//     (HandToHuman);
//   - human: no label changes.
//
// The stop is ONE comment on the request (record, when not empty), written
// first so the explanation is there when the label makes the request visible;
// the body is not rewritten. A failed update is returned (an ordinary failed
// label write: the claim is unchanged and the next dispatch repeats the stop).
func HandUp(ctx context.Context, r Runner, iss Issue, record string, keepClaim bool) (HandUpResult, error) {
	if record != "" {
		if err := Comment(ctx, r, iss.ID, record); err != nil {
			slog.Error("stop record not written on the support-request", "request", iss.ID, "err", err)
		}
	}
	switch {
	case iss.HasLabel(LabelHuman):
		return HandUpResult{Rung: RungHuman}, nil
	case iss.HasLabel(LabelEscalated):
		if err := HandToHuman(ctx, r, iss.ID); err != nil {
			return HandUpResult{Rung: RungEscalated}, err
		}
		return HandUpResult{Rung: RungHuman, Labeled: true}, nil
	}
	args := []string{"update", iss.ID, "--add-label", LabelEscalated}
	release := !keepClaim && iss.Status == "in_progress" && iss.Assignee != ""
	if release {
		args = append(args, "--status=open", "--assignee=")
		args = append(args, guardOf(iss)...)
	}
	if _, err := r.Run(ctx, args...); err != nil {
		slog.Error("hand-up of the support-request failed; it keeps its labels and claim",
			"request", iss.ID, "guard_stale", IsGuardStale(err), "err", err)
		return HandUpResult{}, fmt.Errorf("hand up %s: %w", iss.ID, err)
	}
	return HandUpResult{Rung: RungEscalated, Labeled: true, Released: release}, nil
}

// handUpOutcome is FileStop's hand-up branch: no support_request_filed record,
// no bead created.
func handUpOutcome(ctx context.Context, r Runner, in StopInput, iss Issue) (StopOutcome, error) {
	res, err := HandUp(ctx, r, iss, in.Record, in.KeepClaim)
	out := StopOutcome{Result: StopHandedUp, Request: iss.ID, Rung: res.Rung, Labeled: res.Labeled}
	if err != nil {
		out.LabelErr = err
		out.Request, out.Rung = "", ""
	}
	return out, nil
}
