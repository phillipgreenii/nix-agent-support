package main

import (
	"slices"
	"strings"
	"testing"
)

func sendBackArgs(t *testing.T, note string) []string {
	return append([]string{"send-back", "--actor", "me", "--request", "r-1", "--responder", "operator"},
		writeTexts(t, map[string]string{"note-file": note})...)
}

func TestSendBackIsOneUpdateWithTheBodyAndTheThreeLabelRemovals(t *testing.T) {
	b := openRequest(t)
	b.issues["r-1"].Labels = []string{"escalated", "human", "attention", "keep"}
	r := runCLI(t, b, "", sendBackArgs(t, "please narrow it\n")...)
	if r.code != 0 || r.firstLine() != "outcome=sent-back id=r-1" {
		t.Fatalf("exit %d line %q (%s)", r.code, r.firstLine(), r.stderr)
	}
	if len(b.updates) != 1 {
		t.Fatalf("updates %v, want exactly one", b.updates)
	}
	for _, want := range []string{"--body-file", "--remove-label escalated", "--remove-label human", "--remove-label attention"} {
		if !strings.Contains(b.updates[0], want) {
			t.Fatalf("update %q lacks %q", b.updates[0], want)
		}
	}
	got := b.issues["r-1"]
	if !slices.Equal(got.Labels, []string{"keep"}) || !strings.Contains(got.Description, " by operator: send-back\n\nplease narrow it\n") {
		t.Fatalf("request %+v", got)
	}
}

func TestSendBackTwiceIsRefusedTheSecondTime(t *testing.T) {
	b := openRequest(t)
	if r := runCLI(t, b, "", sendBackArgs(t, "first")...); r.code != 0 {
		t.Fatalf("first exit %d", r.code)
	}
	n := len(b.updates)
	r := runCLI(t, b, "", sendBackArgs(t, "second")...)
	if r.code != exitRefused || r.firstLine() != "outcome=refused reason=already-sent-back" || len(b.updates) != n {
		t.Fatalf("exit %d line %q updates %v", r.code, r.firstLine(), b.updates)
	}
}

func TestSendBackAfterAFailedUpdateFindsNoSectionAndProceeds(t *testing.T) {
	b := openRequest(t)
	b.failUpdate = true
	if r := runCLI(t, b, "", sendBackArgs(t, "n")...); r.code != exitFailed || r.firstLine() != "outcome=failed stage=update" {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
	if strings.Contains(b.issues["r-1"].Description, "send-back") || !slices.Contains(b.issues["r-1"].Labels, "escalated") {
		t.Fatal("a failed update wrote part of the send-back")
	}
	b.failUpdate = false
	if r := runCLI(t, b, "", sendBackArgs(t, "n")...); r.code != 0 {
		t.Fatalf("re-run exit %d", r.code)
	}
}

func TestSendBackOnAClosedRequestIsRefusedAndWritesNothing(t *testing.T) {
	b := openRequest(t)
	b.issues["r-1"].Status = "closed"
	r := runCLI(t, b, "", sendBackArgs(t, "n")...)
	if r.code != exitRefused || r.firstLine() != "outcome=refused reason=already-closed" || len(b.updates) != 0 {
		t.Fatalf("exit %d line %q", r.code, r.firstLine())
	}
}

func TestSendBackAgentResponderIsUsage(t *testing.T) {
	b := openRequest(t)
	args := append([]string{"send-back", "--actor", "me", "--request", "r-1", "--responder", "agent"},
		writeTexts(t, map[string]string{"note-file": "n"})...)
	if r := runCLI(t, b, "", args...); r.code != exitUsage || len(b.calls) != 0 {
		t.Fatalf("exit %d calls %d", r.code, len(b.calls))
	}
}
