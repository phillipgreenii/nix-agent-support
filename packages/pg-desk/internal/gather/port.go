package gather

import (
	"context"
	"encoding/json"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/client"
)

// Client is the connector port of the hydration paths: the two verbs of the
// typed pg-connector client (packages/pg-connector/client.Client) that
// targeted reads and fan-out reads go through. Its method set is taken from
// that client and nothing is added to it; client.Client satisfies it.
type Client interface {
	Targeted(ctx context.Context, args ...string) (json.RawMessage, error)
	FanOutStdout(ctx context.Context, args ...string) (json.RawMessage, error)
}

var _ Client = client.Client{}

// ClientFactory builds the Client for one call environment. client.Client
// carries its environment and timeout as fields, not as call arguments, so
// the port is a factory over them. A nil factory means the production
// client: client.Client over this package's runner, which is
// internal/connector.Run (and so its Use seam) with the per-call deadline.
type ClientFactory func(env []string) Client

// SetClientFactory installs the connector port the hydration paths read
// through (nil restores the production client).
func (g *Gatherer) SetClientFactory(f ClientFactory) { g.clients = f }

// client returns the connector client for one call environment.
func (g *Gatherer) client(env []string) Client {
	if g.clients != nil {
		return g.clients(env)
	}
	return client.Client{Run: g.clientRunner, Env: env, Timeout: callTimeout}
}
