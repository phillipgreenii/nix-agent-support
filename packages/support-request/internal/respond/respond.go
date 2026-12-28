// Package respond holds the verbs a responder runs on an open request:
// respond and decline (close with a resolution), hand-up, send-back and
// not-now. Each refuses a closed request before it writes, and each writes in
// an order that a re-run after an interruption converges on. Free text reaches
// bd only as a file (a body file, or the close reason on stdin), never as an
// argument.
package respond

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/phillipgreenii/x/cmdrun"

	"github.com/phillipgreenii/support-request/internal/body"
	"github.com/phillipgreenii/support-request/internal/filing"
	"github.com/phillipgreenii/support-request/internal/tracker"
)

// Refusals and read-back failures a verb reports.
var (
	ErrNotRequest      = errors.New("not a support-request")
	ErrClosed          = errors.New("the request is already closed")
	ErrAlreadySentBack = errors.New("the request already holds a send-back section")
	ErrRelativeTime    = errors.New("the time is not an absolute RFC 3339 time ending in Z")
	ErrPastTime        = errors.New("the time is not in the future")
	ErrMismatch        = errors.New("a read-back disagrees with what was written")
)

// OpenContextError is a close refused because context requests that block the
// request are still open.
type OpenContextError struct{ IDs []string }

func (e *OpenContextError) Error() string {
	return "open context requests: " + strings.Join(e.IDs, ",")
}

// Stage names of the failure lines of these verbs.
const (
	StageRead        = "read"
	StageMetadata    = "metadata"
	StageClose       = "close"
	StageUpdate      = "update"
	StageHandToHuman = "hand-to-human"
)

func stage(name string, err error) error { return &filing.StageError{Stage: name, Err: err} }

func mismatch(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrMismatch, fmt.Sprintf(format, a...))
}

// Open reads the request and refuses an id that is not a support-request or is
// already closed. The read errors are stage read.
func Open(ctx context.Context, c tracker.Client, id string) (tracker.Issue, error) {
	req, err := c.ShowOne(ctx, id)
	if err != nil {
		return tracker.Issue{}, stage(StageRead, err)
	}
	if req.Type != filing.RequestType {
		return tracker.Issue{}, ErrNotRequest
	}
	if req.Status == "closed" {
		return tracker.Issue{}, ErrClosed
	}
	return req, nil
}

// Close writes resolution and responder with ONE bd update, reads them back and
// only then closes with the reason. A failed write or a disagreeing read-back
// leaves the request open with no close attempted; a re-run overwrites the
// keys. A context request (a support-request among the request's own blockers)
// that is not closed refuses the call with nothing written.
func Close(ctx context.Context, c tracker.Client, id, resolution, responder, reason string) error {
	if _, err := Open(ctx, c, id); err != nil {
		return err
	}
	blockers, err := c.Blockers(ctx, id)
	if err != nil {
		return stage(StageRead, err)
	}
	var open []string
	for _, b := range blockers {
		if b.Type == filing.RequestType && b.Status != "closed" {
			open = append(open, b.ID)
		}
	}
	if len(open) > 0 {
		return &OpenContextError{IDs: open}
	}
	if err := c.Update(ctx, id, tracker.UpdateArgs{
		SetMetadata: [][2]string{{"resolution", resolution}, {"responder", responder}},
	}); err != nil {
		return stage(StageMetadata, err)
	}
	got, err := c.ShowOne(ctx, id)
	if err != nil {
		return stage(StageRead, err)
	}
	for k, want := range map[string]string{"resolution": resolution, "responder": responder} {
		if v, ok := got.MetaString(k); !ok || v != want {
			return mismatch("%s of %s reads %q, want %q", k, id, v, want)
		}
	}
	if err := c.Close(ctx, id, reason); err != nil {
		return stage(StageClose, err)
	}
	return nil
}

// HandUpAgent adds escalated and releases the request in ONE bd update, then
// reads the labels back.
func HandUpAgent(ctx context.Context, c tracker.Client, id string) error {
	if _, err := Open(ctx, c, id); err != nil {
		return err
	}
	if err := c.Update(ctx, id, tracker.UpdateArgs{
		AddLabels: []string{"escalated"}, Status: "open", ClearAssignee: true,
	}); err != nil {
		return stage(StageUpdate, err)
	}
	got, err := c.ShowOne(ctx, id)
	if err != nil {
		return stage(StageRead, err)
	}
	if !slices.Contains(got.Labels, filing.RungEscalated) {
		return mismatch("%s lacks the escalated label", id)
	}
	return nil
}

// TriagerHandUp is the triager form of hand-up.
type TriagerHandUp struct {
	ID         string
	Findings   string
	Backend    string // hand-to-human --backend NAME when set
	AlsoRemove []string
	Now        time.Time
}

// HandUpTriager appends the findings (unless the body's last appended section
// is the same findings section by the triager), runs hand-to-human, and reads
// the labels back: the request is on the human rung only when human is present.
func HandUpTriager(ctx context.Context, c tracker.Client, h TriagerHandUp) error {
	req, err := Open(ctx, c, h.ID)
	if err != nil {
		return err
	}
	findings := strings.TrimSpace(h.Findings)
	who, heading, text, ok := body.LastAppended(req.Description)
	if !ok || who != "triager" || heading != "findings" || text != findings {
		next := body.Append(req.Description, "triager", "findings", h.Findings, h.Now)
		if err := withBodyFile(next, func(path string) error {
			return c.Update(ctx, h.ID, tracker.UpdateArgs{BodyFile: path})
		}); err != nil {
			return stage(StageUpdate, err)
		}
	}
	args := []string{h.ID}
	if h.Backend != "" {
		args = append(args, "--backend", h.Backend)
	} else {
		if c.Dir != "" {
			args = append(args, "--bd-dir", c.Dir)
		}
		args = append(args, "--actor", c.Actor)
	}
	for _, l := range h.AlsoRemove {
		args = append(args, "--also-remove", l)
	}
	run := c.Run
	if run == nil {
		run = cmdrun.Exec
	}
	res := run(ctx, cmdrun.Call{Name: "hand-to-human", Args: args, Timeout: tracker.CallTimeout})
	if !res.OK() {
		out := strings.TrimSpace(string(res.Stdout) + "\n" + string(res.Stderr))
		if res.StartErr != nil {
			out = res.StartErr.Error()
		}
		return stage(StageHandToHuman, fmt.Errorf("hand-to-human: %s", out))
	}
	got, err := c.ShowOne(ctx, h.ID)
	if err != nil {
		return stage(StageRead, err)
	}
	if !slices.Contains(got.Labels, filing.RungHuman) {
		return mismatch("%s lacks the human label after hand-to-human", h.ID)
	}
	return nil
}

// SendBack appends the note (heading word send-back, written by who) and removes
// escalated, human and attention in ONE bd update that carries the new body, so
// an interrupted run has written all of it or none. A body that already holds a
// send-back section is refused.
func SendBack(ctx context.Context, c tracker.Client, id, who, note string, now time.Time) error {
	req, err := Open(ctx, c, id)
	if err != nil {
		return err
	}
	if body.HasSendBack(req.Description) {
		return ErrAlreadySentBack
	}
	next := body.Append(req.Description, who, "send-back", note, now)
	if err := withBodyFile(next, func(path string) error {
		return c.Update(ctx, id, tracker.UpdateArgs{
			BodyFile: path, RemoveLabels: []string{"escalated", "human", "attention"},
		})
	}); err != nil {
		return stage(StageUpdate, err)
	}
	return nil
}

var utcTime = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z$`)

// ParseUntil accepts only an RFC 3339 time ending in Z that is after now.
func ParseUntil(until string, now time.Time) (time.Time, error) {
	if !utcTime.MatchString(until) {
		return time.Time{}, ErrRelativeTime
	}
	t, err := time.Parse(time.RFC3339, until)
	if err != nil {
		return time.Time{}, ErrRelativeTime
	}
	if !t.After(now) {
		return time.Time{}, ErrPastTime
	}
	return t, nil
}

// NotNow defers the request until the time and reads defer_until back; the
// read-back agrees when it names the same instant.
func NotNow(ctx context.Context, c tracker.Client, id, until string, now time.Time) error {
	if _, err := Open(ctx, c, id); err != nil {
		return err
	}
	want, err := ParseUntil(until, now)
	if err != nil {
		return err
	}
	if err := c.Update(ctx, id, tracker.UpdateArgs{Status: "open", Defer: until}); err != nil {
		return stage(StageUpdate, err)
	}
	got, err := c.ShowOne(ctx, id)
	if err != nil {
		return stage(StageRead, err)
	}
	if got.DeferUntil == nil || !got.DeferUntil.Equal(want) {
		return mismatch("defer_until of %s does not read back as %s", id, until)
	}
	return nil
}

// withBodyFile writes text to a fresh file for the duration of fn.
func withBodyFile(text string, fn func(path string) error) error {
	tmp, err := os.CreateTemp("", "support-request-body-*.md")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.WriteString(text); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return fn(tmp.Name())
}
