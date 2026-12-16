package body

import (
	"strings"
	"testing"
	"time"
)

func TestRenderQuestionGolden(t *testing.T) {
	got, err := Render(Input{
		Kind: KindQuestion, Ask: "Which store?\n", Options: "A or B", Recommendation: "A",
		Context: "Why it matters.", Blocks: []string{"x-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "## Ask\n\nWhich store?\n\n## Options\n\nA or B\n\n## Recommendation\n\nA\n\n" +
		"## Context\n\nWhy it matters.\n\n## Reference\n\nBlocks x-1; this request stands alone.\n"
	if got != want {
		t.Fatalf("question body:\n%q\nwant\n%q", got, want)
	}
}

func TestRenderActionGolden(t *testing.T) {
	got, err := Render(Input{
		Kind: KindAction, Ask: "Run the thing.", Steps: "1. go", Where: "the repo root",
		Success: "exit 0", Report: "the output", Context: "ctx", Blocks: []string{"x-1", "x-2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "## Ask\n\nRun the thing.\n\n## Steps\n\n1. go\n\n## Where to run\n\nthe repo root\n\n" +
		"## Success looks like\n\nexit 0\n\n## Report back\n\nthe output\n\n## Context\n\nctx\n\n" +
		"## Reference\n\nBlocks x-1; this request stands alone.\nBlocks x-2; this request stands alone.\n"
	if got != want {
		t.Fatalf("action body:\n%q\nwant\n%q", got, want)
	}
}

func TestRenderFaultGolden(t *testing.T) {
	got, err := Render(Input{
		Kind: KindFault, Ask: "Fix it.", Evidence: "log line", Preserved: "branch b", Context: "ctx",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "## Ask\n\nFix it.\n\n## Evidence\n\nlog line\n\n## Work preserved at\n\nbranch b\n\n## Context\n\nctx\n"
	if got != want {
		t.Fatalf("fault body:\n%q\nwant\n%q", got, want)
	}
}

func TestRenderMissingRequiredPartNamesThePart(t *testing.T) {
	cases := []struct {
		in   Input
		part string
	}{
		{Input{Kind: KindQuestion, Context: "c"}, `"ask"`},
		{Input{Kind: KindAction, Ask: "a", Steps: "s", Where: "w", Success: "x", Context: "c"}, `"report"`},
		{Input{Kind: KindFault, Ask: "a", Evidence: "e", Context: "c"}, `"preserved"`},
		{Input{Kind: KindFault, Ask: "a", Evidence: "  \n", Preserved: "p", Context: "c"}, `"evidence"`},
	}
	for _, c := range cases {
		_, err := Render(c.in)
		if err == nil || !strings.Contains(err.Error(), c.part) {
			t.Errorf("Render(%+v) error = %v, want one naming %s", c.in, err, c.part)
		}
	}
}

func TestRenderOmitsAbsentOptionalSectionsAndStandsOnItsOwnWithoutBlocks(t *testing.T) {
	got, err := Render(Input{Kind: KindQuestion, Ask: "Q?", Context: "c"})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"## Options", "## Recommendation", "## Reference"} {
		if strings.Contains(got, h) {
			t.Errorf("body holds %q though its text is absent:\n%s", h, got)
		}
	}
	if !strings.HasPrefix(got, "## Ask\n") {
		t.Errorf("the ask is not the first section:\n%s", got)
	}
}

func TestRenderIgnoresPartsOfAnotherKind(t *testing.T) {
	got, err := Render(Input{Kind: KindQuestion, Ask: "Q?", Context: "c", Steps: "never shown"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "Steps") {
		t.Errorf("a question body carries Steps:\n%s", got)
	}
}

func TestRenderRejectsAnUnknownKind(t *testing.T) {
	if _, err := Render(Input{Kind: "idea", Ask: "a", Context: "c"}); err == nil {
		t.Fatal("an unknown kind rendered")
	}
}

func TestAppendAndHasSendBackRoundTrip(t *testing.T) {
	base, err := Render(Input{Kind: KindQuestion, Ask: "Q?", Context: "c"})
	if err != nil {
		t.Fatal(err)
	}
	if HasSendBack(base) {
		t.Fatal("a fresh body reports a send-back")
	}
	now := time.Date(2026, 12, 16, 23, 30, 0, 0, time.FixedZone("x", -5*3600))
	added := Append(base, "agent", "added-context", "more", now)
	if !strings.Contains(added, "\n\n## Added 2026-12-17 by agent: added-context\n\nmore\n") {
		t.Fatalf("appended section missing or mis-dated (UTC expected):\n%s", added)
	}
	if HasSendBack(added) {
		t.Fatal("an added-context section reads as a send-back")
	}
	sent := Append(added, "triager", "send-back", "needs a real answer", now)
	if !HasSendBack(sent) {
		t.Fatalf("send-back section not detected:\n%s", sent)
	}
	if !strings.HasPrefix(sent, base[:len(base)-1]) {
		t.Fatal("Append rewrote the existing body")
	}
}

func TestHasSendBackIgnoresTheWordInsideText(t *testing.T) {
	if HasSendBack("## Ask\n\nplease send-back\n\n## Added 2026-12-16 by x: findings\n") {
		t.Fatal("prose or another heading word counted as a send-back")
	}
}

func TestLastAppendedReadsTheLastSectionOnly(t *testing.T) {
	now := time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC)
	d := Append("## Ask\n\nq\n", "triager", "findings", "first\n", now)
	d = Append(d, "operator", "send-back", "second\nline\n", now)
	who, heading, text, ok := LastAppended(d)
	if !ok || who != "operator" || heading != "send-back" || text != "second\nline" {
		t.Fatalf("got %q %q %q %v", who, heading, text, ok)
	}
	if _, _, _, ok := LastAppended("## Ask\n\nq\n"); ok {
		t.Fatal("a body with no appended section reported one")
	}
}

func TestAddReferenceInsertsAtTheEndOfTheReferenceSectionOnceAndBeforeAppendedSections(t *testing.T) {
	desc := "## Ask\n\na\n\n## Reference\n\nBlocks x-1; this request stands alone.\n\n## Added 2026-12-01 by agent: findings\n\nf\n"
	got := AddReference(desc, "x-2")
	want := "## Ask\n\na\n\n## Reference\n\nBlocks x-1; this request stands alone.\nBlocks x-2; this request stands alone.\n\n## Added 2026-12-01 by agent: findings\n\nf\n"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if AddReference(got, "x-2") != got {
		t.Fatal("a second add changed the body")
	}
	if !HasReference(got, "x-1") || HasReference(got, "x-3") {
		t.Fatal("HasReference wrong")
	}
}

func TestAddReferenceCreatesTheSectionWhenAbsent(t *testing.T) {
	got := AddReference("## Ask\n\na\n", "x-2")
	if got != "## Ask\n\na\n\n## Reference\n\nBlocks x-2; this request stands alone.\n" {
		t.Fatalf("got %q", got)
	}
}

func TestReplaceKeepsReferenceLinesAndAppendedSections(t *testing.T) {
	old := "## Ask\n\nold\n\n## Context\n\nc\n\n## Reference\n\nBlocks x-1; this request stands alone.\n\n## Added 2026-12-01 by agent: findings\n\nf\n"
	got, err := Replace(old, Input{Kind: KindQuestion, Ask: "new", Context: "nc"})
	if err != nil {
		t.Fatal(err)
	}
	want := "## Ask\n\nnew\n\n## Context\n\nnc\n\n## Reference\n\nBlocks x-1; this request stands alone.\n\n## Added 2026-12-01 by agent: findings\n\nf\n"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}
