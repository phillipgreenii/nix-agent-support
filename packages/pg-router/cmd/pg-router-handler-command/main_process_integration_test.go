//go:build integration

package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/phillipgreenii/pg-router/api/participant"
)

// runAdapter starts the test binary as the adapter with a request on stdin.
func runAdapter(t *testing.T, args []string, stdin string) (*exec.Cmd, *bytes.Buffer) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], args...)
	// A private state directory: the adapter keeps its per-event dispatch locks
	// there, and the developer's real one is shared with every concurrent run.
	cmd.Env = append(os.Environ(), "PG_ROUTER_HANDLER_COMMAND_TEST_RUN=1", "XDG_STATE_HOME="+t.TempDir())
	cmd.Dir = t.TempDir()
	cmd.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout = &out
	return cmd, &out
}

// TestProcess_DispatchAndValidateOverTheRealWire runs the adapter as a process:
// a real dispatch whose argv exits 0, the same with exit 9, and a validate.
func TestProcess_DispatchAndValidateOverTheRealWire(t *testing.T) {
	ev := eventWith(map[string]any{"id": "b-1"})
	cases := []struct {
		name, sub string
		req       string
		wantExit  int
	}{
		{"dispatch ok", "dispatch", request(t, ev, "r", cmdConfig("/bin/sh", "-c", ":"), true), participant.ExitOK},
		{"dispatch busy", "dispatch", request(t, ev, "r", cmdConfig("/bin/sh", "-c", "exit 9"), true), participant.ExitBusy},
		{"validate", "validate", request(t, nil, "r", cmdConfig("/bin/sh", "-c", ":"), true), participant.ExitOK},
		{"postStartup", "postStartup", request(t, nil, "r", nil, true), participant.ExitOK},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cmd, out := runAdapter(t, []string{c.sub}, c.req)
			err := cmd.Run()
			got := 0
			if ee, ok := err.(*exec.ExitError); ok {
				got = ee.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			if got != c.wantExit {
				t.Fatalf("exit = %d, want %d; stdout %s", got, c.wantExit, out)
			}
			if out.Len() == 0 {
				t.Fatal("no reply on stdout")
			}
		})
	}
}

// TestProcess_TermKillsThePayloadGroup: a TERM sent to the adapter cancels the
// dispatch context, so the payload's whole process group goes with it and no
// orphan is left behind.
func TestProcess_TermKillsThePayloadGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "sleep.pid")
	cfg := cmdConfig("/bin/sh", "-c", toolPath(t, "sleep")+` 600 & echo $! > "`+pidFile+`"; wait`)
	req := request(t, eventWith(map[string]any{"id": "b-1"}), "r", cfg, true)
	cmd, out := runAdapter(t, []string{"dispatch"}, req)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	pid := waitPid(t, pidFile)

	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	select {
	case err := <-waited:
		if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != participant.ExitError {
			t.Fatalf("adapter ended with %v, want exit %d; stdout %s", err, participant.ExitError, out)
		}
	case <-ctx.Done():
		t.Fatal("the adapter did not exit after TERM")
	}
	waitGone(t, pid, "sleep child")
}
