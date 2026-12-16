package main

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/phillipgreenii/support-request/internal/filing"
	"github.com/phillipgreenii/support-request/internal/line"
	"github.com/phillipgreenii/support-request/internal/respond"
)

func newSendBackCmd(ctx context.Context, a *app, g *globals) *cobra.Command {
	var request, responder, noteFile string
	cmd := &cobra.Command{
		Use:   "send-back",
		Short: "return a request to the filer's rung with a note",
		Long: `send-back appends the note and removes escalated, human and attention in ONE bd
update. A body that already holds a send-back section is refused.`,
		Args: cobra.ArbitraryArgs,
	}
	fl := cmd.Flags()
	fl.StringVar(&request, "request", "", "the request to send back")
	fl.StringVar(&responder, "responder", "", "triager|operator")
	fl.StringVar(&noteFile, "note-file", "", "file holding the note (- for stdin)")
	cmd.RunE = a.verb(ctx, g, func(ctx context.Context) outcome {
		if o := checkRequestFlags(g, request); o != nil {
			return *o
		}
		if o := checkResponder(responder, []string{"triager", "operator"}); o != nil {
			return *o
		}
		note, o := a.requiredText("note-file", noteFile)
		if o != nil {
			return *o
		}
		c := a.client(g)
		if o, ok := a.gate(ctx, c, filing.RequestType); !ok {
			return o
		}
		if err := respond.SendBack(ctx, c, request, responder, note, a.Now()); err != nil {
			return responderOutcome(request, err)
		}
		return outcome{pairs: []line.Pair{pair("outcome", "sent-back"), pair("id", request)}}
	})
	return cmd
}
