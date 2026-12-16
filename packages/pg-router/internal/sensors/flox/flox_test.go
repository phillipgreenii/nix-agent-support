package flox

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/phillipgreenii/pg-router/internal/sensors/sensorcli"
	"github.com/phillipgreenii/pg-router/schemas"
)

var t0 = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

// rig runs the real sensor binary path (sensorcli.Run with the production
// command runner) against a fake flox script in a temp directory.
type rig struct {
	t    *testing.T
	dir  string
	flox string
	out  bytes.Buffer
	errb bytes.Buffer
}

func newRig(t *testing.T, script string) *rig {
	t.Helper()
	r := &rig{t: t, dir: t.TempDir()}
	r.flox = filepath.Join(r.dir, "flox")
	if script != "" {
		if err := os.WriteFile(r.flox, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func (r *rig) run(extra map[string]any) (int, map[string]any) {
	r.t.Helper()
	r.out.Reset()
	r.errb.Reset()
	cfg := map[string]any{"resource": "flox_zr", "dir": r.dir, "flox": r.flox, "timeout": "5s"}
	for k, v := range extra {
		cfg[k] = v
	}
	var b bytes.Buffer
	if err := toml.NewEncoder(&b).Encode(cfg); err != nil {
		r.t.Fatal(err)
	}
	state := r.t.TempDir()
	conf := filepath.Join(state, "config.toml")
	if err := os.WriteFile(conf, b.Bytes(), 0o600); err != nil {
		r.t.Fatal(err)
	}
	code := sensorcli.Run([]string{"flox-sensor", "--raw", "--state-dir", state, "--config", conf},
		sensorcli.Registry{"flox-sensor": New()},
		sensorcli.IO{Stdout: &r.out, Stderr: &r.errb, Getenv: func(string) string { return "" }, Now: func() time.Time { return t0 }})
	line := strings.TrimSpace(r.out.String())
	if line == "" {
		return code, nil
	}
	if err := schemas.ValidateLevelAnswer([]byte(line)); err != nil {
		r.t.Fatalf("line %q fails the schema: %v", line, err)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		r.t.Fatal(err)
	}
	return code, m
}

func (r *rig) level(extra map[string]any) string {
	r.t.Helper()
	code, m := r.run(extra)
	if code != 0 || m == nil {
		r.t.Fatalf("exit %d, stderr %s", code, r.errb.String())
	}
	if m["resource"] != "flox_zr" {
		r.t.Fatalf("resource %v", m["resource"])
	}
	return m["level"].(string)
}

func TestAvailableWhenActivationSucceeds(t *testing.T) {
	r := newRig(t, "echo \"$@\" > \"$0.argv\"\nexit 0\n")
	if got := r.level(nil); got != "AVAILABLE" {
		t.Fatalf("level %s, stderr %s", got, r.errb.String())
	}
	argv, err := os.ReadFile(r.flox + ".argv")
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Join(Args(r.dir), " "); strings.TrimSpace(string(argv)) != want {
		t.Errorf("argv %q, want %q", argv, want)
	}
	if r.errb.Len() != 0 {
		t.Errorf("stderr must be quiet on success: %s", r.errb.String())
	}
}

func TestUnavailableOnNonZeroExitWithStderrTail(t *testing.T) {
	r := newRig(t, "echo 'error: environment lock is stale' >&2\nexit 3\n")
	if got := r.level(nil); got != "UNAVAILABLE" {
		t.Fatalf("level %s", got)
	}
	e := r.errb.String()
	for _, want := range []string{"exit 3", "environment lock is stale", "flox_zr"} {
		if !strings.Contains(e, want) {
			t.Errorf("stderr %q lacks %q", e, want)
		}
	}
}

func TestStderrTailIsBoundedAndKeepsTheEnd(t *testing.T) {
	r := newRig(t, "i=0; while [ $i -lt 200 ]; do echo \"filler line $i\" >&2; i=$((i+1)); done\necho 'the real cause' >&2\nexit 1\n")
	if got := r.level(nil); got != "UNAVAILABLE" {
		t.Fatalf("level %s", got)
	}
	e := r.errb.String()
	if !strings.Contains(e, "the real cause") || len(e) > 600 {
		t.Errorf("stderr not a bounded tail (%d bytes): %s", len(e), e)
	}
}

func TestUnavailableOnTimeout(t *testing.T) {
	r := newRig(t, "sleep 30\n")
	start := time.Now()
	if got := r.level(map[string]any{"timeout": "300ms"}); got != "UNAVAILABLE" {
		t.Fatalf("level %s", got)
	}
	if time.Since(start) > 10*time.Second {
		t.Errorf("timeout not enforced: %s", time.Since(start))
	}
	if !strings.Contains(r.errb.String(), "timeout") {
		t.Errorf("stderr %q lacks the timeout reason", r.errb.String())
	}
}

func TestUnavailableOnMissingBinary(t *testing.T) {
	r := newRig(t, "")
	if got := r.level(nil); got != "UNAVAILABLE" {
		t.Fatalf("level %s", got)
	}
	if !strings.Contains(r.errb.String(), "cannot run") {
		t.Errorf("stderr %q lacks the start failure", r.errb.String())
	}
}

func TestConfigureRejects(t *testing.T) {
	good := map[string]any{"resource": "flox_zr", "dir": "/d", "flox": "/bin/flox", "timeout": "5s"}
	for name, mut := range map[string]func(map[string]any){
		"unknown key":   func(m map[string]any) { m["bogus"] = "x" },
		"no resource":   func(m map[string]any) { delete(m, "resource") },
		"bad resource":  func(m map[string]any) { m["resource"] = "zr" },
		"bare prefix":   func(m map[string]any) { m["resource"] = "flox_" },
		"resource type": func(m map[string]any) { m["resource"] = int64(1) },
		"no dir":        func(m map[string]any) { delete(m, "dir") },
		"relative dir":  func(m map[string]any) { m["dir"] = "d" },
		"no flox":       func(m map[string]any) { delete(m, "flox") },
		"relative flox": func(m map[string]any) { m["flox"] = "flox" },
		"bad timeout":   func(m map[string]any) { m["timeout"] = "x" },
		"zero timeout":  func(m map[string]any) { m["timeout"] = "0s" },
	} {
		m := map[string]any{}
		for k, v := range good {
			m[k] = v
		}
		mut(m)
		if err := New().Configure(sensorcli.Config{Raw: m}); err == nil {
			t.Errorf("%s: must fail", name)
		}
	}
	s := New()
	if err := s.Configure(sensorcli.Config{Raw: good}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(s.Resources(), ","); got != "flox_zr" {
		t.Errorf("resources %s", got)
	}
	if b := s.Bands(); len(b) != 1 || b[0].Resource != "flox_zr" || len(b[0].Bands) != 0 {
		t.Errorf("bands %+v", b)
	}
}

func TestUnconfiguredAnswersNothing(t *testing.T) {
	s := New()
	if s.Resources() != nil || s.Bands() != nil {
		t.Error("unconfigured sensor answers nothing")
	}
	if _, err := s.Measure(t.Context(), sensorcli.Env{}); err == nil {
		t.Error("unconfigured Measure must report no reading")
	}
}

func TestOtherResourceAnswersNothing(t *testing.T) {
	s := New()
	if err := s.Configure(sensorcli.Config{Raw: map[string]any{"resource": "flox_zr", "dir": "/d", "flox": "/bin/flox"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Measure(t.Context(), sensorcli.Env{Resource: "flox_other"}); err == nil {
		t.Error("a different resource must report no reading")
	}
}
