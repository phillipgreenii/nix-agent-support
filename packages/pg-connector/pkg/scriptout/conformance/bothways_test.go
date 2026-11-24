package conformance

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
)

// goldenTypes decodes each golden fixture into the exported type of its
// message, rejecting unknown fields, and returns the value for a round trip.
var goldenTypes = map[string]func() any{
	"request":               func() any { return &scriptout.Request{} },
	"error":                 func() any { return &scriptout.Error{} },
	"response-success":      func() any { return &scriptout.Response{} },
	"response-error":        func() any { return &scriptout.Response{} },
	"capabilities-response": func() any { return &scriptout.CapabilitiesResponse{} },
}

// TestBothWays_GoldenDecodesIntoItsType proves the schema direction and the
// type direction agree: every golden fixture decodes into its exported type
// with unknown fields rejected, and the type re-encodes to JSON that still
// validates against the schema of the same message.
func TestBothWays_GoldenDecodesIntoItsType(t *testing.T) {
	for _, name := range MessageTypes() {
		mk, ok := goldenTypes[name]
		if !ok {
			t.Fatalf("message type %q has no Go type registered in goldenTypes", name)
		}
		t.Run(name, func(t *testing.T) {
			raw, err := goldenFS.ReadFile("testdata/golden/" + name + ".json")
			if err != nil {
				t.Fatal(err)
			}
			// Features keeps unknown keys by design, so strictness stops at the
			// vocabulary member, which has its own decoder.
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.DisallowUnknownFields()
			v := mk()
			if err := dec.Decode(v); err != nil {
				t.Fatalf("golden does not decode strictly into its type: %v", err)
			}
			out, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			var back map[string]any
			if err := json.Unmarshal(out, &back); err != nil {
				t.Fatal(err)
			}
			if err := Check(name, back); err != nil {
				t.Fatalf("re-encoded type failed its schema: %v\n%s", err, out)
			}
		})
	}
}

func TestBothWays_ErrorReasonAdditive(t *testing.T) {
	withReason := scriptout.Error{Code: "unavailable", Message: "m", Reason: scriptout.ReasonMigrating}
	b, _ := json.Marshal(withReason)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	if err := Check("error", m); err != nil {
		t.Fatalf("error with reason failed its schema: %v", err)
	}
	b, _ = json.Marshal(scriptout.Error{Code: "unavailable", Message: "m"})
	if bytes.Contains(b, []byte("reason")) {
		t.Fatalf("an error without a reason must not carry the key: %s", b)
	}
}
