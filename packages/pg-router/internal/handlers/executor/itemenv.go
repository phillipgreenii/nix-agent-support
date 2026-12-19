package executor

import (
	"strings"

	"github.com/phillipgreenii/pg-router/internal/handlers/config"
	"github.com/phillipgreenii/pg-router/internal/handlers/handlerstate"
	"github.com/phillipgreenii/pg-router/internal/handlers/item"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
)

// Environment a session of a role whose on_failure is support-request is
// launched with, for the handler's own `split` subcommand that runs inside the
// session: the pool session's external id (the request's stop_session), a
// switch that selects filing over the labels of before, the role's
// request_labels (comma separated; a plain label token never holds a comma) and
// the handler state directory the event log lives in. The names are shared with
// cmd/pg-router-handler-ccpool through the exported constants.
const (
	EnvSession       = "PG_ROUTER_SESSION"
	EnvFileRequests  = "PG_ROUTER_FILE_REQUESTS"
	EnvRequestLabels = "PG_ROUTER_REQUEST_LABELS"
	EnvStateDir      = "PG_ROUTER_HANDLER_STATE_DIR"
)

// supportRequestEnv is that environment for one launch.
func supportRequestEnv(cfg config.Config, cc *roles.CCPoolConfig, session string) map[string]string {
	m := map[string]string{
		EnvSession:      session,
		EnvFileRequests: "1",
		EnvStateDir:     handlerstate.Dir(cfg),
	}
	if len(cc.RequestLabels) > 0 {
		m[EnvRequestLabels] = strings.Join(cc.RequestLabels, ",")
	}
	return m
}

// Item-context environment variable names (INV-CCH-32). Both adapters set
// exactly these three for every payload; the ccpool launch (ccpool.go) and the
// command executor share itemContextEnv so the names never drift.
const (
	envItemRole = "PG_ROUTER_ROLE"
	envItemID   = "PG_ROUTER_ITEM_ID"
	envItemType = "PG_ROUTER_ITEM_TYPE"

	// Correlation ids of the dispatch; omitted from the environment when empty.
	envEventID    = "PG_ROUTER_EVENT_ID"
	envDispatchID = "PG_ROUTER_DISPATCH_ID"
)

// itemContextEnv returns the item context a payload is launched with: the role
// name and the item's ID and Type, and nothing else. The item's Title is
// deliberately left out: it is untrusted free text, and a command role can
// template it into its argv.
//
// eventID and dispatchID are the router's correlation ids for the dispatch;
// an empty one is left out.
func itemContextEnv(roleName string, it item.Item, eventID, dispatchID string) map[string]string {
	m := map[string]string{
		envItemRole: roleName,
		envItemID:   it.ID,
		envItemType: it.Type,
	}
	if eventID != "" {
		m[envEventID] = eventID
	}
	if dispatchID != "" {
		m[envDispatchID] = dispatchID
	}
	return m
}
