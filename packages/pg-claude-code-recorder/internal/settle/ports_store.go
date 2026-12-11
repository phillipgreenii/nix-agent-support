package settle

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
)

// NewStoreStageBook returns the StageBook over a store.
func NewStoreStageBook(st *store.Store) StageBook { return &storeBook{st: st, rd: &st.Reader} }

// newCtxStoreStageBook returns the StageBook whose reads run under ctx, so a
// request that reads through it keeps its deadline (the port reads take no ctx).
func newCtxStoreStageBook(ctx context.Context, st *store.Store) StageBook {
	return &storeBook{st: st, rd: st.WithContext(ctx)}
}

// newTxStoreStageBook returns the StageBook whose reads all go through rd, one
// read transaction, so a pass that reads several things keeps one snapshot and
// one lock round trip. Its writes go to st.
func newTxStoreStageBook(st *store.Store, rd *store.Reader) StageBook {
	return &storeBook{st: st, rd: rd}
}

// NewStoreFileDirectory returns the FileDirectory over a store.
func NewStoreFileDirectory(st *store.Store) FileDirectory { return &storeDir{st: st} }

var (
	_ StageBook     = (*storeBook)(nil)
	_ FileDirectory = (*storeDir)(nil)
)

// storeBook reads through rd (the store's pool reader, a ctx-bound reader or a
// read transaction) and writes through st.
type storeBook struct {
	st *store.Store
	rd *store.Reader
}

type storeDir struct{ st *store.Store }

func stageRowOf(r store.StageRow) StageRow {
	return StageRow{Session: r.Session, Stage: r.Stage, Reason: r.Reason, Since: time.Unix(0, r.SinceNS), Detail: r.Detail}
}

func settledRowOf(r store.Settled) SettledRow {
	return SettledRow{Session: r.Session, Seq: r.Seq, At: time.Unix(0, r.AtNS), Method: r.Method, Manifest: r.Manifest}
}

// fileRowOf converts a store file; paths are its current paths.
func fileRowOf(f store.File, paths []string) FileRow {
	return FileRow{ID: f.ID, Source: f.Source, Mode: f.Mode, CurGen: f.CurGen, LastSize: f.LastSize, Link: f.Link, State: f.State, Paths: paths}
}

func fileRowsOf(fs []store.File) []FileRow {
	out := make([]FileRow, len(fs))
	for i, f := range fs {
		out[i] = fileRowOf(f, nil)
	}
	return out
}

func (b *storeBook) Stage(session string) (StageRow, bool, error) {
	r, ok, err := b.rd.Stage(session)
	if err != nil || !ok {
		return StageRow{}, false, err
	}
	return stageRowOf(r), true, nil
}

func (b *storeBook) Stages(stages ...string) ([]StageRow, error) {
	rows, err := b.rd.Stages()
	if err != nil {
		return nil, err
	}
	var out []StageRow
	for _, r := range rows {
		if len(stages) > 0 && !containsString(stages, r.Stage) {
			continue
		}
		out = append(out, stageRowOf(r))
	}
	return out, nil
}

func containsString(xs []string, x string) bool {
	for _, s := range xs {
		if s == x {
			return true
		}
	}
	return false
}

func (b *storeBook) SettledOf(session string) (SettledRow, bool, error) {
	r, ok, err := b.rd.SettledOf(session)
	if err != nil || !ok {
		return SettledRow{}, false, err
	}
	return settledRowOf(r), true, nil
}

func (b *storeBook) AllSettled() (map[string]SettledRow, error) {
	m, err := b.rd.AllSettled()
	if err != nil {
		return nil, err
	}
	out := make(map[string]SettledRow, len(m))
	for k, r := range m {
		out[k] = settledRowOf(r)
	}
	return out, nil
}

func (b *storeBook) CopyOffsets() (map[FileGen]int64, error) {
	m, err := b.rd.CopyOffsets()
	if err != nil {
		return nil, err
	}
	out := make(map[FileGen]int64, len(m))
	for k, off := range m {
		out[FileGen{File: k[0], Gen: int(k[1])}] = off
	}
	return out, nil
}

func (b *storeBook) Generation(file int64, gen int) (GenRow, error) {
	g, err := b.rd.Generation(file, gen)
	if errors.Is(err, store.ErrNotFound) {
		return GenRow{}, ErrNotFound
	}
	if err != nil {
		return GenRow{}, err
	}
	return GenRow{
		File: g.File, Gen: g.Gen, Method: g.Method, Reason: g.Reason, Start: time.Unix(0, g.StartNS),
		CopyOffset: g.CopyOffset, ParseOffset: g.ParseOffset, TailHash: g.TailHash, TailLen: g.TailLen,
	}, nil
}

func (b *storeBook) TornTailOf(file int64, gen int) (TornRow, bool, error) {
	t, ok := b.rd.TornTailOf(file, gen)
	if !ok {
		return TornRow{}, false, nil
	}
	return TornRow{File: t.File, Gen: t.Gen, Off: t.Off, Len: t.Len, At: time.Unix(0, t.AtNS)}, true, nil
}

// ArchivedTo is Reader.ArchivedTo with the read error returned.
func (b *storeBook) ArchivedTo(file int64, gen int) (int64, error) {
	rs, err := b.rd.Ranges(file, gen)
	if err != nil {
		return 0, err
	}
	var n int64
	for _, r := range rs {
		if r.From > n {
			break
		}
		if r.To > n {
			n = r.To
		}
	}
	return n, nil
}

func (b *storeBook) ClearStage(ctx context.Context, session, reason string, at time.Time, d Durability) error {
	return b.commit(ctx, d, &store.Rec{T: store.TStage, At: at.UnixNano(), Session: session, State: "", Reason: reason})
}

func (b *storeBook) CommitHeld(ctx context.Context, session string, since time.Time, reason string, failures []Failure) error {
	val, _ := json.Marshal(failures)
	return b.st.CommitCtx(ctx, &store.Rec{T: store.TStage, At: since.UnixNano(), Session: session, State: StageHeld, Reason: reason, Val: string(val)})
}

func (b *storeBook) CommitExtracting(ctx context.Context, session string, at time.Time, plan []byte) error {
	return b.st.CommitFullCtx(ctx, &store.Rec{T: store.TStage, At: at.UnixNano(), Session: session, State: store.StageExtracting, Val: string(plan)})
}

func (b *storeBook) CommitRemovalPending(ctx context.Context, session string, at time.Time, pending []byte, d Durability) error {
	return b.commit(ctx, d, &store.Rec{T: store.TStage, At: at.UnixNano(), Session: session, State: store.StageRemovalPending, Val: string(pending)})
}

func (b *storeBook) CommitSettled(ctx context.Context, s SettledCommit) error {
	sr := store.SettleRec{Manifest: s.Manifest}
	for _, r := range s.Ranges {
		sr.Ranges = append(sr.Ranges, store.RangeRec{File: r.File, Gen: r.Gen, From: r.From, To: r.To, Seg: r.Seg})
	}
	val, _ := json.Marshal(sr)
	return b.st.CommitFullCtx(ctx, &store.Rec{T: store.TSettle, At: s.At.UnixNano(), Session: s.Session, Method: s.Method, Val: string(val)})
}

func (b *storeBook) CommitRemoved(ctx context.Context, r RemovedCommit) error {
	at := r.At.UnixNano()
	recs := []*store.Rec{{T: store.TStage, At: at, Session: r.Session, State: store.StageRemoved, Reason: "removed", Val: string(r.Plan)}}
	for _, pc := range r.PathCloses {
		recs = append(recs, &store.Rec{T: store.TPathClose, At: at, File: pc.File, Path: pc.Path})
	}
	return b.st.CommitFullCtx(ctx, recs...)
}

func (b *storeBook) CommitTornReset(ctx context.Context, file int64, gen int, at time.Time) error {
	return b.st.CommitCtx(ctx, &store.Rec{T: store.TTorn, At: at.UnixNano(), File: file, Gen: gen, Reset: true})
}

func (b *storeBook) CommitTornFact(ctx context.Context, file int64, gen int, from, to int64, at time.Time) error {
	return b.st.CommitCtx(ctx, &store.Rec{T: store.TTorn, At: at.UnixNano(), File: file, Gen: gen, From: from, To: to})
}

func (b *storeBook) commit(ctx context.Context, d Durability, rec *store.Rec) error {
	if d == Full {
		return b.st.CommitFullCtx(ctx, rec)
	}
	return b.st.CommitCtx(ctx, rec)
}

const (
	filesOfSessionQuery    = `SELECT DISTINCT file_id FROM records WHERE session=?`
	filesOfSessionRefQuery = `SELECT DISTINCT r.file_id FROM records r JOIN sessions s ON s.session_ref=r.session_ref WHERE s.session_id=?`
)

func (d *storeDir) FilesOf(session string) ([]FileRow, error) {
	q := filesOfSessionQuery
	if d.st.SessionRefReady() {
		q = filesOfSessionRefQuery
	}
	rows, err := d.st.Read().QueryContext(context.Background(), q, session)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	fs, err := d.st.FilesByIDs(ids)
	if err != nil {
		return nil, err
	}
	paths, err := d.st.CurrentPathsByIDs(ids)
	if err != nil {
		return nil, err
	}
	out := make([]FileRow, len(fs))
	for i, f := range fs {
		out[i] = fileRowOf(f, paths[f.ID])
	}
	return out, nil
}

func (d *storeDir) SessionsOfFile(file int64) ([]string, error) { return d.st.SessionsOfFile(file) }

func (d *storeDir) AllFiles() ([]FileRow, error) {
	fs, err := d.st.AllFiles()
	if err != nil {
		return nil, err
	}
	if len(fs) == 0 {
		return nil, nil
	}
	ids := make([]int64, len(fs))
	for i, f := range fs {
		ids[i] = f.ID
	}
	paths, err := d.st.CurrentPathsByIDs(ids)
	if err != nil {
		return nil, err
	}
	out := make([]FileRow, len(fs))
	for i, f := range fs {
		out[i] = fileRowOf(f, paths[f.ID])
	}
	return out, nil
}
