// Package claudecodeadapter is the Claude Code adapter package tc-8og1 item
// 7 (second half) calls for: it converts a real Claude Code
// hookio.HookInput into the effect-graph spike's evalcontract.Request/
// evalcontract.Response shape.
//
// A Bash HookInput is the easy case — its tool_input.command IS shell text,
// so it maps onto evalcontract.Request.Command unchanged and flows through
// effectpolicy.Evaluate exactly as any other spike caller's shell command
// does (internal/cmdparse builds the graph from the parse, same as always).
//
// A Write/Edit/MultiEdit HookInput is NOT shell text — it is a structured
// tool call carrying a file path and content directly, and cmdparse would
// never be asked to parse it. The bead's explicit requirement is that this
// package represent such a call as a ONE-NODE graph (BuildFileToolGraph)
// rather than inventing a parallel, tool-specific judgment path: the one
// node carries exactly the cmddesc.Effect a shell command touching the same
// path would carry, and is folded to a Decision by
// effectpolicy.EvaluateGraph — the IDENTICAL node/graph-policy fold a shell
// command's multi-node graph goes through (see that function's own doc
// comment). This is what makes file policies (NoWriteToSecretPath,
// NoWriteToReadOnlyPath, DeleteAccess, the deletable.Kind.Secrecy
// classification, ...) single-sourced between a Write/Edit tool call and an
// equivalent shell command (`echo x > path`, `sed -i ... path`): both
// become one cmddesc.Effect judged by the same Policy.Judge implementations,
// never two parallel policy trees that could silently drift apart.
//
// Import-cycle note: internal/effectpolicy, internal/effectgraph,
// internal/evalcontract and internal/cmddesc all guard against importing
// internal/hookio directly (the `spike-no-hookio` depguard rule in the root .golangci.yml) — the
// effect-graph spike is deliberately hook-independent. This package is the
// one place in the tree that is EXPECTED to import both: it is the seam
// between the hook boundary and the spike, not a spike-internal package
// itself.
package claudecodeadapter

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/effectgraph"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/effectpolicy"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/knownenv"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/patheval"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/pggwmconfig"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/configrules"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/sweptroots"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/targetspec"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/userconfig"
)

// activeSweptRoots parses the CETA_SWEPT_ROOTS wire form (cfg.SweptRoots, else
// the snapshot or process variable) and keeps only roots whose marker file
// exists. The marker check is I/O, so it lives here at the boundary.
func activeSweptRoots(cfg RequestConfig) []sweptroots.Root {
	raw := cfg.SweptRoots
	if raw == "" {
		raw = snapshotOrProcess(cfg.EnvSnapshot)[sweptroots.EnvName]
	}
	if raw == "" {
		return nil
	}
	return sweptroots.Parse(raw, patheval.Exists)
}

// pgGwmRepos is the managed-repository map for this call: cfg.PgGwmRepos when
// set, else the pg-gwm configuration file, read only for a call that could
// create a worktree (EnterWorktree, an Agent call, or a Bash command naming
// "worktree") because the hook runs on every call.
func pgGwmRepos(input *hookio.HookInput, cfg RequestConfig) map[string][]string {
	if cfg.PgGwmRepos != nil {
		return cfg.PgGwmRepos
	}
	switch input.ToolName {
	case "EnterWorktree", "Agent":
	case "Bash":
		if cmd, err := input.BashCommand(); err != nil || !strings.Contains(cmd, "worktree") {
			return nil
		}
	default:
		return nil
	}
	env := snapshotOrProcess(cfg.EnvSnapshot)
	path := cfg.PgGwmConfigPath
	if path == "" {
		path = pggwmconfig.DefaultPath(func(k string) string { return env[k] })
	}
	repos, err := pggwmconfig.Load(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pg-gwm-worktree: warning: cannot read pg-gwm config %s, failing open: %v\n", path, err)
		return nil
	}
	return repos
}

// RequestConfig carries the OPERATOR-configured fields evalcontract.Request
// holds that a bare hookio.HookInput has no way to express — VettedHosts,
// RemoteLifecycle, KubeContexts/KubeContextDefaultAllow, RemotePaths,
// BuildToolVerbs (see evalcontract.Request's own doc comment for each), plus
// an explicit ProjectRoot override. These are deployment/operator
// configuration threaded in by whoever wires this adapter up (a PreToolUse
// hook binary, a CLI, a test), never data a hook payload itself carries, so
// they are kept on a separate type rather than folded into HookInput.
type RequestConfig struct {
	ProjectRoot string
	VettedHosts []string
	// TargetSpec is the merged P8 target-spec lookup. Every listed ssh-host
	// target of ANY class becomes a vetted host ("vetted means known, not
	// trusted": the class still gates mutation). Nil adds none.
	TargetSpec              *targetspec.Lookup
	RemoteLifecycle         map[string]string
	KubeContexts            map[string]evalcontract.KubeContextRule
	KubeContextDefaultAllow []string
	RemotePaths             map[string][]evalcontract.RemotePathRule
	BuildToolVerbs          []evalcontract.VerbScopedApproval
	// Buildtools is the buildtools block of rules.json. The effect engine reads
	// buildtools.recipeRunners from it (ADR 0144), with the flag data the
	// build-tools rule keeps next to it; nothing else of the block is read.
	Buildtools configrules.BuildtoolsConfig
	// BlockedCommands/ApprovedCommands: see evalcontract.Request.
	BlockedCommands  []string
	ApprovedCommands []string
	// SSHAllowedUsers/SSHPasswordFlagPatterns: see evalcontract.Request.
	SSHAllowedUsers         []string
	SSHPasswordFlagPatterns []string
	// SweptRoots is the CETA_SWEPT_ROOTS wire form (internal/sweptroots); empty
	// falls back to the variable in the env snapshot (or process environment).
	// Only roots whose marker file exists are kept.
	SweptRoots string
	// EnvSnapshot is the environment the known-variable resolver may draw
	// from; nil means the process environment, read once here at the I/O
	// boundary (an empty non-nil map means none). KnownEnvNames overrides
	// the default allowlist (knownenv.Names): non-nil REPLACES it.
	EnvSnapshot   map[string]string
	KnownEnvNames []string
	// PgGwmRepos is the managed-repository map of evalcontract.Request.PgGwmRepos.
	// Nil reads the pg-gwm configuration file (PgGwmConfigPath, else pg-gwm's
	// default path) when a call could create a worktree; an unreadable file fails
	// open (warns on stderr, no repository managed). A non-nil map, even an empty
	// one, is used as is and no file is read, which keeps a corpus row hermetic.
	PgGwmRepos      map[string][]string
	PgGwmConfigPath string
}

// WithUserConfig returns cfg with the user-level categorized remote paths
// (userconfig.Config.RemotePaths) filled in. A cfg that already carries
// RemotePaths keeps them (the caller's explicit value wins, as a corpus row's
// fixture does), and a nil or empty user config changes nothing at all, so a
// caller that never has a user-level file behaves exactly as before.
func (cfg RequestConfig) WithUserConfig(uc *userconfig.Config) RequestConfig {
	if uc == nil || len(uc.RemotePaths) == 0 || cfg.RemotePaths != nil {
		return cfg
	}
	rp := make(map[string][]evalcontract.RemotePathRule, len(uc.RemotePaths))
	for host, rules := range uc.RemotePaths {
		out := make([]evalcontract.RemotePathRule, len(rules))
		for i, r := range rules {
			out[i] = evalcontract.RemotePathRule{Prefix: r.Prefix, Category: r.Category}
		}
		rp[host] = out
	}
	cfg.RemotePaths = rp
	return cfg
}

// vettedHosts is cfg.VettedHosts plus the names of every ssh-host target in
// cfg.TargetSpec, without mutating cfg.VettedHosts.
func vettedHosts(cfg RequestConfig) []string {
	ssh := cfg.TargetSpec.Names(targetspec.TargetKindSSHHost)
	if len(ssh) == 0 {
		return cfg.VettedHosts
	}
	return append(append([]string{}, cfg.VettedHosts...), ssh...)
}

// request builds the evalcontract.Request shell shared by both the Bash and
// the file-tool paths: every RequestConfig field plus the HookInput's own
// CWD. Command is left unset here — BuildBashRequest is the one caller that
// fills it in from BashCommand(); the file-tool path never sets it at all,
// since EvaluateGraph (unlike Evaluate) never reads Request.Command.
func request(input *hookio.HookInput, cfg RequestConfig) evalcontract.Request {
	return evalcontract.Request{
		CWD:                     input.CWD,
		ProjectRoot:             cfg.ProjectRoot,
		VettedHosts:             vettedHosts(cfg),
		RemoteLifecycle:         cfg.RemoteLifecycle,
		KubeContexts:            cfg.KubeContexts,
		KubeContextDefaultAllow: cfg.KubeContextDefaultAllow,
		RemotePaths:             cfg.RemotePaths,
		BuildToolVerbs:          cfg.BuildToolVerbs,
		BlockedCommands:         cfg.BlockedCommands,
		ApprovedCommands:        cfg.ApprovedCommands,
		SSHAllowedUsers:         cfg.SSHAllowedUsers,
		SSHPasswordFlagPatterns: cfg.SSHPasswordFlagPatterns,
		SweptRoots:              activeSweptRoots(cfg),
		PgGwmRepos:              pgGwmRepos(input, cfg),
		EnvSnapshotNames:        envNames(snapshotOrProcess(cfg.EnvSnapshot)),
		KnownEnv:                knownenv.Filter(snapshotOrProcess(cfg.EnvSnapshot), knownenv.Names(cfg.KnownEnvNames)),
	}
}

// BuildBashRequest returns the evalcontract.Request for a Bash HookInput:
// Command is the tool's own tool_input.command, unparsed — cmdparse runs
// inside effectpolicy.Evaluate itself, exactly as it does for every other
// caller of that function. Returns an error when input.ToolName is not
// "Bash" or tool_input cannot be decoded (hookio.HookInput.BashCommand's own
// errors).
func BuildBashRequest(input *hookio.HookInput, cfg RequestConfig) (evalcontract.Request, error) {
	cmd, err := input.BashCommand()
	if err != nil {
		return evalcontract.Request{}, fmt.Errorf("claudecodeadapter: %w", err)
	}
	req := request(input, cfg)
	req.Command = cmd
	return req, nil
}

// fileToolAccess maps a Claude Code file-editing tool name to the
// cmddesc.PathAccess the EQUIVALENT shell command would carry — this one
// lookup is the entire single-sourcing mechanism (see the package doc
// comment): once an access class is picked here, every downstream path
// policy treats the tool call and the equivalent shell command identically,
// because both end up as a cmddesc.Effect carrying the same PathAccess,
// judged by the same Policy.Judge implementation.
//
//   - "Write" -> cmddesc.AccessTruncate. The Write tool creates a new file,
//     or wholesale REPLACES an existing file's content — the write-side
//     behaviour of a plain, non-appending shell redirect (`echo x > path`;
//     effectgraph's own redirectionEffect classifies a bare `>` the
//     identical way — see build.go). AccessCreate would judge identically
//     under every policy in DefaultPolicies today (NoWriteToReadOnlyPath
//     and NoWriteToSecretPath both treat AccessCreate and AccessTruncate
//     the same — see NoWriteToSecretPath's own doc comment, "stays
//     unconditionally Forbidden for AccessCreate and AccessTruncate"), so
//     AccessTruncate is picked as the literal match for the shell
//     equivalent the bead itself names, not as an arbitrary tie-break.
//   - "Edit"/"MultiEdit" -> cmddesc.AccessModify. Both tools change an
//     EXISTING file's content in place (a search/replace, or an ordered
//     list of them for MultiEdit) without touching the rest of the file —
//     matching cmddesc.Effect's own doc comment on AccessModify verbatim
//     ("changes an existing file in place (append, edit)") and the same
//     access class `sed -i` carries (see golden_test.go's
//     sed_inplace_readme). MultiEdit is included alongside Edit because
//     hookio.HookInput.FilePath itself already treats the two uniformly
//     (both read tool_input.file_path the same way) and a MultiEdit is,
//     from the policy layer's perspective, indistinguishable from a single
//     Edit on the same path: neither this package nor cmddesc.Effect
//     carries a "how many edits" fact, and no policy in DefaultPolicies
//     would judge one differently from the other regardless.
var fileToolAccess = map[string]cmddesc.PathAccess{
	"Write":     cmddesc.AccessTruncate,
	"Edit":      cmddesc.AccessModify,
	"MultiEdit": cmddesc.AccessModify,
	// NotebookEdit changes cells of an existing notebook (or inserts a cell)
	// in place: the same access class as Edit, routed through the same path
	// policies so a notebook write to .claude/settings.json is judged like
	// an Edit of it.
	"NotebookEdit": cmddesc.AccessModify,
}

// IsFileEditTool reports whether toolName is one BuildFileToolGraph handles
// (Write, Edit, MultiEdit) — a caller composing Evaluate-shaped routing
// checks this (or calls Evaluate below directly) to decide whether a
// HookInput takes the shell-command path or the one-node-graph path.
func IsFileEditTool(toolName string) bool {
	_, ok := fileToolAccess[toolName]
	return ok
}

// BuildFileToolGraph builds the ONE-NODE graph tc-8og1 item 7 calls for from
// a Write/Edit/MultiEdit HookInput: a single effectgraph.Node of Kind
// NodeCommand carrying exactly one cmddesc.Effect (Kind EffectPath, Path the
// tool's own tool_input.file_path, Access from fileToolAccess), plus the
// File node and Writes edge effectgraph's own builder would have produced
// for the equivalent shell write (build.go's interpret, the "for _, e :=
// range effects" loop at the end). No cmdparse involved anywhere: the path
// comes straight off the tool's structured JSON input, so there is no shell
// text to parse and nothing to be "dynamic" about — Effect.Dynamic is
// always false here, unlike a shell argument that might carry a runtime
// expansion.
//
// Both the structural and interpreted graphs returned are the SAME graph
// value. Unlike effectgraph.BuildStructural/BuildInterpreted's split (which
// exists to show a shell command's pre-interpretation parse structure
// separately from its post-interpretation effects), a file-edit tool call
// has no un-interpreted "structure" of its own: the one fact worth graphing
// — which file, what class of write — IS the effect. Returning the same
// graph for both keeps evalcontract.Response's Structural/Interpreted shape
// uniform for a consumer that renders both (cmd_evaluate's Mermaid output,
// golden-style tests) without a special empty-structural case.
func BuildFileToolGraph(input *hookio.HookInput) (structural, interpreted effectgraph.Graph, err error) {
	access, ok := fileToolAccess[input.ToolName]
	if !ok {
		return effectgraph.Graph{}, effectgraph.Graph{}, fmt.Errorf("claudecodeadapter: %s is not a one-node file-edit tool", input.ToolName)
	}
	path, source, err := editToolPath(input)
	if err != nil {
		return effectgraph.Graph{}, effectgraph.Graph{}, fmt.Errorf("claudecodeadapter: %w", err)
	}

	const commandID, fileID = "n0", "n1"
	g := effectgraph.Graph{
		Nodes: []effectgraph.Node{
			{
				ID:    commandID,
				Kind:  effectgraph.NodeCommand,
				Label: input.ToolName + "(" + path + ")",
				Effects: []cmddesc.Effect{{
					Kind:   cmddesc.EffectPath,
					Path:   path,
					Access: access,
					Source: source,
				}},
			},
			{ID: fileID, Kind: effectgraph.NodeFile, Label: path},
		},
		Edges: []effectgraph.Edge{
			{From: commandID, To: fileID, Kind: effectgraph.EdgeWrites, Label: access.String()},
		},
	}
	return g, g, nil
}

// IsReadSearchTool reports whether toolName is one BuildReadToolGraph
// handles (Read, Glob, Grep) — the read-only counterparts of the file-edit
// tools above (Phase 2k, tc-o14i5.3.13).
func IsReadSearchTool(toolName string) bool {
	switch toolName {
	case "Read", "Glob", "Grep":
		return true
	}
	return false
}

// globMeta lists the characters that end a glob pattern's literal directory
// prefix: the standard glob set `*`, `?`, `[`, `{` (Claude Code's Glob tool
// documents shell-style globs such as "**/*.js" and "src/**/*.ts"). NOT
// verified against a Claude Code binary (none available to this packet);
// the set is the conservative superset, so an unlisted metacharacter could
// only make the extracted prefix LONGER than the true literal prefix.
const globMeta = "*?[{"

// globLiteralPrefix returns the leading run of pattern's path components
// that contain no glob metacharacter, rejoined with "/" (a leading "/" is
// preserved; ".." components are kept verbatim so the policy layer's
// symlink-aware resolution, not a lexical Clean here, decides where they
// lead). dynamic is true when a glob component precedes a ".." component
// (e.g. "*/../x"): the literal prefix then does not bound where the ".."
// can lead, so the caller reports the path as unresolvable (P3).
func globLiteralPrefix(pattern string) (prefix string, dynamic bool) {
	sawGlob := false
	var lit []string
	for _, c := range strings.Split(pattern, "/") {
		if strings.ContainsAny(c, globMeta) {
			sawGlob = true
			continue
		}
		if sawGlob && c == ".." {
			dynamic = true
		}
		if !sawGlob {
			lit = append(lit, c)
		}
	}
	prefix = strings.Join(lit, "/")
	if prefix == "" && strings.HasPrefix(pattern, "/") {
		prefix = "/"
	}
	return prefix, dynamic
}

// readSearchPathEffect derives the single read-only path effect for a
// Read/Glob/Grep call.
//
//   - Read: tool_input.file_path, exactly as Write/Edit.
//   - Grep: tool_input.path, defaulting to the cwd (".", Source "implicit",
//     mirroring cmddesc's find handling of an omitted start path); the Grep
//     pattern is a regex over contents, not a path.
//   - Glob: an absolute pattern IS the path (the search `path` is ignored
//     for resolution); a relative pattern is rooted at tool_input.path
//     (default "."). The glob's literal directory prefix is the path
//     effect; ".." components are preserved for the K7 resolver (pathspec
//     symlink/R2 boundary), and a glob-before-".." pattern is Dynamic
//     (Unknown, hence Abstain).
func readSearchPathEffect(input *hookio.HookInput) (cmddesc.Effect, error) {
	e := cmddesc.Effect{Kind: cmddesc.EffectPath, Access: cmddesc.AccessRead}
	switch input.ToolName {
	case "Read":
		p, err := input.FilePath()
		if err != nil {
			return e, err
		}
		e.Path, e.Source = p, "tool_input.file_path"
	case "Grep":
		p, err := input.SearchPath()
		if err != nil {
			return e, err
		}
		e.Path, e.Source = p, "tool_input.path"
		if p == "" {
			e.Path, e.Source = ".", "implicit"
		}
	case "Glob":
		dir, err := input.SearchPath()
		if err != nil {
			return e, err
		}
		var ti hookio.SearchToolInput
		if err := json.Unmarshal(input.ToolInput, &ti); err != nil {
			return e, fmt.Errorf("parse Glob tool_input: %w", err)
		}
		prefix, dynamic := globLiteralPrefix(ti.Pattern)
		e.Dynamic = dynamic
		e.Source = "tool_input.pattern"
		if strings.HasPrefix(ti.Pattern, "/") {
			e.Path = prefix
		} else {
			if dir == "" {
				dir = "."
			}
			e.Path = dir
			if prefix != "" {
				e.Path = strings.TrimSuffix(dir, "/") + "/" + prefix
			}
		}
	default:
		return e, fmt.Errorf("%s is not a read/search tool", input.ToolName)
	}
	return e, nil
}

// BuildReadToolGraph builds the one-node graph for a Read/Glob/Grep
// HookInput: one command node with one AccessRead path effect (see
// readSearchPathEffect) plus the File node and Reads edge. Structural and
// interpreted graphs are the same value, as in BuildFileToolGraph.
func BuildReadToolGraph(input *hookio.HookInput) (structural, interpreted effectgraph.Graph, err error) {
	if !IsReadSearchTool(input.ToolName) {
		return effectgraph.Graph{}, effectgraph.Graph{}, fmt.Errorf("claudecodeadapter: %s is not a read/search tool", input.ToolName)
	}
	e, err := readSearchPathEffect(input)
	if err != nil {
		return effectgraph.Graph{}, effectgraph.Graph{}, fmt.Errorf("claudecodeadapter: %w", err)
	}
	const commandID, fileID = "n0", "n1"
	g := effectgraph.Graph{
		Nodes: []effectgraph.Node{
			{ID: commandID, Kind: effectgraph.NodeCommand, Label: input.ToolName + "(" + e.Path + ")", Effects: []cmddesc.Effect{e}},
			{ID: fileID, Kind: effectgraph.NodeFile, Label: e.Path},
		},
		Edges: []effectgraph.Edge{
			{From: commandID, To: fileID, Kind: effectgraph.EdgeReads, Label: e.Access.String()},
		},
	}
	return g, g, nil
}

// Evaluate is the composition root: routes a Bash HookInput through
// BuildBashRequest + effectpolicy.Evaluate (shell parse, unchanged spike
// behaviour) and a Write/Edit/MultiEdit HookInput through
// BuildFileToolGraph + effectpolicy.EvaluateGraph — both paths are folded to
// a Decision by the SAME effectpolicy code, which is the whole point (see
// the package doc comment). Any other ToolName is not one this adapter
// package models and returns an error; a caller wiring a real hook decides
// separately what to do with a tool this adapter has no opinion on (defer
// to Claude Code's own prompt, as production's rule chain already does for
// tools it does not govern).
//
// Every route ends in planModeCap (ADR 0075 P2), so no tool path can approve a
// write or exec effect in plan mode.
func Evaluate(input *hookio.HookInput, cfg RequestConfig, reg cmddesc.Registry, policies []effectpolicy.Policy, graphPolicies []effectpolicy.GraphPolicy) (evalcontract.Response, error) {
	resp, err := evaluateTool(input, cfg, reg, policies, graphPolicies)
	if err != nil {
		return evalcontract.Response{}, err
	}
	return planModeCap(input, resp), nil
}

// evaluateTool is Evaluate before the plan-mode cap: the per-tool routing.
func evaluateTool(input *hookio.HookInput, cfg RequestConfig, reg cmddesc.Registry, policies []effectpolicy.Policy, graphPolicies []effectpolicy.GraphPolicy) (evalcontract.Response, error) {
	switch {
	case input.ToolName == "Bash":
		return evaluateBash(input, cfg, reg, policies, graphPolicies)
	case IsFileEditTool(input.ToolName):
		structural, interpreted, err := BuildFileToolGraph(input)
		if err != nil {
			return evalcontract.Response{}, err
		}
		pctx := effectpolicy.BuildPolicyContext(request(input, cfg))
		return effectpolicy.EvaluateGraph(structural, interpreted, policies, graphPolicies, pctx), nil
	case IsReadSearchTool(input.ToolName):
		structural, interpreted, err := BuildReadToolGraph(input)
		if err != nil {
			return evalcontract.Response{}, err
		}
		pctx := effectpolicy.BuildPolicyContext(request(input, cfg))
		return effectpolicy.EvaluateGraph(structural, interpreted, policies, graphPolicies, pctx), nil
	case input.ToolName == "Monitor":
		return evaluateMonitor(input, cfg, reg, policies, graphPolicies)
	case IsNonBashTool(input.ToolName):
		return evaluateNonBashTool(input, cfg, policies, graphPolicies)
	default:
		return evalcontract.Response{}, fmt.Errorf("claudecodeadapter: unsupported tool %s", input.ToolName)
	}
}

// snapshotOrProcess returns snap, or the process environment when snap is nil.
// This is the only place the known-variable resolver touches the process
// environment; everything downstream receives data.
func snapshotOrProcess(snap map[string]string) map[string]string {
	if snap != nil {
		return snap
	}
	env := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	return env
}

// envNames returns the sorted names (never values) of snap.
func envNames(snap map[string]string) []string {
	names := make([]string, 0, len(snap))
	for k := range snap {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}
