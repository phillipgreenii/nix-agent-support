package hookio

import (
	"encoding/json"
	"errors"
	"fmt"
)

// monitorLabelFields are the Monitor tool_input fields that only label or bound the
// watch. Any field but these and `command` could name something else to run or open.
var monitorLabelFields = map[string]bool{
	"description": true, "timeout_ms": true, "persistent": true,
}

// MonitorAsBash returns the Bash call a Monitor call amounts to: Monitor runs
// `command` in the same shell environment as Bash, so the same text MUST be judged
// the same way. The copy keeps every other field of h.
//
// A non-nil error says the input is not exactly one readable command (no command, a
// WebSocket source, an unknown field, malformed JSON), so the call MUST NOT be
// approved. bash is still non-nil when a command was read next to another field,
// because a refusal that command earns does not depend on that field.
func (h *HookInput) MonitorAsBash() (bash *HookInput, err error) {
	if h.ToolName != "Monitor" {
		return nil, fmt.Errorf("tool is not Monitor, got %s", h.ToolName)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(h.ToolInput, &fields); err != nil {
		return nil, fmt.Errorf("parse Monitor tool_input: %w", err)
	}
	var command *string
	if raw, ok := fields["command"]; ok {
		if err := json.Unmarshal(raw, &command); err != nil {
			return nil, fmt.Errorf("parse Monitor command: %w", err)
		}
	}
	if command == nil {
		return nil, errors.New("the input names no command")
	}
	raw, err := json.Marshal(BashToolInput{Command: *command})
	if err != nil {
		return nil, fmt.Errorf("encode Monitor command: %w", err)
	}
	b := *h
	b.ToolName, b.ToolInput = "Bash", raw
	for name := range fields {
		if name != "command" && !monitorLabelFields[name] {
			return &b, errors.New("the input names a command and a field this rule chain does not read")
		}
	}
	return &b, nil
}
