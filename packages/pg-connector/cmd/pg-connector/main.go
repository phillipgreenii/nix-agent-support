// Command pg-connector is the unified pluggable connector umbrella CLI. The
// command tree, the backend registry and the dispatch live in internal/cli,
// internal/registry and internal/dispatch; this file is only the process entry.
package main

import (
	"os"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/cli"
)

// Version is stamped at build time (-X main.Version=...) and handed to the CLI.
var Version = "dev"

func main() {
	cli.Version = Version
	os.Exit(cli.Main())
}
