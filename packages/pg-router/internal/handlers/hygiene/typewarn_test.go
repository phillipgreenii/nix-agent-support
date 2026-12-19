package hygiene

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/pg-router/internal/handlers/beads"
	"github.com/phillipgreenii/pg-router/internal/handlers/config"
	"github.com/phillipgreenii/pg-router/internal/handlers/executor"
	"github.com/phillipgreenii/pg-router/internal/handlers/handlerstate"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
)

// typesBD answers `bd config get types.custom` only.
type typesBD struct {
	out   string
	err   error
	calls int
}

func (b *typesBD) Run(_ context.Context, args ...string) (string, error) {
	b.calls++
	if strings.Join(args, " ") != "config get types.custom" {
		return "", errors.New("unexpected call " + strings.Join(args, " "))
	}
	return b.out, b.err
}

type recLog struct{ recs []map[string]any }

func (l *recLog) Emit(_, kind, _ string, f map[string]any) error {
	m := map[string]any{"kind": kind}
	for k, v := range f {
		m[k] = v
	}
	l.recs = append(l.recs, m)
	return nil
}

func jrole(name, beadsDir, repo string, bd beads.Runner) janitorRole {
	return janitorRole{
		role: roles.Role{Name: name, CCPool: &roles.CCPoolConfig{BeadsDir: beadsDir}},
		cfg:  config.Config{RepoRoot: repo},
		deps: executor.Deps{BD: bd},
	}
}

// INV-CCH-46: one support_request_type_missing record (role, tracker) per run
// for each tracker the run's roles work that lacks the type.
func TestWarnMissingRequestType(t *testing.T) {
	missing := &typesBD{out: "(not set)\n"}
	missing2 := &typesBD{out: "merge-request"}
	present := &typesBD{out: "support-request"}
	unreadable := &typesBD{err: errors.New("bd down")}
	log := &recLog{}
	warned := warnMissingRequestType(context.Background(), log, []janitorRole{
		jrole("a", "", "/repo-a", missing),
		jrole("b", "", "/repo-a", missing), // same tracker: warned once
		jrole("c", "/beads-c", "/repo-a", missing2),
		jrole("d", "", "/repo-d", present),
		jrole("e", "", "/repo-e", unreadable), // unreadable: the stop itself degrades
		jrole("f", "", "/repo-f", nil),        // no bd seam: skipped
	})
	if strings.Join(warned, ",") != "/repo-a,/beads-c" || len(log.recs) != 2 {
		t.Fatalf("warned %v, records %v", warned, log.recs)
	}
	if r := log.recs[0]; r["kind"] != beads.EventTypeMissing || r["role"] != "a" || r["tracker"] != "/repo-a" {
		t.Errorf("record = %v", r)
	}
	if r := log.recs[1]; r["role"] != "c" || r["tracker"] != "/beads-c" {
		t.Errorf("record = %v", r)
	}
	if missing.calls != 1 {
		t.Errorf("a tracker is read once per run, got %d", missing.calls)
	}
	if got := warnMissingRequestType(context.Background(), nil, []janitorRole{jrole("a", "", "/r", missing)}); got != nil {
		t.Errorf("no log, no warning: %v", got)
	}
}

// The janitor run itself writes the warning to the handler's event log.
func TestJanitor_runWritesTheTypeMissingWarning(t *testing.T) {
	f := newJanitorFixture(t, [2]string{"worker", ""})
	bd := &typesBD{out: ""}
	var out strings.Builder
	code := serveJanitor(context.Background(), &out, f.opts, func(config.Config, roles.Role) executor.Deps {
		d := f.mkDeps(config.Config{}, roles.Role{})
		d.BD = bd
		return d
	}, (&recorder{}).passes())
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	b, err := os.ReadFile(filepath.Join(f.stateDir, handlerstate.EventLogName))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) == nil && m["kind"] == beads.EventTypeMissing {
			n++
			if m["role"] != "worker" || m["level"] != "warn" {
				t.Errorf("record = %v", m)
			}
			if _, ok := m["tracker"]; !ok {
				t.Errorf("record lacks tracker: %v", m)
			}
		}
	}
	if n != 1 {
		t.Errorf("want one type-missing record, got %d in:\n%s", n, b)
	}
}
