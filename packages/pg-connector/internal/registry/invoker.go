package registry

import "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"

// NewInvoker is the umbrella's composition root for backend invocation: the
// one place that chooses what runs a backend op. Production execs the
// backend binary; a test replaces this function in TestMain, or calls
// SetInvoker on a Registry to drive a verb in process.
var NewInvoker = func() scriptout.Invoker { return scriptout.ExecInvoker{} }

// SetInvoker injects the invoker this registry runs backend ops through.
func (r *Registry) SetInvoker(inv scriptout.Invoker) { r.invoker = inv }

// backendInvoker returns the registry's invoker, the composition root's invoker
// when none was injected (a nil or zero Registry).
func (r *Registry) backendInvoker() scriptout.Invoker {
	if r == nil || r.invoker == nil {
		return NewInvoker()
	}
	return r.invoker
}
