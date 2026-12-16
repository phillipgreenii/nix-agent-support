package main

import (
	"context"

	"github.com/spf13/cobra"
)

func newDeclineCmd(ctx context.Context, a *app, g *globals) *cobra.Command {
	var request, responder, reasonFile string
	cmd := &cobra.Command{
		Use:   "decline",
		Short: "decline a request (operator only): the same writes as respond, resolution declined",
		Args:  cobra.ArbitraryArgs,
	}
	fl := cmd.Flags()
	fl.StringVar(&request, "request", "", "the request to decline")
	fl.StringVar(&responder, "responder", "", "operator")
	fl.StringVar(&reasonFile, "reason-file", "", "file holding the reason (- for stdin)")
	cmd.RunE = a.verb(ctx, g, func(ctx context.Context) outcome {
		if o := checkRequestFlags(g, request); o != nil {
			return *o
		}
		if o := checkResponder(responder, responders); o != nil {
			return *o
		}
		text, o := a.requiredText("reason-file", reasonFile)
		if o != nil {
			return *o
		}
		if responder != "operator" {
			return refusedOutcome("decline-is-operator-only")
		}
		return runClose(ctx, a, g, request, "declined", responder, text)
	})
	return cmd
}
