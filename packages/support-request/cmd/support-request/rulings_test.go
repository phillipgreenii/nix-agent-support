package main

import (
	"slices"
	"strings"
	"testing"
)

func TestRulingsListsRulingsAndAgentOrTriagerAnswersSinceTheDate(t *testing.T) {
	b := newFakeBD(t)
	in := b.addIssue("r-in", "decision", "closed", 2)
	in.Labels, in.CreatedAt = []string{"ruling"}, "2026-12-20"
	before := b.addIssue("r-old", "decision", "closed", 2)
	before.Labels, before.CreatedAt = []string{"ruling"}, "2026-11-01"
	question := b.addIssue("d-q", "decision", "closed", 2)
	question.Labels, question.CreatedAt = []string{"human"}, "2026-12-20"
	tri := b.addIssue("q-tri", "support-request", "closed", 2)
	tri.Metadata["responder"], tri.ClosedAt = "triager", "2026-12-21"
	ag := b.addIssue("q-ag", "support-request", "closed", 2)
	ag.Metadata["responder"], ag.ClosedAt = "agent", "2026-12-22"
	op := b.addIssue("q-op", "support-request", "closed", 2)
	op.Metadata["responder"], op.ClosedAt = "operator", "2026-12-21"
	old := b.addIssue("q-old", "support-request", "closed", 2)
	old.Metadata["responder"], old.ClosedAt = "triager", "2026-11-02"

	r := runCLI(t, b, "", "rulings", "--since", "2026-12-01", "--bd-dir", "/tr")
	if r.code != 0 {
		t.Fatalf("exit %d: %s%s", r.code, r.stdout, r.stderr)
	}
	if got, want := r.firstLine(), "outcome=ok since=2026-12-01 rulings=1 answered=2"; got != want {
		t.Errorf("first line = %q, want %q", got, want)
	}
	for _, id := range []string{"id=r-in", "id=q-tri", "id=q-ag"} {
		if !strings.Contains(r.stdout, id) {
			t.Errorf("output lacks %s:\n%s", id, r.stdout)
		}
	}
	for _, id := range []string{"r-old", "d-q", "q-op", "q-old"} {
		if strings.Contains(r.stdout, "id="+id) {
			t.Errorf("output lists %s:\n%s", id, r.stdout)
		}
	}
}

func TestRulingsWritesNothing(t *testing.T) {
	b := newFakeBD(t)
	runCLI(t, b, "", "rulings", "--since", "2026-12-01")
	for _, c := range b.calls {
		args := c.Args
		if len(args) >= 2 && args[0] == "-C" {
			args = args[2:]
		}
		if !slices.Contains([]string{"list", "types", "show"}, args[0]) {
			t.Errorf("rulings ran bd %v", c.Args)
		}
	}
	if len(b.creates)+len(b.updates)+len(b.closes) != 0 {
		t.Errorf("rulings wrote to the tracker")
	}
}

func TestRulingsRejectsAMissingOrMalformedDate(t *testing.T) {
	for _, args := range [][]string{{"rulings"}, {"rulings", "--since", "yesterday"}} {
		r := runCLI(t, newFakeBD(t), "", args...)
		if r.code != exitUsage || !strings.HasPrefix(r.firstLine(), "outcome=usage") {
			t.Errorf("%v: exit %d, %q", args, r.code, r.firstLine())
		}
	}
}
