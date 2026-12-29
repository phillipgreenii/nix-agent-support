package claudecodeadapter

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/effectgraph"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/effectpolicy"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

// The Monitor tool starts a background watch from ONE of two sources: `command`,
// shell text run in the same shell environment as Bash, or `ws`, a WebSocket
// the client opens and streams. It is therefore an exec or network tool, not a
// no-effect one:
//
//   - command is judged by handing it to the Bash route unchanged, so the same
//     text gets the same verdict from either tool;
//   - ws is a request to a host, judged by NetworkAccess like a WebFetch page,
//     but without WebFetch's default documentation hosts;
//   - anything else (neither source, both, an unknown field that could name a
//     third source, a malformed input) has no modeled effect and abstains.

// monitorInput is the Monitor tool_input. Description, TimeoutMS and
// Persistent only label and bound the watch, but they are listed because an
// unlisted field abstains (decodeMonitorInput).
type monitorInput struct {
	Command     *string          `json:"command"`
	WS          *monitorWSSource `json:"ws"`
	Description json.RawMessage  `json:"description"`
	TimeoutMS   json.RawMessage  `json:"timeout_ms"`
	Persistent  json.RawMessage  `json:"persistent"`
}

type monitorWSSource struct {
	URL       string          `json:"url"`
	Protocols json.RawMessage `json:"protocols"`
}

// decodeMonitorInput parses tool_input, refusing a field this adapter does not
// know: a future source must not ride along unread.
func decodeMonitorInput(raw json.RawMessage) (monitorInput, error) {
	var in monitorInput
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return in, fmt.Errorf("parse tool_input: %w", err)
	}
	return in, nil
}

// evaluateMonitor judges a Monitor call by its source. A call that names both
// sources keeps a Reject of its command (the refusal does not depend on which
// source the client would run) and otherwise abstains. An input the adapter
// cannot read is an Abstain with the reason, not an unsupported-tool error.
func evaluateMonitor(input *hookio.HookInput, cfg RequestConfig, reg cmddesc.Registry, policies []effectpolicy.Policy, graphPolicies []effectpolicy.GraphPolicy) (evalcontract.Response, error) {
	in, err := decodeMonitorInput(input.ToolInput)
	if err != nil {
		return abstain(err.Error()), nil
	}
	switch {
	case in.Command != nil:
		raw, err := json.Marshal(map[string]string{"command": *in.Command})
		if err != nil {
			return evalcontract.Response{}, fmt.Errorf("claudecodeadapter: %w", err)
		}
		bash := *input
		bash.ToolName, bash.ToolInput = "Bash", raw
		resp, err := evaluateTool(&bash, cfg, reg, policies, graphPolicies)
		if err != nil {
			return evalcontract.Response{}, err
		}
		if in.WS != nil && resp.Decision != evalcontract.Reject {
			resp.Decision, resp.Reason = evalcontract.Abstain, "Monitor input: it names both a command and a ws source"
		}
		return resp, nil
	case in.WS != nil:
		g, err := buildMonitorWSGraph(in.WS)
		if err != nil {
			return abstain(err.Error()), nil
		}
		return effectpolicy.EvaluateGraph(g, g, policies, graphPolicies, effectpolicy.BuildPolicyContext(request(input, cfg))), nil
	default:
		return abstain("it names neither a command nor a ws source"), nil
	}
}

// abstain is the response for an input whose source cannot be judged.
func abstain(why string) evalcontract.Response {
	return evalcontract.Response{Decision: evalcontract.Abstain, Reason: "Monitor input: " + why}
}

// buildMonitorWSGraph states a ws source as one inbound request to its host.
func buildMonitorWSGraph(ws *monitorWSSource) (effectgraph.Graph, error) {
	u, err := url.Parse(ws.URL)
	if err != nil {
		return effectgraph.Graph{}, fmt.Errorf("ws url: %w", err)
	}
	host := strings.ToLower(u.Hostname())
	if (u.Scheme != "ws" && u.Scheme != "wss") || host == "" {
		return effectgraph.Graph{}, errors.New("ws url is not a ws:// or wss:// url with a host")
	}
	return singleNodeGraph("Monitor(ws "+host+")", []cmddesc.Effect{{
		Kind: cmddesc.EffectNet, Host: host, Direction: cmddesc.NetInbound,
		Method: "GET", Source: "tool_input.ws.url",
	}}), nil
}
