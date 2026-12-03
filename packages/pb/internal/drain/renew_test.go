package drain

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/cmdruntest"
)

func gwmErr(code int, name string) cmdrun.Result {
	return cmdrun.Result{Code: code, Stdout: []byte(`{"error":{"name":"` + name + `","message":"m"}}`)}
}

func renewFake(t *testing.T, r cmdrun.Result, iso string) (RenewResult, *cmdruntest.Fake, error) {
	t.Helper()
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("pg-gwm")).Return(r)
	res, err := Renew(context.Background(), Deps{Run: f.Runner()}, RenewParams{BeadID: "example-1", Repo: "/abs/repo", Isolation: iso})
	return res, f, err
}

func TestRenew_mapping(t *testing.T) {
	cases := []struct {
		name    string
		r       cmdrun.Result
		iso     string
		outcome string
		wantErr error
		next    string
	}{
		{"renewed", cmdruntest.Out(`{"name":"drain/example-1","lease_ttl":"4h","status":"leased"}`), "pg-gwm", RenewRenewed, nil, ""},
		{"not-found is legacy", gwmErr(4, "not-found"), "", RenewNone, nil, ""},
		{"lease-released is legacy", gwmErr(24, "lease-released"), "pg-gwm", RenewNone, nil, ""},
		{"lease-lost", gwmErr(25, "lease-lost"), "pg-gwm", RenewLeaseLost, ErrRenewLeaseLost, "isolate"},
		{"busy", gwmErr(9, "busy"), "", RenewBusy, ErrRenewBusy, "retry"},
		{"code alone maps without a name", cmdrun.Result{Code: 25}, "", RenewLeaseLost, ErrRenewLeaseLost, "isolate"},
		{"pg-gwm absent, legacy", cmdrun.Result{Code: -1, StartErr: errors.New("nf")}, "legacy", RenewNone, nil, ""},
		{"pg-gwm absent, unset", cmdrun.Result{Code: -1, StartErr: errors.New("nf")}, "", RenewNone, nil, ""},
		{"pg-gwm absent, isolation pg-gwm", cmdrun.Result{Code: -1, StartErr: errors.New("nf")}, "pg-gwm", RenewUnavailable, ErrRenewUnavailable, ""},
	}
	for _, c := range cases {
		res, f, err := renewFake(t, c.r, c.iso)
		if res.Outcome != c.outcome || res.Next != c.next || !sameErr(err, c.wantErr) {
			t.Errorf("%s: res = %+v err = %v", c.name, res, err)
		}
		call := strings.Join(f.Calls()[0].Args, " ")
		if !strings.Contains(call, "renew --name drain/example-1") || !strings.Contains(call, "--repo /abs/repo") {
			t.Errorf("%s: call = %s", c.name, call)
		}
	}
	res, _, _ := renewFake(t, gwmErr(4, "not-found"), "")
	if res.Isolation != IsolationLegacy {
		t.Errorf("none must read isolation=legacy: %+v", res)
	}
	res, _, _ = renewFake(t, cmdruntest.Out(`{"lease_ttl":"3h59m"}`), "")
	if res.Isolation != IsolationGwm || res.TTL != "3h59m" {
		t.Errorf("renewed: %+v", res)
	}
}

func TestRenew_brokenExitsWithTheMessage(t *testing.T) {
	_, _, err := renewFake(t, gwmErr(28, "broken"), "pg-gwm")
	if !errors.Is(err, ErrRenewBroken) {
		t.Errorf("err = %v", err)
	}
}

// The real pg-gwm binary (a unit test: single process, fast). Needs the
// pg-gwm testDep; skips without it unless PB_REQUIRE_REAL_TOOLS=1.
func TestRenew_realPgGwm(t *testing.T) {
	repo, _ := gwmFixture(t, 3)
	rr := &recRunner{}
	isolateGwm1(t, rr, repo, "example-r1")
	d := Deps{} // cmdrun.Exec
	res, err := Renew(context.Background(), d, RenewParams{BeadID: "example-r1", Repo: repo, Isolation: IsolationGwm})
	if err != nil || res.Outcome != RenewRenewed || res.Isolation != IsolationGwm || res.TTL == "" {
		t.Fatalf("renew live lease: res = %+v err = %v", res, err)
	}
	// No lease at all: the legacy path.
	res, err = Renew(context.Background(), d, RenewParams{BeadID: "example-never", Repo: repo})
	if err != nil || res.Outcome != RenewNone || res.Isolation != IsolationLegacy {
		t.Fatalf("renew unknown bead: res = %+v err = %v", res, err)
	}
	// Expired and reaped: the lease is lost.
	if o, err := exec.CommandContext(t.Context(), "pg-gwm", "expire", "--name", "drain/example-r1", "--repo", repo, "--format=json").CombinedOutput(); err != nil {
		t.Fatalf("pg-gwm expire: %v: %s", err, o)
	}
	if o, err := exec.CommandContext(t.Context(), "pg-gwm", "reap", "--repo", repo, "--format=json").CombinedOutput(); err != nil {
		t.Fatalf("pg-gwm reap: %v: %s", err, o)
	}
	res, err = Renew(context.Background(), d, RenewParams{BeadID: "example-r1", Repo: repo, Isolation: IsolationGwm})
	if res.Outcome != RenewLeaseLost || !errors.Is(err, ErrRenewLeaseLost) || res.Next != "isolate" {
		t.Errorf("after expire+reap want lease-lost: %+v err = %v", res, err)
	}
	// Released: lease-released or not-found, both the legacy path.
	isolateGwm1(t, rr, repo, "example-r2")
	if _, err := Release(context.Background(), rr, ReleaseParams{RepoPath: repo, BeadID: "example-r2", Landing: LandedFFMerge}); err != nil {
		t.Fatalf("release: %v", err)
	}
	res, err = Renew(context.Background(), d, RenewParams{BeadID: "example-r2", Repo: repo})
	if err != nil || res.Outcome != RenewNone || res.Isolation != IsolationLegacy {
		t.Errorf("renew after release: res = %+v err = %v", res, err)
	}
}

// sameErr reports whether err is nil when want is nil, else wraps want.
func sameErr(err, want error) bool {
	if want == nil {
		return err == nil
	}
	return errors.Is(err, want)
}
