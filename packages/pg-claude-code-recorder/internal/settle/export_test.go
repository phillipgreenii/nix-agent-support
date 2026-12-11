package settle

import "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"

// ChangedSinceSettle exposes changedSinceSettle to the external settle_test
// package, which cannot build the unexported conversation type: the files are
// those of the session's conversation.
func (s *Settler) ChangedSinceSettle(session string, files []store.File) bool {
	return s.changedSinceSettle(&conv{session: session, files: files})
}

// ChangedSinceSettleFrom exposes changedSinceSettleFrom the same way: it asks b
// alone, so a test needs no Settler and no store.
func ChangedSinceSettleFrom(b StageBook, session string, files []store.File) bool {
	return changedSinceSettleFrom(b, &conv{session: session, files: files})
}
