package originprobe

import (
	"log/slog"
	"path/filepath"

	"github.com/phillipgreenii/pg-router/internal/handlers/config"
	"github.com/phillipgreenii/pg-router/internal/handlers/eventlog"
)

// NewWithEvents is New with transitions and holds recorded in
// <state dir>/origin-events.jsonl. The event log is best effort: when it cannot
// be opened, transitions are still logged through slog. A configuration with no
// watched origin gets no event log.
func NewWithEvents(cfg config.OriginProbe) *Prober {
	p := New(cfg)
	if len(cfg.Origins) == 0 {
		return p
	}
	if w, err := eventlog.New(filepath.Join(filepath.Dir(p.Dir()), "origin-events.jsonl")); err == nil {
		p.Emit = w.Emit
	} else {
		slog.Warn("origin probe: event log unavailable", "err", err)
	}
	return p
}
