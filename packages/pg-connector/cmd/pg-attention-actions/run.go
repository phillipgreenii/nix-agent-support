package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	osexec "os/exec"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/attentionactions"
)

// Exit statuses of run when the child did not run (or timed out).
const (
	exitNoTerminal = 3
	exitDeclined   = 4
	exitHumanOnly  = 5
	exitInClaude   = 6
	exitTimeout    = 124
)

// Outcome values of a run, as the audit line records them.
const (
	outcomeRan      = "ran"
	outcomeDeclined = "declined"
	outcomeTimeout  = "timeout"
	outcomeRefused  = "refused"
)

// runOutcome is what run decided, for the audit and notification layers.
type runOutcome struct {
	Outcome string // ran, declined, timeout or refused
	Reason  string // set for refused
	Exit    *int   // the child's status when it ran, else nil
	Status  int    // run's own exit status
	Start   time.Time
	End     time.Time
}

// runSpec is what the runner is asked to execute. Argv[0] is an absolute path
// executed directly, with no PATH lookup. Timeout is counted from the moment
// the child starts; zero means no timeout.
type runSpec struct {
	Argv    []string
	Env     []string
	Dir     string
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
	Timeout time.Duration
}

// runResult is what the runner reports back.
type runResult struct {
	ExitCode int // the child's status; 128+n for a signal death
	TimedOut bool
	Start    time.Time
	End      time.Time
}

// childRunner runs one child. An error means the child could not be started.
type childRunner func(spec runSpec) (runResult, error)

// terminal is the seam for /dev/tty. Open fails when there is no terminal.
type terminal interface {
	Open() (io.ReadWriteCloser, error)
}

// runDeps holds everything run reads from the machine, so tests can inject it.
type runDeps struct {
	runner    childRunner
	term      terminal
	lookupEnv func(string) (string, bool)
	account   func() (username, home string, err error)
	tmpDir    func() string
	storeRoot string
	isFile    func(path string) bool
	now       func() time.Time
	// stateDir returns the audit directory; nil or "" disables the record.
	stateDir func() string
	notify   notifyFunc
	// isTerminal reports whether a writer is a terminal; nil means no.
	isTerminal func(io.Writer) bool
}

func defaultRunDeps() runDeps {
	return runDeps{
		runner:     osRunner,
		term:       devTTY{},
		lookupEnv:  os.LookupEnv,
		account:    currentAccount,
		tmpDir:     systemTmpDir,
		storeRoot:  storeRoot,
		isFile:     isRegularFile,
		now:        time.Now,
		stateDir:   defaultStateDir,
		notify:     execNotify,
		isTerminal: fileIsTerminal,
	}
}

type devTTY struct{}

func (devTTY) Open() (io.ReadWriteCloser, error) {
	return os.OpenFile("/dev/tty", os.O_RDWR, 0)
}

func currentAccount() (string, string, error) {
	u, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil {
		return "", "", err
	}
	return u.Username, u.HomeDir, nil
}

// systemTmpDir returns the per-user temporary directory of the system, never
// the caller's TMPDIR: darwin asks getconf with an empty environment.
func systemTmpDir() string {
	if _, err := os.Stat("/usr/bin/getconf"); err == nil {
		cmd := osexec.CommandContext(context.Background(), "/usr/bin/getconf", "DARWIN_USER_TEMP_DIR")
		cmd.Env = []string{}
		if out, err := cmd.Output(); err == nil {
			if d := strings.TrimRight(strings.TrimSpace(string(out)), "/"); d != "" {
				return d
			}
		}
	}
	return "/tmp"
}

func isRegularFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular()
}

// osRunner executes the child in its own process group so a timeout kills
// the whole group.
func osRunner(spec runSpec) (runResult, error) {
	cmd := osexec.CommandContext(context.Background(), spec.Argv[0], spec.Argv[1:]...)
	cmd.Env = spec.Env
	cmd.Dir = spec.Dir
	cmd.Stdin = spec.Stdin
	cmd.Stdout = spec.Stdout
	cmd.Stderr = spec.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	res := runResult{Start: time.Now()}
	if err := cmd.Start(); err != nil {
		return runResult{}, err
	}
	res.Start = time.Now()
	ctx := context.Background()
	cancel := func() {}
	if spec.Timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, spec.Timeout)
	}
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var werr error
	select {
	case werr = <-done:
	case <-ctx.Done():
		res.TimedOut = true
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		werr = <-done
	}
	res.End = time.Now()
	res.ExitCode = exitCodeOf(cmd, werr)
	return res, nil
}

func exitCodeOf(cmd *osexec.Cmd, err error) int {
	if err == nil {
		return 0
	}
	var ee *osexec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		return ee.ExitCode()
	}
	return 1
}

// childEnv builds the child's allowlisted environment (design section 7).
func childEnv(a attentionactions.Action, human, haveTTY bool, d runDeps, username, home string) []string {
	m := map[string]string{
		"HOME":            home,
		"USER":            username,
		"LOGNAME":         username,
		"PATH":            "/etc/profiles/per-user/" + username + "/bin:/run/current-system/sw/bin:/usr/bin:/bin:/usr/sbin:/sbin",
		"TMPDIR":          d.tmpDir(),
		"XDG_CONFIG_HOME": filepath.Join(home, ".config"),
		"XDG_STATE_HOME":  filepath.Join(home, ".local", "state"),
		"XDG_CACHE_HOME":  filepath.Join(home, ".cache"),
		"XDG_DATA_HOME":   filepath.Join(home, ".local", "share"),
		"LANG":            "C.UTF-8",
	}
	if human && haveTTY {
		if t, ok := d.lookupEnv("TERM"); ok {
			m["TERM"] = t
		}
	}
	for k, v := range a.Env {
		m[k] = v
	}
	if human && a.Agent == attentionactions.AgentHumanOnly {
		for _, name := range a.PassEnv {
			if v, ok := d.lookupEnv(name); ok {
				m[name] = v
			}
		}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	env := make([]string, 0, len(keys))
	for _, k := range keys {
		env = append(env, k+"="+m[k])
	}
	return env
}

// validStoreArgv0 reports whether p is an absolute path inside the store root
// that names an existing regular file.
func validStoreArgv0(p string, d runDeps) bool {
	if !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return false
	}
	if !strings.HasPrefix(p, strings.TrimRight(d.storeRoot, "/")+"/") {
		return false
	}
	return d.isFile(p)
}

func refuse(status int, reason string) runOutcome {
	return runOutcome{Outcome: outcomeRefused, Reason: reason, Status: status}
}

// runAction decides and, when allowed, runs one action. Output of the child
// goes to stdout and stderr; prompts go to the terminal only.
func runAction(a attentionactions.Action, human bool, d runDeps, stdout, stderr io.Writer) runOutcome {
	if !human && a.Agent == attentionactions.AgentHumanOnly {
		return refuse(exitHumanOnly, "human_only action run without --human")
	}
	if !human && a.Confirm {
		return refuse(exitNoTerminal, "confirm action run without --human")
	}
	if human {
		if _, set := d.lookupEnv("CLAUDECODE"); set {
			return refuse(exitInClaude, "--human inside a Claude Code session")
		}
	}
	if len(a.Argv) == 0 || !validStoreArgv0(a.Argv[0], d) {
		return refuse(exitUsage, "argv[0] is not an existing absolute store path")
	}
	username, home, err := d.account()
	if err != nil || username == "" || home == "" {
		return refuse(exitUsage, "cannot determine the current account")
	}

	var tty io.ReadWriteCloser
	if human && (a.Confirm || a.RequiresInteractive) {
		tty, err = d.term.Open()
		if err != nil {
			return refuse(exitNoTerminal, "no terminal for a confirm or interactive action")
		}
		defer func() { _ = tty.Close() }()
	}
	if human && a.Confirm {
		fmt.Fprintf(tty, "Run %q? [y/N] ", a.Label)
		line, _ := bufio.NewReader(tty).ReadString('\n')
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes":
		default:
			return runOutcome{Outcome: outcomeDeclined, Status: exitDeclined}
		}
	}

	spec := runSpec{
		Argv:   a.Argv,
		Env:    childEnv(a, human, tty != nil, d, username, home),
		Dir:    home,
		Stdout: stdout,
		Stderr: stderr,
	}
	if a.RequiresInteractive {
		spec.Stdin = tty // an interactive action has no timeout
	} else {
		t := a.TimeoutSeconds
		if t <= 0 {
			t = attentionactions.DefaultTimeoutSeconds
		}
		spec.Timeout = time.Duration(t) * time.Second
	}
	res, err := d.runner(spec)
	if err != nil {
		return refuse(exitUsage, "cannot start the command: "+err.Error())
	}
	out := runOutcome{Start: res.Start, End: res.End}
	if res.TimedOut {
		out.Outcome, out.Status = outcomeTimeout, exitTimeout
		return out
	}
	code := res.ExitCode
	out.Outcome, out.Exit, out.Status = outcomeRan, &code, code
	return out
}

// describe renders the one-line outcome printed on stderr.
func (o runOutcome) describe(label string) string {
	switch o.Outcome {
	case outcomeRan:
		return fmt.Sprintf("%s: ran, exit %d", label, *o.Exit)
	case outcomeTimeout:
		return fmt.Sprintf("%s: killed at the timeout", label)
	case outcomeDeclined:
		return fmt.Sprintf("%s: declined", label)
	}
	return fmt.Sprintf("%s: refused: %s", label, o.Reason)
}
