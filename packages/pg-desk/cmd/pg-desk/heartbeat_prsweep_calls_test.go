package main

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/cmdruntest"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/connector"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/pipeline"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// The calls trailer of the heartbeat's PR sweep: the last stdout line, one JSON
// object with the sweep's calls per (site, callee, reason).

func sweepStdout(t *testing.T, rs *riStore) (stdout, stderr string) {
	t.Helper()
	st, err := store.Open(rs.path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	var outb, errb bytes.Buffer
	c := &cobra.Command{}
	c.SetContext(context.Background())
	c.SetOut(&outb)
	c.SetErr(&errb)
	runPRSweep(c, st, heartbeatClock())
	return outb.String(), errb.String()
}

func seedHiddenFinishedPR(t *testing.T, rs *riStore, n int) {
	t.Helper()
	seedAnchoredPR(t, rs, n, prSweepNow.Add(-config.DefaultSweepMaxAge-time.Hour))
	rs.exec(t, `UPDATE entity SET facts = ? WHERE entity_type = 'pr' AND entity_id = ?`, riFacts("closed", true, "me"), riID(n))
	rs.exec(t, `INSERT INTO annotation (repo, entity_type, entity_id, key, value, origin, set_by, set_at)
	            VALUES ('o/r','pr',?,'hidden','{"value":true,"reason":"x"}','pg-desk','t','2026-10-01T00:00:00Z')`, riID(n))
}

func TestPRSweepTrailerReportsAnAnnounceNotFound(t *testing.T) {
	withReleaseVersion(t)
	withHeartbeatClock(t, 0)
	rs := newRIStore(t)
	seedHiddenFinishedPR(t, rs, 1)
	withFakeHydrator(t, &fakeHydrator{})
	fake := cmdruntest.New(t)
	fake.On(cmdruntest.Any).Return(cmdrun.Result{Code: -1, StartErr: exec.ErrNotFound})
	defer connector.Use(fake.Runner())()
	focusInject = focusInjectRouter
	t.Cleanup(func() { focusInject = func(context.Context, string) error { return nil } })

	out, errOut := sweepStdout(t, rs)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	last := lines[len(lines)-1]
	want := `{"calls":[{"site":"pr-sweep.announce","callee":"pg-router","reason":"not_found","n":1}]}`
	if last != want {
		t.Errorf("last stdout line = %q, want %q", last, want)
	}
	if !strings.Contains(errOut, "1 failed") {
		t.Errorf("stderr = %q, want the failed count", errOut)
	}
	st, _ := store.Open(rs.path)
	defer func() { _ = st.Close() }()
	run, ok, err := st.LastPRSweepRun(context.Background())
	if err != nil || !ok || !strings.HasPrefix(run.FirstError, "not_found: ") {
		t.Errorf("first error = %q (ok=%v err=%v), want the not_found reason first", run.FirstError, ok, err)
	}
}

func TestPRSweepTrailerReportsOkRefreshedAndRefused(t *testing.T) {
	withReleaseVersion(t)
	withHeartbeatClock(t, 0)
	rs := newRIStore(t)
	seedAnchoredPR(t, rs, 1, prSweepNow.Add(-config.DefaultSweepMaxAge-time.Hour))
	withFakeHydrator(t, &fakeHydrator{res: pipeline.EntityChangeResult{Written: true, Version: 2}})
	out, _ := sweepStdout(t, rs)
	want := `{"calls":[{"site":"pr-sweep.refresh","callee":"pg-connector","reason":"ok","n":1}]}`
	if strings.TrimSpace(out) != want {
		t.Errorf("ok stdout = %q, want %q", out, want)
	}

	withHeartbeatClock(t, 0)
	rs2 := newRIStore(t)
	seedAnchoredPR(t, rs2, 1, prSweepNow.Add(-config.DefaultSweepMaxAge-time.Hour))
	withFakeHydrator(t, &fakeHydrator{res: pipeline.EntityChangeResult{Degraded: "stale"}})
	out, _ = sweepStdout(t, rs2)
	want = `{"calls":[{"site":"pr-sweep.refresh","callee":"pg-connector","reason":"refused","n":1}]}`
	if strings.TrimSpace(out) != want {
		t.Errorf("degraded stdout = %q, want %q", out, want)
	}

	withHeartbeatClock(t, 0)
	rs3 := newRIStore(t)
	seedAnchoredPR(t, rs3, 1, prSweepNow.Add(-config.DefaultSweepMaxAge-time.Hour))
	withFakeHydrator(t, &fakeHydrator{err: connector.ResultError(cmdrun.Result{Code: 2})})
	out, _ = sweepStdout(t, rs3)
	want = `{"calls":[{"site":"pr-sweep.refresh","callee":"pg-connector","reason":"exit_nonzero","n":1}]}`
	if strings.TrimSpace(out) != want {
		t.Errorf("client error stdout = %q, want %q", out, want)
	}
}

func TestPRSweepSelectingNothingPrintsNoTrailer(t *testing.T) {
	withReleaseVersion(t)
	withHeartbeatClock(t, 0)
	rs := newRIStore(t)
	withFakeHydrator(t, &fakeHydrator{})
	if out, _ := sweepStdout(t, rs); out != "" {
		t.Errorf("stdout = %q, want none", out)
	}
}
