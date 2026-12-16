package main

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/phillipgreenii/support-request/internal/filing"
	"github.com/phillipgreenii/support-request/internal/line"
	"github.com/phillipgreenii/support-request/internal/respond"
)

func newHandUpCmd(ctx context.Context, a *app, g *globals) *cobra.Command {
	var request, from, findingsFile, backend string
	var alsoRemove []string
	cmd := &cobra.Command{
		Use:   "hand-up",
		Short: "hand a request up one rung (agent: escalated; triager: human)",
		Long: `hand-up --from agent runs ONE bd update that adds escalated and releases the
request. hand-up --from triager appends the findings, runs hand-to-human, reads
the labels back and prints rung=human only when human is present. The
triager-only flags (--findings-file, --backend, --also-remove) are a usage error
with --from agent.`,
		Args: cobra.ArbitraryArgs,
	}
	fl := cmd.Flags()
	fl.StringVar(&request, "request", "", "the request to hand up")
	fl.StringVar(&from, "from", "", "agent|triager")
	fl.StringVar(&findingsFile, "findings-file", "", "file holding the findings (triager; - for stdin)")
	fl.StringVar(&backend, "backend", "", "pg-connector backend for hand-to-human (triager, optional)")
	fl.StringArrayVar(&alsoRemove, "also-remove", nil, "label hand-to-human also removes (triager, repeatable)")
	cmd.RunE = a.verb(ctx, g, func(ctx context.Context) outcome {
		if o := checkRequestFlags(g, request); o != nil {
			return *o
		}
		if from != "agent" && from != "triager" {
			return usageOutcome("--from must be agent or triager")
		}
		if from == "agent" && (findingsFile != "" || backend != "" || len(alsoRemove) > 0) {
			return usageOutcome("--findings-file, --backend and --also-remove belong to --from triager")
		}
		var findings string
		if from == "triager" {
			if backend != "" {
				if m := token("backend", backend); m != "" {
					return usageOutcome(m)
				}
			}
			for _, l := range alsoRemove {
				if m := token("also-remove", l); m != "" {
					return usageOutcome(m)
				}
			}
			var o *outcome
			if findings, o = a.requiredText("findings-file", findingsFile); o != nil {
				return *o
			}
		}
		c := a.client(g)
		if o, ok := a.gate(ctx, c, filing.RequestType); !ok {
			return o
		}
		rung := filing.RungEscalated
		var err error
		if from == "agent" {
			err = respond.HandUpAgent(ctx, c, request)
		} else {
			rung = filing.RungHuman
			err = respond.HandUpTriager(ctx, c, respond.TriagerHandUp{
				ID: request, Findings: findings, Backend: backend, AlsoRemove: alsoRemove, Now: a.Now(),
			})
		}
		if err != nil {
			return responderOutcome(request, err)
		}
		return outcome{pairs: []line.Pair{pair("outcome", "handed-up"), pair("id", request), pair("rung", rung)}}
	})
	return cmd
}
