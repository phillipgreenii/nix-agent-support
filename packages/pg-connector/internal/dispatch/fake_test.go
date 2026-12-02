package dispatch

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/registry"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
	"github.com/phillipgreenii/x/cmdrun"
)

// In-process fake backends: a backend invocation is a cmdrun.Call whose Name is
// the backend's registered name, answered by a handler registered under that
// name with no process and no script file.
type fakeHandler func(req string) (stdout string)

var (
	fakeMu       sync.Mutex
	fakeHandlers = map[string]fakeHandler{}
)

func TestMain(m *testing.M) {
	registry.NewInvoker = func() scriptout.Invoker { return scriptout.ExecInvoker{Run: fakeRunner} }
	os.Exit(m.Run())
}

func fakeRunner(ctx context.Context, c cmdrun.Call) cmdrun.Result {
	fakeMu.Lock()
	h, ok := fakeHandlers[c.Name]
	fakeMu.Unlock()
	if !ok {
		return cmdrun.Exec(ctx, c)
	}
	return cmdrun.Result{Stdout: []byte(h(string(c.Stdin)))}
}

func registerFake(t *testing.T, name string, h fakeHandler) {
	t.Helper()
	fakeMu.Lock()
	prev, had := fakeHandlers[name]
	fakeHandlers[name] = h
	fakeMu.Unlock()
	t.Cleanup(func() {
		fakeMu.Lock()
		defer fakeMu.Unlock()
		if had {
			fakeHandlers[name] = prev
		} else {
			delete(fakeHandlers, name)
		}
	})
}

// writeFakeBackend registers a fake backend named name that always replies stdout.
func writeFakeBackend(t *testing.T, name, stdout string) {
	t.Helper()
	registerFake(t, name, func(string) string { return stdout + "\n" })
}

// writeEchoFakeBackend registers a fake that replies with a success envelope
// whose result is the entire received request, so a test can observe what was sent.
func writeEchoFakeBackend(t *testing.T, name string) {
	t.Helper()
	registerFake(t, name, func(req string) string {
		return `{"protocolVersion":1,"schemaVersion":1,"result":` + strings.TrimRight(req, "\n") + "}\n"
	})
}
