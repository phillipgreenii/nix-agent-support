// Command support-request files, lists and answers support-request beads: the
// beads one agent files to ask a question, request an action or report a fault
// that blocks its work. Every subcommand prints, first, one line of key=value
// pairs starting outcome=<word>, before any non-zero exit.
package main

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/phillipgreenii/x/cmdrun"
	"github.com/spf13/cobra"

	"github.com/phillipgreenii/support-request/internal/line"
	"github.com/phillipgreenii/support-request/internal/tracker"
)

// Version is overridden at build time by mkGoApp (versionPath = "main.Version").
var Version = "dev"

// Exit codes of the helper's interface.
const (
	exitOK           = 0
	exitUsage        = 2
	exitFailed       = 3
	exitNotFound     = 4
	exitRefused      = 5
	exitUnregistered = 6
)

// runbookPath is the runbook an unregistered-type line points at.
const runbookPath = "docs/runbooks/beads-custom-issue-types.md"

// app carries what a verb needs from its process: the bd runner, the standard
// streams and the clock. Tests replace them.
type app struct {
	Runner cmdrun.Runner
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	Now    func() time.Time
}

// globals are the flags every verb takes.
type globals struct {
	bdDir string
	actor string
	json  bool
}

func (a *app) client(g *globals) tracker.Client {
	return tracker.Client{Run: a.Runner, Dir: g.bdDir, Actor: g.actor}
}

// outcome is what a verb reports: the first line's pairs, an exit code, the
// items of a listing and a detail for stderr.
type outcome struct {
	pairs []line.Pair
	items [][]line.Pair
	// jsonItems, when set, replaces items under --json (a listing's items carry
	// keys the text lines do not).
	jsonItems [][]line.Pair
	exit      int
	detail    string
}

func pair(k, v string) line.Pair { return line.Pair{k, v} }

func usageOutcome(msg string) outcome {
	return outcome{pairs: []line.Pair{pair("outcome", "usage"), pair("message", msg)}, exit: exitUsage}
}

func failedOutcome(stage string, err error) outcome {
	return outcome{pairs: []line.Pair{pair("outcome", "failed"), pair("stage", stage)}, exit: exitFailed, detail: err.Error()}
}

func notFoundOutcome(id string, err error) outcome {
	return outcome{pairs: []line.Pair{pair("outcome", "not-found"), pair("id", id)}, exit: exitNotFound, detail: err.Error()}
}

func refusedOutcome(reason string) outcome {
	return outcome{pairs: []line.Pair{pair("outcome", "refused"), pair("reason", reason)}, exit: exitRefused}
}

// emit prints the first line, then under --json one blank line and one object.
func (a *app) emit(o outcome, asJSON bool) {
	_, _ = io.WriteString(a.Stdout, line.KV(o.pairs...)+"\n")
	if asJSON {
		items := o.items
		if o.jsonItems != nil {
			items = o.jsonItems
		}
		if obj, err := line.Object(o.pairs, items); err == nil {
			_, _ = io.WriteString(a.Stdout, "\n"+string(obj)+"\n")
		}
	} else {
		for _, it := range o.items {
			_, _ = io.WriteString(a.Stdout, line.KV(it...)+"\n")
		}
	}
	if o.detail != "" {
		_, _ = io.WriteString(a.Stderr, o.detail+"\n")
	}
}

// gate is the registration check every verb runs after its arguments and
// before any other bd call. ok false means o is the answer to print.
func (a *app) gate(ctx context.Context, c tracker.Client, typ string) (o outcome, ok bool) {
	reg, err := c.TypeRegistered(ctx, typ)
	if err != nil {
		return failedOutcome("types", err), false
	}
	if !reg {
		return outcome{
			pairs: []line.Pair{pair("outcome", "unregistered"), pair("runbook", runbookPath)},
			exit:  exitUnregistered,
		}, false
	}
	return outcome{}, true
}

type exitError struct{ code int }

func (e *exitError) Error() string { return "exit" }

// verb wraps a verb's run function as a cobra command body: it prints the
// outcome and turns a non-zero exit into an exitError.
func (a *app) verb(ctx context.Context, g *globals, run func(ctx context.Context) outcome) func(*cobra.Command, []string) error {
	return func(_ *cobra.Command, args []string) error {
		if len(args) > 0 {
			a.emit(usageOutcome("unexpected argument "+args[0]), g.json)
			return &exitError{exitUsage}
		}
		o := run(ctx)
		a.emit(o, g.json)
		if o.exit != exitOK {
			return &exitError{o.exit}
		}
		return nil
	}
}

func newRootCmd(ctx context.Context, a *app) *cobra.Command {
	g := &globals{}
	root := &cobra.Command{
		Use:           "support-request",
		Short:         "file, list and answer support-request beads",
		Version:       Version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().StringVar(&g.bdDir, "bd-dir", "", "tracker root, handed to bd -C (absent: plain bd)")
	root.PersistentFlags().StringVar(&g.actor, "actor", "", "actor id (required on every verb that writes)")
	root.PersistentFlags().BoolVar(&g.json, "json", false, "after the first line print one JSON object")
	root.RunE = func(*cobra.Command, []string) error {
		a.emit(usageOutcome("a verb is required"), false)
		return &exitError{exitUsage}
	}
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return &usageError{err} })
	root.AddCommand(
		newFileCmd(ctx, a, g), newReleaseCmd(ctx, a, g),
		newListCmd(ctx, a, g), newPendingCmd(ctx, a, g), newBlocksCmd(ctx, a, g),
		newOpenCmd(ctx, a, g), newRulingsCmd(ctx, a, g), newFoldCmd(ctx, a, g),
		newRespondCmd(ctx, a, g), newDeclineCmd(ctx, a, g), newAskContextCmd(ctx, a, g),
		newHandUpCmd(ctx, a, g), newSendBackCmd(ctx, a, g), newNotNowCmd(ctx, a, g),
		newAmendCmd(ctx, a, g), newAddBeadCmd(ctx, a, g), newRollbackCmd(ctx, a, g),
		newWithdrawCmd(ctx, a, g), newCancelWorkCmd(ctx, a, g),
	)
	return root
}

// usageError is a flag or argument complaint of cobra's own.
type usageError struct{ err error }

func (e *usageError) Error() string { return e.err.Error() }

// run executes the command line and returns the process exit code.
func run(ctx context.Context, args []string, a *app) int {
	root := newRootCmd(ctx, a)
	root.SetArgs(args)
	root.SetOut(a.Stderr)
	root.SetErr(a.Stderr)
	err := root.ExecuteContext(ctx)
	if err == nil {
		return exitOK
	}
	var ee *exitError
	if errors.As(err, &ee) {
		return ee.code
	}
	a.emit(usageOutcome(strings.TrimSpace(err.Error())), false)
	return exitUsage
}

func main() {
	a := &app{
		Runner: cmdrun.Exec, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
		Now: func() time.Time { return time.Now().UTC() },
	}
	os.Exit(run(context.Background(), os.Args[1:], a))
}
