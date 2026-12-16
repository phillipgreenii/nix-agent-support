package main

import (
	"slices"
	"strings"
	"testing"
)

// openRequest sets up an open request r-1 that blocks the claimed bead x-1.
func openRequest(t *testing.T) *fakeBD {
	b := newFakeBD(t)
	b.addIssue("x-1", "task", "in_progress", 2).Assignee = "me"
	r := b.addIssue("r-1", "support-request", "open", 2)
	r.Description = "## Ask\n\nq\n"
	r.Labels = []string{"escalated"}
	r.Metadata["kind"] = "question"
	b.blockers["x-1"] = []string{"r-1"}
	return b
}

func respondArgs(extra ...string) []string {
	return append([]string{"respond", "--actor", "me", "--request", "r-1", "--responder", "triager", "--resolution", "answered"}, extra...)
}

func TestRespondWritesMetadataOnceReadsBackThenCloses(t *testing.T) {
	b := openRequest(t)
	args := respondArgs(writeTexts(t, map[string]string{"response-file": "use A\n"})...)
	r := runCLI(t, b, "", args...)
	if r.code != 0 || r.firstLine() != "outcome=closed id=r-1 resolution=answered responder=triager" {
		t.Fatalf("exit %d line %q (%s)", r.code, r.firstLine(), r.stderr)
	}
	if len(b.updates) != 1 || !strings.Contains(b.updates[0], "--set-metadata resolution=answered --set-metadata responder=triager") {
		t.Fatalf("updates %v, want one call writing both keys", b.updates)
	}
	if len(b.closes) != 1 || b.issues["r-1"].CloseReason != "use A\n" {
		t.Fatalf("closes %v reason %q", b.closes, b.issues["r-1"].CloseReason)
	}
}

func TestRespondFailedMetadataWriteLeavesTheRequestOpenAndDoesNotClose(t *testing.T) {
	b := openRequest(t)
	b.failUpdate = true
	r := runCLI(t, b, "", respondArgs(writeTexts(t, map[string]string{"response-file": "x"})...)...)
	if r.code != exitFailed || r.firstLine() != "outcome=failed stage=metadata" {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
	if len(b.closes) != 0 || b.issues["r-1"].Status != "open" {
		t.Fatalf("close attempted or request not open: %v", b.closes)
	}
}

func TestRespondReadBackThatDisagreesLeavesTheRequestOpen(t *testing.T) {
	b := openRequest(t)
	b.dropMeta = true
	r := runCLI(t, b, "", respondArgs(writeTexts(t, map[string]string{"response-file": "x"})...)...)
	if r.code != exitNotFound || r.firstLine() != "outcome=mismatch stage=readback" {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
	if len(b.closes) != 0 {
		t.Fatalf("close attempted: %v", b.closes)
	}
}

func TestRespondOverwritesAResolutionLeftByAnInterruptedRun(t *testing.T) {
	b := openRequest(t)
	b.issues["r-1"].Metadata["resolution"] = "done"
	b.issues["r-1"].Metadata["responder"] = "agent"
	r := runCLI(t, b, "", respondArgs(writeTexts(t, map[string]string{"response-file": "x"})...)...)
	if r.code != 0 || r.firstLine() != "outcome=closed id=r-1 resolution=answered responder=triager" {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
	if b.issues["r-1"].Metadata["resolution"] != "answered" || b.issues["r-1"].Status != "closed" {
		t.Fatalf("request after re-run: %+v", b.issues["r-1"])
	}
}

func TestRespondOnAClosedRequestIsRefusedAndWritesNothing(t *testing.T) {
	b := openRequest(t)
	b.issues["r-1"].Status = "closed"
	b.issues["r-1"].Metadata["resolution"] = "answered"
	r := runCLI(t, b, "", respondArgs(writeTexts(t, map[string]string{"response-file": "second"})...)...)
	if r.code != exitRefused || r.firstLine() != "outcome=refused reason=already-closed" {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
	if len(b.updates)+len(b.closes) != 0 {
		t.Fatalf("a write was made: %v %v", b.updates, b.closes)
	}
}

func TestRespondWithAnOpenContextRequestIsRefusedWithItsIds(t *testing.T) {
	b := openRequest(t)
	b.addIssue("c-1", "support-request", "open", 2)
	b.addIssue("c-2", "support-request", "closed", 2)
	b.addIssue("t-1", "task", "open", 2)
	b.blockers["r-1"] = []string{"c-1", "c-2", "t-1"}
	r := runCLI(t, b, "", respondArgs(writeTexts(t, map[string]string{"response-file": "x"})...)...)
	if r.code != exitRefused || r.firstLine() != "outcome=refused reason=open-context-request ids=c-1" {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
	if len(b.updates)+len(b.closes) != 0 {
		t.Fatalf("a write was made")
	}
}

func TestRespondHostileResponseReachesBdOnlyAsFileText(t *testing.T) {
	b := openRequest(t)
	hostile := "`rm -rf /` $(touch x) \"quoted\" 'single'\nline two\n" + strings.Repeat("y", 100_000)
	r := runCLI(t, b, "", respondArgs(writeTexts(t, map[string]string{"response-file": hostile})...)...)
	if r.code != 0 {
		t.Fatalf("exit %d (%s)", r.code, r.stderr)
	}
	if b.issues["r-1"].CloseReason != hostile {
		t.Fatal("the response was not stored byte for byte")
	}
	for _, c := range b.calls {
		for _, a := range c.Args {
			if strings.Contains(a, "touch x") || strings.Contains(a, "line two") {
				t.Fatalf("response text reached an argument of %v", c.Args[:2])
			}
		}
	}
}

func TestRespondResponseFromStdin(t *testing.T) {
	b := openRequest(t)
	r := runCLI(t, b, "from stdin", respondArgs("--response-file", "-")...)
	if r.code != 0 || b.issues["r-1"].CloseReason != "from stdin" {
		t.Fatalf("exit %d reason %q", r.code, b.issues["r-1"].CloseReason)
	}
}

func TestRespondUsageErrorsMakeNoBdCall(t *testing.T) {
	good := writeTexts(t, map[string]string{"response-file": "x"})
	empty := writeTexts(t, map[string]string{"response-file": ""})
	cases := map[string][]string{
		"no actor":         {"respond", "--request", "r-1", "--responder", "agent", "--resolution", "done", good[0], good[1]},
		"bad resolution":   append([]string{"respond", "--actor", "me", "--request", "r-1", "--responder", "agent", "--resolution", "declined"}, good...),
		"bad responder":    append([]string{"respond", "--actor", "me", "--request", "r-1", "--responder", "boss", "--resolution", "done"}, good...),
		"no response file": {"respond", "--actor", "me", "--request", "r-1", "--responder", "agent", "--resolution", "done"},
		"empty response":   append([]string{"respond", "--actor", "me", "--request", "r-1", "--responder", "agent", "--resolution", "done"}, empty...),
		"unknown flag":     append(respondArgs(good...), "--bogus", "1"),
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			b := openRequest(t)
			r := runCLI(t, b, "", args...)
			if r.code != exitUsage || !strings.HasPrefix(r.firstLine(), "outcome=usage") {
				t.Fatalf("exit %d line %q", r.code, r.firstLine())
			}
			if len(b.calls) != 0 {
				t.Fatalf("bd was called: %d calls", len(b.calls))
			}
		})
	}
}

func TestRespondUnregisteredTypeIsExit6(t *testing.T) {
	b := openRequest(t)
	b.registered = false
	r := runCLI(t, b, "", respondArgs(writeTexts(t, map[string]string{"response-file": "x"})...)...)
	if r.code != exitUnregistered || !slices.Contains(strings.Fields(r.firstLine()), "outcome=unregistered") {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
}
