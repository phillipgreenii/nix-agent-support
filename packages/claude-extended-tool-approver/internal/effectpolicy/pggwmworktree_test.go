package effectpolicy

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/pggwmconfig"
)

// TestPgGwmWorktree pins operator rule R-4 in the effect engine: in a
// repository pg-gwm manages, `git worktree add` and `bin/worktree create`
// reject without a non-empty PG_GWM_EXCEPTION command-text prefix, a standing
// exception glob lets a matching `git worktree add <path>` through, a repository
// that is not listed is unaffected, and other worktree verbs stay untouched.
func TestPgGwmWorktree(t *testing.T) {
	t.Setenv("CETA_EXTRA_READONLY_ROOTS", "")
	t.Setenv("CETA_EXTRA_READWRITE_ROOTS", "")
	t.Setenv("WORKSPACE_ROOT", "/home/nobody-ws")
	reg := cmddesc.DefaultRegistry()

	repo := func(t *testing.T) string {
		t.Helper()
		root := tempDirUnderRealTmp(t)
		for _, d := range []string{".git", "sub", "bin"} {
			if err := os.Mkdir(filepath.Join(root, d), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		return root
	}
	managed := func(root string, globs ...string) map[string][]string {
		return map[string][]string{pggwmconfig.RealPath(root): globs}
	}

	cases := []struct {
		name  string
		cmd   string
		repos func(root string) map[string][]string
		want  evalcontract.Decision
		note  string // tool of the expected honored-exception note, "" for none
	}{
		{"add_rejects", "git worktree add .worktrees/x", func(r string) map[string][]string { return managed(r) }, evalcontract.Reject, ""},
		{"add_with_branch_rejects", "git worktree add -b feat .worktrees/x main", func(r string) map[string][]string { return managed(r) }, evalcontract.Reject, ""},
		{"C_dir_add_rejects", "git -C sub worktree add ../.worktrees/x", func(r string) map[string][]string { return managed(r) }, evalcontract.Reject, ""},
		{"cd_then_add_rejects", "cd sub && git worktree add ../.worktrees/x", func(r string) map[string][]string { return managed(r) }, evalcontract.Reject, ""},
		{"add_in_compound_rejects", "echo hi && git worktree add .worktrees/x", func(r string) map[string][]string { return managed(r) }, evalcontract.Reject, ""},
		{"bin_worktree_create_rejects", "bin/worktree create feat", func(r string) map[string][]string { return managed(r) }, evalcontract.Reject, ""},
		// A path-qualified executable outside the trusted checkouts has an untrusted
		// identity, so the engine never interprets (or approves) it: it abstains.
		{"abs_bin_worktree_create_is_never_approved", "{{ROOT}}/bin/worktree create feat", func(r string) map[string][]string { return managed(r) }, evalcontract.Abstain, ""},
		{"empty_marker_rejects", "PG_GWM_EXCEPTION='' git worktree add .worktrees/x", func(r string) map[string][]string { return managed(r) }, evalcontract.Reject, ""},
		{"blank_marker_rejects", "PG_GWM_EXCEPTION='  ' git worktree add .worktrees/x", func(r string) map[string][]string { return managed(r) }, evalcontract.Reject, ""},
		{"marker_honored_add", "PG_GWM_EXCEPTION='ci fixture' git worktree add .worktrees/x", func(r string) map[string][]string { return managed(r) }, evalcontract.Approve, "git worktree add"},
		{"marker_honored_bin", "PG_GWM_EXCEPTION=\"ci fixture\" bin/worktree create feat", func(r string) map[string][]string { return managed(r) }, evalcontract.Approve, "bin/worktree create"},
		{"standing_exception_needs_no_marker", "git worktree add .worktrees/slot-a", func(r string) map[string][]string { return managed(r, r+"/.worktrees/slot-*") }, evalcontract.Approve, ""},
		{"standing_exception_does_not_cover_other_paths", "git worktree add .worktrees/other/deep", func(r string) map[string][]string { return managed(r, r+"/.worktrees/slot-*") }, evalcontract.Reject, ""},
		// Negative controls.
		{"unlisted_repo_unaffected", "git worktree add .worktrees/x", func(string) map[string][]string { return map[string][]string{"/some/other": nil} }, evalcontract.Approve, ""},
		{"no_managed_repos_unaffected", "git worktree add .worktrees/x", func(string) map[string][]string { return nil }, evalcontract.Approve, ""},
		{"list_unaffected", "git worktree list", func(r string) map[string][]string { return managed(r) }, evalcontract.Approve, ""},
		{"prune_unaffected", "git worktree prune", func(r string) map[string][]string { return managed(r) }, evalcontract.Approve, ""},
		{"status_unaffected", "git status", func(r string) map[string][]string { return managed(r) }, evalcontract.Approve, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := repo(t)
			cmd := strings.ReplaceAll(c.cmd, "{{ROOT}}", root)
			req := evalcontract.Request{Command: cmd, CWD: root, ProjectRoot: root, PgGwmRepos: c.repos(root)}
			resp := Evaluate(req, reg, DefaultPolicies(), DefaultGraphPolicies())
			if resp.Decision != c.want {
				t.Fatalf("%q = %v (%s), want %v", cmd, resp.Decision, resp.Reason, c.want)
			}
			if c.want == evalcontract.Reject && !strings.Contains(resp.Reason, "pg-gwm") {
				t.Errorf("reject reason %q should name pg-gwm", resp.Reason)
			}
			if c.note == "" {
				if len(resp.Notes) != 0 {
					t.Errorf("unexpected notes %+v", resp.Notes)
				}
				return
			}
			want := []evalcontract.Note{{Kind: evalcontract.NoteKindExceptionHonored, Tool: c.note, Repo: pggwmconfig.RealPath(root), Reason: "ci fixture"}}
			if !reflect.DeepEqual(resp.Notes, want) {
				t.Errorf("notes = %+v, want %+v", resp.Notes, want)
			}
		})
	}
}

// TestPgGwmWorktreeReplayIsPure: the policy writes nothing and states the same
// note on every re-evaluation, so replay and monotonicity runs cannot
// double-count an honored exception.
func TestPgGwmWorktreeReplayIsPure(t *testing.T) {
	t.Setenv("CETA_EXTRA_READONLY_ROOTS", "")
	t.Setenv("CETA_EXTRA_READWRITE_ROOTS", "")
	t.Setenv("WORKSPACE_ROOT", "/home/nobody-ws")
	root := tempDirUnderRealTmp(t)
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	req := evalcontract.Request{
		Command: "PG_GWM_EXCEPTION=why git worktree add .worktrees/x", CWD: root, ProjectRoot: root,
		PgGwmRepos: map[string][]string{pggwmconfig.RealPath(root): nil},
	}
	reg := cmddesc.DefaultRegistry()
	first := Evaluate(req, reg, DefaultPolicies(), DefaultGraphPolicies())
	second := Evaluate(req, reg, DefaultPolicies(), DefaultGraphPolicies())
	if len(first.Notes) != 1 || !reflect.DeepEqual(first.Notes, second.Notes) {
		t.Fatalf("notes first=%+v second=%+v, want one identical note each", first.Notes, second.Notes)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 {
		t.Errorf("the repository must hold only .git after evaluation, got %v (%v)", entries, err)
	}
}
