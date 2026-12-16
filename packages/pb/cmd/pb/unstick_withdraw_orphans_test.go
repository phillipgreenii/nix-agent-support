package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/phillipgreenii/pb/internal/run"
	"github.com/phillipgreenii/pb/internal/unstick"
)

func orphanWorkdir(t *testing.T, ids ...string) string {
	t.Helper()
	w := filepath.Join(t.TempDir(), "w")
	if err := os.Mkdir(w, 0o700); err != nil {
		t.Fatal(err)
	}
	st := unstick.PrepareState{Start: "2026-10-10T12:00:00Z", Now: "2026-10-10T12:00:00Z", OrphanRequests: ids}
	if err := unstick.WritePrepare(filepath.Join(w, unstick.PrepareFile), st); err != nil {
		t.Fatal(err)
	}
	return w
}

func withdrawArgs(id string) []string {
	return []string{"withdraw", "--request", id, "--responder", "agent", "--bd-dir", unstickRoot, "--actor", "me"}
}

func helperEnv(f *run.FakeRunner, have bool) unstickEnv {
	env := testEnv(f)
	env.LookPath = func(string) (string, error) {
		if have {
			return "/bin/support-request", nil
		}
		return "", errors.New("not found")
	}
	return env
}

func TestWithdrawOrphans_oneCallPerIDAndClassification(t *testing.T) {
	w := orphanWorkdir(t, "r-1", "r-2", "r-3", "r-4")
	f := run.NewFakeRunner()
	f.AddResponse("support-request", withdrawArgs("r-1"), run.Result{Stdout: "outcome=withdrawn ids=r-1\n"}, nil)
	f.AddResponse("support-request", withdrawArgs("r-2"),
		run.Result{Stdout: "outcome=refused reason=blocks-open-bead\n", ExitCode: 5}, errors.New("exit 5"))
	f.AddResponse("support-request", withdrawArgs("r-3"),
		run.Result{Stdout: "outcome=failed stage=close\n", ExitCode: 3}, errors.New("exit 3"))
	f.AddResponse("support-request", withdrawArgs("r-4"), run.Result{}, errors.New("exec failed"))
	out, _, err := execUnstick(helperEnv(f, true), "", "withdraw-orphans", "--workdir", w, "--actor", "me", "--root", unstickRoot)
	if got, want := out, "outcome=withdrawn count=1 refused=r-2 failed=r-3,r-4\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
	if exitCodeFor(err) != 3 {
		t.Errorf("exit = %d (%v), want 3 when a call failed", exitCodeFor(err), err)
	}
	calls := f.Calls()
	if len(calls) != 4 {
		t.Fatalf("want 4 helper calls, got %d", len(calls))
	}
	for i, id := range []string{"r-1", "r-2", "r-3", "r-4"} {
		if calls[i].Name != "support-request" || !reflect.DeepEqual(calls[i].Args, withdrawArgs(id)) {
			t.Errorf("call %d = %s %v", i, calls[i].Name, calls[i].Args)
		}
	}
}

func TestWithdrawOrphans_allWithdrawnAndEmpty(t *testing.T) {
	w := orphanWorkdir(t, "r-1")
	f := run.NewFakeRunner()
	f.AddResponse("support-request", withdrawArgs("r-1"), run.Result{Stdout: "outcome=withdrawn ids=r-1\n"}, nil)
	out, _, err := execUnstick(helperEnv(f, true), "", "withdraw-orphans", "--workdir", w, "--actor", "me", "--root", unstickRoot)
	if err != nil || out != "outcome=withdrawn count=1 refused= failed=\n" {
		t.Errorf("out=%q err=%v", out, err)
	}
	w = orphanWorkdir(t)
	out, _, err = execUnstick(helperEnv(run.NewFakeRunner(), true), "", "withdraw-orphans", "--workdir", w, "--actor", "me", "--root", unstickRoot)
	if err != nil || out != "outcome=withdrawn count=0 refused= failed=\n" {
		t.Errorf("empty: out=%q err=%v", out, err)
	}
}

func TestWithdrawOrphans_noHelperSkips(t *testing.T) {
	w := orphanWorkdir(t, "r-1")
	f := run.NewFakeRunner()
	out, _, err := execUnstick(helperEnv(f, false), "", "withdraw-orphans", "--workdir", w, "--actor", "me", "--root", unstickRoot)
	if err != nil || out != "outcome=skipped reason=no-helper\n" {
		t.Errorf("out=%q err=%v", out, err)
	}
	if len(f.Calls()) != 0 {
		t.Errorf("nothing may run without the helper: %v", f.Calls())
	}
}

func TestWithdrawOrphans_rootResolvedLikePrepare(t *testing.T) {
	w := orphanWorkdir(t, "r-1")
	f := run.NewFakeRunner()
	f.AddResponse("support-request", withdrawArgs("r-1"), run.Result{Stdout: "outcome=withdrawn ids=r-1\n"}, nil)
	env := helperEnv(f, true)
	env.Getenv = func(k string) string {
		if k == "PN_WORKSPACE_ROOT" {
			return unstickRoot
		}
		return ""
	}
	if _, _, err := execUnstick(env, "", "withdraw-orphans", "--workdir", w, "--actor", "me"); err != nil {
		t.Fatal(err)
	}
	if len(f.Calls()) != 1 {
		t.Errorf("calls = %v", f.Calls())
	}
}

func TestWithdrawOrphans_usage(t *testing.T) {
	w := orphanWorkdir(t)
	env := helperEnv(run.NewFakeRunner(), true)
	for name, args := range map[string][]string{
		"no workdir": {"withdraw-orphans", "--actor", "me", "--root", unstickRoot},
		"no actor":   {"withdraw-orphans", "--workdir", w, "--root", unstickRoot},
	} {
		if _, _, err := execUnstick(env, "", args...); exitCodeFor(err) != 2 {
			t.Errorf("%s: exit %d (%v), want 2", name, exitCodeFor(err), err)
		}
	}
	if _, _, err := execUnstick(env, "", "withdraw-orphans", "--workdir", t.TempDir()+"/none", "--actor", "me", "--root", unstickRoot); err == nil || !strings.Contains(err.Error(), "workdir") {
		t.Errorf("a missing workdir must be rejected: %v", err)
	}
}

func TestPrepare_recordsOrphanRequests(t *testing.T) {
	const export = `{"_type":"issue","id":"r-1","status":"open","issue_type":"support-request","updated_at":"2026-10-10T09:00:00Z"}
{"_type":"issue","id":"r-2","status":"open","issue_type":"support-request","updated_at":"2026-10-10T09:00:00Z"}
{"_type":"issue","id":"b-1","status":"blocked","issue_type":"task","updated_at":"2026-10-10T09:00:00Z","dependencies":[{"issue_id":"b-1","depends_on_id":"r-2","type":"blocks"}]}
`
	const ready = `{"data":[{"id":"r-1","status":"open","issue_type":"support-request"},{"id":"r-2","status":"open","issue_type":"support-request"}],"schema_version":1}`
	w := filepath.Join(t.TempDir(), "w")
	f := run.NewFakeRunner()
	bdScript(f, w, ready)
	env := testEnv(&exportRunner{FakeRunner: f, content: export})
	if _, _, err := execUnstick(env, "", "prepare", "--root", unstickRoot, "--workdir", w); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(w, unstick.OrphanRequestsFile)); got != "r-1\n" {
		t.Errorf("orphan list = %q", got)
	}
	if got := readFile(t, filepath.Join(w, unstick.LiveReasonsFile)); got != "b-1 support-request\n" {
		t.Errorf("live reasons = %q", got)
	}
	if got := readFile(t, filepath.Join(w, "triage-live.txt")); got != "b-1\n" {
		t.Errorf("live = %q", got)
	}
	st, err := unstick.ReadPrepare(filepath.Join(w, unstick.PrepareFile))
	if err != nil || !reflect.DeepEqual(st.OrphanRequests, []string{"r-1"}) {
		t.Errorf("prepare.json orphans = %v (%v)", st.OrphanRequests, err)
	}
}
