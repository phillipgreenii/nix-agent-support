package main

import (
	"context"
	"errors"

	"github.com/spf13/cobra"

	"github.com/phillipgreenii/support-request/internal/cancel"
	"github.com/phillipgreenii/support-request/internal/filing"
	"github.com/phillipgreenii/support-request/internal/line"
)

// reasonText reads an optional --reason-file: absent is "", given must hold text.
func (a *app) reasonText(path string) (string, *outcome) {
	if path == "" {
		return "", nil
	}
	return a.requiredText("reason-file", path)
}

func newWithdrawCmd(ctx context.Context, a *app, g *globals) *cobra.Command {
	var request, responder, reasonFile string
	cmd := &cobra.Command{
		Use:   "withdraw",
		Short: "retire a request nobody needs, with its own open context requests",
		Long: `withdraw first withdraws, deepest first, the request's own open context requests
that block no other open bead, then writes resolution=withdrawn and the responder
and closes the request. Each context request it retires gets the same resolution and
responder, and the text of --reason-file (the word withdrawn when absent) is the
close reason of every bead the call closes. A request that still blocks an open bead
is refused. A re-run skips what is already closed.`,
		Args: cobra.ArbitraryArgs,
	}
	fl := cmd.Flags()
	fl.StringVar(&request, "request", "", "the request to withdraw")
	fl.StringVar(&responder, "responder", "", "agent|triager|operator")
	fl.StringVar(&reasonFile, "reason-file", "", "file holding the close reason (optional; - for stdin)")
	cmd.RunE = a.verb(ctx, g, func(ctx context.Context) outcome {
		if o := checkRequestFlags(g, request); o != nil {
			return *o
		}
		if o := checkResponder(responder, responders); o != nil {
			return *o
		}
		reason, o := a.reasonText(reasonFile)
		if o != nil {
			return *o
		}
		c := a.client(g)
		if o, ok := a.gate(ctx, c, filing.RequestType); !ok {
			return o
		}
		res, err := cancel.Withdraw(ctx, c, request, responder, reason)
		switch {
		case errors.Is(err, cancel.ErrBlocksOpenBead):
			return refusedOutcome("blocks-open-bead")
		case err != nil && len(res.Closed) == 0 && len(res.Stranded) == 0:
			return responderOutcome(request, err)
		case err != nil:
			return failedOutcome("read", err)
		case len(res.Stranded) > 0:
			word := "partial"
			if len(res.Closed) == 0 {
				word = "failed"
			}
			return outcome{pairs: []line.Pair{
				pair("outcome", word), pair("ids", line.Csv(res.Closed)), pair("stranded", line.Csv(res.Stranded)),
			}, exit: exitFailed}
		}
		return outcome{pairs: []line.Pair{pair("outcome", "withdrawn"), pair("ids", line.Csv(res.Closed))}}
	})
	return cmd
}
