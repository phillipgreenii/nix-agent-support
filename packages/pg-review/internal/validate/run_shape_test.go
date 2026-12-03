package validate

import (
	"strings"
	"testing"
)

// runShape builds a batch shaped like a rejected agent-workflow run: evidence
// rows keyed by signatures with large elapsed sums, and one finding that
// cites rows in prose (E-nnn) and sums values taken from those rows.
func runShape() Input {
	rows := []EvidenceRow{
		{
			ID: "E-001", SubjectKey: "sig:example-hook error one:aaaa1111", Type: "signature", Kind: "error",
			Metrics: map[string]float64{"errors": 138, "sessions": 31, "elapsed_ms_sum": 1081265},
		},
		{
			ID: "E-002", SubjectKey: "sig:example-hook error two:bbbb2222", Type: "signature", Kind: "error",
			Metrics: map[string]float64{"errors": 3, "sessions": 1, "elapsed_ms_sum": 1621150},
		},
		{
			ID: "E-003", SubjectKey: "sig:example-hook error three:cccc3333", Type: "signature", Kind: "error",
			Metrics: map[string]float64{"errors": 2, "sessions": 1, "elapsed_ms_sum": 1081388},
		},
	}
	f := Finding{
		SubjectKey: "sig:example-hook error one:aaaa1111",
		Kind:       "wasted-retries",
		Title:      "Example refusals repeat",
		Category:   "retries",
		Situation:  "E-001 and E-002 show the same refusal.",
		History:    "First seen in this window.",
		Problem:    "Refusals cost time; see E-003 for a smaller case.",
		WhyProblem: "Each refusal wastes a turn.",
		Impact:     "About 3.7 million milliseconds in the window.",
		Options: []Option{
			{Name: "Do nothing", Pros: "No work", Cons: "Waste continues", IfRuled: "Nothing changes"},
			{Name: "Fix the rule", Pros: "Waste stops", Cons: "Some work", IfRuled: "Rule is changed"},
		},
		Recommendation: Recommendation{Option: "Fix the rule", Why: "It removes the waste."},
		Glossary:       []GlossaryTerm{{Term: "hook", Meaning: "A check that runs before a tool call."}},
		Evidence:       []string{"E-001.errors=138", "E-002", "E-003"},
		Sums: []Sum{{
			Label: "elapsed milliseconds", Addends: []float64{1081265, 1621150, 1081388},
			Total: 3783803,
		}},
		ConfirmBy: "Compare the next window's refusal count.",
	}
	return Input{
		Doc:           Document{Findings: []Finding{f}},
		Evidence:      rows,
		Kinds:         []string{"wasted-retries"},
		FieldMaxChars: 1200,
		MaxFindings:   5,
	}
}

func TestEvidenceIDsNeedNoGlossaryEntry(t *testing.T) {
	in := runShape()
	if err := Validate(in); err != nil {
		t.Fatalf("evidence ids cited in text and evidence list rejected: %v", err)
	}
	// An id that is not an evidence row still needs a definition.
	in.Doc.Findings[0].Problem += " Compare AB-123."
	expect(t, in, RuleUndefinedTerm)
}

func TestSumAddendsOfCitedRowsPass(t *testing.T) {
	in := runShape()
	if err := Validate(in); err != nil {
		t.Fatal(err)
	}
}

func TestSumAddendInUncitedRowNamesTheRow(t *testing.T) {
	in := runShape()
	in.Doc.Findings[0].Evidence = []string{"E-001.errors=138", "E-002"}
	in.Doc.Findings[0].Problem = "Refusals cost time."
	fs := expect(t, in, RuleSumAddend)
	var tok string
	for _, f := range fs {
		if f.Rule == RuleSumAddend {
			tok = f.Token
		}
	}
	if !strings.Contains(tok, "1081388") || !strings.Contains(tok, "E-003.elapsed_ms_sum") {
		t.Errorf("token %q does not name the row holding the addend", tok)
	}
	in = runShape()
	in.Doc.Findings[0].Sums[0] = Sum{Label: "x", Addends: []float64{7, 1}, Total: 8}
	fs = expect(t, in, RuleSumAddend)
	if !hasToken(fs, "7 (no evidence row has this value)") {
		t.Errorf("want no-source hint in %v", fs)
	}
}

func TestGlossaryTokenDedupeIgnoresCase(t *testing.T) {
	got := Terms("The hook ran. Hook again.")
	if len(got) != 1 {
		t.Errorf("Terms = %v, want one entry", got)
	}
}
