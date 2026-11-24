package main

import "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"

// newInvoker is the umbrella's composition root for backend invocation: the
// one place that chooses what runs a backend op. Production execs the
// backend binary; a test replaces this function in TestMain, or sets a
// Registry's invoker directly to drive a verb in process.
var newInvoker = func() scriptout.Invoker { return scriptout.ExecInvoker{} }

// backendInvoker returns the registry's invoker, the composition root's invoker
// when none was injected (a nil or zero Registry).
func (r *Registry) backendInvoker() scriptout.Invoker {
	if r == nil || r.invoker == nil {
		return newInvoker()
	}
	return r.invoker
}
