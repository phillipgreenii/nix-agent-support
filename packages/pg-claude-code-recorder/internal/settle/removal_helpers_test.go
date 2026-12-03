//go:build integration || crashsweep

package settle

import "time"

// Helpers shared by the slow integration tests and the crashsweep tier.

// removedConversation seeds, settles and removes the Conversation; it returns
// the original bytes and the original file's id.
func (e *env) removedConversation() (string, int64) {
	e.t.Helper()
	e.remove_(true)
	content := e.oldSettled(6, removeAge+time.Hour)
	file := e.fileID()
	if rep := e.remove(sess); len(rep.Removed) != 1 {
		e.t.Fatalf("%+v", rep)
	}
	return content, file
}

// remove_ turns remove.enable on (the helper keeps tests readable).
func (e *env) remove_(on bool) {
	e.t.Helper()
	e.removeOn = on
	_ = e.st.Close()
	e.open()
}
