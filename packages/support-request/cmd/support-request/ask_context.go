package main

import (
	"context"
	"slices"

	"github.com/spf13/cobra"

	"github.com/phillipgreenii/support-request/internal/body"
	"github.com/phillipgreenii/support-request/internal/filing"
	"github.com/phillipgreenii/support-request/internal/line"
	"github.com/phillipgreenii/support-request/internal/respond"
)

func newAskContextCmd(ctx context.Context, a *app, g *globals) *cobra.Command {
	var request, rung, titleFile, askFile, contextFile string
	var labels []string
	cmd := &cobra.Command{
		Use:   "ask-context",
		Short: "file a question that blocks a request, to get context before answering it",
		Long: `ask-context files a question that blocks the request with the same single create as
file, on the rung given (none by default). It changes neither the request's labels
nor its claim; a responder holding a claim releases it afterwards with
release --bead <request>.`,
		Args: cobra.ArbitraryArgs,
	}
	fl := cmd.Flags()
	fl.StringVar(&request, "request", "", "the request that needs context")
	fl.StringVar(&rung, "rung", filing.RungNone, "none|escalated|human")
	fl.StringVar(&titleFile, "title-file", "", "file holding the title (- for stdin)")
	fl.StringVar(&askFile, "ask-file", "", "file holding the question (- for stdin)")
	fl.StringVar(&contextFile, "context-file", "", "file holding the context (- for stdin)")
	fl.StringArrayVar(&labels, "label", nil, "extra label (repeatable)")
	cmd.RunE = a.verb(ctx, g, func(ctx context.Context) outcome {
		if o := checkRequestFlags(g, request); o != nil {
			return *o
		}
		if !slices.Contains([]string{filing.RungNone, filing.RungEscalated, filing.RungHuman}, rung) {
			return usageOutcome("--rung must be none, escalated or human")
		}
		for _, l := range labels {
			if m := token("label", l); m != "" {
				return usageOutcome(m)
			}
			if l == "human" || l == "escalated" {
				return usageOutcome("--label " + l + " is owned by --rung")
			}
			if l == "attention" {
				return usageOutcome("--label attention needs --meta filed_by=conversion, which only file accepts")
			}
		}
		for flag, path := range map[string]string{"title-file": titleFile, "ask-file": askFile, "context-file": contextFile} {
			if path == "" {
				return usageOutcome("--" + flag + " is required")
			}
		}
		texts, msg := a.readTexts([]textFlag{{"title-file", titleFile}, {"ask-file", askFile}, {"context-file", contextFile}})
		if msg != "" {
			return usageOutcome(msg)
		}
		title, ok := oneLine(texts["title-file"])
		if !ok {
			return usageOutcome("--title-file must hold one non-empty line")
		}
		rendered, err := body.Render(body.Input{
			Kind: body.KindQuestion, Ask: texts["ask-file"], Context: texts["context-file"], Blocks: []string{request},
		})
		if err != nil {
			return usageOutcome(err.Error())
		}
		c := a.client(g)
		if o, ok := a.gate(ctx, c, filing.RequestType); !ok {
			return o
		}
		if _, err := respond.Open(ctx, c, request); err != nil {
			return responderOutcome(request, err)
		}
		filed, err := filing.File(ctx, c, filing.FileInput{
			Blocks: request, Kind: body.KindQuestion, Rung: rung, Title: title, Body: rendered, Labels: labels,
		})
		if err != nil {
			return fileFailure(request, err)
		}
		return outcome{pairs: []line.Pair{
			pair("outcome", "filed"), pair("id", filed.ID), pair("blocks", request),
			pair("kind", body.KindQuestion), pair("rung", rung), pair("priority", line.Itoa(filed.Priority)),
		}}
	})
	return cmd
}
