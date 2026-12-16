// Package filing holds the verbs that write: File (one create plus its
// read-back), Release, and the rollback routine File runs when a stop fails.
package filing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/phillipgreenii/support-request/internal/tracker"
)

// RequestType is the bead type of a support request.
const RequestType = "support-request"

// Rung labels a request carries.
const (
	RungNone      = "none"
	RungEscalated = "escalated"
	RungHuman     = "human"
)

// Stage names of a failure line.
const (
	StageCreate   = "create"
	StageReadback = "readback"
)

// RollbackResult is what a rollback did, as the four csv values of a failure
// line.
type RollbackResult struct {
	Withdrawn []string
	Unlinked  []string
	Kept      []string
	Stranded  []string
}

// Complete reports whether nothing was stranded.
func (r RollbackResult) Complete() bool { return len(r.Stranded) == 0 }

// FileInput is one request to file.
type FileInput struct {
	Blocks string
	Kind   string
	Rung   string
	Title  string
	// Body is the rendered description; File hands it to bd through a file.
	Body string
	// Labels are the extra labels the caller passed (never human or escalated).
	Labels []string
	// Meta are the extra metadata pairs, in order, stored unchanged next to kind.
	Meta [][2]string
	// StopFiled are requests this stop already filed; StopLinked are requests
	// this stop already linked to Blocks. A failure rolls both back.
	StopFiled  []string
	StopLinked []string
}

// Filed is a request that was created and read back.
type Filed struct {
	ID       string
	Priority int
}

// Failure is a failed or mismatched file; Rollback says what was undone.
type Failure struct {
	Stage    string
	Mismatch bool
	Err      error
	Rollback RollbackResult
}

func (f *Failure) Error() string { return fmt.Sprintf("file %s: %v", f.Stage, f.Err) }

// RungLabels is the label a rung writes: none writes none; human writes human
// alone, never attention.
func RungLabels(rung string) []string {
	switch rung {
	case RungEscalated:
		return []string{"escalated"}
	case RungHuman:
		return []string{"human"}
	}
	return nil
}

// File reads the blocked bead, runs ONE bd create that joins the new request to
// it, and reads the request and the blocked bead's blockers back. A bead the
// tracker does not hold is an error wrapping tracker.ErrNotFound with nothing
// written. On a failed create or a read-back that disagrees it rolls back what
// the stop already did and returns a *Failure.
func File(ctx context.Context, c tracker.Client, in FileInput) (Filed, error) {
	blocked, err := c.ShowOne(ctx, in.Blocks)
	if err != nil {
		return Filed{}, err
	}
	labels := append(RungLabels(in.Rung), in.Labels...)
	meta := map[string]string{"kind": in.Kind}
	for _, kv := range in.Meta {
		meta[kv[0]] = kv[1]
	}
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return Filed{}, err
	}

	tmp, err := os.CreateTemp("", "support-request-body-*.md")
	if err != nil {
		return Filed{}, err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.WriteString(in.Body); err != nil {
		_ = tmp.Close()
		return Filed{}, err
	}
	if err := tmp.Close(); err != nil {
		return Filed{}, err
	}

	id, err := c.Create(ctx, tracker.CreateArgs{
		Type: RequestType, Title: in.Title, BodyFile: tmp.Name(), Priority: blocked.Priority,
		Blocks: in.Blocks, MetadataJSON: string(metaJSON), Labels: labels,
	})
	if err != nil {
		return Filed{}, &Failure{
			Stage: StageCreate, Err: err,
			Rollback: Rollback(ctx, c, in.Blocks, in.StopFiled, in.StopLinked),
		}
	}
	if err := readBack(ctx, c, id, in, blocked.Priority, labels, meta); err != nil {
		withdraw := append(slices.Clone(in.StopFiled), id)
		return Filed{}, &Failure{
			Stage: StageReadback, Mismatch: true, Err: err,
			Rollback: Rollback(ctx, c, in.Blocks, withdraw, in.StopLinked),
		}
	}
	return Filed{ID: id, Priority: blocked.Priority}, nil
}

func readBack(ctx context.Context, c tracker.Client, id string, in FileInput, priority int, labels []string, meta map[string]string) error {
	got, err := c.ShowOne(ctx, id)
	if err != nil {
		return fmt.Errorf("read back %s: %w", id, err)
	}
	if got.Type != RequestType {
		return fmt.Errorf("%s has type %q, want %s", id, got.Type, RequestType)
	}
	if got.Priority != priority {
		return fmt.Errorf("%s has priority %d, want %d", id, got.Priority, priority)
	}
	for _, l := range labels {
		if !slices.Contains(got.Labels, l) {
			return fmt.Errorf("%s lacks label %q", id, l)
		}
	}
	for _, l := range got.Labels {
		if !slices.Contains(labels, l) {
			return fmt.Errorf("%s carries label %q that was not asked for", id, l)
		}
	}
	for k, want := range meta {
		if v, ok := got.MetaString(k); !ok || v != want {
			return fmt.Errorf("%s metadata %q is %q, want %q", id, k, v, want)
		}
	}
	blockers, err := c.Blockers(ctx, in.Blocks)
	if err != nil {
		return fmt.Errorf("read back the blockers of %s: %w", in.Blocks, err)
	}
	if !slices.ContainsFunc(blockers, func(b tracker.Blocker) bool { return b.ID == id }) {
		return fmt.Errorf("%s is not among the blockers of %s", id, in.Blocks)
	}
	return nil
}

// Rollback undoes a stop's earlier writes on bead. Each withdraw id that is
// still open is closed as withdrawn (resolution withdrawn, responder agent); one
// a responder already closed is left alone and listed under Kept, so its
// response is never overwritten. Each unlink id has its edge from bead removed.
// An id that could not be withdrawn or unlinked is listed under Stranded.
func Rollback(ctx context.Context, c tracker.Client, bead string, withdraw, unlink []string) RollbackResult {
	var r RollbackResult
	for _, id := range dedupe(withdraw) {
		iss, err := c.ShowOne(ctx, id)
		if err != nil {
			r.Stranded = append(r.Stranded, id)
			continue
		}
		if iss.Status == "closed" {
			r.Kept = append(r.Kept, id)
			continue
		}
		if err := Withdraw(ctx, c, id); err != nil {
			r.Stranded = append(r.Stranded, id)
			continue
		}
		r.Withdrawn = append(r.Withdrawn, id)
	}
	if len(unlink) > 0 {
		var linked []tracker.Blocker
		blockersKnown := false
		if bl, err := c.Blockers(ctx, bead); err == nil {
			linked, blockersKnown = bl, true
		}
		for _, id := range dedupe(unlink) {
			if blockersKnown && !slices.ContainsFunc(linked, func(b tracker.Blocker) bool { return b.ID == id }) {
				r.Unlinked = append(r.Unlinked, id) // no edge left to undo
				continue
			}
			if err := c.RemoveDependency(ctx, bead, id); err != nil {
				r.Stranded = append(r.Stranded, id)
				continue
			}
			r.Unlinked = append(r.Unlinked, id)
		}
	}
	return r
}

// Withdraw closes an open request as withdrawn by the agent: its two metadata
// keys, then the close. A re-run on a half-withdrawn request converges.
func Withdraw(ctx context.Context, c tracker.Client, id string) error {
	if err := c.Update(ctx, id, tracker.UpdateArgs{
		SetMetadata: [][2]string{{"resolution", "withdrawn"}, {"responder", "agent"}},
	}); err != nil {
		return err
	}
	return c.Close(ctx, id, "withdrawn: the stop that filed this request did not complete")
}

func dedupe(ids []string) []string {
	var out []string
	for _, id := range ids {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// Release outcomes.
const (
	ReleaseReleased = "released"
	ReleaseKept     = "kept"
)

// ReleaseResult is what Release did.
type ReleaseResult struct {
	Outcome  string // ReleaseReleased or ReleaseKept
	Blockers int    // the bead's blockers whose status is not closed
}

// ErrNotClaimant marks a release of a bead another actor holds.
var ErrNotClaimant = errors.New("another actor holds the bead")

// ErrReleaseMismatch marks a release whose read-back disagrees.
var ErrReleaseMismatch = errors.New("the bead is not open and unassigned after the release")

// StageError names the bd step a release failed at: read (a blockers or show
// call) or update.
type StageError struct {
	Stage string
	Err   error
}

func (e *StageError) Error() string { return e.Stage + ": " + e.Err.Error() }
func (e *StageError) Unwrap() error { return e.Err }

// Release hands a bead back once it has an open blocker. It reads the bead's
// blockers first; with none open it writes nothing, whoever holds the bead (Kept).
// With one, a bead already open and unassigned is Released again without a
// write; otherwise ONE guarded bd update (status, assignee clear and the claim
// guard) runs and is read back. A guard mismatch is ErrNotClaimant.
func Release(ctx context.Context, c tracker.Client, bead, actor string) (ReleaseResult, error) {
	blockers, err := c.Blockers(ctx, bead)
	if err != nil {
		return ReleaseResult{}, &StageError{"read", err}
	}
	open := 0
	for _, b := range blockers {
		if b.Status != "closed" {
			open++
		}
	}
	if open == 0 {
		return ReleaseResult{Outcome: ReleaseKept}, nil
	}
	cur, err := c.ShowOne(ctx, bead)
	if err != nil {
		return ReleaseResult{}, &StageError{"read", err}
	}
	if cur.Status == "open" && strings.TrimSpace(cur.Assignee) == "" {
		return ReleaseResult{Outcome: ReleaseReleased, Blockers: open}, nil
	}
	guard := actor
	if err := c.Update(ctx, bead, tracker.UpdateArgs{Status: "open", ClearAssignee: true, IfAssignee: &guard}); err != nil {
		if errors.Is(err, tracker.ErrPrecondition) {
			return ReleaseResult{}, ErrNotClaimant
		}
		return ReleaseResult{}, &StageError{"update", err}
	}
	after, err := c.ShowOne(ctx, bead)
	if err != nil {
		return ReleaseResult{}, &StageError{"read", err}
	}
	if after.Status != "open" || strings.TrimSpace(after.Assignee) != "" {
		return ReleaseResult{}, ErrReleaseMismatch
	}
	return ReleaseResult{Outcome: ReleaseReleased, Blockers: open}, nil
}
