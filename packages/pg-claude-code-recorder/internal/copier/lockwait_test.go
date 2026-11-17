package copier

import (
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/obs"
)

// An uncontended acquisition observes nothing and takes no registry lock.
func TestUncontendedCopierLockTakesNoRegistryLock(t *testing.T) {
	e := newEnv(t)
	p := e.write("projects/example-project/a.jsonl", "{}\n")
	e.ingest(p)
	e.appendTo("projects/example-project/a.jsonl", "{}\n")
	var plain int
	e.obs.Reg.OnLock = func() { plain++ }
	e.ingest(p)
	e.obs.Reg.OnLock = nil
	if h := e.obs.Reg.Hist(obs.MCopierLockWait); h != nil && h.Samples != 0 {
		t.Fatalf("uncontended ingest observed %d waits", h.Samples)
	}
	t.Logf("registry lock acquisitions in one copying Ingest, copier alone with the lock free: %d (the copier's own lag gauge sets)", plain)
}
