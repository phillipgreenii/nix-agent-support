package legacyextract

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"
)

// TestExtractIdiomC_HookInputCells pins the struct-table idiom whose rows
// carry the whole input as a helper-built *hookio.HookInput cell (the secrets
// rule's table), including the unresolvable-cell accounting.
func TestExtractIdiomC_HookInputCells(t *testing.T) {
	src := `package fixture

func TestFixtureRule(t *testing.T) {
	tests := []struct {
		name  string
		input *hookio.HookInput
		want  hookio.Decision
	}{
		{"cat dotenv", bashInput("cat .env"), hookio.Ask},
		{"read normal", fileInput("Read", "internal/main.go"), hookio.NoOpinion},
		{"grep", searchInput("Grep", "TODO", "internal/"), hookio.NoOpinion},
		{"glob no path", searchInput("Glob", "**/*.go", ""), hookio.NoOpinion},
		{"webfetch", &hookio.HookInput{ToolName: "WebFetch"}, hookio.NoOpinion},
		{"dynamic", bashInput(someVar), hookio.Ask},
	}
	for _, tt := range tests {
		got := hookio.Verdict(r.Evaluate(tt.input))
		if got.Decision != tt.want {
			t.Errorf("bad")
		}
	}
}
`
	res := runFixture(t, src)
	if res.Stats.Denominator != 6 || res.Stats.Extracted != 5 {
		t.Fatalf("denominator/extracted = %d/%d, want 6/5 (unconvertible=%+v)", res.Stats.Denominator, res.Stats.Extracted, res.UnconvertibleRows)
	}
	byName := map[string]goldencorpus.Row{}
	for _, r := range res.Rows {
		byName[r.Case] = r
	}
	check := func(c, tool, key, val string, v goldencorpus.Verdict) {
		t.Helper()
		r, ok := byName["legacy_"+c]
		if !ok {
			t.Fatalf("row %q missing; have %v", c, byName)
		}
		if r.ToolInput.ToolName != tool || r.ExpectedVerdict != v {
			t.Errorf("%s: tool=%q verdict=%q, want %q/%q", c, r.ToolInput.ToolName, r.ExpectedVerdict, tool, v)
		}
		if key != "" && r.ToolInput.ToolInput[key] != val {
			t.Errorf("%s: %s=%v, want %q", c, key, r.ToolInput.ToolInput[key], val)
		}
	}
	check("cat_dotenv", "Bash", "command", "cat .env", goldencorpus.NotApprove)
	check("read_normal", "Read", "file_path", "internal/main.go", goldencorpus.NotApprove)
	check("grep", "Grep", "path", "internal/", goldencorpus.NotApprove)
	check("webfetch", "WebFetch", "", "", goldencorpus.NotApprove)
	if _, has := byName["legacy_glob_no_path"].ToolInput.ToolInput["path"]; has {
		t.Errorf("empty search path must be omitted from tool_input")
	}
}

func TestDisagreementDisposition_SecretsAskToReject(t *testing.T) {
	row := goldencorpus.Row{Tags: []string{"legacy", "legacy-secrets"}, ExpectedVerdict: goldencorpus.NotApprove}
	d, _ := disagreementDisposition(row, goldencorpus.Reject, "path:read .env [arg 0]: path-access (well-known credential store)")
	if d != "accepted change" {
		t.Errorf("secrets ask->reject on a credential store = %q, want accepted change", d)
	}
	other := goldencorpus.Row{Tags: []string{"legacy", "legacy-git"}, ExpectedVerdict: goldencorpus.NotApprove}
	d, _ = disagreementDisposition(other, goldencorpus.Reject, "path:read .env [arg 0]: path-access (well-known credential store)")
	if d != "needs manual review" {
		t.Errorf("non-secrets family = %q, want needs manual review", d)
	}
}
