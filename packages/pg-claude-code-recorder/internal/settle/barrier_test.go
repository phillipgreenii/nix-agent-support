package settle

import (
	"io/fs"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/fsx"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/obs"
)

// failReadDirFS fails ReadDir of one directory, once armed, as a full volume or a
// vanished directory would.
type failReadDirFS struct {
	fsx.FS
	armed *bool
	dir   func() string
}

func (f failReadDirFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if *f.armed && name == f.dir() {
		return nil, &os.PathError{Op: "readdir", Path: name, Err: syscall.ENOSPC}
	}
	return f.FS.ReadDir(name)
}

// The archive flush is what remains of the durability barrier. When it fails
// the removal is refused with its own reason, counted as a blocked operation
// when the cause is a full volume, and nothing is moved.
func TestArchiveFlushFailureRefusesRemovalAsDurabilityBarrier(t *testing.T) {
	armed := false
	e := newEnvWith(t, false, func(pre *env) {
		pre.removeOn = true
		pre.claudeFS = func(in fsx.FS) fsx.FS {
			// pre is the env being built; its store exists by the time ReadDir runs.
			return failReadDirFS{FS: in, armed: &armed, dir: func() string { return pre.st.SegDir(sess) }}
		}
	})
	content := e.oldSettled(6, removeAge+time.Hour)
	armed = true
	rep := e.remove(sess)
	if len(rep.Removed) != 0 || !hasReason(e.skipReasons(rep, sess), BlockBarrier) {
		t.Fatalf("removal with a failing archive flush: %+v (skipped %v)", rep, e.skipReasons(rep, sess))
	}
	if e.readOrig(e.transcript()) != content {
		t.Fatal("the original changed although the archive flush failed")
	}
	if got := e.stage(); got != StageSettled {
		t.Fatalf("stage = %s, want settled", got)
	}
	if e.counter(obs.MBlockedNoSpace, map[string]string{"op": obs.OpRemovalBarrier}) < 1 {
		t.Fatal("blocked_no_space_total{op=removal_barrier} not counted for a full volume")
	}
	armed = false
	if rep := e.remove(sess); len(rep.Removed) != 1 {
		t.Fatalf("removal once the flush works again: %+v", rep)
	}
}
