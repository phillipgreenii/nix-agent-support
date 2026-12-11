//go:build integration

package settle

import (
	"context"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
)

// manifest builds the manifest of a Conversation through the real ArchiveWriter
// adapter, which owns that work since WriteArchive moved onto the port.
func (s *Settler) manifest(ctx context.Context, c *conv, method string, now time.Time) (store.Manifest, error) {
	a := NewStoreArchiveWriter(s.st, s.cfg.Copier, ArchiveDeps{Parser: s.cfg.Parser})
	return a.manifest(ctx, s.convFiles(c, now), method, now)
}
