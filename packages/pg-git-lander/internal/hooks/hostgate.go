package hooks

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-git-lander/internal/config"
)

// DefaultGatePoll is how often a waiting host gate samples the host again.
const DefaultGatePoll = 15 * time.Second

// HostReader samples the host for a host_gate. A reading that cannot be taken
// returns an error and its condition is treated as met: an unreadable signal
// must not hold every land back forever.
type HostReader interface {
	// Load1 is the 1-minute load average.
	Load1(ctx context.Context) (float64, error)
	// CompressorPct is the share of RAM, in percent, the memory compressor
	// occupies.
	CompressorPct(ctx context.Context) (float64, error)
}

// Clock is the time seam of the gate wait.
type Clock interface {
	Now() time.Time
	// Sleep waits d or until ctx ends, returning ctx's error then.
	Sleep(ctx context.Context, d time.Duration) error
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }
func (realClock) Sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// busyReason returns why the host is busy for gate, or "" when every
// configured condition is met (or unreadable).
func busyReason(ctx context.Context, h HostReader, g *config.HostGate) string {
	if g.MaxLoad1 > 0 {
		if l, err := h.Load1(ctx); err == nil && l > g.MaxLoad1 {
			return fmt.Sprintf("1-minute load %.1f is above max_load1 %.1f", l, g.MaxLoad1)
		}
	}
	if g.MaxCompressorPct > 0 {
		if c, err := h.CompressorPct(ctx); err == nil && c > g.MaxCompressorPct {
			return fmt.Sprintf("memory compressor holds %.1f%% of RAM, above max_compressor_pct %.1f", c, g.MaxCompressorPct)
		}
	}
	return ""
}

// hostGate waits for the entry's host_gate to pass. It reports "" when the
// entry may start, or the last busy reason once max_wait has passed. The wait
// samples every poll interval; it ends early with ctx's error.
func (r *Runner) hostGate(ctx context.Context, g *config.HostGate) (string, error) {
	host, clk, poll := r.Host, r.Clock, r.GatePoll
	if host == nil {
		host = SystemHost{}
	}
	if clk == nil {
		clk = realClock{}
	}
	if poll <= 0 {
		poll = DefaultGatePoll
	}
	deadline := clk.Now().Add(g.MaxWait)
	for {
		why := busyReason(ctx, host, g)
		if why == "" {
			return "", nil
		}
		left := deadline.Sub(clk.Now())
		if left <= 0 {
			return fmt.Sprintf("host busy for %s: %s", g.MaxWait, why), nil
		}
		if err := clk.Sleep(ctx, min(poll, left)); err != nil {
			return "", err
		}
	}
}

// SystemHost reads the real host: load from /proc/loadavg or sysctl, the
// compressor share from vm_stat on macOS (other systems have no compressor
// reading, so that condition never holds a run back there).
type SystemHost struct{}

// Load1 implements HostReader.
func (SystemHost) Load1(ctx context.Context) (float64, error) {
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		return ParseProcLoadavg(string(b))
	}
	out, err := exec.CommandContext(ctx, "sysctl", "-n", "vm.loadavg").Output()
	if err != nil {
		return 0, err
	}
	return ParseSysctlLoadavg(string(out))
}

// CompressorPct implements HostReader.
func (SystemHost) CompressorPct(ctx context.Context) (float64, error) {
	if runtime.GOOS != "darwin" {
		return 0, fmt.Errorf("no compressor reading on %s", runtime.GOOS)
	}
	vm, err := exec.CommandContext(ctx, "vm_stat").Output()
	if err != nil {
		return 0, err
	}
	mem, err := exec.CommandContext(ctx, "sysctl", "-n", "hw.memsize").Output()
	if err != nil {
		return 0, err
	}
	total, err := strconv.ParseFloat(strings.TrimSpace(string(mem)), 64)
	if err != nil {
		return 0, err
	}
	return ParseVMStatCompressorPct(string(vm), total)
}

// ParseProcLoadavg reads the first field of /proc/loadavg.
func ParseProcLoadavg(s string) (float64, error) {
	f := strings.Fields(s)
	if len(f) == 0 {
		return 0, fmt.Errorf("empty loadavg")
	}
	return strconv.ParseFloat(f[0], 64)
}

// ParseSysctlLoadavg reads the 1-minute value of `sysctl -n vm.loadavg`
// ("{ 1.20 3.40 5.60 }").
func ParseSysctlLoadavg(s string) (float64, error) {
	f := strings.Fields(strings.NewReplacer("{", " ", "}", " ").Replace(s))
	if len(f) == 0 {
		return 0, fmt.Errorf("empty vm.loadavg")
	}
	return strconv.ParseFloat(f[0], 64)
}

// ParseVMStatCompressorPct is the compressor's share of totalBytes of RAM, in
// percent, from vm_stat output: the page size is in its first line and the
// compressor's pages on its "Pages occupied by compressor" line.
func ParseVMStatCompressorPct(vmStat string, totalBytes float64) (float64, error) {
	if totalBytes <= 0 {
		return 0, fmt.Errorf("unknown RAM size")
	}
	var pageSize, pages float64
	var gotSize, gotPages bool
	for _, line := range strings.Split(vmStat, "\n") {
		switch {
		case strings.Contains(line, "page size of"):
			i := strings.Index(line, "page size of")
			f := strings.Fields(line[i+len("page size of"):])
			if len(f) > 0 {
				if v, err := strconv.ParseFloat(f[0], 64); err == nil {
					pageSize, gotSize = v, true
				}
			}
		case strings.HasPrefix(strings.TrimSpace(line), "Pages occupied by compressor:"):
			v := strings.TrimSuffix(strings.TrimSpace(line[strings.Index(line, ":")+1:]), ".")
			if n, err := strconv.ParseFloat(v, 64); err == nil {
				pages, gotPages = n, true
			}
		}
	}
	if !gotSize || !gotPages {
		return 0, fmt.Errorf("vm_stat output has no page size or compressor line")
	}
	return pages * pageSize / totalBytes * 100, nil
}
