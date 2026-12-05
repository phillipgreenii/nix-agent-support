// auth.go: credential resolution for pg-connector-alert-pagerduty (design
// 10). The API key comes from the macOS Keychain (default service
// pd-schedule-manager, account pagerduty-api, both configurable), falling
// back to the PAGERDUTY_API_TOKEN environment variable. Credential resolution
// is each backend's own concern, so it stays here and is never shared (ADR
// 0062 principle 6); the existing Python pd-schedule-manager is only a source of patterns, not a dependency.
package internal

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/connectord/keychain"
	evlog "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/eventlog"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
	"github.com/phillipgreenii/x/cmdrun"
)

const (
	// DefaultKeychainService and DefaultKeychainAccount name the Keychain item
	// pd-schedule-manager already uses.
	DefaultKeychainService = "pd-schedule-manager"
	DefaultKeychainAccount = "pagerduty-api"
	// TokenEnvVar is the fallback environment variable.
	TokenEnvVar = "PAGERDUTY_API_TOKEN"
)

// errNoToken means neither the Keychain nor the environment yielded a key.
var errNoToken = errors.New("no PagerDuty API key found (Keychain item or " + TokenEnvVar + ")")

// Keychain reads one generic password. It is the seam that keeps tests off the
// real Keychain. Any error means "not available" and falls through to the
// environment fallback.
type Keychain interface {
	Password(ctx context.Context, service, account string) (string, error)
}

// securityKeychain shells out to `security find-generic-password -w`, the same
// call pd-schedule-manager makes.
type securityKeychain struct{}

func (securityKeychain) Password(ctx context.Context, service, account string) (string, error) {
	res := cmdrun.Exec(ctx, scriptout.BoundChild(cmdrun.Call{
		Name:    "security",
		Args:    []string{"find-generic-password", "-a", account, "-s", service, "-w"},
		Timeout: scriptout.ChildTimeout,
	}))
	if err := scriptout.ResultErr(res); err != nil {
		return "", fmt.Errorf("keychain item %s/%s: %w", service, account, err)
	}
	return strings.TrimSpace(string(res.Stdout)), nil
}

// TokenResolver resolves the API key.
type TokenResolver struct {
	keychain Keychain
	getenv   func(string) string
	cache    *tokenCache
}

// NewTokenResolver returns the production resolver (real Keychain, real env).
func NewTokenResolver(getenv func(string) string) *TokenResolver {
	return &TokenResolver{keychain: observedKeychain(securityKeychain{}, getenv), getenv: getenv, cache: newTokenCache(getenv)}
}

// Event log wiring for keychain execs: one line per `security` launch, naming
// the connector, keychain service and op so a launch spike is attributable.
const (
	// ServiceName is the backend's state directory and log service name.
	ServiceName = "pg-connector-alert-pagerduty"
	// EventsEnv overrides the event log path; "off" disables it.
	EventsEnv = "PG_CONNECTOR_ALERT_PAGERDUTY_EVENTS_FILE"
	// connectorName and opResolve label the keychain events.
	connectorName = "pagerduty"
	opResolve     = "resolve"
)

// observedKeychain wraps kc so each exec appends one keychain_exec line to the
// backend's event log (best effort; none when the log is disabled).
func observedKeychain(kc Keychain, getenv func(string) string) Keychain {
	return keychain.Observed{Inner: kc, Connector: connectorName, Rec: keychainEventLog{path: evlog.Resolve(getenv, EventsEnv, ServiceName)}}
}

type keychainEventLog struct{ path string }

func (l keychainEventLog) Record(ev keychain.Event) {
	if l.path == "" {
		return
	}
	evlog.WriteBestEffort(l.path, 0, map[string]any{
		"time":             time.Now().UTC().Format(time.RFC3339Nano),
		"level":            "info",
		"msg":              "keychain exec",
		"service":          ServiceName,
		"change":           "keychain_exec",
		"connector":        ev.Connector,
		"keychain_service": ev.Service,
		"op":               ev.Op,
		"result":           ev.Result,
	})
}

// Resolve returns the API key: Keychain first (unless disabled), then the
// environment. A missing key is errNoToken.
func (r *TokenResolver) Resolve(ctx context.Context, cfg backendConfig) (string, error) {
	if !cfg.DisableKeychain {
		if tok := r.cache.get(cfg.KeychainService, cfg.KeychainAccount); tok != "" {
			return tok, nil
		}
		if tok, err := r.keychain.Password(keychain.WithOp(ctx, opResolve), cfg.KeychainService, cfg.KeychainAccount); err == nil && tok != "" {
			r.cache.put(cfg.KeychainService, cfg.KeychainAccount, tok)
			return tok, nil
		}
	}
	if tok := strings.TrimSpace(r.getenv(TokenEnvVar)); tok != "" {
		return tok, nil
	}
	return "", errNoToken
}
