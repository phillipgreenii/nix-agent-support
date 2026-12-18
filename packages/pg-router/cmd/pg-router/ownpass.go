package main

import (
	"context"
	"time"

	"github.com/phillipgreenii/pg-router/internal/config"
	"github.com/phillipgreenii/pg-router/internal/daemon"
	"github.com/phillipgreenii/pg-router/internal/discover"
	"github.com/phillipgreenii/pg-router/internal/eventqueue"
)

// ownPassTick is how often the dedicated pass checks which latency-critical
// sources are due (their own period decides when each actually polls).
var ownPassTick = 2 * time.Second

// startOwnPass starts the loop of the dedicated pass of the latency-critical
// sources (INV-LVL-7) on its own goroutine, so a slow ordinary source holding
// the serial producer pass never delays them. With no such source it does
// nothing.
func startOwnPass(ctx context.Context, cfg config.Config, p *discover.OwnPass, q *eventqueue.Queue) {
	if len(p.Sources()) == 0 {
		return
	}
	go runOwnPassLoop(ctx, cfg, p, q, ownPassTick)
}

// runOwnPassLoop starts the due latency-critical sources every tick until ctx
// ends. While the host-load gate would skip a producer tick, only a source also
// marked load_backoff_exempt is started, exactly as for the serial pass.
func runOwnPassLoop(ctx context.Context, cfg config.Config, p *discover.OwnPass, q *eventqueue.Queue, tick time.Duration) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		_, over := daemon.LoadBackoff(cfg)
		p.Tick(ctx, q, over)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
