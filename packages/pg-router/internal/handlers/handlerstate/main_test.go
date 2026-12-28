package handlerstate

import (
	"os"
	"testing"
)

// TestMain drops the PG_ROUTER_* variables a router-dispatched session exports
// (the handler state dir override and the router config path), so no test in
// this package depends on the caller's environment. A test that needs one sets
// it explicitly with t.Setenv.
func TestMain(m *testing.M) {
	for _, k := range []string{"PG_ROUTER_HANDLER_STATE_DIR", "PG_ROUTER_CONFIG"} {
		_ = os.Unsetenv(k)
	}
	os.Exit(m.Run())
}
