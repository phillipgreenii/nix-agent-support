//go:build integration

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// This file is the opt-in integration tier of run: it builds the real binary
// with the pgaatest registry seam (the production binary reads the registry
// only from beside its own store path), points it at a fixture registry and
// runs it against real child processes. It runs only through
// integration-checks.pg-connector-integration-tests.

// storeBash returns a bash whose real path is inside the nix store, because run
// refuses an argv[0] outside it. A host without one cannot run this test.
func storeBash(t *testing.T) string {
	t.Helper()
	p, err := osexec.LookPath("bash")
	if err != nil {
		t.Fatalf("no bash on PATH: %v", err)
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(real, storeRoot+"/") {
		t.Skipf("bash %s is not inside %s; run through the nix gate", real, storeRoot)
	}
	return real
}

func buildTestBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "pg-attention-actions")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	out, err := osexec.CommandContext(ctx, "go", "build", "-tags", "pgaatest", "-o", bin, ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

type runResultSet struct {
	code   int
	stdout string
	stderr string
	audit  []auditLine
}

func runCLI(t *testing.T, bin, reg, state string, args ...string) runResultSet {
	t.Helper()
	cmd := osexec.CommandContext(context.Background(), bin, args...)
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.Getenv("HOME"),
		"PG_ATTENTION_ACTIONS_TEST_REGISTRY=" + reg,
		"XDG_STATE_HOME=" + state,
	}
	var o, e bytes.Buffer
	cmd.Stdout, cmd.Stderr = &o, &e
	err := cmd.Run()
	code := 0
	if err != nil {
		var ee *osexec.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("running %s: %v", bin, err)
		}
		code = ee.ExitCode()
	}
	return runResultSet{code: code, stdout: o.String(), stderr: e.String(), audit: readRealAudit(t, state)}
}

func readRealAudit(t *testing.T, state string) []auditLine {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(state, "pg-attention-actions", "runs.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var lines []auditLine
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var a auditLine
		if err := json.Unmarshal([]byte(l), &a); err != nil {
			t.Fatalf("audit line %q: %v", l, err)
		}
		lines = append(lines, a)
	}
	return lines
}

func TestRunRealChildTimeoutMetacharactersAndAudit(t *testing.T) {
	bash := storeBash(t)
	bin := buildTestBinary(t)
	work := t.TempDir()
	argvOut := filepath.Join(work, "argv.txt")
	meta := "a;b $(touch " + filepath.Join(work, "pwned") + ") `id` 'q' \"d\" * | > &"

	reg := map[string]any{
		"schema_version": 1,
		"actions": []map[string]any{
			{
				"id": "sleeper", "label": "Sleeper", "agent": "allowed", "timeout_seconds": 1,
				"argv": []string{bash, "-c", "sleep 30"},
			},
			{
				"id": "meta", "label": "Metacharacters", "agent": "allowed",
				"argv": []string{bash, "-c", `printf '%s\n' "$#" "$1" > "$2"`, "child", meta, argvOut},
			},
			{
				"id": "seven", "label": "Exit seven", "agent": "allowed",
				"argv": []string{bash, "-c", "exit 7"},
			},
		},
	}
	b, err := json.Marshal(reg)
	if err != nil {
		t.Fatal(err)
	}
	regPath := filepath.Join(work, "actions.json")
	if err := os.WriteFile(regPath, b, 0o644); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(work, "state")

	t.Run("sleeping child is killed after the 1 s timeout", func(t *testing.T) {
		began := time.Now()
		r := runCLI(t, bin, regPath, state, "run", "sleeper")
		if elapsed := time.Since(began); elapsed < time.Second || elapsed > 20*time.Second {
			t.Fatalf("run took %v, want about 1 s", elapsed)
		}
		if r.code != exitTimeout {
			t.Fatalf("exit %d, want %d; stderr %q", r.code, exitTimeout, r.stderr)
		}
		a := lastAudit(t, r.audit, "sleeper")
		if a.Outcome != outcomeTimeout || a.Human || a.Exit == nil || *a.Exit != exitTimeout {
			t.Fatalf("audit %+v", a)
		}
		if a.DurationMS < 900 || a.DurationMS > 20000 {
			t.Fatalf("duration_ms %d, want about 1000", a.DurationMS)
		}
	})

	t.Run("shell metacharacters reach the child as one literal argument", func(t *testing.T) {
		r := runCLI(t, bin, regPath, state, "run", "meta")
		if r.code != 0 {
			t.Fatalf("exit %d; stderr %q", r.code, r.stderr)
		}
		got, err := os.ReadFile(argvOut)
		if err != nil {
			t.Fatal(err)
		}
		if want := "2\n" + meta + "\n"; string(got) != want {
			t.Fatalf("child saw %q, want %q", got, want)
		}
		if _, err := os.Stat(filepath.Join(work, "pwned")); err == nil {
			t.Fatal("the metacharacters were interpreted by a shell")
		}
		a := lastAudit(t, r.audit, "meta")
		if a.Outcome != outcomeRan || a.Exit == nil || *a.Exit != 0 {
			t.Fatalf("audit %+v", a)
		}
	})

	t.Run("the audit line matches the real exit status", func(t *testing.T) {
		r := runCLI(t, bin, regPath, state, "run", "seven")
		if r.code != 7 {
			t.Fatalf("exit %d, want 7; stderr %q", r.code, r.stderr)
		}
		a := lastAudit(t, r.audit, "seven")
		if a.Outcome != outcomeRan || a.Exit == nil || *a.Exit != 7 || a.Client != "cli" {
			t.Fatalf("audit %+v", a)
		}
	})
}

func lastAudit(t *testing.T, lines []auditLine, id string) auditLine {
	t.Helper()
	for i := len(lines) - 1; i >= 0; i-- {
		if lines[i].ActionID == id {
			return lines[i]
		}
	}
	t.Fatalf("no audit line for %q in %+v", id, lines)
	return auditLine{}
}
