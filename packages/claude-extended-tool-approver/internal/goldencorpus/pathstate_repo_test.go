package goldencorpus

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/pathspec"
)

func TestPathStateFixtureMaterializesGitFacts(t *testing.T) {
	fx := PathStateFixture{
		CWD: "/repo", ProjectRoot: "/repo",
		GitTracked: []string{"config/.env.local"}, Gitignored: []string{".env"}, WorktreeState: "dirty",
	}
	tree, err := fx.MaterializeTree()
	if err != nil {
		t.Fatal(err)
	}
	root := tree.ProjectRoot
	if tree.CWD != root || strings.HasPrefix(root, "/repo") {
		t.Fatalf("cwd %q root %q: want the throwaway repo for both", tree.CWD, root)
	}
	for _, p := range []string{".git/HEAD", ".git/hooks", "config/.env.local", ".env", ".gitignore"} {
		if _, err := os.Lstat(filepath.Join(root, p)); err != nil {
			t.Errorf("missing %s: %v", p, err)
		}
	}
	if ig, _ := os.ReadFile(filepath.Join(root, ".gitignore")); string(ig) != "/.env\n" {
		t.Errorf(".gitignore = %q", ig)
	}
	if st, err := pathspec.ProbeWorktreeState(root); err != nil || st != pathspec.WorktreeDirty {
		t.Errorf("worktree state = %v, %v; want dirty", st, err)
	}
	// Cleanup removes the tree and forgets the registration.
	tree.Cleanup()
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		t.Errorf("tree not removed: %v", err)
	}
	if st, _ := pathspec.ProbeWorktreeState(root); st == pathspec.WorktreeDirty {
		t.Error("registration outlived Cleanup")
	}
}

func TestPathStateFixtureRejectsEscapingAndBadState(t *testing.T) {
	for _, fx := range []PathStateFixture{
		{CWD: "/repo", GitTracked: []string{"../x"}},
		{CWD: "/repo", Gitignored: []string{"/abs"}},
		{CWD: "/repo", WorktreeState: "filthy"},
	} {
		if tree, err := fx.MaterializeTree(); err == nil {
			tree.Cleanup()
			t.Errorf("%+v: want an error", fx)
		}
	}
}

func TestPathStateFixtureNoFactsKeepsSyntheticPaths(t *testing.T) {
	tree, err := PathStateFixture{CWD: "/repo", ProjectRoot: "/repo"}.MaterializeTree()
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Cleanup()
	if tree.CWD != "/repo" || tree.ProjectRoot != "/repo" {
		t.Errorf("got %q %q", tree.CWD, tree.ProjectRoot)
	}
}

func TestPathStateFixtureScopePinsHome(t *testing.T) {
	t.Setenv("HOME", "/host/home")
	tree, err := PathStateFixture{CWD: "/repo", Home: "/home/user"}.MaterializeTree()
	if err != nil {
		t.Fatal(err)
	}
	done := tree.Scope()
	if got := os.Getenv("HOME"); got != "/home/user" {
		t.Errorf("HOME inside scope = %q", got)
	}
	done()
	if got := os.Getenv("HOME"); got != "/host/home" {
		t.Errorf("HOME after scope = %q", got)
	}
}

// TestMaterializedRepoExpandsLiteralAbsolutePaths pins that an absolute path under
// the row's declared cwd (/repo/.git/config) is rewritten into the throwaway repo,
// so it is judged like its cwd-relative form, while look-alike paths are untouched.
func TestMaterializedRepoExpandsLiteralAbsolutePaths(t *testing.T) {
	tree, err := PathStateFixture{CWD: "/repo", ProjectRoot: "/repo", GitRepo: true}.MaterializeTree()
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Cleanup()
	r := tree.ProjectRoot
	for in, want := range map[string]string{
		"f=/repo/.git/config\necho x > \"$f\"":        "f=" + r + "/.git/config\necho x > \"$f\"",
		"cat /repo/.git /repo/.git/a":                 "cat " + r + "/.git " + r + "/.git/a",
		"cat /repo /repo/a /repo/.github /repo/.gitx": "cat /repo /repo/a /repo/.github /repo/.gitx",
		"cat /myrepo/x /repo2 /repo.bak /a/repo/x":    "cat /myrepo/x /repo2 /repo.bak /a/repo/x",
	} {
		if got := tree.Expand(in); got != want {
			t.Errorf("Expand(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPathStateFixtureMaterializesHeadState(t *testing.T) {
	head := func(t *testing.T, fx PathStateFixture) (root string, gitIsDir bool, headLine string, cleanup func()) {
		t.Helper()
		tree, err := fx.MaterializeTree()
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Lstat(filepath.Join(tree.ProjectRoot, ".git"))
		if err != nil {
			tree.Cleanup()
			t.Fatal(err)
		}
		dir := filepath.Join(tree.ProjectRoot, ".git")
		if !info.IsDir() {
			raw, err := os.ReadFile(dir)
			if err != nil {
				t.Fatal(err)
			}
			dir = strings.TrimSpace(strings.TrimPrefix(string(raw), "gitdir: "))
		}
		raw, err := os.ReadFile(filepath.Join(dir, "HEAD"))
		if err != nil {
			t.Fatal(err)
		}
		return tree.ProjectRoot, info.IsDir(), strings.TrimSpace(string(raw)), tree.Cleanup
	}
	for _, tc := range []struct {
		name     string
		fx       PathStateFixture
		wantDir  bool
		wantHead string
	}{
		{"default is main", PathStateFixture{CWD: "/repo", GitRepo: true}, true, "ref: refs/heads/main"},
		{"feature branch", PathStateFixture{CWD: "/repo", GitBranch: "feat"}, true, "ref: refs/heads/feat"},
		{"slashed branch", PathStateFixture{CWD: "/repo", GitBranch: "drain/x"}, true, "ref: refs/heads/drain/x"},
		{"detached", PathStateFixture{CWD: "/repo", GitDetachedHead: true}, true, "0123456789abcdef0123456789abcdef01234567"},
		{"linked worktree", PathStateFixture{CWD: "/repo", GitLinkedWorktree: true}, false, "ref: refs/heads/main"},
		{"linked worktree on a branch", PathStateFixture{CWD: "/repo", GitLinkedWorktree: true, GitBranch: "feat"}, false, "ref: refs/heads/feat"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, isDir, line, cleanup := head(t, tc.fx)
			defer cleanup()
			if isDir != tc.wantDir || line != tc.wantHead {
				t.Errorf(".git dir=%v HEAD=%q, want dir=%v HEAD=%q", isDir, line, tc.wantDir, tc.wantHead)
			}
		})
	}
}

func TestPathStateFixtureRejectsBadHeadState(t *testing.T) {
	for _, fx := range []PathStateFixture{
		{CWD: "/repo", GitBranch: "feat", GitDetachedHead: true},
		{CWD: "/repo", GitBranch: "a b"},
		{CWD: "/repo", GitBranch: "a/../b"},
		{CWD: "/repo", GitBranch: "x\nref: y"},
		{CWD: "/repo", GitBranch: "-x"},
	} {
		if tree, err := fx.MaterializeTree(); err == nil {
			tree.Cleanup()
			t.Errorf("%+v: want an error", fx)
		}
	}
}

func TestPathStateFixtureMaterializesGitFiles(t *testing.T) {
	fx := PathStateFixture{CWD: "/repo", GitFiles: map[string]string{"justfile": "check:\n\techo hi\n", "sub/dir/f.txt": "x"}}
	tree, err := fx.MaterializeTree()
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Cleanup()
	for rel, want := range fx.GitFiles {
		got, err := os.ReadFile(filepath.Join(tree.ProjectRoot, rel))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", rel, got, err, want)
		}
	}
	if _, err := os.Stat(filepath.Join(tree.ProjectRoot, ".git")); err != nil {
		t.Errorf("git_files must imply a materialised repo: %v", err)
	}
	bad := PathStateFixture{CWD: "/repo", GitFiles: map[string]string{"../escape": "x"}}
	if tree, err := bad.MaterializeTree(); err == nil {
		tree.Cleanup()
		t.Error("a git_files path escaping the repo must be rejected")
	}
}

// TestLinkedWorktreesMaterializeAndExpand pins the linked_worktrees fact: each
// declared path becomes a directory whose .git is a file, the cwd below one maps
// below it, and the command text is rewritten onto it (look-alikes untouched).
func TestLinkedWorktreesMaterializeAndExpand(t *testing.T) {
	wt := "/home/u/ws/repo/.worktrees/x"
	tree, err := PathStateFixture{CWD: "/home/u/ws", LinkedWorktrees: []string{wt}}.MaterializeTree()
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Cleanup()
	if tree.CWD != "/home/u/ws" {
		t.Errorf("cwd outside every worktree changed: %q", tree.CWD)
	}
	got := tree.Expand("cd " + wt + " && git commit; ls " + wt + "/sub " + wt + "y")
	dir := tree.Mapped[0][1]
	if want := "cd " + dir + " && git commit; ls " + dir + "/sub " + wt + "y"; got != want {
		t.Errorf("Expand = %q, want %q", got, want)
	}
	if info, err := os.Lstat(filepath.Join(dir, ".git")); err != nil || info.IsDir() {
		t.Errorf(".git must be a file: %v %v", info, err)
	}
	inner, err := PathStateFixture{CWD: wt + "/a/b", LinkedWorktrees: []string{wt}}.MaterializeTree()
	if err != nil {
		t.Fatal(err)
	}
	defer inner.Cleanup()
	if want := filepath.Join(inner.Mapped[0][1], "a/b"); inner.CWD != want {
		t.Errorf("cwd = %q, want %q", inner.CWD, want)
	}
	for _, fx := range []PathStateFixture{
		{CWD: "/r", LinkedWorktrees: []string{"rel/x"}},
		{CWD: "/r", LinkedWorktrees: []string{wt}, GitRepo: true},
	} {
		if tr, err := fx.MaterializeTree(); err == nil {
			tr.Cleanup()
			t.Errorf("%+v: want an error", fx)
		}
	}
}
