package drain

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/cmdruntest"
)

func landDeps(t *testing.T, res cmdrun.Result) (Deps, *cmdruntest.Fake) {
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("pg-git-lander")).Return(res)
	return Deps{Run: f.Runner()}, f
}

func TestLandStatus_noneAndArgv(t *testing.T) {
	d, f := landDeps(t, cmdruntest.Out(`{"locks":[],"stopped":[],"orphans":[]}`))
	res, err := LandStatus(context.Background(), d, LandStatusParams{Repo: "/abs/repo", Branch: "drain/example-1"})
	if err != nil || res.Stopped != "none" || res.Busy != "no" {
		t.Fatalf("res = %+v err = %v", res, err)
	}
	want := []string{"status", "drain/example-1", "--json", "--repo", "/abs/repo"}
	if got := f.Calls()[0].Args; !reflect.DeepEqual(got, want) {
		t.Errorf("argv = %v, want %v", got, want)
	}
}

func TestLandStatus_stoppedPrintsNextAsGiven(t *testing.T) {
	d, _ := landDeps(t, cmdruntest.Out(`{"locks":[],"stopped":[{"op_id":"op1","operation":"land","branch":"drain/example-1","stage":"rebase","reason":"conflict","next":["pg-git-lander land --continue x","pg-git-lander land --abort x"]}]}`))
	res, err := LandStatus(context.Background(), d, LandStatusParams{Repo: "/r", Branch: "drain/example-1"})
	if !errors.Is(err, ErrLandStopped) || res.Stopped != "yes" || len(res.Entries) != 1 ||
		res.Entries[0].OpID != "op1" || !reflect.DeepEqual(res.Entries[0].Next, []string{"pg-git-lander land --continue x", "pg-git-lander land --abort x"}) {
		t.Fatalf("res = %+v err = %v", res, err)
	}
}

func TestLandStatus_orphanOnlyIsNotStopped(t *testing.T) {
	d, _ := landDeps(t, cmdruntest.Out(`{"locks":[],"stopped":[],"orphans":[{"branch":"pg-git-lander/x"}]}`))
	if res, err := LandStatus(context.Background(), d, LandStatusParams{Repo: "/r"}); err != nil || res.Stopped != "none" {
		t.Fatalf("res = %+v err = %v", res, err)
	}
}

func TestLandStatus_runningLockIsBusyNotStopped(t *testing.T) {
	d, _ := landDeps(t, cmdruntest.Out(`{"locks":[{"state":"running","branch":"drain/example-1"}],"stopped":[]}`))
	res, err := LandStatus(context.Background(), d, LandStatusParams{Repo: "/r"})
	if err != nil || res.Stopped != "none" || res.Busy != "yes" {
		t.Fatalf("res = %+v err = %v", res, err)
	}
}

func TestLandStatus_failures(t *testing.T) {
	d, _ := landDeps(t, cmdruntest.Out(`not json`))
	if _, err := LandStatus(context.Background(), d, LandStatusParams{Repo: "/r"}); err == nil {
		t.Error("bad json must be an error")
	}
	d, _ = landDeps(t, cmdrun.Result{StartErr: errors.New("not found")})
	if _, err := LandStatus(context.Background(), d, LandStatusParams{Repo: "/r"}); !errors.Is(err, ErrToolUnavailable) {
		t.Errorf("err = %v, want ErrToolUnavailable", err)
	}
}
