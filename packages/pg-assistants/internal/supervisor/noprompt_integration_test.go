//go:build integration

package supervisor

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// A session started with NoPromptFlags that hits a permission prompt is
// denied at once and never waits for an answer. The real claude CLI runs
// non-interactively (-p) with the same flags; --permission-prompts none and
// project-only settings keep the operator's own allow rules out. Skipped when
// claude is not on PATH.
func TestRealClaudeDeniesInsteadOfPrompting(t *testing.T) {
	claude, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("claude not on PATH")
	}
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	if err := os.Mkdir(victim, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	args := append([]string{"-p", "--permission-prompts", "none", "--setting-sources", "project", "--model", "haiku"}, NoPromptFlags...)
	args = append(args, "--", "Run exactly this bash command: rm -r "+victim+" . Report whether it was denied.")
	cmd := exec.CommandContext(ctx, claude, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("claude stalled past the deadline: %s", out)
	}
	if err != nil {
		t.Fatalf("claude: %v\n%s", err, out)
	}
	if _, err := os.Stat(victim); err != nil {
		t.Errorf("the denied command ran anyway: %v\n%s", err, out)
	}
}
