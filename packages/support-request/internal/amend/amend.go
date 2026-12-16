// Package amend holds the verbs that change an open request after it was
// filed: Append and Replace its body, and AddBead to join one more blocked bead
// to it. Each refuses a closed request before it writes.
package amend

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/phillipgreenii/support-request/internal/body"
	"github.com/phillipgreenii/support-request/internal/filing"
	"github.com/phillipgreenii/support-request/internal/respond"
	"github.com/phillipgreenii/support-request/internal/tracker"
)

// Stage names of the failure lines of these verbs.
const (
	StageEdge   = "edge"
	StageUpdate = respond.StageUpdate
)

func stage(name string, err error) error { return &filing.StageError{Stage: name, Err: err} }

func mismatch(format string, a ...any) error {
	return fmt.Errorf("%w: %s", respond.ErrMismatch, fmt.Sprintf(format, a...))
}

// writeBody replaces the description (and the title when set) in ONE bd update
// and reads both back.
func writeBody(ctx context.Context, c tracker.Client, id, text, title string) error {
	if err := withBodyFile(text, func(path string) error {
		return c.Update(ctx, id, tracker.UpdateArgs{BodyFile: path, Title: title})
	}); err != nil {
		return stage(StageUpdate, err)
	}
	got, err := c.ShowOne(ctx, id)
	if err != nil {
		return stage(respond.StageRead, err)
	}
	if strings.TrimSpace(got.Description) != strings.TrimSpace(text) {
		return mismatch("the description of %s does not read back as written", id)
	}
	if title != "" && got.Title != title {
		return mismatch("the title of %s reads %q, want %q", id, got.Title, title)
	}
	return nil
}

// Append adds one dated section to the open request and changes nothing else.
func Append(ctx context.Context, c tracker.Client, id, by, heading, text string, now time.Time) error {
	req, err := respond.Open(ctx, c, id)
	if err != nil {
		return err
	}
	return writeBody(ctx, c, id, body.Append(req.Description, by, heading, text, now), "")
}

// Part is one section's text keyed by its part name (ask, steps, ...).
type Part map[string]string

// Kind reads the kind a request was filed with.
func Kind(req tracker.Issue) (string, error) {
	k, ok := req.MetaString("kind")
	if !ok {
		return "", stage(respond.StageRead, fmt.Errorf("%s carries no kind metadata", req.ID))
	}
	return k, nil
}

// BuildInput maps part texts onto the body input of kind.
func BuildInput(kind string, parts Part) body.Input {
	return body.Input{
		Kind: kind, Ask: parts["ask"], Options: parts["options"], Recommendation: parts["recommendation"],
		Steps: parts["steps"], Where: parts["where"], Success: parts["success"], Report: parts["report"],
		Evidence: parts["evidence"], Preserved: parts["preserved"], Context: parts["context"],
	}
}

// Replace renders a new body for the open request from in, keeps the old
// body's Reference lines and appended sections, and writes it with the title
// when one is given. The kind is never changed.
func Replace(ctx context.Context, c tracker.Client, req tracker.Issue, in body.Input, title string) error {
	next, err := body.Replace(req.Description, in)
	if err != nil {
		return err
	}
	return writeBody(ctx, c, req.ID, next, title)
}

// AddBeadInput is one add-bead call.
type AddBeadInput struct {
	Request, Bead string
	Context       string // optional
	StopFiled     []string
	StopLinked    []string
	Now           time.Time
}

// AddBeadResult is what AddBead did.
type AddBeadResult struct{ Priority int }

// contextWho and contextHeading label the section add-bead appends.
const (
	contextWho     = "filer"
	contextHeading = "added-context"
)

// AddBead joins bead to the open request: bd dep add (skipped when the edge
// exists), an edge read-back, then ONE update that raises the request's
// priority to the bead's when the bead's number is lower, adds the Reference
// line when absent and appends the context unless the body already ends with
// it. A failure rolls back the stop (and the edge this call added) and returns
// a *filing.Failure; a refusal returns the respond error with nothing written.
func AddBead(ctx context.Context, c tracker.Client, in AddBeadInput) (AddBeadResult, error) {
	req, err := respond.Open(ctx, c, in.Request)
	if err != nil {
		return AddBeadResult{}, err
	}
	bead, err := c.ShowOne(ctx, in.Bead)
	if err != nil {
		return AddBeadResult{}, err
	}
	blockers, err := c.Blockers(ctx, in.Bead)
	if err != nil {
		return AddBeadResult{}, stage(respond.StageRead, err)
	}
	hasEdge := func(bl []tracker.Blocker) bool {
		return slices.ContainsFunc(bl, func(b tracker.Blocker) bool { return b.ID == in.Request })
	}
	unlink := slices.Clone(in.StopLinked)
	fail := func(stg string, mismatch bool, err error) error {
		return &filing.Failure{
			Stage: stg, Mismatch: mismatch, Err: err,
			Rollback: filing.Rollback(ctx, c, in.Bead, in.StopFiled, unlink),
		}
	}
	if !hasEdge(blockers) {
		if err := c.AddDependency(ctx, in.Bead, in.Request); err != nil {
			return AddBeadResult{}, fail(StageEdge, false, err)
		}
		unlink = append(unlink, in.Request)
		after, err := c.Blockers(ctx, in.Bead)
		if err != nil {
			return AddBeadResult{}, fail(filing.StageReadback, true, err)
		}
		if !hasEdge(after) {
			return AddBeadResult{}, fail(filing.StageReadback, true,
				fmt.Errorf("%s is not among the blockers of %s", in.Request, in.Bead))
		}
	}

	priority := req.Priority
	update := tracker.UpdateArgs{}
	if bead.Priority < priority {
		priority = bead.Priority
		update.Priority = &priority
	}
	next := body.AddReference(req.Description, in.Bead)
	if text := strings.TrimSpace(in.Context); text != "" {
		who, heading, last, ok := body.LastAppended(next)
		if !ok || who != contextWho || heading != contextHeading || last != text {
			next = body.Append(next, contextWho, contextHeading, text, in.Now)
		}
	}
	if next != req.Description {
		err = withBodyFile(next, func(path string) error {
			update.BodyFile = path
			return c.Update(ctx, in.Request, update)
		})
	} else if update.Priority != nil {
		err = c.Update(ctx, in.Request, update)
	}
	if err != nil {
		return AddBeadResult{}, fail(StageUpdate, false, err)
	}
	got, err := c.ShowOne(ctx, in.Request)
	if err != nil {
		return AddBeadResult{}, fail(filing.StageReadback, true, err)
	}
	if got.Priority != priority {
		return AddBeadResult{}, fail(filing.StageReadback, true,
			fmt.Errorf("%s has priority %d, want %d", in.Request, got.Priority, priority))
	}
	if !body.HasReference(got.Description, in.Bead) {
		return AddBeadResult{}, fail(filing.StageReadback, true,
			fmt.Errorf("%s lacks the Reference line for %s", in.Request, in.Bead))
	}
	return AddBeadResult{Priority: priority}, nil
}
