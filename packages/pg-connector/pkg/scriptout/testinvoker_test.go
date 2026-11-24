package scriptout

import (
	"context"
	"encoding/json"

	"github.com/phillipgreenii/x/cmdrun"
)

// execRunner is the test-only runner the tests in this package swap (nil means
// cmdrun.Exec). Production code has no such variable: it hands the runner to
// ExecInvoker, so these helpers build one per call.
var execRunner cmdrun.Runner

func testInvoker() ExecInvoker { return ExecInvoker{Run: execRunner} }

func invokeTest(ctx context.Context, binary, op string, args any, config json.RawMessage) (*Response, error) {
	return testInvoker().Invoke(ctx, Target{Name: binary, Command: []string{binary}}, op, args, config)
}

func invokeCapabilitiesTest(ctx context.Context, binary string) (*CapabilitiesResponse, error) {
	return testInvoker().InvokeCapabilities(ctx, Target{Name: binary, Command: []string{binary}})
}

func invokeTargetTest(ctx context.Context, t Target, op string, args any, config json.RawMessage) (*Response, error) {
	return testInvoker().Invoke(ctx, t, op, args, config)
}

func invokeCapabilitiesTargetTest(ctx context.Context, t Target) (*CapabilitiesResponse, error) {
	return testInvoker().InvokeCapabilities(ctx, t)
}
