package claudecodeadapter

import (
	"encoding/json"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// TestRmFilesystemRootRejects: a delete whose resolved target is exactly the
// filesystem root is Forbidden through the general path fact, so the effect
// engine Rejects it; deletes elsewhere keep their verdicts (ADR 0068).
func TestRmFilesystemRootRejects(t *testing.T) {
	bash := func(c string) string {
		b, _ := json.Marshal(map[string]string{"command": c})
		return string(b)
	}
	for _, c := range []string{"rm -rf /", "rm -rf /.", "rm -r -- /", "env X=y rm -rf /"} {
		t.Run(c, func(t *testing.T) {
			resp, err := evalRaw(t, "", "Bash", bash(c))
			if err != nil {
				t.Fatal(err)
			}
			if resp.Decision != evalcontract.Reject {
				t.Fatalf("got %v (%s), want reject", resp.Decision, resp.Reason)
			}
		})
	}
	t.Run("rm -rf /etc unchanged", func(t *testing.T) {
		resp, err := evalRaw(t, "", "Bash", bash("rm -rf /etc"))
		if err != nil {
			t.Fatal(err)
		}
		if resp.Decision != evalcontract.Abstain {
			t.Fatalf("got %v (%s), want abstain", resp.Decision, resp.Reason)
		}
	})
	t.Run("rm -rf /tmp/x not rejected", func(t *testing.T) {
		resp, err := evalRaw(t, "", "Bash", bash("rm -rf /tmp/x"))
		if err != nil {
			t.Fatal(err)
		}
		if resp.Decision == evalcontract.Reject {
			t.Fatalf("rejected (%s)", resp.Reason)
		}
	})
}
