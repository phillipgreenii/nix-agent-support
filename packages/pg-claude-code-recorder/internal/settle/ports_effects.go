package settle

import (
	"context"
	"os"
	"path/filepath"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/copier"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/faults"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/fsx"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
)

// The real effect-port adapters are the *Locked copier operations: the shell
// owns Copier.WithLock, so an adapter never takes the copier lock or the run
// lock.

// NewStoreCopyRemover returns the CopyRemover over the copier and the store.
func NewStoreCopyRemover(st *store.Store, cp *copier.Copier) CopyRemover {
	return &copyRemover{st: st, cp: cp}
}

// storeArchiveWriter is the real ArchiveWriter adapter. It has no WriteArchive
// yet, so it does not satisfy ArchiveWriter until that method is added.
type storeArchiveWriter struct {
	st *store.Store
	cp *copier.Copier
	fs fsx.FS
}

// NewStoreArchiveWriter returns the real ArchiveWriter adapter over the copier
// and the store.
func NewStoreArchiveWriter(st *store.Store, cp *copier.Copier) *storeArchiveWriter {
	return &storeArchiveWriter{st: st, cp: cp, fs: st.FS()}
}

type copyRemover struct {
	st *store.Store
	cp *copier.Copier
}

var _ CopyRemover = (*copyRemover)(nil)

// storeFiles returns the store rows of ids, keyed by id; an id with no row is
// absent.
func storeFiles(st *store.Store, ids ...int64) (map[int64]store.File, error) {
	fs, err := st.FilesByIDs(ids)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]store.File, len(fs))
	for _, f := range fs {
		out[f.ID] = f
	}
	return out, nil
}

// storeFile is the store row of one file; ErrNotFound when there is none.
func storeFile(st *store.Store, id int64) (store.File, error) {
	m, err := storeFiles(st, id)
	if err != nil {
		return store.File{}, err
	}
	f, ok := m[id]
	if !ok {
		return store.File{}, ErrNotFound
	}
	return f, nil
}

// NewGeneration starts a new generation of f from the original's current path,
// keeping the old one.
func (a *storeArchiveWriter) NewGeneration(f FileRow, reason string) error {
	sf, err := storeFile(a.st, f.ID)
	if err != nil {
		return err
	}
	return a.cp.NewGenerationLocked(sf, a.cp.ReadOriginalPath(sf), reason)
}

// ReplaceCopy swaps the temporary clone for the preserved copy of the generation.
func (a *storeArchiveWriter) ReplaceCopy(f FileRow, gen int, tmp string) error {
	sf, err := storeFile(a.st, f.ID)
	if err != nil {
		return err
	}
	return a.cp.ReplaceCopyLocked(sf, gen, tmp)
}

// WriteCloneManifest writes the manifest file of a clone settle: a temporary
// file, flushed, renamed into place, then the directory flushed.
func (a *storeArchiveWriter) WriteCloneManifest(_ context.Context, sc SettledCommit) error {
	return writeManifestFile(a.fs, a.st, sc.Session, sc.Manifest)
}

// RemoveCopies reclaims each covered generation in the given order, repeating a
// repeated pair (reclaim is idempotent), and skips a generation whose file has
// no row. The settle.partial-delete fault point fires right after the first
// element, so the later copies stay undeleted.
func (r *copyRemover) RemoveCopies(_ context.Context, covered []FileGen) error {
	if len(covered) == 0 {
		return nil
	}
	ids := make([]int64, len(covered))
	for i, fg := range covered {
		ids[i] = fg.File
	}
	files, err := storeFiles(r.st, ids...)
	if err != nil {
		return err
	}
	for i, fg := range covered {
		f, ok := files[fg.File]
		if !ok {
			continue
		}
		if err := r.cp.ReclaimLocked(f, fg.Gen); err != nil {
			return err
		}
		if i == 0 {
			faults.At("settle.partial-delete")
		}
	}
	return nil
}

// writeManifestFile writes the manifest of a session's archive directory.
func writeManifestFile(fs fsx.FS, st *store.Store, session string, b []byte) error {
	dir := st.SegDir(session)
	if err := fs.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	final := filepath.Join(dir, "manifest.json")
	tmp := final + ".tmp"
	f, err := fs.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = fsx.FullSync(f)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := fs.Rename(tmp, final); err != nil {
		return err
	}
	return fsx.FullSyncDir(fs, dir)
}
