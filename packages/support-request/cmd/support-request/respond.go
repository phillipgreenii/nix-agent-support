package main

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/phillipgreenii/support-request/internal/filing"
	"github.com/phillipgreenii/support-request/internal/line"
	"github.com/phillipgreenii/support-request/internal/respond"
	"github.com/phillipgreenii/support-request/internal/tracker"
)

// responders are the closed vocabulary of --responder.
var responders = []string{"agent", "triager", "operator"}

// responderOutcome maps what the responder verbs return to the helper's lines.
func responderOutcome(id string, err error) outcome {
	var open *respond.OpenContextError
	var se *filing.StageError
	switch {
	case errors.As(err, &open):
		o := refusedOutcome("open-context-request")
		o.pairs = append(o.pairs, pair("ids", line.Csv(open.IDs)))
		return o
	case errors.Is(err, respond.ErrNotRequest):
		return refusedOutcome("not-a-request")
	case errors.Is(err, respond.ErrClosed):
		return refusedOutcome("already-closed")
	case errors.Is(err, respond.ErrAlreadySentBack):
		return refusedOutcome("already-sent-back")
	case errors.Is(err, respond.ErrRelativeTime):
		return refusedOutcome("relative-time")
	case errors.Is(err, respond.ErrPastTime):
		return refusedOutcome("past-time")
	case errors.Is(err, respond.ErrMismatch):
		return outcome{
			pairs:  []line.Pair{pair("outcome", "mismatch"), pair("stage", "readback")},
			exit:   exitNotFound,
			detail: err.Error(),
		}
	case errors.Is(err, tracker.ErrNotFound):
		return notFoundOutcome(id, err)
	case errors.As(err, &se):
		return failedOutcome(se.Stage, err)
	}
	return failedOutcome("update", err)
}

// checkRequestFlags validates the flags every responder verb shares: --actor
// and a plain-token --request.
func checkRequestFlags(g *globals, request string) *outcome {
	var o outcome
	switch {
	case g.actor == "":
		o = usageOutcome("--actor is required")
	case request == "":
		o = usageOutcome("--request is required")
	default:
		m := token("request", request)
		if m == "" {
			return nil
		}
		o = usageOutcome(m)
	}
	return &o
}

// checkResponder validates --responder against the verb's allowed words.
func checkResponder(responder string, allowed []string) *outcome {
	var o outcome
	switch {
	case responder == "":
		o = usageOutcome("--responder is required")
	case !slices.Contains(responders, responder):
		o = usageOutcome("--responder must be agent, triager or operator")
	case !slices.Contains(allowed, responder):
		o = usageOutcome("--responder must be " + strings.Join(allowed, " or ") + " for this verb")
	default:
		return nil
	}
	return &o
}

func closedOutcome(id, resolution, responder string) outcome {
	return outcome{pairs: []line.Pair{
		pair("outcome", "closed"), pair("id", id), pair("resolution", resolution), pair("responder", responder),
	}}
}

func newRespondCmd(ctx context.Context, a *app, g *globals) *cobra.Command {
	var request, responder, resolution, responseFile string
	cmd := &cobra.Command{
		Use:   "respond",
		Short: "answer a request: write resolution and responder, read them back, then close",
		Long: `respond writes resolution and responder with ONE bd update, reads them back and only
then closes the request with the response as its close reason. A request that is
already closed is refused with nothing written; an open context request that
blocks it refuses the call too. A re-run on an open request that already carries
a resolution overwrites it and closes.`,
		Args: cobra.ArbitraryArgs,
	}
	fl := cmd.Flags()
	fl.StringVar(&request, "request", "", "the request to answer")
	fl.StringVar(&responder, "responder", "", "agent|triager|operator")
	fl.StringVar(&resolution, "resolution", "", "answered|done")
	fl.StringVar(&responseFile, "response-file", "", "file holding the response (- for stdin)")
	cmd.RunE = a.verb(ctx, g, func(ctx context.Context) outcome {
		if o := checkRequestFlags(g, request); o != nil {
			return *o
		}
		if o := checkResponder(responder, responders); o != nil {
			return *o
		}
		if !slices.Contains([]string{"answered", "done"}, resolution) {
			return usageOutcome("--resolution must be answered or done")
		}
		text, o := a.requiredText("response-file", responseFile)
		if o != nil {
			return *o
		}
		return runClose(ctx, a, g, request, resolution, responder, text)
	})
	return cmd
}

// requiredText reads one text flag that must hold something.
func (a *app) requiredText(flag, path string) (string, *outcome) {
	if path == "" {
		o := usageOutcome("--" + flag + " is required")
		return "", &o
	}
	texts, msg := a.readTexts([]textFlag{{flag, path}})
	if msg != "" {
		o := usageOutcome(msg)
		return "", &o
	}
	if strings.TrimSpace(texts[flag]) == "" {
		o := usageOutcome("--" + flag + " is empty")
		return "", &o
	}
	return texts[flag], nil
}

// runClose is the body shared by respond and decline.
func runClose(ctx context.Context, a *app, g *globals, request, resolution, responder, text string) outcome {
	c := a.client(g)
	if o, ok := a.gate(ctx, c, filing.RequestType); !ok {
		return o
	}
	if err := respond.Close(ctx, c, request, resolution, responder, text); err != nil {
		return responderOutcome(request, err)
	}
	return closedOutcome(request, resolution, responder)
}
