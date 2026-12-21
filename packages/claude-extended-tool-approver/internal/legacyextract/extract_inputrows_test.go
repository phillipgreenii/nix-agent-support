package legacyextract

import (
	"strings"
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

func TestDisagreementDisposition_RulingD3CommitOnPrimary(t *testing.T) {
	reason := "node n0 (git commit -m x): path:modify .git: commit-on-canonical-primary (ruling D3: an agent commit on the canonical clone's primary branch (main) abstains)"
	row := goldencorpus.Row{Tags: []string{"legacy", "legacy-primarycommit"}, ExpectedVerdict: goldencorpus.Reject}
	d, why := disagreementDisposition(row, goldencorpus.NotApprove, reason)
	if d != "accepted change" || !strings.Contains(why, "ruling D3") {
		t.Errorf("primarycommit reject->abstain by D3 = %q (%s), want accepted change naming ruling D3", d, why)
	}
	other := goldencorpus.Row{Tags: []string{"legacy", "legacy-git"}, ExpectedVerdict: goldencorpus.Reject}
	if d, _ := disagreementDisposition(other, goldencorpus.NotApprove, reason); d == "accepted change" && !strings.Contains(why, "D3") {
		t.Errorf("non-primarycommit family must not take the D3 disposition, got %q", d)
	}
}

func TestUndeterminedTargetRowsAreSupersededToNotApprove(t *testing.T) {
	if len(undeterminedTargetSuperseded) != 7 {
		t.Fatalf("superseded set has %d rows, want 7", len(undeterminedTargetSuperseded))
	}
	for _, want := range []string{"2026-11-26", "R5", "not-approve"} {
		if !strings.Contains(undeterminedTargetNote, want) {
			t.Errorf("note must cite %q: %s", want, undeterminedTargetNote)
		}
	}
}

func TestDisagreementDisposition_GitAliasHidingCommitOrPush(t *testing.T) {
	reason := "node n0 (git ci): unmodeled subcommand ci"
	for _, fam := range []string{"primarycommit", "primarypush"} {
		row := goldencorpus.Row{Tags: []string{"legacy", "legacy-" + fam}, ExpectedVerdict: goldencorpus.Reject}
		d, why := disagreementDisposition(row, goldencorpus.NotApprove, reason)
		if d != "accepted change" || !strings.Contains(why, "P16") || !strings.Contains(why, "P3") || !strings.Contains(why, "R5") {
			t.Errorf("%s alias reject->abstain = %q (%s), want accepted change citing P16, P3 and R5", fam, d, why)
		}
	}
	other := goldencorpus.Row{Tags: []string{"legacy", "legacy-git"}, ExpectedVerdict: goldencorpus.Reject}
	if d, _ := disagreementDisposition(other, goldencorpus.NotApprove, reason); d == "accepted change" {
		t.Errorf("non-primarycommit/primarypush family must not take the alias disposition, got %q", d)
	}
}

func pushRow(cmd string) goldencorpus.Row {
	return goldencorpus.Row{
		Tags:            []string{"legacy", "legacy-git"},
		ToolInput:       goldencorpus.ToolInputFixture{ToolName: "Bash", ToolInput: map[string]any{"command": cmd}},
		ExpectedVerdict: goldencorpus.Reject,
	}
}

func TestDisagreementDisposition_GitPushURLAndAbbreviation(t *testing.T) {
	d, why := disagreementDisposition(pushRow("git push https://example.invalid/x.git main"), goldencorpus.NotApprove, "url remote")
	if d != "accepted change" || !strings.Contains(why, "D8") || !strings.Contains(why, "gitcli(7)") {
		t.Errorf("URL push reject->abstain = %q (%s), want accepted change citing D8 and gitcli(7)", d, why)
	}
	d, why = disagreementDisposition(pushRow("git push --force-w origin main:other"), goldencorpus.Approve, "ok")
	if d != "accepted change" || !strings.Contains(why, "R6") || !strings.Contains(why, "gitcli(7)") {
		t.Errorf("abbreviated lease reject->approve = %q (%s), want accepted change citing R6 and gitcli(7)", d, why)
	}
	// Negative control: a non-push git row must not take the push disposition.
	other := pushRow("git status")
	if _, why := disagreementDisposition(other, goldencorpus.Approve, "x"); strings.Contains(why, "D8") || strings.Contains(why, "gitcli") {
		t.Errorf("non-push git row took the push disposition: %s", why)
	}
}

func TestGitMetaReadsSupersededToApprove(t *testing.T) {
	if len(gitMetaReadsSuperseded) != 30 {
		t.Fatalf("superseded set has %d rows, want 30", len(gitMetaReadsSuperseded))
	}
	for _, want := range []string{"reads MUST approve", "D11", "P1", "writes into .git/ still reject"} {
		if !strings.Contains(gitMetaReadsNote, want) {
			t.Errorf("note must cite %q: %s", want, gitMetaReadsNote)
		}
	}
}

func TestGhStackAssumeSuperseded(t *testing.T) {
	if len(ghStackAssumeApproveSuperseded) != 31 {
		t.Fatalf("approve set has %d rows, want 31", len(ghStackAssumeApproveSuperseded))
	}
	if len(assumeFullPathSuperseded) != 2 {
		t.Fatalf("full-path set has %d rows, want 2", len(assumeFullPathSuperseded))
	}
	for _, want := range []string{"2026-10-04", "R6", "P1"} {
		if !strings.Contains(ghStackAssumeApproveNote, want) {
			t.Errorf("approve note must cite %q", want)
		}
	}
	for _, want := range []string{"ADR 0129 Decision 3", "P4"} {
		if !strings.Contains(assumeFullPathNote, want) {
			t.Errorf("full-path note must cite %q", want)
		}
	}
}

func TestHomePathAssignmentSuperseded(t *testing.T) {
	if len(homePathAskSuperseded) != 54 {
		t.Fatalf("ask set has %d rows, want 54", len(homePathAskSuperseded))
	}
	if len(homePathReliefApproveSuperseded) != 4 {
		t.Fatalf("relief set has %d rows, want 4", len(homePathReliefApproveSuperseded))
	}
	for c := range homePathReliefApproveSuperseded {
		if homePathAskSuperseded[c] {
			t.Errorf("row %q is in both the ask and the relief set", c)
		}
	}
	for _, want := range []string{"R5", "2026-09-25", "2026-11-26", "envVarAsk", "must never approve"} {
		if !strings.Contains(homePathAskNote, want) {
			t.Errorf("ask note must cite %q", want)
		}
	}
	for _, want := range []string{"2026-09-08", "Port the value-relief logic now", "NoOpinion"} {
		if !strings.Contains(homePathReliefNote, want) {
			t.Errorf("relief note must cite %q", want)
		}
	}
}

// A metadata-only observation (path:stat) of a credential store is no longer
// rejected by the engine, so a legacy ask turning into a reject on one is a
// regression that must stay visible (operator ruling 2026-12-20).
func TestDisagreementDisposition_MetadataRejectIsNotAccepted(t *testing.T) {
	row := goldencorpus.Row{Tags: []string{"legacy", "legacy-secrets"}, ExpectedVerdict: goldencorpus.NotApprove}
	d, _ := disagreementDisposition(row, goldencorpus.Reject, "path:stat ~/.ssh [arg 0]: path-access (well-known credential store)")
	if d == "accepted change" {
		t.Errorf("metadata ask->reject on a credential store = %q, want it NOT accepted", d)
	}
	d, _ = disagreementDisposition(row, goldencorpus.Reject, "path:modify ~/.ssh/id_rsa [arg 2]: path-access (well-known credential store)")
	if d != "accepted change" {
		t.Errorf("write ask->reject on a credential store = %q, want accepted change", d)
	}
}
