package cli

import (
	"context"
	"errors"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/registry"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// A backend that fails (the old script exited 7 with nothing on stdout) is a
// degraded row carrying the error text, answered by the in-process fake
// invoker instead of a spawned shell script.
func TestFanOutAuthStatus_InjectedInvoker_FailureIsDegradedRow(t *testing.T) {
	t.Parallel()
	fake := &fakeInvoker{Answer: func(c fakeInvokeCall) (*scriptout.Response, error) {
		if c.Target.Name == "backend-bad" {
			return nil, errors.New("scriptout: backend-bad: exit status 7 (stderr: status exploded)")
		}
		return &scriptout.Response{ProtocolVersion: scriptout.ProtocolVersion, Result: []byte(`{"state":"OK"}`)}, nil
	}}
	reg := &registry.Registry{}
	reg.SetInvoker(fake)

	out := FanOutAuthStatus(context.Background(), reg, []string{"backend-fine", "backend-bad"})
	if len(out.Sources) != 2 {
		t.Fatalf("sources = %+v", out.Sources)
	}
	if out.Sources[0].Status != SourceSucceeded {
		t.Errorf("fine = %+v", out.Sources[0])
	}
	if got := out.Sources[1]; got.Status != SourceDegraded || got.Reason == "" {
		t.Errorf("bad = %+v, want degraded with a reason", got)
	}
	if out.ExitCode() != 5 {
		t.Errorf("ExitCode = %d, want 5 (partial failure)", out.ExitCode())
	}
}
