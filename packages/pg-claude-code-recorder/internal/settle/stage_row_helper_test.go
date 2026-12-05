package settle

import (
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/store"
)

// heldStageRow builds the stage row the decideStage table test hands in. The
// row type is named here only, so a retype of stageFacts.Row edits this helper.
func heldStageRow(session, stage, reason string, since time.Time) store.StageRow {
	return store.StageRow{Session: session, Stage: stage, Reason: reason, SinceNS: since.UnixNano()}
}
