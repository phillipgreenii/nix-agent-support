package tokenguard

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/connectord/keychain"
)

type kcEvents struct {
	mu  sync.Mutex
	evs []keychain.Event
}

func (r *kcEvents) Record(e keychain.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.evs = append(r.evs, e)
}

// TestGuardStartEmitsOneKeychainEventWithoutSecret runs the real guard and the
// real keychain.Security against a stub security executable: the one exec made
// at start emits exactly one event naming connector, service and op, and no
// field carries the secret.
func TestGuardStartEmitsOneKeychainEventWithoutSecret(t *testing.T) {
	dir := t.TempDir()
	stub := filepath.Join(dir, "security")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\necho "+fixtureToken+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	rec := &kcEvents{}
	kc := keychain.Observed{Inner: keychain.Security{Path: stub}, Connector: "jira", Rec: rec}
	g := New(Config{Keychain: kc, Store: &memStore{}, Service: "svc-x", Account: "acct-y"})
	g.Start(context.Background())
	g.Close()

	if len(rec.evs) != 1 {
		t.Fatalf("events = %d, want 1: %+v", len(rec.evs), rec.evs)
	}
	want := keychain.Event{Connector: "jira", Service: "svc-x", Op: ReadStart, Result: "ok"}
	if rec.evs[0] != want {
		t.Fatalf("event = %+v, want %+v", rec.evs[0], want)
	}
	if s := fmt.Sprintf("%+v", rec.evs[0]); containsAny(s, fixtureToken, "acct-y") {
		t.Fatalf("event leaks secret or account: %s", s)
	}
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
	}
	return false
}
