package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/phillipgreenii/support-request/internal/body"
	"github.com/phillipgreenii/support-request/internal/filing"
	"github.com/phillipgreenii/support-request/internal/line"
	"github.com/phillipgreenii/support-request/internal/tracker"
)

// maxTitleRunes is bd's cap on a bead title.
const maxTitleRunes = 500

// reservedMeta are the metadata keys a --meta flag must not name: the helper's
// verbs own them.
var reservedMeta = []string{"kind", "resolution", "responder"}

// partFlags are the --<name>-file flags that fill a section; the order is the
// body's.
var partFlags = []string{
	"ask", "options", "recommendation", "steps", "where", "success", "report",
	"evidence", "preserved", "context",
}

type fileFlags struct {
	blocks     string
	kind       string
	rung       string
	titleFile  string
	parts      map[string]*string
	labels     []string
	meta       []string
	stopFiled  []string
	stopLinked []string
}

func newFileCmd(ctx context.Context, a *app, g *globals) *cobra.Command {
	f := &fileFlags{parts: map[string]*string{}}
	cmd := &cobra.Command{
		Use:   "file",
		Short: "file one request that blocks a bead (one bd create, then a read-back)",
		Long: `file reads the blocked bead, runs ONE bd create that joins the new request to it
with a blocks edge, and reads the request and the bead's blockers back. It never
releases the bead. On a failed create or a read-back that disagrees it rolls back
the --stop-filed and --stop-linked ids of the stop in progress.`,
		Args: cobra.ArbitraryArgs,
	}
	fl := cmd.Flags()
	fl.StringVar(&f.blocks, "blocks", "", "the bead this request blocks")
	fl.StringVar(&f.kind, "kind", "", "question|action|fault")
	fl.StringVar(&f.rung, "rung", filing.RungEscalated, "none|escalated|human")
	fl.StringVar(&f.titleFile, "title-file", "", "file holding the title (- for stdin)")
	for _, p := range partFlags {
		v := new(string)
		f.parts[p] = v
		fl.StringVar(v, p+"-file", "", "file holding the "+p+" section (- for stdin)")
	}
	fl.StringArrayVar(&f.labels, "label", nil, "extra label (repeatable)")
	fl.StringArrayVar(&f.meta, "meta", nil, "extra metadata key=value (repeatable)")
	fl.StringArrayVar(&f.stopFiled, "stop-filed", nil, "request this stop already filed (repeatable)")
	fl.StringArrayVar(&f.stopLinked, "stop-linked", nil, "request this stop already linked (repeatable)")
	cmd.RunE = a.verb(ctx, g, func(ctx context.Context) outcome { return runFile(ctx, a, g, f) })
	return cmd
}

// parsedFile is a file call whose arguments passed every check.
type parsedFile struct {
	in filing.FileInput
}

func parseFile(a *app, g *globals, f *fileFlags) (parsedFile, *outcome) {
	bad := func(msg string) (parsedFile, *outcome) {
		o := usageOutcome(msg)
		return parsedFile{}, &o
	}
	if g.actor == "" {
		return bad("--actor is required")
	}
	if f.blocks == "" {
		return bad("--blocks is required")
	}
	if m := token("blocks", f.blocks); m != "" {
		return bad(m)
	}
	switch f.kind {
	case body.KindQuestion, body.KindAction, body.KindFault:
	case "":
		return bad("--kind is required")
	default:
		return bad("--kind must be question, action or fault")
	}
	if !slices.Contains([]string{filing.RungNone, filing.RungEscalated, filing.RungHuman}, f.rung) {
		return bad("--rung must be none, escalated or human")
	}

	meta, msg := parseMeta(f.meta)
	if msg != "" {
		return bad(msg)
	}
	filedBy := ""
	for _, kv := range meta {
		if kv[0] == "filed_by" {
			filedBy = kv[1]
		}
	}
	for _, l := range f.labels {
		if m := token("label", l); m != "" {
			return bad(m)
		}
		switch {
		case l == "human" || l == "escalated":
			return bad("--label " + l + " is owned by --rung")
		case l == "attention" && filedBy != "conversion":
			return bad("--label attention needs --meta filed_by=conversion")
		}
	}
	for _, ids := range [][]string{f.stopFiled, f.stopLinked} {
		for _, id := range ids {
			if m := token("stop id", id); m != "" {
				return bad(m)
			}
		}
	}

	accepted := body.PartsFor(f.kind)
	required := body.Required(f.kind)
	flags := []textFlag{{"title-file", f.titleFile}}
	for _, p := range partFlags {
		path := *f.parts[p]
		if path != "" && !slices.Contains(accepted, p) {
			return bad("--" + p + "-file does not belong to kind " + f.kind)
		}
		flags = append(flags, textFlag{p + "-file", path})
	}
	if f.titleFile == "" {
		return bad("--title-file is required")
	}
	for _, p := range required {
		if *f.parts[p] == "" {
			return bad("--" + p + "-file is required for kind " + f.kind)
		}
	}
	texts, msg := a.readTexts(flags)
	if msg != "" {
		return bad(msg)
	}
	title, ok := oneLine(texts["title-file"])
	if !ok {
		return bad("--title-file must hold one non-empty line")
	}
	if utf8.RuneCountInString(title) > maxTitleRunes {
		return bad("--title-file holds a title over 500 characters")
	}
	in := body.Input{Kind: f.kind, Blocks: []string{f.blocks}}
	set := map[string]*string{
		"ask": &in.Ask, "options": &in.Options, "recommendation": &in.Recommendation,
		"steps": &in.Steps, "where": &in.Where, "success": &in.Success, "report": &in.Report,
		"evidence": &in.Evidence, "preserved": &in.Preserved, "context": &in.Context,
	}
	for _, p := range partFlags {
		*set[p] = texts[p+"-file"]
	}
	for _, p := range required {
		if strings.TrimSpace(*set[p]) == "" {
			return bad("--" + p + "-file is empty")
		}
	}
	rendered, err := body.Render(in)
	if err != nil {
		return bad(err.Error())
	}
	return parsedFile{in: filing.FileInput{
		Blocks: f.blocks, Kind: f.kind, Rung: f.rung, Title: title, Body: rendered,
		Labels: f.labels, Meta: meta, StopFiled: f.stopFiled, StopLinked: f.stopLinked,
	}}, nil
}

// parseMeta splits key=value pairs; a reserved key, a repeated key, a pair
// without = or an empty key is a usage message.
func parseMeta(raw []string) ([][2]string, string) {
	var out [][2]string
	for _, kv := range raw {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			return nil, "--meta " + kv + " is not key=value"
		}
		if m := token("meta key", k); m != "" {
			return nil, m
		}
		if slices.Contains(reservedMeta, k) {
			return nil, "--meta must not name " + k
		}
		if slices.ContainsFunc(out, func(p [2]string) bool { return p[0] == k }) {
			return nil, "--meta repeats " + k
		}
		out = append(out, [2]string{k, v})
	}
	return out, ""
}

func runFile(ctx context.Context, a *app, g *globals, f *fileFlags) outcome {
	p, bad := parseFile(a, g, f)
	if bad != nil {
		return *bad
	}
	c := a.client(g)
	if o, ok := a.gate(ctx, c, filing.RequestType); !ok {
		return o
	}
	filed, err := filing.File(ctx, c, p.in)
	if err != nil {
		return fileFailure(p.in.Blocks, err)
	}
	return outcome{pairs: []line.Pair{
		pair("outcome", "filed"), pair("id", filed.ID), pair("blocks", p.in.Blocks),
		pair("kind", p.in.Kind), pair("rung", p.in.Rung), pair("priority", line.Itoa(filed.Priority)),
	}}
}

func fileFailure(blocks string, err error) outcome {
	var fail *filing.Failure
	if errors.As(err, &fail) {
		o := outcome{exit: exitFailed, detail: fail.Err.Error()}
		word := "failed"
		if fail.Mismatch {
			word, o.exit = "mismatch", exitNotFound
		}
		o.pairs = append([]line.Pair{pair("outcome", word), pair("stage", fail.Stage)}, rollbackPairs(fail.Rollback)...)
		return o
	}
	if errors.Is(err, tracker.ErrNotFound) {
		return notFoundOutcome(blocks, err)
	}
	return failedOutcome("read", err)
}

// rollbackPairs are the four csv pairs every rollback-carrying line holds.
func rollbackPairs(r filing.RollbackResult) []line.Pair {
	return []line.Pair{
		pair("withdrawn", line.Csv(r.Withdrawn)), pair("unlinked", line.Csv(r.Unlinked)),
		pair("kept", line.Csv(r.Kept)), pair("stranded", line.Csv(r.Stranded)),
	}
}
