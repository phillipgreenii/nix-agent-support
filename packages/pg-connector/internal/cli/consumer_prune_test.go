package cli

import (
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/registry"
)

func TestResolveConsumerPruneAfter_DefaultsWhenAbsentOrUnparsable(t *testing.T) {
	if got := resolveConsumerPruneAfter(nil); got != 30*24*time.Hour {
		t.Fatalf("nil registry: got %v, want 30d", got)
	}

	absent, err := registry.Parse([]byte(`connector: {}`), "test.yaml")
	if err != nil {
		t.Fatalf("registry.Parse(absent state): %v", err)
	}
	if got := resolveConsumerPruneAfter(absent); got != 30*24*time.Hour {
		t.Fatalf("absent state key: got %v, want 30d", got)
	}

	unparsable, err := registry.Parse([]byte(`
connector: {}
state:
  consumer_prune_after: "not-a-duration"
`), "test.yaml")
	if err != nil {
		t.Fatalf("registry.Parse(unparsable): %v", err)
	}
	if got := resolveConsumerPruneAfter(unparsable); got != 30*24*time.Hour {
		t.Fatalf("unparsable state value: got %v, want 30d", got)
	}
}

func TestResolveConsumerPruneAfter_ParsesDeployedDayForm(t *testing.T) {
	// The literal string currently deployed in
	// phillipg-nix-ziprecruiter's machine config.
	reg, err := registry.Parse([]byte(`
connector: {}
state:
  consumer_prune_after: "30d"
`), "test.yaml")
	if err != nil {
		t.Fatalf("parseRegistry: %v", err)
	}
	got := resolveConsumerPruneAfter(reg)
	want := 30 * 24 * time.Hour
	if got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestResolveConsumerPruneAfter_AcceptsGoDurationFallback(t *testing.T) {
	reg, err := registry.Parse([]byte(`
connector: {}
state:
  consumer_prune_after: "720h"
`), "test.yaml")
	if err != nil {
		t.Fatalf("parseRegistry: %v", err)
	}
	got := resolveConsumerPruneAfter(reg)
	want := 720 * time.Hour
	if got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
}
