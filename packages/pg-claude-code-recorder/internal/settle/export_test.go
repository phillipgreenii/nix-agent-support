package settle

import "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"

// ChangedSinceSettleFrom exposes changedSinceSettleFrom to the external
// settle_test package, which cannot build the unexported conversation type: the
// files are those of the session's conversation. It asks b alone, so a test
// needs no Settler and no store.
func ChangedSinceSettleFrom(b StageBook, session string, files []store.File) bool {
	return changedSinceSettleFrom(b, &conv{session: session, files: files})
}
