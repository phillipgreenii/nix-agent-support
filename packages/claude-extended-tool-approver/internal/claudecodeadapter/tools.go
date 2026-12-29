package claudecodeadapter

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"unicode"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/effectgraph"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/effectpolicy"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hooktypes"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/pggwmconfig"
)

// This file maps the non-Bash, non-file tools to effect graphs: the
// first-party agent-control tools (no filesystem or network effect, so a
// one-node graph with no effects), WebFetch and WebSearch, and MCP tools.
// The mapping only states what effects a call has; the verdict comes from
// effectpolicy's general policies (NetworkAccess for the fetched host,
// RemoteMutation for an MCP operation). A tool not listed here still
// abstains through Evaluate's unsupported-tool error.

// firstPartyNoEffectTools are the first-party tools whose calls have no
// filesystem, network or exec effect the engine can observe: they spawn or
// message agents, schedule wakeups, manage the task list, load a skill or
// ask the user. The set is the tools the legacy claude-tools rule approved
// (its approvedTools map, including TaskStop and the search/lookup tools).
// ExitPlanMode and EnterPlanMode are deliberately absent: they gate the
// native plan-review transition and must abstain. KillShell is absent too
// (the legacy rule gated it by an ownership check). Monitor is absent because
// it runs a command or opens a socket: see monitor.go.
var firstPartyNoEffectTools = map[string]bool{
	"Agent": true, "AskQuestion": true, "AskUserQuestion": true,
	"CronCreate": true, "CronDelete": true, "CronList": true,
	"ReadLints": true, "SemanticSearch": true, "Skill": true,
	"SwitchMode": true, "Task": true, "TaskCreate": true,
	"TaskOutput": true, "TaskUpdate": true, "TodoWrite": true,
	"ToolSearch": true, "WebSearch": true,
	"StructuredOutput": true, "ScheduleWakeup": true, "TaskStop": true,
	"TaskList": true, "TaskGet": true, "SendMessage": true,
	"EnterWorktree": true, "Workflow": true, "ReportFindings": true,
	"ListAgents": true, "SubagentHandback": true, "BashOutput": true,
}

// webFetchDefaultHosts are the hosts a WebFetch call may read without
// operator configuration (the legacy webfetch rule's allowlist). They are
// added to the vetted hosts of a WebFetch evaluation only; NetworkAccess
// still decides.
var webFetchDefaultHosts = []string{
	"github.com", "raw.githubusercontent.com", "api.github.com",
	"objects.githubusercontent.com", "registry.npmjs.org",
	"docs.anthropic.com", "code.claude.com", "marketplace.visualstudio.com",
	"nodejs.org", "developer.mozilla.org", "pkg.go.dev", "pypi.org",
	"crates.io", "nixos.org", "wiki.nixos.org",
}

// IsNonBashTool reports whether the adapter models toolName by evaluateNonBashTool
// or, for Monitor, evaluateMonitor.
func IsNonBashTool(toolName string) bool {
	return firstPartyNoEffectTools[toolName] || toolName == "Monitor" || toolName == "WebFetch" || strings.HasPrefix(toolName, "mcp__")
}

// editToolPath returns the target path of a file-edit tool call and the
// tool_input field it came from.
func editToolPath(input *hookio.HookInput) (path, source string, err error) {
	if input.ToolName == "NotebookEdit" {
		var ti struct {
			NotebookPath string `json:"notebook_path"`
		}
		if err := json.Unmarshal(input.ToolInput, &ti); err != nil {
			return "", "", fmt.Errorf("parse NotebookEdit tool_input: %w", err)
		}
		return ti.NotebookPath, "tool_input.notebook_path", nil
	}
	p, err := input.FilePath()
	return p, "tool_input.file_path", err
}

// planModeCap enforces ADR 0075 P2 for every tool path: in plan mode the hook
// never approves a call whose graph carries a write or exec effect, so such an
// Approve is demoted to Abstain. A pure read (ls, git status, a Read call)
// keeps its Approve, and a Reject or Abstain is never changed.
func planModeCap(input *hookio.HookInput, resp evalcontract.Response) evalcontract.Response {
	if input.PermissionMode != "plan" || resp.Decision != evalcontract.Approve {
		return resp
	}
	for _, n := range resp.Interpreted.Nodes {
		for _, e := range n.Effects {
			if writesOrExecutes(e) {
				resp.Decision = evalcontract.Abstain
				resp.Reason = "plan mode: a write or exec is never approved (" + n.Label + ": " + e.String() + ")"
				return resp
			}
		}
	}
	return resp
}

// writesOrExecutes reports whether e changes state outside the evaluated shell
// or runs code. It lists the effects that are neither and answers true for
// everything else, so an effect kind added later is capped in plan mode until
// it is reviewed here.
func writesOrExecutes(e cmddesc.Effect) bool {
	switch e.Kind {
	case cmddesc.EffectPath:
		// A standard device sink (`2>/dev/null` as an operand) stores nothing.
		return e.Access.IsWrite() && !hooktypes.IsSafeRedirectTarget(e.Path)
	case cmddesc.EffectRemote:
		// "read" and "remote-read" are the read operations of the open
		// vocabulary (effectpolicy.RemoteMutation); a dry run changes nothing.
		// A fetch writes this clone's refs, so it is not a read.
		return e.Operation != "read" && e.Operation != "remote-read" && !e.DryRun
	case cmddesc.EffectNet:
		// An ssh or scp connection is only the transport: the remote command
		// and the copied paths carry their own effects.
		return e.Direction == cmddesc.NetOutbound && e.NetProducer == ""
	case cmddesc.EffectStdio, cmddesc.EffectChdir, cmddesc.EffectEnv,
		cmddesc.EffectProgram, cmddesc.EffectKeyMaterial:
		// Shell-local state, a credential reference, and program text whose
		// own effects the dialect interpreter emits separately.
		return false
	default:
		return true
	}
}

func singleNodeGraph(label string, effects []cmddesc.Effect) effectgraph.Graph {
	return effectgraph.Graph{Nodes: []effectgraph.Node{{ID: "n0", Kind: effectgraph.NodeCommand, Label: label, Effects: effects}}}
}

// BuildNonBashToolGraph builds the one-node graph for a first-party, WebFetch
// or MCP tool call.
func BuildNonBashToolGraph(input *hookio.HookInput) (effectgraph.Graph, error) {
	switch {
	case firstPartyNoEffectTools[input.ToolName]:
		return singleNodeGraph(input.ToolName, nil), nil
	case input.ToolName == "WebFetch":
		return buildWebFetchGraph(input)
	case strings.HasPrefix(input.ToolName, "mcp__"):
		return singleNodeGraph(input.ToolName, []cmddesc.Effect{mcpEffect(input.ToolName)}), nil
	}
	return effectgraph.Graph{}, fmt.Errorf("claudecodeadapter: %s is not a non-Bash tool", input.ToolName)
}

func buildWebFetchGraph(input *hookio.HookInput) (effectgraph.Graph, error) {
	raw := input.WebFetchURL()
	if raw == "" {
		return effectgraph.Graph{}, fmt.Errorf("claudecodeadapter: WebFetch has no url")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return effectgraph.Graph{}, fmt.Errorf("claudecodeadapter: WebFetch url: %w", err)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return effectgraph.Graph{}, fmt.Errorf("claudecodeadapter: WebFetch url has no host")
	}
	effects := []cmddesc.Effect{{
		Kind: cmddesc.EffectNet, Host: host, Direction: cmddesc.NetInbound,
		Method: "GET", Source: "tool_input.url",
	}}
	// A GitHub release asset is an executable payload: not something a page
	// fetch policy may clear, so the call carries an opaque effect.
	if host == "github.com" {
		seg := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(seg) >= 5 && seg[2] == "releases" && seg[3] == "download" {
			effects = append(effects, cmddesc.Effect{Kind: cmddesc.EffectOpaque, Detail: "GitHub release binary download", Source: "tool_input.url"})
		}
	}
	return singleNodeGraph("WebFetch("+host+")", effects), nil
}

// mcpEffect states an MCP call as a remote operation: "read" when the tool
// name leads with a read verb and carries no mutating verb, "mutate"
// otherwise (RemoteMutation leaves that to consent).
func mcpEffect(toolName string) cmddesc.Effect {
	op := "mutate"
	if mcpReadOnly(toolName) {
		op = "read"
	}
	server := strings.TrimPrefix(toolName, "mcp__")
	if i := strings.Index(server, "__"); i >= 0 {
		server = server[:i]
	}
	return cmddesc.Effect{Kind: cmddesc.EffectRemote, Resource: "mcp:" + server, Operation: op, Source: "tool_name"}
}

// mcpAllowedTools are read-only MCP tools whose names carry no read verb.
var mcpAllowedTools = map[string]bool{
	"mcp__Atlassian-MCP-Server__atlassianUserInfo":               true,
	"mcp__Atlassian-MCP-Server__getAccessibleAtlassianResources": true,
	"mcp__Atlassian-MCP-Server__getJiraIssue":                    true,
	"mcp__Atlassian-MCP-Server__search":                          true,
	"mcp__Notion__notion-fetch":                                  true,
}

var mcpReadVerbs = map[string]bool{
	"search": true, "get": true, "list": true, "read": true, "fetch": true, "check": true,
}

var mcpMutatingVerbs = map[string]bool{
	"create": true, "edit": true, "update": true, "transition": true,
	"delete": true, "add": true, "remove": true, "set": true,
	"post": true, "put": true, "patch": true, "write": true,
	"insert": true, "replace": true, "upload": true, "send": true,
	"archive": true, "move": true, "rename": true, "cancel": true,
	"close": true, "reopen": true, "assign": true, "publish": true,
	"unpublish": true, "duplicate": true, "revoke": true, "grant": true,
	"merge": true, "purge": true, "clear": true, "drop": true, "comment": true,
}

// mcpReadOnly: a read verb among the first two tokens of the tool segment and
// no mutating verb anywhere in it, or an exact-name allowlist entry.
func mcpReadOnly(toolName string) bool {
	if mcpAllowedTools[toolName] {
		return true
	}
	name := strings.TrimPrefix(toolName, "mcp__")
	if i := strings.LastIndex(name, "__"); i >= 0 {
		name = name[i+2:]
	}
	toks := identTokens(name)
	for _, t := range toks {
		if mcpMutatingVerbs[t] {
			return false
		}
	}
	if len(toks) > 2 {
		toks = toks[:2]
	}
	for _, t := range toks {
		if mcpReadVerbs[t] {
			return true
		}
	}
	return false
}

// identTokens splits an identifier into lowercase words at '-', '_' and
// camelCase boundaries.
func identTokens(s string) []string {
	var b strings.Builder
	var prev rune
	for i, r := range s {
		switch {
		case r == '-' || r == '_':
			b.WriteByte(' ')
		case unicode.IsUpper(r) && i > 0 && (unicode.IsLower(prev) || unicode.IsDigit(prev)):
			b.WriteByte(' ')
			b.WriteRune(unicode.ToLower(r))
		default:
			b.WriteRune(unicode.ToLower(r))
		}
		prev = r
	}
	return strings.Fields(b.String())
}

func evaluateNonBashTool(input *hookio.HookInput, cfg RequestConfig, policies []effectpolicy.Policy, graphPolicies []effectpolicy.GraphPolicy) (evalcontract.Response, error) {
	g, err := BuildNonBashToolGraph(input)
	if err != nil {
		return evalcontract.Response{}, err
	}
	addWorktreeEffects(&g, input, cfg)
	rc := cfg
	if input.ToolName == "WebFetch" {
		rc.VettedHosts = append(append([]string{}, cfg.VettedHosts...), webFetchDefaultHosts...)
	}
	pctx := effectpolicy.BuildPolicyContext(request(input, rc))
	return effectpolicy.EvaluateGraph(g, g, policies, graphPolicies, pctx), nil
}

// addWorktreeEffects states the worktree-creating effect of EnterWorktree and of
// an Agent call with isolation "worktree" (rule R-4: effectpolicy.PgGwmWorktree
// judges it), but only when the session cwd lies in a repository pg-gwm manages,
// so a call elsewhere keeps its no-effect approval. The effect is the git-dir
// write `git worktree add` carries (Source "implicit", like a git verb's own
// declared git-dir write, so the P5 direct-git-dir-write rule does not apply),
// and the session's PG_GWM_EXCEPTION variable
// (these tools carry no environment of their own) rides on the same node as the
// exception marker.
func addWorktreeEffects(g *effectgraph.Graph, input *hookio.HookInput, cfg RequestConfig) {
	if len(g.Nodes) != 1 {
		return
	}
	switch input.ToolName {
	case "EnterWorktree":
	case "Agent":
		var in struct {
			Isolation string `json:"isolation"`
		}
		if json.Unmarshal(input.ToolInput, &in) != nil || in.Isolation != "worktree" {
			return
		}
	default:
		return
	}
	main, ok := pggwmconfig.MainCheckout(input.CWD)
	if !ok {
		return
	}
	if _, listed := pgGwmRepos(input, cfg)[main]; !listed {
		return
	}
	n := &g.Nodes[0]
	n.Effects = append(n.Effects, cmddesc.Effect{
		Kind: cmddesc.EffectPath, Path: ".git/worktrees", Access: cmddesc.AccessModify,
		Source: "implicit", WorktreeCreating: true,
	})
	if v, set := snapshotOrProcess(cfg.EnvSnapshot)[effectpolicy.PgGwmExceptionEnv]; set {
		n.Effects = append(n.Effects, cmddesc.Effect{
			Kind: cmddesc.EffectEnv, EnvName: effectpolicy.PgGwmExceptionEnv, EnvSet: true, EnvValue: v, Source: "session",
		})
	}
}
