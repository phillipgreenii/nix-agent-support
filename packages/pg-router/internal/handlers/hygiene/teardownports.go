package hygiene

import (
	"github.com/phillipgreenii/pg-router/internal/handlers/gwm"
)

// teardownPorts are the external ports and tunables the closed-bead teardown
// and the bulk-delete passes use. The zero value selects production behavior
// for every field, so a Sweeper that sets nothing tears down exactly as before;
// a test substitutes one field on its own copy.
type teardownPorts struct {
	// gwm is the pg-gwm client the teardown ends leases through; nil means the
	// production CLI client at the repo root.
	gwm gwm.Client
}
