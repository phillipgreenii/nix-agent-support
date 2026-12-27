package goldencorpus

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The command-text tokens MarkerTree.Expand replaces.
const (
	TokenWorkspaceSet  = "{{WORKSPACE_SET}}"
	TokenWorkspaceBare = "{{WORKSPACE_BARE}}"
	// TokenSweptRoot names a directory holding SweptMarker, usable in a swept_roots
	// line and in the command text of a row with workspace_markers.
	TokenSweptRoot = "{{SWEPT_ROOT}}"
	// TokenRepoRoot names the throwaway repository of a row with git_repo, usable
	// in a pg_gwm_repos key or glob.
	TokenRepoRoot = "{{REPO_ROOT}}"
)

// SweptMarker is the marker file name created in the {{SWEPT_ROOT}} directory.
const SweptMarker = ".swept-marker"

// MarkerTree is the throwaway directory tree a corpus row naming
// WorkspaceMarkers is evaluated in: Root carries the marker files; Set is a
// workforest-set shaped directory two levels below it (so the marker is found
// ABOVE it, like a real pn workforest set); Bare is a sibling directory with no
// marker anywhere above it. CWD/ProjectRoot is whichever of Set/Bare the row's
// WorkspaceCWD names. The command text may name the directories with the
// tokens TokenWorkspaceSet/TokenWorkspaceBare (see Expand), which is how a row
// exercises a `cd <dir> && ...` form against the cd-tracked working directory
// (bead pg2-xj975): a real directory is needed because TrustedCheckoutExec
// looks at the filesystem. For a row without markers Set and Bare are empty, CWD
// and ProjectRoot are the row's synthetic paths, and Expand is a no-op.
type MarkerTree struct {
	CWD, ProjectRoot string
	Set, Bare        string
	// Swept is the swept-root directory ({{SWEPT_ROOT}}), carrying SweptMarker.
	Swept string
	// Home is the row's pinned HOME (synthetic; see Scope), "" for none.
	Home string
	// SyntheticRoot/RepoRoot, set for a materialised git repo row only, name the
	// row's declared (synthetic) project root and the throwaway repo standing for
	// it: Expand rewrites a literal path under SyntheticRoot/.git into the
	// throwaway repo's .git. Only the git dir is mapped: remapping the whole root
	// would turn other rows naming a literal /repo (a recursive grep) into reads of
	// a real repo and change their grades.
	SyntheticRoot, RepoRoot string
	// WholeRoot, set for a row naming git_files, widens that mapping to the
	// whole synthetic root: such a row's command names the project's own files
	// (just -f /repo/justfile, cd /repo/sub && just check) and must see the
	// throwaway repo that carries them. A row without git_files keeps the
	// narrow .git-only mapping.
	WholeRoot bool
	// Mapped lists declared-path to throwaway-directory pairs (linked worktrees);
	// Expand rewrites every whole-path occurrence of a declared path.
	Mapped  [][2]string
	Cleanup func()
}

// Expand replaces the directory tokens in s (a no-op for a row without
// markers, which has no tree).
func (t MarkerTree) Expand(s string) string {
	if t.RepoRoot != "" {
		s = strings.ReplaceAll(s, TokenRepoRoot, t.RepoRoot)
	}
	if t.SyntheticRoot != "" && t.RepoRoot != "" {
		if t.WholeRoot {
			s = expandSyntheticRoot(s, t.SyntheticRoot, t.RepoRoot)
		} else {
			s = expandSyntheticRoot(s, t.SyntheticRoot+"/.git", t.RepoRoot+"/.git")
		}
	}
	for _, m := range t.Mapped {
		s = expandSyntheticRoot(s, m[0], m[1])
	}
	if t.Set == "" {
		return s
	}
	return strings.NewReplacer(TokenWorkspaceSet, t.Set, TokenWorkspaceBare, t.Bare, TokenSweptRoot, t.Swept).Replace(s)
}

// MaterializeTree returns the working directory and project root a corpus row
// is evaluated in, for every consumer that GRADES or TIMES the row's verdict
// (evaluate --corpus, legacyextract's comparison, the Evaluate benchmark).
//
// A row with no WorkspaceMarkers keeps its synthetic fixture paths. A row
// naming markers gets a real throwaway tree instead (see MarkerTree); its
// request cwd is the set directory, or the marker-less sibling when
// WorkspaceCWD is "bare". The tree is created under literal /tmp (not $TMPDIR)
// so it lands outside every zone the path classifier recognises, like the
// effectpolicy golden fixtures. Cleanup removes it and is always safe to call.
// A consumer that replays the row's command MUST pass it through Expand.
func (fx PathStateFixture) MaterializeTree() (MarkerTree, error) {
	none := MarkerTree{CWD: fx.CWD, ProjectRoot: fx.ProjectRoot, Home: fx.Home, Cleanup: func() {}}
	if fx.WorkspaceRoot == "" && len(fx.WorkspaceRepos) > 0 {
		return none, fmt.Errorf("workspace_repos requires workspace_root")
	}
	if fx.WorkspaceRoot != "" {
		return fx.materializeWorkspaceRoot(none)
	}
	if len(fx.LinkedWorktrees) > 0 {
		return fx.materializeLinkedWorktrees(none)
	}
	if len(fx.WorkspaceMarkers) == 0 {
		if fx.needsRepo() {
			return fx.materializeRepo(none)
		}
		return none, nil
	}
	for _, m := range fx.WorkspaceMarkers {
		if m == "" || m != filepath.Base(m) || m == "." || m == ".." {
			return none, fmt.Errorf("workspace marker %q must be a bare file name", m)
		}
	}
	if fx.WorkspaceCWD != "" && fx.WorkspaceCWD != "set" && fx.WorkspaceCWD != "bare" {
		return none, fmt.Errorf("workspace_cwd %q must be \"set\" or \"bare\"", fx.WorkspaceCWD)
	}
	base, err := os.MkdirTemp("/tmp", "ceta-corpus-ws-")
	if err != nil {
		return none, fmt.Errorf("creating the marker workspace: %w", err)
	}
	t := MarkerTree{Cleanup: func() { _ = os.RemoveAll(base) }}
	root := filepath.Join(base, "ws")
	t.Set = filepath.Join(root, ".workforests", "set")
	t.Bare = filepath.Join(base, "bare")
	t.Swept = filepath.Join(base, "swept")
	for _, dir := range []string{t.Set, t.Bare, t.Swept} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Cleanup()
			return none, fmt.Errorf("creating the marker workspace: %w", err)
		}
	}
	for _, m := range fx.WorkspaceMarkers {
		if err := os.WriteFile(filepath.Join(root, m), nil, 0o644); err != nil {
			t.Cleanup()
			return none, fmt.Errorf("writing marker %q: %w", m, err)
		}
	}
	if err := os.WriteFile(filepath.Join(t.Swept, SweptMarker), nil, 0o644); err != nil {
		t.Cleanup()
		return none, fmt.Errorf("writing the swept-root marker: %w", err)
	}
	t.CWD = t.Set
	if fx.WorkspaceCWD == "bare" {
		t.CWD = t.Bare
	}
	t.ProjectRoot = t.CWD
	t.Home = fx.Home
	return t, nil
}

// Materialize is MaterializeTree's (cwd, projectRoot, cleanup) view, for a
// caller that never replays a command containing the directory tokens.
func (fx PathStateFixture) Materialize() (cwd, projectRoot string, cleanup func(), err error) {
	t, err := fx.MaterializeTree()
	return t.CWD, t.ProjectRoot, t.Cleanup, err
}

// expandSyntheticRoot rewrites every whole-path occurrence of the synthetic root
// (a path-element boundary on both sides, so /repo matches /repo, /repo/x and
// f=/repo but not /myrepo or /repo2) into the materialised repo root. Without
// it a command naming an absolute path under the row's declared cwd (for example
// /repo/.git/config) points outside the throwaway repo the engine inspects.
func expandSyntheticRoot(s, synthetic, repoRoot string) string {
	re := regexp.MustCompile(`(?:^|[^\w./-])` + regexp.QuoteMeta(synthetic))
	var b strings.Builder
	last := 0
	for _, m := range re.FindAllStringIndex(s, -1) {
		end := m[1]
		if end < len(s) {
			if c := s[end]; c != '/' && (c == '.' || c == '-' || c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
				continue
			}
		}
		start := end - len(synthetic)
		b.WriteString(s[last:start])
		b.WriteString(repoRoot)
		last = end
	}
	b.WriteString(s[last:])
	return b.String()
}
