package drain

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/pb/internal/run"
	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/cmdruntest"
)

// reasonRunner answers `bd` with a cmdruntest.Fake (no catch-all rule: an
// unexpected bd call fails the test) and runs git and wtdone for real, so the
// worktree outcomes are the real tools' behavior.
func reasonRunner(t *testing.T, bdResult cmdrun.Result) (run.Runner, *cmdruntest.Fake) {
	t.Helper()
	if _, err := exec.LookPath("wtdone"); err != nil {
		t.Skip("wtdone not on PATH; the pb-go-tests nix check provides it")
	}
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("bd")).Return(bdResult)
	bdRun := f.Runner()
	return run.FromCmdrun(func(ctx context.Context, c cmdrun.Call) cmdrun.Result {
		if c.Name == "bd" {
			return bdRun(ctx, c)
		}
		return cmdrun.Exec(ctx, c)
	}), f
}

func reasonReclaim(t *testing.T, r run.Runner, repo, bead, reason string, commentOnly bool) (ReclaimResult, error) {
	t.Helper()
	return Reclaim(context.Background(), r, ReclaimParams{
		RepoPath: repo, BeadID: bead, Actor: "example-drain", Reason: reason, CommentOnly: commentOnly,
	})
}

// bdComments returns the text of every `bd ... comment` call, asserting each
// carried -C <repo>.
func bdComments(t *testing.T, f *cmdruntest.Fake, repo string) []string {
	t.Helper()
	var out []string
	for _, c := range f.Calls() {
		if len(c.Args) < 5 || c.Args[0] != "-C" || c.Args[1] != repo || c.Args[2] != "comment" {
			t.Fatalf("bd call lacks -C %s or is not a comment: %q", repo, c.Args)
		}
		out = append(out, c.Args[4])
	}
	return out
}

func TestReclaimReason_removedWritesExactlyOneCommentWithTheReason(t *testing.T) {
	repo, wt, _ := reclaimFixture(t, "example-q1")
	r, f := reasonRunner(t, cmdruntest.Out(""))
	res, err := reasonReclaim(t, r, repo, "example-q1", "halt", false)
	if err != nil || res.Outcome != OutcomeRemoved || res.Ahead != 0 || res.Tree != TreeClean {
		t.Fatalf("res = %+v err = %v", res, err)
	}
	if exists(wt) {
		t.Error("worktree not removed")
	}
	cs := bdComments(t, f, repo)
	if len(cs) != 1 {
		t.Fatalf("comments = %d, want exactly 1: %q", len(cs), cs)
	}
	for _, want := range []string{"released by example-drain: drain halted", "holds 0 commits ahead of main", "tree clean", "worktree " + wt, "clean-up pass"} {
		if !strings.Contains(cs[0], want) {
			t.Errorf("comment %q lacks %q", cs[0], want)
		}
	}
}

func TestReclaimReason_keptDirtyCountsCommitsAndComments(t *testing.T) {
	repo, wt, _ := reclaimFixture(t, "example-q2")
	gitTest(t, repo, "-C", wt, "config", "user.name", "t")
	gitTest(t, repo, "-C", wt, "config", "user.email", "t@example.invalid")
	if err := os.WriteFile(filepath.Join(wt, "a.txt"), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitTest(t, repo, "-C", wt, "add", "-A")
	gitTest(t, repo, "-C", wt, "commit", "-m", "one")
	if err := os.WriteFile(filepath.Join(wt, "b.txt"), []byte("2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, f := reasonRunner(t, cmdruntest.Out(""))
	res, err := reasonReclaim(t, r, repo, "example-q2", "pinned", false)
	if err != nil || res.Outcome != OutcomeKeptDirty || res.Ahead != 1 || res.Tree != TreeDirty {
		t.Fatalf("res = %+v err = %v (dirty must still report the commit count)", res, err)
	}
	cs := bdComments(t, f, repo)
	if len(cs) != 1 || !strings.Contains(cs[0], "holds 1 commits ahead of main; tree dirty; worktree "+wt) {
		t.Fatalf("comments = %q", cs)
	}
	if !exists(wt) {
		t.Error("dirty worktree removed")
	}
}

func TestReclaimReason_keptCommitsAndNone(t *testing.T) {
	repo, wt, _ := reclaimFixture(t, "example-q3")
	gitTest(t, repo, "-C", wt, "config", "user.name", "t")
	gitTest(t, repo, "-C", wt, "config", "user.email", "t@example.invalid")
	if err := os.WriteFile(filepath.Join(wt, "a.txt"), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitTest(t, repo, "-C", wt, "add", "-A")
	gitTest(t, repo, "-C", wt, "commit", "-m", "one")
	r, f := reasonRunner(t, cmdruntest.Out(""))
	res, err := reasonReclaim(t, r, repo, "example-q3", "max-reached", false)
	if err != nil || res.Outcome != OutcomeKeptCommits || res.Ahead != 1 || res.Tree != TreeClean {
		t.Fatalf("kept-commits: res = %+v err = %v", res, err)
	}
	if cs := bdComments(t, f, repo); len(cs) != 1 || !strings.Contains(cs[0], "isolation limit reached") {
		t.Fatalf("comments = %q", cs)
	}

	// No worktree, no branch: none, count unknown, still one comment.
	r2, f2 := reasonRunner(t, cmdruntest.Out(""))
	res, err = reasonReclaim(t, r2, repo, "example-never", "persistent-bd", false)
	if err != nil || res.Outcome != OutcomeNone || res.Ahead != -1 || res.Tree != TreeNone {
		t.Fatalf("none: res = %+v err = %v", res, err)
	}
	if cs := bdComments(t, f2, repo); len(cs) != 1 || !strings.Contains(cs[0], "an unknown number of commits") || !strings.Contains(cs[0], "worktree none") {
		t.Fatalf("comments = %q", cs)
	}
}

func TestReclaimReason_commentOnlyChangesNothing(t *testing.T) {
	repo, wt, _ := reclaimFixture(t, "example-q4")
	r, f := reasonRunner(t, cmdruntest.Out(""))
	res, err := reasonReclaim(t, r, repo, "example-q4", "pinned", true)
	if err != nil || res.Outcome != OutcomeCommented || res.Ahead != 0 || res.Lease != "" {
		t.Fatalf("res = %+v err = %v", res, err)
	}
	if !exists(wt) || !worktreeListed(t, repo, wt) || !branchPresent(t, repo, "drain/example-q4") {
		t.Error("comment-only removed the clean worktree or its branch")
	}
	if cs := bdComments(t, f, repo); len(cs) != 1 {
		t.Fatalf("comments = %q, want one", cs)
	}
}

func TestReclaimReason_commentFailureIsTypedAndCarriesTheText(t *testing.T) {
	repo, wt, _ := reclaimFixture(t, "example-q5")
	r, _ := reasonRunner(t, cmdrun.Result{Code: 1, Stderr: []byte("boom")})
	res, err := reasonReclaim(t, r, repo, "example-q5", "halt", true)
	if !errors.Is(err, ErrNoteFailed) || res.Note == "" {
		t.Fatalf("res = %+v err = %v, want ErrNoteFailed with the text", res, err)
	}
	if !exists(wt) {
		t.Error("comment-only failure must not touch the worktree")
	}
}

func TestReclaimReason_validation(t *testing.T) {
	repo := newRepo(t)
	r := run.FromCmdrun(cmdruntest.New(t).Runner())
	if _, err := reasonReclaim(t, r, repo, "example-q6", "", true); err == nil {
		t.Error("--comment-only without --reason must be refused")
	}
	if _, err := reasonReclaim(t, r, repo, "example-q6", "free text here", false); err == nil {
		t.Error("a reason outside the closed set must be refused")
	}
}
