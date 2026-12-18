// pg-connector-router-pg-router is the router capability's Tier-2 backend: a
// thin executable speaking only the scriptout wire protocol
// (pkg/scriptout.ServeLoop). It implements pkg/provider/router.Provider, which
// is read-only, by running `pg-router dispatches --json` (see
// internal/backend.go). It implements no AuthChecker, so the table carries no
// auth_status entry.
package main

import (
	"os"

	internal "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-router-pg-router/internal"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/router"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
	"github.com/phillipgreenii/x/cmdrun"
)

// Version is stamped at build time (mkGoApp's default versionPath).
var Version = "dev"

func main() {
	os.Exit(run())
}

func run() int {
	return scriptout.ServeLoop(newDispatchTable(internal.New(cmdrun.Exec)))
}

// newDispatchTable builds the router capability's table, then adds the
// capabilities entry computed from the final table's own op names.
func newDispatchTable(backend *internal.Backend) scriptout.DispatchTable {
	return scriptout.AddCapabilities(router.NewDispatchTable(backend), schema.RouterSchemaVersion, scriptout.CapabilitiesResponse{
		ProtocolVersion: scriptout.ProtocolVersion,
		SchemaVersions:  map[string]int{"router": schema.RouterSchemaVersion},
		Version:         Version,
	})
}
