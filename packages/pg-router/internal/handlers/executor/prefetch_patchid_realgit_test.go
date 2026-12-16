package executor

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
	"github.com/phillipgreenii/pg-router/internal/handlers/config"
	"github.com/phillipgreenii/pg-router/internal/handlers/item"
	"github.com/phillipgreenii/pg-router/internal/handlers/prompt"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
)

// Real-git coverage of the review pre-fetch's rebase-only detection: a whole-
// diff patch-id of the new head against its merge base with the base branch,
// compared with the head the PR's most recent closed review item reviewed.
// Every repository is a throwaway temp dir.

type bdFn func(ctx context.Context, args ...string) (string, error)

func (f bdFn) Run(ctx context.Context, args ...string) (string, error) { return f(ctx, args...) }

type rebaseFixture struct {
	t        *testing.T
	upstream string
	work     string
	origHead string // the change, on the old base
	rebased  string // the same change on a newer base
	amended  string // a different change on the newer base
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL="+filepath.Join(t.TempDir(), "gitconfig"), "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func commitFile(t *testing.T, dir, name, body, msg string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, dir, "add", name)
	gitOut(t, dir, "commit", "-q", "-m", msg)
	return gitOut(t, dir, "rev-parse", "HEAD")
}

func newRebaseFixture(t *testing.T) *rebaseFixture {
	t.Helper()
	f := &rebaseFixture{t: t, upstream: t.TempDir(), work: filepath.Join(t.TempDir(), "wt")}
	gitOut(t, f.upstream, "init", "-q", "-b", "main")
	commitFile(t, f.upstream, "base.txt", "base\n", "base")
	gitOut(t, f.upstream, "clone", "-q", f.upstream, f.work)

	// The PR's change, on the old base.
	gitOut(t, f.work, "checkout", "-q", "-b", "feature")
	f.origHead = commitFile(t, f.work, "feature.txt", "one\ntwo\n", "feature")

	// main moves on; the clone learns of it only when the pre-fetch fetches.
	commitFile(t, f.upstream, "other.txt", "newer\n", "main moves")
	gitOut(t, f.work, "fetch", "-q", "origin", "main")

	// Rebased: the same change on the newer main. Amended: a different change.
	gitOut(t, f.work, "checkout", "-q", "--detach", "origin/main")
	gitOut(t, f.work, "cherry-pick", f.origHead)
	f.rebased = gitOut(t, f.work, "rev-parse", "HEAD")
	gitOut(t, f.work, "checkout", "-q", "--detach", "origin/main")
	f.amended = commitFile(t, f.work, "feature.txt", "one\nTHREE\n", "feature amended")

	// Make the clone's origin/main stale again, as it is in production before
	// the base fetch: rewind the remote-tracking ref to the old base.
	gitOut(t, f.work, "update-ref", "refs/remotes/origin/main", f.origHead+"^")
	return f
}

func (f *rebaseFixture) run(t *testing.T, head string, prev *beads.Issue) prompt.PrefetchInfo {
	t.Helper()
	r := &ccpoolRun{deps: Deps{Cfg: config.Config{}}}
	if prev != nil {
		raw, _ := json.Marshal([]beads.Issue{*prev})
		r.deps.BD = bdFn(func(_ context.Context, args ...string) (string, error) { return string(raw), nil })
	}
	pf := roles.PrefetchConfig{Rev: testRev, DiffBase: "origin/main"}
	it := item.Item{ID: "zr-new", Metadata: map[string]any{
		"repo": "o/r", "pr_number": float64(7), "head_sha": head,
	}}
	d := DispatchContext{Role: prefetchRole(pf), Item: it}
	info := r.prefetch(context.Background(), pf, d, f.work)
	if !info.OK {
		t.Fatalf("prefetch not OK: %+v", info)
	}
	return info
}

func closedReview(id, head, patchID string) *beads.Issue {
	md := map[string]any{"head_sha": head}
	if patchID != "" {
		md["diff_patch_id"] = patchID
	}
	return &beads.Issue{ID: id, Status: "closed", ClosedAt: "2026-12-01T00:00:00Z", Metadata: md}
}

func TestPrefetchRealGit_rebaseOnlyWithSamePatchID(t *testing.T) {
	f := newRebaseFixture(t)
	info := f.run(t, f.rebased, closedReview("zr-old", f.origHead, ""))
	if info.DiffPatchID == "" {
		t.Fatal("diff_patch_id must be written")
	}
	if info.RebaseOnlyOfItem != "zr-old" {
		t.Errorf("RebaseOnlyOfItem = %q, want zr-old (same change, newer base)", info.RebaseOnlyOfItem)
	}
	if got := loadPrefetchInfo(f.work); got != info {
		t.Errorf("manifest = %+v, want %+v", got, info)
	}
}

func TestPrefetchRealGit_amendedChangeIsNotRebaseOnly(t *testing.T) {
	f := newRebaseFixture(t)
	info := f.run(t, f.amended, closedReview("zr-old", f.origHead, ""))
	if info.DiffPatchID == "" {
		t.Error("diff_patch_id must be written even when it does not match")
	}
	if info.RebaseOnlyOfItem != "" {
		t.Errorf("RebaseOnlyOfItem = %q, want none for an amended change", info.RebaseOnlyOfItem)
	}
}

func TestPrefetchRealGit_missingOldHeadWithoutRecordedPatchIDWritesNone(t *testing.T) {
	f := newRebaseFixture(t)
	gone := strings.Repeat("ab", 20)
	info := f.run(t, f.rebased, closedReview("zr-old", gone, ""))
	if info.RebaseOnlyOfItem != "" {
		t.Errorf("RebaseOnlyOfItem = %q, want none (old patch-id cannot be had)", info.RebaseOnlyOfItem)
	}
	if info.DiffPatchID == "" {
		t.Error("diff_patch_id must still be written")
	}
}

func TestPrefetchRealGit_recordedPatchIDMatchesWithOldHeadGone(t *testing.T) {
	f := newRebaseFixture(t)
	first := f.run(t, f.rebased, nil)
	gone := strings.Repeat("cd", 20)
	info := f.run(t, f.rebased, closedReview("zr-old", gone, first.DiffPatchID))
	if info.RebaseOnlyOfItem != "zr-old" {
		t.Errorf("RebaseOnlyOfItem = %q, want zr-old from the recorded diff_patch_id", info.RebaseOnlyOfItem)
	}
}

func TestPrefetchRealGit_staleLocalBaseGivesDifferentPatchIDNoSkip(t *testing.T) {
	f := newRebaseFixture(t)
	fresh := f.run(t, f.rebased, nil).DiffPatchID

	// Break the remote so the base fetch fails; the clone's origin/main is the
	// old base, so the merge base is the old base and the diff carries main's
	// own newer commit too.
	gitOut(t, f.work, "update-ref", "refs/remotes/origin/main", f.origHead+"^")
	gitOut(t, f.work, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "missing"))
	info := f.run(t, f.rebased, closedReview("zr-old", f.origHead, fresh))
	if info.DiffPatchID == fresh {
		t.Error("a stale base must give a different patch-id")
	}
	if info.RebaseOnlyOfItem != "" {
		t.Errorf("RebaseOnlyOfItem = %q, want none on a stale base", info.RebaseOnlyOfItem)
	}
}

func TestPrefetchRealGit_externalDiffDriverIsIgnored(t *testing.T) {
	f := newRebaseFixture(t)
	gitOut(t, f.work, "config", "diff.external", "false")
	info := f.run(t, f.rebased, closedReview("zr-old", f.origHead, ""))
	if info.RebaseOnlyOfItem != "zr-old" {
		t.Errorf("RebaseOnlyOfItem = %q, want zr-old (diff.external must not be used)", info.RebaseOnlyOfItem)
	}
}

func TestLatestReviewedItem(t *testing.T) {
	mk := func(id, closed, reason, head string) beads.Issue {
		md := map[string]any{}
		if head != "" {
			md["head_sha"] = head
		}
		return beads.Issue{ID: id, Status: "closed", ClosedAt: closed, CloseReason: reason, Metadata: md}
	}
	items := []beads.Issue{
		mk("a", "2026-12-01T00:00:00Z", "reviewed", "h1"),
		mk("b", "2026-12-03T00:00:00Z", "superseded by c", "h2"), // reviewed nothing
		mk("c", "2026-12-02T00:00:00Z", "nothing to raise", "h3"),
		mk("self", "2026-12-04T00:00:00Z", "", "h4"),
		mk("nohead", "2026-12-05T00:00:00Z", "", ""),
	}
	got, ok := latestReviewedItem(items, "self")
	if !ok || got.ID != "c" {
		t.Errorf("latestReviewedItem = %q, %v; want c", got.ID, ok)
	}
	if _, ok := latestReviewedItem(nil, "self"); ok {
		t.Error("no items must give no item")
	}
}
