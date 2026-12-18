// pg-connector-alert-alertmanager is the alert capability's standalone
// Alertmanager Tier-2 backend: a thin executable speaking only the scriptout
// wire protocol (pkg/scriptout.ServeLoop). It implements
// pkg/provider/alert.Provider and pkg/provider/attention.Provider by reading
// the standalone Alertmanager's v2 alerts API, INCLUDING suppressed alerts
// (with inhibitedBy resolved to the cause rule_uids), and the history from
// one Prometheus instant query over ALERTS.
//
// Like the other alert backends it implements no AuthChecker, so the table carries
// no auth_status entry.
package main

import (
	"os"

	internal "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/cmd/pg-connector-alert-alertmanager/internal"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/alert"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/attention"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// Version is stamped at build time (mkGoApp's default versionPath).
var Version = "dev"

func main() {
	os.Exit(run())
}

func run() int {
	return scriptout.ServeLoop(newDispatchTable(internal.New(internal.NewHTTPClient())))
}

// newDispatchTable builds the alert capability's table, merges in the
// attention capability's table, then adds the capabilities entry computed from
// the final table's own op names.
func newDispatchTable(backend *internal.Backend) scriptout.DispatchTable {
	table := alert.NewDispatchTable(backend)
	for op, handler := range attention.NewDispatchTable(backend) {
		table[op] = handler
	}
	return scriptout.AddCapabilities(table, schema.AlertSchemaVersion, scriptout.CapabilitiesResponse{
		ProtocolVersion: scriptout.ProtocolVersion,
		SchemaVersions: map[string]int{
			"alert":     schema.AlertSchemaVersion,
			"attention": schema.AttentionSchemaVersion,
		},
		Version: Version,
	})
}
