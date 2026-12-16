package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/phillipgreenii/support-request/internal/amend"
	"github.com/phillipgreenii/support-request/internal/body"
	"github.com/phillipgreenii/support-request/internal/filing"
	"github.com/phillipgreenii/support-request/internal/line"
	"github.com/phillipgreenii/support-request/internal/respond"
)

type amendFlags struct {
	request, by, heading, textFile, titleFile string
	appendForm, replaceForm                   bool
	parts                                     map[string]*string
}

func newAmendCmd(ctx context.Context, a *app, g *globals) *cobra.Command {
	f := &amendFlags{parts: map[string]*string{}}
	cmd := &cobra.Command{
		Use:   "amend",
		Short: "append a dated section to an open request, or replace its body",
		Long: `amend --append adds one dated section (--by, --heading, --text-file) and changes
nothing else. amend --replace renders a new body from the part files of file in the
helper's layout, keeps the Reference lines and every appended section, and sets the
title only when --title-file is given. It never changes the request's kind, which it
reads from the request, so a part file that does not belong to that kind is a usage
error found after one read. A closed request is refused.`,
		Args: cobra.ArbitraryArgs,
	}
	fl := cmd.Flags()
	fl.StringVar(&f.request, "request", "", "the request to amend")
	fl.BoolVar(&f.appendForm, "append", false, "append one dated section")
	fl.BoolVar(&f.replaceForm, "replace", false, "replace the body")
	fl.StringVar(&f.by, "by", "", "filer|agent|triager|operator (append)")
	fl.StringVar(&f.heading, "heading", "", "added-context|findings (append)")
	fl.StringVar(&f.textFile, "text-file", "", "file holding the section text (append; - for stdin)")
	fl.StringVar(&f.titleFile, "title-file", "", "file holding the new title (replace, optional; - for stdin)")
	for _, p := range partFlags {
		v := new(string)
		f.parts[p] = v
		fl.StringVar(v, p+"-file", "", "file holding the "+p+" section (replace; - for stdin)")
	}
	cmd.RunE = a.verb(ctx, g, func(ctx context.Context) outcome { return runAmend(ctx, a, g, f) })
	return cmd
}

func runAmend(ctx context.Context, a *app, g *globals, f *amendFlags) outcome {
	if o := checkRequestFlags(g, f.request); o != nil {
		return *o
	}
	if f.appendForm == f.replaceForm {
		return usageOutcome("exactly one of --append and --replace is required")
	}
	partGiven := ""
	for _, p := range partFlags {
		if *f.parts[p] != "" {
			partGiven = p
			break
		}
	}
	if f.appendForm {
		switch {
		case !slices.Contains([]string{"filer", "agent", "triager", "operator"}, f.by):
			return usageOutcome("--by must be filer, agent, triager or operator")
		case !slices.Contains([]string{"added-context", "findings"}, f.heading):
			return usageOutcome("--heading must be added-context or findings")
		case f.titleFile != "" || partGiven != "":
			return usageOutcome("--title-file and the part files belong to --replace")
		}
		text, o := a.requiredText("text-file", f.textFile)
		if o != nil {
			return *o
		}
		c := a.client(g)
		if o, ok := a.gate(ctx, c, filing.RequestType); !ok {
			return o
		}
		if err := amend.Append(ctx, c, f.request, f.by, f.heading, text, a.Now()); err != nil {
			return responderOutcome(f.request, err)
		}
		return amendedOutcome(f.request, "append")
	}
	if f.by != "" || f.heading != "" || f.textFile != "" {
		return usageOutcome("--by, --heading and --text-file belong to --append")
	}
	flags := []textFlag{{"title-file", f.titleFile}}
	for _, p := range partFlags {
		flags = append(flags, textFlag{p + "-file", *f.parts[p]})
	}
	texts, msg := a.readTexts(flags)
	if msg != "" {
		return usageOutcome(msg)
	}
	title := ""
	if f.titleFile != "" {
		t, ok := oneLine(texts["title-file"])
		if !ok {
			return usageOutcome("--title-file must hold one non-empty line")
		}
		if utf8.RuneCountInString(t) > maxTitleRunes {
			return usageOutcome("--title-file holds a title over 500 characters")
		}
		title = t
	}
	c := a.client(g)
	if o, ok := a.gate(ctx, c, filing.RequestType); !ok {
		return o
	}
	req, err := respond.Open(ctx, c, f.request)
	if err != nil {
		return responderOutcome(f.request, err)
	}
	kind, err := amend.Kind(req)
	if err != nil {
		return responderOutcome(f.request, err)
	}
	accepted := body.PartsFor(kind)
	parts := amend.Part{}
	for _, p := range partFlags {
		if *f.parts[p] == "" {
			continue
		}
		if !slices.Contains(accepted, p) {
			return usageOutcome("--" + p + "-file does not belong to kind " + kind)
		}
		parts[p] = texts[p+"-file"]
	}
	for _, p := range body.Required(kind) {
		if strings.TrimSpace(parts[p]) == "" {
			return usageOutcome("--" + p + "-file is required for kind " + kind)
		}
	}
	if err := amend.Replace(ctx, c, req, amend.BuildInput(kind, parts), title); err != nil {
		return responderOutcome(f.request, err)
	}
	return amendedOutcome(f.request, "replace")
}

func amendedOutcome(id, form string) outcome {
	return outcome{pairs: []line.Pair{pair("outcome", "amended"), pair("id", id), pair("form", form)}}
}

// failureOrRefusal maps what a verb with a rollback returns: a *filing.Failure
// prints its four pairs, anything else is a responder-style refusal or failure.
func failureOrRefusal(id string, err error) outcome {
	var fail *filing.Failure
	if errors.As(err, &fail) {
		return fileFailure(id, err)
	}
	return responderOutcome(id, err)
}
