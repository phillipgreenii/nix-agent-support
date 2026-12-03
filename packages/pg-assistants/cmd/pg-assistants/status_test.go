package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/control"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-assistants/internal/supervisor"
)

// The status tests run in a testing/synctest bubble, so time.Now is the
// bubble's clock and the file's times are exact offsets from it.

// statusFixture writes a config naming a temp state dir and returns its path
// and the state dir.
func statusFixture(t *testing.T, assistants ...string) (configPath, stateDir string) {
	t.Helper()
	dir := t.TempDir()
	stateDir = mkdir(t, filepath.Join(dir, "state"))
	if len(assistants) == 0 {
		assistants = []string{assistantTOML("example-a", "/example/work/a")}
	}
	return tempConfig(t, pathsTOML(stateDir, filepath.Join(dir, ".claude.json"))+strings.Join(assistants, "")), stateDir
}

func writeStatusFile(t *testing.T, stateDir string, st supervisor.Status) []byte {
	t.Helper()
	st.SchemaVersion = supervisor.SchemaVersion
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "status.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return data
}

// healthy is a fresh status file with one running, healthy assistant.
func healthy(now time.Time) supervisor.Status {
	return supervisor.Status{
		WrittenAt: now,
		Daemon: supervisor.DaemonStatus{
			PID: testPID, Version: "dev", StartedAt: now.Add(-2 * time.Hour),
			ConfigPath: "/example/config.toml", ConfigHash: "abcdef0123456789abcdef0123456789",
		},
		Assistants: []supervisor.AssistantStatus{{
			ID: "example-a", Enabled: true, Running: true, Ready: true, PID: 5000, StartedAt: now.Add(-time.Hour),
			ContextTokens: 1000, ContextFraction: 0.005, ContextAt: now, LastTick: now,
		}},
	}
}

func runStatus(t *testing.T, configPath string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	tc := newTestCLI(t)
	code = tc.main(t.Context(), append([]string{"status", "--config", configPath}, args...))
	return code, tc.out.String(), tc.errb.String()
}

// row returns the table line for id.
func row(t *testing.T, out, id string) string {
	t.Helper()
	for _, l := range strings.Split(out, "\n") {
		if f := strings.Fields(l); len(f) > 0 && f[0] == id {
			return l
		}
	}
	t.Fatalf("no row for %s in:\n%s", id, out)
	return ""
}

func TestStatusTable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		bad := strings.Replace(assistantTOML("example-b", "/example/work/b"), `effort = "medium"`, `effort = "turbo"`, 1)
		configPath, stateDir := statusFixture(t,
			assistantTOML("example-a", "/example/work/a"), bad, assistantTOML("example-c", "/example/work/c"))
		st := healthy(now)
		st.Daemon.ConfigProblems = []string{"grace.kill: must be positive, got 0s"}
		st.Assistants = []supervisor.AssistantStatus{
			{
				ID: "example-a", Enabled: true, Running: true, Ready: true, PID: 5000, StartedAt: now.Add(-time.Hour), ContextTokens: 162000,
				ContextFraction: 0.81, ContextAt: now.Add(-8 * time.Second), Ladder: "meter", Rung: "nudge", RungAt: now.Add(-time.Minute), LastTick: now,
				Reason: "context at 81% (162000 of 200000 tokens)",
			},
			// A config error has no loop, so no last tick: it is not silent.
			{ID: "example-b", Enabled: true, ConfigError: "assistant[example-b].effort: must be one of low, medium, high, xhigh, max"},
			// supervision interval 1m + grace.kill 2m + 60s = 4m; ten minutes is past it.
			{ID: "example-c", Enabled: true, Running: true, Ready: true, PID: 5001, StartedAt: now.Add(-time.Hour), LastTick: now.Add(-10 * time.Minute)},
		}
		st.Orphans = []string{"example-gone"}
		st.Blocks = []control.Limit{{Kind: "five_hour", Fraction: 0.96, ResetsAt: now.Add(2 * time.Hour), ObservedAt: now.Add(-12 * time.Second)}}
		writeStatusFile(t, stateDir, st)

		code, stdout, stderr := runStatus(t, configPath)
		if code != 0 {
			t.Fatalf("exit = %d, want 0 (stderr %q)", code, stderr)
		}
		if stderr != "" {
			t.Errorf("stderr = %q, want nothing for a fresh file", stderr)
		}
		for _, want := range []string{
			"pg-assistants daemon pid 4242, up 2h00m, heartbeat 0s ago, config abcdef012345\n",
			"config problem: grace.kill: must be positive, got 0s\n",
			"five_hour 96% (read 12s ago, starts held until ",
			"ID ", "STATE", "CONTEXT", "READ", "NOTE",
		} {
			if !strings.Contains(stdout, want) {
				t.Errorf("stdout lacks %q:\n%s", want, stdout)
			}
		}
		a := row(t, stdout, "example-a")
		for _, want := range []string{"stopping (nudged ", "81% of 200k", " 8s ", "nudge sent "} {
			if !strings.Contains(a, want) {
				t.Errorf("example-a row %q lacks %q", a, want)
			}
		}
		if b := row(t, stdout, "example-b"); !strings.Contains(b, "config error: assistant[example-b].effort") || strings.Contains(b, "silent") {
			t.Errorf("example-b row = %q, want the config error and not silent", b)
		}
		if c := row(t, stdout, "example-c"); !strings.Contains(c, "no update 10m") || !strings.Contains(c, "supervision loop silent for 10m (last: running 1h00m)") {
			t.Errorf("example-c row = %q, want no update and the silent loop note", c)
		}
		if g := row(t, stdout, "example-gone"); !strings.Contains(g, "orphan, will be stopped") || !strings.Contains(g, "session not in config; it will be stopped") {
			t.Errorf("orphan row = %q, want the orphan state and note", g)
		}
	})
}

func TestStatusShowsHoldReason(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		configPath, stateDir := statusFixture(t)
		st := healthy(now)
		st.Assistants = []supervisor.AssistantStatus{{
			ID: "example-a", Enabled: true, WaitReason: "block_hold", WaitUntil: now.Add(2 * time.Hour), LastTick: now,
		}}
		writeStatusFile(t, stateDir, st)
		_, stdout, _ := runStatus(t, configPath)
		want := "held until " + clock(now.Add(2*time.Hour), now, time.Local)
		if a := row(t, stdout, "example-a"); !strings.Contains(a, want) {
			t.Errorf("example-a row = %q, want STATE %q", a, want)
		}
	})
}

// READ is the reading's age; "(stale)" follows once it is older than three
// supervision intervals (3m at the default 1m), except on a stopping row or
// at kill, whose session is not read.
func TestStatusReadAge(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		configPath, stateDir := statusFixture(t)
		st := healthy(now)
		a := &st.Assistants[0]
		a.Ready, a.StartedAt = true, now.Add(-time.Hour)
		a.ContextFraction, a.ContextTokens = 0.5, 100000
		cell := func(age time.Duration) string {
			a.ContextAt = now.Add(-age)
			writeStatusFile(t, stateDir, st)
			_, stdout, _ := runStatus(t, configPath)
			return row(t, stdout, "example-a")
		}
		if r := cell(3 * time.Minute); !strings.Contains(r, "50% of 200k  3m ") || strings.Contains(r, "stale") {
			t.Errorf("a reading three intervals old: %q, want 3m and not stale", r)
		}
		if r := cell(3*time.Minute + time.Second); !strings.Contains(r, "3m (stale)") {
			t.Errorf("a reading just past three intervals old: %q, want 3m (stale)", r)
		}
		if r := cell(10 * time.Minute); !strings.Contains(r, "10m (stale)") {
			t.Errorf("a reading 10m old: %q, want 10m (stale)", r)
		}
		a.Ladder, a.Rung, a.RungAt = "meter", "nudge", now.Add(-5*time.Minute)
		if r := cell(10 * time.Minute); strings.Contains(r, "stale") {
			t.Errorf("a stopping row: %q, want no (stale)", r)
		}
		a.Rung = "kill"
		a.Ladder = "meter"
		if r := cell(10 * time.Minute); strings.Contains(r, "stale") {
			t.Errorf("a row at kill: %q, want no (stale)", r)
		}
		a.Ladder, a.Rung, a.ContextAt = "", "", time.Time{}
		writeStatusFile(t, stateDir, st)
		if _, stdout, _ := runStatus(t, configPath); strings.Count(row(t, stdout, "example-a"), " -") != 3 {
			t.Errorf("no reading: %q, want - for CONTEXT and READ", row(t, stdout, "example-a"))
		}
	})
}

// testView is a view at now in UTC for a config with one assistant of limit
// 222222 (drain's), the defaults otherwise.
func testView(now time.Time) view {
	cfg := config.Defaults()
	cfg.Assistants = []config.Assistant{{ID: "drain", Enabled: true, Tick: config.DefaultTick, Context: config.Context{Limit: 222222}}}
	return view{
		cfg: cfg, st: supervisor.Status{WrittenAt: now, Daemon: supervisor.DaemonStatus{StartedAt: now.Add(-time.Hour)}},
		at: now, loc: time.UTC, orphan: map[string]bool{},
	}
}

func TestStatusNotePriority(t *testing.T) {
	now := time.Date(2026, 11, 17, 14, 30, 0, 0, time.UTC)
	ex := &supervisor.LastExit{Status: 1, UptimeS: 12}
	silentTick := now.Add(-time.Hour)
	run := func(over supervisor.AssistantStatus) supervisor.AssistantStatus {
		over.ID, over.Enabled = "drain", true
		return over
	}
	cases := []struct {
		name string
		a    supervisor.AssistantStatus
		want string
	}{
		{"config error over silent", run(supervisor.AssistantStatus{ConfigError: "x: bad", LastTick: silentTick}), "config error: x: bad"},
		{
			"silent over owed", run(supervisor.AssistantStatus{OwedRung: "nudge", OwedSince: now, Running: true, Ready: true, StartedAt: now.Add(-2 * time.Hour), LastTick: silentTick}),
			"supervision loop silent for 1h00m (last: stopping (nudge owed))",
		},
		{
			"silent keeps the last error", run(supervisor.AssistantStatus{Hint: "h", LastError: "usage: no reply", Running: true, Ready: true, StartedAt: now.Add(-time.Hour), LastTick: silentTick}),
			"supervision loop silent for 1h00m (last: running 1h00m): usage: no reply",
		},
		// A loop that panicked on its first pass published a zero last tick and counts from the daemon's start.
		{
			"silent before any pass", run(supervisor.AssistantStatus{LastError: "panic: boom (loop restarts in 4m0s)"}),
			"supervision loop silent for 1h00m (last: starting up): panic: boom (loop restarts in 4m0s)",
		},
		{
			"owed over idle", run(supervisor.AssistantStatus{
				Running: true, Ready: true, Ladder: "meter", OwedRung: "nudge", OwedAttempts: 3, OwedSince: now.Add(-29 * time.Minute),
				Reason: "context at 80% (178000 of 222222 tokens)", IdleSince: now.Add(-time.Minute), LastTick: now,
			}),
			"nudge owed since 14:01 (attempt 3): context at 80% (178000 of 222222 tokens)",
		},
		{
			"owed graceful stop", run(supervisor.AssistantStatus{Running: true, Ready: true, Ladder: "exit", OwedRung: "kill", OwedAttempts: 1, OwedSince: now.Add(-28 * time.Minute), LastTick: now}),
			"graceful stop owed since 14:02 (attempt 1)",
		},
		{"idle over hint and last error", run(supervisor.AssistantStatus{IdleSince: now.Add(-12 * time.Minute), Hint: "h", LastError: "e", LastTick: now}), "IDLE 12m: h"},
		{"idle alone", run(supervisor.AssistantStatus{IdleSince: now.Add(-3 * time.Minute), LastTick: now}), "IDLE 3m"},
		{"hint over usage failing", run(supervisor.AssistantStatus{Running: true, Ready: true, Hint: "h", MeterFailures: 3, LastTick: now}), "h"},
		{"usage failing", run(supervisor.AssistantStatus{Running: true, Ready: true, MeterFailures: 6, MeterError: "busy", LastTick: now}), "usage failing for 6m (busy)"},
		{"usage failing over last error", run(supervisor.AssistantStatus{Running: true, Ready: true, MeterFailures: 1, LastError: "e", LastTick: now}), "usage failing for 1m"},
		{"last error over last exit", run(supervisor.AssistantStatus{LastError: "e", LastExit: ex, LastTick: now}), "e"},
		{"last exit", run(supervisor.AssistantStatus{LastExit: ex, LastTick: now}), "last exit: status 1; ran 12s"},
		{"signal", run(supervisor.AssistantStatus{LastExit: &supervisor.LastExit{Signal: 15, UptimeS: 90}, LastTick: now}), "last exit: signal 15; ran 1m"},
		{
			"ended by exit request", run(supervisor.AssistantStatus{LastExit: &supervisor.LastExit{At: now.Add(-28 * time.Minute), EndedBy: "exit_requested", UptimeS: 3600}, WaitReason: "scheduled", WaitUntil: now.Add(12 * time.Minute), LastTick: now}),
			"last exit 14:02: exit requested; ran 1h00m; next start in 12m",
		},
		{
			"ended by crash", run(supervisor.AssistantStatus{LastExit: &supervisor.LastExit{At: now.Add(-28 * time.Minute), EndedBy: "crashed", Status: 1, UptimeS: 12}, LastTick: now}),
			"last exit 14:02: crashed (status 1); ran 12s",
		},
		{
			"ended by kill with its reason", run(supervisor.AssistantStatus{LastExit: &supervisor.LastExit{At: now.Add(-28 * time.Minute), EndedBy: "killed", Reason: "context 101% of 222k", UptimeS: 3600}, LastTick: now}),
			"last exit 14:02: killed, context 101% of 222k; ran 1h00m",
		},
		{
			"nudge sent", run(supervisor.AssistantStatus{Running: true, Ready: true, Ladder: "meter", Rung: "nudge", RungAt: now.Add(-29 * time.Minute), Reason: "context at 80% (178000 of 222222 tokens)", LastTick: now}),
			"nudge sent 14:01: context at 80% (178000 of 222222 tokens)",
		},
		{
			"skipped nudge", run(supervisor.AssistantStatus{Running: true, Ready: true, Ladder: "meter", Rung: "interrupt", RungAt: now.Add(-25 * time.Minute), SkippedRungs: []string{"nudge"}, LastTick: now}),
			"interrupt sent 14:05 (skipped nudge)",
		},
		{"exit asked", run(supervisor.AssistantStatus{Running: true, Ready: true, Ladder: "exit", ExitRequestedAt: now.Add(-28 * time.Minute), LastTick: now}), "exit requested 14:02, session still up"},
		{"not answering", run(supervisor.AssistantStatus{Running: true, LastTick: now}), "session is up but not answering yet"},
		{"crash backoff", run(supervisor.AssistantStatus{WaitReason: "backoff", WaitUntil: now.Add(-21 * time.Minute), LastTick: now}), "held: crash backoff, next try 14:09"},
		{"missing directory", run(supervisor.AssistantStatus{WaitReason: "missing_cwd", LastTick: now}), "held: working directory missing"},
		{"nothing", run(supervisor.AssistantStatus{Running: true, Ready: true, StartedAt: now, LastTick: now}), "-"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := testView(now)
			cell, last := v.state(c.a)
			if got := v.note(c.a, last); got != c.want {
				t.Errorf("note = %q, want %q (state %q)", got, c.want, cell)
			}
		})
	}
	// A config error never counts as a silent loop.
	v := testView(now)
	if v.silent(supervisor.AssistantStatus{ID: "drain", ConfigError: "x: bad"}) {
		t.Errorf("an assistant with a config error (no loop, no last tick) is reported silent")
	}
}

// A loop that panics on its first pass publishes its status with a zero last
// tick and the panic in last_error. Once it has been silent past B it is
// reported silent, and the panic MUST still show in its note.
func TestStatusPanickedFirstTickShowsTheError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		configPath, stateDir := statusFixture(t,
			assistantTOML("example-a", "/example/work/a"), assistantTOML("example-c", "/example/work/c"))
		st := healthy(now)
		st.Daemon.StartedAt = now.Add(-10 * time.Minute)
		st.Assistants = []supervisor.AssistantStatus{
			{ID: "example-a", Enabled: true, LastError: "panic: boom (loop restarts in 4m0s)"},
			{ID: "example-c", Enabled: true, Running: true, Ready: true, PID: 5001, StartedAt: now.Add(-10 * time.Minute), LastError: "usage: no reply", LastTick: now.Add(-10 * time.Minute)},
		}
		writeStatusFile(t, stateDir, st)

		code, stdout, stderr := runStatus(t, configPath)
		if code != 0 {
			t.Fatalf("exit = %d, want 0 (stderr %q)", code, stderr)
		}
		if a, want := row(t, stdout, "example-a"), "supervision loop silent for 10m (last: starting up): panic: boom (loop restarts in 4m0s)"; !strings.HasSuffix(a, want) {
			t.Errorf("example-a row = %q, want NOTE %q", a, want)
		}
		if c, want := row(t, stdout, "example-c"), "supervision loop silent for 10m (last: running 10m): usage: no reply"; !strings.HasSuffix(c, want) {
			t.Errorf("example-c row = %q, want NOTE %q", c, want)
		}
		if strings.Contains(stdout, "106751d") {
			t.Errorf("a zero last tick rendered as a saturated age:\n%s", stdout)
		}

		code, stdout, _ = runStatus(t, configPath, "--check")
		if want := "degraded: example-a stalled; example-c stalled\n"; code != 5 || stdout != want {
			t.Errorf("status --check = %d, %q; want 5, %q", code, stdout, want)
		}
	})
}

// A file more than 2m old is stale: the header names the last write, the STATE
// column becomes LAST SEEN with the figures as of then, and stderr carries the
// banner. A file exactly 2m old is not stale.
func TestStatusStaleWarnsAndExitsZero(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		configPath, stateDir := statusFixture(t)
		writeStatusFile(t, stateDir, healthy(now.Add(-121*time.Second)))
		code, stdout, stderr := runStatus(t, configPath)
		if code != 0 {
			t.Fatalf("exit = %d, want 0", code)
		}
		if want := "pg-assistants daemon pid 4242, up 2h00m when last written, config abcdef012345\n"; !strings.Contains(stdout, want) {
			t.Errorf("a stale file's header lacks %q:\n%s", want, stdout)
		}
		if !strings.Contains(stdout, "LAST SEEN") || strings.Contains(stdout, " STATE ") {
			t.Errorf("a stale file's table is not headed LAST SEEN:\n%s", stdout)
		}
		if want := "figures are from " + hhmm(now.Add(-121*time.Second), time.Local) + ", not live"; !strings.Contains(row(t, stdout, "example-a"), want) {
			t.Errorf("row = %q, want %q", row(t, stdout, "example-a"), want)
		}
		assertNamesLaunchd(t, stderr)
		for _, want := range []string{"WARNING: the daemon heartbeat is 2m old (last written ", "the figures are from then, not live. Is the daemon running?"} {
			if !strings.Contains(stderr, want) {
				t.Errorf("stderr = %q, want %q", stderr, want)
			}
		}
	})
}

func TestStatusExactlyTwoMinutesOldIsNotStale(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		configPath, stateDir := statusFixture(t)
		writeStatusFile(t, stateDir, healthy(now.Add(-2*time.Minute)))
		code, stdout, stderr := runStatus(t, configPath)
		if code != 0 || stderr != "" {
			t.Fatalf("exit = %d, stderr %q; want 0 and no warning", code, stderr)
		}
		if strings.Contains(stdout, "LAST SEEN") || !strings.Contains(stdout, "heartbeat 2m ago") {
			t.Errorf("a file exactly 2m old rendered as stale:\n%s", stdout)
		}
		if code, out, _ := runStatus(t, configPath, "--check"); code != 0 || !strings.HasPrefix(out, "ok: ") {
			t.Errorf("--check = %d, %q; want 0 and ok", code, out)
		}
	})
}

func TestStatusMissingNamesLaunchdLog(t *testing.T) {
	configPath, stateDir := statusFixture(t)
	code, stdout, stderr := runStatus(t, configPath)
	if code != 0 {
		t.Fatalf("exit = %d, want 0", code)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want nothing", stdout)
	}
	assertNamesLaunchd(t, stderr)
	if !strings.Contains(stderr, filepath.Join(stateDir, "status.json")) {
		t.Errorf("stderr = %q, want the missing file's path", stderr)
	}
}

func assertNamesLaunchd(t *testing.T, stderr string) {
	t.Helper()
	for _, want := range []string{
		"launchctl print gui/",
		"/com.phillipg.pg-assistants-daemon",
		filepath.Join("pg-assistants-launchd", "launchd-stderr.log"),
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr = %q, want it to name %q", stderr, want)
		}
	}
}

func TestStatusCheckExitCodes(t *testing.T) {
	type edit func(st *supervisor.Status, now time.Time)
	cases := []struct {
		name   string
		write  bool
		raw    string // written instead of a status when set
		edit   edit
		want   int
		prefix string
	}{
		{"missing", false, "", nil, 3, "down: "},
		{"unparseable", true, "{not json", nil, 3, "down: "},
		{"stale", true, "", func(st *supervisor.Status, now time.Time) { st.WrittenAt = now.Add(-121 * time.Second) }, 3, "down: "},
		{"exactly 2m old is not stale", true, "", func(st *supervisor.Status, now time.Time) { st.WrittenAt = now.Add(-2 * time.Minute) }, 0, "ok: "},
		{"healthy", true, "", nil, 0, "ok: "},
		{"block hold only", true, "", func(st *supervisor.Status, now time.Time) {
			st.Assistants[0].Running, st.Assistants[0].WaitReason, st.Assistants[0].WaitUntil = false, "block_hold", now.Add(time.Hour)
		}, 0, "ok: "},
		{"config error", true, "", func(st *supervisor.Status, _ time.Time) {
			st.Assistants = append(st.Assistants, supervisor.AssistantStatus{ID: "example-b", ConfigError: "x: bad"})
		}, 5, "degraded: "},
		{"config problem", true, "", func(st *supervisor.Status, _ time.Time) {
			st.Daemon.ConfigProblems = []string{"grace.kill: bad"}
		}, 5, "degraded: "},
		{"hint", true, "", func(st *supervisor.Status, _ time.Time) { st.Assistants[0].Hint = "did not exit after the nudge" }, 5, "degraded: "},
		{"silent at B (4m) is not stalled", true, "", func(st *supervisor.Status, now time.Time) { st.Assistants[0].LastTick = now.Add(-4 * time.Minute) }, 0, "ok: "},
		{"silent just past B", true, "", func(st *supervisor.Status, now time.Time) {
			st.Assistants[0].LastTick = now.Add(-4*time.Minute - time.Second)
		}, 5, "degraded: "},
		{"silent bound uses the row's interval: B = 30s + 2m + 60s", true, "", func(st *supervisor.Status, now time.Time) {
			st.Assistants[0].SuperviseIntervalS, st.Assistants[0].LastTick = 30, now.Add(-210*time.Second)
		}, 0, "ok: "},
		{"silent just past a 30s row's bound", true, "", func(st *supervisor.Status, now time.Time) {
			st.Assistants[0].SuperviseIntervalS, st.Assistants[0].LastTick = 30, now.Add(-211*time.Second)
		}, 5, "degraded: "},
		{"fresh heartbeat, silent row", true, "", func(st *supervisor.Status, now time.Time) {
			st.Assistants[0].LastTick = now.Add(-time.Hour)
		}, 5, "degraded: "},
		{"backoff", true, "", func(st *supervisor.Status, now time.Time) {
			st.Assistants[0].Running, st.Assistants[0].WaitReason, st.Assistants[0].WaitUntil = false, "backoff", now.Add(time.Minute)
		}, 5, "degraded: "},
		{"orphan", true, "", func(st *supervisor.Status, _ time.Time) { st.Orphans = []string{"example-gone"} }, 5, "degraded: "},
		{"message owed for four attempts", true, "", func(st *supervisor.Status, now time.Time) {
			st.Assistants[0].OwedRung, st.Assistants[0].OwedAttempts, st.Assistants[0].OwedSince = "nudge", 4, now
		}, 0, "ok: "},
		{"message owed for five attempts", true, "", func(st *supervisor.Status, now time.Time) {
			st.Assistants[0].OwedRung, st.Assistants[0].OwedAttempts, st.Assistants[0].OwedSince = "nudge", 5, now
		}, 5, "degraded: example-a: nudge owed since "},
		{"usage failing for 4m", true, "", func(st *supervisor.Status, _ time.Time) { st.Assistants[0].MeterFailures = 4 }, 0, "ok: "},
		{"usage failing for 5m", true, "", func(st *supervisor.Status, _ time.Time) { st.Assistants[0].MeterFailures = 5 }, 5, "degraded: example-a: usage failing for 5m"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				now := time.Now()
				configPath, stateDir := statusFixture(t)
				switch {
				case c.raw != "":
					if err := os.WriteFile(filepath.Join(stateDir, "status.json"), []byte(c.raw), 0o600); err != nil {
						t.Fatal(err)
					}
				case c.write:
					st := healthy(now)
					if c.edit != nil {
						c.edit(&st, now)
					}
					writeStatusFile(t, stateDir, st)
				}
				code, stdout, stderr := runStatus(t, configPath, "--check")
				if code != c.want {
					t.Fatalf("exit = %d, want %d (stdout %q, stderr %q)", code, c.want, stdout, stderr)
				}
				if strings.Count(stdout, "\n") != 1 || !strings.HasPrefix(stdout, c.prefix) {
					t.Errorf("stdout = %q, want one line starting %q", stdout, c.prefix)
				}
				if c.want == 3 && !strings.Contains(stdout, "launchctl print gui/") {
					t.Errorf("stdout = %q, want the launchctl command", stdout)
				}
				if c.name == "stale" && !strings.Contains(stdout, "is 2m old (limit 2m)") {
					t.Errorf("stdout = %q, want the age and the bound", stdout)
				}
			})
		})
	}
}

// stalledMargin is 60s, and the silence bound B is the row's supervision
// interval + grace.kill + 60s: 240s at the defaults.
func TestSilenceBound(t *testing.T) {
	if stalledMargin != 60*time.Second {
		t.Fatalf("stalledMargin = %s, want 60s", stalledMargin)
	}
	now := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	a := supervisor.AssistantStatus{ID: "example-a", LastTick: now.Add(-240 * time.Second)}
	if isStalled(a, time.Minute, 2*time.Minute, time.Time{}, now) {
		t.Errorf("a row silent for exactly B is stalled")
	}
	a.LastTick = now.Add(-241 * time.Second)
	if !isStalled(a, time.Minute, 2*time.Minute, time.Time{}, now) {
		t.Errorf("a row silent for B + 1s is not stalled")
	}
	// A zero last tick counts from the daemon's start.
	if isStalled(supervisor.AssistantStatus{}, time.Minute, 2*time.Minute, now.Add(-240*time.Second), now) {
		t.Errorf("a row with no pass, 240s after the daemon started, is stalled")
	}
	if !isStalled(supervisor.AssistantStatus{}, time.Minute, 2*time.Minute, now.Add(-241*time.Second), now) {
		t.Errorf("a row with no pass, 241s after the daemon started, is not stalled")
	}
	// The row's interval comes from its published value, else the smaller of the
	// daemon's interval and the assistant's start tick.
	cfg := config.Defaults()
	cfg.Assistants = []config.Assistant{{ID: "example-a", Tick: 30 * time.Second}}
	var st supervisor.Status
	if got := superviseOf(cfg, st, supervisor.AssistantStatus{ID: "example-a"}); got != 30*time.Second {
		t.Errorf("superviseOf(tick 30s) = %s, want 30s", got)
	}
	if got := superviseOf(cfg, st, supervisor.AssistantStatus{ID: "example-b"}); got != time.Minute {
		t.Errorf("superviseOf(not in config) = %s, want 1m", got)
	}
	st.Daemon.SuperviseIntervalS = 20
	if got := superviseOf(cfg, st, supervisor.AssistantStatus{ID: "example-b"}); got != 20*time.Second {
		t.Errorf("superviseOf(daemon 20s) = %s, want 20s", got)
	}
	if got := superviseOf(cfg, st, supervisor.AssistantStatus{ID: "example-b", SuperviseIntervalS: 90}); got != 90*time.Second {
		t.Errorf("superviseOf(published 90s) = %s, want 90s", got)
	}
}

// The permission-prompt hint is set when the interrupt time step fires and
// stays while the session is up, so --check exits 5 until the session ends
// and 0 after.
func TestPermissionPromptHintDegradesUntilSessionEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		configPath, stateDir := statusFixture(t)
		st := healthy(now)
		st.Assistants[0].Hint = "did not exit after the nudge (a permission prompt?)"
		st.Assistants[0].Ladder, st.Assistants[0].Rung = "meter", "interrupt"
		writeStatusFile(t, stateDir, st)
		if code, out, _ := runStatus(t, configPath, "--check"); code != 5 || !strings.Contains(out, "permission prompt") {
			t.Errorf("--check with the hint = %d, %q; want 5 naming it", code, out)
		}
		st = healthy(now) // the session ended: its hint cleared with it
		st.Assistants[0].Running = false
		writeStatusFile(t, stateDir, st)
		if code, out, _ := runStatus(t, configPath, "--check"); code != 0 {
			t.Errorf("--check after the session ended = %d, %q; want 0", code, out)
		}
	})
}

func TestStatusJSONPrintsTheFile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		configPath, stateDir := statusFixture(t)
		data := writeStatusFile(t, stateDir, healthy(time.Now()))
		code, stdout, _ := runStatus(t, configPath, "--json")
		if code != 0 || stdout != string(data) {
			t.Errorf("status --json = %d,\n%s\nwant 0 and the file:\n%s", code, stdout, data)
		}
	})
}

func TestStatusDefaultConfigPath(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	stateDir := filepath.Join(t.TempDir(), "state-from-default")
	mkdir(t, filepath.Join(xdg, "pg-assistants"))
	body := pathsTOML(stateDir, filepath.Join(xdg, ".claude.json")) + assistantTOML("example-a", "/example/work/a")
	if err := os.WriteFile(filepath.Join(xdg, "pg-assistants", "config.toml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, _ := runCLI(t, "status", "--check")
	if code != 3 || !strings.Contains(stdout, stateDir) {
		t.Errorf("status --check = %d, %q; want 3 naming %s from the default config", code, stdout, stateDir)
	}
}

func TestStatusUsageAndConfig(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent.toml")
	if code, _, stderr := runCLI(t, "status", "--config", missing); code != 7 || stderr == "" {
		t.Errorf("status with a missing config = %d, %q; want 7 and a message", code, stderr)
	}
	if code, _, _ := runCLI(t, "status", "extra"); code != 2 {
		t.Errorf("status extra = %d, want 2", code)
	}
	if code, stdout, _ := runCLI(t, "status", "--help"); code != 0 || !strings.Contains(stdout, "--check") {
		t.Errorf("status --help = %d, %q; want 0 and the help", code, stdout)
	}
}

// An assistant with a config error shows as running when its session runs on
// as an orphan, and an orphan with a row of its own is not listed twice.
func TestStatusOrphanRows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		configPath, stateDir := statusFixture(t)
		st := healthy(now)
		st.Assistants = []supervisor.AssistantStatus{
			{ID: "example-b", Enabled: true, ConfigError: "assistant[example-b].effort: bad"},
		}
		st.Orphans = []string{"example-b", "example-gone", "example-gone"}
		writeStatusFile(t, stateDir, st)
		code, stdout, stderr := runStatus(t, configPath)
		if code != 0 {
			t.Fatalf("exit = %d (stderr %q)", code, stderr)
		}
		if b := row(t, stdout, "example-b"); !strings.Contains(b, "not supervised, session up") {
			t.Errorf("config-error assistant with an orphan session: row %q, want not supervised, session up", b)
		}
		if n := strings.Count(stdout, "example-b"); n != 2 { // the row, and the config error text
			t.Errorf("example-b appears %d times, want the row and its config error only:\n%s", n, stdout)
		}
		if n := strings.Count(stdout, "example-gone\t") + strings.Count(stdout, "example-gone "); n != 1 {
			t.Errorf("orphan example-gone listed %d times, want once:\n%s", n, stdout)
		}
	})
}

// Every STATE phrase of the design's table, rendered at 80 columns from inline
// wants: each at most 28 characters, NOTE at or before column 74.
func TestStatusRendering(t *testing.T) {
	now := time.Date(2026, 12, 3, 14, 30, 0, 0, time.UTC)
	at := func(h, m int) time.Time { return time.Date(2026, 12, 3, h, m, 0, 0, time.UTC) }
	run := func(a supervisor.AssistantStatus) supervisor.AssistantStatus {
		a.ID, a.Enabled, a.Ready, a.LastTick = "drain", true, true, now
		a.Running, a.StartedAt = true, now.Add(-41*time.Minute)
		return a
	}
	idle := func(a supervisor.AssistantStatus) supervisor.AssistantStatus {
		a.Running, a.Ready, a.StartedAt = false, false, time.Time{}
		return a
	}
	cases := []struct {
		name  string
		a     supervisor.AssistantStatus
		state string
	}{
		{"running", run(supervisor.AssistantStatus{}), "running 41m"},
		{"nudged", run(supervisor.AssistantStatus{Ladder: "meter", Rung: "nudge", RungAt: at(14, 1)}), "stopping (nudged 14:01)"},
		{"interrupted", run(supervisor.AssistantStatus{Ladder: "meter", Rung: "interrupt", RungAt: at(14, 5)}), "stopping (interrupted 14:05)"},
		{"killed", run(supervisor.AssistantStatus{Ladder: "meter", Rung: "kill", RungAt: at(14, 8)}), "stopping (killed 14:08)"},
		{"force killed", run(supervisor.AssistantStatus{Ladder: "meter", Rung: "force-kill", RungAt: at(14, 9)}), "stopping (killed 14:09)"},
		{"exit asked", run(supervisor.AssistantStatus{Ladder: "exit", Rung: "kill", ExitRequestedAt: at(14, 2)}), "stopping (exit asked 14:02)"},
		{"disabled ladder", run(supervisor.AssistantStatus{Ladder: "disabled"}), "stopping (disabled)"},
		{"nudge owed", run(supervisor.AssistantStatus{Ladder: "meter", Rung: "nudge", OwedRung: "nudge", OwedAttempts: 3, OwedSince: at(14, 1)}), "stopping (nudge owed)"},
		{"interrupt owed", run(supervisor.AssistantStatus{Ladder: "meter", Rung: "interrupt", OwedRung: "interrupt", OwedSince: at(14, 5)}), "stopping (interrupt owed)"},
		{"exit owed", run(supervisor.AssistantStatus{Ladder: "exit", Rung: "kill", OwedRung: "kill", OwedSince: at(14, 2)}), "stopping (exit owed)"},
		{"starting", func() supervisor.AssistantStatus {
			a := run(supervisor.AssistantStatus{})
			a.Ready, a.StartedAt = false, now.Add(-20*time.Second)
			return a
		}(), "starting 20s"},
		{"starting up", idle(run(supervisor.AssistantStatus{})), "starting up"},
		{"stopped today", idle(run(supervisor.AssistantStatus{WaitReason: "scheduled", WaitUntil: at(14, 42)})), "stopped, next start 14:42"},
		{"stopped another day", idle(run(supervisor.AssistantStatus{WaitReason: "scheduled", WaitUntil: time.Date(2026, 12, 13, 14, 30, 0, 0, time.UTC)})), "stopped, next Dec 13 14:30"},
		{"held usage", idle(run(supervisor.AssistantStatus{WaitReason: "block_hold", WaitUntil: at(20, 0)})), "held until 20:00 (usage)"},
		{"held usage another day", idle(run(supervisor.AssistantStatus{WaitReason: "block_hold", WaitUntil: time.Date(2026, 12, 13, 20, 0, 0, 0, time.UTC)})), "held until Dec 13 20:00"},
		{"held crash", idle(run(supervisor.AssistantStatus{WaitReason: "backoff", WaitUntil: at(14, 39)})), "held until 14:39 (crash)"},
		{"held crash another day", idle(run(supervisor.AssistantStatus{WaitReason: "backoff", WaitUntil: time.Date(2026, 12, 4, 0, 5, 0, 0, time.UTC)})), "held until Dec 4 00:05"},
		{"held no directory", idle(run(supervisor.AssistantStatus{WaitReason: "missing_cwd"})), "held (no directory)"},
		{"disabled", func() supervisor.AssistantStatus {
			a := idle(run(supervisor.AssistantStatus{}))
			a.Enabled = false
			return a
		}(), "disabled"},
		{"disabled, stopping", func() supervisor.AssistantStatus { a := run(supervisor.AssistantStatus{}); a.Enabled = false; return a }(), "disabled, stopping"},
		{"not supervised", idle(run(supervisor.AssistantStatus{ConfigError: "x: bad"})), "not supervised"},
		{"not supervised, session up", run(supervisor.AssistantStatus{ConfigError: "x: bad"}), "not supervised, session up"},
		{"no update", func() supervisor.AssistantStatus {
			a := run(supervisor.AssistantStatus{})
			a.LastTick = now.Add(-4*time.Minute - time.Second)
			return a
		}(), "no update 4m"},
		{"no update, hours", func() supervisor.AssistantStatus {
			a := run(supervisor.AssistantStatus{})
			a.LastTick = now.Add(-5*time.Hour - 3*time.Minute)
			return a
		}(), "no update 5h03m"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if len(c.state) > 28 {
				t.Fatalf("test phrase %q is over 28 characters", c.state)
			}
			a := c.a
			a.ContextAt, a.ContextTokens, a.ContextFraction = now.Add(-8*time.Second), 90000, 0.41
			v := testView(now)
			st := supervisor.Status{WrittenAt: now, Daemon: v.st.Daemon, Assistants: []supervisor.AssistantStatus{a}}
			if c.name == "not supervised, session up" {
				st.Orphans = []string{"drain"}
			}
			var out strings.Builder
			renderStatus(&out, v.cfg, st, now, time.UTC)
			r := row(t, out.String(), "drain")
			wantPrefix := "drain  " + c.state
			if !strings.HasPrefix(r, wantPrefix) {
				t.Fatalf("row = %q, want it to start %q", r, wantPrefix)
			}
			if !strings.Contains(r, "41% of 222k") {
				t.Errorf("row = %q, want CONTEXT 41%% of 222k", r)
			}
			tab := strings.Split(out.String(), "\n")
			var header string
			for _, l := range tab {
				if strings.HasPrefix(l, "ID") {
					header = l
				}
			}
			if i := strings.Index(header, "NOTE"); i < 0 || i+1 > 74 {
				t.Errorf("NOTE starts at column %d in %q, want at most 74", i+1, header)
			}
		})
	}
}

// One whole rendering, with its READ ages and notes, and the LAST SEEN form.
func TestStatusRenderingWhole(t *testing.T) {
	now := time.Date(2026, 12, 3, 14, 30, 0, 0, time.UTC)
	v := testView(now)
	v.cfg.Assistants = append(v.cfg.Assistants, config.Assistant{ID: "test", Enabled: true, Tick: config.DefaultTick, Context: config.Context{Limit: 100000}})
	st := supervisor.Status{
		WrittenAt: now.Add(-4 * time.Second),
		Daemon:    supervisor.DaemonStatus{PID: 15022, StartedAt: now.Add(-3*time.Hour - 57*time.Minute), ConfigHash: "6d17dcb8306b0000"},
		Assistants: []supervisor.AssistantStatus{
			{ID: "drain", Enabled: true, Running: true, Ready: true, StartedAt: now.Add(-41 * time.Minute), ContextAt: now.Add(-12 * time.Second), ContextFraction: 0.41, ContextTokens: 91000, LastTick: now},
			{
				ID: "test", Enabled: true, Running: true, Ready: true, StartedAt: now.Add(-3 * time.Minute), ContextAt: now.Add(-12 * time.Minute), ContextFraction: 0.27, ContextTokens: 27000,
				MeterFailures: 12, MeterError: "busy", LastTick: now,
			},
		},
	}
	var out strings.Builder
	renderStatus(&out, v.cfg, st, now, time.UTC)
	want := `pg-assistants daemon pid 15022, up 3h57m, heartbeat 4s ago, config 6d17dcb8306b

ID     STATE        CONTEXT      READ         NOTE
drain  running 41m  41% of 222k  12s          -
test   running 3m   27% of 100k  12m (stale)  usage failing for 12m (busy)
`
	if out.String() != want {
		t.Errorf("rendering:\n%s\nwant:\n%s", out.String(), want)
	}

	// The heartbeat is 7m old: LAST SEEN, ages as of the last write, no live figures.
	st.WrittenAt = now.Add(-7 * time.Minute)
	st.Daemon.StartedAt = st.WrittenAt.Add(-3*time.Hour - 50*time.Minute)
	st.Assistants = st.Assistants[:1]
	st.Assistants[0].ContextAt = st.WrittenAt.Add(-12 * time.Second)
	st.Assistants[0].StartedAt, st.Assistants[0].LastTick = st.WrittenAt.Add(-41*time.Minute), st.WrittenAt
	out.Reset()
	renderStatus(&out, v.cfg, st, now, time.UTC)
	want = `pg-assistants daemon pid 15022, up 3h50m when last written, config 6d17dcb8306b

ID     LAST SEEN    CONTEXT      READ  NOTE
drain  running 41m  41% of 222k  12s   figures are from 14:23, not live
`
	if out.String() != want {
		t.Errorf("stale rendering:\n%s\nwant:\n%s", out.String(), want)
	}
}
