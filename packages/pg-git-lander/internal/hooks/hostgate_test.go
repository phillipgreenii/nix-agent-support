package hooks_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-git-lander/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-git-lander/internal/hooks"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-git-lander/internal/outcome"
)

// fakeHost reports the readings of script in order, repeating the last; each
// reading is consumed by one load sample.
type fakeHost struct {
	loads   []float64
	cmp     float64
	samples int
}

func (h *fakeHost) Load1(context.Context) (float64, error) {
	i := min(h.samples, len(h.loads)-1)
	h.samples++
	return h.loads[i], nil
}
func (h *fakeHost) CompressorPct(context.Context) (float64, error) { return h.cmp, nil }

// fakeClock advances only when Sleep is called, so a one-hour wait takes no
// real time.
type fakeClock struct {
	now    time.Time
	sleeps []time.Duration
}

func (c *fakeClock) Now() time.Time { return c.now }
func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.sleeps = append(c.sleeps, d)
	c.now = c.now.Add(d)
	return nil
}

func TestHostGate(t *testing.T) {
	t.Parallel()
	f := newFx(t, 2)
	marker := filepath.Join(f.scripts, "ran")
	runs := func() int {
		b, _ := os.ReadFile(marker)
		return strings.Count(string(b), "ran")
	}
	gated := func(g config.HostGate, host *fakeHost) (hooks.PointResult, *fakeClock) {
		clk := &fakeClock{now: time.Unix(1000, 0)}
		f.r.Host, f.r.Clock, f.r.GatePoll = host, clk, time.Minute
		h := hk(f.script("entry", "echo ran >> "+marker))
		h.HostGate = &g
		return f.run(hooks.PointPreMergeVerify, h), clk
	}
	before := runs()

	t.Run("passes at once below the threshold", func(t *testing.T) {
		host := &fakeHost{loads: []float64{10}}
		res, clk := gated(config.HostGate{MaxLoad1: 40, MaxWait: time.Hour}, host)
		if res.Failure != nil || len(clk.sleeps) != 0 || host.samples != 1 || runs() != before+1 {
			t.Fatalf("failure=%+v sleeps=%v samples=%d runs=%d", res.Failure, clk.sleeps, host.samples, runs())
		}
	})
	t.Run("waits, then passes when the load drops", func(t *testing.T) {
		host := &fakeHost{loads: []float64{90, 60, 41, 39}}
		res, clk := gated(config.HostGate{MaxLoad1: 40, MaxWait: time.Hour}, host)
		if res.Failure != nil || len(clk.sleeps) != 3 || host.samples != 4 || runs() != before+2 {
			t.Fatalf("failure=%+v sleeps=%v samples=%d runs=%d", res.Failure, clk.sleeps, host.samples, runs())
		}
	})
	t.Run("waits on the compressor share too", func(t *testing.T) {
		host := &fakeHost{loads: []float64{1}, cmp: 30}
		res, clk := gated(config.HostGate{MaxCompressorPct: 25, MaxWait: 3 * time.Minute}, host)
		if res.Failure == nil || res.Failure.Kind != hooks.HostBusy || len(clk.sleeps) != 3 ||
			!strings.Contains(res.Failure.StderrTail, "compressor") {
			t.Fatalf("failure=%+v sleeps=%v", res.Failure, clk.sleeps)
		}
	})
	t.Run("stops host-busy after max_wait and never starts the entry", func(t *testing.T) {
		n := runs()
		host := &fakeHost{loads: []float64{200}}
		res, clk := gated(config.HostGate{MaxLoad1: 40, MaxWait: 150 * time.Second}, host)
		if res.Failure == nil || res.Failure.Kind != hooks.HostBusy {
			t.Fatalf("failure = %+v", res.Failure)
		}
		if e := res.Failure.Effect(); e.Stop == nil || *e.Stop != outcome.StopHostBusy {
			t.Fatalf("effect = %+v", e)
		}
		if runs() != n || len(res.Records) != 0 {
			t.Fatalf("the entry ran: runs=%d records=%d", runs(), len(res.Records))
		}
		// 150s in 60s polls: 60, 60, then the 30s left.
		if len(clk.sleeps) != 3 || clk.sleeps[2] != 30*time.Second {
			t.Fatalf("sleeps = %v", clk.sleeps)
		}
		if !strings.Contains(res.Failure.StderrTail, "load 200.0") {
			t.Fatalf("message = %q", res.Failure.StderrTail)
		}
	})
	t.Run("the entry's timeout starts after the gate passes", func(t *testing.T) {
		// A gate wait of a fake hour is longer than the entry's 1s timeout;
		// the entry still passes because only its own run is timed.
		host := &fakeHost{loads: []float64{99, 99, 99, 1}}
		clk := &fakeClock{now: time.Unix(0, 0)}
		f.r.Host, f.r.Clock, f.r.GatePoll = host, clk, 20*time.Minute
		h := hk(f.script("quick", "echo ran >> "+marker))
		h.Timeout = time.Second
		h.HostGate = &config.HostGate{MaxLoad1: 40, MaxWait: 2 * time.Hour}
		n := runs()
		res := f.run(hooks.PointPreMergeVerify, h)
		if res.Failure != nil || runs() != n+1 || clk.now.Sub(time.Unix(0, 0)) != time.Hour {
			t.Fatalf("failure=%+v runs=%d waited=%v", res.Failure, runs(), clk.now.Sub(time.Unix(0, 0)))
		}
	})
	t.Run("an interrupted wait returns the context error", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		f.r.Host, f.r.Clock = &fakeHost{loads: []float64{200}}, &fakeClock{now: time.Unix(0, 0)}
		h := hk(f.script("never", "echo ran >> "+marker))
		h.HostGate = &config.HostGate{MaxLoad1: 40, MaxWait: time.Hour}
		n := runs()
		_, err := f.r.RunPoint(ctx, hooks.PointInput{Point: hooks.PointPreMergeVerify, Hooks: []config.Hook{h}, Facts: f.facts()})
		if err == nil || runs() != n {
			t.Fatalf("err=%v runs=%d", err, runs())
		}
	})
	t.Run("an entry without host_gate never reads the host", func(t *testing.T) {
		host := &fakeHost{loads: []float64{500}}
		f.r.Host, f.r.Clock = host, &fakeClock{now: time.Unix(0, 0)}
		n := runs()
		res := f.run(hooks.PointPreMergeVerify, hk(f.script("plain", "echo ran >> "+marker)))
		if res.Failure != nil || host.samples != 0 || runs() != n+1 {
			t.Fatalf("failure=%+v samples=%d", res.Failure, host.samples)
		}
	})
}

func TestParseHostReadings(t *testing.T) {
	t.Parallel()
	if v, err := hooks.ParseSysctlLoadavg("{ 12.50 8.00 3.25 }\n"); err != nil || v != 12.5 {
		t.Errorf("sysctl: %v %v", v, err)
	}
	if v, err := hooks.ParseProcLoadavg("0.42 0.30 0.20 1/100 999\n"); err != nil || v != 0.42 {
		t.Errorf("proc: %v %v", v, err)
	}
	if _, err := hooks.ParseSysctlLoadavg(""); err == nil {
		t.Error("empty vm.loadavg must fail")
	}
	vm := "Mach Virtual Memory Statistics: (page size of 16384 bytes)\nPages free:                               1000.\nPages occupied by compressor:           262144.\n"
	// 262144 pages x 16384 B = 4 GiB of a 16 GiB host = 25%.
	if v, err := hooks.ParseVMStatCompressorPct(vm, 16<<30); err != nil || v != 25 {
		t.Errorf("vm_stat: %v %v", v, err)
	}
	if _, err := hooks.ParseVMStatCompressorPct("nothing\n", 16<<30); err == nil {
		t.Error("vm_stat without the lines must fail")
	}
}
