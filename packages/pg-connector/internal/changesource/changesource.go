// Package changesource declares ChangeSource, the one interface behind which
// pg-connector's change detection lives, and its ledger Strategy.
//
// There are two Strategies. LedgerSource (this package) is the JSON ledger
// and entity cache with their file lock; it is FROZEN: it MUST NOT gain any
// feature. A feature only the daemon's change feed can provide is declared on
// ChangeSource and answered by the ledger Strategy with ErrUnsupported, which
// the umbrella maps to exitcode.Unsupported. Any new change-detection
// capability lands in the feed Strategy only (cmd/pg-connector's feedSource,
// which needs the registry and so lives next to it, not here).
package changesource

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/ledger"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// ErrUnsupported is the explicit "unsupported by this backend" error a
// Strategy returns for a call it cannot serve.
var ErrUnsupported = errors.New("unsupported by this backend")

// Kind names a Strategy.
type Kind string

const (
	// KindLedger is the frozen JSON-ledger Strategy.
	KindLedger Kind = "ledger"
	// KindFeed is the daemon's SQLite change feed Strategy.
	KindFeed Kind = "feed"
)

// ChangeSource is one backend's change detection, after a changes answer was
// written and flushed.
type ChangeSource interface {
	// Kind names the Strategy.
	Kind() Kind
	// Commit records that consumerID has consumed what the last answer held:
	// the ledger Strategy advances and saves the consumer's cursor, the feed
	// Strategy acknowledges the answer's next_seq.
	Commit(ctx context.Context, consumerID string) error
	// AckThrough acknowledges an explicit feed position (the changes-ack verb).
	// It is feed-only: the ledger Strategy returns ErrUnsupported.
	AckThrough(ctx context.Context, consumerID, query string, nextSeq int64) (*scriptout.Response, error)
}

// LedgerSource is the ledger Strategy for one ledger key. Ledger is the copy
// loaded for the call (it carries the cursor to advance to).
type LedgerSource struct {
	Key    ledger.Ref
	Ledger *ledger.Ledger
	Now    func() time.Time // nil means time.Now
}

var _ ChangeSource = (*LedgerSource)(nil)

// Kind implements ChangeSource.
func (s *LedgerSource) Kind() Kind { return KindLedger }

// Commit advances and persists consumerID's cursor on the key's ledger.
func (s *LedgerSource) Commit(ctx context.Context, consumerID string) error {
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	s.Ledger.AdvanceConsumer(consumerID, now)
	// Re-read under the cycle lock and move only this consumer's cursor,
	// forward: another poll of the key may have saved since s.Ledger was
	// loaded, and writing s.Ledger back whole would undo it.
	version := s.Ledger.Version
	return ledger.Update(ctx, s.Key, nil, func(l *ledger.Ledger) bool {
		l.AdvanceConsumerTo(consumerID, version, now)
		return true
	})
}

// AckThrough is a feed-only call: the ledger Strategy does not support it.
func (s *LedgerSource) AckThrough(_ context.Context, _, _ string, _ int64) (*scriptout.Response, error) {
	return nil, fmt.Errorf("changes-ack on the ledger backend for %s/%s: %w", s.Key.Type, s.Key.Backend, ErrUnsupported)
}
