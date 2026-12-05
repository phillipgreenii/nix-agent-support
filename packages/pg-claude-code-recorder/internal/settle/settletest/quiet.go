package settletest

import (
	"context"
	"fmt"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/settle"
)

// QuietRecorder is the QuietFacts a test supplies to the shell: it answers with
// canned values and appends one Call per method to Log. It holds no state
// beyond those answers and the log, and it is exempt from the contract suite
// because it has no ledger state.
type QuietRecorder struct {
	Log *EffectLog
	// NewestAt is what Newest returns.
	NewestAt time.Time
	// Size and SizeOK are what OriginalSize returns.
	Size   int64
	SizeOK bool
	// Tail is what TailMatches returns.
	Tail bool
}

var _ settle.QuietFacts = (*QuietRecorder)(nil)

func (q *QuietRecorder) log(method, detail string) {
	q.Log.Append(Call{Port: "QuietFacts", Method: method, Detail: detail})
}

// Newest logs "files=<n>" and returns NewestAt.
func (q *QuietRecorder) Newest(_ context.Context, files []settle.FileRow) time.Time {
	q.log("Newest", fmt.Sprintf("files=%d", len(files)))
	return q.NewestAt
}

// OriginalSize logs "file=<id>" and returns Size and SizeOK.
func (q *QuietRecorder) OriginalSize(f settle.FileRow) (int64, bool) {
	q.log("OriginalSize", fmt.Sprintf("file=%d", f.ID))
	return q.Size, q.SizeOK
}

// TailMatches logs "file=<id> offset=<n>" and returns Tail.
func (q *QuietRecorder) TailMatches(f settle.FileRow, copyOffset int64) bool {
	q.log("TailMatches", fmt.Sprintf("file=%d offset=%d", f.ID, copyOffset))
	return q.Tail
}
