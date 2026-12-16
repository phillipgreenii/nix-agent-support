//go:build integration

package main

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/phillipgreenii/ccpool/internal/clock"
	"github.com/phillipgreenii/ccpool/internal/session"
	"github.com/phillipgreenii/ccpool/internal/store"
	"github.com/phillipgreenii/ccpool/internal/tmux"
)

func groupGone(pgid int) bool {
	return errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH)
}

// A pane process that ignores SIGHUP (what tmux kill-session sends) and, in the
// second case, SIGTERM too, and runs a long child in its group: close MUST end
// the whole group and record which signal did it. Real tmux and real processes,
// so it sits behind the integration tag (V-4).
func TestClose_endsPaneProcessGroupThatIgnoresHangup(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	for _, tc := range []struct {
		name, script, want string
	}{
		{"SIGTERM", `trap "" HUP; sleep 300 & wait`, "SIGTERM"},
		{"SIGKILL", `trap "" HUP TERM; while :; do sleep 300; done`, "SIGKILL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			socket := "ccgrp-" + tc.name
			registerTmuxCleanup(t, socket)
			cl := tmux.NewClient(socket)
			st, err := store.Open(filepath.Join(t.TempDir(), "ccpool.db"), clock.Real{})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = st.Close() }()
			ctx := context.Background()
			if err := st.Insert(ctx, store.Session{ExternalID: "a", ClaudeSessionID: "u", State: store.Working, TmuxSession: "cc-a"}); err != nil {
				t.Fatal(err)
			}
			if err := cl.NewSession("cc-a", t.TempDir(), nil, []string{"sh", "-c", tc.script}); err != nil {
				t.Fatal(err)
			}
			pid, err := cl.PanePID("cc-a")
			if err != nil {
				t.Fatal(err)
			}
			time.Sleep(300 * time.Millisecond) // let the traps install
			svc := session.New(session.Deps{
				Tmux: cl, Store: st, Prefix: "cc-", Sleep: time.Sleep,
				KillGrace: time.Second, Now: time.Now,
			})
			if err := svc.Close(ctx, "a", false); err != nil {
				t.Fatalf("Close: %v", err)
			}
			if !groupGone(pid) {
				syscall.Kill(-pid, syscall.SIGKILL) //nolint:errcheck // cleanup of a failed run
				t.Fatalf("process group %d survived close", pid)
			}
			got, _, _ := st.GetMeta(ctx, "a", session.MetaCloseEnd)
			if got != tc.want {
				t.Errorf("%s = %q, want %q", session.MetaCloseEnd, got, tc.want)
			}
		})
	}
}

// Pool tmux servers read no user config, so a server exits once its last
// session is killed.
func TestPoolTmuxServerExitsWhenLastSessionKilled(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	socket := "ccgrp-exit"
	registerTmuxCleanup(t, socket)
	cl := tmux.NewClient(socket)
	if err := cl.NewSession("cc-a", t.TempDir(), nil, []string{"sleep", "300"}); err != nil {
		t.Fatal(err)
	}
	if !tmuxServerUp(socket) {
		t.Fatal("server should be up with a session")
	}
	if err := cl.KillSession("cc-a"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for tmuxServerUp(socket) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if tmuxServerUp(socket) {
		t.Fatal("tmux server still up after its last session was killed")
	}
}
