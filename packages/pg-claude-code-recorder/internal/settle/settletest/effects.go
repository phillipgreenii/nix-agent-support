package settletest

import (
	"context"
	"fmt"
	"strings"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle"
)

// ArchiveRecorder is the ArchiveWriter a test supplies to the shell: it answers
// with canned values and appends one Call per method to Log. It holds no state
// beyond those answers and the log, and it never fires a fault point.
type ArchiveRecorder struct {
	Log *EffectLog
	// Commit is what WriteArchive returns (never Discarded).
	Commit settle.SettledCommit
	// Err is what every method returns.
	Err error
}

var _ settle.ArchiveWriter = (*ArchiveRecorder)(nil)

func (a *ArchiveRecorder) log(method, session, detail string) {
	a.Log.Append(Call{Port: "ArchiveWriter", Method: method, Session: session, Detail: detail})
}

// WriteArchive logs "mode=<mode> files=<n>" and returns Commit.
func (a *ArchiveRecorder) WriteArchive(_ context.Context, c settle.ConvFiles, mode settle.SettleMode) (settle.SettledCommit, error) {
	a.log("WriteArchive", c.Session, fmt.Sprintf("mode=%s files=%d", mode, len(c.Files)))
	return a.Commit, a.Err
}

// NewGeneration logs "file=<id> reason=<reason>".
func (a *ArchiveRecorder) NewGeneration(f settle.FileRow, reason string) error {
	a.log("NewGeneration", "", fmt.Sprintf("file=%d reason=%s", f.ID, reason))
	return a.Err
}

// ReplaceCopy logs "file=<id> gen=<n> tmp=<tmp>".
func (a *ArchiveRecorder) ReplaceCopy(f settle.FileRow, gen int, tmp string) error {
	a.log("ReplaceCopy", "", fmt.Sprintf("file=%d gen=%d tmp=%s", f.ID, gen, tmp))
	return a.Err
}

// WriteCloneManifest logs "manifest_bytes=<n>" under the commit's session.
func (a *ArchiveRecorder) WriteCloneManifest(_ context.Context, sc settle.SettledCommit) error {
	a.log("WriteCloneManifest", sc.Session, fmt.Sprintf("manifest_bytes=%d", len(sc.Manifest)))
	return a.Err
}

// RemoverRecorder is the CopyRemover a test supplies to the shell. It logs one
// Call and never fires the settle.partial-delete fault point.
type RemoverRecorder struct {
	Log *EffectLog
	Err error
}

var _ settle.CopyRemover = (*RemoverRecorder)(nil)

// RemoveCopies logs "covered=<file>:<gen>,..." in call order.
func (r *RemoverRecorder) RemoveCopies(_ context.Context, covered []settle.FileGen) error {
	parts := make([]string, len(covered))
	for i, fg := range covered {
		parts[i] = fmt.Sprintf("%d:%d", fg.File, fg.Gen)
	}
	r.Log.Append(Call{Port: "CopyRemover", Method: "RemoveCopies", Detail: "covered=" + strings.Join(parts, ",")})
	return r.Err
}
