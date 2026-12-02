package cli

import (
	"context"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/dispatch"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/registry"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/changesource"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// feedSource is the feed Strategy of changesource.ChangeSource: a backend that
// declares owns_changes keeps its own change log (the daemon's SQLite change
// feed), and its consumer position is acknowledged on the backend with
// changes_ack. Any new change-detection capability lands here, never in the
// frozen ledger Strategy.
type feedSource struct {
	reg     *registry.Registry
	backend string
	query   string
	// nextSeq is the answered source row's next_seq; nil when the backend did
	// not answer, in which case Commit acknowledges nothing.
	nextSeq *int64
}

var _ changesource.ChangeSource = (*feedSource)(nil)

func (s *feedSource) Kind() changesource.Kind { return changesource.KindFeed }

// Commit acknowledges the answered position, with that source's own next_seq
// (also when it returned no change). A source that did not answer is never
// acknowledged.
func (s *feedSource) Commit(ctx context.Context, consumerID string) error {
	if s.nextSeq == nil {
		return nil
	}
	_, err := s.AckThrough(ctx, consumerID, s.query, *s.nextSeq)
	return err
}

// AckThrough sends changes_ack {consumer, query?, next_seq} to the backend.
func (s *feedSource) AckThrough(ctx context.Context, consumerID, query string, nextSeq int64) (*scriptout.Response, error) {
	return dispatch.InvokeOne(ctx, s.reg, s.backend, "changes_ack", ackCallArgs(consumerID, query, nextSeq))
}
