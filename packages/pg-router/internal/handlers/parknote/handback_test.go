package parknote

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// hbGit runs real git in dir; the Handback head and patch-id reads are git's
// own semantics, so they are tested against a throwaway repository (a fake
// would prove nothing about them).
func hbGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "git", append([]string{
		"-C", dir,
		"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false",
	}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func hbCommit(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	hbGit(t, dir, "add", name)
	hbGit(t, dir, "commit", "-m", "add "+name)
}

func TestHandbackReadsHeadAndUnpushedPatchIDs(t *testing.T) {
	repo := t.TempDir()
	hbGit(t, repo, "init", "-b", "main")
	hbCommit(t, repo, "a", "a\n")
	// A remote-tracking ref at main: commits beyond it are unpushed.
	hbGit(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	wt := filepath.Join(t.TempDir(), "wt")
	hbGit(t, repo, "worktree", "add", "-b", "drain/zr-1", wt)
	in := Input{Bead: "zr-1", Dirs: []string{repo}}

	st0 := Handback(context.Background(), in)
	if want := hbGit(t, wt, "rev-parse", "HEAD"); st0.Head != want {
		t.Fatalf("Head = %q, want %q", st0.Head, want)
	}
	if len(st0.Unpushed) != 0 {
		t.Fatalf("no commits beyond origin yet, got %v", st0.Unpushed)
	}

	hbCommit(t, wt, "b", "b\n")
	st1 := Handback(context.Background(), in)
	if st1.Head == st0.Head {
		t.Fatalf("a new commit must move Head, still %q", st1.Head)
	}
	if st1.Head != hbGit(t, wt, "rev-parse", "HEAD") {
		t.Fatalf("Head = %q, want the worktree HEAD", st1.Head)
	}
	if len(st1.Unpushed) != 1 || !strings.HasPrefix(st1.Unpushed[0], "patch-id ") ||
		strings.HasSuffix(st1.Unpushed[0], "unknown") || strings.Contains(st1.Unpushed[0], st1.Head) {
		t.Fatalf("Unpushed = %v, want one commit named by patch-id", st1.Unpushed)
	}
	// The patch id is stable across a rebase; the commit id is not.
	id1 := strings.Fields(st1.Unpushed[0])[1]
	hbCommit(t, repo, "c", "c\n")
	hbGit(t, repo, "update-ref", "refs/remotes/origin/main", "main")
	hbGit(t, wt, "rebase", "main")
	st2 := Handback(context.Background(), in)
	if st2.Head == st1.Head {
		t.Fatal("a rebase rewrites the head")
	}
	if len(st2.Unpushed) != 1 || strings.Fields(st2.Unpushed[0])[1] != id1 {
		t.Fatalf("patch id changed across a rebase: %v vs %s", st2.Unpushed, id1)
	}
}

func TestHandbackWithNoWorkBranchIsNoWork(t *testing.T) {
	repo := t.TempDir()
	hbGit(t, repo, "init", "-b", "main")
	hbCommit(t, repo, "a", "a\n")
	st := Handback(context.Background(), Input{Bead: "zr-9", Dirs: []string{repo}})
	if st.Head != NoWork || len(st.Unpushed) != 0 {
		t.Fatalf("got %+v, want NoWork", st)
	}
}

func TestHandbackBranchWithoutWorktree(t *testing.T) {
	repo := t.TempDir()
	hbGit(t, repo, "init", "-b", "main")
	hbCommit(t, repo, "a", "a\n")
	hbGit(t, repo, "branch", "drain/zr-2")
	st := Handback(context.Background(), Input{Bead: "zr-2", Dirs: []string{repo}})
	if want := hbGit(t, repo, "rev-parse", "refs/heads/drain/zr-2"); st.Head != want {
		t.Fatalf("Head = %q, want %q", st.Head, want)
	}
}
