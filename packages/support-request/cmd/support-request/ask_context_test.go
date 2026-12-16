package main

import (
	"slices"
	"strings"
	"testing"
)

func askArgs(t *testing.T, extra ...string) []string {
	files := writeTexts(t, map[string]string{
		"title-file": "Need the store name\n", "ask-file": "Which store?\n", "context-file": "Why.\n",
	})
	return append(append([]string{"ask-context", "--actor", "me", "--request", "r-1"}, files...), extra...)
}

func TestAskContextFilesAQuestionOnRungNoneAndTouchesNothingElse(t *testing.T) {
	b := openRequest(t)
	b.issues["r-1"].Assignee = "responder"
	r := runCLI(t, b, "", askArgs(t)...)
	if r.code != 0 || r.firstLine() != "outcome=filed id=x-101 blocks=r-1 kind=question rung=none priority=2" {
		t.Fatalf("exit %d line %q (%s)", r.code, r.firstLine(), r.stderr)
	}
	if len(b.creates) != 1 || len(b.updates) != 0 || len(b.closes) != 0 {
		t.Fatalf("creates %d updates %v", len(b.creates), b.updates)
	}
	if _, has := flagVal(b.creates[0].args, "--labels"); has {
		t.Fatalf("rung none carried labels: %v", b.creates[0].args)
	}
	if !slices.Contains(b.creates[0].args, "blocks:r-1") {
		t.Fatalf("no blocks edge: %v", b.creates[0].args)
	}
	if !strings.Contains(b.creates[0].body, "## Ask") || !strings.Contains(b.creates[0].body, "Blocks r-1;") {
		t.Fatalf("body %q", b.creates[0].body)
	}
	if got := b.issues["r-1"]; got.Assignee != "responder" || !slices.Equal(got.Labels, []string{"escalated"}) {
		t.Fatalf("request changed: %+v", got)
	}
	if _, has := b.issues["x-101"].Metadata["filed_by"]; has {
		t.Fatalf("ask-context wrote filed_by")
	}
}

func TestAskContextOnARungWritesThatLabel(t *testing.T) {
	b := openRequest(t)
	r := runCLI(t, b, "", askArgs(t, "--rung", "human")...)
	if r.code != 0 || !strings.Contains(r.firstLine(), "rung=human") {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
}

func TestAskContextOnAClosedRequestIsRefusedAndCreatesNothing(t *testing.T) {
	b := openRequest(t)
	b.issues["r-1"].Status = "closed"
	r := runCLI(t, b, "", askArgs(t)...)
	if r.code != exitRefused || r.firstLine() != "outcome=refused reason=already-closed" || len(b.creates) != 0 {
		t.Fatalf("exit %d line %q creates %d", r.code, r.firstLine(), len(b.creates))
	}
}

func TestAskContextRefusesOwnedLabels(t *testing.T) {
	for _, l := range []string{"human", "escalated", "attention"} {
		b := openRequest(t)
		r := runCLI(t, b, "", askArgs(t, "--label", l)...)
		if r.code != exitUsage || len(b.calls) != 0 {
			t.Fatalf("%s: exit %d calls %d", l, r.code, len(b.calls))
		}
	}
}

func TestAskContextFailedCreatePrintsTheRollbackPairs(t *testing.T) {
	b := openRequest(t)
	b.failCreate = true
	r := runCLI(t, b, "", askArgs(t)...)
	if r.code != exitFailed || r.firstLine() != "outcome=failed stage=create withdrawn= unlinked= kept= stranded=" {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
}

func TestAskContextBlocksTheResponseUntilItCloses(t *testing.T) {
	b := openRequest(t)
	if r := runCLI(t, b, "", askArgs(t)...); r.code != 0 {
		t.Fatalf("ask-context exit %d", r.code)
	}
	r := runCLI(t, b, "", respondArgs(writeTexts(t, map[string]string{"response-file": "x"})...)...)
	if r.code != exitRefused || r.firstLine() != "outcome=refused reason=open-context-request ids=x-101" {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
}
