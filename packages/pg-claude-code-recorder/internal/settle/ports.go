package settle

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is what a port read returns for a row that does not exist. It is
// settle's own sentinel: an adapter maps the store's not-found error to it.
var ErrNotFound = errors.New("settle: not found")

// SettleMode is how a settle writes its archive.
type SettleMode string

// The two settle modes.
const (
	Bytes SettleMode = "bytes"
	Clone SettleMode = "clone"
)

// Durability is how a stage write is flushed: a journal append, or a full flush.
type Durability int

// The two durability classes of a stage write.
const (
	Journal Durability = iota
	Full
)

// StageBook is the stage and settle ledger: what stage a session is in and what
// was settled. Ports return plain values, never a read-transaction closure, a
// row iterator or a store handle.
type StageBook interface {
	// Reads. A read takes no ctx, as the store's Reader reads take none today.

	// Stage returns the stage row of a session; ok is false when there is none.
	Stage(session string) (StageRow, bool, error)
	// Stages returns the stage rows, ordered by session; with arguments, only
	// the rows whose stage is one of them.
	Stages(stages ...string) ([]StageRow, error)
	SettledOf(session string) (SettledRow, bool, error)
	AllSettled() (map[string]SettledRow, error)
	CopyOffsets() (map[FileGen]int64, error)
	// Generation returns ErrNotFound when the generation is absent.
	Generation(file int64, gen int) (GenRow, error)
	TornTailOf(file int64, gen int) (TornRow, bool, error)
	// ArchivedTo is the end of the archived prefix of one generation, 0 when none.
	ArchivedTo(file int64, gen int) (int64, error)

	// Intent-level writes. Every write takes the request ctx. The durability
	// class is fixed per method as the call sites fix it today; only ClearStage
	// and CommitRemovalPending take one.

	// ClearStage is idempotent: clearing a session with no row is a no-op. The
	// reason is not persisted (the row is deleted).
	ClearStage(ctx context.Context, session, reason string, at time.Time, d Durability) error
	CommitHeld(ctx context.Context, session string, since time.Time, reason string, failures []Failure) error // journal
	CommitExtracting(ctx context.Context, session string, at time.Time, plan []byte) error                    // full
	CommitRemovalPending(ctx context.Context, session string, at time.Time, pending []byte, d Durability) error
	CommitSettled(ctx context.Context, s SettledCommit) error                                    // full flush: manifest, ranges, method
	CommitRemoved(ctx context.Context, r RemovedCommit) error                                    // full flush: the removed stage plus the path closes
	CommitTornReset(ctx context.Context, file int64, gen int, at time.Time) error                // journal
	CommitTornFact(ctx context.Context, file int64, gen int, from, to int64, at time.Time) error // journal
}

// FileDirectory answers "what files does this session have, where, in which mode".
type FileDirectory interface {
	// FilesOf returns the files a session's records name, ordered by file id.
	FilesOf(session string) ([]FileRow, error)
	// SessionsOfFile returns every session a file is placed in; an unknown id
	// returns an empty list, not an error.
	SessionsOfFile(file int64) ([]string, error)
	// AllFiles returns every recorded file with its current paths
	// (FileRow.Paths), ordered by file id; its caller is the Tick group build.
	AllFiles() ([]FileRow, error)
}

// QuietFacts are the facts about quietness, each read on demand.
type QuietFacts interface {
	// Newest is the original's mtime, else the last time the recorder saw the
	// file change.
	Newest(ctx context.Context, files []FileRow) time.Time
	OriginalSize(f FileRow) (int64, bool)
	TailMatches(f FileRow, copyOffset int64) bool
}

// ArchiveWriter is the archive half of the effect port: file-system side
// effects only. The shell owns Copier.WithLock; adapters never take it.
type ArchiveWriter interface {
	// WriteArchive writes and verifies the archive segment (byte mode) or the
	// temporary clone (clone mode) and returns what the commit needs. It does
	// not commit and does not delete.
	WriteArchive(ctx context.Context, c ConvFiles, mode SettleMode) (SettledCommit, error)
	NewGeneration(f FileRow, reason string) error
	// ReplaceCopy swaps the temporary clone for the preserved copy of the
	// generation, clone mode only.
	ReplaceCopy(f FileRow, gen int, tmp string) error
	// WriteCloneManifest writes the manifest file of a clone settle (Session and
	// Manifest of the SettledCommit WriteArchive returned), after every
	// ReplaceCopy and before CommitSettled. Clone mode only.
	WriteCloneManifest(ctx context.Context, sc SettledCommit) error
}

// CopyRemover is the removal half of the effect port.
type CopyRemover interface {
	// RemoveCopies reclaims, in the given order and idempotently, the copy of
	// each covered generation whose committed bytes are all archived.
	RemoveCopies(ctx context.Context, covered []FileGen) error
}

// FileGen is the key of a generation.
type FileGen struct {
	File int64
	Gen  int
}

// FileRow is a recorded file, from the store's file row.
type FileRow struct {
	ID       int64
	Source   string
	Mode     string // "append", "snapshot" or "link"
	CurGen   int    // generation of an append file, latest version of a snapshot file
	LastSize int64
	Link     string
	State    string   // "ok", "copy_mismatch" or "deleted"
	Paths    []string // current paths
}

// StageRow is a persisted stage.
type StageRow struct {
	Session string
	Stage   string // "settled", "held", "extracting", "removal_pending" or "removed"
	Reason  string
	Since   time.Time
	Detail  string // the failures' JSON for a held row, the plan or pending bytes for the others
}

// SettledRow is a settle record.
type SettledRow struct {
	Session  string
	Seq      int
	At       time.Time
	Method   string // "bytes" or "clone"
	Manifest []byte
}

// GenRow is a generation of a file's copy.
type GenRow struct {
	File        int64
	Gen         int
	Method      string
	Reason      string
	Start       time.Time
	CopyOffset  int64
	ParseOffset int64
	TailHash    uint64
	TailLen     int
}

// TornRow is a torn-tail fact.
type TornRow struct {
	File, Off, Len int64
	Gen            int
	At             time.Time
}

// ConvFiles is a session's files and their paths relative to the Claude directory.
type ConvFiles struct {
	Session string
	Files   []FileRow
	Rel     map[int64]string // file id to relative path

	// hm memoizes the copy hashes of this settle and now is its time; both are
	// set by the shell for the real adapter, which shares the check's hashes and
	// stamps the commit with the pass's time. A fake ignores them.
	hm  map[hashKey]uint64
	now time.Time
}

// RangeRec is one archived byte range of one generation.
type RangeRec struct {
	File int64
	Gen  int
	From int64
	To   int64
	Seg  string
}

// SettledCommit is what CommitSettled writes and WriteArchive returns.
type SettledCommit struct {
	Session  string
	At       time.Time
	Method   string     // "bytes" or "clone"
	Manifest []byte     // the marshalled manifest
	Ranges   []RangeRec // archived ranges; empty in clone mode
	// Clones is the temporary clone path per generation in clone mode, the
	// input of ReplaceCopy; never persisted.
	Clones map[FileGen]string
	// Discarded is set by the real WriteArchive in clone mode at each of its
	// three no-error discard exits: the shell then returns (false, nil) and
	// calls no port after WriteArchive. Never persisted.
	Discarded bool
	// clonePriv is the private-size figures the real adapter measured for the
	// clones; WriteCloneManifest reports them after the replacements, as the
	// settle always has. Unexported, so a fake never sets it.
	clonePriv []clonePriv
}

// clonePriv is the private size of one preserved copy and of its clone.
type clonePriv struct {
	file                  int64
	privBefore, privAfter int64
}

// RemovedCommit is what CommitRemoved writes: one atomic full flush.
type RemovedCommit struct {
	Session    string
	At         time.Time
	Plan       []byte      // the removal plan JSON, the value of the "removed" stage row
	PathCloses []PathClose // one per current path of each removed file
}

// PathClose closes one path of one file.
type PathClose struct {
	File int64
	Path string
}
