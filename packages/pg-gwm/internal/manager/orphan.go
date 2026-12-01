package manager

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/phillipgreenii/pg-gwm/internal/state"
)

// A lease client killed with SIGKILL cannot stop the git it started: that git
// runs in its own process group and carries on with no owner. The creator of a
// worktree is alive exactly while some command holds the worktree's operation
// hold (a flock that dies with its holder), so a record in a creation status
// whose hold is free was abandoned. The orphaned git is then found in the
// process table: it is a process group leader whose arguments are
// "worktree add ... <the worktree path>".

// orphanGrace is how long an orphaned git gets after SIGTERM before SIGKILL.
const orphanGrace = 5 * time.Second

// creatorDead reports whether w is a record in a creation status (or broken)
// that no command holds, so whoever made it is gone. A hold that cannot be
// probed counts as held.
func (m *Manager) creatorDead(ctx context.Context, w state.Worktree) bool {
	switch w.Status {
	case state.Preparing, state.Creating, state.Reclaiming, state.Broken:
	default:
		return false
	}
	held, err := m.Store.OpHeld(ctx, w.ID)
	return err == nil && !held
}

type procRow struct {
	pid, pgid int
	args      string
}

// listProcs is the process table; a variable so a test can answer it.
var listProcs = func(ctx context.Context) ([]procRow, error) {
	out, err := exec.CommandContext(ctx, "ps", "-axo", "pid=,pgid=,command=").Output()
	if err != nil {
		return nil, err
	}
	var rows []procRow
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		pid, e1 := strconv.Atoi(f[0])
		pgid, e2 := strconv.Atoi(f[1])
		if e1 != nil || e2 != nil {
			continue
		}
		rows = append(rows, procRow{pid: pid, pgid: pgid, args: strings.Join(f[2:], " ")})
	}
	return rows, nil
}

// orphanCreates returns the process groups of running "git worktree add"
// commands that name path.
func orphanCreates(ctx context.Context, path string) []int {
	rows, err := listProcs(ctx)
	if err != nil {
		return nil
	}
	var groups []int
	for _, r := range rows {
		if r.pid != r.pgid || r.pid == syscall.Getpid() {
			continue
		}
		padded := " " + r.args + " "
		if strings.Contains(padded, " worktree add ") && strings.Contains(padded, " "+path+" ") {
			groups = append(groups, r.pgid)
		}
	}
	return groups
}

func groupAlive(pgid int) bool { return syscall.Kill(-pgid, 0) == nil }

// killOrphanCreate stops a git creating the worktree at path whose creator is
// dead: SIGTERM to its process group, SIGKILL after orphanGrace. It reports
// whether it found one. The caller has established that no command holds the
// worktree.
func (m *Manager) killOrphanCreate(ctx context.Context, path string) bool {
	groups := orphanCreates(ctx, path)
	for _, g := range groups {
		_ = syscall.Kill(-g, syscall.SIGTERM)
	}
	deadline := time.Now().Add(orphanGrace)
	for _, g := range groups {
		for groupAlive(g) && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		if groupAlive(g) {
			_ = syscall.Kill(-g, syscall.SIGKILL)
		}
	}
	return len(groups) > 0
}
