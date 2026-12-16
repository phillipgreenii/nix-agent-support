package session

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/phillipgreenii/ccpool/internal/store"
)

// How a closed session's pane process group ended, recorded on the session as
// the close_end metadata key.
const (
	closeEndExit    = "exit"    // the group was already gone after tmux teardown
	closeEndSIGTERM = "SIGTERM" // ended by SIGTERM
	closeEndSIGKILL = "SIGKILL" // survived SIGTERM for the grace; ended by SIGKILL

	// MetaCloseEnd is the session metadata key holding the outcome above.
	MetaCloseEnd = "close_end"

	defaultKillGrace = 15 * time.Second
	killPoll         = 100 * time.Millisecond
)

// PanePIDer is the optional Tmux capability to read a session's pane pid. A
// Tmux without it (test fakes) skips process-group teardown.
type PanePIDer interface {
	PanePID(name string) (int, error)
}

// Signaler delivers sig to every process of group pgid; sig 0 only probes.
type Signaler func(pgid int, sig syscall.Signal) error

func realSignal(pgid int, sig syscall.Signal) error { return syscall.Kill(-pgid, sig) }

func (s *Service) signal(pgid int, sig syscall.Signal) error {
	if s.d.Signal != nil {
		return s.d.Signal(pgid, sig)
	}
	return realSignal(pgid, sig)
}

// groupAlive reports whether any process of group pgid still exists.
func (s *Service) groupAlive(pgid int) bool {
	err := s.signal(pgid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// panePGID reads the pane pid BEFORE teardown (it is unreadable afterwards).
// tmux starts the pane as a session leader, so its pid is its group id. 0
// means unknown or unsafe to signal.
func (s *Service) panePGID(tmuxName string) int {
	pp, ok := s.d.Tmux.(PanePIDer)
	if !ok {
		return 0
	}
	pid, err := pp.PanePID(tmuxName)
	if err != nil || pid <= 1 || pid == os.Getpid() {
		return 0
	}
	if pg := syscall.Getpgrp(); pid == pg {
		return 0
	}
	return pid
}

// endGroup ends process group pgid: SIGTERM, a bounded grace, then SIGKILL, and
// reports which ended it. The group is confirmed gone before returning; an error
// means a process survived SIGKILL.
func (s *Service) endGroup(pgid int) (string, error) {
	if pgid <= 1 || !s.groupAlive(pgid) {
		return closeEndExit, nil
	}
	grace := s.d.KillGrace
	if grace <= 0 {
		grace = defaultKillGrace
	}
	_ = s.signal(pgid, syscall.SIGTERM)
	for waited := time.Duration(0); waited < grace; waited += killPoll {
		if !s.groupAlive(pgid) {
			return closeEndSIGTERM, nil
		}
		s.sleep(killPoll)
	}
	_ = s.signal(pgid, syscall.SIGKILL)
	for i := 0; i < 20; i++ {
		if !s.groupAlive(pgid) {
			return closeEndSIGKILL, nil
		}
		s.sleep(killPoll)
	}
	return closeEndSIGKILL, errors.New("process group survived SIGKILL")
}

// ProcInfo is one OS process carrying a ccpool launch marker.
type ProcInfo struct {
	PID, PGID  int
	ExternalID string // CCPOOL_EXTERNAL_ID from its environment
	Pool       string // CCPOOL_POOL ("" in default mode)
	Exe        string // the process's executable as ps printed it (argv[0])
}

// isTmuxExe reports whether exe names a tmux client or server. The pool's tmux
// server is forked from the first session's launch client without an exec, so
// its argv still carries that session's -e CCPOOL_EXTERNAL_ID=...; it is never
// a session's own process.
func isTmuxExe(exe string) bool {
	return strings.HasPrefix(filepath.Base(exe), "tmux")
}

// ProcLister enumerates processes that carry CCPOOL_EXTERNAL_ID.
type ProcLister func(ctx context.Context) ([]ProcInfo, error)

var (
	reExtID = regexp.MustCompile(`(?:^|\s)CCPOOL_EXTERNAL_ID=(\S+)`)
	rePool  = regexp.MustCompile(`(?:^|\s)CCPOOL_POOL=(\S+)`)
)

// ParsePSLine parses one `ps -axww -E -o pid=,pgid=,command=` line; ok is false
// when the process does not carry CCPOOL_EXTERNAL_ID.
func ParsePSLine(line string) (ProcInfo, bool) {
	f := strings.Fields(line)
	if len(f) < 3 {
		return ProcInfo{}, false
	}
	pid, err1 := strconv.Atoi(f[0])
	pgid, err2 := strconv.Atoi(f[1])
	m := reExtID.FindStringSubmatch(line)
	if err1 != nil || err2 != nil || m == nil {
		return ProcInfo{}, false
	}
	p := ProcInfo{PID: pid, PGID: pgid, ExternalID: m[1], Exe: f[2]}
	if pm := rePool.FindStringSubmatch(line); pm != nil {
		p.Pool = pm[1]
	}
	return p, true
}

// PSProcLister lists marked processes through ps(1), which on macOS and Linux
// appends each process's environment to its command with -E / e.
func PSProcLister(ctx context.Context) ([]ProcInfo, error) {
	out, err := exec.CommandContext(ctx, "ps", "-axww", "-E", "-o", "pid=,pgid=,command=").Output()
	if err != nil {
		return nil, err
	}
	var procs []ProcInfo
	for _, ln := range strings.Split(string(out), "\n") {
		if p, ok := ParsePSLine(ln); ok {
			procs = append(procs, p)
		}
	}
	return procs, nil
}

// sweepOrphans ends the process groups of claude sessions that ccpool closed (or
// whose row is gone) yet whose processes survived: a close that left a REPL
// hung on a background task. A group is left alone when its session's tmux
// session is live, when it belongs to another pool, or when it is ccpool's own.
// Best effort: failures are logged, never fatal. Returns how many groups ended.
func (s *Service) sweepOrphans(ctx context.Context) int {
	if s.d.Procs == nil {
		return 0
	}
	procs, err := s.d.Procs(ctx)
	if err != nil {
		slog.Warn("ccpool: orphan sweep: list processes", "err", err)
		return 0
	}
	self, selfPG := os.Getpid(), syscall.Getpgrp()
	// A group holding a tmux process is the pool's terminal server (or a
	// client), never an orphaned session: signaling it would end every live
	// session on that server.
	tmuxGroups := map[int]bool{}
	for _, p := range procs {
		if isTmuxExe(p.Exe) {
			tmuxGroups[p.PGID] = true
		}
	}
	ended := map[int]bool{}
	n := 0
	for _, p := range procs {
		if tmuxGroups[p.PGID] {
			continue
		}
		if p.PGID <= 1 || p.PID == self || p.PGID == selfPG || ended[p.PGID] {
			continue
		}
		if (s.d.PoolPath != "" || p.Pool != "") && p.Pool != s.d.PoolPath {
			continue
		}
		if s.d.Tmux.HasSession(TmuxName(s.d.Prefix, p.ExternalID)) {
			continue
		}
		row, ok, err := s.d.Store.GetByExternalID(ctx, p.ExternalID)
		if err != nil || (ok && !closedRow(row)) {
			continue // unknown, or a dead-but-resumable row that was never closed
		}
		ended[p.PGID] = true
		how, err := s.endGroup(p.PGID)
		if err != nil {
			slog.Warn("ccpool: orphan sweep: group survived", "pgid", p.PGID, "external_id", p.ExternalID, "err", err)
			continue
		}
		slog.Info("ccpool: orphan sweep ended process group", "pgid", p.PGID, "external_id", p.ExternalID, "end", how)
		n++
	}
	return n
}

func closedRow(r store.Session) bool { return r.CloseReason != "" || r.ClosedAt != 0 }
