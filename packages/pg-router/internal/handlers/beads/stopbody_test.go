package beads

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-router/internal/handlers/parknote"
)

func TestBound(t *testing.T) {
	if got := Bound("  short  "); got != "short" {
		t.Errorf("got %q", got)
	}
	long := strings.Repeat("a", MaxTextBytes+50)
	got := Bound(long)
	if !strings.HasSuffix(got, " "+TruncatedMarker) || len(got) != MaxTextBytes+len(TruncatedMarker)+1 {
		t.Errorf("len %d, suffix %q", len(got), got[len(got)-20:])
	}
	exact := strings.Repeat("b", MaxTextBytes)
	if Bound(exact) != exact {
		t.Error("text of exactly the bound is not cut")
	}
	// A cut never splits a rune.
	multi := strings.Repeat("é", MaxTextBytes)
	cut := strings.TrimSuffix(Bound(multi), " "+TruncatedMarker)
	if strings.ContainsRune(cut, '�') || len(cut) > MaxTextBytes {
		t.Errorf("cut splits a rune or overruns: %d bytes", len(cut))
	}
}

func TestSessionEvidence_allPartsAndBounds(t *testing.T) {
	yes := true
	f := SessionFacts{
		ID: "sess-1", Role: "drain",
		Started: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), LastTranscript: time.Date(2026, 12, 1, 10, 5, 0, 0, time.UTC),
		CloseReason: "handler", ExitFacts: "exit 1", Signature: "api-transient", SignatureEvidence: "503 from upstream",
		LastAssistant: strings.Repeat("z", MaxTextBytes+10), LastToolName: "Bash", LastToolInput: "go test ./...", LastToolReturned: &yes,
	}
	got := SessionEvidence(f)
	for _, want := range []string{
		"session: sess-1 role drain", "started: 2026-12-01T10:00:00Z", "transcript last written: 2026-12-01T10:05:00Z",
		"close reason: handler", "exit facts: exit 1", "failure signature: api-transient (503 from upstream)",
		TruncatedMarker, "last tool call: Bash with input go test ./...; it had returned",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "not available") {
		t.Errorf("nothing was unreadable:\n%s", got)
	}
	no := false
	f.LastToolReturned = &no
	if !strings.Contains(SessionEvidence(f), "it had not returned") {
		t.Error("an unreturned tool call is said so")
	}
}

// A part that cannot be read becomes one line saying so; nothing fails.
func TestSessionEvidence_unreadablePartsFailSoft(t *testing.T) {
	got := SessionEvidence(SessionFacts{ID: "s", Role: "r"})
	for _, part := range []string{"started", "transcript last written", "close reason", "exit facts", "failure signature", "last assistant message", "last tool call"} {
		if !strings.Contains(got, "- "+part+": not available\n") {
			t.Errorf("%s must be one 'not available' line:\n%s", part, got)
		}
	}
	if !strings.Contains(SessionEvidence(SessionFacts{LastToolName: "Read"}), "not known whether it returned") {
		t.Error("an unknown return state is said so")
	}
}

func TestWorkEvidence_boundsAndNotes(t *testing.T) {
	w := parknote.Work{Path: "/wt", Branch: "drain/w-1", Ahead: 25, AheadKnown: true, Dirty: "no", FilesTotal: 60}
	for i := 0; i < parknote.MaxSubjects; i++ {
		w.Commits = append(w.Commits, fmt.Sprintf("subject %d", i))
	}
	for i := 0; i < parknote.MaxFiles; i++ {
		w.Files = append(w.Files, fmt.Sprintf("f%d.go", i))
	}
	got := WorkEvidence(parknote.Evidence{Works: []parknote.Work{w}, Primary: "main"})
	for _, want := range []string{"worktree /wt (branch drain/w-1): 25 commit(s) ahead of main", "commit: subject 19", "file: f49.go", "and 5 more", "and 10 more"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "subject 20") || strings.Contains(got, "f50.go") {
		t.Errorf("lists are cut at their bounds:\n%s", got)
	}
	noted := parknote.Work{Branch: "b", CommitsNote: "x", FilesNote: "y"}
	got = WorkEvidence(parknote.Evidence{Works: []parknote.Work{noted}, Primary: "main", Problems: []string{"worktree list failed"}})
	for _, want := range []string{"commit subjects: not available", "changed files: not available", "(not determined: worktree list failed)"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if got := WorkEvidence(parknote.Evidence{Searched: []string{"/repo"}}); !strings.Contains(got, "none found (searched: /repo)") {
		t.Errorf("empty evidence: %q", got)
	}
}

func TestRenderStopBody_requiredPartsAndUnknownCause(t *testing.T) {
	if _, err := renderStopBody("nope", Issue{ID: "x"}, StopContent{}, nil); err == nil {
		t.Error("unknown cause")
	}
	if _, err := renderStopBody(CauseSessionDied, Issue{ID: "x"}, StopContent{Evidence: "e"}, nil); err == nil || !strings.Contains(err.Error(), "work preserved at") {
		t.Errorf("a fault needs its work part: %v", err)
	}
	if _, err := renderStopBody(CauseSplitUnsplittable, Issue{ID: "x"}, StopContent{}, nil); err != nil {
		t.Errorf("a question needs no evidence, and its options are optional in the helper's layout: %v", err)
	}
	if _, err := renderBody("action", bodyParts{}); err == nil {
		t.Error("only fault and question are rendered")
	}
}
