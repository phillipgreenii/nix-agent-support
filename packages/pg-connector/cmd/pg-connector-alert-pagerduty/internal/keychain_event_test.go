package internal

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestResolveEmitsOneKeychainEventWithoutSecret runs the production resolver
// against a stub security on PATH: one exec writes exactly one keychain_exec
// event naming connector, keychain service and op, and the file never holds
// the secret.
func TestResolveEmitsOneKeychainEventWithoutSecret(t *testing.T) {
	securityStub(t, `echo "TOPSECRET-value"`)
	events := filepath.Join(t.TempDir(), "events.jsonl")
	env := map[string]string{EventsEnv: events}
	r := NewTokenResolver(func(k string) string { return env[k] })

	tok, err := r.Resolve(context.Background(), backendConfig{KeychainService: "svc-x", KeychainAccount: "acct-y"})
	if err != nil || tok != "TOPSECRET-value" {
		t.Fatalf("Resolve = %q, %v", tok, err)
	}
	raw, err := os.ReadFile(events)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 1 {
		t.Fatalf("lines = %d, want 1: %s", len(lines), raw)
	}
	for _, want := range []string{`"connector":"pagerduty"`, `"keychain_service":"svc-x"`, `"op":"resolve"`, `"result":"ok"`, `"change":"keychain_exec"`} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("event %s lacks %s", lines[0], want)
		}
	}
	if strings.Contains(string(raw), "TOPSECRET") || strings.Contains(string(raw), "acct-y") {
		t.Fatalf("event leaks secret or account: %s", raw)
	}
}

// TestResolveFailedExecStillEmitsEvent: a missing item (exit 44) is one event
// whose result is the failure kind.
func TestResolveFailedExecStillEmitsEvent(t *testing.T) {
	securityStub(t, `exit 44`)
	events := filepath.Join(t.TempDir(), "events.jsonl")
	env := map[string]string{EventsEnv: events}
	r := NewTokenResolver(func(k string) string { return env[k] })
	_, _ = r.Resolve(context.Background(), backendConfig{KeychainService: "svc-x", KeychainAccount: "a"})
	raw, _ := os.ReadFile(events)
	if strings.Count(string(raw), "\n") != 1 || !strings.Contains(string(raw), `"result":"other"`) {
		t.Fatalf("events = %q", raw)
	}
}
