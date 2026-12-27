package goldencorpus

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/fixturerepo"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/temproot"
)

// homeMu serialises the one process-global part of a row's path state: HOME.
// A row without a Home takes the read lock (many rows run concurrently), a row
// naming one takes the write lock for the duration of its evaluation.
var homeMu sync.RWMutex

// needsRepo reports whether the row pins git path state that only a real
// directory carrying a .git can express.
func (fx PathStateFixture) needsRepo() bool {
	return fx.GitRepo || len(fx.GitTracked) > 0 || len(fx.Gitignored) > 0 || len(fx.GitFiles) > 0 || fx.WorktreeState != "" || fx.hasHeadState()
}

// Scope brackets ONE row's evaluation: it pins HOME to the row's Home (a
// synthetic path; no host HOME is read) and returns the func that ends the
// bracket. A consumer MUST call it before evaluating a row and the returned
// func after; a row with no Home only takes a shared lock.
func (t MarkerTree) Scope() (done func()) {
	if t.Home == "" {
		homeMu.RLock()
		return homeMu.RUnlock
	}
	homeMu.Lock()
	prev, had := os.LookupEnv("HOME")
	_ = os.Setenv("HOME", t.Home)
	return func() {
		if had {
			_ = os.Setenv("HOME", prev)
		} else {
			_ = os.Unsetenv("HOME")
		}
		homeMu.Unlock()
	}
}

// relClean returns a safe, slash-separated, repo-relative path or an error.
func relClean(p string) (string, error) {
	c := filepath.ToSlash(filepath.Clean(p))
	if p == "" || filepath.IsAbs(p) || c == "." || c == ".." || strings.HasPrefix(c, "../") {
		return "", fmt.Errorf("fixture path %q must be a non-empty relative path inside the repo", p)
	}
	return c, nil
}

// hasHeadState reports whether the row pins the repository's HEAD or worktree
// kind (a branch, a detached HEAD or a linked worktree).
func (fx PathStateFixture) hasHeadState() bool {
	return fx.GitBranch != "" || fx.GitDetachedHead || fx.GitLinkedWorktree
}

// validBranchName accepts the plain ref names a fixture needs and rejects
// anything that could escape the HEAD line or the refs/heads prefix.
var validBranchName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)

// headContent is the content of the repository's HEAD file for the row's
// branch or detached state (the default is a HEAD on main).
func (fx PathStateFixture) headContent() (string, error) {
	if fx.GitDetachedHead && fx.GitBranch != "" {
		return "", fmt.Errorf("git_detached_head and git_branch %q are mutually exclusive", fx.GitBranch)
	}
	if fx.GitDetachedHead {
		return "0123456789abcdef0123456789abcdef01234567\n", nil
	}
	b := fx.GitBranch
	if b == "" {
		b = "main"
	}
	if !validBranchName.MatchString(b) || strings.Contains(b, "..") {
		return "", fmt.Errorf("git_branch %q is not a plain branch name", b)
	}
	return "ref: refs/heads/" + b + "\n", nil
}

func parseWorktreeState(s string) (string, error) {
	switch s {
	case "clean", "dirty", "clean-ignored", "unknown":
		return s, nil
	}
	return "", fmt.Errorf("worktree_state %q must be clean, dirty, clean-ignored or unknown", s)
}

// materializeRepo builds the throwaway git repo a row's git facts describe: a
// real .git directory (no git subprocess; the engine reads git state through
// pathspec's probes, which the registered FixtureRepo answers from the row's
// data), the tracked and gitignored files, and a .gitignore naming the latter.
// The temp-versus-non-temp status of the row's project_root decides whether the
// directory is classified as a temp repo.
func (fx PathStateFixture) materializeRepo(none MarkerTree) (MarkerTree, error) {
	state := "unknown"
	hasState := fx.WorktreeState != ""
	if hasState {
		var err error
		if state, err = parseWorktreeState(fx.WorktreeState); err != nil {
			return none, err
		}
	}
	base, err := os.MkdirTemp("/tmp", "ceta-corpus-repo-")
	if err != nil {
		return none, fmt.Errorf("creating the fixture repo: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(base) }
	fail := func(err error) (MarkerTree, error) { cleanup(); return none, err }
	root := filepath.Join(base, "repo")
	head, err := fx.headContent()
	if err != nil {
		return fail(err)
	}
	// A linked worktree's .git is a file naming a gitdir under the main
	// repository's worktrees directory; the main tree's is a directory.
	gitDir := filepath.Join(root, ".git")
	if fx.GitLinkedWorktree {
		gitDir = filepath.Join(base, "main", ".git", "worktrees", "repo")
	}
	for _, d := range []string{filepath.Join(gitDir, "hooks"), filepath.Join(gitDir, "refs")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return fail(fmt.Errorf("creating the fixture repo: %w", err))
		}
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte(head), 0o644); err != nil {
		return fail(err)
	}
	if fx.GitLinkedWorktree {
		if err := os.MkdirAll(root, 0o755); err != nil {
			return fail(err)
		}
		if err := os.WriteFile(filepath.Join(root, ".git"), []byte("gitdir: "+gitDir+"\n"), 0o644); err != nil {
			return fail(err)
		}
	}
	touch := func(rel string) error {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(abs, os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		return f.Close()
	}
	var tracked, ignored []string
	for _, p := range fx.GitTracked {
		c, err := relClean(p)
		if err != nil {
			return fail(err)
		}
		if err := touch(c); err != nil {
			return fail(err)
		}
		tracked = append(tracked, c)
	}
	for _, p := range sortedKeys(fx.GitFiles) {
		c, err := relClean(p)
		if err != nil {
			return fail(err)
		}
		abs := filepath.Join(root, filepath.FromSlash(c))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			return fail(err)
		}
		if err := os.WriteFile(abs, []byte(fx.GitFiles[p]), 0o600); err != nil {
			return fail(err)
		}
		tracked = append(tracked, c)
	}
	for _, p := range fx.Gitignored {
		c, err := relClean(p)
		if err != nil {
			return fail(err)
		}
		if err := touch(c); err != nil {
			return fail(err)
		}
		ignored = append(ignored, "/"+c)
	}
	if len(ignored) > 0 {
		if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(strings.Join(ignored, "\n")+"\n"), 0o644); err != nil {
			return fail(err)
		}
	}
	cwd := root
	if fx.ProjectRoot != "" && fx.CWD != fx.ProjectRoot {
		if rel, err := filepath.Rel(fx.ProjectRoot, fx.CWD); err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, "../") {
			cwd = filepath.Join(root, rel)
			if err := os.MkdirAll(cwd, 0o755); err != nil {
				return fail(err)
			}
		}
	}
	declared := fx.ProjectRoot
	if declared == "" {
		declared = fx.CWD
	}
	unregister := fixturerepo.Register(fixturerepo.Repo{
		Root:             root,
		Tracked:          tracked,
		WorktreeState:    state,
		HasWorktreeState: hasState,
		NonTemp:          declared != "" && !temproot.Under(declared),
	})
	return MarkerTree{
		CWD: cwd, ProjectRoot: root, Home: fx.Home,
		SyntheticRoot: declared, RepoRoot: root, WholeRoot: len(fx.GitFiles) > 0,
		Cleanup: func() { unregister(); cleanup() },
	}, nil
}

// sortedKeys returns m's keys in order, so a fixture materialises the same way
// on every run.
func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// materializeLinkedWorktrees builds the throwaway tree for a row naming
// LinkedWorktrees: one directory per declared path whose .git is a gitdir file
// (a linked worktree), and the CWD mapped onto the declared path that holds it.
// ProjectRoot follows the CWD mapping when it is itself under a declared path.
func (fx PathStateFixture) materializeLinkedWorktrees(none MarkerTree) (MarkerTree, error) {
	if fx.needsRepo() || len(fx.WorkspaceMarkers) > 0 {
		return none, fmt.Errorf("linked_worktrees cannot be combined with git or workspace-marker facts")
	}
	for _, w := range fx.LinkedWorktrees {
		if !filepath.IsAbs(w) || filepath.Clean(w) != w || w == "/" {
			return none, fmt.Errorf("linked worktree %q must be a clean absolute path", w)
		}
	}
	base, err := os.MkdirTemp("/tmp", "ceta-corpus-wt-")
	if err != nil {
		return none, fmt.Errorf("creating the linked worktrees: %w", err)
	}
	t := MarkerTree{CWD: fx.CWD, ProjectRoot: fx.ProjectRoot, Home: fx.Home, Cleanup: func() { _ = os.RemoveAll(base) }}
	for i, w := range fx.LinkedWorktrees {
		dir := filepath.Join(base, fmt.Sprintf("wt%d", i))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Cleanup()
			return none, err
		}
		gitdir := "gitdir: " + filepath.Join(base, "main.git", "worktrees", fmt.Sprintf("wt%d", i)) + "\n"
		if err := os.WriteFile(filepath.Join(dir, ".git"), []byte(gitdir), 0o644); err != nil {
			t.Cleanup()
			return none, err
		}
		t.Mapped = append(t.Mapped, [2]string{w, dir})
	}
	under := func(p string) string {
		for _, m := range t.Mapped {
			if rel, err := filepath.Rel(m[0], p); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
				return filepath.Join(m[1], rel)
			}
		}
		return p
	}
	t.CWD = under(fx.CWD)
	if t.CWD != fx.CWD {
		if err := os.MkdirAll(t.CWD, 0o755); err != nil {
			t.Cleanup()
			return none, err
		}
	}
	t.ProjectRoot = under(fx.ProjectRoot)
	return t, nil
}

// materializeWorkspaceRoot builds the throwaway tree for a row naming
// WorkspaceRoot: one directory holding a pn-workspace.toml, standing for the
// declared path. The CWD and ProjectRoot are mapped onto it when they lie under
// the declared path, and Expand rewrites every whole-path occurrence of the
// declared path in the command text, so the grade never reads the host's own
// copy of that path. A declared linked worktree below the root becomes a
// directory at the same relative place whose .git is a gitdir file, exactly as
// on a host that has the real worktree.
func (fx PathStateFixture) materializeWorkspaceRoot(none MarkerTree) (MarkerTree, error) {
	if fx.needsRepo() || len(fx.WorkspaceMarkers) > 0 {
		return none, fmt.Errorf("workspace_root cannot be combined with git or workspace-marker facts")
	}
	w := fx.WorkspaceRoot
	if !filepath.IsAbs(w) || filepath.Clean(w) != w || w == "/" {
		return none, fmt.Errorf("workspace root %q must be a clean absolute path", w)
	}
	rel := func(p string) (string, bool) {
		r, err := filepath.Rel(w, p)
		return r, err == nil && r != ".." && !strings.HasPrefix(r, "../")
	}
	for _, lw := range append(append([]string(nil), fx.LinkedWorktrees...), fx.WorkspaceRepos...) {
		if r, ok := rel(lw); !ok || r == "." || filepath.Clean(lw) != lw {
			return none, fmt.Errorf("workspace repo or linked worktree %q must be a clean absolute path below workspace root %q", lw, w)
		}
	}
	base, err := os.MkdirTemp("/tmp", "ceta-corpus-wsroot-")
	if err != nil {
		return none, fmt.Errorf("creating the workspace root: %w", err)
	}
	t := MarkerTree{CWD: fx.CWD, ProjectRoot: fx.ProjectRoot, Home: fx.Home, Cleanup: func() { _ = os.RemoveAll(base) }}
	dir := filepath.Join(base, "ws")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Cleanup()
		return none, err
	}
	if err := os.WriteFile(filepath.Join(dir, "pn-workspace.toml"), nil, 0o644); err != nil {
		t.Cleanup()
		return none, err
	}
	for _, repo := range fx.WorkspaceRepos {
		r, _ := rel(repo)
		gitDir := filepath.Join(dir, r, ".git")
		for _, d := range []string{filepath.Join(gitDir, "hooks"), filepath.Join(gitDir, "refs")} {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Cleanup()
				return none, err
			}
		}
		if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
			t.Cleanup()
			return none, err
		}
	}
	// Linked worktrees first: Expand applies the pairs in order, and the
	// whole-root pair would otherwise rewrite the worktree path before them.
	for i, lw := range fx.LinkedWorktrees {
		r, _ := rel(lw)
		wt := filepath.Join(dir, r)
		if err := os.MkdirAll(wt, 0o755); err != nil {
			t.Cleanup()
			return none, err
		}
		gitdir := "gitdir: " + filepath.Join(base, "main.git", "worktrees", fmt.Sprintf("wt%d", i)) + "\n"
		if err := os.WriteFile(filepath.Join(wt, ".git"), []byte(gitdir), 0o644); err != nil {
			t.Cleanup()
			return none, err
		}
		t.Mapped = append(t.Mapped, [2]string{lw, wt})
	}
	t.Mapped = append(t.Mapped, [2]string{w, dir})
	under := func(p string) string {
		if r, ok := rel(p); ok {
			return filepath.Join(dir, r)
		}
		return p
	}
	t.CWD = under(fx.CWD)
	if t.CWD != fx.CWD {
		if err := os.MkdirAll(t.CWD, 0o755); err != nil {
			t.Cleanup()
			return none, err
		}
	}
	t.ProjectRoot = under(fx.ProjectRoot)
	// The tree lives under /tmp, which the engine would classify as a temp
	// location; the workspace it stands for is not one.
	unregister := fixturerepo.Register(fixturerepo.Repo{Root: dir, NonTemp: true})
	cleanup := t.Cleanup
	t.Cleanup = func() { unregister(); cleanup() }
	return t, nil
}
