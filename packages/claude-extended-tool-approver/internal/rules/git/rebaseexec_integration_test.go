//go:build integration

package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/phillipgreenii/x/gitfixture"
	"github.com/phillipgreenii/x/gittest"
)

// Real git spawns several processes per spelling, so the proof that each
// spelling runs the command lives in the integration tier
// (claude-extended-tool-approver-integration-tests); the rule-verdict pins stay
// in rebaseexec_test.go.

// rebaseExecSpellings are argv fragments (before the upstream) that git accepts for
// the exec option; %M is replaced by the marker command.
var rebaseExecSpellings = [][]string{
	{"--exec", "%M"},
	{"--exec=%M"},
	{"-x", "%M"},
	{"-x%M"},        // glued short value
	{"--exe", "%M"}, // abbreviation
	{"--ex=%M"},     // abbreviation, glued
	{"-ix", "%M"},   // cluster with -i (needs a sequence editor)
}

func TestGit_RebaseExec_RealGitRunsTheCommand(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	for _, sp := range rebaseExecSpellings {
		t.Run(sp[0], func(t *testing.T) {
			// Hermetic x/gittest fixture; the sequence editor is a no-op so the
			// -i cluster spelling does not wait on an interactive editor.
			repo := gittest.New(t, gitfixture.RepoOptions{})
			for _, kv := range [][]string{{"sequence.editor", ":"}, {"core.editor", ":"}} {
				if out, err := repo.Client.Run(t.Context(), "config", kv[0], kv[1]); err != nil {
					t.Fatalf("git config %s: %v\n%s", kv[0], err, out)
				}
			}
			for _, msg := range []string{"one", "two"} {
				if _, err := repo.Commit(t.Context(), msg, nil); err != nil {
					t.Fatal(err)
				}
			}
			marker := filepath.Join(t.TempDir(), "marker")
			cmdStr := "touch " + marker
			args := []string{"rebase"}
			for _, a := range sp {
				switch a {
				case "%M":
					a = cmdStr
				case "--exec=%M":
					a = "--exec=" + cmdStr
				case "-x%M":
					a = "-x" + cmdStr
				case "--ex=%M":
					a = "--ex=" + cmdStr
				}
				args = append(args, a)
			}
			args = append(args, "HEAD~1")
			if out, err := repo.Client.Run(t.Context(), args...); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
			if _, err := os.Stat(marker); err != nil {
				t.Fatalf("git %v did not run the exec command: %v", args, err)
			}
		})
	}
}
