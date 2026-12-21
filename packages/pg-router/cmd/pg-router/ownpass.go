package main

import (
	"context"
	"time"

	"github.com/phillipgreenii/pg-router/internal/config"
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
// ends.
func runOwnPassLoop(ctx context.Context, cfg config.Config, p *discover.OwnPass, q *eventqueue.Queue, tick time.Duration) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		p.Tick(ctx, q)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
