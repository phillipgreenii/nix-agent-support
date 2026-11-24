// Package attentionlist is the application service behind `pg-desk attention
// list` and the pg-desk-attention plugin: load the configuration, open the
// local store read-only and run the attention evaluator. Both commands import
// this one seam instead of each carrying its own copy.
package attentionlist

import (
	"context"
	"errors"
	"fmt"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/attention"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// ErrNoRepo is returned when the configuration names no repository.
var ErrNoRepo = errors.New("no repository configured")

// Deps are the seams of the use case.
type Deps struct {
	LoadConfig func(context.Context) (*config.Config, error)
	OpenStore  func() (*store.Store, error)
	Clock      attention.Clock
}

// Outcome is an evaluation with the (still open) store and primary repo.
type Outcome struct {
	Result attention.Result
	Store  *store.Store
	Repo   string
}

// Evaluate loads the config, opens the store and evaluates attention. The
// returned error wraps the failing stage ("load config", "open store"); the
// caller closes Outcome.Store on success. A configuration or store that cannot
// be read is an error, never an empty result that would read as "all clear".
func Evaluate(ctx context.Context, d Deps) (Outcome, error) {
	cfg, err := d.LoadConfig(ctx)
	if err != nil {
		return Outcome{}, fmt.Errorf("load config: %w", err)
	}
	if len(cfg.Repos) == 0 {
		return Outcome{}, ErrNoRepo
	}
	repo := cfg.PrimaryRepo()
	st, err := d.OpenStore()
	if err != nil {
		return Outcome{}, fmt.Errorf("open store: %w", err)
	}
	res, err := attention.Evaluate(ctx, attention.Inputs{Store: st, Repo: repo, Config: cfg, Clock: d.Clock})
	if err != nil {
		_ = st.Close()
		return Outcome{}, err
	}
	return Outcome{Result: res, Store: st, Repo: repo}, nil
}
