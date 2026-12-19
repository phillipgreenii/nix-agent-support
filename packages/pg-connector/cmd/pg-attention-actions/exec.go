package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/attentionactions"
)

// Exit statuses of this base build.
const (
	exitOK    = 0
	exitUsage = 2
)

// offer is the descriptive view of an action: never argv.
type offer struct {
	ID                  string `json:"id"`
	Label               string `json:"label"`
	Agent               string `json:"agent"`
	Confirm             bool   `json:"confirm"`
	Destructive         bool   `json:"destructive"`
	RequiresInteractive bool   `json:"requires_interactive"`
}

type offerWithTimeout struct {
	offer
	TimeoutSeconds int `json:"timeout_seconds"`
}

func toOffer(a attentionactions.Action) offer {
	return offer{a.ID, a.Label, a.Agent, a.Confirm, a.Destructive, a.RequiresInteractive}
}

// execute runs one invocation. regPath/regErr come from the trust-anchor
// lookup; a failed lookup refuses every verb with exit 2.
func execute(args []string, regPath string, regErr error, stdout, stderr io.Writer) int {
	return executeWith(args, regPath, regErr, stdout, stderr, defaultRunDeps())
}

func executeWith(args []string, regPath string, regErr error, stdout, stderr io.Writer, deps runDeps) int {
	cmd, err := parseArgs(args)
	if err != nil {
		fmt.Fprintf(stderr, "pg-attention-actions: %v\n", err)
		return exitUsage
	}
	if regErr != nil {
		fmt.Fprintf(stderr, "pg-attention-actions: no usable registry: %v\n", regErr)
		return exitUsage
	}
	res := attentionactions.Load(regPath, slog.New(slog.NewTextHandler(stderr, nil)))
	if res.Missing() {
		fmt.Fprintln(stderr, "pg-attention-actions: registry unavailable; no actions")
		return exitUsage
	}
	reg := res.Registry
	switch cmd.verb {
	case verbShow:
		a, ok := reg.Action(cmd.ids[0])
		if !ok {
			fmt.Fprintf(stderr, "pg-attention-actions: unknown action id %q\n", cmd.ids[0])
			return exitUsage
		}
		fmt.Fprintln(stdout, quoteArgv(a.Argv))
	case verbShowJSON:
		out := []offerWithTimeout{}
		seen := map[string]bool{}
		for _, id := range cmd.ids {
			a, ok := reg.Action(id)
			if !ok || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, offerWithTimeout{toOffer(a), a.TimeoutSeconds})
		}
		return writeJSON(stdout, stderr, out)
	case verbList:
		for _, a := range reg.Actions {
			fmt.Fprintf(stdout, "%s\t%s\t%s\n", a.ID, a.Agent, a.Label)
		}
	case verbListJSON:
		out := []offer{}
		for _, a := range reg.Actions {
			out = append(out, toOffer(a))
		}
		return writeJSON(stdout, stderr, out)
	case verbRun:
		a, ok := reg.Action(cmd.ids[0])
		if !ok {
			fmt.Fprintf(stderr, "pg-attention-actions: unknown action id %q\n", cmd.ids[0])
			return exitUsage
		}
		out := runRecorded(a, cmd, reg.Notifier, deps, stdout, stderr)
		fmt.Fprintf(stderr, "pg-attention-actions: %s\n", out.describe(a.Label))
		return out.Status
	}
	return exitOK
}

func writeJSON(stdout, stderr io.Writer, v any) int {
	b, err := json.Marshal(v)
	if err != nil {
		fmt.Fprintf(stderr, "pg-attention-actions: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, string(b))
	return exitOK
}

var bareWord = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// quoteArgv renders argv as one POSIX shell line, single-quoting each element
// that needs it. It is for reading only.
func quoteArgv(argv []string) string {
	parts := make([]string, len(argv))
	for i, e := range argv {
		if bareWord.MatchString(e) {
			parts[i] = e
		} else {
			parts[i] = "'" + strings.ReplaceAll(e, "'", `'\''`) + "'"
		}
	}
	return strings.Join(parts, " ")
}

// runRecorded runs the action and then writes the audit line and last-output
// file (stdout and stderr not terminals) and, with --notify, posts one
// notification. Record keeping failures are reported and never change the
// run's status.
func runRecorded(a attentionactions.Action, cmd command, notifier string, d runDeps, stdout, stderr io.Writer) runOutcome {
	isTTY := func(w io.Writer) bool { return d.isTerminal != nil && d.isTerminal(w) }
	interactive := isTTY(stdout) || isTTY(stderr)
	var tail *tailBuf
	outW, errW := stdout, stderr
	if !interactive {
		tail = &tailBuf{max: lastOutputBytes}
		outW, errW = teeWriter{stdout, tail}, teeWriter{stderr, tail}
	}
	began := d.now()
	out := runAction(a, cmd.human, d, outW, errW)
	elapsed := d.now().Sub(began)
	if !out.End.IsZero() && !out.Start.IsZero() {
		elapsed = out.End.Sub(out.Start)
	}
	status := out.Status
	exit := out.Exit
	if exit == nil {
		exit = &status
	}
	client := cmd.client
	if client == "" {
		client = "cli"
	}
	line := auditLine{
		TS: began.Format(time.RFC3339), ActionID: a.ID, Client: client, Human: cmd.human,
		Outcome: out.Outcome, Reason: out.Reason, Exit: exit, DurationMS: elapsed.Milliseconds(),
	}
	var saved []byte
	var captured []byte
	if tail != nil {
		captured = tail.bytes()
		if out.Outcome == outcomeRan || out.Outcome == outcomeTimeout {
			saved = captured
			if saved == nil {
				saved = []byte{}
			}
		}
	}
	if d.stateDir != nil {
		if dir := d.stateDir(); dir != "" {
			if err := recordRun(dir, line, saved); err != nil {
				fmt.Fprintf(stderr, "pg-attention-actions: audit record failed: %v\n", err)
			}
		}
	}
	if cmd.notify {
		switch {
		case notifier == "" || d.notify == nil:
			fmt.Fprintln(stderr, "pg-attention-actions: --notify: the registry names no notifier")
		default:
			if err := d.notify(notifier, a.ID, a.Label, notifyBody(out.Outcome, captured)); err != nil {
				fmt.Fprintf(stderr, "pg-attention-actions: notification failed: %v\n", err)
			}
		}
	}
	return out
}
