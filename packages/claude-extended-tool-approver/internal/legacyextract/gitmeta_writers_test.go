package legacyextract

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"
)

// TestGitMetaWritersRejectInsideARepository replays, against the real engine
// and a materialised repository, the writes into .git that truncate, ln and
// install make (truncate a ref, symlink or install a hook script). Each
// agrees with the legacy reject; the remote-config verbs reject too.
func TestGitMetaWritersRejectInsideARepository(t *testing.T) {
	cmds := []string{
		"truncate -s 0 .git/refs/heads/main",
		"ln -sf /tmp/evil .git/hooks/pre-commit -S .bak",
		"install /tmp/evil .git/hooks/pre-commit -m 755",
		"install /tmp/evil .git/hooks/pre-commit -o root",
		"install -t .git/hooks /tmp/evil",
		"git remote remove origin",
		"git remote rm origin",
		"git remote rename origin upstream",
		"git remote -v set-head origin main",
		"git remote set-branches origin main",
		"git remote add -f upstream https://example.invalid/x.git",
	}
	var rows []goldencorpus.Row
	for _, c := range cmds {
		rows = append(rows, goldencorpus.Row{
			Case:            "t",
			ToolInput:       goldencorpus.ToolInputFixture{ToolName: "Bash", ToolInput: map[string]any{"command": c}},
			CWDPathState:    goldencorpus.PathStateFixture{CWD: "/repo", GitRepo: true},
			Mode:            goldencorpus.ModeDefault,
			ExpectedVerdict: goldencorpus.Reject,
		})
	}
	res, err := CompareAgainstNewEngine(rows)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range res.Disagreements {
		t.Errorf("%q: engine %s, want reject (%s)", d.Command, d.NewVerdict, d.NewReason)
	}
	if res.Agreed != len(cmds) {
		t.Errorf("agreed %d of %d", res.Agreed, len(cmds))
	}
}
