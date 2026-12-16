package main

import (
	"slices"
	"strings"
	"testing"
)

func TestHandUpFromAgentIsOneUpdateThatEscalatesAndReleases(t *testing.T) {
	b := openRequest(t)
	r := b.issues["r-1"]
	r.Labels, r.Status, r.Assignee = nil, "in_progress", "me"
	res := runCLI(t, b, "", "hand-up", "--actor", "me", "--request", "r-1", "--from", "agent")
	if res.code != 0 || res.firstLine() != "outcome=handed-up id=r-1 rung=escalated" {
		t.Fatalf("exit %d line %q (%s)", res.code, res.firstLine(), res.stderr)
	}
	if len(b.updates) != 1 || b.updates[0] != "r-1: --status open --assignee  --add-label escalated --actor me --json" {
		t.Fatalf("updates %v", b.updates)
	}
	if r.Status != "open" || r.Assignee != "" || !slices.Contains(r.Labels, "escalated") {
		t.Fatalf("request %+v", r)
	}
	if len(b.h2h) != 0 {
		t.Fatal("the agent form ran hand-to-human")
	}
}

func TestHandUpFromAgentRejectsTriagerFlags(t *testing.T) {
	b := openRequest(t)
	f := writeTexts(t, map[string]string{"findings-file": "x"})
	for _, extra := range [][]string{f, {"--backend", "be"}, {"--also-remove", "l"}} {
		res := runCLI(t, b, "", append([]string{"hand-up", "--actor", "me", "--request", "r-1", "--from", "agent"}, extra...)...)
		if res.code != exitUsage || len(b.calls) != 0 {
			t.Fatalf("%v: exit %d calls %d", extra, res.code, len(b.calls))
		}
	}
}

func triagerArgs(t *testing.T, findings string, extra ...string) []string {
	f := writeTexts(t, map[string]string{"findings-file": findings})
	return append(append([]string{"hand-up", "--actor", "me", "--request", "r-1", "--from", "triager"}, f...), extra...)
}

func TestHandUpFromTriagerAppendsFindingsRunsHandToHumanAndReadsLabelsBack(t *testing.T) {
	b := openRequest(t)
	res := runCLI(t, b, "", triagerArgs(t, "found it\n", "--also-remove", "needs-split")...)
	if res.code != 0 || res.firstLine() != "outcome=handed-up id=r-1 rung=human" {
		t.Fatalf("exit %d line %q (%s)", res.code, res.firstLine(), res.stderr)
	}
	if len(b.bodies) != 1 || !strings.Contains(b.bodies[0], ": findings\n\nfound it\n") || !strings.Contains(b.bodies[0], " by triager: findings") {
		t.Fatalf("bodies %q", b.bodies)
	}
	if len(b.h2h) != 1 || strings.Join(b.h2h[0].Args, " ") != "r-1 --actor me --also-remove needs-split" {
		t.Fatalf("hand-to-human calls %v", b.h2h)
	}
}

func TestHandUpFromTriagerPassesBackendOrBdDir(t *testing.T) {
	b := openRequest(t)
	if res := runCLI(t, b, "", triagerArgs(t, "f", "--backend", "be-1")...); res.code != 0 {
		t.Fatalf("backend: exit %d (%s)", res.code, res.stderr)
	}
	if got := strings.Join(b.h2h[0].Args, " "); got != "r-1 --backend be-1" {
		t.Fatalf("backend form %q", got)
	}
	b = openRequest(t)
	args := append([]string{"--bd-dir", "/tr"}, triagerArgs(t, "f")...)
	if res := runCLI(t, b, "", args...); res.code != 0 {
		t.Fatalf("bd-dir: exit %d (%s)", res.code, res.stderr)
	}
	if got := strings.Join(b.h2h[0].Args, " "); got != "r-1 --bd-dir /tr --actor me" {
		t.Fatalf("bd-dir form %q", got)
	}
}

func TestHandUpFromTriagerRerunDoesNotAppendTwice(t *testing.T) {
	b := openRequest(t)
	b.h2hNoHuman = true // the first run is interrupted before human is present
	if res := runCLI(t, b, "", triagerArgs(t, "same text\n")...); res.code != exitNotFound {
		t.Fatalf("first run exit %d", res.code)
	}
	b.h2hNoHuman = false
	res := runCLI(t, b, "", triagerArgs(t, "same text\n")...)
	if res.code != 0 || len(b.bodies) != 1 {
		t.Fatalf("exit %d, %d body writes, want 1", res.code, len(b.bodies))
	}
	res = runCLI(t, b, "", triagerArgs(t, "different text\n")...)
	if res.code != 0 || len(b.bodies) != 2 {
		t.Fatalf("different findings: exit %d, %d body writes, want 2", res.code, len(b.bodies))
	}
}

func TestHandUpReadBackWithoutHumanIsAMismatch(t *testing.T) {
	b := openRequest(t)
	b.h2hNoHuman = true
	res := runCLI(t, b, "", triagerArgs(t, "f")...)
	if res.code != exitNotFound || res.firstLine() != "outcome=mismatch stage=readback" {
		t.Fatalf("exit %d line %q", res.code, res.firstLine())
	}
}

func TestHandUpWithoutHandToHumanOnPathFails(t *testing.T) {
	b := openRequest(t)
	b.h2hMissing = true
	res := runCLI(t, b, "", triagerArgs(t, "f")...)
	if res.code != exitFailed || res.firstLine() != "outcome=failed stage=hand-to-human" {
		t.Fatalf("exit %d line %q", res.code, res.firstLine())
	}
}

func TestHandUpOnAClosedRequestIsRefusedAndWritesNothing(t *testing.T) {
	for _, args := range [][]string{
		{"hand-up", "--actor", "me", "--request", "r-1", "--from", "agent"},
		triagerArgs(t, "f"),
	} {
		b := openRequest(t)
		b.issues["r-1"].Status = "closed"
		res := runCLI(t, b, "", args...)
		if res.code != exitRefused || res.firstLine() != "outcome=refused reason=already-closed" {
			t.Fatalf("exit %d line %q", res.code, res.firstLine())
		}
		if len(b.updates)+len(b.h2h) != 0 {
			t.Fatal("a write was made")
		}
	}
}
