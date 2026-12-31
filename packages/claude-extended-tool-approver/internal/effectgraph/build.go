package effectgraph

import (
	"fmt"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hooktypes"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/patheval"
)

// BuildStructural builds the graph from the parse ONLY: one Command node per
// leaf in parse order, Pipe edges between stages of one pipeline, File nodes
// and RedirectOut/RedirectIn edges per redirection, Env nodes and Assign
// edges per leading assignment, Stdin nodes and Heredoc edges per heredoc,
// and Substitution edges from each substitution's own leaves (recursively,
// one scope per substitution). No schema, no effects.
func BuildStructural(sp cmdparse.ShellParse) Graph {
	b := newBuilder()
	b.leaves(sp.Leaves, "")
	return b.g
}

// BuildInterpreted builds the structural graph and then, per Command node,
// looks the leaf's basename up in the registry and interprets it. The node's
// Effects are, in order: env assignments (from the parse), the schema
// interpretation's effects, and redirections (from the parse — the schema does
// not know about redirections; the builder does). A leaf without a schema
// gets one EffectOpaque and MarkInsufficient. Every path effect also becomes a
// File node with a Reads/Writes edge. Every child invocation the
// interpretation returns is parsed (or synthesized from its argv) into a new
// scope labelled by its Source, its leaves interpreted recursively with the
// same registry, and each of its Command nodes wired to the parent by an
// Executes edge. Finally Flow edges are derived from structure plus effects.
// Marks other than insufficient stay MarkUnjudged for the policy fold.
func BuildInterpreted(sp cmdparse.ShellParse, reg cmddesc.Registry, ctx cmddesc.Context) Graph {
	b := newBuilder()
	b.baseCWD = ctx.CWD
	b.leaves(sp.Leaves, "")
	b.interpretRange(0, len(b.g.Nodes), reg, ctx, nil, execDirs{dirs: []string{ctx.CWD}})
	b.deriveFlows()
	return b.g
}

// maxChildDepth bounds child-invocation nesting: a chain of more than this
// many nested programs marks the parent insufficient.
const maxChildDepth = 8

type builder struct {
	g        Graph
	files    map[string]string // scope + "\x00" + path -> node ID
	envs     map[string]string // scope + "\x00" + name -> node ID
	scopeSeq int
	// execDialect records, per child Command node ID (the From of an
	// EdgeExecutes edge), the ChildInvocation.Dialect that produced it
	// ("shell" for a `bash -c`/`sh -c` program, "argv" for an xargs-style
	// argument vector). deriveFlows reads this to decide whether the child
	// shares the parent's stdin (see its doc comment) — it is the only place
	// outside cmddesc that distinguishes the two child shapes, and it keys on
	// the dialect data, never on a command name.
	execDialect map[string]string
	// subParent maps a substitution's scope ID to the Command node ID of the
	// leaf the substitution belongs to. A substitution body is a forked copy of
	// that leaf's shell, so it inherits the straight-line variables the parent
	// leaf had (cmdparse.StraightLineVarsSeeded); a `bash -c` child scope is
	// absent from it and inherits nothing, its variables not being exported.
	subParent map[string]string
	// baseCWD is the request's working directory. A leaf whose effective
	// CWD (after a preceding cd in its list, slice 3o) differs from it has
	// its relative path effects re-based to absolute paths, so the policies'
	// single request-CWD evaluator judges the right file; a leaf at the base
	// CWD keeps its paths as written.
	baseCWD string
	// scopeRemote maps a scope ID to the host it is REMOTE on (slice 3aa,
	// tc-lc8f item 4g; tc-vn5z item 4), "" meaning local — a scope absent
	// from this map (including the top-level "" scope) reads as local via
	// Go's zero-value map lookup, so no entry is ever needed for an
	// ordinary local scope. newScope populates every scope it creates
	// (inheriting the parent's value); child overrides the entry when its
	// ChildInvocation names a DIFFERENT remote host (ssh's own case).
	// interpret reads it to stamp Effect.Remote on every EffectPath a node
	// in that scope produces.
	scopeRemote map[string]string
	// assignUnmodeled maps a Command node ID to the reason one of its leaf's
	// env-assignment VALUES holds an expansion the seam does not model
	// (cmdparse.AssignmentValueSubstitutions), recorded while the structural
	// graph is built and read by interpret, which marks the node insufficient.
	assignUnmodeled map[string]string
}

// cwdState is the working directory in force for one (scope, subshell)
// position of a list, as threaded by interpretRange: cwd, or unknown when a
// preceding cd's target was a runtime value (reason says which).
type cwdState struct {
	cwd     string
	unknown bool
	reason  string
	// exec is the SET of directories an EffectExec produced by the leaf may
	// run in (see execTracker); it is judged by effectpolicy.TrustedCheckoutExec.
	exec execDirs
}

// execDirs is the set of working directories a leaf may run in, as the
// builder tracked them: each entry is the base CWD with the preceding cd
// targets applied (absolute, `~`-prefixed, or relative when the request's cwd
// was empty). unknown means a preceding cd's target is a runtime value, a
// loop re-applies a relative cd, or the set outgrew maxExecDirs.
type execDirs struct {
	dirs    []string
	unknown bool
	reason  string
}

// maxExecDirs bounds how many alternative working directories one leaf may
// have (each non-guaranteed cd can double the set); beyond it the leaf's
// directory is treated as unknown.
const maxExecDirs = 8

// cdEvent is one cd the builder saw, for execTracker.
type cdEvent struct {
	idx     int   // index of the cd's Command node
	sub     []int // the cd leaf's SubshellScope
	chain   int   // the cd leaf's AndChainID
	target  string
	dynamic bool
	inLoop  bool
}

func newBuilder() *builder {
	return &builder{files: map[string]string{}, envs: map[string]string{}, execDialect: map[string]string{}, scopeRemote: map[string]string{}, assignUnmodeled: map[string]string{}}
}

func (b *builder) add(n Node) string {
	n.ID = fmt.Sprintf("n%d", len(b.g.Nodes))
	b.g.Nodes = append(b.g.Nodes, n)
	return n.ID
}

func (b *builder) edge(from, to string, kind EdgeKind, label string) {
	b.g.Edges = append(b.g.Edges, Edge{From: from, To: to, Kind: kind, Label: label})
}

func (b *builder) file(scope, p string) string {
	key := scope + "\x00" + p
	if id, ok := b.files[key]; ok {
		return id
	}
	id := b.add(Node{Kind: NodeFile, Label: p, Scope: scope})
	b.files[key] = id
	return id
}

func (b *builder) env(scope, name string) string {
	key := scope + "\x00" + name
	if id, ok := b.envs[key]; ok {
		return id
	}
	id := b.add(Node{Kind: NodeEnv, Label: name, Scope: scope})
	b.envs[key] = id
	return id
}

// newScope creates a scope nested under parent, INHERITING parent's Remote
// tag (slice 3aa) so anything nested inside a remote child — a `bash -c`
// the remote command runs, a substitution inside it — stays remote without
// every call site having to know or re-pass the host. A scope that is
// ITSELF a different remote child (build.child, when its ChildInvocation
// names a host) overrides the inherited value afterward.
func (b *builder) newScope(parent, label string) string {
	id := fmt.Sprintf("s%d", b.scopeSeq)
	b.scopeSeq++
	if parent != "" {
		id = parent + "/" + id
	}
	remote := b.scopeRemote[parent]
	b.g.Scopes = append(b.g.Scopes, Scope{ID: id, Parent: parent, Label: label, Remote: remote})
	b.scopeRemote[id] = remote
	return id
}

// leaves adds one Command node per leaf (parse order) inside scope and wires
// the structural relations cmdparse already provides.
func (b *builder) leaves(leaves []cmdparse.ParsedCommand, scope string) {
	lastStage := map[int]string{}
	for i := range leaves {
		leaf := leaves[i]
		id := b.add(Node{Kind: NodeCommand, Label: leaf.Raw, Scope: scope, Leaf: &leaf})

		if leaf.PipelineID >= 0 {
			if prev, ok := lastStage[leaf.PipelineID]; ok {
				b.edge(prev, id, EdgePipe, "")
			}
			lastStage[leaf.PipelineID] = id
		}
		for _, r := range leaf.Redirections {
			f := b.file(scope, r.Path)
			if r.Kind.IsWrite() {
				b.edge(id, f, EdgeRedirectOut, r.Operator)
			} else {
				b.edge(f, id, EdgeRedirectIn, r.Operator)
			}
		}
		for _, e := range leaf.EnvVars {
			b.edge(id, b.env(scope, e.Name), EdgeAssign, e.Raw)
		}
		for _, h := range leaf.Heredocs {
			label := "<<" + h.Delimiter
			if h.Quoted {
				label = "<<'" + h.Delimiter + "'"
			}
			hid := b.add(Node{Kind: NodeStdin, Label: label, Scope: scope})
			b.edge(hid, id, EdgeHeredoc, "")
			for _, s := range h.Substitutions {
				b.substitution(s, id, scope)
			}
		}
		for _, s := range leaf.Substitutions {
			b.substitution(s, id, scope)
		}
		b.assignmentSubstitutions(leaf, id, scope)
	}
}

// assignmentSubstitutions lowers the command substitutions held in a leaf's
// env-assignment VALUES into their own scopes, connected to the leaf exactly
// like any other substitution, so the inner commands are graded by the SAME
// effect analysis as a command typed at the top level (pg2-dbrsg). cmdparse
// leaves those values un-lowered (see cmdparse.AssignmentValueSubstitutions),
// which left `X=$(rm -rf d) echo hi` approved on the strength of `echo hi`
// alone.
//
// A substitution the leaf already carries (`export X=$(pwd)`, `env X=$(pwd)
// cmd`: the value is also one of the leaf's arguments) is NOT lowered a second
// time — grading is a pure function of the body text, so the existing scope
// already covers it. A value holding an expansion the seam does not model
// records its reason in assignUnmodeled, which makes the leaf insufficient.
func (b *builder) assignmentSubstitutions(leaf cmdparse.ParsedCommand, id, scope string) {
	if len(leaf.EnvVars) == 0 {
		return
	}
	have := map[string]int{}
	for _, s := range leaf.Substitutions {
		have[substitutionKey(s)]++
	}
	for _, e := range leaf.EnvVars {
		subs, reason := cmdparse.AssignmentValueSubstitutions(e.Value)
		// The one idiom the policy layer already certifies BY ITSELF and has
		// always approved without grading its body: `NAME=$(mktemp -d)`, a
		// fresh session-unique temp directory (effectpolicy.EnvAssignment's
		// envFreshHomeTempDir, ported from the old engine's pg2-d71my ruling).
		// `mktemp` has no schema (modeling it needs $TMPDIR), so grading it
		// would turn a ruled idiom into an abstain. ONLY the bare spelling is
		// exempted: the old predicate also accepts `mktemp -d -p /etc` and a
		// template path, which name a directory — those are graded (and so
		// abstain until mktemp has a schema) rather than inherited.
		if reason == "" && isBareFreshTempDir(e, subs) {
			continue
		}
		if reason != "" {
			if b.assignUnmodeled[id] == "" {
				b.assignUnmodeled[id] = "env " + e.Name + ": " + reason
			}
			continue
		}
		for _, s := range subs {
			k := substitutionKey(s)
			if have[k] > 0 {
				have[k]--
				continue
			}
			b.substitution(s, id, scope)
		}
	}
}

// commandlessModeled reports whether a leaf with NO executable is one of the
// shapes the builder models as effect-free-by-itself (pg2-dbrsg). Its own
// effects (EffectEnv for an assignment, path effects for a redirection) are
// attached by interpret, and any command substitution it holds is a separate
// scope graded like every other command.
//
// What stays UNMODELED, deliberately:
//   - any heredoc (the I2 abstain floor) or process substitution;
//   - a data leaf other than a `for` word list or a `case` subject/pattern:
//     `[[ ]]` and `(( ))`/`let` evaluate operands as ARITHMETIC (the integer
//     operators and `-v`), which runs a command substitution found in variable
//     text; an array-element assignment's subscript is an arithmetic expression;
//     DataOther is whatever the lowering could not classify.
func commandlessModeled(leaf cmdparse.ParsedCommand) bool {
	if len(leaf.Args) > 0 || leaf.HasHeredoc || len(leaf.Heredocs) > 0 || len(leaf.ProcessSubstitutions) > 0 {
		return false
	}
	switch {
	case leaf.Data != cmdparse.DataNone:
		if len(leaf.EnvVars) > 0 || len(leaf.Redirections) > 0 {
			return false
		}
		switch leaf.Data {
		case cmdparse.DataWordList, cmdparse.DataCaseWord, cmdparse.DataCasePattern:
			return true
		}
		return false
	case len(leaf.EnvVars) > 0:
		return true
	default:
		return len(leaf.Redirections) > 0
	}
}

// isBareFreshTempDir reports whether e is exactly `NAME=$(mktemp -d)` (or
// `--directory`): cmdparse's fresh-temp-dir idiom AND a sole `mktemp` leaf
// whose only argument is that flag, no redirection.
func isBareFreshTempDir(e cmdparse.EnvAssignment, subs []cmdparse.Substitution) bool {
	if !cmdparse.IsFreshTempDirAssignment(e) || len(subs) != 1 || len(subs[0].Leaves) != 1 {
		return false
	}
	l := subs[0].Leaves[0]
	return path.Base(l.Executable) == "mktemp" && len(l.Redirections) == 0 &&
		len(l.Args) == 1 && (l.Args[0] == "-d" || l.Args[0] == "--directory")
}

func substitutionKey(s cmdparse.Substitution) string {
	return fmt.Sprint(int(s.Kind)) + "\x00" + s.Body
}

// substitution recurses into a substitution's pre-lowered leaves in a new
// scope and connects each of them to the containing leaf.
func (b *builder) substitution(s cmdparse.Substitution, parentID, parentScope string) {
	label := substitutionLabel(s)
	child := b.newScope(parentScope, label)
	if b.subParent == nil {
		b.subParent = map[string]string{}
	}
	b.subParent[child] = parentID
	start := len(b.g.Nodes)
	b.leaves(s.Leaves, child)
	for i := start; i < len(b.g.Nodes); i++ {
		if b.g.Nodes[i].Kind == NodeCommand && b.g.Nodes[i].Scope == child {
			b.edge(b.g.Nodes[i].ID, parentID, EdgeSubstitution, label)
		}
	}
}

func substitutionLabel(s cmdparse.Substitution) string {
	switch s.Kind {
	case cmdparse.SubstCommand:
		return "$(" + s.Body + ")"
	case cmdparse.SubstBacktick:
		return "`" + s.Body + "`"
	case cmdparse.SubstProcessIn:
		return "<(" + s.Body + ")"
	case cmdparse.SubstProcessOut:
		return ">(" + s.Body + ")"
	default:
		return "substitution(" + s.Body + ")"
	}
}

// interpretRange interprets the Command nodes at indexes [start, end). A
// child invocation appends its nodes beyond end and interprets them itself,
// so the range never sees a node twice. chain is the normalized program text
// of every enclosing child invocation, outermost first.
//
// WORKING-DIRECTORY THREADING (slice 3o, tc-q9ak item 3 "cd"): a leaf that
// emits an EffectChdir changes the working directory of every LATER leaf in
// the same list, and the builder — not any policy, and never by command
// name — is where that is modeled. The state is kept per (scope, subshell
// path): a leaf reads the innermost state defined for its own
// cmdparse.SubshellScope chain (its own subshell, then each enclosing one,
// then the list's base), so a cd inside `( ... )` reaches the subshell's
// later leaves but never the enclosing list's, while an enclosing list's cd
// reaches into a later subshell. A cd that is one stage of a multi-stage
// pipeline runs in its own subshell (bash's default) and changes nothing.
// A cd whose target is a runtime value (`cd "$D"`, `cd -`) puts the
// position into the UNKNOWN state: every later leaf there is marked
// insufficient and its relative path effects are made Dynamic, so no policy
// can reach a verdict against the wrong directory. A `bash -c` child starts
// at its parent leaf's effective CWD (ctx is passed through). Known
// limitation: leaves inside a command substitution ($(...)) are a separate
// scope keyed independently and start from the LIST's base CWD, not from
// the CWD at the substitution's position.
func (b *builder) interpretRange(start, end int, reg cmddesc.Registry, ctx cmddesc.Context, chain []string, base execDirs) {
	states := map[string]cwdState{}
	tracker := newExecTracker(b, start, end, base)
	stages := map[string]int{} // scope + "\x00" + PipelineID -> stage count
	for i := start; i < end; i++ {
		n := b.g.Nodes[i]
		if n.Kind == NodeCommand && n.Leaf != nil && n.Leaf.PipelineID >= 0 {
			stages[n.Scope+"\x00"+fmt.Sprint(n.Leaf.PipelineID)]++
		}
	}
	// scopeLeaves groups the range's leaves by scope, in node (= parse) order, so a
	// leaf's in-command variables are read from ITS OWN scope's leaves only
	// (cmdparse.StraightLineVars; bead pg2-niyyq). A child `bash -c` or a
	// substitution is a different shell: it never inherits the parent's Vars.
	scopeLeaves := map[string][]cmdparse.ParsedCommand{}
	leafIndex := map[int]int{}
	for i := start; i < end; i++ {
		if n := b.g.Nodes[i]; n.Kind == NodeCommand && n.Leaf != nil {
			leafIndex[i] = len(scopeLeaves[n.Scope])
			scopeLeaves[n.Scope] = append(scopeLeaves[n.Scope], *n.Leaf)
		}
	}
	var varsFor func(i int) map[string]string
	varsFor = func(i int) map[string]string {
		var seed map[string]string
		if pid, ok := b.subParent[b.g.Nodes[i].Scope]; ok {
			if pi, err := strconv.Atoi(strings.TrimPrefix(pid, "n")); err == nil {
				if _, in := leafIndex[pi]; in && pi != i {
					seed = varsFor(pi)
				}
			}
		}
		return cmdparse.StraightLineVarsSeeded(seed, scopeLeaves[b.g.Nodes[i].Scope], leafIndex[i])
	}
	for i := start; i < end; i++ {
		n := b.g.Nodes[i]
		if n.Kind != NodeCommand {
			continue
		}
		key := n.Scope + "\x00" + subshellKey(n.Leaf.SubshellScope)
		state := lookupCWD(states, n.Scope, n.Leaf.SubshellScope, ctx.CWD)
		nodeCtx := ctx
		nodeCtx.CWD = state.cwd
		nodeCtx.Vars = varsFor(i)
		nodeCtx.EnvVars = cmdparse.InCommandEnvVars(scopeLeaves[n.Scope], leafIndex[i])
		state.exec = tracker.at(i)
		chdir := b.interpret(i, reg, nodeCtx, chain, state)
		if chdir == nil {
			continue
		}
		if n.Leaf.PipelineID >= 0 && stages[n.Scope+"\x00"+fmt.Sprint(n.Leaf.PipelineID)] > 1 {
			continue // a pipeline stage's cd is confined to that stage's subshell
		}
		tracker.record(i, *chdir)
		if state.unknown {
			continue // still unknown; a cd cannot recover a lost base
		}
		if chdir.Dynamic {
			why := "working directory unknown after " + n.Label
			if chdir.Detail != "" {
				why += " (" + chdir.Detail + ")"
			}
			states[key] = cwdState{unknown: true, reason: why}
			continue
		}
		states[key] = cwdState{cwd: rebase(state.cwd, chdir.Path)}
	}
}

// EXEC WORKING DIRECTORY (bead pg2-xj975). states above re-bases PATH effects
// against one tracked directory per (scope, subshell); that is right for a
// path under a cd that ran, but an EffectExec is judged by whether the
// directory it runs in is a trusted checkout, so it needs the directory the
// leaf REALLY runs in, with every way the tracking can be wrong made explicit.
// execTracker therefore keeps the cd events and, for each Command node,
// computes the SET of directories it may run in, so a cd that may not have
// taken effect leaves BOTH the old and the new directory in the set and the
// policy requires every member to be trusted:
//
//   - `cd X && leaf` (the leaf shares the cd's && chain, or sits anywhere
//     inside the right-hand side of it: ParsedCommand.AndChainID/AndGuardChains):
//     the cd ran and succeeded, so the set is just {X applied to the old set}.
//   - `cd X; leaf`, `cd X || leaf`, a cd in an if/while/case body or a block:
//     the cd may have failed or not run, so the set is {old set} U {new set}.
//   - a cd inside `( ... )` or a pipeline stage never reaches later leaves
//     outside it (confined); an enclosing list's earlier cd reaches into a
//     later subshell.
//   - a dynamic target (`cd "$D"`, `cd -`) makes every later leaf in that
//     position unknown, sticky, exactly like the path tracking.
//   - a relative cd inside a loop is unknown (each iteration re-applies it).
//   - a leaf inside a command substitution starts from the set in force at its
//     parent leaf (cds BEFORE the containing leaf), not the list's base: unlike
//     the path tracking, which documents that as a known limitation.
//   - a `bash -c`/xargs child starts from its parent leaf's set.
//   - pushd/popd have no schema (a directory stack is runtime state), so a leaf
//     using them is opaque and the whole command abstains.
//   - more than maxExecDirs alternatives is unknown.
//
// NOT modeled here (pre-existing, unchanged): a per-command directory option
// that moves where the command runs without a shell cd (`prek run -C DIR`,
// KindCommandDir). Its Exec fact is still judged against the tracked shell
// directory, not DIR.
type execTracker struct {
	base   execDirs
	events map[string][]cdEvent // scope -> cd events in node order
	parent map[string]int       // substitution-scope Command node ID -> parent leaf node index
	nodes  *[]Node
}

func newExecTracker(b *builder, start, end int, base execDirs) *execTracker {
	t := &execTracker{base: base, events: map[string][]cdEvent{}, parent: map[string]int{}, nodes: &b.g.Nodes}
	idx := map[string]int{}
	for i := start; i < end; i++ {
		idx[b.g.Nodes[i].ID] = i
	}
	for _, e := range b.g.Edges {
		if e.Kind != EdgeSubstitution {
			continue
		}
		child, cok := idx[e.From]
		par, pok := idx[e.To]
		if cok && pok {
			t.parent[b.g.Nodes[child].ID] = par
		}
	}
	return t
}

// record notes the cd the Command node i emitted.
func (t *execTracker) record(i int, chdir cmddesc.Effect) {
	n := (*t.nodes)[i]
	t.events[n.Scope] = append(t.events[n.Scope], cdEvent{
		idx: i, sub: n.Leaf.SubshellScope, chain: n.Leaf.AndChainID,
		target: chdir.Path, dynamic: chdir.Dynamic, inLoop: n.Leaf.InLoop,
	})
}

// at returns the set of directories Command node i may run in.
func (t *execTracker) at(i int) execDirs {
	n := (*t.nodes)[i]
	cur := t.base
	if p, ok := t.parent[n.ID]; ok {
		cur = t.at(p)
	}
	if n.Leaf == nil {
		return cur
	}
	for _, e := range t.events[n.Scope] {
		if e.idx >= i {
			break
		}
		if cur.unknown || !subshellEncloses(e.sub, n.Leaf.SubshellScope) {
			continue
		}
		switch {
		case e.dynamic:
			cur = execDirs{unknown: true, reason: "a preceding cd's target is a runtime value"}
		case e.inLoop && rebase("<cwd>", e.target) != e.target:
			cur = execDirs{unknown: true, reason: "a relative cd inside a loop is re-applied on every iteration"}
		default:
			next := make([]string, 0, len(cur.dirs))
			for _, d := range cur.dirs {
				next = append(next, rebase(d, e.target))
			}
			if !cdGuaranteed(e, n.Leaf) {
				next = append(append([]string(nil), cur.dirs...), next...)
			}
			cur = execDirs{dirs: dedupe(next)}
			if len(cur.dirs) > maxExecDirs {
				cur = execDirs{unknown: true, reason: "too many possible working directories"}
			}
		}
	}
	return cur
}

// cdGuaranteed reports whether leaf running implies the cd of e ran and
// exited zero.
func cdGuaranteed(e cdEvent, leaf *cmdparse.ParsedCommand) bool {
	if e.chain == 0 {
		return false
	}
	if e.chain == leaf.AndChainID {
		return true
	}
	for _, g := range leaf.AndGuardChains {
		if g == e.chain {
			return true
		}
	}
	return false
}

// subshellEncloses reports whether a cd at subshell path cd reaches a leaf at
// subshell path leaf: the cd's own subshell, or one enclosing the leaf.
func subshellEncloses(cd, leaf []int) bool {
	if len(cd) > len(leaf) {
		return false
	}
	for i, v := range cd {
		if leaf[i] != v {
			return false
		}
	}
	return true
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// subshellKey renders a cmdparse.SubshellScope path as a map key ("" for a
// top-level leaf).
func subshellKey(path []int) string {
	parts := make([]string, len(path))
	for i, p := range path {
		parts[i] = fmt.Sprint(p)
	}
	return strings.Join(parts, "/")
}

// lookupCWD finds the innermost cwdState for a leaf at subshell path within
// scope: its own subshell, then each enclosing one, then the base.
func lookupCWD(states map[string]cwdState, scope string, path []int, base string) cwdState {
	for n := len(path); n >= 0; n-- {
		if s, ok := states[scope+"\x00"+subshellKey(path[:n])]; ok {
			return s
		}
	}
	return cwdState{cwd: base}
}

// rebase resolves a path against cwd the way the shell would for a cd or a
// relative operand: an absolute path, a `~`-prefixed path, or an empty cwd
// leaves the path as written; anything else is joined and cleaned.
func rebase(cwd, p string) string {
	if p == "" || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "~") || cwd == "" {
		return p
	}
	return path.Join(cwd, p)
}

// interpret attaches effects and the builder-level insufficiency mark to the
// Command node at index i and recurses into its child invocations. It works
// on locals and writes the node back by index at the end, because recursion
// appends nodes and would invalidate a pointer taken up front. It returns
// the node's EffectChdir, if it emitted one, for interpretRange's
// working-directory threading; cwd is the state the node was judged under.
func (b *builder) interpret(i int, reg cmddesc.Registry, ctx cmddesc.Context, chain []string, cwd cwdState) *cmddesc.Effect {
	id, scope, leaf := b.g.Nodes[i].ID, b.g.Nodes[i].Scope, *b.g.Nodes[i].Leaf
	unresolved := leaf
	leaf = resolveKnownVars(leaf, ctx)
	mark, markReason := MarkUnjudged, ""
	insufficient := func(reason string) {
		if mark != MarkInsufficient {
			mark, markReason = MarkInsufficient, reason
		}
	}

	var effects []cmddesc.Effect
	var children []cmddesc.ChildInvocation
	// gitInvoking (docket tc-o14i5.3, packet tc-o14i5.3.3; absorbs tc-j0aa):
	// the LEAF's own fact "does this invocation run git" — its Executable's
	// basename is "git", the same identity the schema lookup below (base :=
	// path.Base(leaf.Executable)) keys the git registry entry on — copied
	// onto every EffectEnv this leaf produces exactly like leaf.EnvCleared
	// is, for the identical reason: a policy sees one Effect at a time and
	// has no other way to learn a fact about the leaf that produced it. See
	// cmddesc.Effect.EnvGitInvoking's own doc comment for the consumer.
	gitInvoking := path.Base(leaf.Executable) == "git"
	for _, e := range leaf.EnvVars {
		// EnvValue/EnvExpansion/EnvCleared (slice 3an, tc-8og1 item 5): carry
		// the assignment's value onto the effect so
		// effectpolicy.EnvAssignment can judge it, not just the NAME — see
		// cmddesc.Effect's own doc comment for the full provenance.
		// leaf.EnvCleared is the LEAF's fact (env -i wraps this leaf), copied
		// onto every EffectEnv the leaf produces.
		var resolved string
		var resolvedOK bool
		if e.Name == "PATH" || e.Name == "HOME" {
			resolved, resolvedOK = cmdparse.ResolveEnvValue(e, ctx.EnvVars)
		}
		effects = append(effects, cmddesc.Effect{
			Kind:           cmddesc.EffectEnv,
			EnvResolved:    resolved,
			EnvResolvedOK:  resolvedOK,
			EnvScoped:      leaf.Executable != "" && !cmdparse.IsAssignmentBuiltin(leaf.Executable),
			EnvName:        e.Name,
			EnvSet:         true,
			EnvValue:       e.Value,
			EnvExpansion:   e.Expansion,
			EnvCleared:     leaf.EnvCleared,
			EnvGitInvoking: gitInvoking,
			EnvPersistent:  leaf.Executable == "",
			EnvLone:        leaf.Executable == "",
		})
		// Packet tc-o14i5.3.5: an assignment of an exec-SOURCE name
		// (GIT_EXEC_PATH, SSH_ASKPASS*) additionally yields an exec-program
		// effect. It is a separate axis from the EffectEnv above (and from
		// effectpolicy.EnvAssignment's PATH-hijack allowlist).
		if x, ok := cmddesc.ExecSourceEnvEffect(e.Name, e.Value, e.Expansion != cmdparse.ExpansionNone); ok {
			effects = append(effects, x)
		}
	}
	// git reads GIT_CONFIG_COUNT/KEY_n/VALUE_n and GIT_CONFIG_PARAMETERS as
	// `git -c`; judge them per key by the P16 table. A command-less or export
	// leaf counts too: its assignment reaches every later git command.
	if gitInvoking || leaf.Executable == "" || leaf.Executable == "export" {
		ge, gc := cmddesc.GitConfigEnvEffects(leaf.EnvVars)
		effects = append(effects, ge...)
		children = append(children, gc...)
	}
	if reason := b.assignUnmodeled[id]; reason != "" {
		effects = append(effects, cmddesc.Effect{Kind: cmddesc.EffectOpaque, Detail: reason})
		insufficient(reason)
	}

	switch leaf.Executable {
	case "":
		// A command-less leaf. Three shapes are MODELED (pg2-dbrsg) and add no
		// effect of their own: an assignment-only statement (its EffectEnv
		// effects were appended above and its value's command substitutions
		// are graded as scopes — see assignmentSubstitutions), a
		// redirection-only statement (only its redirections, appended below,
		// count), and the inert DATA leaves (a `for` word list, a `case`
		// subject or pattern). Everything else — a heredoc, an arithmetic or
		// `[[ ]]` clause, an array-element assignment, anything the lowering
		// could not classify — stays opaque.
		if !commandlessModeled(leaf) {
			effects = append(effects, cmddesc.Effect{Kind: cmddesc.EffectOpaque, Detail: "no executable"})
			insufficient("no executable")
		}
	default:
		// P4 executable identity (ADR 0075): an argv0 that STARTS WITH "/"
		// is a PATH-search-bypassing absolute reference, so before trusting
		// its basename enough to interpret it via that basename's schema
		// (below), confirm its realpath actually matches what the trusted
		// PATH resolves for that basename — otherwise an arbitrary absolute
		// binary merely NAMED "git" would silently inherit git's known-safe
		// effect schema. A leaf.Executable that does NOT start with "/"
		// (a bare command name resolved by a real PATH search, e.g. "git",
		// OR a relative path like "./scripts/foo" that resolves against
		// CWD, never a PATH search) is UNCHANGED by this check: the bare
		// case was never in scope for P4, and the relative case is "exec of
		// an in-checkout file" under R2 — a different trust boundary this
		// identity check does not adjudicate (see
		// patheval.ResolveTrustedExecutable's doc comment).
		if strings.ContainsAny(leaf.Executable, "$`") {
			// pg2-yr90y: an argv0 carrying a live expansion ($S/create-packet.sh,
			// "$CP"/x.sh) is a RUNTIME value this engine does not resolve, so
			// neither the absolute-path identity check below nor the relative
			// in-checkout rule can vouch for it; without this guard its basename
			// alone would select a schema and approve whatever $S names.
			detail := "unverifiable executable (live expansion in argv0) " + leaf.Executable
			effects = append(effects, cmddesc.Effect{Kind: cmddesc.EffectOpaque, Detail: detail})
			insufficient(detail)
			break
		}
		if strings.HasPrefix(leaf.Executable, "/") {
			if _, trusted, err := patheval.ResolveTrustedExecutable(leaf.Executable); err != nil || !trusted {
				detail := "untrusted executable identity for " + leaf.Executable
				effects = append(effects, cmddesc.Effect{Kind: cmddesc.EffectOpaque, Detail: detail})
				insufficient(detail)
				break
			}
		}
		base := path.Base(leaf.Executable)
		schema, ok := reg.Lookup(base)
		if !ok && slices.Contains(ctx.ApprovedCommands, base) {
			// Trusted exec identity (D5): the identity was vetted above (an
			// absolute argv0 passed P4); the arguments are judged generically.
			approved, why := cmddesc.ApprovedProgramEffects(leaf)
			effects = append(effects, approved...)
			if why != "" {
				effects = append(effects, cmddesc.Effect{Kind: cmddesc.EffectOpaque, Detail: why})
				insufficient(why)
			}
			break
		}
		if !ok {
			effects = append(effects, cmddesc.Effect{Kind: cmddesc.EffectOpaque, Detail: "no schema for " + base})
			insufficient("no schema for " + base)
			break
		}
		in, ok := cmddesc.LookupInterpreter(schema.Interpreter)
		if !ok {
			effects = append(effects, cmddesc.Effect{Kind: cmddesc.EffectOpaque, Detail: "unknown interpreter " + schema.Interpreter})
			insufficient("unknown interpreter " + schema.Interpreter)
			break
		}
		res := in.Interpret(leaf, schema, ctx)
		effects = append(effects, res.Effects...)
		children = res.Children
		if !res.Sufficient {
			insufficient(res.Insufficiency)
		}
		if b.execDialect[id] == "argv" && !slices.Equal(leaf.ArgLiveExpansion, unresolved.ArgLiveExpansion) {
			// RUNTIME ITEMS. The words of an argv child (xargs, find -exec)
			// were already resolved once, on the parent leaf. A word that is
			// still live here holds a value only the runtime knows: an item
			// read from the pipe, a file find matched. Its text is a
			// placeholder (`<stdin-item>`, `{}`), which the resolver reads as
			// a word with nothing to expand, so on its own the resolved view
			// would judge a file NAMED `{}`. The live view is what decides;
			// the resolved view is kept beside it only for the refusals its
			// literal parts earn (`xargs -I{} cat ~/.ssh/{}`), so the verdict
			// is the stricter of the two.
			item := in.Interpret(unresolved, schema, ctx)
			for _, e := range item.Effects {
				if !slices.Contains(effects, e) {
					effects = append(effects, e)
				}
			}
			for _, c := range item.Children {
				if !slices.ContainsFunc(children, func(o cmddesc.ChildInvocation) bool { return reflect.DeepEqual(o, c) }) {
					children = append(children, c)
				}
			}
			if !item.Sufficient {
				insufficient(item.Insufficiency)
			}
		}
	}

	for _, r := range leaf.Redirections {
		// pg2-cjfpy.2: a redirect to one of the standard device sinks
		// (/dev/null, /dev/stdout, /dev/stderr, /dev/tty, /dev/fd/N) carries
		// no data anywhere — the old engine short-circuited exactly these
		// (hooktypes.IsSafeRedirectTarget, pg2-9ctmb) because the path
		// evaluator classifies them "zone unknown", which made every
		// `2>/dev/null` / `>/dev/null 2>&1` demote an otherwise-approved
		// command to abstain. A live expansion is never a known device.
		if !r.LiveExpansion && hooktypes.IsSafeRedirectTarget(r.Path) {
			continue
		}
		effects = append(effects, redirectionEffect(r.Path, r.Operator, r.Kind.IsWrite(), r.Kind.IsReadWrite(), r.LiveExpansion, r.Append))
	}

	// Remote-scope stamping (slice 3aa, tc-lc8f item 4g; tc-vn5z item 4): a
	// node whose scope descends from a remote child invocation (ssh's own
	// remote command) has every EffectPath it produces — from its own
	// interpretation AND from its redirections, so `ssh host 'cat f > g'`
	// tags g too — marked Remote with that host, so a path policy can tell
	// "this is not this process's local filesystem" from the effect alone,
	// without walking the graph itself. Nothing here branches on a command
	// name: the tag comes from the SCOPE, which cmddesc's ssh interpreter
	// established by naming ChildInvocation.Remote (interpreter_ssh.go);
	// every other schema leaves it "" and this loop is a no-op for them.
	if remote := b.scopeRemote[scope]; remote != "" {
		for j := range effects {
			// EffectNet is stamped too: a loopback host in a remote
			// scope names the remote host itself, not this machine
			// (effectpolicy.PolicyContext.NetHostVetted).
			if effects[j].Kind == cmddesc.EffectPath || effects[j].Kind == cmddesc.EffectNet {
				effects[j].Remote = remote
			}
		}
	}

	// A process substitution inside a remote command: the content flow of its
	// inputs over ssh is not modelled, so the node abstains (operator ruling
	// 2026-12-29: not-approve for `ssh host 'diff <(uname -r) <(uname -m)'`).
	if b.scopeRemote[scope] != "" && len(leaf.ProcessSubstitutions) > 0 {
		insufficient("process substitution inside a remote command: content flow over ssh is not modelled")
	}

	effects = dropProcSubInputOperands(leaf, effects)

	// Working-directory threading (see interpretRange): re-base relative
	// path effects against this leaf's effective CWD when it differs from
	// the request's, or make them Dynamic when that CWD is unknown.
	var chdir *cmddesc.Effect
	for j := range effects {
		e := &effects[j]
		if e.Kind == cmddesc.EffectChdir && chdir == nil {
			c := *e
			chdir = &c
		}
		if e.Kind == cmddesc.EffectExec {
			// See execTracker: an Exec effect is judged against every
			// directory its leaf may run in, not the request's.
			e.SetCWDs(cwd.exec.dirs)
			e.CWDUnknown = cwd.exec.unknown
			continue
		}
		if e.Kind == cmddesc.EffectConfigKey && (cwd.unknown || cwd.cwd != b.baseCWD) {
			e.ConfigCWDShifted = true
		}
		if e.Kind != cmddesc.EffectPath || e.Dynamic {
			continue
		}
		switch {
		case cwd.unknown:
			if rebase("<cwd>", e.Path) != e.Path { // relative: depends on the lost cwd
				e.Dynamic = true
				e.Detail = "working directory unknown"
			}
		case cwd.cwd != b.baseCWD:
			e.Path = rebase(cwd.cwd, e.Path)
		}
	}
	if cwd.unknown {
		insufficient(cwd.reason)
	}

	for _, e := range effects {
		if e.Kind != cmddesc.EffectPath {
			continue
		}
		label := e.Path
		if e.Dynamic {
			label += " (dynamic)"
		}
		f := b.file(scope, label)
		if e.Access.IsWrite() {
			b.edge(id, f, EdgeWrites, e.Access.String())
		} else {
			b.edge(id, f, EdgeReads, e.Access.String())
		}
	}

	// The parent's own effects are judged as usual; the children are separate
	// nodes the verdict fold iterates. Only a child the builder cannot turn
	// into nodes (unparseable, too deep, cyclic) reflects on the parent.
	for _, c := range children {
		if reason := b.child(id, scope, c, reg, ctx, chain, cwd.exec); reason != "" {
			insufficient(reason)
		}
	}

	n := &b.g.Nodes[i]
	n.Effects, n.Mark, n.MarkReason = effects, mark, markReason
	return chdir
}

// procSubOperand is the placeholder cmdparse fabricates for a process
// substitution inside an argument word (cmdparse's unexported
// procSubFabricatedOperand). The consumer sees a /dev/fd/N path; its real
// content is whatever the producer emits.
const procSubOperand = "/dev/fd/63"

// dropProcSubInputOperands models a process-substitution INPUT (`<(producer)`)
// as a content-flow edge instead of an unclassifiable path read.
//
// The consumer's operand is the fabricated /dev/fd/63 path. Judged as a path
// it is a runtime expansion, which abstains every `diff <(a) <(b)`. But the
// operand reads exactly what the producer writes to stdout, and the producer
// is its own Command node: judged by every policy like any other command, and
// already wired to the consumer by the substitution edge, which deriveFlows
// turns into a stdout->argv Flow edge. So a secret read, a network call or an
// unmodeled command inside the producer is still caught on the producer node,
// and the flow policy still sees the producer's reads upstream of a consumer
// that is a network sink.
//
// Only a READ of the exact fabricated path is dropped, and at most once per
// input substitution the leaf holds. A write or read-write operand
// (`tee <(x)`), an output substitution (`>(x)`), a path that merely contains
// the placeholder, and any surplus operand all keep their Dynamic effect and
// stay abstained: nothing becomes more permissive than the producer's own
// content justifies.
func dropProcSubInputOperands(leaf cmdparse.ParsedCommand, effects []cmddesc.Effect) []cmddesc.Effect {
	budget := 0
	for _, s := range leaf.Substitutions {
		if s.Kind == cmdparse.SubstProcessIn {
			budget++
		}
	}
	if budget == 0 {
		return effects
	}
	kept := effects[:0:0]
	for _, e := range effects {
		if budget > 0 && e.Kind == cmddesc.EffectPath && e.Dynamic && e.Access == cmddesc.AccessRead && e.Path == procSubOperand {
			budget--
			continue
		}
		kept = append(kept, e)
	}
	return kept
}

// child turns one child invocation into nodes in a new scope labelled by its
// Source, wires each of its Command nodes to the parent with an Executes
// edge, and interprets them recursively. It returns a non-empty reason when
// the child cannot be modeled, for the parent to record.
func (b *builder) child(parentID, parentScope string, c cmddesc.ChildInvocation, reg cmddesc.Registry, ctx cmddesc.Context, chain []string, dirs execDirs) string {
	var leaves []cmdparse.ParsedCommand
	var text string
	switch c.Dialect {
	case "shell":
		sp := cmdparse.ParseShell(c.Program)
		if sp.Unparseable {
			reason := "child program unparseable"
			if sp.Reason != "" {
				reason += ": " + sp.Reason
			}
			return reason
		}
		leaves, text = sp.Leaves, normalizeProgram(c.Program)
	case "argv":
		if len(c.Argv) == 0 {
			return "child invocation has an empty argv"
		}
		dynamic := make([]bool, len(c.Argv))
		copy(dynamic, c.ArgvDynamic)
		raw := strings.Join(c.Argv, " ")
		var runtime []bool
		if len(c.ArgvRuntimeItem) == len(c.Argv) && b.pipeItemsAreIDs(parentID) {
			runtime = c.ArgvRuntimeItem[1:]
		}
		leaves = []cmdparse.ParsedCommand{{Executable: c.Argv[0], Args: c.Argv[1:], ArgLiveExpansion: dynamic[1:], ArgRuntimeItem: runtime, Raw: raw}}
		text = normalizeProgram(raw)
	default:
		return "child invocation in unmodeled dialect " + c.Dialect
	}
	if len(chain) >= maxChildDepth {
		return fmt.Sprintf("child invocation nested deeper than %d", maxChildDepth)
	}
	for _, prev := range chain {
		if prev == text {
			return "child invocation repeats an enclosing program: " + text
		}
	}

	scope := b.newScope(parentScope, c.Source)
	if c.Remote != "" {
		// Override the inherited value (newScope already recorded the
		// parent's own, "" for an ordinary top-level ssh): this child
		// invocation names ITS OWN remote host (slice 3aa), which every
		// scope nested inside it (interpretRange, recursively) then
		// inherits in turn via the SAME newScope call above.
		b.scopeRemote[scope] = c.Remote
		b.g.Scopes[len(b.g.Scopes)-1].Remote = c.Remote
	}
	start := len(b.g.Nodes)
	b.leaves(leaves, scope)
	end := len(b.g.Nodes)
	for j := start; j < end; j++ {
		if b.g.Nodes[j].Kind == NodeCommand && b.g.Nodes[j].Scope == scope {
			b.edge(b.g.Nodes[j].ID, parentID, EdgeExecutes, c.Source)
			b.execDialect[b.g.Nodes[j].ID] = c.Dialect
		}
	}
	next := make([]string, 0, len(chain)+1)
	next = append(append(next, chain...), text)
	b.interpretRange(start, end, reg, ctx, next, dirs)
	return ""
}

// normalizeProgram collapses whitespace so the cycle check compares program
// text, not its spacing.
func normalizeProgram(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// deriveFlows adds Flow edges from structure plus effects: a Pipe whose left
// side emits stdout CONTENT and whose right side consumes stdin, a RedirectIn
// into a stdin consumer, a Substitution whose leaf emits content (into the
// containing leaf's argv), and a Heredoc into a stdin consumer.
//
// It also accounts for the standard streams a nested scope SHARES with its
// parent, rather than treating a Command node's stdout/stdin as only what
// its own effects say. A child invocation carried in the "shell" dialect
// (`bash -c PROGRAM`, `sh -c PROGRAM`) runs PROGRAM with the parent's own
// stdin and stdout file descriptors: a child that consumes stdin is
// therefore fed by whatever feeds the PARENT's stdin, so the parent counts
// as a stdin consumer too; and a child that emits stdout content is writing
// to the same descriptor the parent's own stdout would go to, so the parent
// counts as emitting stdout content too. An "argv" dialect child (xargs's
// reconstructed argv) shares only the stdout half: xargs itself declares
// StdinAlways and consumes stdin to build the item list the child's argv is
// populated from, so the child's argv does NOT come from whatever fed
// xargs's own stdin — but the child still inherits and writes to xargs's
// stdout descriptor. This distinction is read from ChildInvocation.Dialect
// (via builder.execDialect, recorded when the EdgeExecutes edge was added),
// never from a command name.
//
// The attribution is computed to a FIXPOINT over the EdgeExecutes edges
// before either flow-edge pass runs below, so it propagates through more
// than one level of nesting (a `bash -c` inside a `bash -c`). It is then
// represented explicitly as new EdgeFlow edges — parent->child labelled
// "stdin->child stdin" for every child that consumes stdin (shell dialect
// only), and child->parent labelled "child stdout->stdout" for every child
// that emits stdout content (either dialect) — so an upstream walk from a
// sink fed by the parent's stdout crosses the scope boundary into the
// child's own reads, and a walk from a sink inside the child crosses out to
// whatever feeds the parent's stdin.
func (b *builder) deriveFlows() {
	stdout, stdin := map[string]bool{}, map[string]bool{}
	for _, n := range b.g.Nodes {
		if n.Kind != NodeCommand {
			continue
		}
		for _, e := range n.Effects {
			if e.Kind != cmddesc.EffectStdio {
				continue
			}
			switch {
			case e.Stream == cmddesc.StreamStdout && !e.Metadata:
				stdout[n.ID] = true
			case e.Stream == cmddesc.StreamStdin:
				stdin[n.ID] = true
			}
		}
	}

	type execEdge struct{ child, parent, dialect string }
	var execEdges []execEdge
	for _, e := range b.g.Edges {
		if e.Kind != EdgeExecutes {
			continue
		}
		execEdges = append(execEdges, execEdge{child: e.From, parent: e.To, dialect: b.execDialect[e.From]})
	}
	for changed := true; changed; {
		changed = false
		for _, ee := range execEdges {
			if ee.dialect == "shell" && stdin[ee.child] && !stdin[ee.parent] {
				stdin[ee.parent] = true
				changed = true
			}
			if stdout[ee.child] && !stdout[ee.parent] {
				stdout[ee.parent] = true
				changed = true
			}
		}
	}

	structural := append([]Edge(nil), b.g.Edges...)
	for _, e := range structural {
		switch e.Kind {
		case EdgePipe:
			if stdout[e.From] && stdin[e.To] {
				b.edge(e.From, e.To, EdgeFlow, "stdout->stdin")
			}
		case EdgeRedirectIn:
			if stdin[e.To] {
				b.edge(e.From, e.To, EdgeFlow, "file->stdin")
			}
		case EdgeSubstitution:
			if stdout[e.From] {
				b.edge(e.From, e.To, EdgeFlow, "stdout->argv")
			}
		case EdgeHeredoc:
			if stdin[e.To] {
				b.edge(e.From, e.To, EdgeFlow, "heredoc->stdin")
			}
		}
	}

	for _, ee := range execEdges {
		if ee.dialect == "shell" && stdin[ee.child] {
			b.edge(ee.parent, ee.child, EdgeFlow, "stdin->child stdin")
		}
		if stdout[ee.child] {
			b.edge(ee.child, ee.parent, EdgeFlow, "child stdout->stdout")
		}
	}

	b.deriveVariableTaint()
}

// deriveVariableTaint (pg2-dbrsg) keeps content from escaping the content-flow
// policy through a SHELL VARIABLE or a compound redirection.
//
// The flow edges deriveFlows adds follow argv, stdin and stdout. Two shapes
// move content with none of those: an assignment-only statement or `read`
// that captures content into a variable (`T=$(cat f)`, `cat f | read T`),
// which a LATER command then reads as `$T`; and a redirection on a compound
// (`while read l; do ...; done < f`), whose file feeds the commands inside
// without being any one command's own redirect. Both are modeled
// conservatively: such a node is a content SOURCE, and every other command
// node in its scope (and the scopes nested in it) that is not already
// upstream of it gets a Flow edge from it. The policy then treats those
// commands as consuming local content, exactly as if the data had been piped
// to each.
//
// A source is:
//   - a node that writes a shell variable (EffectEnv set with EnvPersistent:
//     an assignment-only leaf, `read NAME`, `export NAME`) AND has content
//     flowing into it (a substitution that emits stdout content, a pipe,
//     a redirect); or
//   - a redirection-only leaf with an input redirection.
//
// Metadata output (`T=$(pwd)`) is not content and creates no source.
func (b *builder) deriveVariableTaint() {
	hasFlowIn := map[string]bool{}
	hasRedirectIn := map[string]bool{}
	for _, e := range b.g.Edges {
		switch e.Kind {
		case EdgeFlow:
			hasFlowIn[e.To] = true
		case EdgeRedirectIn:
			hasRedirectIn[e.To] = true
		}
	}
	var sources []string
	for _, n := range b.g.Nodes {
		if n.Kind != NodeCommand || n.Leaf == nil {
			continue
		}
		writesVar := false
		for _, e := range n.Effects {
			if e.Kind == cmddesc.EffectEnv && e.EnvSet && e.EnvPersistent {
				writesVar = true
			}
		}
		redirOnly := n.Leaf.Executable == "" && n.Leaf.Data == cmdparse.DataNone && len(n.Leaf.EnvVars) == 0
		if (writesVar && hasFlowIn[n.ID]) || (redirOnly && hasRedirectIn[n.ID]) {
			sources = append(sources, n.ID)
		}
	}
	for _, src := range sources {
		srcNode := b.g.Node(src)
		upstream := map[string]bool{}
		for _, id := range b.g.UpstreamVia(src, EdgeFlow) {
			upstream[id] = true
		}
		for _, t := range b.g.Nodes {
			if t.Kind != NodeCommand || t.ID == src || upstream[t.ID] || !scopeWithin(t.Scope, srcNode.Scope) {
				continue
			}
			b.edge(src, t.ID, EdgeFlow, "captured content->later commands")
		}
	}
}

// scopeWithin reports whether scope is outer or nested inside it.
func scopeWithin(scope, outer string) bool {
	return outer == "" || scope == outer || strings.HasPrefix(scope, outer+"/")
}

// redirectionEffect classifies a redirection into a path effect from the
// SEAM's own parser facts — never by re-deriving them from rendered text, per
// hooktypes.Redirection's own doc ("A consumer MUST classify by Kind, never by
// matching this string"):
//
//   - Read vs write comes from Kind.IsWrite().
//   - The write SUB-class comes from isReadWrite (Kind == RedirectReadWrite,
//     bash's `<>`) and appnd (the operator's own ENUM, `>>`/`&>>`/`n>>`/
//     `{fd}>>`) — either one is a Modify; a plain write with neither is a
//     Truncate (`>`, `>|`, `&>`, `n>`).
//   - Dynamic comes from live (hooktypes.Redirection.LiveExpansion), the same
//     AST-level expansion check ordinary arguments use, not a `$`/backtick
//     substring test on the target text — see LiveExpansion's own doc for
//     the two shapes that heuristic gets wrong (a quoted/escaped `$`/“ ` “
//     that is not live, and a live process substitution `<(...)`/`>(...)`
//     that carries neither byte).
//
// operator is used ONLY for the Source label, which is descriptive text for
// a human/diagram reader, not a classification input.
func redirectionEffect(target, operator string, isWrite, isReadWrite, live, appnd bool) cmddesc.Effect {
	access := cmddesc.AccessRead
	if isWrite {
		switch {
		case appnd, isReadWrite:
			access = cmddesc.AccessModify
		default:
			access = cmddesc.AccessTruncate
		}
	}
	return cmddesc.Effect{
		Kind:    cmddesc.EffectPath,
		Path:    target,
		Access:  access,
		Dynamic: live,
		Source:  "redirect " + operator,
	}
}

// idPassThroughFilters are the commands that only select, cut or reorder the
// text they are given, so a pipe through them still carries what its source
// emitted.
var idPassThroughFilters = map[string]bool{"head": true, "tail": true, "sort": true, "uniq": true, "cut": true, "tr": true, "jq": true}

// pipeItemsAreIDs reports whether the items the xargs node parentID reads
// from its pipe are known to be ids or commit hashes, so an item cannot be
// option-shaped text (`--db=<file>`). It holds only when stdin is a pipe (not
// `-a FILE`, whose content nothing here vouches for) whose chain of
// pass-through filters ends at a command known to emit ids: `bd list|ready|
// search|children|dep`, `git rev-list`, or `git log` with a hash-only format.
// A literal echo, printf or cat, or anything unknown, is attacker-shaped text
// and never qualifies.
func (b *builder) pipeItemsAreIDs(parentID string) bool {
	parent := b.g.Node(parentID)
	if parent == nil || parent.Leaf == nil {
		return false
	}
	for _, a := range parent.Leaf.Args {
		if a == "--arg-file" || strings.HasPrefix(a, "--arg-file=") || a == "-a" || (strings.HasPrefix(a, "-a") && !strings.HasPrefix(a, "--")) {
			return false
		}
	}
	cur := parentID
	for depth := 0; depth < 8; depth++ {
		prev := ""
		for _, e := range b.g.Edges {
			if e.Kind == EdgePipe && e.To == cur {
				prev = e.From
			}
		}
		if prev == "" {
			return false
		}
		n := b.g.Node(prev)
		if n == nil || n.Leaf == nil {
			return false
		}
		exe := path.Base(n.Leaf.Executable)
		if idPassThroughFilters[exe] {
			cur = prev
			continue
		}
		return emitsOnlyIDs(exe, n.Leaf.Args)
	}
	return false
}

func emitsOnlyIDs(exe string, args []string) bool {
	has := func(words ...string) bool {
		for _, a := range args {
			if slices.Contains(words, a) {
				return true
			}
		}
		return false
	}
	switch exe {
	case "bd":
		return has("list", "ready", "search", "children", "dep", "blocked")
	case "git":
		if has("rev-list") {
			return true
		}
		// patch-id prints only hex object ids, whatever its stdin holds.
		if has("patch-id") {
			return true
		}
		if !has("log") {
			return false
		}
		for i, a := range args {
			for _, flag := range []string{"--format=", "--pretty="} {
				if v, ok := strings.CutPrefix(a, flag); ok && hashOnlyFormat(v) {
					return true
				}
			}
			if (a == "--format" || a == "--pretty") && i+1 < len(args) && hashOnlyFormat(args[i+1]) {
				return true
			}
		}
		return false
	}
	return false
}

// hashOnlyFormatRe matches a git log format made only of object-id
// placeholders (%H %h %T %t %P %p), newlines and spaces: every item such a
// format prints is hex.
var hashOnlyFormatRe = regexp.MustCompile(`^(%[HhTtPp]|%n|\s)+$`)

// hashOnlyFormat reports whether a `--format`/`--pretty` value, with its shell
// quotes and an optional format:/tformat: prefix removed, prints only ids.
func hashOnlyFormat(v string) bool {
	if len(v) >= 2 && (v[0] == '\'' || v[0] == '"') && v[len(v)-1] == v[0] {
		v = v[1 : len(v)-1]
	}
	v = strings.TrimPrefix(strings.TrimPrefix(v, "tformat:"), "format:")
	return hashOnlyFormatRe.MatchString(v)
}
