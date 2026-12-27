package claims

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/pb/internal/run"
)

const (
	sid     = "11111111-1111-4111-8111-111111111111"
	started = "Fri Dec 18 07:55:35 2026"
	dir     = "/abs/tracker"
	actorID = "99999999-9999-4999-8999-999999999999-drain"
)

var now = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

type env struct {
	t        *testing.T
	sessions string
	projects string
	fake     *run.FakeRunner
}

func newEnv(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	e := &env{t: t, sessions: filepath.Join(root, "sessions"), projects: filepath.Join(root, "projects"), fake: run.NewFakeRunner()}
	for _, d := range []string{e.sessions, filepath.Join(e.projects, "-proj")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func (e *env) session(pid int, id, procStart string) {
	e.t.Helper()
	body := fmt.Sprintf(`{"pid":%d,"sessionId":%q,"procStart":%q}`, pid, id, procStart)
	if err := os.WriteFile(filepath.Join(e.sessions, fmt.Sprint(pid)+".json"), []byte(body), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) transcript(id string, age time.Duration) {
	e.t.Helper()
	p := filepath.Join(e.projects, "-proj", id+".jsonl")
	if err := os.WriteFile(p, []byte("{}\n"), 0o644); err != nil {
		e.t.Fatal(err)
	}
	mt := now.Add(-age)
	if err := os.Chtimes(p, mt, mt); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) list(rows string) {
	e.fake.AddResponse("bd", []string{"-C", dir, "list", "--status", "in_progress", "-n", "0", "--json"},
		run.Result{Stdout: `{"data":[` + rows + `]}`}, nil)
}

func (e *env) ps(pid int, out string, err error) {
	e.fake.AddResponse("ps", []string{"-o", "lstart=", "-p", fmt.Sprint(pid)}, run.Result{Stdout: out}, err)
}

func (e *env) expectRelease(bead, assignee, idle string) {
	text := fmt.Sprintf("session %s has no live process; transcript idle since %s; dormant, may resume", assignee[:36], idle)
	e.fake.AddResponse("bd", []string{"-C", dir, "comment", bead, text, "--actor", actorID}, run.Result{}, nil)
	e.fake.AddResponse("bd", []string{"-C", dir, "update", bead, "--status", "open", "--assignee", "", "--if-assignee", assignee, "--actor", actorID, "--json"}, run.Result{}, nil)
}

func (e *env) pass(dry bool) []Row {
	e.t.Helper()
	rows, err := ReclaimDormant(context.Background(), e.fake, Params{
		Dir: dir, Actor: actorID, SessionsDir: e.sessions, ProjectsDir: e.projects,
		Threshold: DefaultThreshold, Now: now, DryRun: dry,
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return rows
}

func (e *env) updates() int {
	n := 0
	for _, c := range e.fake.Calls() {
		if c.Name == "bd" && len(c.Args) > 2 && c.Args[2] == "update" {
			n++
		}
	}
	return n
}

func row(id, assignee string) string {
	return fmt.Sprintf(`{"id":%q,"assignee":%q,"status":"in_progress"}`, id, assignee)
}

func TestLivePidIsSkipped(t *testing.T) {
	e := newEnv(t)
	e.session(100, sid, started)
	e.ps(100, "Fri Dec 18 07:55:35 2026\n", nil)
	e.list(row("b-1", sid+"-drain"))
	rows := e.pass(false)
	if len(rows) != 1 || rows[0].Outcome != OutcomeLive || e.updates() != 0 {
		t.Fatalf("rows=%+v updates=%d", rows, e.updates())
	}
}

func TestDeadPidFreshTranscriptIsSkipped(t *testing.T) {
	e := newEnv(t)
	e.session(100, sid, started)
	e.ps(100, "", errors.New("exit 1"))
	e.transcript(sid, 5*time.Hour)
	e.list(row("b-1", sid+"-unblock"))
	rows := e.pass(false)
	if len(rows) != 1 || rows[0].Outcome != OutcomeIdleFresh || e.updates() != 0 {
		t.Fatalf("rows=%+v updates=%d", rows, e.updates())
	}
}

func TestDeadPidStaleTranscriptReleasedInExactlyOneUpdate(t *testing.T) {
	e := newEnv(t)
	e.session(100, sid, started)
	e.ps(100, "", errors.New("exit 1"))
	e.transcript(sid, 7*time.Hour)
	e.list(row("b-1", sid+"-drain"))
	e.expectRelease("b-1", sid+"-drain", now.Add(-7*time.Hour).Format(time.RFC3339))
	rows := e.pass(false)
	if len(rows) != 1 || rows[0].Outcome != OutcomeReleased || e.updates() != 1 {
		t.Fatalf("rows=%+v updates=%d", rows, e.updates())
	}
}

func TestReusedPidCountsAsDead(t *testing.T) {
	e := newEnv(t)
	e.session(100, sid, started)
	e.ps(100, "Sat Dec 19 01:00:00 2026\n", nil) // another process owns the pid now
	e.transcript(sid, 30*time.Hour)
	e.list(row("b-1", sid+"-drain"))
	e.expectRelease("b-1", sid+"-drain", now.Add(-30*time.Hour).Format(time.RFC3339))
	rows := e.pass(false)
	if len(rows) != 1 || rows[0].Outcome != OutcomeReleased {
		t.Fatalf("rows=%+v", rows)
	}
}

func TestPaddedDayStartTimeMatches(t *testing.T) {
	e := newEnv(t)
	e.session(100, sid, "Tue Dec  8 07:55:35 2026")
	e.ps(100, "Tue Dec  8 07:55:35 2026\n", nil)
	e.list(row("b-1", sid+"-drain"))
	if rows := e.pass(false); rows[0].Outcome != OutcomeLive {
		t.Fatalf("rows=%+v", rows)
	}
}

func TestNonMatchingAssigneesAreNeverTouched(t *testing.T) {
	e := newEnv(t)
	e.list(strings.Join([]string{
		row("b-1", "Phillip"),
		row("b-2", "pgii-pool__drain-pg2"),
		row("b-4", sid+"-handoff"),
		row("b-5", sid+"-drain-extra"),
		row("b-6", "x"+sid+"-drain"),
		row("b-7", ""),
	}, ","))
	rows := e.pass(false)
	if len(rows) != 0 {
		t.Fatalf("rows=%+v", rows)
	}
	for _, c := range e.fake.Calls() {
		if c.Name != "bd" || c.Args[2] != "list" {
			t.Fatalf("unexpected call %s %v", c.Name, c.Args)
		}
	}
}

func TestNoTranscriptCountsAsIdle(t *testing.T) {
	e := newEnv(t)
	e.list(row("b-1", sid+"-drain"))
	e.expectRelease("b-1", sid+"-drain", "no transcript found")
	if rows := e.pass(false); rows[0].Outcome != OutcomeReleased {
		t.Fatalf("rows=%+v", rows)
	}
}

func TestDryRunChangesNothing(t *testing.T) {
	e := newEnv(t)
	e.transcript(sid, 9*time.Hour)
	e.list(row("b-1", sid+"-drain"))
	rows := e.pass(true)
	if rows[0].Outcome != OutcomeWouldFree || len(e.fake.Calls()) != 1 {
		t.Fatalf("rows=%+v calls=%v", rows, e.fake.Calls())
	}
}

func TestLiveSessionProbedOnceForSeveralBeads(t *testing.T) {
	e := newEnv(t)
	e.session(100, sid, started)
	e.ps(100, started, nil)
	e.list(row("b-1", sid+"-drain") + "," + row("b-2", sid+"-drain"))
	rows := e.pass(false)
	if len(rows) != 2 || rows[1].Outcome != OutcomeLive {
		t.Fatalf("rows=%+v", rows)
	}
}

func TestSessionID(t *testing.T) {
	if SessionID(sid+"-drain") != sid || SessionID(sid+"-unblock") != sid || SessionID(sid+"-unstick") != sid || SessionID(sid+"-handoff") != "" {
		t.Error("SessionID shape wrong")
	}
}

func TestDeadSessionUnstickActorIsReleased(t *testing.T) {
	e := newEnv(t)
	e.session(100, sid, started)
	e.ps(100, "", errors.New("exit 1"))
	e.transcript(sid, 7*time.Hour)
	e.list(row("b-1", sid+"-unstick"))
	e.expectRelease("b-1", sid+"-unstick", now.Add(-7*time.Hour).Format(time.RFC3339))
	rows := e.pass(false)
	if len(rows) != 1 || rows[0].Outcome != OutcomeReleased || e.updates() != 1 {
		t.Fatalf("rows=%+v updates=%d", rows, e.updates())
	}
}
