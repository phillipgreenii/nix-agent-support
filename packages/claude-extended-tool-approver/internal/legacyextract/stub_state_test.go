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
		{"a feature-branch stub is not invented", "legacy-primarycommit", map[string]ast.Expr{"res": feat, "mode": mustExpr(t, `"plan"`)}, false, goldencorpus.ModePlan},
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
