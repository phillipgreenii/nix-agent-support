package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/control"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/supervisor"
	"github.com/phillipgreenii/x/exitcode"
	"github.com/phillipgreenii/x/osdirs"
)

const statusHelp = `pg-assistants status: show each assistant's state.

usage: pg-assistants status [--json] [--check] [--config PATH]

Reads <state dir>/status.json, which the daemon rewrites at least every 15
seconds and after every supervision pass, so it is never much over a minute
old. It prints a header (the daemon's pid, uptime, heartbeat age and config
hash, any config problems, the account's usage blocks), then one row per
assistant: ID STATE CONTEXT READ NOTE, and a row with the state "orphan, will
be stopped" for each session nothing supervises.

  STATE    what the session is doing: running, stopping (nudged, interrupted,
           killed, exit asked, or a message owed), starting, stopped with its
           next start, held (account usage, crash, no directory, orphan in directory), disabled,
           not supervised, orphan, or "no update 4m" for a row whose
           supervision loop has been silent for longer than its supervision
           interval + grace.kill + 60s
  CONTEXT  how full the context is, with its limit: 41% of 222k
  READ     how old that reading is; "(stale)" after three supervision
           intervals without a new one
  NOTE     the first of: the config error, the silent loop, an owed message,
           IDLE, the hint, a failing usage call, the last error, then what
           the state needs said (a nudge sent, a hold, the last exit)

  --json    print the status file as it is
  --check   the health probe: print one line and exit 3 when the file is
            missing or over 2 minutes old (the daemon is down), 5 when
            degraded (a config error or problem, a hint, a row silent past
            its bound, a crash backoff, an orphan session, a message owed
            for five attempts, or a usage call failing for 5 minutes), 0
            otherwise

When the file is over 2 minutes old, the STATE column is headed LAST SEEN, the
figures are those of the last write, and a warning on stderr names the launchd
job and its stderr log; so does a missing file. Without --check it exits 0.
7 when the configuration cannot be loaded, 2 on a usage error.
`

const (
	// staleAfter is how old the status file may be before the daemon counts
	// as down: it is written at least every 15 seconds. A file exactly this
	// old is not stale.
	staleAfter = 2 * time.Minute
	// stalledMargin is added to an assistant's supervision interval and
	// grace.kill (the longest a pass may hold a graceful stop) before its
	// loop counts as silent. It matches the supervisor's loop_silent event.
	stalledMargin = 60 * time.Second
	// usageFailingDegraded is how long a session's usage call must have been
	// failing for --check to call the daemon degraded.
	usageFailingDegraded = 5 * time.Minute
	// owedDegraded is the failed attempts to send a message from which
	// --check calls the row degraded.
	owedDegraded = 5
	// launchdLabel is the daemon's launchd job (the home-manager module).
	launchdLabel = "com.phillipg.pg-assistants-daemon"
	// hashPrefix is how much of the config hash the header shows.
	hashPrefix = 12
)

// status is `pg-assistants status`.
func (c *cli) status(args []string) int {
	flags := c.newFlagSet("status")
	asJSON := flags.Bool("json", false, "print the status file as it is")
	check := flags.Bool("check", false, "health probe: exit 3 when down, 5 when degraded")
	cfgPath := configFlag(flags)
	pos, code, done := c.parse(flags, args, statusHelp)
	if done {
		return code
	}
	if len(pos) != 0 {
		fmt.Fprintln(c.stderr, "usage: pg-assistants status [--json] [--check] [--config PATH]")
		return exitcode.Usage
	}
	cfg, code, ok := c.loadConfig("status", *cfgPath)
	if !ok {
		return code
	}
	now := time.Now()
	path := statusPath(cfg.Paths.StateDir)
	data, err := os.ReadFile(path)
	var st supervisor.Status
	if err == nil {
		st, err = supervisor.ParseStatus(path, data)
	}
	var down string // why the daemon looks down; empty when the file is fresh
	stale := false  // the file parsed but its heartbeat is over staleAfter old
	switch {
	case errors.Is(err, fs.ErrNotExist):
		down = path + " is missing"
	case err != nil:
		down = err.Error()
	case now.Sub(st.WrittenAt) > staleAfter:
		stale = true
		down = fmt.Sprintf("%s is %s old (limit %s)", path, age(now.Sub(st.WrittenAt)), age(staleAfter))
	}
	if *check {
		if *asJSON && err == nil {
			_, _ = c.stdout.Write(data)
		}
		return c.checkStatus(cfg, st, down, now, time.Local, !*asJSON)
	}
	switch {
	case stale:
		fmt.Fprintf(c.stderr, "pg-assistants status: WARNING: the daemon heartbeat is %s old (last written %s); the figures are from then, not live. Is the daemon running? %s\n",
			age(now.Sub(st.WrittenAt)), st.WrittenAt.In(time.Local).Format("15:04:05"), launchdHint())
	case down != "":
		fmt.Fprintf(c.stderr, "pg-assistants status: warning: %s; is the daemon running? %s\n", down, launchdHint())
	}
	if err != nil {
		return exitcode.OK
	}
	if *asJSON {
		_, _ = c.stdout.Write(data)
		return exitcode.OK
	}
	renderStatus(c.stdout, cfg, st, now, time.Local)
	return exitcode.OK
}

// launchdHint names the launchd job and the stderr log the home-manager
// module gives it ($XDG_STATE_HOME/pg-assistants-launchd/launchd-stderr.log).
func launchdHint() string {
	log := filepath.Join("$XDG_STATE_HOME", "pg-assistants-launchd", "launchd-stderr.log")
	if dir, err := osdirs.StateDir("pg-assistants-launchd"); err == nil {
		log = filepath.Join(dir, "launchd-stderr.log")
	}
	return fmt.Sprintf("see launchctl print gui/%d/%s and %s", os.Getuid(), launchdLabel, log)
}

// checkStatus is `status --check`: the exit code, and one line when line is set.
func (c *cli) checkStatus(cfg config.Config, st supervisor.Status, down string, now time.Time, loc *time.Location, line bool) int {
	say := func(format string, a ...any) {
		if line {
			fmt.Fprintf(c.stdout, format+"\n", a...)
		}
	}
	if down != "" {
		say("down: %s; %s", down, launchdHint())
		return exitcode.Unavailable
	}
	if reasons := degraded(cfg, st, loc); len(reasons) > 0 {
		say("degraded: %s", strings.Join(reasons, "; "))
		return exitcode.Degraded
	}
	running := 0
	for _, a := range st.Assistants {
		if a.Running {
			running++
		}
	}
	say("ok: %d assistants, %d running", len(st.Assistants), running)
	return exitcode.OK
}

// degraded lists what makes the daemon degraded: a global config problem, an
// assistant's config error, silent loop, message owed for five attempts,
// usage call failing for five minutes, hint or crash backoff, an orphan.
func degraded(cfg config.Config, st supervisor.Status, loc *time.Location) []string {
	var out []string
	if n := len(st.Daemon.ConfigProblems); n > 0 {
		out = append(out, fmt.Sprintf("%d config problems", n))
	}
	for _, a := range st.Assistants {
		switch {
		case a.ConfigError != "":
			out = append(out, a.ID+" config error")
		case stalledAt(cfg, st, a):
			out = append(out, a.ID+" stalled")
		case a.OwedRung != "" && a.OwedAttempts >= owedDegraded:
			out = append(out, fmt.Sprintf("%s: %s owed since %s (%d failed attempts)", a.ID,
				owedWhat(a), hhmm(a.OwedSince, loc), a.OwedAttempts))
		case a.Running && usageFailingFor(cfg, st, a) >= usageFailingDegraded:
			out = append(out, fmt.Sprintf("%s: usage failing for %s", a.ID, age(usageFailingFor(cfg, st, a))))
		case a.Hint != "":
			out = append(out, a.ID+": "+a.Hint)
		case a.WaitReason == "backoff":
			out = append(out, a.ID+" in crash backoff")
		}
	}
	for _, o := range orphanRows(st) {
		out = append(out, "orphan session "+o)
	}
	return out
}

// stalledAt reports whether a's loop had gone silent when the file was written.
func stalledAt(cfg config.Config, st supervisor.Status, a supervisor.AssistantStatus) bool {
	return isStalled(a, superviseOf(cfg, st, a), cfg.Grace.Kill, st.Daemon.StartedAt, st.WrittenAt)
}

// isStalled reports whether a's loop has not published for longer than its
// supervision interval s + graceKill + stalledMargin (the bound B: 240s at
// the defaults) at time at. An assistant with a config error has no loop and
// is never stalled; a loop that has not published yet counts from the
// daemon's start. The time is the file's: a daemon that stopped writing is
// down, which the file's age reports, not a silent loop.
func isStalled(a supervisor.AssistantStatus, s, graceKill time.Duration, daemonStart, at time.Time) bool {
	if a.ConfigError != "" {
		return false
	}
	return at.Sub(lastSeen(a, daemonStart)) > s+graceKill+stalledMargin
}

// lastSeen is when a's loop last published, or the daemon's start before it has.
func lastSeen(a supervisor.AssistantStatus, daemonStart time.Time) time.Time {
	if a.LastTick.IsZero() {
		return daemonStart
	}
	return a.LastTick
}

// superviseOf is the row's supervision interval S: the value the loop
// published, else the smaller of the daemon's (or the configuration's)
// interval and the assistant's start tick; a row not in the configuration
// uses the global tick.
func superviseOf(cfg config.Config, st supervisor.Status, a supervisor.AssistantStatus) time.Duration {
	if a.SuperviseIntervalS > 0 {
		return time.Duration(a.SuperviseIntervalS * float64(time.Second))
	}
	interval := cfg.Supervision.Interval
	if st.Daemon.SuperviseIntervalS > 0 {
		interval = time.Duration(st.Daemon.SuperviseIntervalS * float64(time.Second))
	}
	if interval <= 0 {
		interval = config.DefaultSuperviseInterval
	}
	return min(interval, tickOf(cfg, a.ID))
}

// tickOf is the assistant's start tick in cfg, or the global tick for one not in it.
func tickOf(cfg config.Config, id string) time.Duration {
	for _, a := range cfg.Assistants {
		if a.ID == id && a.Tick > 0 {
			return a.Tick
		}
	}
	if cfg.Tick > 0 {
		return cfg.Tick
	}
	return config.DefaultTick
}

// usageFailingFor estimates how long a's usage call has been failing: its
// consecutive failures, one per supervision pass.
func usageFailingFor(cfg config.Config, st supervisor.Status, a supervisor.AssistantStatus) time.Duration {
	return time.Duration(a.MeterFailures) * superviseOf(cfg, st, a)
}

// limitOf is a's context limit: the one it published, else the configuration's.
func limitOf(cfg config.Config, a supervisor.AssistantStatus) int64 {
	if a.ContextLimit > 0 {
		return a.ContextLimit
	}
	for _, c := range cfg.Assistants {
		if c.ID == a.ID {
			return c.Context.Limit
		}
	}
	return 0
}

// orphanRows are the orphan sessions without an assistant row of their own:
// an assistant with a config error has a row, whose session is an orphan too.
func orphanRows(st supervisor.Status) []string {
	listed := map[string]bool{}
	for _, a := range st.Assistants {
		listed[a.ID] = true
	}
	var out []string
	for _, o := range st.Orphans {
		if !listed[o] {
			listed[o] = true // once per name
			out = append(out, o)
		}
	}
	return out
}

// view is what the rows are rendered against.
type view struct {
	cfg    config.Config
	st     supervisor.Status
	at     time.Time // ages are relative to this: now, or the file's written_at under LAST SEEN
	loc    *time.Location
	stale  bool // the heartbeat is over staleAfter old
	orphan map[string]bool
}

// renderStatus prints the header and the table.
func renderStatus(w io.Writer, cfg config.Config, st supervisor.Status, now time.Time, loc *time.Location) {
	d := st.Daemon
	v := view{cfg: cfg, st: st, at: now, loc: loc, orphan: map[string]bool{}}
	if now.Sub(st.WrittenAt) > staleAfter {
		// A daemon that stopped writing is not "up" as of now: show how long
		// it had been up when the file was last written, and every age as of then.
		v.stale, v.at = true, st.WrittenAt
		fmt.Fprintf(w, "pg-assistants daemon pid %d, up %s when last written, config %s\n",
			d.PID, age(st.WrittenAt.Sub(d.StartedAt)), prefix(d.ConfigHash, hashPrefix))
	} else {
		fmt.Fprintf(w, "pg-assistants daemon pid %d, up %s, heartbeat %s ago, config %s\n",
			d.PID, age(now.Sub(d.StartedAt)), age(now.Sub(st.WrittenAt)), prefix(d.ConfigHash, hashPrefix))
	}
	for _, p := range d.ConfigProblems {
		fmt.Fprintf(w, "config problem: %s\n", p)
	}
	for _, l := range st.Blocks {
		if line := blockLine(cfg.Blocks, l, v.at, loc); line != "" {
			fmt.Fprintln(w, line)
		}
	}
	fmt.Fprintln(w)

	for _, o := range st.Orphans {
		v.orphan[o] = true
	}
	stateHeader := "STATE"
	if v.stale {
		stateHeader = "LAST SEEN"
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "ID\t%s\tCONTEXT\tREAD\tNOTE\n", stateHeader)
	for _, a := range st.Assistants {
		state, last := v.state(a)
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", a.ID, state, v.contextCell(a), v.readCell(a, state), v.note(a, last))
	}
	for _, o := range orphanRows(st) {
		fmt.Fprintf(tw, "%s\torphan, will be stopped\t-\t-\tsession not in config; it will be stopped\n", o)
	}
	_ = tw.Flush()
}

// blockLine is one block reading, or "" for one no longer current: "five_hour
// 96% (read 12s ago, starts held until 20:00)" at or above the nudge point,
// else when it resets.
func blockLine(b config.Blocks, l control.Limit, now time.Time, loc *time.Location) string {
	end := l.ResetsAt
	if end.IsZero() {
		end = l.ObservedAt.Add(b.UnknownResetHold)
	}
	if !end.After(now) {
		return ""
	}
	pct := fmt.Sprintf("%s %.0f%%", l.Kind, l.Fraction*100)
	read := "read " + age(now.Sub(l.ObservedAt)) + " ago"
	switch {
	case l.Fraction >= b.Nudge:
		return fmt.Sprintf("%s (%s, starts held until %s)", pct, read, clock(end, now, loc))
	case l.ResetsAt.IsZero():
		return fmt.Sprintf("%s (%s)", pct, read)
	default:
		return fmt.Sprintf("%s (%s, resets %s)", pct, read, clock(end, now, loc))
	}
}

// running is whether a's session is up: its own, or an orphan's under its id.
func (v view) running(a supervisor.AssistantStatus) bool { return a.Running || v.orphan[a.ID] }

// silent is whether a's loop had gone silent when the file was written.
func (v view) silent(a supervisor.AssistantStatus) bool { return stalledAt(v.cfg, v.st, a) }

// state is the STATE cell and the phrase the row had before it went silent
// (the same, unless the row is silent: then the cell is "no update 4m").
func (v view) state(a supervisor.AssistantStatus) (cell, last string) {
	last = v.phrase(a)
	if v.silent(a) {
		return "no update " + age(v.at.Sub(lastSeen(a, v.st.Daemon.StartedAt))), last
	}
	return last, last
}

// phrase is the STATE phrase of a row whose loop is publishing: a short word
// and at most one qualifier, at most 28 characters.
func (v view) phrase(a supervisor.AssistantStatus) string {
	running := v.running(a)
	switch {
	case a.ConfigError != "":
		if running {
			return "not supervised, session up"
		}
		return "not supervised"
	case !a.Enabled:
		if running {
			return "disabled, stopping"
		}
		return "disabled"
	case a.Running:
		return v.runningPhrase(a)
	}
	return v.waitPhrase(a)
}

func (v view) runningPhrase(a supervisor.AssistantStatus) string {
	switch {
	case a.OwedRung != "" && a.Ladder == "exit":
		return "stopping (exit owed)"
	case a.OwedRung != "":
		return "stopping (" + a.OwedRung + " owed)"
	case a.Ladder == "exit":
		return stopping("exit asked", a.ExitRequestedAt, v.loc)
	case a.Ladder == "disabled":
		return "stopping (disabled)"
	}
	switch a.Rung {
	case "nudge":
		return stopping("nudged", a.RungAt, v.loc)
	case "interrupt":
		return stopping("interrupted", a.RungAt, v.loc)
	case "kill", "force-kill":
		return stopping("killed", a.RungAt, v.loc)
	}
	if !a.Ready {
		return "starting " + age(v.at.Sub(a.StartedAt))
	}
	return "running " + age(v.at.Sub(a.StartedAt))
}

// stopping is "stopping (nudged 14:01)": always a clock time, a rung's time
// being minutes old.
func stopping(what string, t time.Time, loc *time.Location) string {
	if t.IsZero() {
		return "stopping (" + what + ")"
	}
	return "stopping (" + what + " " + hhmm(t, loc) + ")"
}

// waitPhrase is the STATE of an enabled, supervised assistant with no
// session: when it starts next, or what holds it. The date replaces the
// qualifier when the time is not today.
func (v view) waitPhrase(a supervisor.AssistantStatus) string {
	until := ""
	if !a.WaitUntil.IsZero() {
		until = clock(a.WaitUntil, v.at, v.loc)
	}
	today := until != "" && len(until) == len("15:04")
	switch a.WaitReason {
	case "":
		return "starting up"
	case "scheduled":
		switch {
		case until == "":
			return "stopped"
		case today:
			return "stopped, next start " + until
		}
		return "stopped, next " + until
	case "block_hold":
		return heldUntil(until, today, "usage")
	case "backoff":
		return heldUntil(until, today, "crash")
	case "missing_cwd":
		return "held (no directory)"
	case "orphan_cwd":
		return "held (orphan in directory)"
	}
	return "held (" + a.WaitReason + ")"
}

func heldUntil(until string, today bool, kind string) string {
	switch {
	case until == "":
		return "held (" + kind + ")"
	case today:
		return "held until " + until + " (" + kind + ")"
	}
	return "held until " + until
}

// contextCell is "41% of 222k": the fill and the limit it is a fraction of.
func (v view) contextCell(a supervisor.AssistantStatus) string {
	if a.ContextAt.IsZero() {
		return "-"
	}
	pct := fmt.Sprintf("%.0f%%", a.ContextFraction*100)
	if limit := limitOf(v.cfg, a); limit > 0 {
		return pct + " of " + tokens(limit)
	}
	return fmt.Sprintf("%s (%s)", pct, tokens(a.ContextTokens))
}

// readCell is the reading's age: "12s", "5h03m"; "-" when none; "(stale)"
// after three supervision intervals while the row is otherwise current,
// except on a stopping row or at kill, whose session is not read.
func (v view) readCell(a supervisor.AssistantStatus, state string) string {
	if a.ContextAt.IsZero() {
		return "-"
	}
	old := v.at.Sub(a.ContextAt)
	cell := age(old)
	if old > 3*superviseOf(v.cfg, v.st, a) && !v.silent(a) &&
		!strings.Contains(state, "stopping") && a.Rung != "kill" && a.Rung != "force-kill" {
		cell += " (stale)"
	}
	return cell
}

// note is the first of: the config error, the silent loop, an owed message,
// IDLE (and how long the transcript has been quiet, then the hint), the hint,
// a failing usage call, the last error, then what the state needs said. A
// config error comes first: such an assistant has no loop. A silent loop's
// other fields are old, except its last error, which is kept after it, since
// it is often the reason (a loop that panicked shows the panic there). Under
// LAST SEEN the figures' time is appended.
func (v view) note(a supervisor.AssistantStatus, last string) string {
	n := v.noteClause(a, last)
	if v.stale {
		clk := "figures are from " + hhmm(v.st.WrittenAt, v.loc) + ", not live"
		if n == "-" {
			return clk
		}
		return n + "; " + clk
	}
	return n
}

func (v view) noteClause(a supervisor.AssistantStatus, last string) string {
	switch {
	case a.ConfigError != "":
		return "config error: " + a.ConfigError
	case v.silent(a):
		s := fmt.Sprintf("supervision loop silent for %s (last: %s)", age(v.at.Sub(lastSeen(a, v.st.Daemon.StartedAt))), last)
		if a.LastError != "" {
			s += ": " + a.LastError
		}
		return s
	case a.OwedRung != "":
		return v.owedNote(a)
	case !a.IdleSince.IsZero():
		s := "IDLE " + age(v.at.Sub(a.IdleSince))
		if a.Hint != "" {
			s += ": " + a.Hint
		}
		return s
	case a.Hint != "":
		return a.Hint
	case a.Running && a.MeterFailures > 0:
		s := "usage failing for " + age(usageFailingFor(v.cfg, v.st, a))
		if a.MeterError != "" {
			s += " (" + a.MeterError + ")"
		}
		return s
	case a.LastError != "":
		return a.LastError
	}
	return v.stateNote(a)
}

// owedWhat names the owed message: "nudge", "interrupt", "kill", or "graceful stop".
func owedWhat(a supervisor.AssistantStatus) string {
	if a.Ladder == "exit" {
		return "graceful stop"
	}
	return a.OwedRung
}

func (v view) owedNote(a supervisor.AssistantStatus) string {
	attempt := max(a.OwedAttempts, 1)
	s := fmt.Sprintf("%s owed since %s (attempt %d)", owedWhat(a), hhmm(a.OwedSince, v.loc), attempt)
	if a.Reason != "" && a.Ladder != "exit" {
		s += ": " + a.Reason
	}
	return s
}

// stateNote is the NOTE of a row with nothing wrong: what its state needs said.
func (v view) stateNote(a supervisor.AssistantStatus) string {
	switch {
	case a.Running && a.Ladder == "exit":
		return "exit requested " + hhmm(a.ExitRequestedAt, v.loc) + ", session still up"
	case a.Running && a.Ladder == "disabled":
		return "disabled in the configuration; the session is being stopped"
	case a.Running && a.Rung != "":
		what := strings.ReplaceAll(a.Rung, "-", " ") + " sent " + hhmm(a.RungAt, v.loc)
		if len(a.SkippedRungs) > 0 {
			what += " (skipped " + strings.Join(a.SkippedRungs, ", ") + ")"
		}
		if a.Reason != "" {
			what += ": " + a.Reason
		}
		return what
	case a.Running && !a.Ready:
		return "session is up but not answering yet"
	case !a.Enabled && a.Running:
		return "disabled; the session is being stopped"
	case a.Running:
		return "-"
	}
	switch a.WaitReason {
	case "block_hold":
		return v.holdNote(a)
	case "backoff":
		s := "held: crash backoff, next try " + clock(a.WaitUntil, v.at, v.loc)
		if e := lastExitClause(a.LastExit, v.loc); e != "" {
			s += "; " + e
		}
		return s
	case "missing_cwd":
		return "held: working directory missing"
	case "orphan_cwd":
		return "held: an orphan session still runs in the working directory, until " + clock(a.WaitUntil, v.at, v.loc)
	}
	s := lastExitClause(a.LastExit, v.loc)
	if s == "" {
		return "-"
	}
	if a.WaitReason == "scheduled" && a.WaitUntil.After(v.at) {
		s += "; next start in " + age(a.WaitUntil.Sub(v.at))
	}
	return s
}

// holdNote names the account usage block holding starts: the current block
// whose hold ends last.
func (v view) holdNote(a supervisor.AssistantStatus) string {
	var best *control.Limit
	for i, l := range v.st.Blocks {
		if end := blockEnd(v.cfg.Blocks, l); end.After(v.at) && (best == nil || end.After(blockEnd(v.cfg.Blocks, *best))) {
			best = &v.st.Blocks[i]
		}
	}
	resume := ""
	if !a.WaitUntil.IsZero() {
		resume = clock(a.WaitUntil, v.at, v.loc)
	}
	s := "held: account usage block"
	if best != nil {
		s += fmt.Sprintf(" %s %.0f%%", best.Kind, best.Fraction*100)
	}
	if resume != "" {
		s += ", starts resume " + resume
	}
	return s
}

func blockEnd(b config.Blocks, l control.Limit) time.Time {
	if l.ResetsAt.IsZero() {
		return l.ObservedAt.Add(b.UnknownResetHold)
	}
	return l.ResetsAt
}

// lastExitClause is "last exit 14:02: killed, context ...; ran 1h00m", or ""
// when the assistant has not exited.
func lastExitClause(e *supervisor.LastExit, loc *time.Location) string {
	if e == nil {
		return ""
	}
	how := fmt.Sprintf("status %d", e.Status)
	if e.Signal != 0 {
		how = fmt.Sprintf("signal %d", e.Signal)
	}
	switch e.EndedBy {
	case "":
	case "crashed":
		how = "crashed (" + how + ")"
	default:
		how = strings.ReplaceAll(e.EndedBy, "_", " ")
		if e.Reason != "" {
			how += ", " + e.Reason
		}
	}
	s := "last exit"
	if !e.At.IsZero() {
		s += " " + hhmm(e.At, loc)
	}
	return fmt.Sprintf("%s: %s; ran %s", s, how, age(time.Duration(e.UptimeS*float64(time.Second))))
}

func prefix(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// tokens is a token count in thousands: "162k".
func tokens(n int64) string {
	if n < 1000 {
		return fmt.Sprint(n)
	}
	return fmt.Sprintf("%dk", (n+500)/1000)
}

// age is a duration as the status shows it: "45s", "12m", "5h03m", "3d4h".
func age(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dd%dh", int(d.Hours())/24, int(d.Hours())%24)
}

// hhmm is t's local clock time: "14:01".
func hhmm(t time.Time, loc *time.Location) string {
	return t.In(loc).Format("15:04")
}

// clock is t in loc: "20:00" on now's day, else "Nov 18 20:00".
func clock(t, now time.Time, loc *time.Location) string {
	t, now = t.In(loc), now.In(loc)
	if t.Format(time.DateOnly) == now.Format(time.DateOnly) {
		return t.Format("15:04")
	}
	return t.Format("Jan 2 15:04")
}
