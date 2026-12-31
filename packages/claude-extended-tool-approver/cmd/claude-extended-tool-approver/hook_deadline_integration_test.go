//go:build integration

// Hook-mode tests of the two time bounds on the hook process: the post-verdict
// watchdog (the verdict is on stdout and the process ends shortly after, however
// stalled the work behind it is) and the pre-verdict deadline (a stalled evaluation
// is answered for, not left to the hook timeout). They exec the COMPILED binary and
// stall it with a FIFO that has no reader in place of a file the binary already
// opens; no test-only switch exists in the binary.
//
//   - after the verdict: the tool-events file for the session is a FIFO, so the
//     append-mode open blocks;
//   - before the verdict: the user settings file the sandbox detection reads after
//     the payload is parsed and before the verdict is written is a FIFO, so the read
//     blocks. (Standard input cannot serve: the payload is read from it first.)
//
// The bounds are the package defaults: 2s from process start to the verdict, 1s
// from the verdict to exit; the hook timeout they protect is 5s.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

// hookTimeout is Claude Code's hook timeout; the process must be gone well before it.
const hookTimeout = 5 * time.Second

// runStalledHook runs the compiled hook with payload on stdin and the given
// extra environment, killing it at hookTimeout. It returns what it wrote and how
// long it lived; killed reports that the kill was needed (the process outlived the
// timeout).
func runStalledHook(t *testing.T, payload preToolUsePayload, env []string) (stdout, stderr string, elapsed time.Duration, killed bool) {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	bin := testBinary(t) // build before the clock starts
	ctx, cancel := context.WithTimeout(context.Background(), hookTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin)
	cmd.Env = env
	cmd.Stdin = bytes.NewReader(body)
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	cmd.WaitDelay = time.Second
	start := time.Now()
	runErr := cmd.Run()
	elapsed = time.Since(start)
	killed = ctx.Err() != nil
	if runErr != nil && !killed {
		t.Fatalf("hook exited with error: %v\nstderr: %s", runErr, se.String())
	}
	t.Logf("elapsed=%v killed=%t\n  stdout: %s\n  stderr: %s", elapsed, killed, strings.TrimSpace(so.String()), strings.TrimSpace(se.String()))
	return so.String(), se.String(), elapsed, killed
}

func mkfifo(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatalf("mkfifo %s: %v", path, err)
	}
}

func decodeOut(t *testing.T, stdout string) hookRun {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(bytes.TrimSpace([]byte(stdout)), &out); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\nstdout: %q", err, stdout)
	}
	return hookRun{out: out, stdout: stdout}
}

// TestHookDeadline_StalledTailAfterVerdictStillDeliversVerdict: the events file is a
// FIFO nobody reads, so the event write blocks after the verdict is out. The verdict
// must already be on stdout and the process must be gone (watchdog, status 0) well
// before the hook timeout.
func TestHookDeadline_StalledTailAfterVerdictStillDeliversVerdict(t *testing.T) {
	home := t.TempDir()
	state := filepath.Join(home, ".local", "state")
	p := bashPayload(secretCWD, "default", "ls /srv/work/project")
	mkfifo(t, filepath.Join(state, "claude-tool-tracker", "events", "tool-events."+p.SessionID+".ceta.jsonl"))

	env := hermeticEnv(t, "HOME="+home, "XDG_STATE_HOME="+state)
	stdout, stderr, elapsed, killed := runStalledHook(t, p, env)

	if killed {
		t.Fatalf("process outlived the %v hook timeout: the tail after the verdict is unbounded", hookTimeout)
	}
	run := decodeOut(t, stdout)
	if got := run.decision(); got != "allow" {
		t.Errorf("permissionDecision = %q, want allow (stdout: %s)", got, stdout)
	}
	if !strings.Contains(stderr, "post-verdict watchdog fired") {
		t.Errorf("watchdog marker missing: the stall did not reach the watchdog\nstderr: %s", stderr)
	}
	// Verdict plus the 1s watchdog, with slack for a loaded host, well under 5s.
	if elapsed > 4*time.Second {
		t.Errorf("process lived %v, want under 4s", elapsed)
	}
}

// TestHookDeadline_StalledBeforeVerdictIsAnsweredAtTheDeadline: the user settings
// file the sandbox detection reads before the verdict is a FIFO nobody writes, so the
// evaluation never reaches the verdict. The deadline answers: deny for an
// unattended session (the reason says the same call may be issued once more),
// the empty decision for an attended one.
func TestHookDeadline_StalledBeforeVerdictIsAnsweredAtTheDeadline(t *testing.T) {
	cases := []struct {
		name       string
		unattended bool
	}{
		{"unattended", true},
		{"attended", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			mkfifo(t, filepath.Join(home, ".claude", "settings.json"))
			env := hermeticEnv(t, "HOME="+home)
			if tc.unattended {
				env = append(env, hookio.AutonomousEnvVar+"=1")
			}
			p := bashPayload(secretCWD, "default", "ls /srv/work/project")
			stdout, stderr, elapsed, killed := runStalledHook(t, p, env)

			if killed {
				t.Fatalf("process outlived the %v hook timeout: nothing answered for the stalled evaluation", hookTimeout)
			}
			if !strings.Contains(stderr, "pre-verdict deadline fired") {
				t.Errorf("deadline marker missing: the stall did not reach the deadline\nstderr: %s", stderr)
			}
			if elapsed < 1500*time.Millisecond || elapsed > 4*time.Second {
				t.Errorf("answered after %v, want about the 2s deadline", elapsed)
			}
			line := strings.TrimSpace(stdout)
			if tc.unattended {
				run := decodeOut(t, stdout)
				if got := run.decision(); got != "deny" {
					t.Fatalf("permissionDecision = %q, want deny (stdout: %s)", got, stdout)
				}
				if strings.Contains(run.reason(), "Do not retry this call") {
					t.Errorf("reason must not forbid a retry:\n%s", run.reason())
				}
				return
			}
			if line != "{}" {
				t.Errorf("attended stdout = %q, want the empty decision {}", line)
			}
		})
	}
}
