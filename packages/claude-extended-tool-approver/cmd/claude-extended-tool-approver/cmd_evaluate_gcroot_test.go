package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/claudecodeadapter"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/effectpolicy"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

// TestCorpusGCRootRowsGradeCorrect replays the rows tagged gcroot (swept_roots
// and a recognised workspace cwd) through the real engine and grades each to
// its expected verdict. The control replays the same depth-1 link without any
// swept root: it approves, so the not-approve verdict of the guarded row comes
// from GcRootPlacement and not from some other policy.
func TestCorpusGCRootRowsGradeCorrect(t *testing.T) {
	rows, err := loadCorpusRows([]string{"../../internal/goldencorpus/testdata/corpus.json"})
	if err != nil {
		t.Fatal(err)
	}
	reg, policies, graphPolicies := cmddesc.DefaultRegistry(), effectpolicy.DefaultPolicies(), effectpolicy.DefaultGraphPolicies()
	replay := func(t *testing.T, row goldencorpus.Row, swept bool) evalcontract.Decision {
		t.Helper()
		tree, err := row.CWDPathState.MaterializeTree()
		if err != nil {
			t.Fatal(err)
		}
		defer tree.Cleanup()
		cmd, _ := row.ToolInput.ToolInput["command"].(string)
		raw, err := json.Marshal(hookio.BashToolInput{Command: tree.Expand(cmd)})
		if err != nil {
			t.Fatal(err)
		}
		cfg := claudecodeadapter.RequestConfig{ProjectRoot: tree.ProjectRoot, EnvSnapshot: map[string]string{}}
		if swept {
			cfg.SweptRoots = tree.Expand(strings.Join(row.RulesConfig.SweptRoots, "\n"))
		}
		resp, err := claudecodeadapter.Evaluate(&hookio.HookInput{CWD: tree.CWD, ToolName: "Bash", ToolInput: raw}, cfg, reg, policies, graphPolicies)
		if err != nil {
			t.Fatal(err)
		}
		return resp.Decision
	}
	n, controlled := 0, 0
	for _, row := range rows {
		if !strings.HasPrefix(row.Case, "gcroot_") {
			continue
		}
		n++
		if len(row.RulesConfig.SweptRoots) == 0 {
			t.Errorf("case %q: no swept_roots", row.Case)
		}
		if got := replay(t, row, true); !gradeCorpusRow(row.ExpectedVerdict, got) {
			t.Errorf("case %q: expected %s, replayed %s", row.Case, row.ExpectedVerdict, got)
		}
		if row.Case == "gcroot_o_depth1_in_swept_root" {
			controlled++
			if got := replay(t, row, false); got != evalcontract.Approve {
				t.Errorf("control %q without swept roots: got %s, want approve", row.Case, got)
			}
		}
	}
	if n < 20 || controlled != 1 {
		t.Fatalf("rows=%d controlled=%d; the guard would be vacuous", n, controlled)
	}
}
