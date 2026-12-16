// Package flox implements flox-sensor: the resource flox_<name> is AVAILABLE
// only while `<flox> -q activate -d <dir> -- /usr/bin/true` exits 0 within a
// timeout, which proves the flox environment in <dir> (the monorepo's global
// worktree) can be activated by the router's roles.
//
// The unknown value of this resource is the worst level: a failed activation, a
// timeout, a flox binary that is missing or not executable all answer
// UNAVAILABLE, and the reason (exit code, timeout or the redacted stderr tail)
// goes to stderr. A role that needs flox therefore never starts while flox is
// broken.
//
// Config keys: resource (required, flox_<name>), dir (required, the directory
// holding .flox), flox (required, the absolute path of the flox binary: the
// router's pull environment is minimal), timeout (duration, default 60s).
//
// Exported names: Sensor, New, TrueBinary and the argv builder Args.
package flox

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/phillipgreenii/x/cmdrun"

	"github.com/phillipgreenii/pg-router/internal/sensors/failsig"
	"github.com/phillipgreenii/pg-router/internal/sensors/levels"
	"github.com/phillipgreenii/pg-router/internal/sensors/sensorcli"
)

// TrueBinary is the payload the probe activates the environment around.
const TrueBinary = "/usr/bin/true"

// DefaultTimeout bounds one activation probe.
const DefaultTimeout = 60 * time.Second

const (
	reasonUnit   = "ok"
	maxErrorTail = 300
)

// Args returns the fixed argv (after the flox binary) for directory dir.
func Args(dir string) []string {
	return []string{"-q", "activate", "-d", dir, "--", TrueBinary}
}

// Sensor is the flox-sensor probe.
type Sensor struct {
	// Run is the command seam (production: cmdrun.Exec).
	Run      cmdrun.Runner
	Resource string
	Dir      string
	Flox     string
	Timeout  time.Duration
}

// New returns a Sensor on the production command runner. It answers nothing
// until configured.
func New() *Sensor { return &Sensor{Run: cmdrun.Exec, Timeout: DefaultTimeout} }

// Resources implements sensorcli.Sensor.
func (s *Sensor) Resources() []string {
	if s.Resource == "" {
		return nil
	}
	return []string{s.Resource}
}

// Bands implements sensorcli.Sensor: a two-level scale has no bands.
func (s *Sensor) Bands() []levels.Info {
	if s.Resource == "" {
		return nil
	}
	return []levels.Info{levels.NoBands(s.Resource, reasonUnit)}
}

// Configure implements sensorcli.Sensor.
func (s *Sensor) Configure(cfg sensorcli.Config) error {
	if err := cfg.CheckKeys("resource", "dir", "flox", "timeout"); err != nil {
		return err
	}
	res, err := cfg.String("resource", "")
	if err != nil {
		return err
	}
	if !strings.HasPrefix(res, "flox_") || len(res) == len("flox_") {
		return fmt.Errorf("config key resource: want flox_<name>, got %q", res)
	}
	dir, err := cfg.String("dir", "")
	if err != nil {
		return err
	}
	if dir == "" || !filepath.IsAbs(dir) {
		return fmt.Errorf("config key dir: want an absolute directory, got %q", dir)
	}
	bin, err := cfg.String("flox", "")
	if err != nil {
		return err
	}
	if bin == "" || !filepath.IsAbs(bin) {
		return fmt.Errorf("config key flox: want the absolute path of the flox binary, got %q", bin)
	}
	timeout, err := cfg.Duration("timeout", DefaultTimeout)
	if err != nil {
		return err
	}
	if timeout <= 0 {
		return fmt.Errorf("config key timeout: must be positive")
	}
	s.Resource, s.Dir, s.Flox, s.Timeout = res, dir, bin, timeout
	return nil
}

// Measure implements sensorcli.Sensor.
func (s *Sensor) Measure(ctx context.Context, env sensorcli.Env) ([]levels.Observation, error) {
	if s.Resource == "" {
		return nil, levels.ErrNoReading
	}
	if env.Resource != "" && env.Resource != s.Resource {
		return nil, levels.ErrNoReading
	}
	level, why := s.verdict(ctx)
	if why != "" && env.Stderr != nil {
		fmt.Fprintf(env.Stderr, "flox-sensor: %s: %s\n", s.Resource, why)
	}
	return []levels.Observation{{
		Resource:    s.Resource,
		Scale:       levels.Binary,
		Level:       level,
		BypassDwell: env.Refresh,
	}}, nil
}

func (s *Sensor) verdict(ctx context.Context) (string, string) {
	res := s.Run(ctx, cmdrun.Call{Name: s.Flox, Args: Args(s.Dir), Timeout: s.Timeout, OwnProcGroup: true})
	switch {
	case res.StartErr != nil:
		return levels.Binary.Worst(), fmt.Sprintf("cannot run %s: %v", s.Flox, res.StartErr)
	case res.TimedOut:
		return levels.Binary.Worst(), fmt.Sprintf("timeout: flox activate -d %s took longer than %s", s.Dir, s.Timeout)
	case res.CtxErr != nil:
		return levels.Binary.Worst(), fmt.Sprintf("flox activate -d %s ended early: %v", s.Dir, res.CtxErr)
	case res.OK():
		return levels.Binary.Best(), ""
	}
	return levels.Binary.Worst(), fmt.Sprintf("flox activate -d %s failed: exit %d: %s", s.Dir, res.Code, tailOf(string(res.Stderr)))
}

// tailOf redacts the whole text first, THEN keeps at most maxErrorTail bytes
// from the end.
func tailOf(text string) string {
	r := strings.Join(strings.Fields(failsig.Redact(text)), " ")
	if len(r) <= maxErrorTail {
		return r
	}
	r = r[len(r)-maxErrorTail:]
	for len(r) > 0 && !utf8.RuneStart(r[0]) {
		r = r[1:]
	}
	return strings.TrimSpace(r)
}
