package legacyextract

import (
	"go/ast"
	"go/parser"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"
)

func mustExpr(t *testing.T, src string) ast.Expr {
	t.Helper()
	e, err := parser.ParseExpr(src)
	if err != nil {
		t.Fatalf("parse %q: %v", src, err)
	}
	return e
}

func TestApplyStubResolverState(t *testing.T) {
	canon := mustExpr(t, "canonMain()")
	feat := mustExpr(t, `&stubResolver{canonical: true, primary: "main", cur: "feat"}`)
	for _, tc := range []struct {
		name     string
		tag      string
		fields   map[string]ast.Expr
		wantRepo bool
		wantMode goldencorpus.Mode
	}{
		{"canonMain with a replayable mode", "legacy-primarycommit", map[string]ast.Expr{"res": canon, "mode": mustExpr(t, `"bypassPermissions"`)}, true, goldencorpus.ModeBypassPermissions},
		{"canonMain with a mode the corpus cannot express keeps the default", "legacy-primarypush", map[string]ast.Expr{"res": canon, "mode": mustExpr(t, `"dontAsk"`)}, true, goldencorpus.ModeDefault},
		{"a feature-branch primarycommit stub carries its branch", "legacy-primarycommit", map[string]ast.Expr{"res": feat, "mode": mustExpr(t, `"plan"`)}, true, goldencorpus.ModePlan},
		{"another family is untouched", "legacy-git", map[string]ast.Expr{"res": canon, "mode": mustExpr(t, `"plan"`)}, false, goldencorpus.ModeDefault},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := goldencorpus.Row{Tags: []string{"legacy", tc.tag}, Mode: goldencorpus.ModeDefault}
			applyStubResolverState(&row, tc.fields)
			if row.CWDPathState.GitRepo != tc.wantRepo || row.Mode != tc.wantMode {
				t.Errorf("git_repo=%v mode=%q, want %v %q", row.CWDPathState.GitRepo, row.Mode, tc.wantRepo, tc.wantMode)
			}
		})
	}
}

func TestApplyStubResolverStateCommitHeadState(t *testing.T) {
	mk := func(src string) map[string]ast.Expr {
		return map[string]ast.Expr{"res": mustExpr(t, src)}
	}
	for _, tc := range []struct {
		name string
		tag  string
		src  string
		want goldencorpus.PathStateFixture
	}{
		{"feature branch", "legacy-primarycommit", `&stubResolver{canonical: true, primary: "main", cur: "feat"}`, goldencorpus.PathStateFixture{GitRepo: true, GitBranch: "feat"}},
		{"linked worktree", "legacy-primarycommit", `&stubResolver{canonical: false, primary: "main", cur: "main"}`, goldencorpus.PathStateFixture{GitRepo: true, GitLinkedWorktree: true}},
		{"detached", "legacy-primarycommit", `&stubResolver{canonical: true, primary: "main", cur: ""}`, goldencorpus.PathStateFixture{GitRepo: true, GitDetachedHead: true}},
		{"resolver error invents nothing", "legacy-primarycommit", `&stubResolver{canonicalErr: errors.New("x")}`, goldencorpus.PathStateFixture{}},
		{"alias stub invents nothing", "legacy-primarycommit", `&stubResolver{canonical: true, primary: "main", cur: "main", aliases: nil}`, goldencorpus.PathStateFixture{}},
		{"another primary branch invents nothing", "legacy-primarycommit", `&stubResolver{canonical: true, primary: "trunk", cur: "x"}`, goldencorpus.PathStateFixture{}},
		{"primarypush keeps no head state", "legacy-primarypush", `&stubResolver{canonical: true, primary: "main", cur: "feat"}`, goldencorpus.PathStateFixture{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := goldencorpus.Row{Tags: []string{"legacy", tc.tag}, Mode: goldencorpus.ModeDefault}
			applyStubResolverState(&row, mk(tc.src))
			if row.CWDPathState.GitRepo != tc.want.GitRepo || row.CWDPathState.GitBranch != tc.want.GitBranch ||
				row.CWDPathState.GitDetachedHead != tc.want.GitDetachedHead || row.CWDPathState.GitLinkedWorktree != tc.want.GitLinkedWorktree {
				t.Errorf("state = %+v, want %+v", row.CWDPathState, tc.want)
			}
		})
	}
}

func TestApplyStubResolverStateReplaysRootExpression(t *testing.T) {
	row := goldencorpus.Row{
		Tags:      []string{"legacy", "legacy-primarycommit"},
		ToolInput: goldencorpus.ToolInputFixture{ToolName: "Bash", ToolInput: map[string]any{"command": "git commit -m x"}},
	}
	applyStubResolverState(&row, map[string]ast.Expr{"root": mustExpr(t, "`pushd /gone && git commit -m x`")})
	if got := row.ToolInput.ToolInput["command"]; got != "pushd /gone && git commit -m x" {
		t.Errorf("command = %q, want the root expression", got)
	}
	empty := goldencorpus.Row{
		Tags:      []string{"legacy", "legacy-primarycommit"},
		ToolInput: goldencorpus.ToolInputFixture{ToolName: "Bash", ToolInput: map[string]any{"command": "git commit -m x"}},
	}
	applyStubResolverState(&empty, map[string]ast.Expr{"root": mustExpr(t, `""`)})
	if got := empty.ToolInput.ToolInput["command"]; got != "git commit -m x" {
		t.Errorf("empty root changed the command to %q", got)
	}
}

func TestCommitStateSupersededCoversNineRowsAndControl(t *testing.T) {
	if len(commitStateSuperseded) != 9 {
		t.Fatalf("superseded set has %d rows, want 9", len(commitStateSuperseded))
	}
	rows := []goldencorpus.Row{{Case: commitD3ControlSource, ExpectedVerdict: goldencorpus.Approve, CWDPathState: goldencorpus.PathStateFixture{GitRepo: true, GitBranch: "feat"}}}
	rows = appendCommitD3Control(rows)
	if len(rows) != 2 || rows[1].CWDPathState.GitBranch != "main" || rows[1].ExpectedVerdict != goldencorpus.NotApprove {
		t.Errorf("control row = %+v", rows)
	}
	if got := appendCommitD3Control(nil); len(got) != 0 {
		t.Errorf("no source row must add nothing, got %d", len(got))
	}
}

func TestSettledGitRowsGradeNotApprove(t *testing.T) {
	if len(settledGitRows) != 50 {
		t.Fatalf("settled set has %d rows, want 50", len(settledGitRows))
	}
	rows := []goldencorpus.Row{
		{Case: "legacy_bypass_git_ci_unset", ExpectedVerdict: goldencorpus.Reject},
		{Case: "legacy_bypass_commit_on_primary", ExpectedVerdict: goldencorpus.Reject},
		{Case: "legacy_internal_rules_git_git_test_TestGit_PushToLocalPath_Approve_row0", ExpectedVerdict: goldencorpus.Approve},
	}
	applySettledGitRows(rows)
	if rows[0].ExpectedVerdict != goldencorpus.Reject || rows[0].Notes != "" {
		t.Errorf("an unlisted row changed: %+v", rows[0])
	}
	for _, r := range rows[1:] {
		if r.ExpectedVerdict != goldencorpus.NotApprove || r.Notes == "" {
			t.Errorf("%s = %s notes %q, want not-approve with a ruling note", r.Case, r.ExpectedVerdict, r.Notes)
		}
	}
	for c := range settledGitRows {
		if c == "" {
			t.Error("empty case name")
		}
	}
}
