package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cutover"
)

// captureStd runs fn with os.Stdout and os.Stderr redirected and returns both.
func captureStd(t *testing.T, fn func()) (stdout, stderr string) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	ro, wo, _ := os.Pipe()
	re, we, _ := os.Pipe()
	os.Stdout, os.Stderr = wo, we
	defer func() { os.Stdout, os.Stderr = oldOut, oldErr }()
	fn()
	_ = wo.Close()
	_ = we.Close()
	o, _ := io.ReadAll(ro)
	e, _ := io.ReadAll(re)
	return string(o), string(e)
}

// The hook process reports a time for each of its six phases on stderr, the
// verdict event carries the times known when it is written, and the verdict on
// stdout is the one the engine reaches.
func TestHandlePreToolUse_PhaseTimes(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", stateDir)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	t.Setenv(cutover.EnvVar, "")

	hookTimes = newPhaseTimes()
	stdout, stderr := captureStd(t, func() {
		handlePreToolUse(cutoverHookInput("PreToolUse", "tu-timing", "git status"))
		hookTimes.finish()
	})

	// Verdict unchanged: exactly one line of the engine's allow for this call.
	var out struct {
		Hook struct {
			Decision string `json:"permissionDecision"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(stdout)), &out); err != nil {
		t.Fatalf("stdout %q is not one JSON verdict: %v", stdout, err)
	}
	if out.Hook.Decision != "allow" {
		t.Fatalf("verdict = %q, want allow (stdout %q)", out.Hook.Decision, stdout)
	}

	// stderr: one timing line with all six phases, non-decreasing in order.
	var line string
	for _, l := range strings.Split(stderr, "\n") {
		if strings.HasPrefix(l, timingStderrPrefix) {
			line = l
		}
	}
	if line == "" {
		t.Fatalf("no timing line on stderr: %q", stderr)
	}
	for _, k := range phaseOrder {
		if !strings.Contains(line, " "+k+"=") {
			t.Errorf("timing line %q lacks phase %q", line, k)
		}
	}
	snap := hookTimes.snapshot()
	prev := -1.0
	for _, k := range phaseOrder {
		v, ok := snap[k].(float64)
		if !ok {
			t.Fatalf("phase %q missing from snapshot %v", k, snap)
		}
		if v < prev {
			t.Errorf("phase %q = %v before the previous phase (%v)", k, v, prev)
		}
		prev = v
	}

	// The verdict event carries start and verdict_written, and not the later phases.
	files, _ := filepath.Glob(filepath.Join(stateDir, "claude-tool-tracker", "events", "*.jsonl"))
	if len(files) != 1 {
		t.Fatalf("event files = %v, want 1", files)
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	found := false
	for sc.Scan() {
		var ev struct {
			Kind string `json:"kind"`
			Data struct {
				Timing map[string]float64 `json:"timing_ms"`
			} `json:"data"`
		}
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			t.Fatal(err)
		}
		if ev.Kind != "ceta.verdict" {
			continue
		}
		found = true
		for _, k := range []string{phaseStart, phaseVerdictWritten} {
			if _, ok := ev.Data.Timing[k]; !ok {
				t.Errorf("verdict event timing_ms lacks %q: %v", k, ev.Data.Timing)
			}
		}
		if _, ok := ev.Data.Timing[phaseExit]; ok {
			t.Errorf("verdict event carries exit, which falls after it: %v", ev.Data.Timing)
		}
	}
	if !found {
		t.Fatal("no ceta.verdict event written")
	}
}
