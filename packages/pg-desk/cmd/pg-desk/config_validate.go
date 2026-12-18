package main

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
)

// The `pg-desk config validate <path>` verb runs the configuration loader's
// whole parse and validation on one file and reports nothing but the verdict.
// It reads no store, state directory or network and does not require a
// configured beads_dir to exist, so a build can run it on a rendered
// config.yaml: a rejection there is a property of the file alone, and the
// build fails with the loader's own message instead of the daemon crashing
// after the file is applied.

func newConfigCmd() *cobra.Command {
	group := &cobra.Command{
		Use:   "config",
		Short: "Inspect pg-desk configuration",
	}
	group.AddCommand(&cobra.Command{
		Use:   "validate <path>",
		Short: "Validate a config.yaml with the configuration loader, without touching the machine",
		Long: "Validate runs the loader's parse and validation on the file at <path>.\n" +
			"It exits 0 when the loader accepts the file and 1, printing the loader's\n" +
			"message on stderr, when it does not. It reads no store, no state directory\n" +
			"and no network, and does not require a configured beads_dir to exist.",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runConfigValidate(cmd.OutOrStdout(), args[0])
		},
	})
	return group
}

// runConfigValidate validates the file at path and prints "ok" on success.
func runConfigValidate(out io.Writer, path string) error {
	if err := config.ValidateFile(path); err != nil {
		return err
	}
	_, err := fmt.Fprintln(out, "ok")
	return err
}
