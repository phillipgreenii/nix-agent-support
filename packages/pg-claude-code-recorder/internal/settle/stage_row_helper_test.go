package settle

import "time"

// heldStageRow builds the stage row the decideStage table test hands in. The
// row type is named here only, so a retype of stageFacts.Row edits this helper.
func heldStageRow(session, stage, reason string, since time.Time) StageRow {
	return StageRow{Session: session, Stage: stage, Reason: reason, Since: since}
}
