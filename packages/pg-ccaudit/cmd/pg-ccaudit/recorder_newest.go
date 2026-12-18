package main

import (
	"context"
	"fmt"
	"time"

	"github.com/phillipgreenii/pg-ccaudit/internal/query"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/client"
)

// recorderTimeout bounds the optional recorder lookup so a wedged daemon cannot
// make a read-only report hang.
const recorderTimeout = 5 * time.Second

// inventoryer is the one recorder operation the freshness lookup needs.
type inventoryer interface {
	FilesInventory(ctx context.Context, req client.InventoryRequest) (*client.InventoryAnswer, error)
}

// recorderNewest returns the newest record time the recorder holds for the
// transcript source, or the zero time when it holds nothing at or after the
// newest indexed event. Asking for files whose newest record is at or after
// that event keeps the answer to the few files still being written, instead of
// paging the whole inventory.
func recorderNewest(ctx context.Context, inv inventoryer, newestEventTS string) (time.Time, error) {
	req := client.InventoryRequest{Sources: []string{"claude-transcript"}, Limit: 500}
	if newestEventTS != "" {
		if _, err := time.Parse(time.RFC3339Nano, newestEventTS); err == nil {
			req.Since = newestEventTS
		}
	}
	var newest time.Time
	for {
		ans, err := inv.FilesInventory(ctx, req)
		if err != nil {
			return time.Time{}, err
		}
		for _, f := range ans.Files {
			t, err := time.Parse(time.RFC3339Nano, f.Last)
			if err == nil && t.After(newest) {
				newest = t
			}
		}
		if !ans.More || len(ans.Files) == 0 {
			return newest, nil
		}
		req.After = ans.Files[len(ans.Files)-1].File
	}
}

// addRecorderFreshness asks the recorder (when the index is on the recorder
// feed) how new its newest transcript record is and stores the answer on s. A
// recorder that is down is recorded as an error, never fatal.
func addRecorderFreshness(ctx context.Context, s *query.Staleness, socket string) {
	if !s.RecorderFeed {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, recorderTimeout)
	defer cancel()
	c, err := client.Dial(ctx, client.Options{Socket: socket, Name: "pg-ccaudit"})
	if err != nil {
		s.SetRecorderNewest(time.Time{}, fmt.Errorf("recorder offline: %w", err))
		return
	}
	newest, err := recorderNewest(ctx, c, s.NewestEventTS)
	s.SetRecorderNewest(newest, err)
}
