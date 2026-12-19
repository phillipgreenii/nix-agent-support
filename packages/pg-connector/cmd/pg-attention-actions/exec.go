package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"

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
		out := runAction(a, cmd.human, deps, stdout, stderr)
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
