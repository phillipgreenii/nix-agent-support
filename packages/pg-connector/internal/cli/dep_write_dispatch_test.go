package cli

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/registry"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// A dependency write over a deployment whose first issue backend lacks the op
// answers unknown_op naming that backend, even though the second answers
// not_found; and a lacking backend is skipped when a later one owns the id.
func TestDispatchWrite_DepOps_UnknownOpRefusal(t *testing.T) {
	const unknownOp = `{"protocolVersion":1,"schemaVersion":1,"error":{"code":"unknown_op","message":"no"}}`
	const notFound = `{"protocolVersion":1,"schemaVersion":1,"error":{"code":"not_found","message":"gone"}}`
	const ok = `{"protocolVersion":1,"schemaVersion":1,"result":{"id":"x","to":"y","type":"blocks","changed":true}}`
	for _, op := range []string{"dep_add", "dep_remove"} {
		t.Run(op, func(t *testing.T) {
			writeFakeBackend(t, "depw-lacking-"+op, unknownOp)
			writeFakeBackend(t, "depw-nf-"+op, notFound)
			writeFakeBackend(t, "depw-ok-"+op, ok)
			refuse, err := registry.Parse([]byte("connector:\n  issue:\n    - depw-lacking-"+op+"\n    - depw-nf-"+op+"\n"), "test.yaml")
			if err != nil {
				t.Fatalf("registry.Parse: %v", err)
			}
			_, err = dispatchWrite(context.Background(), refuse, "issue", op, "x", map[string]string{"id": "x"}, "")
			if !errors.Is(err, scriptout.ErrUnknownOp) || !strings.Contains(err.Error(), "depw-lacking-"+op) {
				t.Fatalf("err = %v, want unknown_op naming the lacking backend", err)
			}
			skip, err := registry.Parse([]byte("connector:\n  issue:\n    - depw-lacking-"+op+"\n    - depw-ok-"+op+"\n"), "test.yaml")
			if err != nil {
				t.Fatalf("registry.Parse: %v", err)
			}
			if _, err := dispatchWrite(context.Background(), skip, "issue", op, "x", map[string]string{"id": "x"}, ""); err != nil {
				t.Fatalf("dispatchWrite: %v", err)
			}
		})
	}
}
