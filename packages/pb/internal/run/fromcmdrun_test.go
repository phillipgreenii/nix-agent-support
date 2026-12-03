package run

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/cmdruntest"
)

func TestFromCmdrun_successMapsStdoutAndCall(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(cmdruntest.Match("bd", "show", "example-1")).Return(cmdrun.Result{Stdout: []byte("out"), Stderr: []byte("err")})
	r := FromCmdrun(f.Runner())
	res, err := r.Run(context.Background(), "bd", []string{"show", "example-1"},
		Options{Dir: "/d", Env: []string{"A=1"}, Stdin: "in"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Stdout != "out" || res.Stderr != "err" || res.ExitCode != 0 {
		t.Errorf("res = %+v", res)
	}
	c := f.Calls()[0]
	if c.Dir != "/d" || string(c.Stdin) != "in" || c.EnvMode != cmdrun.EnvExact || len(c.Env) != 1 {
		t.Errorf("call = %+v", c)
	}
	if c.OwnProcGroup || c.Timeout != 0 {
		t.Errorf("no timeout must not set OwnProcGroup/Timeout: %+v", c)
	}
}

func TestFromCmdrun_nilEnvInherits(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("git")).Return(cmdrun.Result{})
	if _, err := FromCmdrun(f.Runner()).Run(context.Background(), "git", nil, Options{}); err != nil {
		t.Fatal(err)
	}
	if c := f.Calls()[0]; c.EnvMode != cmdrun.EnvAppend || len(c.Env) != 0 {
		t.Errorf("nil Env must inherit: %+v", c)
	}
}

func TestFromCmdrun_exitCodeBecomesDetailedError(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("bd")).Return(cmdruntest.Fail(13, "mismatch"))
	res, err := FromCmdrun(f.Runner()).Run(context.Background(), "bd", []string{"update"}, Options{})
	if err == nil {
		t.Fatal("want error on non-zero code")
	}
	if res.ExitCode != 13 {
		t.Errorf("ExitCode = %d", res.ExitCode)
	}
	if got := err.Error(); !contains(got, "exit 13") || !contains(got, "mismatch") {
		t.Errorf("err = %q", got)
	}
}

func TestFromCmdrun_timeoutSetsGroupAndWrapsErrTimeout(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("git")).Return(cmdrun.Result{Code: -1, TimedOut: true})
	_, err := FromCmdrun(f.Runner()).Run(context.Background(), "git", []string{"status"}, Options{Timeout: time.Second})
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}
	c := f.Calls()[0]
	if !c.OwnProcGroup || c.Timeout != time.Second || c.WaitDelay != waitDelay {
		t.Errorf("call = %+v", c)
	}
}

func TestFromCmdrun_startErrorNamesTool(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("pg-gwm")).Return(cmdrun.Result{Code: -1, StartErr: errors.New("not found")})
	_, err := FromCmdrun(f.Runner()).Run(context.Background(), "pg-gwm", nil, Options{})
	if err == nil || !contains(err.Error(), "pg-gwm") || !contains(err.Error(), "on PATH") {
		t.Fatalf("err = %v", err)
	}
}

func TestFromCmdrun_nilRunnerUsesExec(t *testing.T) {
	r := FromCmdrun(nil)
	res, err := r.Run(context.Background(), "sh", []string{"-c", "printf hi"}, Options{})
	if err != nil || res.Stdout != "hi" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestFromCmdrun_startErrorWrapsErrStart(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("pg-gwm")).Return(cmdrun.Result{Code: -1, StartErr: errors.New("not found")})
	_, err := FromCmdrun(f.Runner()).Run(context.Background(), "pg-gwm", nil, Options{})
	if !errors.Is(err, ErrStart) {
		t.Fatalf("err = %v, want ErrStart", err)
	}
}
