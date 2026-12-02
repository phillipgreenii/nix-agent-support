package cli

import (
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/registry"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/ledger"
)

// resolveConsumerPruneAfter reads state.consumer_prune_after from the
// parsed config (see Registry.StateValue). CONFIRMED on-disk value: the
// rendered string uses a bare integer-plus-"d" (days) suffix, e.g. "30d",
// NOT Go's native time.ParseDuration format, which has no "d" unit at all
// and would ERROR on this exact string. The "<N>d" form is parsed as the
// PRIMARY accepted form (ledger.ParseDayDuration); a plain Go duration
// string (e.g. "720h") is additionally accepted as a forward-compatibility
// fallback via time.ParseDuration. Defaults to 30 days when the key or file
// is absent, or when the value is neither a valid "<N>d" string nor a valid
// Go duration string.
func resolveConsumerPruneAfter(reg *registry.Registry) time.Duration {
	const def = 30 * 24 * time.Hour

	v, ok := reg.StateValue("consumer_prune_after")
	if !ok {
		return def
	}
	if d, ok := ledger.ParseDayDuration(v); ok {
		return d
	}
	if d, err := time.ParseDuration(v); err == nil {
		return d
	}
	return def
}
