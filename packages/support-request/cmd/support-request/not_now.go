package main

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/phillipgreenii/support-request/internal/filing"
	"github.com/phillipgreenii/support-request/internal/line"
	"github.com/phillipgreenii/support-request/internal/respond"
)

func newNotNowCmd(ctx context.Context, a *app, g *globals) *cobra.Command {
	var request, responder, until string
	cmd := &cobra.Command{
		Use:   "not-now",
		Short: "defer an open request until a future UTC time",
		Long: `not-now accepts only an RFC 3339 time ending in Z that is in the future, runs
bd update --defer and reads defer_until back. A relative time is refused as
relative-time, a time that is not in the future as past-time.`,
		Args: cobra.ArbitraryArgs,
	}
	fl := cmd.Flags()
	fl.StringVar(&request, "request", "", "the request to defer")
	fl.StringVar(&responder, "responder", "", "triager|operator")
	fl.StringVar(&until, "until", "", "RFC 3339 time ending in Z")
	cmd.RunE = a.verb(ctx, g, func(ctx context.Context) outcome {
		if o := checkRequestFlags(g, request); o != nil {
			return *o
		}
		if o := checkResponder(responder, []string{"triager", "operator"}); o != nil {
			return *o
		}
		if until == "" {
			return usageOutcome("--until is required")
		}
		c := a.client(g)
		if o, ok := a.gate(ctx, c, filing.RequestType); !ok {
			return o
		}
		if err := respond.NotNow(ctx, c, request, until, a.Now()); err != nil {
			return responderOutcome(request, err)
		}
		return outcome{pairs: []line.Pair{pair("outcome", "deferred"), pair("id", request), pair("until", until)}}
	})
	return cmd
}
