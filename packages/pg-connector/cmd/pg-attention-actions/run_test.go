package main

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/attentionactions"
)

const runRegistry = `{
  "schema_version": 1,
  "actions": [
    {"id": "ok", "label": "Dry run", "agent": "allowed", "timeout_seconds": 60,
     "env": {"LANG": "en_US", "FIXED": "1"},
     "argv": ["/nix/store/h-x/bin/tool", "reclaim"]},
    {"id": "noto", "label": "Default timeout", "agent": "allowed",
     "argv": ["/nix/store/h-x/bin/tool"]},
    {"id": "conf-agent", "label": "Needs confirm", "agent": "allowed", "confirm": true,
     "argv": ["/nix/store/h-x/bin/tool"]},
    {"id": "ho", "label": "Human only", "agent": "human_only", "passEnv": ["DISPLAY"],
     "argv": ["/nix/store/h-x/bin/tool", "--apply"]},
    {"id": "ho-conf", "label": "Apply", "agent": "human_only", "confirm": true,
     "argv": ["/nix/store/h-x/bin/tool", "--apply"]},
    {"id": "inter", "label": "Login", "agent": "human_only", "requires_interactive": true,
     "argv": ["/nix/store/h-x/bin/login"]},
    {"id": "badpath", "label": "Bad", "agent": "allowed", "argv": ["/usr/bin/true"]},
    {"id": "missing", "label": "Missing", "agent": "allowed", "argv": ["/nix/store/h-x/bin/gone"]}
  ]
}`

type fakeTTY struct {
	in      *strings.Reader
	out     bytes.Buffer
	openErr error
	opened  int
}

func (f *fakeTTY) Open() (io.ReadWriteCloser, error) {
	f.opened++
	if f.openErr != nil {
		return nil, f.openErr
	}
	return struct {
		io.Reader
		io.Writer
		io.Closer
	}{f.in, &f.out, nopCloser{}}, nil
}

type nopCloser struct{}

func (nopCloser) Close() error { return nil }

type harness struct {
	deps   runDeps
	tty    *fakeTTY
	specs  []runSpec
	result runResult
	env    map[string]string
}

func newHarness(reply string) *harness {
	h := &harness{tty: &fakeTTY{in: strings.NewReader(reply)}, env: map[string]string{}}
	h.deps = runDeps{
		term: h.tty,
		runner: func(s runSpec) (runResult, error) {
			h.specs = append(h.specs, s)
			return h.result, nil
		},
		lookupEnv: func(k string) (string, bool) { v, ok := h.env[k]; return v, ok },
		account:   func() (string, string, error) { return "alice", "/home-x/alice", nil },
		tmpDir:    func() string { return "/var/tmp-x" },
		storeRoot: "/nix/store",
		isFile:    func(p string) bool { return !strings.HasSuffix(p, "/gone") },
		now:       time.Now,
	}
	return h
}

func (h *harness) run(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var o, e bytes.Buffer
	code := executeWith(append([]string{"run"}, args...), writeReg(t, runRegistry), nil, &o, &e, h.deps)
	return code, e.String()
}

func TestGate(t *testing.T) {
	// human_only without --human: exit 5, nothing run, terminal untouched.
	h := newHarness("y\n")
	if code, _ := h.run(t, "ho"); code != 5 || len(h.specs) != 0 {
		t.Fatalf("exit %d runs %d", code, len(h.specs))
	}
	// human_only AND confirm without --human is still exit 5.
	if code, _ := h.run(t, "ho-conf"); code != 5 || len(h.specs) != 0 || h.tty.opened != 0 {
		t.Fatalf("exit %d runs %d", code, len(h.specs))
	}
	// --human runs the same entry.
	if code, _ := h.run(t, "ho", "--human"); code != 0 || len(h.specs) != 1 {
		t.Fatalf("exit %d runs %d", code, len(h.specs))
	}
	// allowed without --human runs.
	h2 := newHarness("")
	if code, _ := h2.run(t, "ok"); code != 0 || len(h2.specs) != 1 {
		t.Fatalf("exit %d runs %d", code, len(h2.specs))
	}
	// a confirm entry without --human is refused, terminal never read.
	if code, _ := h2.run(t, "conf-agent"); code != 3 || len(h2.specs) != 1 || h2.tty.opened != 0 {
		t.Fatalf("exit %d runs %d opened %d", code, len(h2.specs), h2.tty.opened)
	}
}

func TestExitCodes(t *testing.T) {
	cases := []struct {
		name   string
		args   []string
		reply  string
		env    map[string]string
		result runResult
		want   int
		runs   int
	}{
		{"unknown id", []string{"nope"}, "", nil, runResult{}, 2, 0},
		{"grammar", []string{"ok", "-human"}, "", nil, runResult{}, 2, 0},
		{"non-store argv0", []string{"badpath"}, "", nil, runResult{}, 2, 0},
		{"missing argv0", []string{"missing"}, "", nil, runResult{}, 2, 0},
		{"confirm without human", []string{"conf-agent"}, "", nil, runResult{}, 3, 0},
		{"declined", []string{"ho-conf", "--human"}, "n\n", nil, runResult{}, 4, 0},
		{"empty answer declines", []string{"ho-conf", "--human"}, "\n", nil, runResult{}, 4, 0},
		{"human_only", []string{"ho"}, "", nil, runResult{}, 5, 0},
		{"in claude", []string{"ok", "--human"}, "", map[string]string{"CLAUDECODE": "1"}, runResult{}, 6, 0},
		{"empty CLAUDECODE counts", []string{"ok", "--human"}, "", map[string]string{"CLAUDECODE": ""}, runResult{}, 6, 0},
		{"timeout", []string{"ok"}, "", nil, runResult{TimedOut: true, ExitCode: 137}, 124, 1},
		{"child status", []string{"ok"}, "", nil, runResult{ExitCode: 7}, 7, 1},
		{"child 5 is not a refusal", []string{"ok"}, "", nil, runResult{ExitCode: 5}, 5, 1},
		{"confirmed", []string{"ho-conf", "--human"}, "yes\n", nil, runResult{}, 0, 1},
	}
	for _, c := range cases {
		h := newHarness(c.reply)
		h.result = c.result
		for k, v := range c.env {
			h.env[k] = v
		}
		code, _ := h.run(t, c.args...)
		if code != c.want || len(h.specs) != c.runs {
			t.Errorf("%s: exit %d runs %d, want %d and %d", c.name, code, len(h.specs), c.want, c.runs)
		}
	}
}

func TestShowUnknownStill2(t *testing.T) {
	var o, e bytes.Buffer
	if code := execute([]string{"show", "zz"}, writeReg(t, runRegistry), nil, &o, &e); code != 2 {
		t.Fatalf("exit %d", code)
	}
}

func TestNoTerminal(t *testing.T) {
	for _, id := range []string{"ho-conf", "inter"} {
		h := newHarness("y\n")
		h.tty.openErr = errors.New("no tty")
		if code, _ := h.run(t, id, "--human"); code != 3 || len(h.specs) != 0 {
			t.Errorf("%s: exit %d runs %d", id, code, len(h.specs))
		}
	}
}

func TestConfirmPromptOnTerminalOnly(t *testing.T) {
	h := newHarness("y\n")
	var o, e bytes.Buffer
	code := executeWith([]string{"run", "ho-conf", "--human"}, writeReg(t, runRegistry), nil, &o, &e, h.deps)
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if got := h.tty.out.String(); got != `Run "Apply"? [y/N] ` {
		t.Errorf("prompt %q", got)
	}
	if strings.Contains(o.String()+e.String(), "[y/N]") {
		t.Error("prompt leaked to stdout or stderr")
	}
	// the answer never comes from stdin: the child gets no stdin.
	if h.specs[0].Stdin != nil {
		t.Error("non-interactive child got a stdin")
	}
}

func TestInteractiveNoTimeoutAndTTYStdin(t *testing.T) {
	h := newHarness("")
	if code, _ := h.run(t, "inter", "--human"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	s := h.specs[0]
	if s.Timeout != 0 || s.Stdin == nil {
		t.Errorf("timeout %v stdin %v", s.Timeout, s.Stdin)
	}
}

func TestTimeoutValues(t *testing.T) {
	h := newHarness("")
	h.run(t, "ok")
	h.run(t, "noto")
	if h.specs[0].Timeout != 60*time.Second || h.specs[1].Timeout != 300*time.Second {
		t.Errorf("timeouts %v %v", h.specs[0].Timeout, h.specs[1].Timeout)
	}
}

func TestAbsoluteArgvNoPathLookup(t *testing.T) {
	h := newHarness("")
	h.run(t, "ok")
	s := h.specs[0]
	if strings.Join(s.Argv, " ") != "/nix/store/h-x/bin/tool reclaim" || s.Dir != "/home-x/alice" {
		t.Errorf("%v dir %q", s.Argv, s.Dir)
	}
}

func envMap(env []string) map[string]string {
	m := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		m[k] = v
	}
	return m
}

func TestChildEnvironment(t *testing.T) {
	h := newHarness("")
	h.env = map[string]string{
		"PGDR_NOW_CMD": "evil", "XDG_CONFIG_HOME": "/evil", "TMPDIR": "/evil",
		"PATH": "/evil", "DISPLAY": ":0", "TERM": "xterm", "HOME": "/evil",
	}
	h.run(t, "ok")
	m := envMap(h.specs[0].Env)
	want := map[string]string{
		"HOME": "/home-x/alice", "USER": "alice", "LOGNAME": "alice", "TMPDIR": "/var/tmp-x",
		"PATH":            "/etc/profiles/per-user/alice/bin:/run/current-system/sw/bin:/usr/bin:/bin:/usr/sbin:/sbin",
		"XDG_CONFIG_HOME": "/home-x/alice/.config", "XDG_STATE_HOME": "/home-x/alice/.local/state",
		"XDG_CACHE_HOME": "/home-x/alice/.cache", "XDG_DATA_HOME": "/home-x/alice/.local/share",
		"LANG": "en_US", "FIXED": "1",
	}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s = %q, want %q", k, m[k], v)
		}
	}
	for _, k := range []string{"PGDR_NOW_CMD", "DISPLAY", "TERM"} {
		if _, ok := m[k]; ok {
			t.Errorf("%s leaked", k)
		}
	}
	if len(m) != len(want) {
		t.Errorf("unexpected variables: %v", m)
	}
}

func TestEnvTermAndPassEnv(t *testing.T) {
	// passEnv and TERM only for a --human run of a human_only entry; TERM needs a terminal.
	h := newHarness("")
	h.env = map[string]string{"DISPLAY": ":0", "TERM": "xterm"}
	h.run(t, "ho", "--human")
	m := envMap(h.specs[0].Env)
	if m["DISPLAY"] != ":0" {
		t.Errorf("passEnv not copied: %v", m)
	}
	if _, ok := m["TERM"]; ok {
		t.Error("TERM copied without a terminal")
	}
	h.run(t, "inter", "--human")
	if envMap(h.specs[1].Env)["TERM"] != "xterm" {
		t.Error("TERM not copied for a human run with a terminal")
	}
	if _, ok := envMap(h.specs[1].Env)["DISPLAY"]; ok {
		t.Error("DISPLAY copied without passEnv")
	}
}

func TestOutcomeFields(t *testing.T) {
	h := newHarness("")
	h.result = runResult{ExitCode: 3, Start: time.Unix(1, 0), End: time.Unix(2, 0)}
	reg := writeReg(t, runRegistry)
	_ = reg
	a := mustAction(t, "ok")
	o := runAction(a, false, h.deps, io.Discard, io.Discard)
	if o.Outcome != "ran" || o.Exit == nil || *o.Exit != 3 || !o.Start.Equal(time.Unix(1, 0)) {
		t.Errorf("%+v", o)
	}
	o = runAction(mustAction(t, "ho"), false, h.deps, io.Discard, io.Discard)
	if o.Outcome != "refused" || o.Reason == "" || o.Status != 5 {
		t.Errorf("%+v", o)
	}
	h.tty.in = strings.NewReader("n\n")
	if o = runAction(mustAction(t, "ho-conf"), true, h.deps, io.Discard, io.Discard); o.Outcome != "declined" {
		t.Errorf("%+v", o)
	}
	h.result = runResult{TimedOut: true}
	if o = runAction(a, false, h.deps, io.Discard, io.Discard); o.Outcome != "timeout" || o.Exit != nil {
		t.Errorf("%+v", o)
	}
}

func mustAction(t *testing.T, id string) attentionactions.Action {
	t.Helper()
	res := attentionactions.Load(writeReg(t, runRegistry), slog.New(slog.NewTextHandler(io.Discard, nil)))
	a, ok := res.Registry.Action(id)
	if !ok {
		t.Fatalf("no action %s", id)
	}
	return a
}
