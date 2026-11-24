package main

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// fakeInvokeCall is one call a fakeInvoker received.
type fakeInvokeCall struct {
	Target scriptout.Target
	Op     string
	Args   any
	Config json.RawMessage
}

// fakeInvoker is a scriptout.Invoker that answers in process: no script, no
// PATH edit, no environment variable, so a test that injects it through
// Registry.invoker can run in parallel with every other test. Its own state is
// per instance, guarded by mu.
type fakeInvoker struct {
	// Answer returns the response or error for one call.
	Answer func(c fakeInvokeCall) (*scriptout.Response, error)
	// Caps returns the capabilities response; nil means an empty success.
	Caps func(t scriptout.Target) (*scriptout.CapabilitiesResponse, error)

	mu    sync.Mutex
	calls []fakeInvokeCall
}

func (f *fakeInvoker) Invoke(_ context.Context, t scriptout.Target, op string, args any, config json.RawMessage) (*scriptout.Response, error) {
	c := fakeInvokeCall{Target: t, Op: op, Args: args, Config: config}
	f.mu.Lock()
	f.calls = append(f.calls, c)
	f.mu.Unlock()
	return f.Answer(c)
}

func (f *fakeInvoker) InvokeCapabilities(_ context.Context, t scriptout.Target) (*scriptout.CapabilitiesResponse, error) {
	if f.Caps == nil {
		return &scriptout.CapabilitiesResponse{ProtocolVersion: scriptout.ProtocolVersion}, nil
	}
	return f.Caps(t)
}

// Calls returns a copy of the calls received so far, in arrival order.
func (f *fakeInvoker) Calls() []fakeInvokeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeInvokeCall(nil), f.calls...)
}

var _ scriptout.Invoker = (*fakeInvoker)(nil)
