package metrics

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/phillipgreenii/x/scrapesnap/scrapetest"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/focus"
)

// A held focus refresh must not block the read a scrape makes: the stale value
// is still served, and the refreshed one shows once the hold ends. Real time:
// the scrapetest helper must not run inside a synctest bubble.
func TestCachedFocus_HeldRefreshDoesNotBlockRead(t *testing.T) {
	gate := scrapetest.NewGate(t, scrapetest.HoldFrom(2))
	var calls atomic.Int32
	clk := &fakeClock{t: time.Unix(1_000, 0)}
	c := newCachedFocus(func() (focus.Health, error) {
		n := calls.Add(1)
		_ = gate.Hold(context.Background())
		return focus.Health{Selected: int(n)}, nil
	}, 30*time.Second, clk.now)

	if h, err := c.get(); err != nil || h.Selected != 1 {
		t.Fatalf("first = %d, %v", h.Selected, err)
	}
	clk.advance(time.Minute)
	if _, err := c.get(); err != nil { // past the TTL: starts the held refresh
		t.Fatal(err)
	}
	collect := func(context.Context) ([]string, error) {
		h, err := c.get()
		if err != nil {
			return nil, err
		}
		return []string{fmt.Sprintf("pg_desk_focus_selected_%d", h.Selected)}, nil
	}
	scrapetest.CollectNotBlocked(
		t, collect, gate,
		scrapetest.WithHangGuard(5*time.Second),
		scrapetest.WantSeries("pg_desk_focus_selected_1"),
		scrapetest.WantAfterRelease("pg_desk_focus_selected_2"),
	)
}
