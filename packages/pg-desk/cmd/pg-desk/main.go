// Command pg-desk is the operator's triage desk for PR/issue work surfaced
// through pg-connector: it gathers facts, derives meaning from them, and
// serves a triage view and an opener, while signaling agent work through
// beads. It is generic and config-driven and MUST contain no organization
// identifiers — see docs/behavior/pg-desk/README.md.
//
// This file wires the Cobra command tree only. Every subcommand below is a
// STUB in this phase (docket pg2-2j5ac.32, Phase 9): each returns
// notImplemented (stub.go) until its own later packet in this docket fills
// it in with real behavior. Registration happens via each subcommand file's
// own init(), matching the retired PR tool's existing cmd pattern (see e.g.
// main.go there).
//
// Composition rule (D10, docs/behavior/pg-desk/README.md "Composition
// rule"): pg-desk execs no binary other than pg-connector and the
// operator-configured browser opener, directly or transitively — enforced
// by composition_test.go's chokepoint test.
//
// Telemetry: D24's original "nothing over OpenTelemetry/Prometheus in
// Phase 9" declaration was resolved by the observability review
// (pg2-7kizi) — see docs/behavior/pg-desk/README.md's "Telemetry
// declaration" section for the current state. `serve` now wires a real
// Prometheus metrics catalog and telemetry.Init for OTLP log export
// (serve.go), but main.go itself still does not, unlike
// the retired PR tool's cmd/main.go's global Init: telemetry is scoped to
// `serve` only, since `run`/`run issue` already log structured JSON and
// stay untouched.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"
)

// Version is set at build time via -ldflags.
var Version = "dev"

var rootCmd = &cobra.Command{
	Use:     "pg-desk",
	Short:   "Operator triage desk for PR/issue work surfaced through pg-connector",
	Version: Version,
}

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print version information",
	RunE: func(cmd *cobra.Command, args []string) error {
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "pg-desk %s\n", Version)
		return err
	},
}

func init() {
	rootCmd.AddCommand(versionCmd)
	// The matter group registers directly, not as a typed entity group:
	// nothing gathers a matter, so it has none of the typed verbs.
	rootCmd.AddCommand(newMatterCmd())
	rootCmd.AddCommand(newConfigCmd())
}

func main() {
	ctx, cancel := armSignals(signal.NotifyContext, syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	if code := execute(ctx, os.Stderr); code != 0 {
		os.Exit(code)
	}
}

// armSignals registers sigs once and returns a context that ends on the first
// one. It also releases the registration as soon as that context ends, so a
// second signal takes its default action and kills the process while the first
// drives a graceful shutdown (the workspace "second signal kills" convention).
// notify is signal.NotifyContext; tests pass a fake.
func armSignals(notify func(context.Context, ...os.Signal) (context.Context, context.CancelFunc), sigs ...os.Signal) (context.Context, context.CancelFunc) {
	ctx, stop := notify(context.Background(), sigs...)
	context.AfterFunc(ctx, stop)
	return ctx, stop
}

// execute runs the command tree against the process arguments and returns
// the process exit code (0 on success; a failure's text goes to stderr, its
// code from exitCodeFor). main is its only production caller; tests run a
// verb in process through it instead of re-executing the test binary.
func execute(ctx context.Context, stderr io.Writer) int {
	if err := rootCmd.ExecuteContext(ctx); err != nil {
		fmt.Fprintln(stderr, err)
		return exitCodeFor(err)
	}
	return 0
}
