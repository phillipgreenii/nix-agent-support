package settle

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/clock"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/copier"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/faults"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/fsx"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/obs"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
)

// The real effect-port adapters are the *Locked copier operations: the shell
// owns Copier.WithLock, so an adapter never takes the copier lock or the run
// lock.

// NewStoreCopyRemover returns the CopyRemover over the copier and the store.
func NewStoreCopyRemover(st *store.Store, cp *copier.Copier) CopyRemover {
	return &copyRemover{st: st, cp: cp}
}

// ArchiveDeps are the collaborators of the real ArchiveWriter beyond the store
// and the copier. Zero values mean a default: no parser source is parsed, the
// obs is a discarding one, no hook runs, the clock is real and free space is
// unknown.
type ArchiveDeps struct {
	Parser Parser
	Obs    *obs.Obs
	Hooks  Hooks
	Clock  clock.Clock
	Free   FreeSpace
}

// storeArchiveWriter is the real ArchiveWriter adapter.
type storeArchiveWriter struct {
	st *store.Store
	cp *copier.Copier
	fs fsx.FS
	d  ArchiveDeps
}

var _ ArchiveWriter = (*storeArchiveWriter)(nil)

// NewStoreArchiveWriter returns the real ArchiveWriter adapter over the copier
// and the store.
func NewStoreArchiveWriter(st *store.Store, cp *copier.Copier, d ArchiveDeps) *storeArchiveWriter {
	if d.Obs == nil {
		d.Obs = obs.New(nil)
	}
	if d.Clock == nil {
		d.Clock = clock.Real{}
	}
	return &storeArchiveWriter{st: st, cp: cp, fs: st.FS(), d: d}
}

// freeBytesStr is the free bytes of the state directory as a decimal string, ""
// when it cannot be read; it feeds the "had" figure of a no-space event.
func (a *storeArchiveWriter) freeBytesStr() string {
	if a.d.Free == nil {
		return ""
	}
	free, err := a.d.Free.Free(a.st.Dir())
	if err != nil {
		return ""
	}
	return strconv.FormatInt(free, 10)
}

// WriteArchive writes the archive segment (byte mode) or the verified temporary
// clones (clone mode) and returns what the commit needs. It neither commits nor
// deletes, and takes no lock.
func (a *storeArchiveWriter) WriteArchive(ctx context.Context, c ConvFiles, mode SettleMode) (SettledCommit, error) {
	now := c.now
	if now.IsZero() {
		now = a.d.Clock.Now()
	}
	if mode == Clone {
		return a.writeClone(ctx, c, now)
	}
	return a.writeBytes(ctx, c, now)
}

// registryVersions returns the registry file versions whose records name the
// session.
func (a *storeArchiveWriter) registryVersions(ctx context.Context, session string) ([]store.ManifestRegistry, error) {
	return registryVersionsOf(ctx, a.st, session)
}

// registryVersionsOf is registryVersions over a store.
func registryVersionsOf(ctx context.Context, st *store.Store, session string) ([]store.ManifestRegistry, error) {
	rows, err := st.Read().QueryContext(ctx, pick(st.SessionRefReady(), registryVersionsQuery, registryVersionsQueryRef), session)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []store.ManifestRegistry
	for rows.Next() {
		var x store.ManifestRegistry
		if err := rows.Scan(&x.File, &x.Version, &x.Size); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (a *storeArchiveWriter) manifest(ctx context.Context, c ConvFiles, method string, now time.Time) (store.Manifest, error) {
	m := store.Manifest{Session: c.Session, SettledAt: now.UnixNano(), Method: method}
	if rv, err := a.registryVersions(ctx, c.Session); err == nil {
		m.Registry = rv
	}
	ids := map[string]bool{}
	files := append([]FileRow(nil), c.Files...)
	sort.Slice(files, func(i, j int) bool { return c.Rel[files[i].ID] < c.Rel[files[j].ID] })
	for _, f := range files {
		mf := store.ManifestFile{Path: c.Rel[f.ID], File: f.ID, Mode: f.Mode, Gen: f.CurGen}
		if a.d.Parser != nil && a.d.Parser.HasSource(f.Source) {
			mf.Parsed, mf.ParsedBy = true, f.Source
		}
		if sess, err := a.st.SessionsOfFile(f.ID); err == nil {
			mf.SessionIDs = sess
			for _, x := range sess {
				ids[x] = true
			}
		}
		switch f.Mode {
		case "snapshot":
			sns, err := a.st.Snapshots(f.ID)
			if err != nil {
				return m, err
			}
			for _, sn := range sns {
				mf.Generations = append(mf.Generations, store.ManifestGen{Gen: sn.Version, Size: sn.Size})
			}
			if sn, err := a.st.LatestSnapshot(f.ID); err == nil {
				mf.Size, mf.Gen = sn.Size, sn.Version
				mf.Hash = strconv.FormatUint(sn.Hash, 16)
			}
			ls := f.LastSize
			mf.LastSize = &ls
		default:
			gens, err := a.st.Generations(f.ID)
			if err != nil {
				return m, err
			}
			for _, g := range gens {
				mf.Generations = append(mf.Generations, store.ManifestGen{Gen: g.Gen, Size: g.CopyOffset})
				if g.Gen == f.CurGen {
					mf.Size = g.CopyOffset
					h, openErr, herr := hashCopyVia(a.st, a.d.Hooks.OnHash, c.hm, f.ID, g.Gen, g.CopyOffset)
					if openErr != nil {
						if g.CopyOffset == 0 {
							continue
						}
						return m, openErr
					}
					if herr != nil {
						return m, herr
					}
					mf.Hash = strconv.FormatUint(h, 16)
				}
			}
		}
		m.Files = append(m.Files, mf)
	}
	for k := range ids {
		m.SessionID = append(m.SessionID, k)
	}
	sort.Strings(m.SessionID)
	return m, nil
}

// writeBytes compresses the Conversation's copies into a new archive segment.
// The ArchivedTo reads of the byte archive code stay here.
func (a *storeArchiveWriter) writeBytes(ctx context.Context, c ConvFiles, now time.Time) (SettledCommit, error) {
	var zero SettledCommit
	m, err := a.manifest(ctx, c, "bytes", now)
	if err != nil {
		return zero, err
	}
	mb, err := json.Marshal(m)
	if err != nil {
		return zero, err
	}
	prev, _, err := a.st.SettledOf(c.Session)
	if err != nil {
		return zero, err
	}
	seg := store.SegName(prev.Seq + 1)
	var items []store.SegItem
	var ranges []store.RangeRec
	var closers []*store.Pointer
	defer func() {
		for _, p := range closers {
			_ = p.Close()
		}
	}()
	add := func(file int64, gen int, size int64) error {
		from := a.st.ArchivedTo(file, gen)
		if size <= from {
			return nil
		}
		p, err := a.st.OpenPointer(file, gen)
		if err != nil {
			return err
		}
		closers = append(closers, p)
		items = append(items, store.SegItem{File: file, Gen: gen, From: from, To: size, Src: p})
		ranges = append(ranges, store.RangeRec{File: file, Gen: gen, From: from, To: size, Seg: seg})
		return nil
	}
	for _, f := range c.Files {
		if f.Mode == "snapshot" {
			sns, err := a.st.Snapshots(f.ID)
			if err != nil {
				return zero, err
			}
			for _, sn := range sns {
				if err := add(f.ID, sn.Version, sn.Size); err != nil {
					return zero, err
				}
			}
			continue
		}
		gens, err := a.st.Generations(f.ID)
		if err != nil {
			return zero, err
		}
		for _, g := range gens {
			if err := add(f.ID, g.Gen, g.CopyOffset); err != nil {
				return zero, err
			}
		}
	}
	// Registry versions are keyed by session and go into that session's archive;
	// their stored bytes stay where they are (the registry file is no one's).
	for _, rv := range m.Registry {
		if err := add(rv.File, rv.Version, rv.Size); err != nil {
			return zero, err
		}
	}
	if err := writeManifestFile(a.fs, a.st, c.Session, mb); err != nil {
		return zero, err
	}
	if len(items) > 0 {
		res, err := store.WriteSegmentFile(a.fs, a.st.SegDir(c.Session), seg, mb, items)
		if err != nil {
			a.d.Obs.NoteNoSpace(obs.OpArchive, err, "", a.freeBytesStr())
			return zero, err
		}
		a.d.Obs.Event(obs.EvArchiveWritten, "session", c.Session, "segment", seg, "bytes", strconv.FormatInt(res.Size, 10), "ranges", strconv.Itoa(len(ranges)))
	}
	sc := SettledCommit{Session: c.Session, At: now, Method: "bytes", Manifest: mb}
	for _, r := range ranges {
		sc.Ranges = append(sc.Ranges, RangeRec{File: r.File, Gen: r.Gen, From: r.From, To: r.To, Seg: r.Seg})
	}
	return sc, nil
}

// writeClone re-clones each append file from its Claude original, re-hashes the
// clone and builds the manifest. A write that lands between the check and the
// clone discards the clones and returns a Discarded commit with no error.
func (a *storeArchiveWriter) writeClone(ctx context.Context, c ConvFiles, now time.Time) (SettledCommit, error) {
	var zero SettledCommit
	type cl struct {
		file int64
		gen  int
		tmp  string
		// privBefore and privAfter are the private sizes of the preserved copy and
		// of its clone; known is false when the platform cannot report them.
		privBefore, privAfter int64
		known                 bool
	}
	var clones []cl
	discard := func(why string, file int64) SettledCommit {
		for _, x := range clones {
			_ = a.fs.Remove(x.tmp)
		}
		a.d.Obs.Event(obs.EvSettleDiscarded, "session", c.Session, "file", strconv.FormatInt(file, 10), "reason", why)
		return SettledCommit{Discarded: true}
	}
	policy := a.cp.ClonePolicy()
	for _, f := range c.Files {
		if f.Mode != "append" || f.CurGen == 0 {
			continue
		}
		sf, err := storeFile(a.st, f.ID)
		if err != nil {
			return zero, err
		}
		orig := a.cp.ReadOriginalPath(sf)
		if orig == "" {
			continue
		}
		g, err := a.st.Generation(f.ID, f.CurGen)
		if err != nil {
			return zero, err
		}
		if g.CopyOffset == 0 {
			continue
		}
		if h := a.d.Hooks.BeforeClone; h != nil {
			h(f.ID)
		}
		want, openErr, herr := hashCopyVia(a.st, a.d.Hooks.OnHash, c.hm, f.ID, g.Gen, g.CopyOffset)
		if openErr != nil {
			return zero, openErr
		}
		if herr != nil {
			return zero, herr
		}
		tmp := a.st.CopyPath(f.ID, g.Gen) + ".tmp"
		_ = a.fs.Remove(tmp)
		if err := policy.Clone(orig, tmp); err != nil {
			return discard("clone failed: "+err.Error(), f.ID), nil
		}
		x := cl{file: f.ID, gen: g.Gen, tmp: tmp}
		if b, berr := policy.PrivateSize(a.st.CopyPath(f.ID, g.Gen)); berr == nil {
			if pa, aerr := policy.PrivateSize(tmp); aerr == nil {
				x.privBefore, x.privAfter, x.known = b, pa, true
			}
		}
		clones = append(clones, x)
		fi, err := os.Stat(tmp)
		if err != nil {
			return zero, err
		}
		if fi.Size() != g.CopyOffset {
			return discard(fmt.Sprintf("clone is %d bytes, committed offset %d", fi.Size(), g.CopyOffset), f.ID), nil
		}
		got, _, herr := hashOriginalVia(a.d.Hooks.OnHash, tmp)
		if herr != nil {
			return zero, herr
		}
		if got != want {
			return discard("clone differs from the preserved copy", f.ID), nil
		}
		tf, err := a.fs.OpenFile(tmp, os.O_RDWR, 0)
		if err != nil {
			return zero, err
		}
		err = fsx.FullSync(tf)
		_ = tf.Close()
		if err != nil {
			return zero, err
		}
		fsx.Mark(a.fs, "readback")
		faults.At("settle.after-temp")
	}
	if len(clones) > 0 {
		if err := fsx.FullSyncDir(a.fs, filepath.Dir(clones[0].tmp)); err != nil {
			return zero, err
		}
	}
	m, err := a.manifest(ctx, c, "clone", now)
	if err != nil {
		return zero, err
	}
	mb, err := json.Marshal(m)
	if err != nil {
		return zero, err
	}
	sc := SettledCommit{Session: c.Session, At: now, Method: "clone", Manifest: mb, Clones: map[FileGen]string{}}
	for _, x := range clones {
		sc.Clones[FileGen{File: x.file, Gen: x.gen}] = x.tmp
		if x.known {
			sc.clonePriv = append(sc.clonePriv, clonePriv{file: x.file, privBefore: x.privBefore, privAfter: x.privAfter})
		}
	}
	return sc, nil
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

// WriteCloneManifest reports the clones' private sizes, then writes the
// manifest file of a clone settle: a temporary file, flushed, renamed into
// place, then the directory flushed.
func (a *storeArchiveWriter) WriteCloneManifest(_ context.Context, sc SettledCommit) error {
	for _, p := range sc.clonePriv {
		a.d.Obs.Reg.Add(obs.MSettleCloneBefore, nil, float64(p.privBefore))
		a.d.Obs.Reg.Add(obs.MSettleCloneAfter, nil, float64(p.privAfter))
		a.d.Obs.Event(obs.EvSettleClonePriv, "session", sc.Session, "file", strconv.FormatInt(p.file, 10),
			"before_bytes", strconv.FormatInt(p.privBefore, 10), "after_bytes", strconv.FormatInt(p.privAfter, 10))
	}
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
