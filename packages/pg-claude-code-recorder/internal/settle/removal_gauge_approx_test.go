package settle

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/obs"
)

// The gauge is approximate: it counts a Conversation as ready from the time the
// recorder last saw it change, while Remove stays exact and refuses it when its
// original was modified recently.
func TestRemoveRefusesWhatTheApproximateGaugeCountsAsReady(t *testing.T) {
	e := newRemoveEnv(t, false)
	e.oldSettled(5, removeAge+time.Hour)
	e.clk.Advance(removeAge + time.Hour)
	// The original changes after the recorder last saw it (not yet ingested).
	p := e.path(e.transcript())
	if err := os.Chtimes(p, e.clk.Now().Add(-time.Hour), e.clk.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	groups, err := e.sett.groups(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	e.sett.refreshRemovalGauges(context.Background(), groups, map[string]bool{}, e.clk.Now())
	if v, _ := e.obs.Reg.Gauge(obs.MRemovalBacklogConvs, nil); v != 1 {
		t.Fatalf("gauge counts %v ready, want 1 (approximate by design)", v)
	}
	rep := e.remove(sess)
	if len(rep.Removed) != 0 || !hasReason(e.skipReasons(rep, sess), BlockQuietAge) {
		t.Fatalf("Remove did not refuse a recently modified original: %+v", rep)
	}
	if _, err := os.Stat(filepath.Clean(p)); err != nil {
		t.Fatalf("the original is gone: %v", err)
	}
	_ = fmt.Sprint
}
